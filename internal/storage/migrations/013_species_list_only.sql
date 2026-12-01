-- A shelf's species live in config_json.species_list only. Configs saved
-- before the list existed kept two fixed slots (species / species_latin,
-- species2 / species2_latin); later ones mirrored the list's first two into
-- them. Build the list from the slots where there is none, then drop the
-- slots everywhere.
UPDATE irrigation_zones
SET config_json = json_set(config_json, '$.species_list', json(
    CASE
      WHEN COALESCE(json_extract(config_json, '$.species'), '') <> ''
       AND COALESCE(json_extract(config_json, '$.species2'), '') <> ''
      THEN json_array(
             json_object('name', json_extract(config_json, '$.species'),
                         'latin', COALESCE(json_extract(config_json, '$.species_latin'), '')),
             json_object('name', json_extract(config_json, '$.species2'),
                         'latin', COALESCE(json_extract(config_json, '$.species2_latin'), '')))
      WHEN COALESCE(json_extract(config_json, '$.species'), '') <> ''
      THEN json_array(
             json_object('name', json_extract(config_json, '$.species'),
                         'latin', COALESCE(json_extract(config_json, '$.species_latin'), '')))
      ELSE json_array(
             json_object('name', json_extract(config_json, '$.species2'),
                         'latin', COALESCE(json_extract(config_json, '$.species2_latin'), '')))
    END))
WHERE json_valid(config_json)
  AND COALESCE(json_array_length(config_json, '$.species_list'), 0) = 0
  AND (COALESCE(json_extract(config_json, '$.species'), '') <> ''
       OR COALESCE(json_extract(config_json, '$.species2'), '') <> '');

UPDATE irrigation_zones
SET config_json = json_remove(config_json,
    '$.species', '$.species_latin', '$.species2', '$.species2_latin')
WHERE json_valid(config_json);
