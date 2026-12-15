package memory

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/kmesiab/weird-earth/internal/entities"
)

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
	slices.SortStableFunc(hits, func(a, b EntityHit) int { return cmp.Compare(b.Score, a.Score) })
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
