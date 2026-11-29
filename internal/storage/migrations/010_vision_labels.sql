-- Plant corrections (2026-11-28). The camera box finds each plant in a
-- still and sends one box per plant (in analysis_json "plants"). A Grower can
-- correct that on the Cameras tab: reject wrong boxes, draw missed ones. The
-- corrected list is kept here, one row per corrected still, and wins over
-- what the camera box found. Corrected stills are never thinned out: they
-- are the training set for a better plant finder.
CREATE TABLE IF NOT EXISTS vision_labels (
  capture_id  INTEGER PRIMARY KEY REFERENCES vision_captures(id) ON DELETE CASCADE,
  plants_json TEXT NOT NULL,
  labeled_by  TEXT NOT NULL,
  labeled_at  TEXT NOT NULL
);
