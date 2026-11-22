-- Shelf cameras (2026-11-21): a camera box on the network photographs the
-- shelves, measures each tray, and posts the result here. The controller
-- keeps the pictures, the per-batch numbers and the alerts; the camera box
-- never controls anything. All times are RFC 3339 UTC text.

CREATE TABLE IF NOT EXISTS vision_cameras (
  id          INTEGER PRIMARY KEY AUTOINCREMENT,
  camera_key  TEXT NOT NULL UNIQUE,
  name        TEXT NOT NULL,
  zone_key    TEXT NOT NULL DEFAULT '',
  enabled     INTEGER NOT NULL DEFAULT 1,
  layout_json TEXT NOT NULL DEFAULT '{"trays":[]}',
  created_at  TEXT NOT NULL,
  updated_at  TEXT NOT NULL
);

CREATE TABLE IF NOT EXISTS vision_captures (
  id            INTEGER PRIMARY KEY AUTOINCREMENT,
  camera_key    TEXT NOT NULL,
  captured_at   TEXT NOT NULL,
  image_file    TEXT NOT NULL DEFAULT '',
  width         INTEGER NOT NULL DEFAULT 0,
  height        INTEGER NOT NULL DEFAULT 0,
  green_pct     REAL,
  analysis_json TEXT NOT NULL DEFAULT '{}',
  created_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vision_captures_cam ON vision_captures(camera_key, captured_at);

-- One row per batch seen in a capture: how many pots the layout gives the
-- batch, how many show a plant, and how much of their area is green.
CREATE TABLE IF NOT EXISTS vision_observations (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  capture_id INTEGER NOT NULL REFERENCES vision_captures(id) ON DELETE CASCADE,
  camera_key TEXT NOT NULL,
  batch_code TEXT NOT NULL,
  pots       INTEGER NOT NULL,
  with_plant INTEGER NOT NULL,
  green_pct  REAL NOT NULL,
  seen_at    TEXT NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_vision_obs_batch ON vision_observations(batch_code, seen_at);

-- An alert is open until its condition clears (closed_at). Acknowledging it
-- only records that someone has seen it.
CREATE TABLE IF NOT EXISTS vision_alerts (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  alert_key  TEXT NOT NULL,
  kind       TEXT NOT NULL,
  camera_key TEXT NOT NULL DEFAULT '',
  batch_code TEXT NOT NULL DEFAULT '',
  message    TEXT NOT NULL,
  opened_at  TEXT NOT NULL,
  closed_at  TEXT NOT NULL DEFAULT '',
  acked_at   TEXT NOT NULL DEFAULT '',
  acked_by   TEXT NOT NULL DEFAULT ''
);
CREATE INDEX IF NOT EXISTS idx_vision_alerts_open ON vision_alerts(closed_at, alert_key);

-- Camera boxes sign their uploads with a token; only its SHA-256 is kept.
CREATE TABLE IF NOT EXISTS vision_devices (
  id           INTEGER PRIMARY KEY AUTOINCREMENT,
  name         TEXT NOT NULL,
  token_hash   TEXT NOT NULL UNIQUE,
  created_at   TEXT NOT NULL,
  last_seen_at TEXT NOT NULL DEFAULT ''
);
