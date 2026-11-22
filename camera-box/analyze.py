#!/usr/bin/env python3
"""Measure one shelf picture. Runs inside the shelfvision container.

Reads a picture and the camera's tray layout (as served by the controller),
finds each tray, cuts it into pots and measures how green each pot is. Writes
the measurements as JSON and a smaller copy of the picture for upload.

    analyze.py --image shot.jpg --layout layout.json --out result.json --upload small.jpg
    analyze.py --synth shot.jpg --layout layout.json     (make a test picture)
"""
import argparse
import json
import sys
import time

import cv2
import numpy as np

SOFTWARE = "shelfwatch-analyze 1"
CELL = 80            # pixels per pot in the flattened tray
PLANT_MIN_PCT = 3.0  # a pot with at least this much green is counted as a plant
DICT = cv2.aruco.getPredefinedDictionary(cv2.aruco.DICT_APRILTAG_36h11)


def green_mask(bgr):
    """Pixels that are plant-green: excess green on brightness-normalised colour."""
    f = bgr.astype(np.float32)
    total = f.sum(axis=2) + 1e-6
    b, g, r = f[:, :, 0] / total, f[:, :, 1] / total, f[:, :, 2] / total
    exg = 2 * g - r - b
    return (exg > 0.10) & (f[:, :, 1] > 40)


def detect_tags(bgr):
    """AprilTag id -> centre point, in picture pixels."""
    gray = cv2.cvtColor(bgr, cv2.COLOR_BGR2GRAY)
    try:
        corners, ids, _ = cv2.aruco.ArucoDetector(DICT, cv2.aruco.DetectorParameters()).detectMarkers(gray)
    except AttributeError:
        corners, ids, _ = cv2.aruco.detectMarkers(gray, DICT)
    out = {}
    if ids is not None:
        for quad, tag_id in zip(corners, ids.flatten().tolist()):
            out[int(tag_id)] = quad.reshape(4, 2).mean(axis=0)
    return out


def tray_corners(tray, tags, w, h):
    """The tray's four corners in pixels (TL, TR, BR, BL), or None if not found."""
    if tray.get("tags"):
        if any(t not in tags for t in tray["tags"]):
            return None
        return np.array([tags[t] for t in tray["tags"]], dtype=np.float32)
    if tray.get("quad"):
        return np.array([[p[0] * w, p[1] * h] for p in tray["quad"]], dtype=np.float32)
    return None


def measure_tray(bgr, tray, corners):
    rows, cols = int(tray["rows"]), int(tray["cols"])
    dst = np.array([[0, 0], [cols * CELL, 0], [cols * CELL, rows * CELL], [0, rows * CELL]], dtype=np.float32)
    flat = cv2.warpPerspective(bgr, cv2.getPerspectiveTransform(corners, dst), (cols * CELL, rows * CELL))
    mask = green_mask(flat)
    pad = CELL // 10  # ignore the pot rim and a neighbour's overhang
    cells = []
    for r in range(rows):
        for c in range(cols):
            cell = mask[r * CELL + pad:(r + 1) * CELL - pad, c * CELL + pad:(c + 1) * CELL - pad]
            pct = round(float(cell.mean()) * 100, 1)
            cells.append({"n": r * cols + c + 1, "green_pct": pct, "plant": pct >= PLANT_MIN_PCT})
    return cells


def analyze(args):
    bgr = cv2.imread(args.image)
    if bgr is None:
        sys.exit("could not read " + args.image)
    h, w = bgr.shape[:2]
    layout = json.load(open(args.layout))
    trays = layout.get("trays", [])
    tags = detect_tags(bgr) if any(t.get("tags") for t in trays) else {}
    results = []
    for tray in trays:
        corners = tray_corners(tray, tags, w, h)
        if corners is None:
            results.append({"found": False, "cells": []})
        else:
            results.append({"found": True, "cells": measure_tray(bgr, tray, corners)})
    out = {"width": w, "height": h, "green_pct": round(float(green_mask(bgr).mean()) * 100, 1),
           "trays": results, "software": SOFTWARE, "tags_seen": sorted(tags)}
    json.dump(out, open(args.out, "w"))
    if args.upload:
        scale = min(1.0, args.upload_width / float(w))
        small = cv2.resize(bgr, (int(w * scale), int(h * scale)), interpolation=cv2.INTER_AREA) if scale < 1 else bgr
        cv2.imwrite(args.upload, small, [cv2.IMWRITE_JPEG_QUALITY, 85])
    print(json.dumps({"trays_found": sum(1 for r in results if r["found"]), "trays": len(results), "tags_seen": out["tags_seen"]}))


def synth(args):
    """Draw a test picture for the layout: trays, pots, plants, corner tags.

    Plants are placed from a fixed seed so counts stay the same from picture to
    picture; --lose N empties the first N planted pots of every tray.
    """
    w, h = 3264, 2464
    img = np.full((h, w, 3), (62, 70, 78), np.uint8)
    layout = json.load(open(args.layout))
    trays = layout.get("trays", [])
    n = max(1, len(trays))
    for ti, tray in enumerate(trays):
        rows, cols = int(tray["rows"]), int(tray["cols"])
        if tray.get("quad"):
            q = [(p[0] * w, p[1] * h) for p in tray["quad"]]
            x0, y0, x1, y1 = q[0][0], q[0][1], q[2][0], q[2][1]
        else:
            band = h / n
            x0, x1 = w * 0.12, w * 0.88
            y0, y1 = band * ti + band * 0.16, band * (ti + 1) - band * 0.16
        cv2.rectangle(img, (int(x0), int(y0)), (int(x1), int(y1)), (30, 32, 34), -1)
        cw, ch = (x1 - x0) / cols, (y1 - y0) / rows
        rng = np.random.RandomState(1000 + ti)
        lost = 0
        for r in range(rows):
            for c in range(cols):
                cx, cy = int(x0 + (c + 0.5) * cw), int(y0 + (r + 0.5) * ch)
                rad = int(min(cw, ch) * 0.42)
                cv2.circle(img, (cx, cy), rad, (48, 58, 72), -1)
                planted, size = rng.rand() < 0.85, rng.uniform(0.3, 0.8)
                if planted and lost < args.lose:
                    lost += 1
                    continue
                if planted:
                    cv2.circle(img, (cx, cy), int(rad * size), (52, 168, 64), -1)
        if tray.get("tags"):
            side = int(min(cw, ch) * 0.9)
            for tag_id, (px, py) in zip(tray["tags"], [(x0, y0), (x1, y0), (x1, y1), (x0, y1)]):
                try:
                    tag = cv2.aruco.generateImageMarker(DICT, int(tag_id), side)
                except AttributeError:
                    tag = cv2.aruco.drawMarker(DICT, int(tag_id), side)
                b = side // 5
                card = np.full((side + 2 * b, side + 2 * b), 255, np.uint8)
                card[b:b + side, b:b + side] = tag
                half = card.shape[0] // 2
                ax, ay = int(px) - half, int(py) - half
                if ax >= 0 and ay >= 0 and ax + card.shape[1] <= w and ay + card.shape[0] <= h:
                    img[ay:ay + card.shape[0], ax:ax + card.shape[1]] = cv2.cvtColor(card, cv2.COLOR_GRAY2BGR)
    stamp = "SIMULATED PICTURE  " + time.strftime("%Y-%m-%d %H:%M UTC", time.gmtime())
    cv2.putText(img, stamp, (60, h - 60), cv2.FONT_HERSHEY_SIMPLEX, 2.4, (235, 235, 235), 5, cv2.LINE_AA)
    cv2.imwrite(args.synth, img, [cv2.IMWRITE_JPEG_QUALITY, 90])
    print(json.dumps({"synth": args.synth, "trays": len(trays)}))


if __name__ == "__main__":
    p = argparse.ArgumentParser()
    p.add_argument("--image")
    p.add_argument("--layout", required=True)
    p.add_argument("--out")
    p.add_argument("--upload")
    p.add_argument("--upload-width", type=int, default=1640)
    p.add_argument("--synth")
    p.add_argument("--lose", type=int, default=0)
    a = p.parse_args()
    if a.synth:
        synth(a)
    elif a.image and a.out:
        analyze(a)
    else:
        p.error("give --image and --out, or --synth")
