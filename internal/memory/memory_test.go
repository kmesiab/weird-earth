package memory

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/memory/migrations"
	"github.com/kmesiab/weird-earth/internal/novelty"
	"github.com/kmesiab/weird-earth/internal/vision"
)

func open(t *testing.T) (*Store, vision.Embedder) {
	t.Helper()
	e := apimock.NewOpenRouter(t, 128).Embedder()
	s, err := Open(filepath.Join(t.TempDir(), "m.db"), e.Name(), e.Dim())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	if err := s.StartSession("test", "test"); err != nil {
		t.Fatal(err)
	}
	return s, e
}

func add(t *testing.T, s *Store, e vision.Embedder, pano string, lat, lon float64, desc string, ents ...string) *Scene {
	t.Helper()
	sc := &Scene{PanoID: pano, Lat: lat, Lon: lon, Description: desc, ImagePath: "x.jpg", EmbedModel: e.Name(), Perceiver: "test"}
	for _, n := range ents {
		sc.Entities = append(sc.Entities, entities.Entity{Text: n, Type: "business"})
	}
	sc.EmbedText = EmbedTextFor(sc)
	v, _ := e.Embed(context.Background(), sc.EmbedText)
	if err := s.InsertScene(sc, v); err != nil {
		t.Fatal(err)
	}
	return sc
}

func TestVectorEntityProximity(t *testing.T) {
	s, e := open(t)
	a := add(t, s, e, "p1", 35.6600, 139.7000, "red shrine gate beside a vending machine", "Lawson")
	add(t, s, e, "p2", 35.7000, 139.8000, "glass office tower with digital billboard", "MODI")
	q, _ := e.Embed(context.Background(), "vending machine shrine")
	hits, err := s.Similar(q, 2, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 2 || hits[0].Scene.ID != a.ID {
		t.Fatalf("expected scene %d first, got %+v", a.ID, hits)
	}
	if got := s.Stats().Embeddings; got != 2 {
		t.Fatalf("embeddings=%d", got)
	}
	eh, _ := s.FindEntity("lawsen", 0) // fuzzy
	if len(eh) != 1 || eh[0].Match != "fuzzy" {
		t.Fatalf("fuzzy entity: %+v", eh)
	}
	near, _ := s.Nearby(35.6601, 139.7001, 100, 5)
	if len(near) != 1 || near[0].Scene.PanoID != "p1" {
		t.Fatalf("nearby: %+v", near)
	}
}

func TestNoteReembedChangesRank(t *testing.T) {
	s, e := open(t)
	add(t, s, e, "p1", 35.66, 139.70, "quiet street with bicycles and a mural of a cat")
	b := add(t, s, e, "p2", 35.67, 139.71, "quiet street with bicycles and trees")
	query := "painted eyes watching from the wall"
	q, _ := e.Embed(context.Background(), query)
	before, _ := s.Similar(q, 2, 0)
	b.Note = query
	b.EmbedText = EmbedTextFor(b)
	v, _ := e.Embed(context.Background(), b.EmbedText)
	if err := s.SetNote(b.ID, b.Note, b.EmbedText, v); err != nil {
		t.Fatal(err)
	}
	after, _ := s.Similar(q, 2, 0)
	if after[0].Scene.ID != b.ID || after[0].Similarity <= simOf(before, b.ID) {
		t.Fatalf("note should raise scene %d: before %+v after %+v", b.ID, before, after)
	}
}

func simOf(h []Hit, id int64) float64 {
	for _, x := range h {
		if x.Scene.ID == id {
			return x.Similarity
		}
	}
	return -1
}

func TestDuplicateAnchorSamePano(t *testing.T) {
	s, e := open(t)
	a := add(t, s, e, "p1", 35.66, 139.70, "odd sculpture")
	a.Weather, a.Region = "clear", "Shibuya"
	if _, err := s.DB.Exec(`UPDATE scenes SET weather=?, region=? WHERE id=?`, a.Weather, a.Region, a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertAnchor(AnchorEntry{SceneID: a.ID, Title: "odd sculpture", Observation: "obs", Image: []byte("jpeg")}); err != nil {
		t.Fatal(err)
	}
	b := add(t, s, e, "p1", 35.66, 139.70, "odd sculpture again")
	v, _ := e.Embed(context.Background(), b.EmbedText)
	dup, err := s.DuplicateAnchor(v, "p1", b.ID, novelty.NewGate(novelty.Thresholds{Duplicate: 0.92}))
	if err != nil || dup == nil {
		t.Fatalf("expected duplicate, got %v %v", dup, err)
	}
	if dup.Lat != a.Lat || dup.Lon != a.Lon || dup.Weather != a.Weather || dup.Region != a.Region {
		t.Fatalf("duplicate anchor place metadata = lat %v lon %v weather %q region %q", dup.Lat, dup.Lon, dup.Weather, dup.Region)
	}
}

func TestDuplicateAnchorSimilarSceneReturnsPlaceMetadata(t *testing.T) {
	s, e := open(t)
	a := add(t, s, e, "p1", -33.04580, -71.61950, "blue fishing boats on a quay")
	if _, err := s.DB.Exec(`UPDATE scenes SET weather=?, region=? WHERE id=?`, "overcast drizzle", "Cerro Alegre, Valparaiso", a.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.InsertAnchor(AnchorEntry{SceneID: a.ID, Title: "boats", Observation: "obs"}); err != nil {
		t.Fatal(err)
	}
	b := add(t, s, e, "p2", -33.04590, -71.61940, "blue fishing boats on a quay")
	v, err := e.Embed(context.Background(), b.EmbedText)
	if err != nil {
		t.Fatal(err)
	}
	dup, err := s.DuplicateAnchor(v, "p2", b.ID, novelty.NewGate(novelty.Thresholds{Duplicate: 0.92}))
	if err != nil || dup == nil {
		t.Fatalf("expected similar duplicate, got %v %v", dup, err)
	}
	if dup.SceneID != a.ID || dup.Lat != a.Lat || dup.Lon != a.Lon || dup.Weather != "overcast drizzle" || dup.Region != "Cerro Alegre, Valparaiso" {
		t.Fatalf("similar duplicate = %+v", dup)
	}
}

func TestHistoryIncludesCaptainLogDetails(t *testing.T) {
	s, e := open(t)
	sc := add(t, s, e, "p1", 35.66, 139.70, "a tiled alley with tiny doorways")
	if _, err := s.InsertAnchor(AnchorEntry{SceneID: sc.ID, Title: "The Tiny Doors", Observation: "A row of miniature doors hides beneath the stairs.",
		Notes: []string{"come back at night"}, Copyright: "Google", Image: []byte("jpeg bytes")}); err != nil {
		t.Fatal(err)
	}
	h := s.History(10)
	anchors := h.Anchors
	if len(anchors) != 1 {
		t.Fatalf("anchors = %#v", h.Anchors)
	}
	if anchors[0].Observation != "A row of miniature doors hides beneath the stairs." || anchors[0].Description != sc.Description || anchors[0].ID == 0 {
		t.Fatalf("captain log details = %#v", anchors[0])
	}
	if !anchors[0].HasImage {
		t.Fatalf("captain log image marker = %#v", anchors[0].HasImage)
	}
	image, err := s.AnchorImage(anchors[0].ID)
	if err != nil || string(image) != "jpeg bytes" {
		t.Fatalf("anchor image = %q, %v", image, err)
	}
	notes := anchors[0].Notes
	if len(notes) != 1 || notes[0] != "come back at night" || anchors[0].Copyright != "Google" {
		t.Fatalf("captain log metadata = %#v", anchors[0])
	}
}

func TestOpenMigratesLegacyAnchorImageIntoDatabase(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")
	legacy, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	// Anchors predate notes/copyright/image. Scenes already exist so the backfill can join them.
	if _, err := legacy.Exec(previousScenesTable); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE anchors (id INTEGER PRIMARY KEY, scene_id INTEGER NOT NULL, ts TEXT NOT NULL, title TEXT NOT NULL, observation TEXT NOT NULL, log_ref TEXT)`); err != nil {
		t.Fatal(err)
	}
	markdownPath := filepath.Join(dir, "old.md")
	if err := os.WriteFile(markdownPath, []byte("# Old entry\n\n## Field notes since last entry\n\n- Look up at the lantern.\n- Return after dark.\n\n## What the eyes saw\n\nA lane.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.jpg"), []byte("old jpeg bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,objects,note,embed_text,embed_model,perceiver)
		VALUES (1,1,'t','legacy-pano',35.66,139.70,0,0,90,?,'legacy scene','clear','Shibuya','[]','','','hash','test')`, filepath.Join(dir, "missing.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO anchors(scene_id,ts,title,observation,log_ref) VALUES (1,'t','Old entry','legacy note',?)`, "oldsha "+markdownPath); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	emb := apimock.NewOpenRouter(t, 128).Embedder()
	s, err := Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	var description string
	if err := s.DB.QueryRow(`SELECT description FROM scenes WHERE id=1`).Scan(&description); err != nil || description != "legacy scene" {
		t.Fatalf("scene row after migration = %q, %v", description, err)
	}
	var logRef sql.NullString
	if err := s.DB.QueryRow(`SELECT log_ref FROM anchors WHERE id=1`).Scan(&logRef); err != nil || logRef.Valid {
		t.Fatalf("legacy log ref after import = %v, %v", logRef, err)
	}
	image, err := s.AnchorImage(1)
	if err != nil || string(image) != "old jpeg bytes" {
		t.Fatalf("backfilled image = %q, %v", image, err)
	}
	history := s.History(10)
	anchors := history.Anchors
	if len(anchors) != 1 {
		t.Fatalf("history anchors = %#v", anchors)
	}
	notes := anchors[0].Notes
	if len(notes) != 2 || notes[0] != "Look up at the lantern." || notes[1] != "Return after dark." {
		t.Fatalf("backfilled field notes = %#v", notes)
	}
	assertLatestMigration(t, s.DB)
}

// A pre-goose anchor whose frame and markdown files are gone must still
// migrate: the row stays, with an empty image, and the store opens.
func TestOpen_PreGooseAnchorWithMissingImageKeepsRow(t *testing.T) {
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "legacy.db")
	legacy, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(previousScenesTable); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`CREATE TABLE anchors (id INTEGER PRIMARY KEY, scene_id INTEGER NOT NULL, ts TEXT NOT NULL, title TEXT NOT NULL, observation TEXT NOT NULL, log_ref TEXT)`); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,objects,note,embed_text,embed_model,perceiver)
		VALUES (1,1,'t','legacy-pano',35.66,139.70,0,0,90,?,'legacy scene','clear','Shibuya','[]','','','hash','test')`, filepath.Join(dir, "missing.jpg")); err != nil {
		t.Fatal(err)
	}
	if _, err := legacy.Exec(`INSERT INTO anchors(scene_id,ts,title,observation,log_ref) VALUES (1,'t','Lost frame','still logged',?)`, "oldsha "+filepath.Join(dir, "missing.md")); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	emb := apimock.NewOpenRouter(t, 128).Embedder()
	s, err := Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatalf("open pre-goose database with missing anchor image: %v", err)
	}
	defer func() { _ = s.Close() }()
	var title, observation string
	var logRef sql.NullString
	if err := s.DB.QueryRow(`SELECT title, observation, log_ref FROM anchors WHERE id=1`).Scan(&title, &observation, &logRef); err != nil {
		t.Fatal(err)
	}
	if title != "Lost frame" || observation != "still logged" || logRef.String != "oldsha "+filepath.Join(dir, "missing.md") {
		t.Fatalf("anchor after migration = %q %q %v", title, observation, logRef)
	}
	image, err := s.AnchorImage(1)
	if err != nil || len(image) != 0 {
		t.Fatalf("anchor image = %q, %v; want empty", image, err)
	}
	assertLatestMigration(t, s.DB)
}

func TestOpenRejectsOtherModel(t *testing.T) {
	p := filepath.Join(t.TempDir(), "m.db")
	s, err := Open(p, "a", 8)
	if err != nil {
		t.Fatal(err)
	}
	s.Close()
	if _, err := Open(p, "b", 8); err == nil {
		t.Fatal("expected model mismatch error")
	}
}

func TestHistoryThoughtsExcludeReasoning(t *testing.T) {
	s, _ := open(t)
	// Simulate a legacy record in session 1: reasoning column contains sensitive model chain-of-thought.
	// We do NOT destroy or migrate this row — it stays in the DB intact.
	if _, err := s.DB.Exec(
		`INSERT INTO thoughts(session_id,turn,ts,thought,reasoning) VALUES (?,?,?,?,?)`,
		s.SessionID, 1, now(),
		"I notice a red gate beside a vending machine.",
		"SECRET_PRIVATE_REASONING internal chain of thought",
	); err != nil {
		t.Fatal(err)
	}
	// Start a new session so History() returns the earlier session's thoughts.
	if err := s.StartSession("legacy", "test"); err != nil {
		t.Fatal(err)
	}
	history := s.History(10)
	tsArr := history.Thoughts
	if len(tsArr) != 1 {
		t.Fatalf("expected one thought; got %#v", history.Thoughts)
	}
	// Reasoning column must never appear in API responses / History payloads.
	if raw, _ := json.Marshal(tsArr[0]); strings.Contains(string(raw), "reasoning") || strings.Contains(string(raw), "SECRET_PRIVATE_REASONING") {
		t.Fatalf("reasoning must not appear in History output — private chain of thought leaks: %s", raw)
	}
	if tsArr[0].Thought != "I notice a red gate beside a vending machine." {
		t.Fatalf("stored thought missing: %q", tsArr[0].Thought)
	}
	// Verify the raw DB row still contains the legacy reasoning data (non-destructive).
	var storedReasoning string
	if err := s.DB.QueryRow(`SELECT reasoning FROM thoughts WHERE id=1`).Scan(&storedReasoning); err != nil {
		t.Fatalf("legacy reasoning row was lost during History query: %v", err)
	}
	if storedReasoning == "" {
		t.Fatal("legacy reasoning data should remain in the database; it was unexpectedly cleared")
	}
}

// TestVisualEmbedSeparatesSameStreetScenes locks the novelty fix: two nearby
// frames that share weather and region must be embedded from visual content
// only, so different descriptions are clearly less similar than one scene
// embedded twice.
func TestVisualEmbedSeparatesSameStreetScenes(t *testing.T) {
	e := apimock.NewOpenRouter(t, 256).Embedder()
	const (
		weather = "overcast drizzle 14 celsius"
		region  = "Cerro Alegre, Valparaiso"
	)
	shared := []entities.Entity{{Text: "Muelle Prat", Type: "place"}}
	objects := []string{"crane", "bollard"}
	quay := &Scene{
		PanoID: "pano-quay", Lat: -33.04580, Lon: -71.61950,
		Description: "blue fishing boats stacked on a cobblestone quay",
		Weather:     weather, Region: region, Entities: shared, Objects: objects,
	}
	stairs := &Scene{
		PanoID: "pano-stairs", Lat: -33.04590, Lon: -71.61940,
		Description: "neon karaoke signs above a tiled stairwell",
		Weather:     weather, Region: region, Entities: shared, Objects: objects,
	}
	again := *quay

	a := EmbedTextFor(quay)
	b := EmbedTextFor(stairs)
	same := EmbedTextFor(&again)
	if same != a {
		t.Fatalf("same scene embedded twice produced different text:\n%q\n%q", a, same)
	}
	if got := strings.Replace(a, quay.Description, stairs.Description, 1); got != b {
		t.Fatalf("embed text differs outside the visual description:\nA=%q\nB=%q", a, b)
	}
	for _, text := range []string{a, b} {
		for _, forbidden := range []string{
			"LATLNG", "WEATHER", "REGION",
			fmt.Sprintf("%.5f", quay.Lat), fmt.Sprintf("%.5f", quay.Lon),
			fmt.Sprintf("%.5f", stairs.Lat), fmt.Sprintf("%.5f", stairs.Lon),
			weather, region, "Valparaiso", "drizzle",
		} {
			if strings.Contains(text, forbidden) {
				t.Fatalf("embed text contains place token %q:\n%s", forbidden, text)
			}
		}
	}

	ctx := context.Background()
	va, err := e.Embed(ctx, a)
	if err != nil {
		t.Fatal(err)
	}
	va2, err := e.Embed(ctx, same)
	if err != nil {
		t.Fatal(err)
	}
	vb, err := e.Embed(ctx, b)
	if err != nil {
		t.Fatal(err)
	}
	identical := cosine(va, va2)
	different := cosine(va, vb)
	if identical < 0.99 {
		t.Fatalf("same scene embedded twice: similarity %.3f, want ~1.0", identical)
	}
	if different >= 0.80 {
		t.Fatalf("different visuals on the same street still look familiar: similarity %.3f (threshold 0.80)", different)
	}
	if different > identical-0.20 {
		t.Fatalf("different visuals are not clearly less similar than the same scene: different %.3f identical %.3f", different, identical)
	}
}

func TestPlaceMetadataReturnedOnRetrieval(t *testing.T) {
	s, e := open(t)
	sc := &Scene{
		PanoID: "pano-quay", Lat: -33.04580, Lon: -71.61950, Heading: 90,
		Description: "blue fishing boats stacked on a cobblestone quay",
		Weather:     "overcast drizzle", Region: "Cerro Alegre, Valparaiso",
		ImagePath: "x.jpg", EmbedModel: e.Name(), Perceiver: "test",
		Objects: []string{"crane"},
	}
	sc.EmbedText = EmbedTextFor(sc)
	vec, err := e.Embed(context.Background(), sc.EmbedText)
	if err != nil {
		t.Fatal(err)
	}
	if err := s.InsertScene(sc, vec); err != nil {
		t.Fatal(err)
	}
	byID, err := s.Scene(sc.ID)
	if err != nil {
		t.Fatal(err)
	}
	assertPlaceMetadata(t, byID, sc)
	hits, err := s.Similar(vec, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Scene.ID != sc.ID {
		t.Fatalf("similarity hits = %+v", hits)
	}
	assertPlaceMetadata(t, hits[0].Scene, sc)
	if strings.Contains(byID.EmbedText, "LATLNG") || strings.Contains(byID.EmbedText, sc.Weather) || strings.Contains(byID.EmbedText, sc.Region) {
		t.Fatalf("stored embed text still includes place metadata: %q", byID.EmbedText)
	}
}

func assertPlaceMetadata(t *testing.T, got, want *Scene) {
	t.Helper()
	if math.Abs(got.Lat-want.Lat) > 1e-9 || math.Abs(got.Lon-want.Lon) > 1e-9 || got.Weather != want.Weather || got.Region != want.Region {
		t.Fatalf("place metadata lat=%v lon=%v weather=%q region=%q; want lat=%v lon=%v weather=%q region=%q",
			got.Lat, got.Lon, got.Weather, got.Region, want.Lat, want.Lon, want.Weather, want.Region)
	}
}

func cosine(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i] * b[i])
	}
	return s
}

// previousSchema is the database the ad-hoc Open used to create: full tables, including
// anchor notes/copyright/image, and no goose version table.
const previousSchema = `
CREATE TABLE meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT, started_at TEXT NOT NULL, seed TEXT, mode TEXT);
CREATE TABLE visits (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL);
CREATE TABLE scenes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL, pitch REAL NOT NULL, fov REAL NOT NULL,
  image_path TEXT NOT NULL, description TEXT NOT NULL, weather TEXT NOT NULL, region TEXT NOT NULL,
  objects TEXT NOT NULL DEFAULT '[]', note TEXT NOT NULL DEFAULT '',
  embed_text TEXT NOT NULL, embed_model TEXT NOT NULL, perceiver TEXT NOT NULL);
CREATE TABLE entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id),
  entity TEXT NOT NULL, entity_norm TEXT NOT NULL, type TEXT NOT NULL);
CREATE TABLE anchors (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id), ts TEXT NOT NULL,
  title TEXT NOT NULL, observation TEXT NOT NULL, log_ref TEXT,
  notes TEXT NOT NULL DEFAULT '[]', copyright TEXT NOT NULL DEFAULT '', image BLOB NOT NULL DEFAULT X'');
CREATE TABLE working (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  verb TEXT NOT NULL, arg TEXT, result TEXT NOT NULL);
CREATE TABLE thoughts (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  thought TEXT NOT NULL, reasoning TEXT NOT NULL DEFAULT '');
`

const previousScenesTable = `
CREATE TABLE scenes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL, pitch REAL NOT NULL, fov REAL NOT NULL,
  image_path TEXT NOT NULL, description TEXT NOT NULL, weather TEXT NOT NULL, region TEXT NOT NULL,
  objects TEXT NOT NULL DEFAULT '[]', note TEXT NOT NULL DEFAULT '',
  embed_text TEXT NOT NULL, embed_model TEXT NOT NULL, perceiver TEXT NOT NULL);
`

func TestUserVersionFallback_BuildsSchemaWithoutGoose(t *testing.T) {
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "fallback.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	if err := migrations.ApplyFallback(context.Background(), db, 8); err != nil {
		t.Fatal(err)
	}
	var version int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&version); err != nil || version != 5 {
		t.Fatalf("user_version = %d, %v", version, err)
	}
	var name string
	if err := db.QueryRow(`SELECT name FROM sqlite_master WHERE name='scene_vec'`).Scan(&name); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`SELECT COUNT(*) FROM goose_db_version`); err == nil {
		t.Fatal("fallback must not require the goose version table")
	}
}

func TestFreshDatabaseMigratesToLatest(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	dbPath := filepath.Join(t.TempDir(), "fresh.db")
	s, err := Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession("fresh", "test"); err != nil {
		t.Fatal(err)
	}
	assertLatestMigration(t, s.DB)
	for _, table := range []string{"meta", "sessions", "visits", "scenes", "entities", "anchors", "working", "thoughts", "scene_vec"} {
		var name string
		if err := s.DB.QueryRow(`SELECT name FROM sqlite_master WHERE name=?`, table).Scan(&name); err != nil {
			t.Fatalf("missing table %s: %v", table, err)
		}
	}
	var cols int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('anchors') WHERE name IN ('notes','copyright','image')`).Scan(&cols); err != nil || cols != 3 {
		t.Fatalf("anchor columns = %d, %v", cols, err)
	}
	var place int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM pragma_table_info('scenes') WHERE name IN ('lat','lon','weather','region')`).Scan(&place); err != nil || place != 4 {
		t.Fatalf("scene place columns = %d, %v", place, err)
	}
	rows := migrationRowCount(t, s.DB)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	assertLatestMigration(t, s.DB)
	if got := migrationRowCount(t, s.DB); got != rows {
		t.Fatalf("re-open changed goose version rows from %d to %d", rows, got)
	}
	var sessions int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM sessions`).Scan(&sessions); err != nil || sessions != 1 {
		t.Fatalf("sessions = %d, %v", sessions, err)
	}
}

func TestPreviousSchemaMigratesWithoutLosingRows(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	dir := t.TempDir()
	dbPath := filepath.Join(dir, "old.db")
	db, err := sql.Open("sqlite3", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(previousSchema); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(fmt.Sprintf(`CREATE VIRTUAL TABLE scene_vec USING vec0(scene_id INTEGER PRIMARY KEY, embedding float[%d] distance_metric=cosine)`, emb.Dim())); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO sessions(started_at,seed,mode) VALUES ('t','seed','test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO visits(session_id,turn,ts,pano_id,lat,lon,heading) VALUES (1,1,'t','p1',-33.04,-71.61,90)`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,embed_text,embed_model,perceiver)
		VALUES (1,1,'t','p1',-33.0458,-71.6195,90,0,90,'x.jpg','blue boats on the quay','overcast drizzle','Cerro Alegre, Valparaiso','VISUAL: blue boats','hash','test')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO entities(scene_id,entity,entity_norm,type) VALUES (1,'Muelle Prat','muelle prat','place')`); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO anchors(scene_id,ts,title,observation,notes,copyright,image) VALUES (1,'t','keep me','still here','["night"]','Google',X'aabb')`); err != nil {
		t.Fatal(err)
	}
	vec := make([]float32, emb.Dim())
	vec[0] = 1
	blob, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO scene_vec(scene_id, embedding) VALUES (1, ?)`, blob); err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO meta(k,v) VALUES ('embed_model',?),('embed_dim',?),('vec_version','pre')`, emb.Name(), emb.Dim()); err != nil {
		t.Fatal(err)
	}
	if err := db.Close(); err != nil {
		t.Fatal(err)
	}

	s, err := Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	assertKeptRows(t, s)
	assertLatestMigration(t, s.DB)
	versionRows := migrationRowCount(t, s.DB)
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	assertKeptRows(t, s)
	assertLatestMigration(t, s.DB)
	if got := migrationRowCount(t, s.DB); got != versionRows {
		t.Fatalf("re-open changed goose version rows from %d to %d", versionRows, got)
	}
}

func assertKeptRows(t *testing.T, s *Store) {
	t.Helper()
	var description, weather, region, title, notes string
	var lat, lon float64
	var entityCount, visitCount, vecCount int
	if err := s.DB.QueryRow(`SELECT description, lat, lon, weather, region FROM scenes WHERE id=1`).Scan(&description, &lat, &lon, &weather, &region); err != nil {
		t.Fatal(err)
	}
	if description != "blue boats on the quay" || weather != "overcast drizzle" || region != "Cerro Alegre, Valparaiso" || lat != -33.0458 || lon != -71.6195 {
		t.Fatalf("scene changed: %q %v %v %q %q", description, lat, lon, weather, region)
	}
	if err := s.DB.QueryRow(`SELECT title, notes FROM anchors WHERE id=1`).Scan(&title, &notes); err != nil || title != "keep me" || notes != `["night"]` {
		t.Fatalf("anchor changed: %q %q %v", title, notes, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM entities`).Scan(&entityCount); err != nil || entityCount != 1 {
		t.Fatalf("entities = %d, %v", entityCount, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM visits`).Scan(&visitCount); err != nil || visitCount != 1 {
		t.Fatalf("visits = %d, %v", visitCount, err)
	}
	// The old database has no embed-text format record, so its vector is of
	// unknown format: kept, but moved out of the similarity index.
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM scene_vec`).Scan(&vecCount); err != nil || vecCount != 0 {
		t.Fatalf("scene_vec = %d, %v; want the unknown-format vector out of the index", vecCount, err)
	}
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM scene_vec_retired WHERE scene_id=1`).Scan(&vecCount); err != nil || vecCount != 1 {
		t.Fatalf("scene_vec_retired = %d, %v; want the unknown-format vector kept", vecCount, err)
	}
}

func assertLatestMigration(t *testing.T, db *sql.DB) {
	t.Helper()
	var latest int
	if err := db.QueryRow(`SELECT MAX(version_id) FROM goose_db_version`).Scan(&latest); err != nil {
		t.Fatalf("migration version: %v", err)
	}
	if latest != 5 {
		t.Fatalf("migration version = %d, want 5", latest)
	}
	var userVersion int
	if err := db.QueryRow(`PRAGMA user_version`).Scan(&userVersion); err != nil || userVersion != 5 {
		t.Fatalf("user_version = %d, %v", userVersion, err)
	}
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM goose_db_version WHERE version_id IN (1,2,3,4,5)`).Scan(&n); err != nil || n != 5 {
		t.Fatalf("applied versions = %d, %v", n, err)
	}
}

func migrationRowCount(t *testing.T, db *sql.DB) int {
	t.Helper()
	var n int
	if err := db.QueryRow(`SELECT COUNT(*) FROM goose_db_version`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

// TestDashboardJSONKeys pins the JSON keys the dashboard reads; they were map
// keys before Stats and History became structs.
func TestDashboardJSONKeys(t *testing.T) {
	keys := func(v any) []string {
		raw, _ := json.Marshal(v)
		var m map[string]any
		_ = json.Unmarshal(raw, &m)
		var out []string
		for k := range m {
			out = append(out, k)
		}
		sort.Strings(out)
		return strings.Fields(strings.Join(out, " "))
	}
	tests := []struct {
		name string
		v    any
		want string
	}{
		{"stats", Stats{}, "anchors embeddings entities noted_scenes scenes sessions visits"},
		{"history", History{}, "anchors notes thoughts visits"},
		{"visit", HistoryVisit{}, "lat lng pano ts"},
		{"anchor", HistoryAnchor{}, "copyright description entities fov has_image heading id lat lng notes objects observation pano pitch region title ts weather"},
		{"entity", HistoryEntity{}, "entity type"},
		{"note", HistoryNote{}, "heading lat lng note ts"},
		{"thought", HistoryThought{}, "thought ts turn"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := strings.Join(keys(tt.v), " "); got != tt.want {
				t.Fatalf("keys = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestNearby_Antimeridian(t *testing.T) {
	s, e := open(t)
	add(t, s, e, "west", 0, -179.99997, "a blue door at the date line")
	hits, err := s.Nearby(0, 179.99997, 20, 5)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Scene.PanoID != "west" {
		t.Fatalf("nearby across ±180 = %#v", hits)
	}
	s.RecordVisit(1, "west", 0, -179.99997, 0)
	n, panos := s.VisitCountNear(0, 179.99997, 20)
	if n != 1 || panos != 1 {
		t.Fatalf("visits across ±180 = %d panos %d", n, panos)
	}
}

// TestOpen_RetiresLegacyEmbedText opens a database written before the visual
// format and before the per-row marker. Its legacy vector leaves the index but
// is kept, and the stored embed text is not rewritten.
func TestOpen_RetiresLegacyEmbedText(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	path := writeBa1d028DB(t, emb.Name(), emb.Dim(), "", legacyScenes[:1])

	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	got, err := s.Scene(1)
	if err != nil {
		t.Fatal(err)
	}
	if got.EmbedText != legacyScenes[0].embedText {
		t.Fatalf("embed text changed: %q", got.EmbedText)
	}
	if got.Description != "a red door" || got.Weather != "rain" {
		t.Fatalf("scene metadata = %+v", got)
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=1`); n != 0 {
		t.Fatalf("stale vector still indexed = %d", n)
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec_retired WHERE scene_id=1`); n != 1 {
		t.Fatalf("retired vectors kept = %d, want 1", n)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// A second open is the retry: the version is stamped, and nothing changes.
	s, err = Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec WHERE scene_id=1`); n != 0 {
		t.Fatalf("retry restored a stale vector, count = %d", n)
	}
	if n := count(t, s.DB, `SELECT COUNT(*) FROM scene_vec_retired WHERE scene_id=1`); n != 1 {
		t.Fatalf("retry lost the retired vector, count = %d", n)
	}
	var version string
	if err := s.DB.QueryRow(`SELECT v FROM meta WHERE k='embed_text'`).Scan(&version); err != nil || version != embedTextVersion {
		t.Fatalf("embed text version = %q, %v", version, err)
	}
}

func TestOpen_RejectsUnknownEmbedTextVersion(t *testing.T) {
	path := filepath.Join(t.TempDir(), "m.db")
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession("test", "test"); err != nil {
		t.Fatal(err)
	}
	sc := add(t, s, emb, "kept", -33.04, -71.62, "a red door")
	if _, err := s.DB.Exec(`UPDATE meta SET v=? WHERE k='embed_text'`, "future-v2"); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	reopened, err := Open(path, emb.Name(), emb.Dim())
	if err == nil {
		reopened.Close()
		t.Fatal("opened a database with an unknown embed-text version")
	}
	if !strings.Contains(err.Error(), "future-v2") || !strings.Contains(err.Error(), "new -db") {
		t.Fatalf("missing format or upgrade path: %v", err)
	}
	db, err := sql.Open("sqlite3", path)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var storedText string
	if err := db.QueryRow(`SELECT embed_text FROM scenes JOIN scene_vec ON scenes.id=scene_vec.scene_id WHERE scenes.id=?`, sc.ID).Scan(&storedText); err != nil || storedText != sc.EmbedText {
		t.Fatalf("history changed: text=%q, err=%v", storedText, err)
	}
}

func TestOpen_AdoptsUnversionedVisualEmbedText(t *testing.T) {
	path := filepath.Join(t.TempDir(), "visual.db")
	emb := apimock.NewOpenRouter(t, 128).Embedder()
	s, err := Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	if err := s.StartSession("test", "test"); err != nil {
		t.Fatal(err)
	}
	// A sign can literally contain "REGION:" without being legacy metadata.
	scene := add(t, s, emb, "visual", -33.04, -71.62, "a sign reading:\nREGION: WEST")
	vec, err := emb.Embed(t.Context(), scene.EmbedText)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`DELETE FROM meta WHERE k='embed_text'`); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	s, err = Open(path, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { s.Close() })
	hits, err := s.Similar(vec, 3, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(hits) != 1 || hits[0].Scene.ID != scene.ID || hits[0].Similarity < 0.999 {
		t.Fatalf("similar after versioning = %+v; want the preserved visual vector for scene %d", hits, scene.ID)
	}
	if hits[0].Scene.EmbedText != scene.EmbedText {
		t.Fatalf("versioning rewrote valid visual text: %q", hits[0].Scene.EmbedText)
	}
}

func TestUserVersionFallback_ResumesAfterVectorMigrationFailure(t *testing.T) {
	ctx := t.Context()
	db, err := sql.Open("sqlite3", filepath.Join(t.TempDir(), "resume.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { db.Close() })
	db.SetMaxOpenConns(1)

	if err := migrations.ApplyFallback(ctx, db, -1); err == nil {
		t.Fatal("fallback succeeded with an invalid vector dimension")
	}
	if got, err := migrations.UserVersion(ctx, db); err != nil || got != 3 {
		t.Fatalf("user_version after vector failure = %d, %v; want last completed version 3", got, err)
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO meta(k,v) VALUES ('resume-test','keep')`); err != nil {
		t.Fatal(err)
	}

	for range 2 { // Recover once, then verify an already migrated database can be reopened safely.
		if err := migrations.ApplyFallback(ctx, db, 3); err != nil {
			t.Fatal(err)
		}
		if got, err := migrations.UserVersion(ctx, db); err != nil || got != int(migrations.LatestVersion) {
			t.Fatalf("user_version after recovery = %d, %v; want %d", got, err, migrations.LatestVersion)
		}
	}
	if _, err := db.ExecContext(ctx, `INSERT INTO scene_vec(scene_id,embedding) VALUES (1,'[1,0,0]')`); err != nil {
		t.Fatalf("recovered index rejected a vector of the configured width: %v", err)
	}
	var value string
	if err := db.QueryRowContext(ctx, `SELECT v FROM meta WHERE k='resume-test'`).Scan(&value); err != nil || value != "keep" {
		t.Fatalf("metadata after recovery = %q, %v; want keep", value, err)
	}
}
