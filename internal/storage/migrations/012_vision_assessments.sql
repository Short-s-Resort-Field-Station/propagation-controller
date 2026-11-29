-- Vision-model assessments of shelf stills (2026-11-28). For each timed still
-- the controller asks a vision model (Claude) to name each numbered plant from
-- the shelf's species, read its health, and sum the shelf up. One row per
-- still; a re-run replaces it. Advisory only: a person's correction wins.
CREATE TABLE IF NOT EXISTS vision_assessments (
  capture_id    INTEGER PRIMARY KEY REFERENCES vision_captures(id) ON DELETE CASCADE,
  model         TEXT NOT NULL,
  result_json   TEXT NOT NULL DEFAULT '',
  error         TEXT NOT NULL DEFAULT '',
  input_tokens  INTEGER NOT NULL DEFAULT 0,
  output_tokens INTEGER NOT NULL DEFAULT 0,
  created_at    TEXT NOT NULL
);
