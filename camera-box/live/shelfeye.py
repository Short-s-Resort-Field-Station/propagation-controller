# Shelf camera: straighten the fisheye picture, look straight down on the tray,
# find the pots, and mark what is plant in each. Python 3.6, cv2 4.6, numpy 1.19.
import cv2, numpy as np

W, H = 1632, 1232
F = 760.0 * W / 1632            # equidistant fisheye focal length, found by eye on straight edges
TOP = (700, 950)                # size of the top-down view, 100 px per pot at the front
PLANT_MIN = 0.03                # share of a pot that must be plant to say "has a plant"

_maps = None
def straighten(bgr):
    global _maps
    if _maps is None:
        K = np.array([[F, 0, W / 2], [0, F, H / 2], [0, 0, 1]]); Kn = K.copy(); Kn[0, 0] = Kn[1, 1] = F * 0.55
        _maps = cv2.fisheye.initUndistortRectifyMap(K, np.zeros(4), np.eye(3), Kn, (W, H), cv2.CV_16SC2)
    return cv2.remap(bgr, _maps[0], _maps[1], cv2.INTER_LINEAR)

def homography(quad):
    """quad: front-left, front-right, back-right, back-left of a block 4 pots wide and 3 deep."""
    dst = np.float32([[150, 900], [550, 900], [550, 600], [150, 600]])
    return cv2.getPerspectiveTransform(np.float32(quad), dst)

def find_pots(top):
    """A pot from above is a light, pebbly square inside a dark rim."""
    gray = cv2.cvtColor(top, cv2.COLOR_BGR2GRAY)
    g = np.clip(cv2.GaussianBlur(gray, (0, 0), 4).astype(np.float32), 30, 120)
    tex = cv2.blur(cv2.absdiff(gray, cv2.GaussianBlur(gray, (0, 0), 2)).astype(np.float32), (41, 41))
    lum = cv2.blur(gray.astype(np.float32), (41, 41))
    found = []
    for s in (62, 70, 78, 86, 94):
        b = 9; T = np.full((s + 2 * b, s + 2 * b), 30, np.float32); T[b:-b, b:-b] = 120
        T = cv2.GaussianBlur(T, (0, 0), 4)
        m = cv2.matchTemplate(g, T, cv2.TM_CCOEFF_NORMED)
        pk = (m == cv2.dilate(m, np.ones((31, 31), np.uint8))) & (m > 0.5)
        for y, x in zip(*np.nonzero(pk)):
            cx, cy = x + T.shape[1] // 2, y + T.shape[0] // 2
            if lum[cy, cx] > 62 and tex[cy, cx] > 5.0:
                found.append((float(m[y, x]), int(cx), int(cy), s))
    found.sort(reverse=True); keep = []
    for sc, x, y, s in found:
        if all(abs(x - kx) > 0.6 * max(s, ks) or abs(y - ky) > 0.6 * max(s, ks) for _, kx, ky, ks in keep):
            keep.append((sc, x, y, s))
    # number them like reading a page seen from the front of the shelf: back row first, left to right
    keep.sort(key=lambda p: (round(p[2] / 80.0), p[1]))
    return [dict(x=x, y=y, s=s, score=round(sc, 2)) for sc, x, y, s in keep]

def measure(top, pots):
    """Per pot: which pixels differ from that pot's own potting mix on the green-red axis."""
    lab = cv2.cvtColor(top, cv2.COLOR_BGR2LAB)
    a = cv2.medianBlur(lab[:, :, 1], 5); L = lab[:, :, 0]
    mask = np.zeros(top.shape[:2], np.uint8)
    k = cv2.getStructuringElement(cv2.MORPH_ELLIPSE, (5, 5))
    for p in pots:
        h = int(p["s"] * 0.44)
        y0, y1, x0, x1 = max(0, p["y"] - h), p["y"] + h, max(0, p["x"] - h), p["x"] + h
        pa, pl = a[y0:y1, x0:x1].astype(np.int16), L[y0:y1, x0:x1]
        lit = pl > 70
        if lit.sum() < 50:
            p.update(plant=0.0, green=0.0, red=0.0); continue
        d = pa - int(np.median(pa[lit]))
        green = cv2.morphologyEx(((d < -6) & lit).astype(np.uint8), cv2.MORPH_OPEN, k)
        red = cv2.morphologyEx(((d > 9) & lit).astype(np.uint8), cv2.MORPH_OPEN, k)
        n = float(green.size)
        p.update(green=round(green.sum() / n, 3), red=round(red.sum() / n, 3))
        p["plant"] = round(p["green"] + p["red"], 3)
        mask[y0:y1, x0:x1] = green + 2 * red
    return mask

def draw(top, pots, mask):
    o = top.copy()
    o[mask == 1] = (0.35 * o[mask == 1] + 0.65 * np.array([0, 255, 0])).astype(np.uint8)
    o[mask >= 2] = (0.35 * o[mask >= 2] + 0.65 * np.array([255, 0, 255])).astype(np.uint8)
    for i, p in enumerate(pots):
        has = p["plant"] >= PLANT_MIN; h = p["s"] // 2
        cv2.rectangle(o, (p["x"] - h, p["y"] - h), (p["x"] + h, p["y"] + h), (0, 230, 0) if has else (0, 150, 255), 2)
        t = "%d  %d%%" % (i + 1, round(p["plant"] * 100))
        cv2.putText(o, t, (p["x"] - h + 3, p["y"] - h + 13), 0, 0.4, (0, 0, 0), 3)
        cv2.putText(o, t, (p["x"] - h + 3, p["y"] - h + 13), 0, 0.4, (255, 255, 255), 1)
    return o

if __name__ == "__main__":
    import sys, time
    im = cv2.resize(cv2.imread(sys.argv[1]), (W, H), interpolation=cv2.INTER_AREA)
    t = time.time(); u = straighten(im)
    top = cv2.warpPerspective(u, homography([[650, 873], [1075, 870], [988, 660], [690, 660]]), TOP)
    pots = find_pots(top); t1 = time.time(); mask = measure(top, pots)
    print("%d pots, %d with a plant, find %.2fs measure %.2fs" % (len(pots), sum(p["plant"] >= PLANT_MIN for p in pots), t1 - t, time.time() - t1))
    cv2.imwrite(sys.argv[2], np.hstack([top, draw(top, pots, mask)]))
