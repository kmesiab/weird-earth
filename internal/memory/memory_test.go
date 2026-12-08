package memory

import (
	"context"
	"database/sql"
	"os"
	"path/filepath"
	"testing"

	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/vision"
)

func open(t *testing.T) (*Store, vision.Embedder) {
	t.Helper()
	e := vision.HashEmbedder{D: 128}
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
	if got := s.Stats()["embeddings"]; got != 2 {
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
	if _, err := s.InsertAnchor(AnchorEntry{SceneID: a.ID, Title: "odd sculpture", Observation: "obs", Image: []byte("jpeg")}); err != nil {
		t.Fatal(err)
	}
	b := add(t, s, e, "p1", 35.66, 139.70, "odd sculpture again")
	v, _ := e.Embed(context.Background(), b.EmbedText)
	dup, err := s.DuplicateAnchor(v, "p1", b.ID, 0.92)
	if err != nil || dup == nil {
		t.Fatalf("expected duplicate, got %v %v", dup, err)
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
	anchors, ok := h["anchors"].([]map[string]any)
	if !ok || len(anchors) != 1 {
		t.Fatalf("anchors = %#v", h["anchors"])
	}
	if anchors[0]["observation"] != "A row of miniature doors hides beneath the stairs." || anchors[0]["description"] != sc.Description || anchors[0]["id"] == nil {
		t.Fatalf("captain log details = %#v", anchors[0])
	}
	if anchors[0]["has_image"] != true {
		t.Fatalf("captain log image marker = %#v", anchors[0]["has_image"])
	}
	image, err := s.AnchorImage(anchors[0]["id"].(int64))
	if err != nil || string(image) != "jpeg bytes" {
		t.Fatalf("anchor image = %q, %v", image, err)
	}
	notes, ok := anchors[0]["notes"].([]string)
	if !ok || len(notes) != 1 || notes[0] != "come back at night" || anchors[0]["copyright"] != "Google" {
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
	if _, err := legacy.Exec(`CREATE TABLE anchors (id INTEGER PRIMARY KEY, scene_id INTEGER NOT NULL, ts TEXT NOT NULL, title TEXT NOT NULL, observation TEXT NOT NULL, log_ref TEXT)`); err != nil {
		t.Fatal(err)
	}
	if err := legacy.Close(); err != nil {
		t.Fatal(err)
	}

	emb := vision.HashEmbedder{D: 128}
	s, err := Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = s.Close() }()
	if err := s.StartSession("legacy", "test"); err != nil {
		t.Fatal(err)
	}
	sc := add(t, s, emb, "legacy-pano", 35.66, 139.70, "legacy scene")
	markdownPath := filepath.Join(dir, "old.md")
	if err := os.WriteFile(markdownPath, []byte("# Old entry\n\n## Field notes since last entry\n\n- Look up at the lantern.\n- Return after dark.\n\n## What the eyes saw\n\nA lane.\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "old.jpg"), []byte("old jpeg bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`UPDATE scenes SET image_path=? WHERE id=?`, filepath.Join(dir, "missing.jpg"), sc.ID); err != nil {
		t.Fatal(err)
	}
	if _, err := s.DB.Exec(`INSERT INTO anchors(scene_id,ts,title,observation,log_ref) VALUES (?,?,?,?,?)`, sc.ID, now(), "Old entry", "legacy note", "oldsha "+markdownPath); err != nil {
		t.Fatal(err)
	}
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	s, err = Open(dbPath, emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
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
	anchors := history["anchors"].([]map[string]any)
	if len(anchors) != 1 {
		t.Fatalf("history anchors = %#v", anchors)
	}
	notes := anchors[0]["notes"].([]string)
	if len(notes) != 2 || notes[0] != "Look up at the lantern." || notes[1] != "Return after dark." {
		t.Fatalf("backfilled field notes = %#v", notes)
	}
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
	tsArr, ok := history["thoughts"].([]map[string]any)
	if !ok || len(tsArr) != 1 {
		t.Fatalf("expected one thought; got %#v", history["thoughts"])
	}
	// Reasoning column must never appear in API responses / History payloads.
	if _, exists := tsArr[0]["reasoning"]; exists {
		t.Fatal("reasoning field must not appear in History output — private chain of thought leaks")
	}
	if tsArr[0]["thought"] != "I notice a red gate beside a vending machine." {
		t.Fatalf("stored thought missing: %q", tsArr[0])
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
