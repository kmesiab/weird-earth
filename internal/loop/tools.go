package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/captainslog"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/memory"
)

// Observation is what one verb returns to the model.
type Observation struct {
	Text  string
	Image []byte // set for take_picture / drop_anchor
}

// Tool is one verb the model may call.
type Tool interface {
	Name() string
	Description() string
	Schema() map[string]any // JSON-schema "parameters" object
	Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error)
}

// Verb names.
const (
	GoForward     = "go_forward"
	TurnLeft      = "turn_left"
	TurnRight     = "turn_right"
	PanUp         = "pan_up"
	PanDown       = "pan_down"
	ZoomIn        = "zoom_in"
	ZoomOut       = "zoom_out"
	TakePicture   = "take_picture"
	SearchAddress = "search_address"
	DropAnchor    = "drop_anchor"
	Recall        = "recall"
	TakeNotes     = "take_notes"
)

func schema(required []string, props map[string]string) map[string]any {
	p := map[string]any{}
	for k, d := range props {
		p[k] = map[string]any{"type": "string", "description": d}
	}
	s := map[string]any{"type": "object", "properties": p}
	if len(required) > 0 {
		s["required"] = required
	}
	return s
}

// ToolSchemas renders tools as OpenAI-style function definitions.
func ToolSchemas(tools []Tool) []llm.Tool {
	out := make([]llm.Tool, len(tools))
	for i, t := range tools {
		out[i] = llm.Tool{Type: "function", Function: llm.ToolFunction{Name: t.Name(), Description: t.Description(), Parameters: t.Schema()}}
	}
	return out
}

// ---------- camera-only verbs ----------

// poseTool adjusts the camera without any API call.
type poseTool struct {
	name, desc string
	apply      func(*Camera)
}

func (t poseTool) Name() string           { return t.name }
func (t poseTool) Description() string    { return t.desc }
func (t poseTool) Schema() map[string]any { return schema(nil, nil) }
func (t poseTool) Execute(_ context.Context, cam *Camera, _ map[string]string) (Observation, error) {
	t.apply(cam)
	return Observation{Text: "OK. " + cam.String()}, nil
}

func poseTools(c Config) []Tool {
	return []Tool{
		poseTool{TurnLeft, fmt.Sprintf("Rotate heading %.0f° left.", c.TurnStep), func(k *Camera) { k.turn(-c.TurnStep) }},
		poseTool{TurnRight, fmt.Sprintf("Rotate heading %.0f° right.", c.TurnStep), func(k *Camera) { k.turn(c.TurnStep) }},
		poseTool{PanUp, fmt.Sprintf("Tilt camera up %.0f°.", c.PitchStep), func(k *Camera) { k.tilt(c.PitchStep) }},
		poseTool{PanDown, fmt.Sprintf("Tilt camera down %.0f°.", c.PitchStep), func(k *Camera) { k.tilt(-c.PitchStep) }},
		poseTool{ZoomIn, fmt.Sprintf("Zoom in (field of view −%.0f°).", c.FOVStep), func(k *Camera) { k.zoom(-c.FOVStep, c.MinFOV, c.MaxFOV) }},
		poseTool{ZoomOut, fmt.Sprintf("Zoom out (field of view +%.0f°).", c.FOVStep), func(k *Camera) { k.zoom(c.FOVStep, c.MinFOV, c.MaxFOV) }},
	}
}

// ---------- go_forward ----------

type goForward struct{ h *Harness }

func (goForward) Name() string { return GoForward }
func (goForward) Description() string {
	return "Walk to the next panorama along the road in the direction you are facing."
}
func (goForward) Schema() map[string]any { return schema(nil, nil) }

// Execute picks the Tiles-metadata link with the smallest angular difference to the heading,
// moves to it, refreshes lat/lng, and keeps heading/pitch/fov. If the Tiles API is unavailable
// it probes the Static metadata endpoint 12/25/45 m ahead instead.
func (t goForward) Execute(ctx context.Context, cam *Camera, _ map[string]string) (Observation, error) {
	h := t.h
	mode := "tiles-links"
	var next string
	if links, ok := h.SV.Links(ctx, cam.Pano); ok {
		best, bestDiff := "", 361.0
		for _, l := range links {
			if d := geo.AngleDiff(l.Heading, cam.Heading); d < bestDiff {
				best, bestDiff = l.PanoID, d
			}
		}
		if best == "" || bestDiff > h.Cfg.MaxForwardTurn {
			return Observation{}, fmt.Errorf("no road within %.0f° of heading %.0f°. %s", h.Cfg.MaxForwardTurn, cam.Heading, h.roadHint(ctx, cam))
		}
		next = best
	} else {
		mode = "static-metadata-probe"
		for _, d := range []float64{12, 25, 45} {
			lat, lng := geo.Project(cam.Lat, cam.Lng, cam.Heading, d)
			p, err := h.SV.Resolve(ctx, fmt.Sprintf("%.7f,%.7f", lat, lng), "", 15)
			if err == nil && p.ID != cam.Pano && geo.AngleDiff(geo.Bearing(cam.Lat, cam.Lng, p.Lat, p.Lon), cam.Heading) <= h.Cfg.MaxForwardTurn {
				next = p.ID
				break
			}
		}
		if next == "" {
			return Observation{}, errors.New("no panorama found ahead (static metadata probe)")
		}
	}
	p, err := h.SV.Resolve(ctx, "", next, 50)
	if err != nil {
		return Observation{}, err
	}
	moved := geo.HaversineM(cam.Lat, cam.Lng, p.Lat, p.Lon)
	cam.Pano, cam.Lat, cam.Lng, cam.Copyright = p.ID, p.Lat, p.Lon, p.Copyright
	before := h.Mem.RecordVisit(h.turn, p.ID, p.Lat, p.Lon, cam.Heading)
	h.Bus.Publish(events.KindVisit, map[string]any{"pano": p.ID, "lat": p.Lat, "lng": p.Lon, "jump": false})
	msg := fmt.Sprintf("Walked %.0f m via %s. %s.", moved, mode, cam)
	if before > 0 {
		msg += fmt.Sprintf(" MEMORY: you have stood here %d time(s) before.", before)
	}
	return Observation{Text: msg + " " + h.roadHint(ctx, cam)}, nil
}

// ---------- search_address ----------

type searchAddress struct{ h *Harness }

func (searchAddress) Name() string { return SearchAddress }
func (searchAddress) Description() string {
	return "Teleport to the Street View panorama nearest an address or place name."
}
func (searchAddress) Schema() map[string]any {
	return schema([]string{"query"}, map[string]string{"query": "Address or place name"})
}

// Execute geocodes, then snaps to the nearest pano via Static metadata ?location=lat,lng&radius=.
func (t searchAddress) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	h := t.h
	q := strings.TrimSpace(args["query"])
	if q == "" {
		return Observation{}, errors.New("search_address needs a query")
	}
	g, err := h.Geo.Geocode(ctx, q)
	if err != nil {
		return Observation{}, fmt.Errorf("geocode: %w", err)
	}
	p, err := h.SV.Resolve(ctx, fmt.Sprintf("%.7f,%.7f", g.Lat, g.Lng), "", h.Cfg.SearchRadiusM)
	if err != nil {
		return Observation{}, fmt.Errorf("no panorama within %d m of %s: %w", h.Cfg.SearchRadiusM, g.Formatted, err)
	}
	*cam = Camera{Pano: p.ID, Lat: p.Lat, Lng: p.Lon, Heading: cam.Heading, Pitch: 0, FOV: 90, Copyright: p.Copyright}
	h.Mem.RecordVisit(h.turn, p.ID, p.Lat, p.Lon, cam.Heading)
	h.Bus.Publish(events.KindVisit, map[string]any{"pano": p.ID, "lat": p.Lat, "lng": p.Lon, "jump": true})
	msg := fmt.Sprintf("Arrived: %q geocoded by %s to %s; snapped to %s.", q, g.Source, g.Formatted, cam)
	if n, panos := h.Mem.VisitCountNear(p.Lat, p.Lon, 150); n > 1 {
		msg += fmt.Sprintf(" MEMORY: %d earlier visits across %d panoramas within 150 m.", n-1, panos)
	}
	return Observation{Text: msg + " " + h.roadHint(ctx, cam)}, nil
}

// ---------- take_picture ----------

type takePicture struct{ h *Harness }

func (takePicture) Name() string { return TakePicture }
func (takePicture) Description() string {
	return "Capture the current view. Returns the image, a description, named things, objects, and memory hints."
}
func (takePicture) Schema() map[string]any { return schema(nil, nil) }
func (t takePicture) Execute(ctx context.Context, cam *Camera, _ map[string]string) (Observation, error) {
	sc, img, n, err := t.h.capture(ctx, cam)
	if err != nil {
		return Observation{}, err
	}
	return Observation{Text: sceneText(sc, n) + t.h.roadHint(ctx, cam), Image: img}, nil
}

// ---------- take_notes ----------

type takeNotes struct{ h *Harness }

func (takeNotes) Name() string { return TakeNotes }
func (takeNotes) Description() string {
	return "Jot a private field note (hunch, question, thing to come back to). No picture, no log entry; it is attached to the current scene's memory and to your next captain's-log entry."
}
func (takeNotes) Schema() map[string]any {
	return schema([]string{"note"}, map[string]string{"note": "The note text"})
}

// Execute appends to journal.md and binds the note. Binding rule: if a picture of the current,
// unchanged pose exists (the "active scene"), the note is attached to it and that scene is
// re-embedded now; otherwise it is held and attached to the next scene captured.
func (t takeNotes) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	h := t.h
	note := strings.TrimSpace(args["note"])
	if note == "" {
		return Observation{}, errors.New("take_notes needs a note")
	}
	ts := time.Now()
	line := fmt.Sprintf("- **%s** · `%.6f,%.6f` · heading %.0f° · pano `%s` — %s\n", ts.Format("2006-01-02 15:04:05 MST"), cam.Lat, cam.Lng, cam.Heading, cam.Pano, note)
	if err := appendFile(h.Cfg.JournalPath, line); err != nil {
		return Observation{}, err
	}
	h.Bus.Publish(events.KindNote, map[string]any{"note": note, "lat": cam.Lat, "lng": cam.Lng, "heading": cam.Heading, "pano": cam.Pano})
	h.logNotes = append(h.logNotes, fmt.Sprintf("%s · (%.5f, %.5f) h%.0f° — %s", ts.Format("15:04:05"), cam.Lat, cam.Lng, cam.Heading, note))
	if sc := h.activeScene(cam); sc != nil {
		sc.Note = strings.TrimSpace(sc.Note + "\n" + note)
		sc.EmbedText = memory.EmbedTextFor(sc)
		vec, err := h.Emb.Embed(ctx, sc.EmbedText)
		if err != nil {
			return Observation{}, err
		}
		if err := h.Mem.SetNote(sc.ID, sc.Note, sc.EmbedText, vec); err != nil {
			return Observation{}, err
		}
		h.lastVec = vec
		return Observation{Text: fmt.Sprintf("Noted in journal and bound to scene #%d (re-embedded). Will appear in your next log entry.", sc.ID)}, nil
	}
	h.pendingNote = strings.TrimSpace(h.pendingNote + "\n" + note)
	return Observation{Text: "Noted in journal; no active picture, so it will attach to the next scene you capture and your next log entry."}, nil
}

func appendFile(path, s string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	if st, _ := f.Stat(); st != nil && st.Size() == 0 {
		_, _ = f.WriteString("# weird-earth journal\n\nScratchpad notes from take_notes, newest last.\n\n")
	}
	if _, err := f.WriteString(s); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

// ---------- drop_anchor ----------

type dropAnchor struct{ h *Harness }

func (dropAnchor) Name() string { return DropAnchor }
func (dropAnchor) Description() string {
	return "Stop here: capture the view and write a captain's-log entry about what is strange and why you stopped."
}
func (dropAnchor) Schema() map[string]any {
	return schema([]string{"title", "observation"}, map[string]string{
		"title":       "Short headline for the oddity",
		"observation": "A 4–7 sentence field entry: vivid details, why they feel surprising or meaningful, what they might reveal about this place, and one question or comparison. Distinguish visible facts from guesses; be curious, warm, and specific.",
	})
}
func (t dropAnchor) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	h := t.h
	title, obs := strings.TrimSpace(args["title"]), strings.TrimSpace(args["observation"])
	if title == "" || obs == "" {
		return Observation{}, errors.New("drop_anchor needs title and observation")
	}
	sc := h.activeScene(cam)
	img := h.lastImg
	if sc == nil {
		var err error
		if sc, img, _, err = h.capture(ctx, cam); err != nil {
			return Observation{}, err
		}
	}
	dup, err := h.Mem.DuplicateAnchor(h.lastVec, sc.PanoID, sc.ID, h.Cfg.DuplicateSimilarity)
	if err != nil {
		return Observation{}, err
	}
	if dup != nil {
		return Observation{Text: fmt.Sprintf("ANCHOR SKIPPED (duplicate, similarity %.2f): already logged as %q (%s). Drive on.", dup.Similarity, dup.Title, dup.LogRef)}, nil
	}
	res, err := h.Log.Commit(ctx, captainslog.Entry{Time: time.Now(), Title: title, Observation: obs, PanoID: sc.PanoID,
		Lat: sc.Lat, Lon: sc.Lon, Heading: sc.Heading, Pitch: sc.Pitch, FOV: sc.FOV, Region: sc.Region, Weather: sc.Weather,
		Description: sc.Description, Entities: sc.Entities, Objects: sc.Objects, Notes: h.logNotes, Copyright: cam.Copyright,
		Image: img, SessionID: h.Mem.Session(), Turn: h.turn})
	if err != nil {
		return Observation{}, fmt.Errorf("captain's log: %w", err)
	}
	notes := len(h.logNotes)
	h.logNotes = nil
	ref := shortSHA(res.SHA) + " " + res.URL
	if err := h.Mem.InsertAnchor(sc.ID, title, obs, ref); err != nil {
		return Observation{}, err
	}
	h.Anchors = append(h.Anchors, res)
	h.Bus.Publish(events.KindAnchor, map[string]any{"title": title, "observation": obs, "description": sc.Description, "region": sc.Region, "lat": sc.Lat, "lng": sc.Lon, "sha": res.SHA, "url": res.URL})
	return Observation{Text: fmt.Sprintf("ANCHOR DROPPED: %q committed (%s), with %d field note(s). Scene #%d remembered as logged.", title, ref, notes, sc.ID), Image: img}, nil
}

func shortSHA(s string) string { return s[:min(12, len(s))] }

// ---------- recall ----------

type recall struct{ h *Harness }

func (recall) Name() string { return Recall }
func (recall) Description() string {
	return "Search memory without moving: by name (\"have I seen a place called X\"), by description (\"vending machine shrine\"), or \"near here\"."
}
func (recall) Schema() map[string]any {
	return schema([]string{"query"}, map[string]string{"query": "What to look up"})
}
func (t recall) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	h := t.h
	q := strings.TrimSpace(args["query"])
	if q == "" {
		return Observation{}, errors.New("recall needs a query")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "RECALL %q:\n", q)
	lq := strings.ToLower(q)
	if strings.Contains(lq, "near here") || strings.Contains(lq, "been here") || strings.Contains(lq, "nearby") {
		hits, err := h.Mem.Nearby(cam.Lat, cam.Lng, 150, 5)
		if err != nil {
			return Observation{}, err
		}
		n, panos := h.Mem.VisitCountNear(cam.Lat, cam.Lng, 150)
		fmt.Fprintf(&b, "  proximity: %d visits across %d panoramas within 150 m; %d described scenes:\n", n, panos, len(hits))
		for _, x := range hits {
			fmt.Fprintf(&b, "    - scene #%d, %.0f m @ %.0f°: %s\n", x.Scene.ID, x.DistM, geo.Bearing(cam.Lat, cam.Lng, x.Scene.Lat, x.Scene.Lon), clip(x.Scene.Description, 110))
		}
	}
	best := map[string]memory.EntityHit{} // best match per (scene, entity)
	var order []string
	for _, cand := range entityCandidates(q) {
		hs, err := h.Mem.FindEntity(cand, 0)
		if err != nil {
			return Observation{}, err
		}
		for _, x := range hs {
			k := fmt.Sprint(x.SceneID, "|", x.Entity)
			if prev, ok := best[k]; !ok {
				order = append(order, k)
				best[k] = x
			} else if x.Score > prev.Score {
				best[k] = x
			}
		}
	}
	b.WriteString("  entity matches:")
	if len(order) == 0 {
		b.WriteString(" none")
	}
	for _, k := range order {
		x := best[k]
		sc, err := h.Mem.Scene(x.SceneID)
		if err != nil {
			return Observation{}, err
		}
		fmt.Fprintf(&b, "\n    - '%s' [%s, %s %.2f] in scene #%d at (%.5f, %.5f), %.0f m from here", x.Entity, x.Type, x.Match, x.Score,
			x.SceneID, sc.Lat, sc.Lon, geo.HaversineM(cam.Lat, cam.Lng, sc.Lat, sc.Lon))
	}
	vec, err := h.Emb.Embed(ctx, q)
	if err != nil {
		return Observation{}, err
	}
	hits, err := h.Mem.Similar(vec, 3, 0)
	if err != nil {
		return Observation{}, err
	}
	b.WriteString("\n  semantic (vector) matches:\n")
	var pub []map[string]any
	for _, x := range hits {
		pub = append(pub, map[string]any{"scene": x.Scene.ID, "sim": x.Similarity, "noted": x.Scene.Note != "", "desc": clip(x.Scene.Description, 90)})
	}
	h.Bus.Publish(events.KindRecall, map[string]any{"query": q, "hits": pub, "entityHits": len(order)})
	for i, x := range hits {
		note := ""
		if x.Scene.Note != "" {
			note = " [noted: " + clip(x.Scene.Note, 60) + "]"
		}
		fmt.Fprintf(&b, "    %d. scene #%d sim %.3f%s: %s\n", i+1, x.Scene.ID, x.Similarity, note, clip(x.Scene.Description, 100))
	}
	return Observation{Text: b.String()}, nil
}

func entityCandidates(q string) []string {
	out := []string{q}
	for _, quote := range []string{"'", "\""} {
		if i := strings.Index(q, quote); i >= 0 {
			if j := strings.Index(q[i+1:], quote); j > 0 {
				out = append(out, q[i+1:i+1+j])
			}
		}
	}
	for _, kw := range []string{"called ", "named "} {
		if i := strings.Index(strings.ToLower(q), kw); i >= 0 {
			out = append(out, strings.Trim(q[i+len(kw):], " ?.!'\""))
		}
	}
	return out
}
