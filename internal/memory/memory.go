// Package memory is the harness's long-term memory: an SQLite DB with the sqlite-vec
// extension holding every scene (description + context + embedding), the named entities
// seen in it, spatial visits, and anchors (logged oddities). Short-term memory is an
// in-process rolling window, mirrored to the `working` table so a session can reload it.
package memory

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	sqlite_vec "github.com/asg017/sqlite-vec-go-bindings/cgo"
	_ "github.com/mattn/go-sqlite3" // registers the "sqlite3" database/sql driver (cgo)

	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/geo"
)

func init() { sqlite_vec.Auto() } // register sqlite-vec on every new connection

const schema = `
CREATE TABLE IF NOT EXISTS meta (k TEXT PRIMARY KEY, v TEXT NOT NULL);
CREATE TABLE IF NOT EXISTS sessions (
  id INTEGER PRIMARY KEY AUTOINCREMENT, started_at TEXT NOT NULL, seed TEXT, mode TEXT);
-- spatial memory: every panorama the explorer stood in
CREATE TABLE IF NOT EXISTS visits (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL);
CREATE INDEX IF NOT EXISTS visits_latlon ON visits(lat, lon);
CREATE INDEX IF NOT EXISTS visits_pano ON visits(pano_id);
-- one row per take_picture/drop_anchor frame that went through perception
CREATE TABLE IF NOT EXISTS scenes (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  pano_id TEXT NOT NULL, lat REAL NOT NULL, lon REAL NOT NULL, heading REAL NOT NULL, pitch REAL NOT NULL, fov REAL NOT NULL,
  image_path TEXT NOT NULL, description TEXT NOT NULL, weather TEXT NOT NULL, region TEXT NOT NULL,
  objects TEXT NOT NULL DEFAULT '[]', -- JSON array of object class labels
  note TEXT NOT NULL DEFAULT '',     -- explorer's take_notes text bound to this scene
  embed_text TEXT NOT NULL, embed_model TEXT NOT NULL, perceiver TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS scenes_latlon ON scenes(lat, lon);
-- named entities (proper nouns / signage) per scene
CREATE TABLE IF NOT EXISTS entities (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id),
  entity TEXT NOT NULL, entity_norm TEXT NOT NULL, type TEXT NOT NULL);
CREATE INDEX IF NOT EXISTS entities_norm ON entities(entity_norm);
CREATE INDEX IF NOT EXISTS entities_scene ON entities(scene_id);
-- semantic memory of what has already been judged weird and logged
CREATE TABLE IF NOT EXISTS anchors (
  id INTEGER PRIMARY KEY AUTOINCREMENT, scene_id INTEGER NOT NULL REFERENCES scenes(id), ts TEXT NOT NULL,
  title TEXT NOT NULL, observation TEXT NOT NULL,
  log_ref TEXT, -- legacy Git reference for one-time migration; new entries are SQLite-only
  notes TEXT NOT NULL DEFAULT '[]', copyright TEXT NOT NULL DEFAULT '', image BLOB NOT NULL DEFAULT X'');
-- persisted short-term window
CREATE TABLE IF NOT EXISTS working (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  verb TEXT NOT NULL, arg TEXT, result TEXT NOT NULL);
-- per-turn explorer field notes and model chain-of-thought
CREATE TABLE IF NOT EXISTS thoughts (
  id INTEGER PRIMARY KEY AUTOINCREMENT, session_id INTEGER NOT NULL, turn INTEGER NOT NULL, ts TEXT NOT NULL,
  thought TEXT NOT NULL, reasoning TEXT NOT NULL DEFAULT '');
CREATE INDEX IF NOT EXISTS thoughts_session ON thoughts(session_id, turn);
`

type Store struct {
	DB        *sql.DB
	SessionID int64
	dim       int
	Window    *Window
}

// Open creates/opens the DB, verifies sqlite-vec, and pins the embedding model+dim
// (mixing embedding spaces in one index would make similarity meaningless).
func Open(path, embedModel string, dim int) (*Store, error) {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return nil, err
	}
	db, err := sql.Open("sqlite3", path+"?_journal_mode=WAL&_busy_timeout=5000")
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	var vecVersion string
	if err := db.QueryRow(`SELECT vec_version()`).Scan(&vecVersion); err != nil {
		return nil, fmt.Errorf("sqlite-vec not loaded: %w", err)
	}
	if _, err := db.Exec(schema); err != nil {
		return nil, err
	}
	if err := ensureAnchorColumns(db); err != nil {
		return nil, err
	}
	var model string
	switch err := db.QueryRow(`SELECT v FROM meta WHERE k='embed_model'`).Scan(&model); {
	case err == sql.ErrNoRows:
		if _, err := db.Exec(`INSERT INTO meta(k,v) VALUES ('embed_model',?),('embed_dim',?),('vec_version',?)`, embedModel, dim, vecVersion); err != nil {
			return nil, err
		}
	case err != nil:
		return nil, err
	case model != embedModel:
		return nil, fmt.Errorf("%s was built with embedding model %q, not %q; use a different -db", path, model, embedModel)
	}
	if _, err := db.Exec(fmt.Sprintf(`CREATE VIRTUAL TABLE IF NOT EXISTS scene_vec USING vec0(
	  scene_id INTEGER PRIMARY KEY, embedding float[%d] distance_metric=cosine)`, dim)); err != nil {
		return nil, err
	}
	s := &Store{DB: db, dim: dim, Window: &Window{Size: 6}}
	if _, err := s.backfillLegacyAnchorData(); err != nil {
		_ = db.Close()
		return nil, err
	}
	return s, nil
}

func ensureAnchorColumns(db *sql.DB) error {
	cols := map[string]bool{}
	rows, err := db.Query(`PRAGMA table_info(anchors)`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var cid, notnull, pk int
		var name, typ string
		var dflt any
		if err := rows.Scan(&cid, &name, &typ, &notnull, &dflt, &pk); err != nil {
			rows.Close()
			return err
		}
		cols[name] = true
	}
	if err := rows.Close(); err != nil {
		return err
	}
	for _, col := range []struct{ name, ddl string }{
		{"notes", `ALTER TABLE anchors ADD COLUMN notes TEXT NOT NULL DEFAULT '[]'`},
		{"copyright", `ALTER TABLE anchors ADD COLUMN copyright TEXT NOT NULL DEFAULT ''`},
		{"image", `ALTER TABLE anchors ADD COLUMN image BLOB NOT NULL DEFAULT X''`},
	} {
		if !cols[col.name] {
			if _, err := db.Exec(col.ddl); err != nil {
				return err
			}
		}
	}
	return nil
}

func (s *Store) Close() error { return s.DB.Close() }

func now() string { return time.Now().Format(time.RFC3339) }

func (s *Store) VecVersion() string {
	var v string
	_ = s.DB.QueryRow(`SELECT vec_version()`).Scan(&v)
	return v
}

func (s *Store) StartSession(seed, mode string) error {
	r, err := s.DB.Exec(`INSERT INTO sessions(started_at,seed,mode) VALUES (?,?,?)`, now(), seed, mode)
	if err != nil {
		return err
	}
	s.SessionID, err = r.LastInsertId()
	return err
}

// ---------- short-term memory ----------

// Window is the rolling short-term memory of raw observations.
type Window struct {
	Size  int
	Items []string
}

func (w *Window) Push(s string) {
	w.Items = append(w.Items, s)
	if len(w.Items) > w.Size {
		w.Items = w.Items[len(w.Items)-w.Size:]
	}
}

func (s *Store) RecordWorking(turn int, verb, arg, result string) {
	s.Window.Push(fmt.Sprintf("t%d %s(%s) -> %s", turn, verb, arg, result))
	_, _ = s.DB.Exec(`INSERT INTO working(session_id,turn,ts,verb,arg,result) VALUES (?,?,?,?,?,?)`, s.SessionID, turn, now(), verb, arg, result)
}

// RecordThought persists a turn's public field note; private model reasoning is never
// persisted because callers no longer have access to it. The legacy column stays in the
// schema for backwards-compatibility with older databases but is always written as "".
func (s *Store) RecordThought(turn int, thought string) {
	_, _ = s.DB.Exec(`INSERT INTO thoughts(session_id,turn,ts,thought,reasoning) VALUES (?,?,?,?,?)`, s.SessionID, turn, now(), thought, "")
}

// ---------- spatial memory ----------

func (s *Store) RecordVisit(turn int, pano string, lat, lon, heading float64) (timesBefore int) {
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits WHERE pano_id=?`, pano).Scan(&timesBefore)
	_, _ = s.DB.Exec(`INSERT INTO visits(session_id,turn,ts,pano_id,lat,lon,heading) VALUES (?,?,?,?,?,?,?)`, s.SessionID, turn, now(), pano, lat, lon, heading)
	return timesBefore
}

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

// EmbedText is the exact text that gets embedded, in this order:
// note(s) ⧺ description ⧺ proper nouns ⧺ object labels ⧺ "lat,lng" ⧺ weather ⧺ region.
func EmbedText(note, desc string, ents []entities.Entity, objs []string, lat, lng float64, weather, region string) string {
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Text
	}
	var b strings.Builder
	if strings.TrimSpace(note) != "" {
		fmt.Fprintf(&b, "NOTE: %s\n", strings.TrimSpace(note))
	}
	fmt.Fprintf(&b, "VISUAL: %s\nNAMES: %s\nOBJECTS: %s\nLATLNG: %.5f,%.5f\nWEATHER: %s\nREGION: %s",
		desc, strings.Join(names, "; "), strings.Join(objs, ", "), lat, lng, weather, region)
	return b.String()
}

// EmbedTextFor rebuilds the embed text of a stored scene.
func EmbedTextFor(sc *Scene) string {
	return EmbedText(sc.Note, sc.Description, sc.Entities, sc.Objects, sc.Lat, sc.Lon, sc.Weather, sc.Region)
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
	if _, err := tx.Exec(`UPDATE scenes SET note=?, embed_text=? WHERE id=?`, note, embedText, sceneID); err != nil {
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
	r, err := tx.Exec(`INSERT INTO scenes(session_id,turn,ts,pano_id,lat,lon,heading,pitch,fov,image_path,description,weather,region,objects,note,embed_text,embed_model,perceiver)
	  VALUES (?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, sc.SessionID, sc.Turn, sc.TS, sc.PanoID, sc.Lat, sc.Lon, sc.Heading, sc.Pitch, sc.FOV,
		sc.ImagePath, sc.Description, sc.Weather, sc.Region, objectsJSON(sc.Objects), sc.Note, sc.EmbedText, sc.EmbedModel, sc.Perceiver)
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

// Nearby returns scenes within radiusM (bbox prefilter in SQL, exact haversine in Go).
func (s *Store) Nearby(lat, lon, radiusM float64, limit int) ([]Hit, error) {
	a, b, c, d := geo.BBox(lat, lon, radiusM)
	rows, err := s.DB.Query(`SELECT id, lat, lon FROM scenes WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`, a, b, c, d)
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
	sort.Slice(cs, func(i, j int) bool { return cs[i].dist < cs[j].dist })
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

// VisitCountNear counts spatial visits within radiusM (cheap "have I been here" check).
func (s *Store) VisitCountNear(lat, lon, radiusM float64) (n int, panos int) {
	a, b, c, d := geo.BBox(lat, lon, radiusM)
	rows, err := s.DB.Query(`SELECT pano_id, lat, lon FROM visits WHERE lat BETWEEN ? AND ? AND lon BETWEEN ? AND ?`, a, b, c, d)
	if err != nil {
		return 0, 0
	}
	defer rows.Close()
	seen := map[string]bool{}
	for rows.Next() {
		var p string
		var la, lo float64
		if rows.Scan(&p, &la, &lo) == nil && geo.HaversineM(lat, lon, la, lo) <= radiusM {
			n++
			seen[p] = true
		}
	}
	return n, len(seen)
}

// ---------- entities ----------

// Norm canonicalises an entity name for matching.
func Norm(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(strings.TrimSpace(s)) {
		switch {
		case unicode.IsLetter(r) || unicode.IsNumber(r):
			b.WriteRune(r)
			space = false
		case !space:
			b.WriteRune(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// EntityHit is a scene that contains a matching entity.
type EntityHit struct {
	Entity, Type string
	SceneID      int64
	Match        string // exact | like | fuzzy
	Score        float64
}

// FindEntity matches by exact normalised text, then SQL LIKE, then fuzzy (Levenshtein ratio >= 0.75).
func (s *Store) FindEntity(q string, exclude int64) ([]EntityHit, error) {
	n := Norm(q)
	if n == "" {
		return nil, nil
	}
	rows, err := s.DB.Query(`SELECT entity, entity_norm, type, scene_id FROM entities WHERE scene_id <> ?`, exclude)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var hits []EntityHit
	for rows.Next() {
		var e, en, t string
		var sid int64
		if err := rows.Scan(&e, &en, &t, &sid); err != nil {
			return nil, err
		}
		h := EntityHit{Entity: e, Type: t, SceneID: sid}
		switch {
		case en == n:
			h.Match, h.Score = "exact", 1
		case strings.Contains(en, n) || (len(en) >= 4 && strings.Contains(n, en)):
			h.Match, h.Score = "like", 0.9
		default:
			if r := ratio(en, n); r >= 0.75 {
				h.Match, h.Score = "fuzzy", r
			} else {
				continue
			}
		}
		hits = append(hits, h)
	}
	sort.SliceStable(hits, func(i, j int) bool { return hits[i].Score > hits[j].Score })
	return hits, rows.Err()
}

// SharedEntities returns prior-scene hits for each of the new scene's entities (exact or fuzzy).
func (s *Store) SharedEntities(sceneID int64, ents []entities.Entity) ([]EntityHit, error) {
	var out []EntityHit
	for _, e := range ents {
		if len([]rune(Norm(e.Text))) < 3 { // single letters / digits are noise
			continue
		}
		hs, err := s.FindEntity(e.Text, sceneID)
		if err != nil {
			return nil, err
		}
		for _, h := range hs {
			if h.Match != "like" || len([]rune(Norm(e.Text))) >= 4 {
				h.Entity = e.Text + " ≈ " + h.Entity
				out = append(out, h)
			}
		}
	}
	return out, nil
}

func ratio(a, b string) float64 {
	ra, rb := []rune(a), []rune(b)
	if len(ra) == 0 || len(rb) == 0 {
		return 0
	}
	prev := make([]int, len(rb)+1)
	for j := range prev {
		prev[j] = j
	}
	for i := 1; i <= len(ra); i++ {
		cur := make([]int, len(rb)+1)
		cur[0] = i
		for j := 1; j <= len(rb); j++ {
			cost := 1
			if ra[i-1] == rb[j-1] {
				cost = 0
			}
			cur[j] = min(prev[j]+1, cur[j-1]+1, prev[j-1]+cost)
		}
		prev = cur
	}
	return 1 - float64(prev[len(rb)])/math.Max(float64(len(ra)), float64(len(rb)))
}

// ---------- anchors (semantic memory of logged oddities) ----------

type Anchor struct {
	ID          int64
	SceneID     int64
	Title       string
	Observation string
	Similarity  float64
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

// BackfillLegacyAnchorData moves old anchor notes and frame bytes into SQLite.
func (s *Store) backfillLegacyAnchorData() (int, error) {
	rows, err := s.DB.Query(`SELECT a.id,s.image_path,s.note,a.notes,COALESCE(a.log_ref,'') FROM anchors a JOIN scenes s ON s.id=a.scene_id WHERE length(a.image)=0 OR (a.notes='[]' AND s.note<>'')`)
	if err != nil {
		return 0, err
	}
	type legacyImage struct {
		id     int64
		path   string
		note   string
		notes  string
		logRef string
	}
	var pending []legacyImage
	for rows.Next() {
		var item legacyImage
		if err := rows.Scan(&item.id, &item.path, &item.note, &item.notes, &item.logRef); err != nil {
			rows.Close()
			return 0, err
		}
		pending = append(pending, item)
	}
	if err := rows.Close(); err != nil {
		return 0, err
	}
	count := 0
	for _, item := range pending {
		var img []byte
		if item.path != "" {
			img, _ = os.ReadFile(item.path) // missing legacy frames don't make the text entry unavailable
		}
		_, markdownPath, _ := strings.Cut(item.logRef, " ")
		var markdown []byte
		if markdownPath != "" {
			markdown, _ = os.ReadFile(markdownPath)
			if len(img) == 0 {
				img, _ = os.ReadFile(strings.TrimSuffix(markdownPath, ".md") + ".jpg")
			}
		}
		notes := item.notes
		if notes == "[]" {
			legacyNotes := notesFromMarkdown(string(markdown))
			if len(legacyNotes) == 0 && strings.TrimSpace(item.note) != "" {
				legacyNotes = strings.Split(strings.TrimSpace(item.note), "\n")
			}
			if b, err := json.Marshal(legacyNotes); err == nil {
				notes = string(b)
			}
		}
		if _, err := s.DB.Exec(`UPDATE anchors SET image=CASE WHEN length(image)=0 THEN ? ELSE image END,
			notes=CASE WHEN notes='[]' THEN ? ELSE notes END,
			log_ref=CASE WHEN length(?)>0 THEN NULL ELSE log_ref END WHERE id=?`, img, notes, img, item.id); err != nil {
			return count, err
		}
		count++
	}
	return count, nil
}

func notesFromMarkdown(markdown string) []string {
	_, section, ok := strings.Cut(markdown, "## Field notes since last entry\n\n")
	if !ok {
		return nil
	}
	section, _, _ = strings.Cut(section, "\n## ")
	var notes []string
	for _, line := range strings.Split(section, "\n") {
		line = strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), "- "))
		if line != "" {
			notes = append(notes, line)
		}
	}
	return notes
}

func (s *Store) AnchorImage(id int64) ([]byte, error) {
	var image []byte
	err := s.DB.QueryRow(`SELECT image FROM anchors WHERE id=?`, id).Scan(&image)
	return image, err
}

// DuplicateAnchor returns an existing anchor that is the same oddity as vec: either the same
// panorama, or an anchored scene with cosine similarity >= threshold.
func (s *Store) DuplicateAnchor(vec []float32, pano string, sceneID int64, threshold float64) (*Anchor, error) {
	var a Anchor
	err := s.DB.QueryRow(`SELECT a.id,a.scene_id,a.title,a.observation FROM anchors a JOIN scenes s ON s.id=a.scene_id
	  WHERE s.pano_id=? ORDER BY a.id LIMIT 1`, pano).Scan(&a.ID, &a.SceneID, &a.Title, &a.Observation)
	if err == nil {
		a.Similarity = 1
		return &a, nil
	}
	hits, err := s.Similar(vec, 20, sceneID)
	if err != nil {
		return nil, err
	}
	for _, h := range hits {
		if h.Similarity < threshold {
			break
		}
		err := s.DB.QueryRow(`SELECT id,scene_id,title,observation FROM anchors WHERE scene_id=? LIMIT 1`, h.Scene.ID).
			Scan(&a.ID, &a.SceneID, &a.Title, &a.Observation)
		if err == nil {
			a.Similarity = h.Similarity
			return &a, nil
		}
	}
	return nil, nil
}

// ---------- session-start context ----------

// Digest is the memory block injected into the model's context at session start.
func (s *Store) Digest(lat, lon float64) string {
	var nScenes, nVisits, nAnchors int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM scenes`).Scan(&nScenes)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits`).Scan(&nVisits)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM anchors`).Scan(&nAnchors)
	var b strings.Builder
	fmt.Fprintf(&b, "LONG-TERM MEMORY: %d panorama visits, %d described scenes, %d logged oddities.\n", nVisits, nScenes, nAnchors)
	if near, _ := s.Nearby(lat, lon, 400, 8); len(near) > 0 {
		b.WriteString("Scenes you already saw within 400 m of this start:\n")
		for _, h := range near {
			fmt.Fprintf(&b, "  - %.0f m @ %.0f°: %s\n", h.DistM, geo.Bearing(lat, lon, h.Scene.Lat, h.Scene.Lon), clip(h.Scene.Description, 110))
		}
	}
	rows, err := s.DB.Query(`SELECT title FROM anchors ORDER BY id DESC LIMIT 10`)
	if err == nil {
		var titles []string
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				titles = append(titles, t)
			}
		}
		rows.Close()
		if len(titles) > 0 {
			b.WriteString("Already logged as weird — do not re-report: " + strings.Join(titles, " | ") + "\n")
		}
	}
	rows, err = s.DB.Query(`SELECT verb, COALESCE(arg,''), result FROM working WHERE session_id=(SELECT MAX(session_id) FROM working WHERE session_id<>?) ORDER BY id DESC LIMIT 6`, s.SessionID)
	if err == nil {
		var last []string
		for rows.Next() {
			var v, a, r string
			if rows.Scan(&v, &a, &r) == nil {
				last = append([]string{fmt.Sprintf("  - %s(%s) -> %s", v, a, clip(r, 100))}, last...)
			}
		}
		rows.Close()
		if len(last) > 0 {
			b.WriteString("Your previous session ended with:\n" + strings.Join(last, "\n") + "\n")
		}
	}
	return b.String()
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

// RecordedPano reports whether a panorama has ever been visited.
func (s *Store) RecordedPano(pano string) bool {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits WHERE pano_id=?`, pano).Scan(&n)
	return n > 0
}

// SceneCountAtPano counts described scenes at a panorama.
func (s *Store) SceneCountAtPano(pano string) int {
	var n int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM scenes WHERE pano_id=?`, pano).Scan(&n)
	return n
}

// Session returns the active session id.
func (s *Store) Session() int64 { return s.SessionID }

// Stats returns row counts for the dashboard.
func (s *Store) Stats() map[string]int {
	out := map[string]int{}
	for k, q := range map[string]string{
		"embeddings": `SELECT COUNT(*) FROM scene_vec`, "scenes": `SELECT COUNT(*) FROM scenes`,
		"entities": `SELECT COUNT(*) FROM entities`, "visits": `SELECT COUNT(*) FROM visits`,
		"anchors": `SELECT COUNT(*) FROM anchors`, "noted_scenes": `SELECT COUNT(*) FROM scenes WHERE note <> ''`,
		"sessions": `SELECT COUNT(*) FROM sessions`,
	} {
		var n int
		_ = s.DB.QueryRow(q).Scan(&n)
		out[k] = n
	}
	return out
}

// History returns recent visits, anchors and notes from earlier sessions for the dashboard.
func (s *Store) History(limit int) map[string]any {
	out := map[string]any{}
	var visits []map[string]any
	if rows, err := s.DB.Query(`SELECT pano_id, lat, lon, ts FROM visits WHERE session_id<>? ORDER BY id DESC LIMIT ?`, s.SessionID, limit); err == nil {
		for rows.Next() {
			var pano, ts string
			var la, lo float64
			if rows.Scan(&pano, &la, &lo, &ts) == nil {
				visits = append(visits, map[string]any{"pano": pano, "lat": la, "lng": lo, "ts": ts})
			}
		}
		rows.Close()
	}
	var anchors []map[string]any
	var anchorScenes []int64
	if rows, err := s.DB.Query(`SELECT a.id, a.scene_id, a.title, a.observation, a.ts, a.notes, a.copyright, length(a.image)>0,
		s.pano_id, s.lat, s.lon, s.heading, s.pitch, s.fov, s.region, s.description, s.weather, s.objects
		FROM anchors a JOIN scenes s ON s.id=a.scene_id ORDER BY a.id DESC LIMIT ?`, limit); err == nil {
		for rows.Next() {
			var id, sceneID int64
			var title, observation, ts, notesJSON, copyright, pano, region, description, weather, objectsJSON string
			var hasImage bool
			var la, lo, heading, pitch, fov float64
			if rows.Scan(&id, &sceneID, &title, &observation, &ts, &notesJSON, &copyright, &hasImage, &pano, &la, &lo, &heading, &pitch, &fov, &region, &description, &weather, &objectsJSON) == nil {
				var notes []string
				var objects []string
				_ = json.Unmarshal([]byte(notesJSON), &notes)
				_ = json.Unmarshal([]byte(objectsJSON), &objects)
				anchors = append(anchors, map[string]any{"id": id, "title": title, "observation": observation, "description": description,
					"region": region, "ts": ts, "notes": notes, "copyright": copyright, "pano": pano,
					"has_image": hasImage, "lat": la, "lng": lo, "heading": heading, "pitch": pitch, "fov": fov, "weather": weather,
					"objects": objects})
				anchorScenes = append(anchorScenes, sceneID)
			}
		}
		rows.Close()
	}
	for i, sceneID := range anchorScenes {
		var entities []map[string]string
		if entityRows, err := s.DB.Query(`SELECT entity,type FROM entities WHERE scene_id=? ORDER BY id`, sceneID); err == nil {
			for entityRows.Next() {
				var entity, typ string
				if entityRows.Scan(&entity, &typ) == nil {
					entities = append(entities, map[string]string{"entity": entity, "type": typ})
				}
			}
			entityRows.Close()
		}
		anchors[i]["entities"] = entities
	}
	var notes []map[string]any
	if rows, err := s.DB.Query(`SELECT note, ts, lat, lon, heading FROM scenes WHERE note<>'' ORDER BY id DESC LIMIT ?`, limit); err == nil {
		for rows.Next() {
			var note, ts string
			var la, lo, hd float64
			if rows.Scan(&note, &ts, &la, &lo, &hd) == nil {
				notes = append(notes, map[string]any{"note": note, "ts": ts, "lat": la, "lng": lo, "heading": hd})
			}
		}
		rows.Close()
	}
	var thoughts []map[string]any
	if rows, err := s.DB.Query(`SELECT turn, ts, thought FROM thoughts WHERE session_id<>? ORDER BY id DESC LIMIT ?`, s.SessionID, limit); err == nil {
		for rows.Next() {
			var turn int
			var ts, thought string
			if rows.Scan(&turn, &ts, &thought) == nil {
				thoughts = append(thoughts, map[string]any{"turn": turn, "ts": ts, "thought": thought})
			}
		}
		rows.Close()
	}
	out["visits"], out["anchors"], out["notes"], out["thoughts"] = visits, anchors, notes, thoughts
	return out
}
