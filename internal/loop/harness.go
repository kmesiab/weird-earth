package loop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/vision"
)

// Harness owns the clients, the camera, and per-session state. Step is its only entry point.
type Harness struct {
	Cfg  Config
	SV   StreetView
	Geo  Geocoder
	Vis  Vision
	Emb  Embedder
	Ctx  Context
	Mem  Memory
	Bus  *events.Bus
	Cam  Camera
	Logf func(format string, args ...any)

	tools       []Tool
	byName      map[string]Tool
	turn        int
	lastScene   *memory.Scene
	lastImg     []byte
	lastVec     []float32
	lastPose    Camera
	pendingNote string   // take_notes with no active scene: binds to the next captured scene
	logNotes    []string // take_notes since the last captain's-log entry
	Anchors     int
	Window      []string // short-term memory: last raw observations
	WindowSize  int
	fatalErr    error
}

var errUnableToSee = errors.New("unable to see current scene")

const maxCaptureAttempts = 3

func retryTransient[T any](ctx context.Context, h *Harness, label string, call func() (T, error)) (T, error) {
	var zero T
	for attempt := 1; attempt <= maxCaptureAttempts; attempt++ {
		value, err := call()
		if err == nil {
			return value, nil
		}
		if ctx.Err() != nil {
			return zero, ctx.Err()
		}
		if !llm.Retryable(err) || attempt == maxCaptureAttempts {
			return zero, err
		}
		delay := retryDelay(err, attempt)
		h.logf("    %s request failed temporarily; retrying in %s (attempt %d/%d)", label, delay, attempt+1, maxCaptureAttempts)
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return zero, ctx.Err()
		case <-timer.C:
		}
	}
	return zero, errors.New("retry loop ended unexpectedly")
}

func retryDelay(err error, attempt int) time.Duration {
	delay := time.Duration(attempt) * 500 * time.Millisecond
	var retryAfter interface{ RetryAfter() string }
	if errors.As(err, &retryAfter) {
		value := strings.TrimSpace(retryAfter.RetryAfter())
		if seconds, err := strconv.Atoi(value); err == nil && seconds > 0 {
			delay = time.Duration(seconds) * time.Second
		} else if at, err := http.ParseTime(value); err == nil {
			if wait := time.Until(at); wait > 0 {
				delay = wait
			}
		}
	}
	return min(delay, 10*time.Second) // shortcut: cap Retry-After at 10s; raise if the provider commonly requires longer waits
}

// Init registers the tool set. Call once after filling the dependencies.
func (h *Harness) Init() {
	h.tools = append(poseTools(h.Cfg), goForward{h}, takePicture{h}, searchAddress{h}, dropAnchor{h}, recall{h}, takeNotes{h})
	h.byName = map[string]Tool{}
	for _, t := range h.tools {
		h.byName[t.Name()] = t
	}
	if h.WindowSize == 0 {
		h.WindowSize = 6
	}
}

func (h *Harness) Tools() []Tool { return h.tools }

func (h *Harness) logf(f string, a ...any) {
	if h.Logf != nil {
		h.Logf(f, a...)
	}
}

// Step executes one verb. Recoverable tool errors become observations; image and vision failures are fatal.
func (h *Harness) Step(ctx context.Context, verb string, args map[string]string) Observation {
	h.turn++
	t, ok := h.byName[verb]
	var obs Observation
	var err error
	if !ok {
		err = fmt.Errorf("unknown verb %q; allowed: %s", verb, strings.Join(h.names(), ", "))
	} else {
		before := h.Cam
		obs, err = t.Execute(ctx, &h.Cam, args)
		if h.Cam != before {
			h.Bus.Publish(events.KindCamera, h.Cam)
		}
	}
	if err != nil {
		obs.Text = "ERROR: " + err.Error()
		if errors.Is(err, errUnableToSee) {
			h.fatalErr = err
		}
	}
	h.Mem.RecordWorking(h.turn, verb, argString(args), firstLine(obs.Text))
	h.Window = append(h.Window, fmt.Sprintf("t%d %s(%s) -> %s", h.turn, verb, argString(args), clip(obs.Text, 400)))
	if len(h.Window) > h.WindowSize {
		h.Window = h.Window[len(h.Window)-h.WindowSize:]
	}
	h.Bus.Publish(events.KindTool, map[string]any{"turn": h.turn, "verb": verb, "args": args, "result": obs.Text})
	h.Bus.Publish(events.KindStats, h.Mem.Stats())
	return obs
}

func (h *Harness) names() []string {
	out := make([]string, len(h.tools))
	for i, t := range h.tools {
		out[i] = t.Name()
	}
	return out
}

// activeScene is the last picture if the camera hasn't moved since it was taken.
func (h *Harness) activeScene(cam *Camera) *memory.Scene {
	if h.lastScene != nil && h.lastPose == *cam {
		return h.lastScene
	}
	return nil
}

type sceneNotes struct {
	familiar []memory.Hit
	shared   []memory.EntityHit
	revisit  int
}

// capture: Static image -> disk -> one Gemini pass -> weather/region -> embed -> kNN -> store.
func (h *Harness) capture(ctx context.Context, cam *Camera) (*memory.Scene, []byte, sceneNotes, error) {
	var n sceneNotes
	img, err := retryTransient(ctx, h, "Street View image", func() ([]byte, error) {
		return h.SV.Image(ctx, cam.Pano, cam.Heading, cam.Pitch, cam.FOV)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, n, ctx.Err()
		}
		return nil, nil, n, fmt.Errorf("%w: Street View image request: %w", errUnableToSee, err)
	}
	h.Bus.Publish(events.KindFrame, map[string]any{"image": base64.StdEncoding.EncodeToString(img), "camera": *cam, "turn": h.turn})
	path := filepath.Join(h.Cfg.FrameDir, fmt.Sprintf("s%03d-t%03d-%s-h%03.0f.jpg", h.Mem.Session(), h.turn, safe(cam.Pano), cam.Heading))
	if err := os.MkdirAll(h.Cfg.FrameDir, 0o755); err != nil {
		return nil, nil, n, err
	}
	if err := os.WriteFile(path, img, 0o644); err != nil {
		return nil, nil, n, err
	}
	t0 := time.Now()
	p, err := retryTransient(ctx, h, "vision analysis", func() (vision.Perception, error) {
		return h.Vis.Perceive(ctx, img)
	})
	if err != nil {
		if ctx.Err() != nil {
			return nil, nil, n, ctx.Err()
		}
		return nil, nil, n, fmt.Errorf("%w: vision: %w", errUnableToSee, err)
	}
	h.logf("    vision %s %.1fs: %d proper nouns, %d objects", h.Vis.Name(), time.Since(t0).Seconds(), len(p.ProperNouns), len(p.Objects))
	sc := &memory.Scene{Turn: h.turn, PanoID: cam.Pano, Lat: cam.Lat, Lon: cam.Lng, Heading: cam.Heading, Pitch: cam.Pitch, FOV: cam.FOV,
		ImagePath: path, Description: p.Description, Entities: p.ProperNouns, Objects: p.Objects,
		Weather: h.Ctx.Weather(ctx, cam.Lat, cam.Lng), Region: h.Ctx.Region(ctx, cam.Lat, cam.Lng),
		Note: h.pendingNote, EmbedModel: h.Emb.Name(), Perceiver: h.Vis.Name()}
	h.pendingNote = ""
	sc.EmbedText = memory.EmbedTextFor(sc)
	vec, err := h.Emb.Embed(ctx, sc.EmbedText)
	if err != nil {
		return nil, nil, n, fmt.Errorf("embed: %w", err)
	}
	if hits, err := h.Mem.Similar(vec, 3, 0); err == nil {
		for _, x := range hits {
			if x.Similarity >= h.Cfg.FamiliarSimilarity {
				n.familiar = append(n.familiar, x)
			}
		}
	}
	if err := h.Mem.InsertScene(sc, vec); err != nil {
		return nil, nil, n, err
	}
	n.shared, _ = h.Mem.SharedEntities(sc.ID, sc.Entities)
	n.revisit = h.Mem.SceneCountAtPano(cam.Pano) - 1
	h.lastScene, h.lastImg, h.lastVec, h.lastPose = sc, img, vec, *cam
	h.Bus.Publish(events.KindScene, map[string]any{"id": sc.ID, "pano": sc.PanoID, "lat": sc.Lat, "lng": sc.Lon,
		"structured": p, "weather": sc.Weather, "region": sc.Region, "note": sc.Note,
		"familiar": len(n.familiar), "shared": len(n.shared)})
	return sc, img, n, nil
}

func sceneText(sc *memory.Scene, n sceneNotes) string {
	var b strings.Builder
	fmt.Fprintf(&b, "PICTURE (scene #%d): %s\n", sc.ID, sc.Description)
	names := make([]string, len(sc.Entities))
	for i, e := range sc.Entities {
		names[i] = fmt.Sprintf("%s [%s]", e.Text, e.Type)
	}
	fmt.Fprintf(&b, "Named things: %s\nObjects: %s\nRegion: %s | Weather: %s\n", orNone(names), orNone(sc.Objects), sc.Region, sc.Weather)
	for _, f := range n.familiar {
		fmt.Fprintf(&b, "FAMILIAR (similarity %.2f): you've seen something like this before — scene #%d, %.0f m away: %s\n",
			f.Similarity, f.Scene.ID, geo.HaversineM(sc.Lat, sc.Lon, f.Scene.Lat, f.Scene.Lon), clip(f.Scene.Description, 160))
	}
	seen := map[int64]bool{}
	for _, s := range n.shared {
		if !seen[s.SceneID] {
			seen[s.SceneID] = true
			fmt.Fprintf(&b, "SALIENT: this shares the name '%s' (%s match) with scene #%d you saw before.\n", s.Entity, s.Match, s.SceneID)
		}
	}
	if n.revisit > 0 {
		fmt.Fprintf(&b, "MEMORY: you have photographed this panorama %d time(s) before.\n", n.revisit)
	}
	if len(n.familiar) == 0 && len(seen) == 0 && n.revisit == 0 {
		b.WriteString("NOVEL: nothing in memory resembles this scene.\n")
	}
	return b.String()
}

// roadHint lists road directions from here and whether each neighbour is unexplored.
func (h *Harness) roadHint(ctx context.Context, cam *Camera) string {
	links, ok := h.SV.Links(ctx, cam.Pano)
	if !ok {
		return "Roads: (link data unavailable; go_forward probes ahead)."
	}
	if len(links) == 0 {
		return "Roads: dead end."
	}
	parts := make([]string, len(links))
	for i, l := range links {
		state := "UNEXPLORED"
		if h.Mem.RecordedPano(l.PanoID) {
			state = "visited"
		}
		parts[i] = fmt.Sprintf("%.0f° (%s, %s)", l.Heading, rel(cam.Heading, l.Heading), state)
	}
	return "Roads from here: " + strings.Join(parts, "; ") + "."
}

func rel(cur, h float64) string {
	d := geo.Norm(h - cur)
	switch {
	case d < 22.5 || d > 337.5:
		return "ahead"
	case d < 157.5:
		return fmt.Sprintf("%.0f° right", d)
	case d <= 202.5:
		return "behind"
	default:
		return fmt.Sprintf("%.0f° left", 360-d)
	}
}

func argString(a map[string]string) string {
	var p []string
	for k, v := range a {
		p = append(p, k+"="+clip(v, 60))
	}
	return strings.Join(p, ", ")
}

func firstLine(s string) string { return clip(strings.SplitN(s, "\n", 2)[0], 200) }

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func orNone(s []string) string {
	if len(s) == 0 {
		return "(none)"
	}
	return strings.Join(s, ", ")
}

func safe(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '_' || r == '-' {
			return r
		}
		return '_'
	}, s)
}
