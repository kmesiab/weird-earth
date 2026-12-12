package loop

import (
	"context"
	"encoding/json"
	"errors"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/llm"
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

type failingVision struct{ calls int }

func (*failingVision) Name() string { return "failing-vision" }
func (v *failingVision) Perceive(context.Context, []byte) (vision.Perception, error) {
	v.calls++
	return vision.Perception{}, &llm.HTTPError{Path: "/chat/completions", StatusCode: http.StatusPaymentRequired, Body: "insufficient credits"}
}

type retryingVision struct {
	remaining int
	calls     int
}

func (v *retryingVision) Name() string { return "retrying-vision" }
func (v *retryingVision) Perceive(context.Context, []byte) (vision.Perception, error) {
	v.calls++
	if v.remaining > 0 {
		v.remaining--
		return vision.Perception{}, &llm.HTTPError{Path: "/chat/completions", StatusCode: http.StatusServiceUnavailable, Body: "temporary upstream failure"}
	}
	return vision.Perception{Description: "A clear scene.", Objects: []string{"street"}}, nil
}

type retryingStreetView struct {
	calls int
	image []byte
}

func (*retryingStreetView) Resolve(context.Context, string, string, int) (streetview.Pano, error) {
	return streetview.Pano{}, errors.New("unused")
}
func (s *retryingStreetView) Image(context.Context, string, float64, float64, float64) ([]byte, error) {
	s.calls++
	if s.calls < 3 {
		return nil, &streetview.HTTPError{StatusCode: http.StatusServiceUnavailable, Body: "temporary upstream failure"}
	}
	return s.image, nil
}
func (*retryingStreetView) Links(context.Context, string) ([]streetview.Link, bool) {
	return nil, false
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
	_, recallEvents, cancel := h.Bus.Subscribe()
	defer cancel()
	if o := h.Step(ctx, Recall, map[string]string{"query": "a place called MODI"}); !strings.Contains(o.Text, "exact") {
		t.Fatalf("recall entity: %q", o.Text)
	}
	select {
	case event := <-recallEvents:
		data, ok := event.Data.(map[string]any)
		if event.Kind != events.KindRecall || !ok || data["query"] != "a place called MODI" {
			t.Fatalf("recall event: %+v", event)
		}
	case <-time.After(time.Second):
		t.Fatal("successful recall did not publish a dashboard event")
	}
	if o := h.Step(ctx, GoForward, nil); !strings.Contains(o.Text, "Walked") {
		t.Fatalf("second forward: %q", o.Text)
	}
	if o := h.Step(ctx, TakePicture, nil); !strings.Contains(o.Text, "SCENE NOVELTY: FAMILIAR") || !strings.Contains(o.Text, "RECURRING NAME") || strings.Contains(o.Text, "SALIENT") {
		t.Fatalf("expected familiar scene with recurring-name context, not salience: %q", o.Text)
	}
}

func TestSceneNoveltyComesFromEmbeddingSimilarity(t *testing.T) {
	tests := []struct {
		name      string
		matches   []memory.Hit
		available bool
		revisit   int
		want      string
		wantVisit int
	}{
		{name: "no prior scenes", available: true, want: sceneNovel},
		{name: "low similarity", matches: []memory.Hit{{Similarity: 0.79}}, available: true, want: sceneNovel},
		{name: "threshold similarity", matches: []memory.Hit{{Similarity: 0.80}}, available: true, want: sceneFamiliar},
		{name: "same panorama remains embedding-novel", matches: []memory.Hit{{Similarity: 0.2}}, available: true, revisit: 1, want: sceneNovel, wantVisit: 1},
		{name: "memory unavailable", available: false, want: sceneUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := assessNovelty(tt.matches, tt.available, tt.revisit, 0.80)
			if got.status != tt.want {
				t.Fatalf("assessment = %q; want %q", got.status, tt.want)
			}
			if got.revisit != tt.wantVisit {
				t.Fatalf("revisit count = %d; want %d", got.revisit, tt.wantVisit)
			}
		})
	}
}

func TestRecurringNameDoesNotSuppressNovelty(t *testing.T) {
	sc := &memory.Scene{ID: 2, Description: "A new scene with an old shop name."}
	n := sceneNotes{
		shared:     []memory.EntityHit{{Entity: "MODI", Match: "exact", SceneID: 1}},
		assessment: assessNovelty(nil, true, 0, 0.80),
	}
	text := sceneText(sc, n)
	if !strings.Contains(text, "SCENE NOVELTY: NOVEL") || !strings.Contains(text, "RECURRING NAME") || strings.Contains(text, "SALIENT") {
		t.Fatalf("recurring name changed novelty assessment: %q", text)
	}
}

func TestSystemPromptUsesEngineNoveltyAssessment(t *testing.T) {
	for _, phrase := range []string{"Treat NOVEL as a salience candidate", "A RECURRING NAME is context only", "If memory is UNKNOWN, do not assume the scene is new"} {
		if !strings.Contains(SystemPrompt, phrase) {
			t.Errorf("system prompt missing %q", phrase)
		}
	}
	if strings.Contains(SystemPrompt, "SALIENT — follow it up") {
		t.Fatal("system prompt still treats repeated names as salient")
	}
}

func TestLLMDriverReceivesEngineNoveltyAssessment(t *testing.T) {
	h := newHarness(t)
	if obs := h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"}); strings.HasPrefix(obs.Text, "ERROR:") {
		t.Fatal(obs.Text)
	}

	requests := 0
	var toolResult string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		requests++
		var req struct {
			Messages []struct {
				Role    string `json:"role"`
				Content any    `json:"content"`
			} `json:"messages"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if requests == 1 {
			w.Header().Set("Content-Type", "text/event-stream")
			_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"picture-1\",\"function\":{\"name\":\"take_picture\",\"arguments\":\"{}\"}}]}}]}\n\n" + "data: [DONE]\n\n"))
			return
		}
		for _, m := range req.Messages {
			if m.Role == "tool" {
				toolResult, _ = m.Content.(string)
			}
		}
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"content\":\"I will keep exploring.\"}}]}\n\n" + "data: [DONE]\n\n"))
	}))
	defer server.Close()
	client := llm.NewOpenRouter("test")
	client.BaseURL, client.HTTP = server.URL, server.Client()
	if err := (LLMDriver{C: client, Model: "fixture-model", MaxTurns: 2}).Run(context.Background(), h, ""); err != nil {
		t.Fatal(err)
	}
	if requests != 2 || !strings.Contains(toolResult, "SCENE NOVELTY: NOVEL") {
		t.Fatalf("model did not receive the engine assessment (requests=%d, tool result=%q)", requests, toolResult)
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

func TestLLMDriverExcludesPrivateReasoning(t *testing.T) {
	h := newHarness(t)

	var reqReasoning map[string]any
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Reasoning map[string]any `json:"reasoning"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		reqReasoning = req.Reasoning
		w.Header().Set("Content-Type", "text/event-stream")
		// Model may still emit delta.reasoning even when disabled; our driver ignores it.
		reasoningToken := "SECRET_PRIVATE_REASONING thinking about approach..."
		contentToken := "I notice an unusual doorway and want to inspect it."
		_, _ = w.Write([]byte(
			"data: {\"choices\":[{\"delta\":{\"reasoning\":\"" + reasoningToken + "\"}}]}\n\n" +
				"data: {\"choices\":[{\"delta\":{\"content\":\"" + contentToken + "\"}}]}\n\n" +
				"data: [DONE]\n\n"))
	}))
	defer server.Close()

	client := llm.NewOpenRouter("test")
	client.BaseURL, client.HTTP = server.URL, server.Client()

	// Verify the driver disables reasoning in the request.
	if err := (LLMDriver{C: client, Model: "fixture-model", MaxTurns: 1}).Run(context.Background(), h, ""); err != nil {
		t.Fatal(err)
	}
	if reqReasoning["enabled"] != false {
		t.Errorf("reasoning should be disabled; got %#v", reqReasoning)
	}

	// Assert the persisted thought contains only public text, no reasoning payload.
	store := h.Mem.(*memory.Store)
	// Switch to a second session so History() returns the first session's thoughts.
	if err := store.StartSession("legacy", "test"); err != nil {
		t.Fatal(err)
	}
	history := store.History(10)
	tsArr, ok := history["thoughts"].([]map[string]any)
	if !ok || len(tsArr) != 1 {
		t.Fatalf("expected one thought in history; got %#v", history["thoughts"])
	}
	if _, exists := tsArr[0]["reasoning"]; exists {
		t.Fatalf("reasoning appeared in history thought — legacy column must stay out of API responses")
	}
	if tsArr[0]["thought"] != "I notice an unusual doorway and want to inspect it." {
		t.Fatalf("stored thought = %q", tsArr[0]["thought"])
	}
}

func TestLLMDriverStopsAndReportsVisionFailure(t *testing.T) {
	h := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	perceiver := &failingVision{}
	h.Vis = perceiver
	calls := 0
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		calls++
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = w.Write([]byte("data: {\"choices\":[{\"delta\":{\"tool_calls\":[{\"index\":0,\"id\":\"call-1\",\"function\":{\"name\":\"take_picture\",\"arguments\":\"{}\"}}]}}]}\n\n" +
			"data: [DONE]\n\n"))
	}))
	defer server.Close()
	client := llm.NewOpenRouter("test")
	client.BaseURL, client.HTTP = server.URL, server.Client()
	err := (LLMDriver{C: client, Model: "fixture-model", MaxTurns: 5}).Run(context.Background(), h, "")
	if !errors.Is(err, errUnableToSee) || !strings.Contains(err.Error(), "HTTP 402: insufficient credits") {
		t.Fatalf("driver error = %v", err)
	}
	if calls != 1 {
		t.Fatalf("driver made %d model requests after vision failed; want 1", calls)
	}
	if perceiver.calls != 1 {
		t.Fatalf("driver retried permanent vision failure %d times; want 1", perceiver.calls)
	}
	past, _, cancel := h.Bus.Subscribe()
	defer cancel()
	var reported bool
	for _, event := range past {
		if event.Kind != events.KindTool {
			continue
		}
		data := event.Data.(map[string]any)
		if result, _ := data["result"].(string); strings.Contains(result, "ERROR: unable to see current scene: vision: /chat/completions HTTP 402: insufficient credits") {
			reported = true
		}
	}
	if !reported {
		t.Fatal("vision failure wasn't reported in the dashboard tool event")
	}
}

func TestPictureRetriesTransientVisionError(t *testing.T) {
	h := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	perceiver := &retryingVision{remaining: 2}
	h.Vis = perceiver
	obs := h.Step(context.Background(), TakePicture, nil)
	if strings.HasPrefix(obs.Text, "ERROR:") || perceiver.calls != 3 {
		t.Fatalf("picture after transient failures = %q; vision calls = %d", obs.Text, perceiver.calls)
	}
	if h.fatalErr != nil {
		t.Fatalf("transient vision failures stayed fatal: %v", h.fatalErr)
	}
}

func TestPictureStopsAfterTransientRetryLimit(t *testing.T) {
	h := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	perceiver := &retryingVision{remaining: 10}
	h.Vis = perceiver
	obs := h.Step(context.Background(), TakePicture, nil)
	if perceiver.calls != maxCaptureAttempts || !strings.HasPrefix(obs.Text, "ERROR: unable to see current scene:") {
		t.Fatalf("picture after retry limit = %q; vision calls = %d", obs.Text, perceiver.calls)
	}
	if h.fatalErr == nil {
		t.Fatal("exhausted vision retries did not stop the run")
	}
}

func TestPictureRetriesTransientImageFetch(t *testing.T) {
	if _, err := os.Stat("../../fixtures/photos/p0.jpg"); err != nil {
		t.Skip("fixtures missing")
	}
	image, err := os.ReadFile("../../fixtures/photos/p0.jpg")
	if err != nil {
		t.Fatal(err)
	}
	h := newHarness(t)
	sv := &retryingStreetView{image: image}
	h.SV = sv
	h.Cam = Camera{Pano: "fixture", Lat: 35.6595, Lng: 139.7005}
	obs := h.Step(context.Background(), TakePicture, nil)
	if strings.HasPrefix(obs.Text, "ERROR:") || sv.calls != 3 {
		t.Fatalf("picture after transient fetch failures = %q; image calls = %d", obs.Text, sv.calls)
	}
	if h.fatalErr != nil {
		t.Fatalf("transient image failures stayed fatal: %v", h.fatalErr)
	}
}

func TestPictureDoesNotRetryCreditErrors(t *testing.T) {
	h := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	perceiver := &failingVision{}
	h.Vis = perceiver
	obs := h.Step(context.Background(), TakePicture, nil)
	if !strings.Contains(obs.Text, "HTTP 402: insufficient credits") {
		t.Fatalf("picture error = %q", obs.Text)
	}
	if perceiver.calls != 1 {
		t.Fatalf("credit failure retried %d times; want 1", perceiver.calls)
	}
	if h.fatalErr == nil || !errors.Is(h.fatalErr, errUnableToSee) {
		t.Fatalf("credit error was not fatal: %v", h.fatalErr)
	}
}

func TestRetryDelayHonorsAndBoundsRetryAfter(t *testing.T) {
	if got := retryDelay(&llm.HTTPError{StatusCode: http.StatusTooManyRequests, RetryAfterHeader: "3"}, 1); got != 3*time.Second {
		t.Fatalf("Retry-After delay = %s; want 3s", got)
	}
	if got := retryDelay(&llm.HTTPError{StatusCode: http.StatusTooManyRequests, RetryAfterHeader: "60"}, 1); got != 10*time.Second {
		t.Fatalf("bounded Retry-After delay = %s; want 10s", got)
	}
}

func TestRetryableClassifiesTransientVisionFailures(t *testing.T) {
	for _, status := range []int{http.StatusRequestTimeout, http.StatusTooManyRequests, http.StatusBadGateway, http.StatusServiceUnavailable} {
		if !llm.Retryable(&llm.HTTPError{StatusCode: status}) {
			t.Errorf("HTTP %d should be retryable", status)
		}
	}
	for _, status := range []int{http.StatusUnauthorized, http.StatusPaymentRequired, http.StatusBadRequest} {
		if llm.Retryable(&llm.HTTPError{StatusCode: status}) {
			t.Errorf("HTTP %d should not be retryable", status)
		}
	}
	if !llm.Retryable(&net.DNSError{IsTimeout: true}) {
		t.Fatal("network timeout should be retryable")
	}
}
