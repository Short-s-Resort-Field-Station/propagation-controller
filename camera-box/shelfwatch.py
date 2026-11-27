#!/usr/bin/env python3
"""shelfwatch: the camera box's one job.

Ask the propagation controller what to do, take a picture of each shelf when
one is due, measure it, and post the picture and the measurements back. The
controller decides everything: whether cameras are on, how often, which trays
are where. This box never controls anything.

Runs on the Jetson's own Python 3.6 with no extra packages. The measuring is
done by analyze.py inside the shelfvision container.

    shelfwatch.py --config /etc/shelfwatch.json          run forever
    shelfwatch.py --config /etc/shelfwatch.json --once   one pass, then exit
"""
import argparse
import json
import os
import shutil
import subprocess
import sys
import time
import urllib.error
import urllib.request
import uuid
from datetime import datetime, timezone

HERE = os.path.dirname(os.path.abspath(__file__))
POLL_SECONDS = 30


def log(*parts):
    print(time.strftime("%Y-%m-%d %H:%M:%S"), *parts, flush=True)


def utc_now():
    return datetime.now(timezone.utc)


def stamp(t):
    return t.strftime("%Y-%m-%dT%H:%M:%SZ")


def parse_stamp(s):
    try:
        return datetime.strptime(s, "%Y-%m-%dT%H:%M:%SZ").replace(tzinfo=timezone.utc)
    except (TypeError, ValueError):
        return None


class Box:
    def __init__(self, cfg):
        self.api = cfg["controller"].rstrip("/") + "/api/v1"
        self.token = cfg["token"]
        self.sources = cfg.get("sources", {})
        self.work = cfg.get("work_dir", "/var/lib/shelfwatch")
        self.image = cfg.get("image", "shelfvision:base")
        self.csi = dict({"width": 3264, "height": 2464, "framerate": 21, "warmup_frames": 30, "options": ""}, **cfg.get("csi", {}))
        os.makedirs(self.work, exist_ok=True)
        self.state_file = os.path.join(self.work, "state.json")
        try:
            self.last = json.load(open(self.state_file))
        except (OSError, ValueError):
            self.last = {}

    # ---- talking to the controller ------------------------------------------

    def get_config(self):
        with urllib.request.urlopen(self.api + "/vision/config", timeout=20) as r:
            return json.loads(r.read().decode())

    def post_capture(self, meta, jpeg_path):
        boundary = uuid.uuid4().hex
        parts = [
            ("--" + boundary + "\r\nContent-Disposition: form-data; name=\"meta\"\r\n\r\n").encode() + json.dumps(meta).encode() + b"\r\n",
            ("--" + boundary + "\r\nContent-Disposition: form-data; name=\"image\"; filename=\"shot.jpg\"\r\n"
             "Content-Type: image/jpeg\r\n\r\n").encode() + open(jpeg_path, "rb").read() + b"\r\n",
            ("--" + boundary + "--\r\n").encode(),
        ]
        req = urllib.request.Request(self.api + "/vision/captures", data=b"".join(parts), method="POST", headers={
            "Content-Type": "multipart/form-data; boundary=" + boundary,
            "Authorization": "Bearer " + self.token,
        })
        try:
            with urllib.request.urlopen(req, timeout=60) as r:
                return json.loads(r.read().decode())
        except urllib.error.HTTPError as e:
            raise RuntimeError("controller refused the upload: %s %s" % (e.code, e.read().decode()[:300]))

    # ---- taking a picture ---------------------------------------------------

    def container(self, *args):
        cmd = ["docker", "run", "--rm", "--network", "none", "--user", "%d:%d" % (os.getuid(), os.getgid()),
               "-v", self.work + ":/work", "-v", HERE + ":/app:ro",
               self.image, "python", "/app/analyze.py"] + list(args)
        p = subprocess.run(cmd, stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=300)
        if p.returncode != 0:
            raise RuntimeError("analyze failed: " + p.stderr.decode()[-400:])
        return p.stdout.decode().strip()

    def take(self, key, source, layout_name):
        """Leave a full-size picture at <work>/<key>.jpg."""
        out = os.path.join(self.work, key + ".jpg")
        if os.path.exists(out):
            os.remove(out)
        kind, _, arg = source.partition(":")
        if kind == "csi":
            c = self.csi
            # "csi:0:flip" turns the picture 180 degrees, for a camera mounted upside down.
            num, _, mod = arg.partition(":")
            flip = "nvvidconv flip-method=2 ! video/x-raw(memory:NVMM) ! " if mod == "flip" else ""
            pipeline = ("nvarguscamerasrc sensor-id=%d num-buffers=%d %s ! "
                        "video/x-raw(memory:NVMM),width=%d,height=%d,framerate=%d/1 ! %s"
                        "nvjpegenc quality=92 ! multifilesink location=%s" % (
                            int(num or 0), c["warmup_frames"], c["options"], c["width"], c["height"], c["framerate"], flip, out))
            p = subprocess.run(["gst-launch-1.0", "-e"] + pipeline.split(), stdout=subprocess.PIPE, stderr=subprocess.PIPE, timeout=90)
            if p.returncode != 0 or not os.path.exists(out):
                raise RuntimeError("camera %s gave no picture: %s" % (source, p.stderr.decode()[-300:]))
        elif kind == "sim":
            lose = arg.partition("=")[2] if arg.startswith("lose=") else "0"
            self.container("--synth", "/work/" + key + ".jpg", "--layout", "/work/" + layout_name, "--lose", lose)
        elif kind == "file":
            shutil.copyfile(arg, out)
        else:
            raise RuntimeError("unknown picture source %r for %s" % (source, key))
        return out

    # ---- one camera, one picture --------------------------------------------

    def capture(self, cam):
        key = cam["camera_key"]
        layout_name = key + ".layout.json"
        json.dump(cam.get("layout") or {"trays": []}, open(os.path.join(self.work, layout_name), "w"))
        taken = utc_now()
        self.take(key, self.sources[key], layout_name)
        self.container("--image", "/work/" + key + ".jpg", "--layout", "/work/" + layout_name,
                       "--out", "/work/" + key + ".result.json", "--upload", "/work/" + key + ".upload.jpg")
        result = json.load(open(os.path.join(self.work, key + ".result.json")))
        meta = {"camera_key": key, "captured_at": stamp(taken), "width": result["width"], "height": result["height"],
                "green_pct": result["green_pct"], "trays": result["trays"], "software": result.get("software", "")}
        reply = self.post_capture(meta, os.path.join(self.work, key + ".upload.jpg"))
        self.last[key] = stamp(taken)
        json.dump(self.last, open(self.state_file, "w"))
        found = sum(1 for t in result["trays"] if t["found"])
        log("posted", key, "capture", reply.get("id"), "trays found %d of %d" % (found, len(result["trays"])),
            "batches", [(b["batch_code"], b["with_plant"], b["pots"]) for b in reply.get("batches", [])])

    def due(self, cfg, key, now):
        last = parse_stamp(self.last.get(key))
        asked = parse_stamp(cfg.get("capture_requested_at"))
        if asked and (last is None or last < asked):
            return "asked for"
        if not cfg.get("enabled"):
            return ""
        if cfg.get("only_when_lit") and not cfg.get("lights_on"):
            return ""
        if last is None or (now - last).total_seconds() >= cfg.get("interval_minutes", 15) * 60 - POLL_SECONDS / 2:
            return "due"
        return ""

    def pass_once(self):
        cfg = self.get_config()
        now = utc_now()
        done = 0
        for cam in cfg.get("cameras", []):
            key = cam["camera_key"]
            if key not in self.sources or not cam.get("enabled"):
                continue
            why = self.due(cfg, key, now)
            if not why:
                continue
            try:
                log("taking", key, "(" + why + ")")
                self.capture(cam)
                done += 1
            except Exception as e:  # one camera failing must not stop the others
                log("FAILED", key, str(e))
        return done


def main():
    ap = argparse.ArgumentParser()
    ap.add_argument("--config", default="/etc/shelfwatch.json")
    ap.add_argument("--once", action="store_true")
    args = ap.parse_args()
    box = Box(json.load(open(args.config)))
    log("shelfwatch started; controller", box.api, "cameras", sorted(box.sources))
    while True:
        try:
            box.pass_once()
        except Exception as e:
            log("could not reach the controller:", str(e))
        if args.once:
            return
        time.sleep(POLL_SECONDS)


if __name__ == "__main__":
    sys.exit(main())
