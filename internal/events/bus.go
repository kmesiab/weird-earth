// Package events is an in-process pub/sub bus. The harness publishes; the dashboard's
// SSE handler subscribes and fans events out to browsers. A bounded history lets a
// freshly opened dashboard catch up.
package events

import (
	"sync"
	"time"
)

// Event kinds.
const (
	KindFrame   = "frame"   // {image: base64 jpeg, camera}
	KindCamera  = "camera"  // camera pose changed
	KindScene   = "scene"   // Gemini structured output for a scene
	KindNote    = "note"    // take_notes entry
	KindThought = "thought" // public field notes (delta tokens or full)
	KindTool    = "tool"    // a tool call and its result
	KindVisit   = "visit"   // a panorama was visited (map path)
	KindAnchor  = "anchor"  // a captain's-log entry landed
	KindRecall  = "recall"  // recall query + hits
	KindStats   = "stats"   // memory stats
	KindHistory = "history" // prior-session visits/anchors/notes loaded from memory at startup
	KindNovelty = "novelty" // per-capture novelty assessment (Novelty)
)

// Novelty is the KindNovelty payload: one capture's novelty assessment, keyed by
// scene and panorama so the dashboard can correlate it with the scene event.
type Novelty struct {
	SceneID          int64    `json:"scene_id"`
	Pano             string   `json:"pano"`
	Turn             int      `json:"turn"`
	Status           string   `json:"status"`           // NOVEL, FAMILIAR or UNKNOWN
	Similarity       *float64 `json:"similarity"`       // closest prior scene's cosine; null when there is no prior scene
	Threshold        float64  `json:"threshold"`        // familiar threshold
	ClosestSceneID   *int64   `json:"closest_scene_id"` // null when there is no prior scene
	FamiliarCount    int      `json:"familiar"`         // prior matches at or above the threshold
	PanoRevisits     int      `json:"pano_revisits"`    // earlier scenes at this panorama
	SamePano         bool     `json:"same_pano"`
	Nearby           bool     `json:"nearby"`            // an earlier scene within the revisit radius
	ProximityUnknown bool     `json:"proximity_unknown"` // the nearby lookup failed
}

type Event struct {
	Kind string    `json:"kind"`
	TS   time.Time `json:"ts"`
	Data any       `json:"data"`
}

type Bus struct {
	mu      sync.Mutex
	subs    map[chan Event]struct{}
	history []Event
	keep    int
}

func NewBus(keep int) *Bus { return &Bus{subs: map[chan Event]struct{}{}, keep: keep} }

// Publish never blocks: slow subscribers drop events. Events whose kind is
// "reasoning" are silently dropped — they are neither stored nor sent to subscribers.
func (b *Bus) Publish(kind string, data any) {
	if b == nil || kind == "reasoning" {
		return
	}
	e := Event{Kind: kind, TS: time.Now(), Data: data}
	b.mu.Lock()
	defer b.mu.Unlock()
	if kind != KindThought || isFull(data) { // token deltas aren't replayed
		b.history = append(b.history, e)
		if len(b.history) > b.keep {
			b.history = b.history[len(b.history)-b.keep:]
		}
	}
	for ch := range b.subs {
		select {
		case ch <- e:
		default:
		}
	}
}

func isFull(d any) bool {
	m, ok := d.(map[string]any)
	return ok && m["final"] == true
}

// Subscribe returns past events plus a live channel; call cancel when done.
func (b *Bus) Subscribe() (past []Event, ch chan Event, cancel func()) {
	ch = make(chan Event, 256)
	b.mu.Lock()
	past = append(past, b.history...)
	b.subs[ch] = struct{}{}
	b.mu.Unlock()
	return past, ch, func() {
		b.mu.Lock()
		delete(b.subs, ch)
		b.mu.Unlock()
	}
}
