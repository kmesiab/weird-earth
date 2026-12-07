package memory

import (
	"context"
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
	if err := s.InsertAnchor(a.ID, "odd sculpture", "obs", "sha"); err != nil {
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
	if err := s.InsertAnchor(sc.ID, "The Tiny Doors", "A row of miniature doors hides beneath the stairs.", "abc123 /captains-log/log/entry.md"); err != nil {
		t.Fatal(err)
	}
	h := s.History(10)
	anchors, ok := h["anchors"].([]map[string]any)
	if !ok || len(anchors) != 1 {
		t.Fatalf("anchors = %#v", h["anchors"])
	}
	if anchors[0]["observation"] != "A row of miniature doors hides beneath the stairs." || anchors[0]["description"] != sc.Description {
		t.Fatalf("captain log details = %#v", anchors[0])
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
