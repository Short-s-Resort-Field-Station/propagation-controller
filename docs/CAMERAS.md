# Shelf cameras

A camera box on the network (a Jetson Nano) photographs the shelves, measures
every pot, and posts the picture and the measurements to the controller. The
controller keeps the pictures, turns pots into per-batch numbers, raises
alerts, and serves the Cameras tab. Added 2026-11-21.

Status: built and tested against the simulator with simulated pictures. It has
not run against real cameras or the real unit.

## Rules

- The camera box is advisory. Nothing in this feature touches a relay.
- A camera count never overwrites a batch's recorded count. The Cameras tab
  shows both, and a Grower can log the camera's count as a "counted" line.
- The controller is the source of truth: whether cameras are on, how often,
  tray layouts and alert thresholds are all kept here and edited only on the
  Cameras tab. The camera box reads them every 30 seconds.
- Reads are public like the rest of the unit, so the shelf pictures are public.
  Who acknowledged an alert is shown only to signed-in people. The list of
  camera boxes is Steward-only.

## Who can do what

| Action | Role |
|---|---|
| See pictures, counts, alerts | anyone |
| Take a picture now, acknowledge an alert, log a camera count | Grower |
| Cameras, tray layouts, settings, camera-box tokens | Steward |
| Post a capture | a camera box with its token (or a signed-in Grower) |

## Setting it up

1. On the Cameras tab, as a Steward: add a camera (key such as `shelf-1`),
   choose its shelf, and describe each tray: rows, pots per row, how the camera
   finds it, and which pots belong to which batch.
2. Under Camera boxes, make a token. It is shown once.
3. On the Jetson, write `/etc/shelfwatch.json` from
   `camera-box/shelfwatch.example.json` with the controller address, the token,
   and which camera port feeds each camera key. Then
   `sudo systemctl enable --now shelfwatch`.

### Finding a tray

- **Four corner tags.** Print four AprilTags (family 36h11) and fix one at
  each corner of the tray. The centre of each tag is taken as the corner of
  the pot grid. Enter the four tag numbers in the order top left, top right,
  bottom right, bottom left.
- **Four fixed points.** Enter the corners as fractions of the picture. This
  needs no tags but breaks if the camera or tray moves.

Pots are numbered from 1, left to right, then top to bottom. A block of pots
("pots 1 to 16 are M-07") is counted as that batch.

## Alerts

| Alert | Raised when | Setting |
|---|---|---|
| Fewer plants | the two newest pictures both show N fewer plants than the best of the three before | `plants_lost_alert` |
| Less green | a batch's green cover is down by X% from a day earlier | `green_drop_pct` |
| Camera silent | an enabled camera has sent nothing for M minutes while the lights were on that long | `silent_minutes` |

An alert closes by itself when the condition clears. Each new alert writes a
`vision_alert` event and sends a phone push in the "Shelf cameras" category.

## How a pot is measured

`camera-box/analyze.py` flattens each tray to a grid, ignores the outer tenth
of each pot, and counts the share of pixels that are plant-green (excess green
on brightness-normalised colour). A pot with at least 3% green counts as
having a plant. It does not correct lens distortion yet, which will matter
for the wide lenses.

## Storage

Pictures are JPEGs under `<data-dir>/vision/<camera>/<date>/`. Every picture
is kept for `keep_days`; after that one picture a day per camera is kept. The
numbers are kept for good.

## API (`/api/v1`)

`GET /vision` · `GET /vision/config` (camera box) · `POST /vision/captures`
(multipart: `meta` JSON, `image` JPEG) · `GET /vision/captures?camera=` ·
`GET /vision/captures/{id}` · `GET /vision/captures/{id}/image` ·
`GET /vision/series?camera=&batch=` · `GET /vision/alerts` ·
`POST /vision/alerts/{id}/ack` · `POST /vision/capture-now` ·
`PUT|DELETE /vision/cameras/{key}` · `GET|POST /vision/devices` ·
`DELETE /vision/devices/{id}` · settings key `vision` on `PUT /settings`.
