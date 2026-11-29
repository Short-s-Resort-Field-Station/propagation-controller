# Shelf cameras

A camera box on the network (a Jetson Nano) photographs the shelves, measures
every pot, and posts the picture and the measurements to the controller. The
controller keeps the pictures, turns pots into per-batch numbers, raises
alerts, and serves the Cameras tab. Added 2026-11-21.

Status (2026-11-28): two real USB cameras (Shelf 2, Shelf 3) run on the Jetson
and were tested end to end against the simulator: live views, timed stills,
the Cameras tab. Not yet on the real unit.

## Rules

- The camera box is advisory. Nothing in this feature touches a relay.
- A camera count never overwrites a batch's recorded count. The Cameras tab
  shows both, and a Grower can log the camera's count as a "counted" line.
- The controller is the source of truth: whether cameras are on, how often,
  tray layouts and alert thresholds are all kept here and edited only on the
  Cameras tab. The camera box reads them every 30 seconds.
- Reads are public like the rest of the unit, so the shelf pictures and live
  views are public. Every picture is cropped to its tray on the camera box
  before it leaves (Austin, 2026-11-28), so the room and people stay out.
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

## Live views

The camera box pushes a small JPEG (960 px wide) of each tray to
`PUT /vision/live/{camera}` with its token. The controller keeps only the
newest frame per camera, in memory: nothing is written to disk or the
database. `GET /vision/live/{camera}` serves it to anyone. Each upload's reply
says whether someone looked at that camera in the last 20 seconds; the box
sends every 2 seconds while someone is watching and every 10 seconds
otherwise. The Cameras tab shows Live and Record for each camera.

## USB cameras (camera-box/usbcam.py)

Each USB camera has a profile, found by testing under the grow light:

| Profile | Camera | What it does |
|---|---|---|
| `lowlight` | Arducam 1080P Low Light (IMX291), Shelf 2 | Shortest exposure with the camera's tone pulled down; 25 fps and a 10-frame mean to smooth the light's flicker bands; brightened and colour-corrected in software. |
| `flicker` | Arducam 8MP (IMX179), Shelf 3 | Exposure of one flicker period (8.3 ms), which cancels the banding in the sensor. No software correction. 1600x1200 for the full field of view. |

Cameras are addressed by USB port (`/dev/v4l/by-path/...`) so they never swap,
and a camera that is unplugged is reopened when it comes back. The crop per
camera is `[left, top, right, bottom]` as fractions of the frame, in
`/etc/shelfwatch.json`.

## Naming the plants

Each shelf has up to two species recorded on it (Shelf Management). The
plant finder reports each plant's shape; on a shelf with one grass, long
narrow green plants are the grass and broad or pink ones the other species.
Two broad-leaved species cannot be told apart by shape, so those stay
"unsure". In order of precedence: a name a person gives, a name the vision
model gives with medium or high confidence, the shape rule.

## Vision model

With a key in `/etc/propagation-controller/anthropic.key` or `openai.key`
(root:propagation, 640; installed with `sudo sh set-ai-key.sh`, which tells
them apart; picked up within a minute; Anthropic wins if both are there),
each timed still goes to Claude (`claude-opus-5-5`) or OpenAI (`gpt-6.2-sol`,
or the model named in `openai.model`) with the numbered boxes
drawn on, the shelf's species, its moisture and band, and its last watering.
It returns, per box, a species (from the shelf's list or "unsure"), its
confidence, a health reading and a note; boxes that are not plants; plants
it sees with no box; and a short summary with concerns. About four stills a
day per camera. Signed-in only. Setting `ai_assess` switches it off.

## Water response

Every ten minutes while the lights are on the camera box posts each tray's
leaf cover (numbers only, `POST /vision/measures`). `GET /vision/water`
charts it against the shelf's soil moisture and waterings and gives each
watering a before/after.

## Training a model for the Nano

`GET /vision/training-set.zip` (Steward) exports every still checked by a
person or the vision model in the YOLO layout (`images/`, `labels/`,
`classes.txt`, `manifest.json`). Train a small detector on a GPU machine,
convert it for the Jetson, and the per-picture model calls can stop.

## Storage

The record is kept so the Piconium is never loaded (Austin, 2026-11-28):

- Controller: four stills a day per camera (every 150 minutes while the
  lights are on: about 07:30, 10:00, 12:30, 15:00), every one kept for
  `keep_days` (14), then one a day. About 2 MB a day for two cameras.
  Measuring happens on the camera box.
- Camera box: a full-size copy of each of those stills under
  `/var/lib/shelfwatch/archive/<camera>/<date>/`, kept for a year.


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
