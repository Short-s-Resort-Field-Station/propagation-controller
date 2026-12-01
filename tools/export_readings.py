#!/usr/bin/env python3
"""Pull the rack's readings and watering cycles to CSV for the two-week review.

Usage:  python3 tools/export_readings.py [out_dir] [--base URL] [--days N]

The sensors come from the controller (GET /sensors), so every measurement it
records is exported, as are the irrigation zones (GET /irrigation/zones).

Default base is the public page (GETs are unauthenticated); --base
http://localhost/propagate/api/v1 works on the Piconium itself. Writes
hourly.csv (hourly aggregates per sensor key), raw.csv (every raw reading)
and cycles.csv (watering cycles), each covering the last N days (default 14).

The controller caps each request, so the export pages through them.

Hourly aggregates come oldest first, at most 8760 a request; the next page
starts one second after the last hour returned.

Raw readings come newest first, at most 5000 a request; the next page ends at
the oldest reading returned (inclusive), and rows already written are skipped
by id. Raw readings older than the controller's retention (30 days) are gone;
the hourly aggregates are kept for good.

Cycles have no time filter and at most 500 a request, newest first, so they
are read per zone; if a zone's 500 do not reach back N days, a warning says so.
"""
import argparse
import csv
import datetime
import json
import os
import sys
import urllib.parse
import urllib.request
from typing import Any, Callable, Dict, Iterator, List, Optional, Tuple

BASE = "https://shortsfieldstation.org/propagate/api/v1"

HOURLY_LIMIT = 8760   # internal/storage/repo_aggregates.go AggregateRepo.List
RAW_LIMIT = 5000      # internal/storage/repo_readings.go ReadingRepo.List
CYCLE_LIMIT = 500     # internal/storage/repo_cycles.go CycleRepo.List

HOURLY_COLS = ["sensor_key", "hour_start", "min_value", "avg_value", "max_value", "sample_count"]
RAW_COLS = ["sensor_key", "read_at", "value", "quality"]
CYCLE_COLS = [
    "zone_key", "started_at", "ended_at", "trigger_type", "requested_duration_seconds",
    "actual_duration_seconds", "soil_moisture_start", "soil_moisture_end", "reservoir_level_start",
    "reservoir_level_end", "result", "abort_reason",
]


Record = Dict[str, Any]
Fetch = Callable[[str], Dict[str, Any]]


def stamp(t: datetime.datetime) -> str:
    return t.strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_time(s: str) -> datetime.datetime:
    """An RFC 3339 time from the API (Z or offset, optional fraction) as an
    aware datetime, to the microsecond."""
    s = s.replace("Z", "+00:00")
    main, _, rest = s.partition(".")
    if rest:
        digits = len(rest) - len(rest.lstrip("0123456789"))
        s = main + "." + rest[:min(digits, 6)].ljust(6, "0") + rest[digits:]
    return datetime.datetime.fromisoformat(s)


def query_string(**params: Any) -> str:
    return urllib.parse.urlencode(params, quote_via=urllib.parse.quote)


def check_base(base: str) -> str:
    """The API base without a trailing slash; only http and https are read."""
    if urllib.parse.urlsplit(base).scheme not in ("http", "https"):
        raise ValueError(f"--base must be an http:// or https:// address, not {base!r}")
    return base.rstrip("/")


def fetch_json(base: str, path: str) -> Dict[str, Any]:
    try:
        # base has passed check_base, so this is always http(s).
        with urllib.request.urlopen(base + path, timeout=30) as r:
            return json.load(r)
    except (OSError, ValueError) as e:  # URLError and HTTPError are OSErrors; bad JSON is a ValueError
        raise SystemExit(f"fetch failed for {base + path}: {e}")


def field(fetch: Fetch, path: str, key: str) -> Any:
    """One top-level field of a reply. A reply without it is an error, so a
    renamed field or an error object never reads as an empty export."""
    reply = fetch(path)
    try:
        return reply[key]
    except (KeyError, TypeError):
        raise SystemExit(f"unexpected reply from {path}: no {key!r} in {str(reply)[:200]}")


def sensor_keys(fetch: Fetch) -> List[str]:
    """Every measurement's sensor key (soil_zone_1_moisture and so on), in
    the controller's order, from GET /sensors."""
    return [m["sensor_key"] for sensor in field(fetch, "/sensors", "sensors") for m in sensor["measurements"]]


# ---- paging, one function per kind of record --------------------------------

def hourly_aggregates(fetch: Fetch, key: str, since: datetime.datetime) -> Iterator[Record]:
    """Every hourly aggregate for key from since, oldest first."""
    start = since
    while True:
        params = query_string(interval="hour", limit=HOURLY_LIMIT, **{"from": stamp(start)})
        page = field(fetch, f"/sensors/{key}/readings?" + params, "points")
        yield from page
        if len(page) < HOURLY_LIMIT:
            return
        start = parse_time(page[-1]["hour_start"]) + datetime.timedelta(seconds=1)


def raw_readings(fetch: Fetch, key: str, since: datetime.datetime) -> Iterator[Record]:
    """Every raw reading for key from since, newest first, each once."""
    seen = set()
    end = None
    while True:
        params = {"from": stamp(since), "limit": RAW_LIMIT}
        if end is not None:
            params["to"] = end
        page = field(fetch, f"/sensors/{key}/readings?" + query_string(**params), "points")
        fresh = [r for r in page if r["id"] not in seen]
        yield from fresh
        if len(page) < RAW_LIMIT or not fresh:
            return
        seen.update(r["id"] for r in fresh)
        end = page[-1]["read_at"]


def zone_cycles(fetch: Fetch, zone: str, since: datetime.datetime) -> Tuple[List[Record], bool]:
    """The zone's cycles started at or after since, newest first, and whether
    the 500 the controller returns reached back that far."""
    page = field(fetch, "/irrigation/cycles?" + query_string(zone=zone, limit=CYCLE_LIMIT), "cycles")
    kept = [c for c in page if parse_time(c["started_at"]) >= since]
    complete = len(page) < CYCLE_LIMIT or len(kept) < len(page)
    return kept, complete


# ---- rows -------------------------------------------------------------------

def hourly_row(key: str, agg: Record) -> List[Any]:
    return [key] + [agg[c] for c in HOURLY_COLS[1:]]


def raw_row(key: str, reading: Record) -> List[Any]:
    return [key] + [reading[c] for c in RAW_COLS[1:]]


def cycle_row(cycle: Record) -> List[Any]:
    # The duration, moisture, level and abort fields are omitted from the
    # JSON when empty, so they are read with get().
    return [cycle.get(c) for c in CYCLE_COLS]


# ---- the three files --------------------------------------------------------

def write_readings(fetch: Fetch, out: str, since: datetime.datetime) -> Tuple[int, int]:
    """Write hourly.csv and raw.csv. Returns how many rows each got."""
    hours = readings = 0
    hourly_path, raw_path = os.path.join(out, "hourly.csv"), os.path.join(out, "raw.csv")
    with open(hourly_path, "w", newline="") as hourly_file, open(raw_path, "w", newline="") as raw_file:
        hourly_csv, raw_csv = csv.writer(hourly_file), csv.writer(raw_file)
        hourly_csv.writerow(HOURLY_COLS)
        raw_csv.writerow(RAW_COLS)
        for key in sensor_keys(fetch):
            for agg in hourly_aggregates(fetch, key, since):
                hourly_csv.writerow(hourly_row(key, agg))
                hours += 1
            for reading in raw_readings(fetch, key, since):
                raw_csv.writerow(raw_row(key, reading))
                readings += 1
    return hours, readings


def collect_cycles(fetch: Fetch, since: datetime.datetime) -> Tuple[List[Record], List[str]]:
    """Every zone's cycles since the cutoff, newest first, and a warning for
    each zone the cap stopped short."""
    zones = sorted(z["zone_key"] for z in field(fetch, "/irrigation/zones", "zones"))
    cycles, warnings = [], []
    for zone in zones:
        kept, complete = zone_cycles(fetch, zone, since)
        cycles += kept
        if not complete:
            reached = kept[-1]["started_at"]
            warnings.append(f"{zone}: the controller returns at most {CYCLE_LIMIT} cycles, which reach back only to {reached}")
    cycles.sort(key=lambda c: parse_time(c["started_at"]), reverse=True)
    return cycles, warnings


def write_cycles(out: str, cycles: List[Record]) -> None:
    with open(os.path.join(out, "cycles.csv"), "w", newline="") as cycle_file:
        cycle_csv = csv.writer(cycle_file)
        cycle_csv.writerow(CYCLE_COLS)
        for cycle in cycles:
            cycle_csv.writerow(cycle_row(cycle))


def export(
    fetch: Fetch, out: str, days: int, now: Optional[datetime.datetime] = None
) -> Tuple[Dict[str, int], List[str]]:
    """Write the three CSVs to out. Returns (rows written per file, warnings)."""
    since = (now or datetime.datetime.now(datetime.timezone.utc)) - datetime.timedelta(days=days)
    since = since.replace(microsecond=0)
    hours, readings = write_readings(fetch, out, since)
    cycles, warnings = collect_cycles(fetch, since)
    write_cycles(out, cycles)
    return {"hourly": hours, "raw": readings, "cycles": len(cycles)}, warnings


def main(argv: Optional[List[str]] = None) -> None:
    ap = argparse.ArgumentParser(
        description="Pull the rack's readings and watering cycles to CSV.", allow_abbrev=False,
    )
    ap.add_argument("out_dir", nargs="?", help="default readings-export-<today>")
    ap.add_argument("--base", default=BASE, help="API base URL, default %(default)s")
    ap.add_argument("--days", type=int, default=14, help="how many days back, default %(default)s")
    args = ap.parse_args(argv)
    if args.days < 1:
        ap.error("--days must be at least 1")
    try:
        base = check_base(args.base)
    except ValueError as e:
        ap.error(str(e))
    out = args.out_dir or f"readings-export-{datetime.date.today()}"
    os.makedirs(out, exist_ok=True)
    counts, warnings = export(lambda path: fetch_json(base, path), out, args.days)
    for w in warnings:
        print("warning:", w, file=sys.stderr)
    totals = f"{counts['hourly']} hours, {counts['raw']} readings, {counts['cycles']} cycles"
    print(f"wrote {out}/hourly.csv raw.csv cycles.csv ({totals})")


if __name__ == "__main__":
    main()
