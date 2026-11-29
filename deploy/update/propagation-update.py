#!/usr/bin/env python3
"""Self-updater for Propagation Unit 01 (2026-11-15).

Runs from a root systemd timer every ten minutes. Looks at the newest GitHub
release on its channel (built and tested by .github/workflows/release.yml),
compares its tag to the build stamp the running daemon reports, and if
they differ: waits for an idle rack, downloads the assets, verifies SHA256SUMS,
keeps the previous binaries as *.prev, runs install.sh, and checks health
afterwards. Anything unexpected logs and exits; the next tick tries again.

Channels (2026-11-28, Austin: "Lets set up a testing branch. and keep the
piconium on it"). By default the unit follows the public main builds
(tags build-<sha>). /etc/propagation-controller/update.json can point it at
another repo and tag prefix instead, e.g. the private testing branch:

    {"repo": "Short-s-Resort-Field-Station/propagation-controller-shelf-vision",
     "prefix": "test"}

A private repo needs a read-only token in /etc/propagation-controller/
update.token (root-only). The newest release whose tag is <prefix>-<sha> wins.

Standard library only: the unit has no curl and no git.
"""
import hashlib, io, json, os, re, shutil, subprocess, sys, tarfile, tempfile, time, urllib.error, urllib.request

PUBLIC_REPO = "Short-s-Resort-Field-Station/propagation-controller"
CHANNEL_FILE = "/etc/propagation-controller/update.json"
TOKEN_FILE = "/etc/propagation-controller/update.token"
LOCAL = "http://localhost/api/v1"
OPT = "/opt/propagation-controller"
ASSETS = ("propagationd-linux-amd64", "propagation-watchdog-linux-amd64", "deploy.tar.gz", "SHA256SUMS")
LOCK = "/run/propagation-update.lock"


def log(msg):
    print(msg, flush=True)


def channel():
    """(repo, tag prefix, token or ""). Defaults: public main builds."""
    repo, prefix = PUBLIC_REPO, "build"
    try:
        c = json.load(open(CHANNEL_FILE))
        repo = c.get("repo") or repo
        prefix = c.get("prefix") or prefix
    except (OSError, ValueError):
        pass
    token = ""
    try:
        token = open(TOKEN_FILE).read().strip()
    except OSError:
        pass
    return repo, prefix, token


REPO, PREFIX, TOKEN = channel()
TAG_RE = re.compile(r"^" + re.escape(PREFIX) + r"-([0-9a-f]{7,40})$")


class _NoRedirect(urllib.request.HTTPRedirectHandler):
    def redirect_request(self, req, fp, code, msg, headers, newurl):
        return None


def fetch(url, timeout=60, accept="application/vnd.github+json", auth=True):
    headers = {"User-Agent": "propagation-update/1", "Accept": accept}
    if TOKEN and auth:
        headers["Authorization"] = "Bearer " + TOKEN
    req = urllib.request.Request(url, headers=headers)
    with urllib.request.urlopen(req, timeout=timeout) as r:
        return r.read()


def fetch_asset(asset, timeout=300):
    """A release file. Public: its download link. Private: the API asset URL
    with the token, which answers with a redirect to signed storage; that
    second request must go WITHOUT the token (the storage refuses two kinds
    of authorisation at once)."""
    if not TOKEN:
        return fetch(asset["browser_download_url"], timeout=timeout, accept="application/octet-stream")
    req = urllib.request.Request(asset["url"], headers={"User-Agent": "propagation-update/1",
                                                        "Accept": "application/octet-stream",
                                                        "Authorization": "Bearer " + TOKEN})
    opener = urllib.request.build_opener(_NoRedirect)
    try:
        with opener.open(req, timeout=timeout) as r:
            return r.read()
    except urllib.error.HTTPError as e:
        if e.code in (301, 302, 303, 307, 308) and e.headers.get("Location"):
            return fetch(e.headers["Location"], timeout=timeout, accept="application/octet-stream", auth=False)
        raise


def newest_release():
    """The newest release on this channel's repo whose tag fits the prefix.
    GitHub does not list releases newest first (2026-11-28: it put an older
    test build at the top and the unit sat on it), so sort by publish time."""
    rels = [r for r in json.loads(fetch(f"https://api.github.com/repos/{REPO}/releases?per_page=100"))
            if not r.get("draft") and TAG_RE.match(r.get("tag_name", ""))]
    rels.sort(key=lambda r: r.get("published_at") or r.get("created_at") or "", reverse=True)
    return rels[0] if rels else None


def running_build():
    try:
        h = json.loads(fetch(f"{LOCAL}/health", timeout=10))
        return h.get("build") or "", h.get("status")
    except Exception as e:  # daemon down: still allowed to update (install.sh restarts it)
        log(f"local health unavailable: {e}")
        return "", None


def rack_idle():
    try:
        z = json.loads(fetch(f"{LOCAL}/irrigation/zones", timeout=10))
    except Exception as e:
        log(f"cannot read zones ({e}); treating as idle")
        return True
    busy = [x["zone_key"] for x in z.get("zones", []) if x.get("state") in ("running", "queued")]
    if busy:
        log(f"rack busy ({', '.join(busy)}); deferring")
    return not busy


def main():
    check_only = "--check" in sys.argv
    if os.path.exists(LOCK) and time.time() - os.path.getmtime(LOCK) < 1800:
        log("another update is in progress; exiting")
        return 0
    rel = newest_release()
    if rel is None:
        log(f"no {PREFIX}-<sha> release on {REPO}; nothing to do")
        return 0
    tag = rel.get("tag_name", "")
    m = TAG_RE.match(tag)
    want = m.group(1)
    have, status = running_build()
    have_sha = have.split("-")[0]
    log(f"channel {REPO} ({PREFIX}); release {tag}; running build {have or '(unknown)'} (health {status})")
    if have_sha and (have_sha.startswith(want) or want.startswith(have_sha)):
        log("already on this build")
        return 0
    if check_only:
        log("would update")
        return 0
    if not rack_idle():
        return 0
    assets = {a["name"]: a for a in rel.get("assets", [])}
    missing = [n for n in ASSETS if n not in assets]
    if missing:
        log(f"release is missing assets {missing}; skipping")
        return 0
    open(LOCK, "w").write(str(os.getpid()))
    try:
        with tempfile.TemporaryDirectory(prefix="propagation-update-") as tmp:
            for name in ASSETS:
                data = fetch_asset(assets[name], timeout=300)
                open(os.path.join(tmp, name), "wb").write(data)
            sums = {}
            for line in open(os.path.join(tmp, "SHA256SUMS")):
                parts = line.split()
                if len(parts) == 2:
                    sums[parts[1].lstrip("*")] = parts[0]
            for name in ASSETS[:-1]:
                digest = hashlib.sha256(open(os.path.join(tmp, name), "rb").read()).hexdigest()
                if sums.get(name) != digest:
                    log(f"checksum mismatch for {name}; aborting")
                    return 1
            with tarfile.open(os.path.join(tmp, "deploy.tar.gz")) as tf:
                tf.extractall(tmp, filter="data")
            deploy = os.path.join(tmp, "deploy")
            for name in ("propagationd", "propagation-watchdog"):
                cur = os.path.join(OPT, name)
                if os.path.exists(cur):
                    shutil.copy2(cur, cur + ".prev")
            os.chmod(os.path.join(deploy, "install.sh"), 0o755)
            log(f"installing {tag}")
            r = subprocess.run(["sh", "install.sh", os.path.join(tmp, "propagationd-linux-amd64"),
                                os.path.join(tmp, "propagation-watchdog-linux-amd64")], cwd=deploy,
                               capture_output=True, text=True)
            log(r.stdout.strip())
            if r.returncode != 0:
                log(f"install.sh failed ({r.returncode}): {r.stderr.strip()}")
                return 1
        # Post-install: the new build must answer healthy within 90 s, else roll back.
        for _ in range(18):
            time.sleep(5)
            build, status = running_build()
            if build.split("-")[0] and (build.startswith(want) or want.startswith(build.split("-")[0])) and status == "ok":
                log(f"update complete: running {build}")
                return 0
        log("new build did not come up healthy; rolling back")
        for name in ("propagationd", "propagation-watchdog"):
            prev = os.path.join(OPT, name) + ".prev"
            if os.path.exists(prev):
                shutil.copy2(prev, os.path.join(OPT, name))
        subprocess.run(["systemctl", "restart", "propagationd"])
        return 1
    finally:
        try:
            os.remove(LOCK)
        except OSError:
            pass


if __name__ == "__main__":
    try:
        sys.exit(main())
    except Exception as e:
        log(f"update check failed: {e}")
        sys.exit(0)  # a transient network error must not mark the timer unit failed
