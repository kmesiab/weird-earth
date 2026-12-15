// Package novelty decides whether a scene looks familiar and whether it is
// the same place as something already stored. Embedding similarity and
// position are separate signals. One Gate serves take_picture and drop_anchor.
package novelty

import "github.com/kmesiab/weird-earth/internal/geo"

// Thresholds are the only similarity and distance cutoffs in the process.
type Thresholds struct {
	Familiar      float64 // visual cosine at or above this is FAMILIAR
	Duplicate     float64 // visual cosine at or above this is the same logged oddity
	RevisitMeters float64 // a scene this close, or the same panorama, is a place revisit
}

// DefaultThresholds matches the engine defaults: 0.80 familiar, 0.92 duplicate, 12 m revisit.
func DefaultThresholds() Thresholds {
	return Thresholds{Familiar: 0.80, Duplicate: 0.92, RevisitMeters: 12}
}

// Gate is the single novelty and dedup component.
type Gate struct {
	Thresholds Thresholds
}

// NewGate returns a gate. Zero thresholds are replaced with DefaultThresholds.
func NewGate(t Thresholds) Gate {
	if t.Familiar == 0 {
		t.Familiar = DefaultThresholds().Familiar
	}
	if t.Duplicate == 0 {
		t.Duplicate = DefaultThresholds().Duplicate
	}
	if t.RevisitMeters == 0 {
		t.RevisitMeters = DefaultThresholds().RevisitMeters
	}
	return Gate{Thresholds: t}
}

const (
	StatusNovel    = "NOVEL"
	StatusFamiliar = "FAMILIAR"
	StatusUnknown  = "UNKNOWN"
)

// Match is one prior scene compared by embedding.
type Match struct {
	ID          int64
	Similarity  float64
	Lat, Lon    float64
	PanoID      string
	Description string
	Anchored    bool
}

// Place is a stored position used for the distance revisit check.
type Place struct {
	ID     int64
	PanoID string
	Lat    float64
	Lon    float64
}

// Revisit is the position signal. It does not change the embedding status.
type Revisit struct {
	SamePano         bool
	TimesBefore      int
	Nearby           bool
	NearestM         float64
	RadiusM          float64
	ProximityUnknown bool // the nearby query failed; Nearby false is not "nothing is close"
}

// Assessment is what take_picture reports.
type Assessment struct {
	Status        string
	FamiliarCount int
	Threshold     float64
	Matches       []Match
	Revisit       Revisit
}

// Assess scores visual familiarity from matches ordered nearest-first and,
// separately, whether this position is a panorama or distance revisit.
func (g Gate) Assess(matches []Match, memoryOK bool, here Place, prior []Place, panoTimesBefore int) Assessment {
	a := Assessment{Status: StatusUnknown, Matches: matches, Threshold: g.Thresholds.Familiar}
	a.Revisit = g.revisit(here, prior, panoTimesBefore)
	if !memoryOK {
		return a
	}
	a.Status = StatusNovel
	for i, match := range matches {
		if match.Similarity >= g.Thresholds.Familiar {
			a.FamiliarCount++
			if i == 0 {
				a.Status = StatusFamiliar
			}
		}
	}
	return a
}

func (g Gate) revisit(here Place, prior []Place, panoTimesBefore int) Revisit {
	r := Revisit{RadiusM: g.Thresholds.RevisitMeters, TimesBefore: panoTimesBefore, SamePano: panoTimesBefore > 0}
	r.NearestM = -1
	for _, p := range prior {
		if p.ID != 0 && p.ID == here.ID {
			continue
		}
		if p.PanoID != "" && p.PanoID == here.PanoID {
			r.SamePano = true
		}
		d := geo.HaversineM(here.Lat, here.Lon, p.Lat, p.Lon)
		if r.NearestM < 0 || d < r.NearestM {
			r.NearestM = d
		}
		if d <= g.Thresholds.RevisitMeters {
			r.Nearby = true
		}
	}
	return r
}

// AnchorRef is an already logged oddity.
type AnchorRef struct {
	ID         int64
	SceneID    int64
	Title      string
	Similarity float64
}

// Duplicate reports an anchor that is the same panorama or visually at or
// above the duplicate threshold. matches must be ordered by similarity
// descending. Anchored marks which matches already have a captain's-log row.
func (g Gate) Duplicate(samePano *AnchorRef, matches []Match) *AnchorRef {
	if samePano != nil {
		out := *samePano
		out.Similarity = 1
		return &out
	}
	for _, m := range matches {
		if m.Similarity < g.Thresholds.Duplicate {
			break
		}
		if m.Anchored {
			return &AnchorRef{SceneID: m.ID, Similarity: m.Similarity}
		}
	}
	return nil
}
