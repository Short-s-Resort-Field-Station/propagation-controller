-- Plant measurements between stills (2026-11-28). Every ten minutes while
-- the lights are on the camera box measures each tray (plants found, leaf
-- cover as a share of the picture) and posts only the numbers. They are
-- charted against soil moisture and watering, to see how the plants respond
-- to water: from above, a wilting plant's leaf cover shrinks and recovers
-- after a soak. No pictures are kept for these.
CREATE TABLE IF NOT EXISTS vision_measures (
  id         INTEGER PRIMARY KEY AUTOINCREMENT,
  camera_key TEXT NOT NULL,
  at         TEXT NOT NULL,
  plants     INTEGER NOT NULL,
  leaf_pct   REAL NOT NULL,
  green_pct  REAL NOT NULL DEFAULT 0,
  pink_pct   REAL NOT NULL DEFAULT 0
);
CREATE INDEX IF NOT EXISTS idx_vision_measures_cam ON vision_measures(camera_key, at);
