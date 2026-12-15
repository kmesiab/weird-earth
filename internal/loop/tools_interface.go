package loop

import (
	"context"

	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/walk"
)

// Per-tool dependency interfaces: each tool is constructed with only the harness
// surface it uses. *Harness implements all of them.

// ForwardEnv is the narrow surface go_forward needs from the harness.
type ForwardEnv interface {
	Walk(ctx context.Context, req walk.Request) (walk.Result, error)
	ForwardConfig() ForwardConfig
	RoadsFor(links []streetview.Link, known bool, heading float64) string
	RecordVisit(turn int, pano string, lat, lng, heading float64) int
	CurrentTurn() int
	PublishVisit(pano string, lat, lng float64, jump bool)
}

// SearchEnv is the narrow surface search_address needs from the harness.
type SearchEnv interface {
	Geocode(ctx context.Context, q string) (geocode.Result, error)
	ResolveAddress(ctx context.Context, location string, radiusM int) (streetview.Pano, error)
	SearchRadiusM() int
	RecordVisit(turn int, pano string, lat, lng, heading float64) int
	CurrentTurn() int
	PublishVisit(pano string, lat, lng float64, jump bool)
	VisitCountNear(lat, lng, radiusM float64) (int, int)
	RoadText(ctx context.Context, cam *Camera) string
}

// PictureEnv is the narrow surface take_picture needs from the harness.
type PictureEnv interface {
	Capture(ctx context.Context, cam *Camera) (*memory.Scene, []byte, SceneNotes, error)
	RoadText(ctx context.Context, cam *Camera) string
}

// NotesEnv is the narrow surface take_notes needs from the harness.
type NotesEnv interface {
	JournalPath() string
	PublishNote(note string, cam *Camera)
	ActiveScene(cam *Camera) *memory.Scene
	AppendLogNote(line string)
	RememberPending(note string)
	Embed(ctx context.Context, text string) ([]float32, error)
	SaveNote(ctx context.Context, sc *memory.Scene, vec []float32) error
}

// AnchorEnv is the narrow surface drop_anchor needs from the harness.
type AnchorEnv interface {
	ActiveScene(cam *Camera) *memory.Scene
	LastImage() []byte
	Capture(ctx context.Context, cam *Camera) (*memory.Scene, []byte, SceneNotes, error)
	LastVector() []float32
	Duplicate(vec []float32, pano string, sceneID int64) (*memory.Anchor, error)
	TakeLogNotes() []string
	ClearLogNotes()
	InsertAnchor(ctx context.Context, entry memory.AnchorEntry) (int64, error)
	CountAnchor()
	PublishAnchor(id int64, title, obs string, sc *memory.Scene, notes []string, copyright string, hasImage bool)
}

// RecallEnv is the narrow surface recall needs from the harness.
type RecallEnv interface {
	Nearby(lat, lng, radiusM float64, limit int) ([]memory.Hit, error)
	VisitCountNear(lat, lng, radiusM float64) (int, int)
	FindEntity(q string, exclude int64) ([]memory.EntityHit, error)
	Scene(id int64) (*memory.Scene, error)
	Embed(ctx context.Context, text string) ([]float32, error)
	Similar(vec []float32, k int, exclude int64) ([]memory.Hit, error)
	PublishRecall(query string, hits []RecallHit, entityHits int)
}
