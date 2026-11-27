#!/usr/bin/env python3
# Live view of a shelf camera with what the camera is picking out. Test tool.
import subprocess, threading, time, json, os, urllib.request
from http.server import BaseHTTPRequestHandler, HTTPServer
from socketserver import ThreadingMixIn
import cv2, numpy as np
import shelfeye as E

PORT = 8099
ZONE = "zone_2"
CONTROLLER = "https://shortsfieldstation.org/propagate/api/v1"   # the unit's own port 80 is closed to the LAN
STATE = "/home/anelsen/vision/livesee.json"
QUAD = [[650, 873], [1075, 870], [988, 660], [690, 660]]
PIPE = ("gst-launch-1.0 -q nvarguscamerasrc sensor-id=0 exposurecompensation=-1.0 ! "
        "video/x-raw(memory:NVMM),width=1640,height=1232,framerate=30/1 ! "
        "nvvidconv flip-method=2 ! video/x-raw(memory:NVMM),width=1640,height=1232 ! "
        "videorate ! video/x-raw(memory:NVMM),framerate=8/1 ! nvjpegenc quality=80 ! fdsink fd=1")

frames = {"raw": None, "seen": None, "view": None}
cond = threading.Condition()
data = {"pots": [], "controller": {}, "note": "starting"}
want_find = threading.Event(); want_find.set()

def put(name, jpg):
    with cond:
        frames[name] = jpg; cond.notify_all()

def reader():
    while True:
        p = subprocess.Popen(PIPE.split(" "), stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        buf = b""
        while True:
            chunk = p.stdout.read(65536)
            if not chunk: break
            buf += chunk
            while True:
                a = buf.find(b"\xff\xd8"); b = buf.find(b"\xff\xd9", a + 2) if a >= 0 else -1
                if a < 0 or b < 0: break
                put("raw", buf[a:b + 2]); buf = buf[b + 2:]
        time.sleep(3)

def looker():
    pots = []
    try: pots = json.load(open(STATE))["pots"]; want_find.clear()
    except Exception: pass
    Hm = E.homography(QUAD)
    while True:
        j = frames["raw"]
        if j is None: time.sleep(0.3); continue
        t = time.time()
        im = cv2.imdecode(np.frombuffer(j, np.uint8), cv2.IMREAD_COLOR)
        if im is None: continue
        im = cv2.resize(im, (E.W, E.H), interpolation=cv2.INTER_AREA)
        ok, vj = cv2.imencode(".jpg", cv2.resize(im, (960, 724), interpolation=cv2.INTER_AREA), [cv2.IMWRITE_JPEG_QUALITY, 72])
        put("view", vj.tobytes())
        top = cv2.warpPerspective(E.straighten(im), Hm, E.TOP)
        if want_find.is_set():
            pots = E.find_pots(top); want_find.clear()
            try: json.dump({"pots": pots}, open(STATE, "w"))
            except Exception: pass
        mask = E.measure(top, pots)
        ok, jpg = cv2.imencode(".jpg", E.draw(top, pots, mask), [cv2.IMWRITE_JPEG_QUALITY, 78])
        put("seen", jpg.tobytes())
        data["pots"] = [dict(n=i + 1, plant=p["plant"], green=p["green"], red=p["red"]) for i, p in enumerate(pots)]
        data["with_plant"] = sum(1 for p in pots if p["plant"] >= E.PLANT_MIN)
        data["took"] = round(time.time() - t, 2); data["at"] = time.strftime("%H:%M:%S")
        data["note"] = ""

def controller():
    def get(path):
        r = urllib.request.Request(CONTROLLER + path, headers={"User-Agent": "shelf-camera"})
        return json.loads(urllib.request.urlopen(r, timeout=10).read().decode())
    while True:
        c = {}
        try:
            zones = get("/irrigation/zones")["zones"]
            z = [z for z in zones if z.get("zone_key") == ZONE]
            c["shelf"] = z[0].get("name") if z else ZONE
            c["batches"] = [b for b in get("/batches").get("batches", []) if b.get("zone_key") == ZONE and b.get("status", "active") != "archived"]
            c["lights"] = get("/lighting/status").get("relay_state")
            c["ok"] = True
        except Exception as e:
            c["ok"] = False; c["error"] = str(e)[:120]
        c["checked"] = time.strftime("%H:%M:%S"); data["controller"] = c
        time.sleep(60)

PAGE = open(os.path.join(os.path.dirname(os.path.abspath(__file__)), "livesee.html"), "rb").read()

class Hd(BaseHTTPRequestHandler):
    def log_message(self, *a): pass
    def send(self, body, ctype):
        self.send_response(200); self.send_header("Content-Type", ctype); self.send_header("Cache-Control", "no-store")
        self.end_headers(); self.wfile.write(body)
    def do_POST(self):
        if self.path == "/find": want_find.set()
        self.send(b"{}", "application/json")
    def do_GET(self):
        if self.path == "/": return self.send(PAGE, "text/html; charset=utf-8")
        if self.path == "/data.json": return self.send(json.dumps(data).encode(), "application/json")
        name = self.path.strip("/").split("?")[0]
        if name.endswith(".jpg") and frames.get(name[:-4]) is not None:
            return self.send(frames[name[:-4]], "image/jpeg")
        if name not in frames: self.send_response(404); self.end_headers(); return
        self.send_response(200); self.send_header("Content-Type", "multipart/x-mixed-replace; boundary=f"); self.end_headers()
        last = None
        try:
            while True:
                with cond:
                    cond.wait(5); j = frames[name]
                if j is None or j is last: continue
                last = j
                self.wfile.write(b"--f\r\nContent-Type: image/jpeg\r\nContent-Length: %d\r\n\r\n" % len(j)); self.wfile.write(j); self.wfile.write(b"\r\n")
        except Exception: pass

class S(ThreadingMixIn, HTTPServer): daemon_threads = True
for f in (reader, looker, controller): threading.Thread(target=f, daemon=True).start()
S(("0.0.0.0", PORT), Hd).serve_forever()
