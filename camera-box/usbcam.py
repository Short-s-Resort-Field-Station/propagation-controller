"""USB shelf cameras for shelfwatch (2026-11-28).

One UsbCamera per camera runs a capture thread that keeps the newest
finished picture of its tray in memory. shelfwatch takes its timed stills
from it and pushes small copies to the controller as the live view.

Two camera profiles, found by testing on the rack under the grow light:

  lowlight  Arducam 1080P Low Light (IMX291). Too sensitive for the grow
            light even at its shortest exposure. Exposure 1 with the camera's
            own tone curve pulled down (brightness -40, gamma 72) keeps the
            leaves from blowing out. 25 fps makes the light's flicker bands
            drift between frames, and the mean of the last 10 frames smooths
            them. Then, in software: brighten, pin the pot plastic to neutral
            dark and the perlite to neutral white, fade the leftover tint out
            of near-black, and lift dim areas locally (CLAHE).
  flicker   Arducam 8MP (IMX179). Exposure set to one flicker period of the
            120 Hz light (83 x 100 us = 8.3 ms) cancels the banding in the
            sensor; camera tone left alone; no software correction.

Every picture is cropped to the tray (crop = [left, top, right, bottom] as
fractions of the frame) before anything else sees it, so the room and the
people in it stay out of the record and the live view.

Needs numpy and OpenCV: run shelfwatch with ~/vision/venv/bin/python and
OPENBLAS_CORETYPE=ARMV8 on the Jetson.
"""
import collections
import subprocess
import threading
import time

import cv2
import numpy as np

COMMON = ["exposure_auto=1", "backlight_compensation=0", "gain=0", "power_line_frequency=2",
          "white_balance_temperature_auto=1"]
PROFILES = {
    "lowlight": {
        "controls": COMMON + ["exposure_absolute=1", "brightness=-40", "gamma=72", "contrast=32"],
        "fps": 25, "average": 10, "correct": True,
    },
    "flicker": {
        "controls": COMMON + ["exposure_auto_priority=0", "exposure_absolute=83",
                              "brightness=0", "gamma=100", "contrast=32"],
        "fps": 10, "average": 3, "correct": False,
    },
}

LIFT = np.clip(((np.arange(256) / 255.0) ** 0.6) * 255 * 1.15, 0, 255).astype(np.uint8)
# Cropped to the tray there is no room left to show, so near-black can be
# fully neutral (the pots and gaps are black plastic).
SHADOW_LO, SHADOW_HI = 25.0, 75.0


def _measure(img):
    """Dark (pot plastic) and white (perlite) references per channel, BGR."""
    c = img[::3, ::3].reshape(-1, 3).astype(np.float32)
    v = c.max(1)
    s = (v - c.min(1)) / np.maximum(v, 1)
    lum = c.mean(1)
    d = (lum > 18) & (lum < 70)
    w = (v > 120) & (v < 250) & (s < 0.4)
    if d.sum() < 500 or w.sum() < 500:
        return None
    return c[d].mean(0), c[w].mean(0)


class UsbCamera(object):
    def __init__(self, key, device, profile="lowlight", crop=None, width=1280, height=720, log=print):
        if profile not in PROFILES:
            raise ValueError("unknown camera profile %r for %s" % (profile, key))
        self.key, self.device, self.log = key, device, log
        self.p = PROFILES[profile]
        self.width, self.height = int(width), int(height)
        self.crop = crop or [0.0, 0.0, 1.0, 1.0]
        self.lock = threading.Lock()
        self.frame = None          # newest finished, cropped picture (BGR uint8)
        self.frame_at = 0.0
        self.clahe = cv2.createCLAHE(clipLimit=2.5, tileGridSize=(8, 8))
        self.lo = self.hi = None
        self.lastcal = 0.0
        self.stopped = False
        threading.Thread(target=self._run, name="cam-" + key, daemon=True).start()

    # ---- public ------------------------------------------------------------

    def latest(self, max_age=10.0):
        """The newest picture, or None if the camera has gone quiet."""
        with self.lock:
            if self.frame is None or time.time() - self.frame_at > max_age:
                return None
            return self.frame.copy()

    def picture(self, width=None, max_age=10.0):
        """The newest picture, shrunk to width if it is wider."""
        img = self.latest(max_age)
        if img is not None and width and img.shape[1] > width:
            h = int(img.shape[0] * width / float(img.shape[1]))
            img = cv2.resize(img, (int(width), h), interpolation=cv2.INTER_AREA)
        return img

    def jpeg(self, width=None, quality=85, max_age=10.0):
        img = self.picture(width, max_age)
        return encode(img, quality) if img is not None else None


    # ---- capture loop --------------------------------------------------------

    def _controls(self):
        args = ["v4l2-ctl", "-d", self.device]
        for c in self.p["controls"]:
            args += ["-c", c]
        subprocess.call(args, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)

    def _open(self):
        self._controls()
        cap = cv2.VideoCapture(self.device, cv2.CAP_V4L2)
        cap.set(cv2.CAP_PROP_FOURCC, cv2.VideoWriter_fourcc(*"MJPG"))
        cap.set(cv2.CAP_PROP_FRAME_WIDTH, self.width)
        cap.set(cv2.CAP_PROP_FRAME_HEIGHT, self.height)
        cap.set(cv2.CAP_PROP_FPS, self.p["fps"])
        if not cap.isOpened():
            return None
        self._controls()  # the driver resets some controls when the stream opens
        return cap

    def _cropped(self, f):
        h, w = f.shape[:2]
        l, t, r, b = self.crop
        return f[int(t * h):int(b * h), int(l * w):int(r * w)]

    def _finish(self, avg):
        if not self.p["correct"]:
            return np.clip(avg, 0, 255).astype(np.uint8)
        img = cv2.LUT(np.clip(avg, 0, 255).astype(np.uint8), LIFT).astype(np.float32)
        now = time.time()
        if now - self.lastcal > 3 or self.lo is None:
            self.lastcal = now
            r = _measure(img)
            if r is not None:
                if self.lo is None:
                    self.lo, self.hi = r
                else:
                    self.lo = 0.8 * self.lo + 0.2 * r[0]
                    self.hi = 0.8 * self.hi + 0.2 * r[1]
        if self.lo is not None:
            tlo, thi = self.lo.mean(), self.hi.mean()
            img = (img - self.lo) * ((thi - tlo) / np.maximum(self.hi - self.lo, 1)) + tlo
        lum = img.mean(axis=2, keepdims=True)
        img = lum + (img - lum) * np.clip((lum - SHADOW_LO) / (SHADOW_HI - SHADOW_LO), 0, 1)
        out = np.clip(img, 0, 255).astype(np.uint8)
        lab = cv2.cvtColor(out, cv2.COLOR_BGR2LAB)
        lab[:, :, 0] = self.clahe.apply(lab[:, :, 0])
        return cv2.cvtColor(lab, cv2.COLOR_LAB2BGR)

    def _run(self):
        n = self.p["average"]
        while not self.stopped:
            cap = self._open()
            if cap is None:
                self.log("camera", self.key, "would not open at", self.device, "- retrying in 10 s")
                time.sleep(10)
                continue
            self.log("camera", self.key, "open at", self.device)
            buf = collections.deque(maxlen=n)
            acc = None
            last = 0.0
            fails = 0
            while not self.stopped:
                ok, f = cap.read()
                if not ok:
                    fails += 1
                    if fails > 25:  # unplugged or wedged: reopen
                        self.log("camera", self.key, "stopped sending; reopening")
                        break
                    time.sleep(0.1)
                    continue
                fails = 0
                f = self._cropped(f).astype(np.float32)
                if acc is None or acc.shape != f.shape:
                    acc = np.zeros_like(f)
                    buf.clear()
                if len(buf) == n:
                    acc -= buf[0]
                buf.append(f)
                acc += f
                now = time.time()
                if len(buf) < n or now - last < 0.5:
                    continue
                last = now
                done = self._finish(acc / n)
                with self.lock:
                    self.frame, self.frame_at = done, now
            cap.release()
            time.sleep(2)


def encode(img, quality=85):
    ok, buf = cv2.imencode(".jpg", img, [cv2.IMWRITE_JPEG_QUALITY, int(quality)])
    return buf.tobytes() if ok else None
