-- Control actions record the signed-in person who asked for them
-- (2026-11-30), next to the screen label already kept in actor /
-- trigger_type. NULL when nobody asked: schedules, moisture rules, the
-- engine's own drains and purges, the safety supervisor, timeouts, and every
-- row written before this migration.
ALTER TABLE relay_actions ADD COLUMN requested_by TEXT;
ALTER TABLE irrigation_cycles ADD COLUMN requested_by TEXT;
