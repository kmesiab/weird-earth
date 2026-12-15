package loop

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/textutil"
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
	Schema() llm.Schema // JSON-schema "parameters" object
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

// schema is an object of string arguments, keyed by name with their descriptions.
func schema(required []string, props map[string]string) llm.Schema {
	p := make(map[string]llm.Property, len(props))
	for k, d := range props {
		p[k] = llm.Property{Type: "string", Description: d}
	}
	return llm.ObjectSchema(p, required...)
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

func (t poseTool) Name() string        { return t.name }
func (t poseTool) Description() string { return t.desc }
func (t poseTool) Schema() llm.Schema  { return schema(nil, nil) }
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

// ---------- search_address ----------

type searchAddress struct{ env SearchEnv }

// NewSearchAddress builds the teleport tool.
func NewSearchAddress(env SearchEnv) Tool { return searchAddress{env} }

func (searchAddress) Name() string { return SearchAddress }
func (searchAddress) Description() string {
	return "Teleport to the Street View panorama nearest an address or place name."
}
func (searchAddress) Schema() llm.Schema {
	return schema([]string{"query"}, map[string]string{"query": "Address or place name"})
}

// Execute geocodes, then snaps to the nearest walkable pano (user photospheres and link-less
// panoramas are rejected in favour of a linked one within 300 m; see streetview.ResolveAddress).
func (t searchAddress) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	env := t.env
	q := strings.TrimSpace(args["query"])
	if q == "" {
		return Observation{}, errors.New("search_address needs a query")
	}
	g, err := env.Geocode(ctx, q)
	if err != nil {
		return Observation{}, fmt.Errorf("geocode: %w", err)
	}
	p, err := env.ResolveAddress(ctx, fmt.Sprintf("%.7f,%.7f", g.Lat, g.Lng), env.SearchRadiusM())
	if err != nil {
		return Observation{}, fmt.Errorf("no panorama within %d m of %s: %w", env.SearchRadiusM(), g.Formatted, err)
	}
	*cam = Camera{Pano: p.ID, Lat: p.Lat, Lng: p.Lon, Heading: cam.Heading, Pitch: 0, FOV: 90, Copyright: p.Copyright}
	env.RecordVisit(env.CurrentTurn(), p.ID, p.Lat, p.Lon, cam.Heading)
	env.PublishVisit(p.ID, p.Lat, p.Lon, true)
	msg := fmt.Sprintf("Arrived: %q geocoded by %s to %s; snapped to %s.", q, g.Source, g.Formatted, cam)
	if n, panos := env.VisitCountNear(p.Lat, p.Lon, 150); n > 1 {
		msg += fmt.Sprintf(" MEMORY: %d earlier visits across %d panoramas within 150 m.", n-1, panos)
	}
	return Observation{Text: msg + " " + env.RoadText(ctx, cam)}, nil
}

// ---------- take_picture ----------

type takePicture struct{ env PictureEnv }

// NewTakePicture builds the capture tool.
func NewTakePicture(env PictureEnv) Tool { return takePicture{env} }

func (takePicture) Name() string { return TakePicture }
func (takePicture) Description() string {
	return "Capture the current view. Returns the image, a description, named things, objects, and memory hints."
}
func (takePicture) Schema() llm.Schema { return schema(nil, nil) }
func (t takePicture) Execute(ctx context.Context, cam *Camera, _ map[string]string) (Observation, error) {
	sc, img, n, err := t.env.Capture(ctx, cam)
	if err != nil {
		return Observation{}, err
	}
	return Observation{Text: sceneText(sc, n) + t.env.RoadText(ctx, cam), Image: img}, nil
}

// ---------- take_notes ----------

type takeNotes struct{ env NotesEnv }

// NewTakeNotes builds the field-note tool.
func NewTakeNotes(env NotesEnv) Tool { return takeNotes{env} }

func (takeNotes) Name() string { return TakeNotes }
func (takeNotes) Description() string {
	return "Jot a private field note (hunch, question, thing to come back to). No picture, no log entry; it is attached to the current scene's memory and to your next captain's-log entry."
}
func (takeNotes) Schema() llm.Schema {
	return schema([]string{"note"}, map[string]string{"note": "The note text"})
}

// Execute appends to journal.md and binds the note. Binding rule: if a picture of the current,
// unchanged pose exists (the "active scene"), the note is attached to it and that scene is
// re-embedded now; otherwise it is held and attached to the next scene captured.
func (t takeNotes) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	env := t.env
	note := strings.TrimSpace(args["note"])
	if note == "" {
		return Observation{}, errors.New("take_notes needs a note")
	}
	ts := time.Now()
	line := fmt.Sprintf("- **%s** · `%.6f,%.6f` · heading %.0f° · pano `%s` — %s\n", ts.Format("2006-01-02 15:04:05 MST"), cam.Lat, cam.Lng, cam.Heading, cam.Pano, note)
	if err := appendFile(env.JournalPath(), line); err != nil {
		return Observation{}, err
	}
	env.PublishNote(note, cam)
	env.AppendLogNote(fmt.Sprintf("%s · (%.5f, %.5f) h%.0f° — %s", ts.Format("15:04:05"), cam.Lat, cam.Lng, cam.Heading, note))
	if sc := env.ActiveScene(cam); sc != nil {
		sc.Note = strings.TrimSpace(sc.Note + "\n" + note)
		sc.EmbedText = memory.EmbedTextFor(sc)
		vec, err := env.Embed(ctx, sc.EmbedText)
		if err != nil {
			return Observation{}, err
		}
		if err := env.SaveNote(ctx, sc, vec); err != nil {
			return Observation{}, err
		}
		return Observation{Text: fmt.Sprintf("Noted in journal and bound to scene #%d (re-embedded). Will appear in your next log entry.", sc.ID)}, nil
	}
	env.RememberPending(note)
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

type dropAnchor struct{ env AnchorEnv }

// NewDropAnchor builds the captain's-log tool.
func NewDropAnchor(env AnchorEnv) Tool { return dropAnchor{env} }

func (dropAnchor) Name() string { return DropAnchor }
func (dropAnchor) Description() string {
	return "Stop here: capture the view and write a captain's-log entry about what is strange and why you stopped."
}
func (dropAnchor) Schema() llm.Schema {
	return schema([]string{"title", "observation"}, map[string]string{
		"title":       "Short headline for the oddity",
		"observation": "A 4–7 sentence field entry: vivid details, why they feel surprising or meaningful, what they might reveal about this place, and one question or comparison. Distinguish visible facts from guesses; be curious, warm, and specific.",
	})
}
func (t dropAnchor) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	env := t.env
	title, obs := strings.TrimSpace(args["title"]), strings.TrimSpace(args["observation"])
	if title == "" || obs == "" {
		return Observation{}, errors.New("drop_anchor needs title and observation")
	}
	sc := env.ActiveScene(cam)
	img := env.LastImage()
	if sc == nil {
		var err error
		if sc, img, _, err = env.Capture(ctx, cam); err != nil {
			return Observation{}, err
		}
	}
	dup, err := env.Duplicate(env.LastVector(), sc.PanoID, sc.ID)
	if err != nil {
		return Observation{}, err
	}
	if dup != nil {
		return Observation{Text: fmt.Sprintf("ANCHOR SKIPPED (duplicate, similarity %.2f): already logged as %q. Drive on.", dup.Similarity, dup.Title)}, nil
	}
	logNotes := env.TakeLogNotes()
	id, err := env.InsertAnchor(ctx, memory.AnchorEntry{SceneID: sc.ID, Title: title, Observation: obs,
		Notes: logNotes, Copyright: cam.Copyright, Image: img})
	if err != nil {
		return Observation{}, fmt.Errorf("captain's log: %w", err)
	}
	env.ClearLogNotes()
	env.CountAnchor()
	env.PublishAnchor(id, title, obs, sc, logNotes, cam.Copyright, len(img) > 0)
	return Observation{Text: fmt.Sprintf("ANCHOR SAVED TO DATABASE: %q, with %d field note(s). Scene #%d remembered as logged.", title, len(logNotes), sc.ID), Image: img}, nil
}

// ---------- recall ----------

// RecallHit is one semantic recall match as published to the dashboard.
type RecallHit struct {
	Scene       int64   `json:"scene"`
	Similarity  float64 `json:"sim"`
	Noted       bool    `json:"noted"`
	Description string  `json:"desc"`
	Lat         float64 `json:"lat"`
	Lng         float64 `json:"lng"`
	Weather     string  `json:"weather"`
	Region      string  `json:"region"`
}

type recall struct{ env RecallEnv }

// NewRecall builds the memory-search tool.
func NewRecall(env RecallEnv) Tool { return recall{env} }

func (recall) Name() string { return Recall }
func (recall) Description() string {
	return "Search memory without moving: by name (\"have I seen a place called X\"), by description (\"vending machine shrine\"), or \"near here\"."
}
func (recall) Schema() llm.Schema {
	return schema([]string{"query"}, map[string]string{"query": "What to look up"})
}
func (t recall) Execute(ctx context.Context, cam *Camera, args map[string]string) (Observation, error) {
	env := t.env
	q := strings.TrimSpace(args["query"])
	if q == "" {
		return Observation{}, errors.New("recall needs a query")
	}
	var b strings.Builder
	fmt.Fprintf(&b, "RECALL %q:\n", q)
	lq := strings.ToLower(q)
	if strings.Contains(lq, "near here") || strings.Contains(lq, "been here") || strings.Contains(lq, "nearby") {
		hits, err := env.Nearby(cam.Lat, cam.Lng, 150, 5)
		if err != nil {
			return Observation{}, err
		}
		n, panos := env.VisitCountNear(cam.Lat, cam.Lng, 150)
		fmt.Fprintf(&b, "  proximity: %d visits across %d panoramas within 150 m; %d described scenes:\n", n, panos, len(hits))
		for _, x := range hits {
			fmt.Fprintf(&b, "    - scene #%d at (%.5f, %.5f), region %s, weather %s, %.0f m @ %.0f°: %s\n", x.Scene.ID, x.Scene.Lat, x.Scene.Lon, x.Scene.Region, x.Scene.Weather, x.DistM, geo.Bearing(cam.Lat, cam.Lng, x.Scene.Lat, x.Scene.Lon), textutil.Clip(x.Scene.Description, 110))
		}
	}
	best := map[string]memory.EntityHit{} // best match per (scene, entity)
	var order []string
	for _, cand := range entityCandidates(q) {
		hs, err := env.FindEntity(cand, 0)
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
		sc, err := env.Scene(x.SceneID)
		if err != nil {
			return Observation{}, err
		}
		fmt.Fprintf(&b, "\n    - '%s' [%s, %s %.2f] in scene #%d at (%.5f, %.5f), region %s, weather %s, %.0f m from here", x.Entity, x.Type, x.Match, x.Score,
			x.SceneID, sc.Lat, sc.Lon, sc.Region, sc.Weather, geo.HaversineM(cam.Lat, cam.Lng, sc.Lat, sc.Lon))
	}
	vec, err := env.Embed(ctx, q)
	if err != nil {
		return Observation{}, err
	}
	hits, err := env.Similar(vec, 3, 0)
	if err != nil {
		return Observation{}, err
	}
	b.WriteString("\n  semantic (vector) matches:\n")
	var pub []RecallHit
	for _, x := range hits {
		pub = append(pub, RecallHit{Scene: x.Scene.ID, Similarity: x.Similarity, Noted: x.Scene.Note != "", Description: textutil.Clip(x.Scene.Description, 90),
			Lat: x.Scene.Lat, Lng: x.Scene.Lon, Weather: x.Scene.Weather, Region: x.Scene.Region})
	}
	env.PublishRecall(q, pub, len(order))
	for i, x := range hits {
		note := ""
		if x.Scene.Note != "" {
			note = " [noted: " + textutil.Clip(x.Scene.Note, 60) + "]"
		}
		fmt.Fprintf(&b, "    %d. scene #%d sim %.3f at (%.5f, %.5f), region %s, weather %s%s: %s\n", i+1, x.Scene.ID, x.Similarity, x.Scene.Lat, x.Scene.Lon, x.Scene.Region, x.Scene.Weather, note, textutil.Clip(x.Scene.Description, 100))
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
