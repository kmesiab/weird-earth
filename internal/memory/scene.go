package memory

import (
	"cmp"
	"database/sql"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"

	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/geo"
)

// ---------- scenes ----------

type Scene struct {
	ID                     int64
	SessionID              int64
	Turn                   int
	TS                     string
	PanoID                 string
	Lat, Lon, Heading      float64
	Pitch, FOV             float64
	ImagePath, Description string
	Weather, Region        string
	EmbedText, EmbedModel  string
	Perceiver              string
	Note                   string
	Entities               []entities.Entity
	Objects                []string
}

// SetNote binds note text to a scene and replaces its vector (re-embedded by the caller).
func (s *Store) SetNote(sceneID int64, note, embedText string, vec []float32) error {
	blob, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		return err
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	if _, err := tx.Exec(`UPDATE scenes SET note=?, embed_text=?, embed_format=? WHERE id=?`, note, embedText, embedTextVersion, sceneID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM scene_vec WHERE scene_id=?`, sceneID); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO scene_vec(scene_id, embedding) VALUES (?, ?)`, sceneID, blob); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) InsertScene(sc *Scene, vec []float32) error {
	if len(vec) != s.dim {
		return fmt.Errorf("embedding dim %d != store dim %d", len(vec), s.dim)
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer func() { _ = tx.Rollback() }() // no-op after Commit
	sc.TS, sc.SessionID = now(), s.SessionID
	r, err := tx.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,objects,note,embed_text,embed_model,perceiver,embed_format)
	  VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, sc.SessionID, sc.Turn, sc.TS, sc.PanoID, sc.Lat, sc.Lon, sc.Heading, sc.Pitch, sc.FOV,
		sc.ImagePath, sc.Description, sc.Weather, sc.Region, objectsJSON(sc.Objects), sc.Note, sc.EmbedText, sc.EmbedModel, sc.Perceiver, embedTextVersion)
	if err != nil {
		return err
	}
	if sc.ID, err = r.LastInsertId(); err != nil {
		return err
	}
	blob, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO scene_vec(scene_id, embedding) VALUES (?, ?)`, sc.ID, blob); err != nil {
		return err
	}
	for _, e := range sc.Entities {
		if _, err := tx.Exec(`INSERT INTO entities(scene_id,entity,entity_norm,type) VALUES (?,?,?,?)`, sc.ID, e.Text, Norm(e.Text), e.Type); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func objectsJSON(o []string) string {
	if o == nil {
		o = []string{}
	}
	b, _ := json.Marshal(o)
	return string(b)
}

func (s *Store) Scene(id int64) (*Scene, error) {
	sc := &Scene{}
	var objs string
	err := s.DB.QueryRow(`SELECT id,session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,objects,note,embed_text,embed_model,perceiver
	  FROM scenes WHERE id=?`, id).Scan(&sc.ID, &sc.SessionID, &sc.Turn, &sc.TS, &sc.PanoID, &sc.Lat, &sc.Lon, &sc.Heading, &sc.Pitch, &sc.FOV,
		&sc.ImagePath, &sc.Description, &sc.Weather, &sc.Region, &objs, &sc.Note, &sc.EmbedText, &sc.EmbedModel, &sc.Perceiver)
	if err != nil {
		return nil, err
	}
	_ = json.Unmarshal([]byte(objs), &sc.Objects)
	rows, err := s.DB.Query(`SELECT entity,type FROM entities WHERE scene_id=? ORDER BY id`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var e entities.Entity
		if err := rows.Scan(&e.Text, &e.Type); err != nil {
			return nil, err
		}
		sc.Entities = append(sc.Entities, e)
	}
	return sc, rows.Err()
}

// Hit is a memory search result.
type Hit struct {
	Scene      *Scene
	Similarity float64 // cosine similarity (1 - cosine distance); 0 for non-vector hits
	DistM      float64 // metres from the query point, if given
	Why        string
}

// Similar runs a kNN query over scene embeddings (sqlite-vec), excluding one scene id.
func (s *Store) Similar(vec []float32, k int, exclude int64) ([]Hit, error) {
	blob, err := sqlite_vec.SerializeFloat32(vec)
	if err != nil {
		return nil, err
	}
	rows, err := s.DB.Query(`SELECT scene_id, distance FROM scene_vec WHERE embedding MATCH ? AND k = ? ORDER BY distance`, blob, k+1)
	if err != nil {
		return nil, err
	}
	type idDist struct {
		id int64
		d  float64
	}
	var ids []idDist
	for rows.Next() {
		var x idDist
		if err := rows.Scan(&x.id, &x.d); err != nil {
			rows.Close()
			return nil, err
		}
		if x.id != exclude {
			ids = append(ids, x)
		}
	}
	rows.Close()
	var hits []Hit
	for _, x := range ids {
		if len(hits) == k {
			break
		}
		sc, err := s.Scene(x.id)
		if err != nil {
			return nil, err
		}
		hits = append(hits, Hit{Scene: sc, Similarity: 1 - x.d, Why: "vector"})
	}
	return hits, nil
}

// rowsInRadius selects rows whose latitude is inside the bounding box and whose
// longitude is inside one of the spans geo.LonSpans returns. A single BETWEEN
// misses neighbors across ±180.
func rowsInRadius(db *sql.DB, selectFrom string, lat, lon, radiusM float64) (*sql.Rows, error) {
	minLat, maxLat, minLon, maxLon := geo.BBox(lat, lon, radiusM)
	spans := geo.LonSpans(minLon, maxLon)
	var b strings.Builder
	b.WriteString(selectFrom)
	b.WriteString(` WHERE lat BETWEEN ? AND ? AND (`)
	args := make([]any, 0, 2+2*len(spans))
	args = append(args, minLat, maxLat)
	for i, sp := range spans {
		if i > 0 {
			b.WriteString(` OR `)
		}
		b.WriteString(`lon BETWEEN ? AND ?`)
		args = append(args, sp[0], sp[1])
	}
	b.WriteString(`)`)
	return db.Query(b.String(), args...)
}

// Nearby returns scenes within radiusM (bbox prefilter in SQL, exact haversine in Go).
func (s *Store) Nearby(lat, lon, radiusM float64, limit int) ([]Hit, error) {
	rows, err := rowsInRadius(s.DB, `SELECT id, lat, lon FROM scenes`, lat, lon, radiusM)
	if err != nil {
		return nil, err
	}
	type cand struct {
		id   int64
		dist float64
	}
	var cs []cand
	for rows.Next() {
		var id int64
		var la, lo float64
		if err := rows.Scan(&id, &la, &lo); err != nil {
			rows.Close()
			return nil, err
		}
		if dm := geo.HaversineM(lat, lon, la, lo); dm <= radiusM {
			cs = append(cs, cand{id, dm})
		}
	}
	rows.Close()
	slices.SortFunc(cs, func(a, b cand) int { return cmp.Compare(a.dist, b.dist) })
	var hits []Hit
	for _, c := range cs[:min(limit, len(cs))] {
		sc, err := s.Scene(c.id)
		if err != nil {
			return nil, err
		}
		hits = append(hits, Hit{Scene: sc, DistM: c.dist, Why: "proximity"})
	}
	return hits, nil
}
