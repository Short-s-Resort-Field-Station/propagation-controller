-- The shelf cameras became an add-on with its own database (docs/ADDONS.md,
-- 2026-12-01). The add-on copied the camera tables on its first start, so the
-- controller's copies are no longer read by anything. A database created
-- after the split never had them, hence IF EXISTS. The tables that point at
-- vision_captures go first.
DROP TABLE IF EXISTS vision_observations;
DROP TABLE IF EXISTS vision_labels;
DROP TABLE IF EXISTS vision_assessments;
DROP TABLE IF EXISTS vision_captures;
DROP TABLE IF EXISTS vision_measures;
DROP TABLE IF EXISTS vision_alerts;
DROP TABLE IF EXISTS vision_devices;
DROP TABLE IF EXISTS vision_cameras;
DELETE FROM settings WHERE key = 'vision';
