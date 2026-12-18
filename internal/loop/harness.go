package loop

import (
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/explore"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/novelty"
	"github.com/kmesiab/weird-earth/internal/policy"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/textutil"
	"github.com/kmesiab/weird-earth/internal/vision"
	"github.com/kmesiab/weird-earth/internal/walk"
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
	// Policies evaluates behavior policies for the road line. Init installs
	// the default engine (LoopDetectingPolicy) when nil.
	Policies PolicyEngine

	tools       []Tool
	walker      *walk.Walker
	byName      map[string]Tool
	gate        novelty.Gate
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
	if h.Policies == nil {
		h.Policies = policy.NewEngine(policy.NewLoopDetectingPolicy(h.Cfg.LoopDetecting))
	}
	h.gate = novelty.NewGate(novelty.Thresholds{
		Familiar: h.Cfg.FamiliarSimilarity, Duplicate: h.Cfg.DuplicateSimilarity, RevisitMeters: h.Cfg.RevisitMeters,
	})
	wc := h.Cfg.Walk
	if h.Cfg.MaxForwardTurn > 0 {
		wc.FirstTurnDeg = h.Cfg.MaxForwardTurn // one source of truth for the first-hop angle
	}
	h.walker = walk.New(h.SV, h.SV, h.Mem, wc)
	h.tools = append(poseTools(h.Cfg), NewGoForward(h), NewTakePicture(h), NewSearchAddress(h), NewDropAnchor(h), NewRecall(h), NewTakeNotes(h))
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
	h.Window = append(h.Window, fmt.Sprintf("t%d %s(%s) -> %s", h.turn, verb, argString(args), textutil.Clip(obs.Text, 400)))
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

// SceneNotes carries the memory context (shared names and the novelty assessment)
// gathered while capturing a scene, for rendering the picture observation.
type SceneNotes struct {
	shared     []memory.EntityHit
	assessment novelty.Assessment
}

// capture: Static image -> disk -> one Gemini pass -> weather/region -> embed -> kNN -> store.
func (h *Harness) capture(ctx context.Context, cam *Camera) (*memory.Scene, []byte, SceneNotes, error) {
	var n SceneNotes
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
	vec, err := h.Embed(ctx, sc.EmbedText)
	if err != nil {
		return nil, nil, n, fmt.Errorf("embed: %w", err)
	}
	hits, err := h.Mem.Similar(vec, 3, 0)
	if err != nil {
		h.logf("    memory similarity unavailable: %v", err)
	}
	near, nearErr := h.Mem.Nearby(cam.Lat, cam.Lng, h.Cfg.RevisitMeters, 20)
	if nearErr != nil {
		h.logf("    nearby scenes unavailable: %v", nearErr)
	}
	var prior []novelty.Place
	for _, hit := range near {
		prior = append(prior, novelty.Place{ID: hit.Scene.ID, PanoID: hit.Scene.PanoID, Lat: hit.Scene.Lat, Lon: hit.Scene.Lon})
	}
	matches := make([]novelty.Match, len(hits))
	for i, hit := range hits {
		matches[i] = novelty.Match{ID: hit.Scene.ID, Similarity: hit.Similarity, Lat: hit.Scene.Lat, Lon: hit.Scene.Lon, PanoID: hit.Scene.PanoID, Description: hit.Scene.Description}
	}
	if err := h.Mem.InsertScene(sc, vec); err != nil {
		return nil, nil, n, err
	}
	n.shared, _ = h.Mem.SharedEntities(sc.ID, sc.Entities)
	n.assessment = h.gate.Assess(matches, err == nil, novelty.Place{PanoID: cam.Pano, Lat: cam.Lat, Lon: cam.Lng}, prior, h.Mem.SceneCountAtPano(cam.Pano)-1)
	if nearErr != nil {
		n.assessment.Revisit.ProximityUnknown = true
		n.assessment.Revisit.Nearby = false
	}
	h.reportNovelty(sc, n.assessment)
	h.lastScene, h.lastImg, h.lastVec, h.lastPose = sc, img, vec, *cam
	h.Bus.Publish(events.KindScene, map[string]any{"id": sc.ID, "pano": sc.PanoID, "lat": sc.Lat, "lng": sc.Lon,
		"structured": p, "weather": sc.Weather, "region": sc.Region, "note": sc.Note,
		"familiar": n.assessment.FamiliarCount, "shared": len(n.shared)})
	return sc, img, n, nil
}

// reportNovelty publishes one KindNovelty event per capture and writes the same
// result to the run log, so offline analysis doesn't have to recompute it.
func (h *Harness) reportNovelty(sc *memory.Scene, a novelty.Assessment) {
	ev := events.Novelty{SceneID: sc.ID, Pano: sc.PanoID, Turn: sc.Turn, Status: a.Status, Threshold: a.Threshold,
		FamiliarCount: a.FamiliarCount, PanoRevisits: a.Revisit.TimesBefore, SamePano: a.Revisit.SamePano,
		Nearby: a.Revisit.Nearby, ProximityUnknown: a.Revisit.ProximityUnknown}
	sim, closest := "n/a", "none"
	if len(a.Matches) > 0 {
		m := a.Matches[0]
		ev.Similarity, ev.ClosestSceneID = &m.Similarity, &m.ID
		sim, closest = fmt.Sprintf("%.2f", m.Similarity), fmt.Sprintf("#%d", m.ID)
	}
	h.Bus.Publish(events.KindNovelty, ev)
	h.logf("    novelty %s sim=%s thr=%.2f scene=#%d closest=%s pano=%s turn=%d familiar=%d pano_revisits=%d nearby=%t",
		ev.Status, sim, ev.Threshold, ev.SceneID, closest, ev.Pano, ev.Turn, ev.FamiliarCount, ev.PanoRevisits, ev.Nearby)
}

func sceneText(sc *memory.Scene, n SceneNotes) string {
	var b strings.Builder
	fmt.Fprintf(&b, "PICTURE (scene #%d): %s\n", sc.ID, sc.Description)
	names := make([]string, len(sc.Entities))
	for i, e := range sc.Entities {
		names[i] = fmt.Sprintf("%s [%s]", e.Text, e.Type)
	}
	fmt.Fprintf(&b, "Named things: %s\nObjects: %s\nRegion: %s | Weather: %s\n", orNone(names), orNone(sc.Objects), sc.Region, sc.Weather)
	fmt.Fprintf(&b, "SCENE NOVELTY: %s", n.assessment.Status)
	if n.assessment.Status == novelty.StatusUnknown {
		b.WriteString(" — embedding memory could not be queried; do not assume this scene is new.\n")
	} else if len(n.assessment.Matches) == 0 {
		b.WriteString(" — no prior scene embeddings to compare against. Treat this as a curiosity candidate: inspect what is distinct, but novelty alone does not make it worth logging.\n")
	} else {
		closest := n.assessment.Matches[0]
		fmt.Fprintf(&b, " — closest prior scene #%d has visual embedding similarity %.2f (familiar threshold %.2f).",
			closest.ID, closest.Similarity, n.assessment.Threshold)
		if n.assessment.Status == novelty.StatusNovel {
			b.WriteString(" Treat novelty as a curiosity candidate: inspect what is distinct, but novelty alone does not make it worth logging.")
		}
		b.WriteByte('\n')
	}
	for _, match := range n.assessment.Matches {
		fmt.Fprintf(&b, "MEMORY MATCH (similarity %.2f): scene #%d, %.0f m away: %s\n",
			match.Similarity, match.ID, geo.HaversineM(sc.Lat, sc.Lon, match.Lat, match.Lon), textutil.Clip(match.Description, 160))
	}
	seen := map[int64]bool{}
	for _, s := range n.shared {
		if !seen[s.SceneID] {
			seen[s.SceneID] = true
			fmt.Fprintf(&b, "RECURRING NAME: '%s' (%s match) also appeared in scene #%d; name recurrence is context, not scene novelty.\n", s.Entity, s.Match, s.SceneID)
		}
	}
	if n.assessment.Revisit.SamePano {
		fmt.Fprintf(&b, "PANORAMA REVISIT: photographed this exact panorama %d time(s) before; separate from embedding-based scene novelty.\n", n.assessment.Revisit.TimesBefore)
	}
	if n.assessment.Revisit.ProximityUnknown {
		b.WriteString("PLACE REVISIT: proximity check unavailable; do not assume this position is new.\n")
	} else if n.assessment.Revisit.Nearby {
		fmt.Fprintf(&b, "PLACE REVISIT: within %.0f m of an earlier scene (nearest %.0f m). This is position, separate from visual novelty.\n", n.assessment.Revisit.RadiusM, n.assessment.Revisit.NearestM)
	}
	return b.String()
}

// roadHint lists each road link as unexplored or visited, with a visit count,
// then appends advice from the policy engine (the LOOP hint when recent travel
// is stuck in a small set of panoramas).
func (h *Harness) roadHint(ctx context.Context, cam *Camera) string {
	links, ok := h.SV.Links(ctx, cam.Pano)
	return h.RoadsFor(links, ok, cam.Heading)
}

// RoadsFor renders the road hint for links already in hand, so a walk that ended on a node
// fetched during the walk needs no extra Tiles call.
func (h *Harness) RoadsFor(links []streetview.Link, ok bool, heading float64) string {
	var roads []explore.Link
	if ok {
		for _, l := range links {
			roads = append(roads, explore.Link{PanoID: l.PanoID, Heading: l.Heading, Bearing: rel(heading, l.Heading)})
		}
	}
	facts := explore.Describe(roads, ok, h.Mem)
	recent := h.Mem.RecentVisits(h.Policies.Lookback())
	visits := make([]policy.Visit, len(recent))
	for i, v := range recent {
		visits[i] = policy.Visit{Turn: v.Turn, PanoID: v.PanoID}
	}
	advice := h.Policies.Evaluate(policy.State{Recent: visits, Roads: facts.Links, RoadsKnown: facts.Known})
	return policy.Apply(facts.Text, advice)
}

func (h *Harness) Links(ctx context.Context, pano string) ([]streetview.Link, bool) {
	return h.SV.Links(ctx, pano)
}

// ResolveAddress snaps an address to a walkable panorama (see streetview.Client.ResolveAddress).
func (h *Harness) ResolveAddress(ctx context.Context, location string, radiusM int) (streetview.Pano, error) {
	return h.SV.ResolveAddress(ctx, location, radiusM)
}
func (h *Harness) Geocode(ctx context.Context, q string) (geocode.Result, error) {
	return h.Geo.Geocode(ctx, q)
}
func (h *Harness) MaxForwardTurn() float64 { return h.Cfg.MaxForwardTurn }
func (h *Harness) Walk(ctx context.Context, req walk.Request) (walk.Result, error) {
	return h.walker.Walk(ctx, req)
}
func (h *Harness) ForwardConfig() ForwardConfig { return h.Cfg.Forward }
func (h *Harness) SearchRadiusM() int           { return h.Cfg.SearchRadiusM }
func (h *Harness) RoadText(ctx context.Context, cam *Camera) string {
	return h.roadHint(ctx, cam)
}
func (h *Harness) RecordVisit(turn int, pano string, lat, lng, heading float64) int {
	return h.Mem.RecordVisit(turn, pano, lat, lng, heading)
}
func (h *Harness) CurrentTurn() int { return h.turn }
func (h *Harness) PublishVisit(pano string, lat, lng float64, jump bool) {
	h.Bus.Publish(events.KindVisit, map[string]any{"pano": pano, "lat": lat, "lng": lng, "jump": jump})
}
func (h *Harness) VisitCountNear(lat, lng, radiusM float64) (int, int) {
	return h.Mem.VisitCountNear(lat, lng, radiusM)
}
func (h *Harness) Capture(ctx context.Context, cam *Camera) (*memory.Scene, []byte, SceneNotes, error) {
	return h.capture(ctx, cam)
}
func (h *Harness) JournalPath() string { return h.Cfg.JournalPath }
func (h *Harness) PublishNote(note string, cam *Camera) {
	h.Bus.Publish(events.KindNote, map[string]any{"note": note, "lat": cam.Lat, "lng": cam.Lng, "heading": cam.Heading, "pano": cam.Pano})
}
func (h *Harness) ActiveScene(cam *Camera) *memory.Scene { return h.activeScene(cam) }
func (h *Harness) AppendLogNote(line string)             { h.logNotes = append(h.logNotes, line) }
func (h *Harness) RememberPending(note string) {
	h.pendingNote = strings.TrimSpace(h.pendingNote + "\n" + note)
}
func (h *Harness) Embed(ctx context.Context, text string) ([]float32, error) {
	return retryTransient(ctx, h, "embedding", func() ([]float32, error) {
		return h.Emb.Embed(ctx, text)
	})
}
func (h *Harness) SaveNote(ctx context.Context, sc *memory.Scene, vec []float32) error {
	if err := h.Mem.SetNote(sc.ID, sc.Note, sc.EmbedText, vec); err != nil {
		return err
	}
	h.lastVec = vec
	return nil
}
func (h *Harness) LastImage() []byte { return h.lastImg }
func (h *Harness) LastVector() []float32 {
	return h.lastVec
}
func (h *Harness) Duplicate(vec []float32, pano string, sceneID int64) (*memory.Anchor, error) {
	return h.Mem.DuplicateAnchor(vec, pano, sceneID, h.gate)
}
func (h *Harness) TakeLogNotes() []string { return slices.Clone(h.logNotes) }
func (h *Harness) ClearLogNotes()         { h.logNotes = nil }
func (h *Harness) InsertAnchor(ctx context.Context, entry memory.AnchorEntry) (int64, error) {
	return h.Mem.InsertAnchor(entry)
}
func (h *Harness) CountAnchor() { h.Anchors++ }
func (h *Harness) PublishAnchor(id int64, title, obs string, sc *memory.Scene, notes []string, copyright string, hasImage bool) {
	h.Bus.Publish(events.KindAnchor, map[string]any{"id": id, "title": title, "observation": obs, "description": sc.Description,
		"region": sc.Region, "lat": sc.Lat, "lng": sc.Lon, "notes": notes, "copyright": copyright, "has_image": hasImage,
		"pano": sc.PanoID, "heading": sc.Heading, "pitch": sc.Pitch, "fov": sc.FOV, "weather": sc.Weather,
		"objects": sc.Objects, "entities": sc.Entities})
}
func (h *Harness) Nearby(lat, lng, radiusM float64, limit int) ([]memory.Hit, error) {
	return h.Mem.Nearby(lat, lng, radiusM, limit)
}
func (h *Harness) FindEntity(q string, exclude int64) ([]memory.EntityHit, error) {
	return h.Mem.FindEntity(q, exclude)
}
func (h *Harness) Scene(id int64) (*memory.Scene, error) { return h.Mem.Scene(id) }
func (h *Harness) Similar(vec []float32, k int, exclude int64) ([]memory.Hit, error) {
	return h.Mem.Similar(vec, k, exclude)
}
func (h *Harness) PublishRecall(query string, hits []RecallHit, entityHits int) {
	h.Bus.Publish(events.KindRecall, map[string]any{"query": query, "hits": hits, "entityHits": entityHits})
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
		p = append(p, k+"="+textutil.Clip(v, 60))
	}
	return strings.Join(p, ", ")
}

func firstLine(s string) string { return textutil.Clip(strings.SplitN(s, "\n", 2)[0], 200) }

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
