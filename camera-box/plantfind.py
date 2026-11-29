"""Find each plant in a shelf picture (2026-11-28).

Austin: "I would like to see the AI overlay that identifies each plant. Can I
have a UI where I can correct the ai?"

This is colour-based computer vision, not a trained model. It finds leaf
pixels by colour, groups touching leaves into plants and returns one box per
plant. The corrections people make on the Cameras tab are kept with each
picture, so a trained model can learn from them later.

Leaves are found by hue (colour direction in Lab) and colour strength; see
DEFAULTS for the measured ranges. Perlite is nearly colourless, soil is
orange-brown, black plastic is dark: all are left out.

    find_plants(bgr, settings) -> [{"x", "y", "w", "h", "area", "score", "kind"}]
x, y, w, h are fractions of the picture, so the boxes fit any size of it.

Runs on Python 3.6 with numpy and OpenCV 4 (the Jetson's vision venv) and on
anything newer.
"""
import cv2
import numpy as np

DEFAULTS = {
    # Hue is the colour direction in Lab, atan2(b, a) in degrees. Measured on
    # the rack under the grow light (2026-11-28): green and yellow-green
    # leaves 105-130, a pale rosette 118, pink leaves about -33; soil and
    # perlite sit near 75-85 and the bluish pot plastic near -70.
    "green_hue": [98, 165],
    "pink_hue": [-50, 25],
    "min_chroma": 12,    # colour strength floor (ignores grey perlite and shadow)
    "min_light": 55,     # L (0-255) floor: black plastic and deep shadow are not leaves
    # Pink leaves can be fainter than green ones (Shelf 2's low-light camera
    # gives them strength 6-12); they get their own floors.
    "pink_chroma": 12,
    "pink_light": 55,
    "min_area": 0.0008,  # smallest plant, as a share of the picture
    "join": 0.012,       # leaves closer than this share of the width are one plant
}


def leaf_mask(bgr, s):
    lab = cv2.cvtColor(bgr, cv2.COLOR_BGR2LAB).astype(np.float32)
    L, a, b = lab[:, :, 0], lab[:, :, 1] - 128, lab[:, :, 2] - 128
    chroma = np.sqrt(a * a + b * b)
    hue = np.degrees(np.arctan2(b, a))
    ok = (L > s["min_light"]) & (chroma > s["min_chroma"])
    green = ok & (hue >= s["green_hue"][0]) & (hue <= s["green_hue"][1])
    pink = ((L > s["pink_light"]) & (chroma > s["pink_chroma"]) &
            (hue >= s["pink_hue"][0]) & (hue <= s["pink_hue"][1]))
    m = (green | pink).astype(np.uint8) * 255
    return m, green, pink


def find_plants(bgr, settings=None):
    s = dict(DEFAULTS, **(settings or {}))
    h, w = bgr.shape[:2]
    m, green, pink = leaf_mask(bgr, s)
    # Speckle out, then join the leaves of one plant.
    m = cv2.morphologyEx(m, cv2.MORPH_OPEN, np.ones((3, 3), np.uint8))
    k = max(3, int(round(s["join"] * w)) | 1)
    joined = cv2.morphologyEx(m, cv2.MORPH_CLOSE, cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (k, k)))
    n, labels, stats, _ = cv2.connectedComponentsWithStats(joined, connectivity=8)
    out = []
    min_px = s["min_area"] * w * h
    for i in range(1, n):
        x, y, bw, bh, area = stats[i]
        leaf = int(np.count_nonzero(m[y:y + bh, x:x + bw][labels[y:y + bh, x:x + bw] == i]))
        if leaf < min_px:
            continue
        sel = labels[y:y + bh, x:x + bw] == i
        g = int(np.count_nonzero(green[y:y + bh, x:x + bw] & sel))
        p = int(np.count_nonzero(pink[y:y + bh, x:x + bw] & sel))
        # Shape, for telling a grass from a broad-leaved plant: how elongated
        # the leaves are (long side over short side of the tightest rotated
        # rectangle around them) and how much of the box is leaf.
        pts = cv2.findNonZero((m[y:y + bh, x:x + bw] > 0).astype(np.uint8) & sel.astype(np.uint8))
        elong = 1.0
        if pts is not None and len(pts) >= 5:
            (_, _), (rw, rh), _ = cv2.minAreaRect(pts)
            if min(rw, rh) > 0:
                elong = max(rw, rh) / float(min(rw, rh))
        # Score: how much of the box is leaf, and how big the plant is, 0..1.
        fill = leaf / float(bw * bh)
        size = min(1.0, leaf / (min_px * 8.0))
        out.append({
            "x": round(x / float(w), 4), "y": round(y / float(h), 4),
            "w": round(bw / float(w), 4), "h": round(bh / float(h), 4),
            "area": round(leaf / float(w * h), 5),
            "score": round(0.5 * min(1.0, fill * 2) + 0.5 * size, 3),
            "kind": "pink" if p > g else "green",
            "elong": round(min(elong, 50.0), 2),
            "fill": round(min(1.0, leaf / float(bw * bh)), 3),
        })
    out.sort(key=lambda d: (round(d["y"] * 10), d["x"]))
    return out


def draw(bgr, plants, color=(80, 220, 120)):
    """A quick look for testing: boxes on the picture."""
    img = bgr.copy()
    h, w = img.shape[:2]
    for i, p in enumerate(plants):
        x0, y0 = int(p["x"] * w), int(p["y"] * h)
        x1, y1 = int((p["x"] + p["w"]) * w), int((p["y"] + p["h"]) * h)
        c = (180, 120, 255) if p["kind"] == "pink" else color
        cv2.rectangle(img, (x0, y0), (x1, y1), c, 2)
        cv2.putText(img, str(i + 1), (x0 + 3, y0 + 16), cv2.FONT_HERSHEY_SIMPLEX, 0.5, c, 2)
    return img


if __name__ == "__main__":
    import json
    import sys
    src = cv2.imread(sys.argv[1])
    found = find_plants(src, json.loads(sys.argv[3]) if len(sys.argv) > 3 else None)
    if len(sys.argv) > 2:
        cv2.imwrite(sys.argv[2], draw(src, found))
    print(json.dumps({"plants": len(found)}))
