package memory

import (
	"database/sql"
	"encoding/json"

	"github.com/kmesiab/weird-earth/internal/novelty"
)

// ---------- anchors (semantic memory of logged oddities) ----------

type Anchor struct {
	ID          int64
	SceneID     int64
	Title       string
	Observation string
	Similarity  float64
	// Place metadata from the anchored scene. It is stored on the scene, not
	// in the embedding, and is returned with the duplicate so callers still
	// know where the earlier oddity was.
	Lat, Lon float64
	Weather  string
	Region   string
}

type AnchorEntry struct {
	SceneID     int64
	Title       string
	Observation string
	Notes       []string
	Copyright   string
	Image       []byte
}

func (s *Store) InsertAnchor(a AnchorEntry) (int64, error) {
	fieldNotes := a.Notes
	if fieldNotes == nil {
		fieldNotes = []string{}
	}
	if a.Image == nil {
		a.Image = []byte{}
	}
	notes, err := json.Marshal(fieldNotes)
	if err != nil {
		return 0, err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback() }()
	r, err := tx.Exec(`INSERT INTO anchors(scene_id,ts,title,observation,notes,copyright,image) VALUES (?,?,?,?,?,?,?)`,
		a.SceneID, now(), a.Title, a.Observation, string(notes), a.Copyright, a.Image)
	if err != nil {
		return 0, err
	}
	id, err := r.LastInsertId()
	if err != nil {
		return 0, err
	}
	return id, tx.Commit()
}

func (s *Store) AnchorImage(id int64) ([]byte, error) {
	var image []byte
	err := s.DB.QueryRow(`SELECT image FROM anchors WHERE id=?`, id).Scan(&image)
	return image, err
}

// DuplicateJudge decides whether a capture duplicates a logged anchor.
// novelty.Gate is the concrete type; the harness passes its one gate.
type DuplicateJudge interface {
	Duplicate(samePano *novelty.AnchorRef, matches []novelty.Match) *novelty.AnchorRef
}

// DuplicateAnchor loads anchor rows and asks judge to decide. The threshold
// comparison lives in that one component, not here.
func (s *Store) DuplicateAnchor(vec []float32, pano string, sceneID int64, judge DuplicateJudge) (*Anchor, error) {
	same, err := s.anchorByPano(pano)
	if err != nil {
		return nil, err
	}
	hits, err := s.Similar(vec, 20, sceneID)
	if err != nil {
		return nil, err
	}
	matches := make([]novelty.Match, len(hits))
	anchored := map[int64]*Anchor{}
	for i, h := range hits {
		row, err := s.anchorForScene(h.Scene.ID)
		if err != nil {
			return nil, err
		}
		if row != nil {
			anchored[h.Scene.ID] = row
		}
		matches[i] = novelty.Match{ID: h.Scene.ID, Similarity: h.Similarity, Lat: h.Scene.Lat, Lon: h.Scene.Lon, PanoID: h.Scene.PanoID, Anchored: row != nil}
	}
	var sameRef *novelty.AnchorRef
	if same != nil {
		sameRef = &novelty.AnchorRef{ID: same.ID, SceneID: same.SceneID, Title: same.Title}
	}
	decided := judge.Duplicate(sameRef, matches)
	if decided == nil {
		return nil, nil
	}
	if same != nil && decided.SceneID == same.SceneID {
		same.Similarity = decided.Similarity
		return same, nil
	}
	row := anchored[decided.SceneID]
	if row == nil {
		return nil, nil
	}
	row.Similarity = decided.Similarity
	return row, nil
}

func (s *Store) anchorByPano(pano string) (*Anchor, error) {
	var a Anchor
	err := s.DB.QueryRow(`SELECT a.id,a.scene_id,a.title,a.observation,s.lat,s.lon,s.weather,s.region FROM anchors a JOIN scenes s ON s.id=a.scene_id
	  WHERE s.pano_id=? ORDER BY a.id LIMIT 1`, pano).Scan(&a.ID, &a.SceneID, &a.Title, &a.Observation, &a.Lat, &a.Lon, &a.Weather, &a.Region)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}

func (s *Store) anchorForScene(sceneID int64) (*Anchor, error) {
	var a Anchor
	err := s.DB.QueryRow(`SELECT a.id,a.scene_id,a.title,a.observation,s.lat,s.lon,s.weather,s.region FROM anchors a JOIN scenes s ON s.id=a.scene_id
	  WHERE a.scene_id=? LIMIT 1`, sceneID).Scan(&a.ID, &a.SceneID, &a.Title, &a.Observation, &a.Lat, &a.Lon, &a.Weather, &a.Region)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return &a, nil
}
