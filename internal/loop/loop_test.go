package loop

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/mock"
	"github.com/kmesiab/weird-earth/internal/streetview"
	"github.com/kmesiab/weird-earth/internal/vision"
)

type fixedVision struct{}

func (fixedVision) Name() string { return "fixed" }
func (fixedVision) Perceive(context.Context, []byte) (vision.Perception, error) {
	return vision.ParseRaw(`{"description":"busy street with a large screen","proper_nouns":[{"entity":"MODI","type":"business"}],"objects":["screen","tree"]}`)
}

type quietCtx struct{}

func (quietCtx) Weather(context.Context, float64, float64) string { return "clear" }
func (quietCtx) Region(context.Context, float64, float64) string  { return "Shibuya" }

func newHarness(t *testing.T) *Harness {
	t.Helper()
	dir := t.TempDir()
	hc := &http.Client{Transport: &mock.Transport{PhotoDir: "../../fixtures/photos"}}
	emb := vision.HashEmbedder{D: 64}
	mem, err := memory.Open(filepath.Join(dir, "m.db"), emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mem.Close() })
	if err := mem.StartSession("t", "mock"); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.JournalPath, cfg.FrameDir = filepath.Join(dir, "journal.md"), filepath.Join(dir, "frames")
	h := &Harness{Cfg: cfg, SV: streetview.New("K", hc), Geo: geocode.Google{Key: "K", HTTP: hc}, Vis: fixedVision{}, Emb: emb,
		Ctx: quietCtx{}, Mem: mem, Bus: events.NewBus(50)}
	h.Init()
	return h
}

func TestCameraVerbs(t *testing.T) {
	h := newHarness(t)
	ctx := context.Background()
	h.Step(ctx, SearchAddress, map[string]string{"query": "anywhere"})
	h.Step(ctx, TurnLeft, nil)
	if h.Cam.Heading != 270 {
		t.Fatalf("heading %v", h.Cam.Heading)
	}
	for range 4 {
		h.Step(ctx, PanUp, nil)
	}
	if h.Cam.Pitch != 90 {
		t.Fatalf("pitch clamp %v", h.Cam.Pitch)
	}
	for range 10 {
		h.Step(ctx, ZoomIn, nil)
	}
	if h.Cam.FOV != 20 {
		t.Fatalf("fov clamp %v", h.Cam.FOV)
	}
	if o := h.Step(ctx, "fly", nil); !strings.HasPrefix(o.Text, "ERROR: unknown verb") {
		t.Fatalf("unknown verb: %q", o.Text)
	}
}

func TestForwardNotesAnchorRecall(t *testing.T) {
	if _, err := os.Stat("../../fixtures/photos/p0.jpg"); err != nil {
		t.Skip("fixtures missing")
	}
	h := newHarness(t)
	ctx := context.Background()
	h.Step(ctx, SearchAddress, map[string]string{"query": "Shibuya"})
	start := h.Cam
	o := h.Step(ctx, GoForward, nil)
	if h.Cam.Pano == start.Pano || h.Cam.Heading != start.Heading {
		t.Fatalf("go_forward should move and keep heading: %q", o.Text)
	}
	if o := h.Step(ctx, TakePicture, nil); o.Image == nil || !strings.Contains(o.Text, "MODI") {
		t.Fatalf("take_picture: %q", o.Text)
	}
	if o := h.Step(ctx, TakeNotes, map[string]string{"note": "the screen is blank"}); !strings.Contains(o.Text, "bound to scene") {
		t.Fatalf("take_notes: %q", o.Text)
	}
	if j, _ := os.ReadFile(h.Cfg.JournalPath); !strings.Contains(string(j), "the screen is blank") {
		t.Fatal("journal not written")
	}
	o = h.Step(ctx, DropAnchor, map[string]string{"title": "Blank screen", "observation": "A dead billboard."})
	if !strings.Contains(o.Text, "ANCHOR SAVED TO DATABASE") || !strings.Contains(o.Text, "1 field note") {
		t.Fatalf("drop_anchor: %q", o.Text)
	}
	store := h.Mem.(*memory.Store)
	anchors := store.History(10)["anchors"].([]map[string]any)
	if len(anchors) != 1 || !anchors[0]["has_image"].(bool) {
		t.Fatalf("captain's log wasn't fully stored: %#v", anchors)
	}
	image, err := store.AnchorImage(anchors[0]["id"].(int64))
	if err != nil || len(image) == 0 {
		t.Fatalf("captain's log image missing from DB: %v", err)
	}
	if o := h.Step(ctx, DropAnchor, map[string]string{"title": "again", "observation": "again"}); !strings.Contains(o.Text, "SKIPPED") {
		t.Fatalf("dedup: %q", o.Text)
	}
	if o := h.Step(ctx, Recall, map[string]string{"query": "a place called MODI"}); !strings.Contains(o.Text, "exact") {
		t.Fatalf("recall entity: %q", o.Text)
	}
	if o := h.Step(ctx, GoForward, nil); !strings.Contains(o.Text, "Walked") {
		t.Fatalf("second forward: %q", o.Text)
	}
	if o := h.Step(ctx, TakePicture, nil); !strings.Contains(o.Text, "SALIENT") || !strings.Contains(o.Text, "FAMILIAR") {
		t.Fatalf("expected shared-name + familiar flags: %q", o.Text)
	}
}

func TestToolSchemas(t *testing.T) {
	h := newHarness(t)
	got := map[string]bool{}
	for _, s := range ToolSchemas(h.Tools()) {
		got[s.Function.Name] = true
	}
	for _, v := range []string{GoForward, TurnLeft, TurnRight, PanUp, PanDown, ZoomIn, ZoomOut, TakePicture, SearchAddress, DropAnchor, Recall, TakeNotes} {
		if !got[v] {
			t.Errorf("missing tool %s", v)
		}
	}
	if len(got) != 12 {
		t.Errorf("want 12 tools, got %d", len(got))
	}
}
