-- +goose Up
-- Baseline tables. Latitude, longitude, weather, and region live on scenes.
-- They are not a later migration. Anchor notes, copyright, and image are
-- included for new databases. Older databases are upgraded by 0002.
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT, started_at TEXT NOT NULL, seed TEXT, mode TEXT);
CREATE TABLE IF NOT EXISTS visits (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL);
CREATE INDEX IF NOT EXISTS visits_latlon ON visits(lat, lon);
CREATE INDEX IF NOT EXISTS visits_pano ON visits(pano_id);
CREATE TABLE IF NOT EXISTS scenes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL, pitch REAL NOT NULL, fov REAL NOT NULL,
  image_path TEXT NOT NULL, description TEXT NOT NULL, weather TEXT NOT NULL, region TEXT NOT NULL,
  objects TEXT NOT NULL DEFAULT '[]',
  note TEXT NOT NULL DEFAULT '',
  embed_text TEXT NOT NULL, embed_model TEXT NOT NULL, perceiver TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS scenes_latlon ON scenes(lat, lon);
CREATE TABLE IF NOT EXISTS entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id),
  entity TEXT NOT NULL, entity_norm TEXT NOT NULL, type TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entities_norm ON entities(entity_norm);
CREATE INDEX IF NOT EXISTS entities_scene ON entities(scene_id);
CREATE TABLE IF NOT EXISTS anchors (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id), ts TEXT NOT NULL,
  title TEXT NOT NULL, observation TEXT NOT NULL,
  log_ref TEXT,
  notes TEXT NOT NULL DEFAULT '[]', copyright TEXT NOT NULL DEFAULT '', image BLOB NOT NULL DEFAULT X'');
CREATE TABLE IF NOT EXISTS working (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  verb TEXT NOT NULL, arg TEXT, result TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS thoughts (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  thought TEXT NOT NULL, reasoning TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS thoughts_session ON thoughts(session_id, turn);

-- +goose Down
DROP TABLE IF EXISTS thoughts;
DROP TABLE IF EXISTS working;
DROP TABLE IF EXISTS anchors;
DROP TABLE IF EXISTS entities;
DROP TABLE IF EXISTS scenes;
DROP TABLE IF EXISTS visits;
DROP TABLE IF EXISTS sessions;
DROP TABLE IF EXISTS meta;
