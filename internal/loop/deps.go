// Package loop is the harness: camera state, the Tool layer (one type per verb),
// the perception + memory pipeline, and drivers (LLM or scripted) that pick verbs.
package loop

import (
	"context"

	"github.com/kmesiab/weird-earth/internal/captainslog"
	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/vision"
)

// Swappable client interfaces. Concrete types live in their own packages.

// StreetView is the imagery + navigation backend (Static API + Tiles metadata).
type StreetView interface {
	Resolve(ctx context.Context, location, panoID string, radiusM int) (streetview.Pano, error)
	Image(ctx context.Context, panoID string, heading, pitch, fov float64) ([]byte, error)
	Links(ctx context.Context, panoID string) ([]streetview.Link, bool)
}

// Geocoder turns an address into coordinates.
type Geocoder interface {
	Geocode(ctx context.Context, q string) (geocode.Result, error)
}

// Vision is the single structured scene pass (description + proper nouns + object labels).
type Vision = vision.Perceiver

// Embedder maps text to vectors.
type Embedder = vision.Embedder

// Context supplies weather and region for a coordinate.
type Context interface {
	Weather(ctx context.Context, lat, lng float64) string
	Region(ctx context.Context, lat, lng float64) string
}

// Memory is the long-term store (sqlite + sqlite-vec).
type Memory interface {
	RecordWorking(turn int, verb, arg, result string)
	RecordVisit(turn int, pano string, lat, lng, heading float64) int
	RecordedPano(pano string) bool
	VisitCountNear(lat, lng, radiusM float64) (int, int)
	InsertScene(sc *memory.Scene, vec []float32) error
	Scene(id int64) (*memory.Scene, error)
	SetNote(sceneID int64, note, embedText string, vec []float32) error
	Similar(vec []float32, k int, exclude int64) ([]memory.Hit, error)
	Nearby(lat, lng, radiusM float64, limit int) ([]memory.Hit, error)
	FindEntity(q string, exclude int64) ([]memory.EntityHit, error)
	SharedEntities(sceneID int64, ents []entities.Entity) ([]memory.EntityHit, error)
	SceneCountAtPano(pano string) int
	DuplicateAnchor(vec []float32, pano string, sceneID int64, threshold float64) (*memory.Anchor, error)
	InsertAnchor(sceneID int64, title, obs, logRef string) error
	Session() int64
	Stats() map[string]int
}

// CaptainsLog persists anchor entries (GitHub repo or local git).
type CaptainsLog = captainslog.Logger
