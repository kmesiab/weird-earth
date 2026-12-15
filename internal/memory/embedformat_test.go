package memory

import (
	"bytes"
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"testing"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"

	"github.com/kmesiab/weird-earth/internal/apimock"
)

// ba1d028Schema is the scenes-and-memory schema as ba1d028 left it: goose
// migrations 1-4 applied, no per-row embed_format marker.
const ba1d028Schema = `
CREATE TABLE meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE sessions (id INTEGER PRIMARY KEY AUTOINCREMENT, started_at TEXT NOT NULL, seed TEXT, mode TEXT);
CREATE TABLE visits (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL);
CREATE TABLE scenes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL, pitch REAL NOT NULL, fov REAL NOT NULL,
  image_path TEXT NOT NULL, description TEXT NOT NULL, weather TEXT NOT NULL, region TEXT NOT NULL,
  objects TEXT NOT NULL DEFAULT '[]', note TEXT NOT NULL DEFAULT '',
  embed_text TEXT NOT NULL, embed_model TEXT NOT NULL, perceiver TEXT NOT NULL);
CREATE TABLE entities (id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL, entity TEXT NOT NULL, entity_norm TEXT NOT NULL, type TEXT NOT NULL);
CREATE TABLE anchors (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL, ts TEXT NOT NULL, title TEXT NOT NULL, observation TEXT NOT NULL,
  log_ref TEXT, notes TEXT NOT NULL DEFAULT '[]', copyright TEXT NOT NULL DEFAULT '', image BLOB NOT NULL DEFAULT X'');
CREATE TABLE working (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL, verb TEXT NOT NULL, arg TEXT, result TEXT NOT NULL);
CREATE TABLE thoughts (id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL, thought TEXT NOT NULL, reasoning TEXT NOT NULL DEFAULT '');
CREATE TABLE goose_db_version (id INTEGER PRIMARY KEY AUTOINCREMENT, version_id INTEGER NOT NULL, is_applied INTEGER NOT NULL, tstamp TIMESTAMP DEFAULT (datetime('now')));
INSERT INTO goose_db_version(version_id, is_applied) VALUES (0,1),(1,1),(2,1),(3,1),(4,1);
PRAGMA user_version = 4;
`

type fixtureScene struct {
	desc, note, embedText string
}

// writeBa1d028DB writes a database in the ba1d028 schema. stamp is the
// meta.embed_text value; "" leaves the database unversioned.
func writeBa1d028DB(t *testing.T, model string, dim int, stamp string, scenes []fixtureScene) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "old.db")
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if _, err := db.Exec(ba1d028Schema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`CREATE VIRTUAL TABLE scene_vec USING vec0(scene_id INTEGER PRIMARY KEY, embedding float[%d] distance_metric=cosine)`, dim)); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(started_at,seed,mode) VALUES ('t','seed','test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO meta(k,v) VALUES ('embed_model',?),('embed_dim',?)`, model, dim); err != nil {
		t.Fatal(err)
	}
	if stamp != "" {
		if _, err := db.Exec(`INSERT INTO meta(k,v) VALUES ('embed_text',?)`, stamp); err != nil {
			t.Fatal(err)
		}
	}
	for i, sc := range scenes {
		r, err := db.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,note,embed_text,embed_model,perceiver)
			VALUES (1,?,'t',?,0,0,0,0,90,'x.jpg',?,'rain','Fiji',?,?,?,'test')`, i+1, fmt.Sprintf("p%d", i+1), sc.desc, sc.note, sc.embedText, model)
		if err != nil {
			t.Fatal(err)
		}
		id, _ := r.LastInsertId()
		vec := make([]float32, dim)
		vec[i%dim] = 1
		blob, err := sqlite_vec.SerializeFloat32(vec)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.Exec(`INSERT INTO scene_vec(scene_id, embedding) VALUES (?, ?)`, id, blob); err != nil {
			t.Fatal(err)
		}
	}
	return path
}

func count(t *testing.T, db *sql.DB, query string, args ...any) int {
	t.Helper()
	var n int
	if err := db.QueryRow(query, args...).Scan(&n); err != nil {
		t.Fatalf("%s: %v", query, err)
	}
	return n
}

func formatOf(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()
	var f sql.NullString
	if err := db.QueryRow(`SELECT embed_format FROM scenes WHERE id=?`, id).Scan(&f); err != nil {
		t.Fatal(err)
	}
	if !f.Valid {
		return "NULL"
	}
	return f.String
}

func embedTextOf(t *testing.T, db *sql.DB, id int64) string {
	t.Helper()
	var s string
	if err := db.QueryRow(`SELECT embed_text FROM scenes WHERE id=?`, id).Scan(&s); err != nil {
		t.Fatal(err)
	}
	return s
}

func vectorOf(t *testing.T, db *sql.DB, table string, id int64) []byte {
	t.Helper()
	var b []byte
	if err := db.QueryRow(`SELECT embedding FROM `+table+` WHERE scene_id=?`, id).Scan(&b); err != nil {
		t.Fatalf("%s vector for %d: %v", table, id, err)
	}
	return b
}

var legacyScenes = []fixtureScene{
	{"a red door", "", "VISUAL: a red door\nNAMES: \nOBJECTS: \nLATLNG: -33.04000,-71.62000\nWEATHER: rain\nREGION: Valparaíso"},
	{"market stalls", "look closer", "NOTE: look closer\nVISUAL: market stalls\nNAMES: \nOBJECTS: \nLATLNG: -17.77000,177.41000\nWEATHER: sunny\nREGION: Fiji"},
}

// visualScenes includes notes and descriptions that contain the legacy labels,
// which text matching would have mistaken for legacy rows.
var visualScenes = []fixtureScene{
	{"a sign reading:\nREGION: WEST", "", "VISUAL: a sign reading:\nREGION: WEST\nNAMES: \nOBJECTS: "},
	{"notice board", "LATLNG: unknown\nWEATHER: rain\nREGION: north side", "NOTE: LATLNG: unknown\nWEATHER: rain\nREGION: north side\nVISUAL: notice board\nNAMES: \nOBJECTS: "},
}

func TestOpen_LegacyUnversionedDBRetiresVectorsWithoutLosingData(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), "", legacyScenes)
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	original := map[int64][]byte{1: vectorOf(t, raw, "scene_vec", 1), 2: vectorOf(t, raw, "scene_vec", 2)}
	raw.Close()

	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for id := int64(1); id <= 2; id++ {
		if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=?`, id); n != 0 {
			t.Errorf("legacy scene %d still indexed", id)
		}
		if got := vectorOf(t, s.DB, "scene_vec_retired", id); !bytes.Equal(got, original[id]) {
			t.Errorf("legacy scene %d vector not kept intact", id)
		}
		if f := formatOf(t, s.DB, id); f != embedFormatReembed {
			t.Errorf("legacy scene %d embed_format = %s, want reembed", id, f)
		}
		if got := embedTextOf(t, s.DB, id); got != legacyScenes[id-1].embedText {
			t.Errorf("legacy scene %d embed_text rewritten: %q", id, got)
		}
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scenes`); n != 2 {
		t.Fatalf("scenes = %d, want 2", n)
	}
}

func TestOpen_StampedVisualV1WithoutRowMarkersRetiresVectors(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	// The shape left by an interrupted 1c0fb72 open: the database stamp says
	// visual-v1, the text no longer has the old block, and the old vector is
	// still indexed. There is no per-row marker, so the stamp is not trusted.
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), embedTextVersion, visualScenes)
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	for id := int64(1); id <= 2; id++ {
		if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=?`, id); n != 0 {
			t.Errorf("unmarked scene %d still indexed", id)
		}
		if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec_retired WHERE scene_id=?`, id); n != 1 {
			t.Errorf("unmarked scene %d vector was not kept", id)
		}
		if f := formatOf(t, s.DB, id); f != embedFormatReembed {
			t.Errorf("unmarked scene %d embed_format = %s, want reembed", id, f)
		}
		if got := embedTextOf(t, s.DB, id); got != visualScenes[id-1].embedText {
			t.Errorf("unmarked scene %d embed_text rewritten: %q", id, got)
		}
	}
	s.Close()
}

func TestOpen_MarkedVisualRowsKeepVectorsWhenStampIsMissing(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	// Current database whose stamp was lost: rows written by this code carry
	// their own marker, so the labels in their notes do not matter.
	path := filepath.Join(t.TempDir(), "current.db")
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession("t", "test"); err != nil {
		t.Fatal(err)
	}
	var ids []int64
	for _, vs := range visualScenes {
		sc := add(t, s, emb, "p", 0, 0, vs.desc)
		if vs.note != "" {
			vec, err := emb.Embed(context.Background(), vs.embedText)
			if err != nil {
				t.Fatal(err)
			}
			if err := s.SetNote(sc.ID, vs.note, vs.embedText, vec); err != nil {
				t.Fatal(err)
			}
		}
		ids = append(ids, sc.ID)
	}
	if _, err := s.DB.Exec(`DELETE FROM meta WHERE k='embed_text'`); err != nil {
		t.Fatal(err)
	}
	s.Close()
	s, err = Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	for _, id := range ids {
		if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=?`, id); n != 1 {
			t.Errorf("marked visual scene %d lost its vector", id)
		}
		if f := formatOf(t, s.DB, id); f != embedTextVersion {
			t.Errorf("scene %d embed_format = %s, want visual-v1", id, f)
		}
	}
}

func TestOpen_FailureMidUpgradeLeavesDBUnchangedAndRetries(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), "", legacyScenes)

	// Fail on the second legacy row, after the first row's vector was moved.
	raw, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`ALTER TABLE scenes ADD COLUMN embed_format TEXT`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TABLE scene_vec_retired (scene_id INTEGER PRIMARY KEY, embedding BLOB NOT NULL, retired_at TEXT NOT NULL)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`INSERT INTO goose_db_version(version_id, is_applied) VALUES (5,1)`); err != nil {
		t.Fatal(err)
	}
	if _, err := raw.Exec(`CREATE TRIGGER fail_second BEFORE UPDATE OF embed_format ON scenes WHEN NEW.id = 2 BEGIN SELECT RAISE(ABORT, 'injected failure'); END`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	if s, err := Open(path, emb.Name(), emb.Dim()); err == nil {
		s.Close()
		t.Fatal("open succeeded despite injected failure")
	}

	raw, err = sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	if n := count(t, raw, `SELECT COUNT(*) FROM scene_vec`); n != 2 {
		t.Errorf("scene_vec = %d after failed upgrade, want 2", n)
	}
	if n := count(t, raw, `SELECT COUNT(*) FROM scene_vec_retired`); n != 0 {
		t.Errorf("scene_vec_retired = %d after failed upgrade, want 0", n)
	}
	if n := count(t, raw, `SELECT COUNT(*) FROM scenes WHERE embed_format IS NULL`); n != 2 {
		t.Errorf("unmarked scenes = %d after failed upgrade, want 2", n)
	}
	if n := count(t, raw, `SELECT COUNT(*) FROM meta WHERE k='embed_text'`); n != 0 {
		t.Errorf("embed_text stamped after failed upgrade")
	}
	if _, err := raw.Exec(`DROP TRIGGER fail_second`); err != nil {
		t.Fatal(err)
	}
	raw.Close()

	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatalf("retry: %v", err)
	}
	defer s.Close()
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec`); n != 0 {
		t.Errorf("scene_vec = %d after retry, want 0", n)
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec_retired`); n != 2 {
		t.Errorf("scene_vec_retired = %d after retry, want 2", n)
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scenes WHERE embed_format='reembed'`); n != 2 {
		t.Errorf("reembed scenes = %d after retry, want 2", n)
	}
}

func TestOpen_ReopenIsIdempotent(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), "", legacyScenes)
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	// A new visual scene written after the upgrade must survive re-opens.
	if err := s.StartSession("t", "test"); err != nil {
		t.Fatal(err)
	}
	fresh := add(t, s, emb, "new", 1, 1, "fresh visual scene")
	s.Close()

	snapshot := func() string {
		db, err := sql.Open("sqlite3", path)
		if err != nil {
			t.Fatal(err)
		}
		defer db.Close()
		rows, err := db.Query(`SELECT s.id, s.embed_text, COALESCE(s.embed_format,'NULL'),
			(SELECT COUNT(*) FROM scene_vec v WHERE v.scene_id=s.id), (SELECT COUNT(*) FROM scene_vec_retired r WHERE r.scene_id=s.id)
			FROM scenes s ORDER BY s.id`)
		if err != nil {
			t.Fatal(err)
		}
		defer rows.Close()
		out := ""
		for rows.Next() {
			var id int64
			var text, format string
			var indexed, retired int
			if err := rows.Scan(&id, &text, &format, &indexed, &retired); err != nil {
				t.Fatal(err)
			}
			out += fmt.Sprintf("%d|%s|%s|%d|%d\n", id, text, format, indexed, retired)
		}
		return out
	}
	before := snapshot()
	for i := 0; i < 2; i++ {
		s, err := Open(path, emb.Name(), emb.Dim())
		if err != nil {
			t.Fatal(err)
		}
		s.Close()
		if after := snapshot(); after != before {
			t.Fatalf("re-open %d changed data:\nbefore\n%safter\n%s", i+1, before, after)
		}
	}
	db, _ := sql.Open("sqlite3", path)
	defer db.Close()
	if n := count(t, db, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=?`, fresh.ID); n != 1 {
		t.Fatalf("fresh visual scene lost its vector on re-open")
	}
}

func TestSetNote_ReembedRestoresRetiredScene(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), "", legacyScenes[:1])
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	sc, err := s.Scene(1)
	if err != nil {
		t.Fatal(err)
	}
	sc.Note = "red door"
	text := EmbedTextFor(sc)
	vec, err := emb.Embed(context.Background(), text)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.SetNote(1, sc.Note, text, vec); err != nil {
		t.Fatal(err)
	}
	if f := formatOf(t, s.DB, 1); f != embedTextVersion {
		t.Fatalf("embed_format after re-embed = %s", f)
	}
	hits, err := s.Similar(vec, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Scene.ID != 1 {
		t.Fatalf("re-embedded scene not searchable: %+v", hits)
	}
}
