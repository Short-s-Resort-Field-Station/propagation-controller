# Add-ons: how optional features plug into the controller

The controller runs the rack: watering, safety, lights, fans, sensors, batches and the dashboard. It
is complete without any add-on. An add-on is a separate program on the same box, with its own
repository, release, database and systemd service. The shelf cameras (`propagation-vision`, a
private repository) are the first add-on.

An add-on reaches the controller through exactly these doors:

1. **The controller's public HTTP API.** It reads shelves, cycles, batches, moisture rules,
   lighting status and species the way the dashboard does.
2. **The proxy.** The controller forwards one URL prefix to the add-on and tells it who is signed
   in.
3. **The event door.** The add-on writes event-log entries, which can also send phone
   notifications.
4. **The dashboard tab.** The add-on serves a tab that the dashboard loads.

The controller never imports add-on code, and add-on code never imports controller packages.

## 1. Configuration

The add-on list is part of the controller's config. It is read from `/etc/propagation-controller/addons.json`,
or from `<data-dir>/addons.json` in simulation. A missing file means there are no add-ons.

```json
{
  "addons": [
    {
      "name": "vision",
      "title": "Cameras",
      "prefix": "/api/v1/vision",
      "upstream": "http://127.0.0.1:8091",
      "tab": "/api/v1/vision/ui/tab.js"
    }
  ]
}
```

- `name`: `[a-z][a-z0-9-]{0,31}`, unique.
- `prefix`: must begin with `/api/v1/` and must not overlap a controller route. The controller
  refuses to start that add-on, and logs `addon_rejected`, when it overlaps.
- `upstream`: must be a loopback http URL.
- `tab`: optional. A path under `prefix`.

## 2. Discovery

`GET /api/v1/addons` is a public read. For each configured add-on it returns
`{name, title, tab, up}`. `up` is whether the add-on answered `GET <prefix>/health` with 200
within the last 30 s. The controller checks every 15 s.

The dashboard shows a tab for each add-on that has a `tab`. While the add-on is down, the tab says
so instead of breaking the page.

## 3. The proxy

Every request under `prefix`, with any method, is forwarded to `upstream` with the same path and
query.

- **Streaming.** Responses stream with no buffering (`FlushInterval: -1`), so live frames and long
  polls pass straight through. Body size limits are the add-on's business.
- **Who is asking.** The controller deletes any incoming `X-Propagation-User`,
  `X-Propagation-Role` and `X-Propagation-Screen` headers. When a session resolves, it sets
  `X-Propagation-User` to the username and `X-Propagation-Role` to `viewer`, `operator` or `admin`.
  The on-unit Rack Console counts as `admin` with the user "Rack Console". Anonymous callers get
  neither header.
- **Passed through untouched:** `Authorization` (camera-box bearer tokens are the add-on's own),
  cookies, the body and content types.
- **Forwarding headers.** `X-Forwarded-For` and `X-Forwarded-Proto` are added as usual.
- **Trust on the add-on side.** The add-on believes the identity headers only on connections from
  loopback. It listens on 127.0.0.1 only.
- **Add-on down.** `502 {"error":"<title> is not running"}`.
- **Read gate.** Anonymous callers reach the add-on, which decides what is public, as the
  controller does for its own routes.

## 4. The event door

`POST /api/v1/addons/{name}/events` is accepted only from loopback with no proxy headers, the same
rule as the Rack Console.

```json
{
  "level": "info",
  "type": "vision_alert",
  "message": "Shelf 2 camera: tray 3 looks wilted",
  "actor": "camera",
  "details": {"camera": "shelf-2"},
  "notify": {
    "category": "cameras",
    "title": "Shelf 2: tray 3 looks wilted",
    "body": "…",
    "tag": "cam-wilt-shelf-2-B12",
    "url": "/propagate/#vision",
    "dedupe": "vision-wilt-shelf-2-B12"
  }
}
```

- `level` is one of `info`, `warn`, `error`.
- The event type must start with `<name>_`, or equal the add-on's name.
- The event is written to the controller's event log and its live stream, like any other event. The
  public feed's name redaction applies to it.
- When `notify` is present, it goes out as a Web Push in that category. It goes through the same
  per-device switches and the same 10-minute dedupe, keyed by `dedupe`. `category` must be one of
  the controller's notification categories, and the controller keeps `cameras` in that list.
- Reply: `201 {"id": <event id>}`.

## 5. The dashboard tab

The v2 web control center (`web/src/v2`) does not mount add-on tabs. Its Cameras page and the
Cameras section of Rack settings call the vision add-on's routes through the proxy themselves
(`web/src/live/vision.js`), and only after `GET /addons` lists the add-on as `up`. When the add-on is
not listed they say "Shelf cameras add-on isn't installed"; when it is listed but down, that it is not
answering. The tab module below stays part of the contract for other hosts.

The add-on serves an ES module at `tab`. The module bundles its own React and its own CSS, and it
loads the CSS itself. It exports:

```js
export function mount(element, ctx) { /* … */ return { update(ctx) {}, unmount() {} } }
```

`ctx` contains:

- `base`: the API base, e.g. `"/propagate/api/v1"`.
- `session`: `null` when anonymous, otherwise `{username, role}`, where `role` is the stored role
  code.
- `theme`: `"dark"` or `"light"`.
- `navigate(hash)`: used for links to other dashboard tabs.
- `toast(message, kind)`: uses the dashboard's toast.

The tab fetches everything else itself, from the add-on's prefix and from the controller's public
API. The dashboard calls `update(ctx)` when the session or the theme changes, and `unmount()` when
the tab closes. A tab that fails to load shows "<title> could not be loaded" in place of the tab.

## 6. Install and update

Each add-on ships as a GitHub release tarball from its own repository, with `SHA256SUMS` and
`install.sh`, like the controller.

- The updater (`propagation-update.py`) reads its components from
  `/etc/propagation-controller/update.json`:

  ```json
  {
    "components": [
      {"name": "controller", "repo": "Short-s-Resort-Field-Station/propagation-controller", "prefix": "test"},
      {"name": "vision", "repo": "Short-s-Resort-Field-Station/propagation-vision", "prefix": "build",
       "token_file": "/etc/propagation-controller/vision.token"}
    ]
  }
  ```

  The current single-component form, `{repo, prefix}` plus `update.token`, still works and means
  the controller only. The newest release tagged `<prefix>-<sha>` wins: `build` for `main`, `test`
  for `testing`.
- The updater installs each component's newest release when no shelf is watering, checks that
  component's health afterwards, and rolls back only that component if the check fails.
- The add-on's `install.sh` installs:
  - the binary;
  - `propagation-vision.service`;
  - its data dir, `/var/lib/propagation-vision`;
  - its entry in `addons.json`.
  It then restarts the add-on. The controller re-reads `addons.json` on SIGHUP, and the installer
  sends it one.

## 7. Moving existing camera data

On its first start with an empty database, the vision add-on imports the camera tables from the
controller's database file. It opens that file read-only, at the path given by
`--import-from /var/lib/propagation-controller/propagation.db`. The tables are `vision_*`: cameras,
devices with their token hashes (so the Jetson's token keeps working), captures, plants, labels,
measures, alerts and assessments.

The pictures under `<controller data-dir>/vision/` are copied, not moved, into the add-on's data
dir. Nothing is deleted from the controller. Its `vision_*` tables stay in place, unused, until a
later migration removes them once the add-on has run cleanly.
