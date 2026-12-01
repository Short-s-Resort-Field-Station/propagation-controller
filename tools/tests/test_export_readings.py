"""export_readings against the controller's real JSON shapes and limits."""
import csv
import datetime
import os
import urllib.parse

import pytest

import export_readings as ex

NOW = datetime.datetime(2026, 11, 30, 12, 0, 0, tzinfo=datetime.timezone.utc)
UTC = datetime.timezone.utc


def iso(t):
    return t.strftime("%Y-%m-%dT%H:%M:%S.%fZ").replace(".000000Z", "Z")


class FakeController:
    """Serves readings, aggregates and cycles with the same caps and order as
    internal/storage: raw newest first, at most 5000, to inclusive; hourly
    oldest first, at most 8760; cycles newest first, at most 500, no time
    filter."""

    def __init__(self, readings, hours, cycles, zones, sensor_keys=()):
        self.readings, self.hours, self.cycles, self.zones = readings, hours, cycles, zones
        self.sensor_keys = list(sensor_keys)
        self.calls = []

    def __call__(self, path):
        self.calls.append(path)
        parsed = urllib.parse.urlparse(path)
        q = {k: v[0] for k, v in urllib.parse.parse_qs(parsed.query).items()}
        if parsed.path == "/sensors":
            # One device per key here; the real list groups measurements by device.
            return {"sensors": [{"device_key": k, "measurements": [{"sensor_key": k}]} for k in self.sensor_keys],
                    "bus": {}}
        if parsed.path == "/irrigation/zones":
            return {"zones": [{"zone_key": z} for z in self.zones]}
        if parsed.path == "/irrigation/cycles":
            limit = int(q["limit"])
            limit = 100 if limit <= 0 or limit > 500 else limit
            rows = sorted((c for c in self.cycles if c["zone_key"] == q["zone"]), key=lambda c: c["started_at"], reverse=True)
            return {"cycles": rows[:limit]}
        key = parsed.path.split("/")[2]
        frm = ex.parse_time(q["from"])
        if q.get("interval") == "hour":
            limit = int(q["limit"])
            limit = 720 if limit <= 0 or limit > 8760 else limit
            rows = [h for h in self.hours if ex.parse_time(h["hour_start"]) >= frm]
            return {"points": rows[:limit]}
        limit = int(q["limit"])
        limit = 1000 if limit <= 0 or limit > 5000 else limit
        to = ex.parse_time(q["to"]) if "to" in q else None
        rows = [r for r in self.readings if r["sensor_key"] == key and ex.parse_time(r["read_at"]) >= frm
                and (to is None or ex.parse_time(r["read_at"]) <= to)]
        rows.sort(key=lambda r: (r["read_at"], r["id"]), reverse=True)
        return {"points": rows[:limit]}


def readings(key, n, every_seconds, start_id=1):
    """n readings for key, newest at NOW, every_seconds apart, two sharing
    each timestamp boundary now and then."""
    out = []
    for i in range(n):
        step = i - 1 if i % 1000 == 999 else i  # every 1000th shares the previous reading's time
        t = NOW - datetime.timedelta(seconds=every_seconds * step)
        out.append({"id": start_id + i, "sensor_key": key, "value": float(i), "unit": "%", "quality": "ok", "read_at": iso(t)})
    return out


def read_csv(path):
    with open(path, newline="") as f:
        return list(csv.reader(f))


def test_parse_time_forms():
    assert ex.parse_time("2026-11-30T12:00:00Z") == NOW
    assert ex.parse_time("2026-11-30T12:00:00.123456789Z") == NOW.replace(microsecond=123456)
    assert ex.parse_time("2026-11-30T06:00:00.5-06:00") == NOW.replace(microsecond=500000)


def test_hourly_row_uses_api_field_names():
    agg = {
        "sensor_key": "k", "hour_start": "2026-11-30T11:00:00Z", "min_value": 1.0, "max_value": 3.0,
        "avg_value": 2.0, "sample_count": 60, "unit": "%",
    }
    assert ex.HOURLY_COLS == ["sensor_key", "hour_start", "min_value", "avg_value", "max_value", "sample_count"]
    assert ex.hourly_row("k", agg) == ["k", "2026-11-30T11:00:00Z", 1.0, 2.0, 3.0, 60]


def test_raw_export_pages_past_the_cap(tmp_path, monkeypatch):
    data = readings("soil_zone_1_moisture", 12345, 60)  # about 8.6 days at one a minute
    old = readings("soil_zone_1_moisture", 10, 60, start_id=100000)
    for r in old:  # older than the window
        r["read_at"] = iso(NOW - datetime.timedelta(days=20))
    fake = FakeController(data + old, [], [], [], ["soil_zone_1_moisture"])
    counts, warnings = ex.export(fake, str(tmp_path), 14, now=NOW)
    rows = read_csv(tmp_path / "raw.csv")
    assert rows[0] == ex.RAW_COLS
    assert counts["raw"] == len(rows) - 1 == 12345
    assert len({r[1] + r[2] for r in rows[1:]}) == 12345  # each reading once
    assert sum(1 for c in fake.calls if "interval" not in c and "readings" in c) == 3


def test_hourly_export_pages_and_covers_the_window(tmp_path, monkeypatch):
    monkeypatch.setattr(ex, "HOURLY_LIMIT", 100)
    start = NOW - datetime.timedelta(days=14)
    hours = [
        {
            "sensor_key": "k", "hour_start": iso(start.replace(minute=0) + datetime.timedelta(hours=h)),
            "min_value": 1.0, "max_value": 2.0, "avg_value": 1.5, "sample_count": 60, "unit": "%",
        }
        for h in range(1, 14 * 24)
    ]
    fake = FakeController([], hours, [], [], ["k"])
    counts, _ = ex.export(fake, str(tmp_path), 14, now=NOW)
    rows = read_csv(tmp_path / "hourly.csv")
    assert counts["hourly"] == len(hours) == len(rows) - 1
    assert all(cell != "" for row in rows for cell in row)


def cycle(zone, started, n):
    return {"id": n, "zone_key": zone, "started_at": iso(started), "trigger_type": "moisture", "result": "completed"}


def test_cycles_cover_days_per_zone_and_skip_older(tmp_path, monkeypatch):
    every_six_hours = [cycle("zone_1", NOW - datetime.timedelta(hours=6 * i), i) for i in range(100)]
    daily = [cycle("zone_2", NOW - datetime.timedelta(hours=1, days=i), 1000 + i) for i in range(30)]
    cycles = every_six_hours + daily
    fake = FakeController([], [], cycles, ["zone_2", "zone_1"])
    counts, warnings = ex.export(fake, str(tmp_path), 14, now=NOW)
    rows = read_csv(tmp_path / "cycles.csv")
    assert rows[0] == ex.CYCLE_COLS
    # zone_1: every 6 h, 0 to 336 h back inclusive, is 57; zone_2: daily at
    # 1 h past each day, 0 to 13 days back, is 14.
    assert counts["cycles"] == 57 + 14 == len(rows) - 1
    started = [ex.parse_time(r[1]) for r in rows[1:]]
    assert started == sorted(started, reverse=True)
    assert warnings == []
    assert rows[1][ex.CYCLE_COLS.index("ended_at")] == ""  # omitted field stays blank


def test_cycles_warn_when_the_cap_stops_short(tmp_path, monkeypatch):
    cycles = [cycle("zone_1", NOW - datetime.timedelta(minutes=30 * i), i) for i in range(800)]
    fake = FakeController([], [], cycles, ["zone_1"])
    counts, warnings = ex.export(fake, str(tmp_path), 14, now=NOW)
    assert counts["cycles"] == 500
    assert len(warnings) == 1 and "zone_1" in warnings[0]


def test_bad_arguments_are_refused(monkeypatch, tmp_path):
    def no_export(*a, **k):
        raise AssertionError("exported")
    monkeypatch.setattr(ex, "export", no_export)
    monkeypatch.chdir(tmp_path)
    for argv in (["--day", "7"], ["--dyas", "7"], ["--days", "x"], ["--days", "0"], ["--base"]):
        with pytest.raises(SystemExit):
            ex.main(argv)
    assert list(tmp_path.iterdir()) == []


@pytest.mark.parametrize("base", ["file:///etc", "ftp://x", "localhost/propagate/api/v1"])
def test_base_must_be_http(base, monkeypatch, tmp_path):
    monkeypatch.chdir(tmp_path)
    with pytest.raises(SystemExit):
        ex.main(["--base", base])
    assert list(tmp_path.iterdir()) == []


def test_check_base_trims_slash():
    assert ex.check_base("http://localhost/propagate/api/v1/") == "http://localhost/propagate/api/v1"


def test_sensor_keys_come_from_the_controller():
    reply = {"sensors": [
        {"device_key": "soil_zone_1", "measurements": [
            {"sensor_key": "soil_zone_1_moisture"},
            {"sensor_key": "soil_zone_1_ec"},
        ]},
        {"device_key": "reservoir_level", "measurements": [{"sensor_key": "reservoir_level_level_cm"}]},
    ]}
    assert ex.sensor_keys(lambda path: reply) == ["soil_zone_1_moisture", "soil_zone_1_ec", "reservoir_level_level_cm"]


def test_a_reply_missing_its_field_stops_the_export(tmp_path):
    def fetch(path):
        return {"error": "database locked"} if path == "/sensors" else {}

    with pytest.raises(SystemExit) as e:
        ex.export(fetch, str(tmp_path), 14, now=NOW)
    assert "/sensors" in str(e.value) and "'sensors'" in str(e.value)


GO_CAPS = [
    ("internal/storage/repo_aggregates.go", "HOURLY_LIMIT"),
    ("internal/storage/repo_readings.go", "RAW_LIMIT"),
    ("internal/storage/repo_cycles.go", "CYCLE_LIMIT"),
]


@pytest.mark.parametrize("go_file,name", GO_CAPS)
def test_page_sizes_match_the_controllers_caps(go_file, name):
    """Each page size is the largest limit the Go list accepts; a change there
    must be made here too."""
    repo = os.path.dirname(os.path.dirname(os.path.dirname(os.path.abspath(__file__))))
    with open(os.path.join(repo, go_file)) as f:
        source = f.read()
    assert f"limit > {getattr(ex, name)} " in source
