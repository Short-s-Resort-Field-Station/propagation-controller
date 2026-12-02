#!/usr/bin/env python3
"""Self-updater for Propagation Unit 01 (2026-11-15; components 2026-11-30).

Runs from a root systemd timer every ten minutes. For each component (the
controller, and each add-on such as the shelf cameras, docs/ADDONS.md §6) it
looks at the newest GitHub release on that component's channel, compares the
release's commit with the build that is installed, and if they differ: waits
for an idle rack, downloads the assets, verifies SHA256SUMS, runs the
component's own install.sh, checks that component's health afterwards and
rolls back only that component if the check fails. Anything unexpected logs
and moves on; the next tick tries again.

Channels. /etc/propagation-controller/update.json lists the components:

    {"components": [
      {"name": "controller", "repo": "Short-s-Resort-Field-Station/propagation-controller", "prefix": "test"},
      {"name": "vision", "repo": "Short-s-Resort-Field-Station/propagation-vision", "prefix": "build",
       "token_file": "/etc/propagation-controller/vision.token"}]}

The older single-component form still works and means the controller only:

    {"repo": "Short-s-Resort-Field-Station/propagation-controller", "prefix": "test"}

with its token, for a private repo, in /etc/propagation-controller/update.token.
With no file the unit follows the public main builds (tags build-<sha>). The
newest release whose tag is <prefix>-<sha> wins. A component's token_file is
read-only and root-only; the controller falls back to update.token.

The controller. Its release carries the two binaries, deploy.tar.gz and
SHA256SUMS; the running build is /api/v1/health's "build"; the previous
binaries are kept as *.prev and put back on a failed check.

An add-on. Its release carries SHA256SUMS and the files it names; every named
file is downloaded and verified, each *.tar.gz among them is unpacked, and the
install.sh found at the top (a release file, or in an unpacked tarball, at
most two folders down) runs as `sh install.sh <release dir>` from its own
folder, with PROPAGATION_RELEASE_TAG set. Its health is <prefix>/health
through the controller (the prefix from /api/v1/addons); the installed build
is that answer's "build" when it has one, else the tag this updater last
installed. The updater keeps a copy of the installed release under
/var/lib/propagation-update/<name>/ and rolls back by running that copy's
install.sh again.

Standard library only: the unit has no curl and no git.
"""
from __future__ import annotations

import hashlib, json, os, re, shutil, subprocess, sys, tarfile, tempfile, time, urllib.error, urllib.request
from dataclasses import dataclass

PUBLIC_REPO = "Short-s-Resort-Field-Station/propagation-controller"
GITHUB_API = "https://api.github.com"
CHANNEL_FILE = "/etc/propagation-controller/update.json"
TOKEN_FILE = "/etc/propagation-controller/update.token"
LOCAL_ROOT = "http://localhost"
LOCAL = LOCAL_ROOT + "/api/v1"
OPT = "/opt/propagation-controller"
STATE_DIR = "/var/lib/propagation-update"
CONTROLLER = "controller"
ASSETS = ("propagationd-linux-amd64", "propagation-watchdog-linux-amd64", "deploy.tar.gz", "SHA256SUMS")
LOCK = "/run/propagation-update.lock"
LOCK_STALE_SECONDS = 1800  # a lock older than this was left by a run that died
INSTALL_TIMEOUT = 600  # install.sh stops and starts services; minutes, not hours
RESTART_TIMEOUT = 120
HEALTH_CHECKS, HEALTH_INTERVAL = 18, 5  # the new build gets 90 s to answer healthy
BINARIES = ("propagationd", "propagation-watchdog")
NAME_RE = re.compile(r"^[a-z][a-z0-9-]{0,31}$")


def log(msg: str) -> None:
    print(msg, flush=True)


def read_text(path: str) -> str:
    with open(path) as f:
        return f.read()


def write_file(path: str, data: str | bytes, mode: str = "w") -> None:
    with open(path, mode) as f:
        f.write(data)


@dataclass
class Component:
    name: str
    repo: str
    prefix: str = "build"
    token: str = ""

    @property
    def tag_re(self) -> re.Pattern[str]:
        return re.compile(r"^" + re.escape(self.prefix) + r"-([0-9a-f]{7,40})$")

    @property
    def is_controller(self) -> bool:
        return self.name == CONTROLLER


def read_token(path: str) -> str:
    """A token file's contents, or "" when it is missing or unreadable."""
    if not path or not os.path.exists(path):
        return ""
    try:
        return read_text(path).strip()
    except OSError as e:
        log(f"token file {path} unreadable ({e}); fetching without a token")
        return ""


def components() -> list[Component]:
    """The components to keep up to date, from the channel file. No file, or
    one that cannot be read, means the controller on the public main builds;
    the single-component form means the controller on that channel. Entries
    without a valid name and repo, and repeated names, are logged and left
    out."""
    default = Component(CONTROLLER, PUBLIC_REPO, "build", read_token(TOKEN_FILE))
    if not os.path.exists(CHANNEL_FILE):
        return [default]
    try:
        c = json.loads(read_text(CHANNEL_FILE))
        if not isinstance(c, dict):
            raise ValueError("not a JSON object")
    except (OSError, ValueError) as e:
        log(f"channel file {CHANNEL_FILE} unreadable ({e}); following {PUBLIC_REPO} (build)")
        return [default]
    if "components" not in c:
        default.repo = c.get("repo") or default.repo
        default.prefix = c.get("prefix") or default.prefix
        return [default]
    out: list[Component] = []
    for entry in c.get("components") or []:
        name = entry.get("name", "") if isinstance(entry, dict) else ""
        if not NAME_RE.match(name) or not entry.get("repo") or any(x.name == name for x in out):
            log(f"channel file: skipping component {entry!r}")
            continue
        token_file = entry.get("token_file") or (TOKEN_FILE if name == CONTROLLER else "")
        out.append(Component(name, entry["repo"], entry.get("prefix") or "build", read_token(token_file)))
    return out


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    """Refuses to follow a redirect, so it surfaces as an HTTPError that
    fetch_asset follows itself, without the token."""

    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def fetch(url: str, timeout: int = 60, accept: str = "application/vnd.github+json", token: str = "") -> bytes:
    headers = {"User-Agent": "propagation-update/1", "Accept": accept}
    if token:
        headers["Authorization"] = "Bearer " + token
    req = urllib.request.Request(url, headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return r.read()


def fetch_asset(asset: dict[str, str], token: str = "", timeout: int = 300) -> bytes:
    """A release file. Public: its download link. Private: the API asset URL
    with the token, which answers with a redirect to signed storage; that
    second request must go WITHOUT the token (the storage refuses two kinds
    of authorisation at once)."""
    if not token:
        return fetch(asset["browser_download_url"], timeout=timeout, accept="application/octet-stream")
    req = urllib.request.Request(asset["url"], headers={"User-Agent": "propagation-update/1",
                                                        "Accept": "application/octet-stream",
                                                        "Authorization": "Bearer " + token})
    opener = urllib.request.build_opener(_NoRedirect)
    try:
        with opener.open(req, timeout=timeout) as r:
            return r.read()
    except urllib.error.HTTPError as e:
        if e.code in (301, 302, 303, 307, 308) and e.headers.get("Location"):
            return fetch(e.headers["Location"], timeout=timeout, accept="application/octet-stream")
        raise


def pick_newest(releases: list[dict], tag_re: re.Pattern[str]) -> dict | None:
    """The newest non-draft release whose tag fits tag_re, or None. GitHub
    does not list releases newest first, so sort by publish time."""
    rels = [r for r in releases if not r.get("draft") and tag_re.match(r.get("tag_name", ""))]
    rels.sort(key=lambda r: r.get("published_at") or r.get("created_at") or "", reverse=True)
    return rels[0] if rels else None


def newest_release(comp: Component) -> dict | None:
    """The newest release on this component's repo whose tag fits its prefix."""
    return pick_newest(json.loads(fetch(f"{GITHUB_API}/repos/{comp.repo}/releases?per_page=100", token=comp.token)),
                       comp.tag_re)


def same_build(build: str, want: str) -> bool:
    """Whether a running build stamp (<sha>-<UTC minute>) is the release's
    commit <want>. Either may be the longer form of the sha."""
    sha = build.split("-")[0]
    return bool(sha) and (sha.startswith(want) or want.startswith(sha))


def parse_sums(text: str) -> dict[str, str]:
    """SHA256SUMS lines ("<digest>  <name>" or "<digest> *<name>") as a dict."""
    sums = {}
    for line in text.splitlines():
        parts = line.split()
        if len(parts) == 2:
            sums[parts[1].lstrip("*")] = parts[0]
    return sums


def sha256_of(path: str) -> str:
    with open(path, "rb") as f:
        return hashlib.sha256(f.read()).hexdigest()


def rack_idle() -> bool:
    try:
        z = json.loads(fetch(f"{LOCAL}/irrigation/zones", timeout=10))
    except Exception as e:
        log(f"cannot read zones ({e}); treating as idle")
        return True
    busy = [x["zone_key"] for x in z.get("zones", []) if x.get("state") in ("running", "queued")]
    if busy:
        log(f"rack busy ({', '.join(busy)}); deferring")
    return not busy


# ---- the controller ---------------------------------------------------------

def running_build() -> tuple[str, str | None]:
    try:
        h = json.loads(fetch(f"{LOCAL}/health", timeout=10))
        return h.get("build") or "", h.get("status")
    except Exception as e:  # daemon down: still allowed to update (install.sh restarts it)
        log(f"local health unavailable: {e}")
        return "", None


def download_verified(tmp: str, assets: dict[str, dict], token: str = "") -> bool:
    """Download every controller release file into tmp and check each
    against SHA256SUMS. False (logged) on a mismatch."""
    for name in ASSETS:
        write_file(os.path.join(tmp, name), fetch_asset(assets[name], token, timeout=300), "wb")
    sums = parse_sums(read_text(os.path.join(tmp, "SHA256SUMS")))
    for name in ASSETS[:-1]:
        if sums.get(name) != sha256_of(os.path.join(tmp, name)):
            log(f"checksum mismatch for {name}; aborting")
            return False
    return True


def run_install(tmp: str, tag: str) -> bool:
    """Unpack deploy.tar.gz, keep the installed binaries as *.prev and run
    install.sh on the downloaded ones. False (logged) if install.sh fails."""
    with tarfile.open(os.path.join(tmp, "deploy.tar.gz")) as tf:
        tf.extractall(tmp, filter="data")
    deploy = os.path.join(tmp, "deploy")
    for name in BINARIES:
        cur = os.path.join(OPT, name)
        if os.path.exists(cur):
            shutil.copy2(cur, cur + ".prev")
    log(f"installing {tag}")
    r = subprocess.run(["sh", "install.sh", os.path.join(tmp, "propagationd-linux-amd64"),
                        os.path.join(tmp, "propagation-watchdog-linux-amd64")], cwd=deploy,
                       capture_output=True, text=True, timeout=INSTALL_TIMEOUT)
    log(r.stdout.strip())
    if r.returncode != 0:
        log(f"install.sh failed ({r.returncode}): {r.stderr.strip()}")
        return False
    return True


def came_up_healthy(want: str, before: str | None = None) -> bool:
    """Whether the new controller build answers healthy within the window.

    `before` is the health the unit reported before the install. A unit that
    was already "degraded" (a sensor bus or relay board down: a hardware
    fault a new build cannot cure) counts as up when the new build answers
    "degraded" too. Otherwise the update would be rolled back and tried again
    every ten minutes, restarting the daemon twice each time, for as long as
    the fault lasted."""
    for _ in range(HEALTH_CHECKS):
        time.sleep(HEALTH_INTERVAL)
        build, status = running_build()
        if not same_build(build, want):
            continue
        if status == "ok":
            log(f"update complete: running {build}")
            return True
        if status == "degraded" and before == "degraded":
            log(f"update complete: running {build}; the unit is degraded, as it was before the update")
            return True
    return False


def roll_back() -> None:
    """Put the *.prev binaries back and restart the daemon."""
    log("new build did not come up healthy; rolling back")
    for name in BINARIES:
        prev = os.path.join(OPT, name) + ".prev"
        if os.path.exists(prev):
            shutil.copy2(prev, os.path.join(OPT, name))
    subprocess.run(["systemctl", "restart", "propagationd"], timeout=RESTART_TIMEOUT)


def installed_controller(comp: Component) -> str:
    have, status = running_build()
    log(f"[{comp.name}] running build {have or '(unknown)'} (health {status})")
    return have


def install_controller(comp: Component, rel: dict, want: str) -> int:
    tag = rel.get("tag_name", "")
    assets = {a["name"]: a for a in rel.get("assets", [])}
    missing = [n for n in ASSETS if n not in assets]
    if missing:
        log(f"[{comp.name}] release is missing assets {missing}; skipping")
        return 0
    _, before = running_build()
    with tempfile.TemporaryDirectory(prefix="propagation-update-") as tmp:
        if not download_verified(tmp, assets, comp.token) or not run_install(tmp, tag):
            return 1
    # Post-install: the new build must answer healthy in time, else roll back.
    if came_up_healthy(want, before):
        return 0
    roll_back()
    return 1


# ---- an add-on --------------------------------------------------------------

def addon_prefix(name: str) -> str:
    """The add-on's URL prefix as the controller serves it, from
    /api/v1/addons; /api/v1/<name> when the controller cannot say."""
    try:
        for a in json.loads(fetch(f"{LOCAL}/addons", timeout=10)).get("addons", []):
            if a.get("name") == name and a.get("prefix"):
                return a["prefix"]
    except Exception as e:
        log(f"[{name}] cannot read the add-on list ({e})")
    return f"/api/v1/{name}"


def addon_health(name: str) -> tuple[int, dict]:
    """(HTTP status, JSON body or {}) of <prefix>/health through the
    controller. Status 0 when nothing answered."""
    url = LOCAL_ROOT + addon_prefix(name) + "/health"
    try:
        body = fetch(url, timeout=10, accept="application/json")
        try:
            data = json.loads(body)
        except ValueError:
            data = {}
        return 200, data if isinstance(data, dict) else {}
    except urllib.error.HTTPError as e:
        return e.code, {}
    except Exception:
        return 0, {}


def state_dir(name: str) -> str:
    return os.path.join(STATE_DIR, name)


def recorded_tag(name: str) -> str:
    try:
        return read_text(os.path.join(state_dir(name), "installed")).strip()
    except OSError:
        return ""


def installed_addon(comp: Component) -> str:
    """The add-on's installed build: its health's "build", else the sha of
    the tag this updater last installed, else "" (not installed)."""
    status, data = addon_health(comp.name)
    if data.get("build"):
        have = str(data["build"])
    else:
        m = comp.tag_re.match(recorded_tag(comp.name))
        have = m.group(1) if m else ""
    log(f"[{comp.name}] installed build {have or '(unknown)'} (health {status or 'no answer'})")
    return have


def download_addon(tmp: str, comp: Component, assets: dict[str, dict]) -> bool:
    """SHA256SUMS and every file it names, each verified. False (logged) on
    a missing file or a mismatch."""
    if "SHA256SUMS" not in assets:
        log(f"[{comp.name}] release has no SHA256SUMS; skipping")
        return False
    sums_text = fetch_asset(assets["SHA256SUMS"], comp.token)
    write_file(os.path.join(tmp, "SHA256SUMS"), sums_text, "wb")
    sums = parse_sums(sums_text.decode())
    if not sums:
        log(f"[{comp.name}] SHA256SUMS names no files; skipping")
        return False
    for name, digest in sums.items():
        if "/" in name or name.startswith(".") or name not in assets:
            log(f"[{comp.name}] SHA256SUMS names {name!r}, which the release does not carry; skipping")
            return False
        path = os.path.join(tmp, name)
        write_file(path, fetch_asset(assets[name], comp.token), "wb")
        if sha256_of(path) != digest:
            log(f"[{comp.name}] checksum mismatch for {name}; aborting")
            return False
    return True


def find_install_sh(release: str) -> str | None:
    """install.sh at the top of the release dir, or at most two folders down
    (inside an unpacked tarball). Shallowest first."""
    for depth in range(3):
        for root, dirs, files in os.walk(release):
            dirs.sort()
            if root[len(release):].count(os.sep) == depth and "install.sh" in files:
                return os.path.join(root, "install.sh")
    return None


def unpack(release: str) -> None:
    for name in sorted(os.listdir(release)):
        if name.endswith(".tar.gz") or name.endswith(".tgz"):
            with tarfile.open(os.path.join(release, name)) as tf:
                tf.extractall(release, filter="data")


def run_addon_install(comp: Component, release: str, tag: str) -> bool:
    """Run the release's own install.sh. False (logged) if there is none or
    it fails."""
    script = find_install_sh(release)
    if not script:
        log(f"[{comp.name}] {tag} has no install.sh; skipping")
        return False
    log(f"[{comp.name}] installing {tag}")
    env = dict(os.environ, PROPAGATION_RELEASE_TAG=tag)
    r = subprocess.run(["sh", "install.sh", release], cwd=os.path.dirname(script), env=env,
                       capture_output=True, text=True, timeout=INSTALL_TIMEOUT)
    log(r.stdout.strip())
    if r.returncode != 0:
        log(f"[{comp.name}] install.sh failed ({r.returncode}): {r.stderr.strip()}")
        return False
    return True


def addon_came_up(comp: Component, want: str) -> bool:
    """Whether the add-on answers 200 on <prefix>/health within the window,
    with this build if its answer names one."""
    for _ in range(HEALTH_CHECKS):
        time.sleep(HEALTH_INTERVAL)
        status, data = addon_health(comp.name)
        if status == 200 and (not data.get("build") or same_build(str(data["build"]), want)):
            log(f"[{comp.name}] update complete")
            return True
    return False


def keep_release(comp: Component, release: str, tag: str) -> None:
    """Keep the installed release for the next rollback, and its tag."""
    d = state_dir(comp.name)
    os.makedirs(d, mode=0o700, exist_ok=True)
    cur = os.path.join(d, "current")
    shutil.rmtree(cur, ignore_errors=True)
    shutil.copytree(release, cur, symlinks=True)
    write_file(os.path.join(d, "installed"), tag + "\n")


def roll_back_addon(comp: Component) -> None:
    """Install the kept release again, if there is one."""
    cur = os.path.join(state_dir(comp.name), "current")
    tag = recorded_tag(comp.name)
    if not os.path.isdir(cur) or not tag:
        log(f"[{comp.name}] new build did not come up healthy; no earlier release kept to roll back to")
        return
    log(f"[{comp.name}] new build did not come up healthy; rolling back to {tag}")
    if not run_addon_install(comp, cur, tag):
        log(f"[{comp.name}] rollback to {tag} failed")


def install_addon(comp: Component, rel: dict, want: str) -> int:
    tag = rel.get("tag_name", "")
    assets = {a["name"]: a for a in rel.get("assets", [])}
    with tempfile.TemporaryDirectory(prefix=f"propagation-update-{comp.name}-") as tmp:
        if not download_addon(tmp, comp, assets):
            return 1
        unpack(tmp)
        if not run_addon_install(comp, tmp, tag):
            roll_back_addon(comp)
            return 1
        if addon_came_up(comp, want):
            keep_release(comp, tmp, tag)
            return 0
    roll_back_addon(comp)
    return 1


# ---- the run ----------------------------------------------------------------

def remove_lock() -> None:
    try:
        os.remove(LOCK)
    except OSError as e:
        log(f"could not remove {LOCK}: {e}")


def update_component(comp: Component, check_only: bool) -> int:
    """Bring one component to its channel's newest release. 0 when there
    was nothing to do or it went well, 1 when an install failed."""
    rel = newest_release(comp)
    if rel is None:
        log(f"[{comp.name}] no {comp.prefix}-<sha> release on {comp.repo}; nothing to do")
        return 0
    tag = rel.get("tag_name", "")
    want = comp.tag_re.match(tag).group(1)
    log(f"[{comp.name}] channel {comp.repo} ({comp.prefix}); release {tag}")
    have = installed_controller(comp) if comp.is_controller else installed_addon(comp)
    if same_build(have, want):
        log(f"[{comp.name}] already on this build")
        return 0
    if check_only:
        log(f"[{comp.name}] would update")
        return 0
    if not rack_idle():
        return 0
    return install_controller(comp, rel, want) if comp.is_controller else install_addon(comp, rel, want)


def main() -> int:
    check_only = "--check" in sys.argv
    if os.path.exists(LOCK) and time.time() - os.path.getmtime(LOCK) < LOCK_STALE_SECONDS:
        log("another update is in progress; exiting")
        return 0
    if not check_only:
        write_file(LOCK, str(os.getpid()))
    rc = 0
    try:
        for comp in components():
            # One component's network error or failed install leaves the
            # others to be checked.
            try:
                rc = max(rc, update_component(comp, check_only))
            except Exception as e:
                log(f"[{comp.name}] update check failed: {e}")
        return rc
    finally:
        if not check_only:
            remove_lock()


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:
        log(f"update check failed: {e}")
        sys.exit(0)  # a transient network error must not mark the timer unit failed
