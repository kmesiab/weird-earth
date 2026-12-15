package memory

import "encoding/json"

// Stats is the row counts shown on the dashboard.
type Stats struct {
	Embeddings  int `json:"embeddings"`
	Scenes      int `json:"scenes"`
	Entities    int `json:"entities"`
	Visits      int `json:"visits"`
	Anchors     int `json:"anchors"`
	NotedScenes int `json:"noted_scenes"`
	Sessions    int `json:"sessions"`
}

// Stats returns row counts for the dashboard.
func (s *Store) Stats() Stats {
	var out Stats
	for _, c := range []struct {
		q   string
		dst *int
	}{
		{`SELECT COUNT(*) FROM scene_vec`, &out.Embeddings},
		{`SELECT COUNT(*) FROM scenes`, &out.Scenes},
		{`SELECT COUNT(*) FROM entities`, &out.Entities},
		{`SELECT COUNT(*) FROM visits`, &out.Visits},
		{`SELECT COUNT(*) FROM anchors`, &out.Anchors},
		{`SELECT COUNT(*) FROM scenes WHERE note <> ''`, &out.NotedScenes},
		{`SELECT COUNT(*) FROM sessions`, &out.Sessions},
	} {
		_ = s.DB.QueryRow(c.q).Scan(c.dst)
	}
	return out
}

// History is earlier-session activity for the dashboard. Empty sections are
// nil and encode as null.
type History struct {
	Visits   []HistoryVisit   `json:"visits"`
	Anchors  []HistoryAnchor  `json:"anchors"`
	Notes    []HistoryNote    `json:"notes"`
	Thoughts []HistoryThought `json:"thoughts"`
}

// HistoryVisit is one panorama stop from an earlier session.
type HistoryVisit struct {
	Pano string  `json:"pano"`
	Lat  float64 `json:"lat"`
	Lng  float64 `json:"lng"`
	TS   string  `json:"ts"`
}

// HistoryAnchor is one captain's-log entry with its scene.
type HistoryAnchor struct {
	ID          int64           `json:"id"`
	Title       string          `json:"title"`
	Observation string          `json:"observation"`
	Description string          `json:"description"`
	Region      string          `json:"region"`
	TS          string          `json:"ts"`
	Notes       []string        `json:"notes"`
	Copyright   string          `json:"copyright"`
	Pano        string          `json:"pano"`
	HasImage    bool            `json:"has_image"`
	Lat         float64         `json:"lat"`
	Lng         float64         `json:"lng"`
	Heading     float64         `json:"heading"`
	Pitch       float64         `json:"pitch"`
	FOV         float64         `json:"fov"`
	Weather     string          `json:"weather"`
	Objects     []string        `json:"objects"`
	Entities    []HistoryEntity `json:"entities"`
}

// HistoryEntity is one proper noun seen in an anchor's scene.
type HistoryEntity struct {
	Entity string `json:"entity"`
	Type   string `json:"type"`
}

// HistoryNote is one take_notes entry bound to a scene.
type HistoryNote struct {
	Note    string  `json:"note"`
	TS      string  `json:"ts"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
	Heading float64 `json:"heading"`
}

// HistoryThought is one public field note. The reasoning column is never read.
type HistoryThought struct {
	Turn    int    `json:"turn"`
	TS      string `json:"ts"`
	Thought string `json:"thought"`
}

// History returns recent visits, anchors and notes from earlier sessions for the dashboard.
func (s *Store) History(limit int) History {
	var out History
	if rows, err := s.DB.Query(`SELECT pano_id, lat, lon, ts FROM visits WHERE session_id<>? ORDER BY id DESC LIMIT ?`, s.SessionID, limit); err == nil {
		for rows.Next() {
			var v HistoryVisit
			if rows.Scan(&v.Pano, &v.Lat, &v.Lng, &v.TS) == nil {
				out.Visits = append(out.Visits, v)
			}
		}
		rows.Close()
	}
	var anchorScenes []int64
	if rows, err := s.DB.Query(`SELECT a.id, a.scene_id, a.title, a.observation, a.ts, a.notes, a.copyright, length(a.image)>0,
		s.pano_id, s.lat, s.lon, s.heading, s.pitch, s.fov, s.region, s.description, s.weather, s.objects
		FROM anchors a JOIN scenes s ON s.id=a.scene_id ORDER BY a.id DESC LIMIT ?`, limit); err == nil {
		for rows.Next() {
			var a HistoryAnchor
			var sceneID int64
			var notesJSON, objectsJSON string
			if rows.Scan(&a.ID, &sceneID, &a.Title, &a.Observation, &a.TS, &notesJSON, &a.Copyright, &a.HasImage, &a.Pano, &a.Lat, &a.Lng, &a.Heading, &a.Pitch, &a.FOV, &a.Region, &a.Description, &a.Weather, &objectsJSON) == nil {
				_ = json.Unmarshal([]byte(notesJSON), &a.Notes)
				_ = json.Unmarshal([]byte(objectsJSON), &a.Objects)
				out.Anchors = append(out.Anchors, a)
				anchorScenes = append(anchorScenes, sceneID)
			}
		}
		rows.Close()
	}
	for i, sceneID := range anchorScenes {
		if entityRows, err := s.DB.Query(`SELECT entity,type FROM entities WHERE scene_id=? ORDER BY id`, sceneID); err == nil {
			for entityRows.Next() {
				var e HistoryEntity
				if entityRows.Scan(&e.Entity, &e.Type) == nil {
					out.Anchors[i].Entities = append(out.Anchors[i].Entities, e)
				}
			}
			entityRows.Close()
		}
	}
	if rows, err := s.DB.Query(`SELECT note, ts, lat, lon, heading FROM scenes WHERE note<>'' ORDER BY id DESC LIMIT ?`, limit); err == nil {
		for rows.Next() {
			var n HistoryNote
			if rows.Scan(&n.Note, &n.TS, &n.Lat, &n.Lng, &n.Heading) == nil {
				out.Notes = append(out.Notes, n)
			}
		}
		rows.Close()
	}
	if rows, err := s.DB.Query(`SELECT turn, ts, thought FROM thoughts WHERE session_id<>? ORDER BY id DESC LIMIT ?`, s.SessionID, limit); err == nil {
		for rows.Next() {
			var t HistoryThought
			if rows.Scan(&t.Turn, &t.TS, &t.Thought) == nil {
				out.Thoughts = append(out.Thoughts, t)
			}
		}
		rows.Close()
	}
	return out
}
