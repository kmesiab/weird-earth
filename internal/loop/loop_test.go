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

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/memory"
	"github.com/kmesiab/weird-earth/internal/novelty"
	"github.com/kmesiab/weird-earth/internal/retry"
	"github.com/kmesiab/weird-earth/internal/retryhttp"
	"github.com/kmesiab/weird-earth/internal/vision"
)

// apis are the mocked external endpoints behind one test harness. The harness itself
// runs the production clients (streetview, geocode, vision, embeddings, geoctx) against them.
type apis struct {
	google *apimock.Google
	vision *apimock.OpenRouter
	places *apimock.Places
}

const (
	seedLat = 35.659500
	seedLng = 139.700550
	// scenePerception is what the mocked vision model reports for every frame.
	scenePerception = `{"description":"busy street with a large screen","proper_nouns":[{"entity":"MODI","type":"business"}],"objects":["screen","tree"]}`
)

// newHarness serves a short road running north from the seed (s0..s6, 10 m apart),
// with every address geocoding to the seed.
func newHarness(t *testing.T) (*Harness, *apis) {
	t.Helper()
	h, a := newBareHarness(t)
	a.google.SetGeocode(seedLat, seedLng, "Shibuya Crossing, Tokyo (apimock)")
	a.google.Road("s", seedLat, seedLng, 0, apimock.Even(6, 10)...)
	return h, a
}

// newBareHarness wires a harness to empty mock endpoints; the test lays out its own panoramas.
func newBareHarness(t *testing.T) (*Harness, *apis) {
	t.Helper()
	a := &apis{google: apimock.NewGoogle(t), vision: apimock.NewOpenRouter(t, 64), places: apimock.NewPlaces(t)}
	a.vision.SetPerception(scenePerception)
	dir := t.TempDir()
	emb := a.vision.Embedder()
	mem, err := memory.Open(filepath.Join(dir, "m.db"), emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { mem.Close() })
	if err := mem.StartSession("t", "test"); err != nil {
		t.Fatal(err)
	}
	cfg := DefaultConfig()
	cfg.JournalPath, cfg.FrameDir = filepath.Join(dir, "journal.md"), filepath.Join(dir, "frames")
	h := &Harness{Cfg: cfg, SV: a.google.StreetView(), Geo: a.google.Geocoder(), Vis: a.vision.Perceiver(), Emb: emb,
		Ctx: a.places.Fetcher(), Mem: mem, Bus: events.NewBus(50)}
	h.Init()
	return h, a
}

func TestCameraVerbs(t *testing.T) {
	h, _ := newHarness(t)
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
	h, a := newHarness(t)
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
	if a.google.Calls(apimock.StaticImage) != 1 || a.vision.Calls(apimock.ChatPath) != 1 || a.vision.Calls(apimock.EmbeddingsPath) == 0 {
		t.Fatalf("take_picture endpoint calls: image=%d vision=%d embed=%d", a.google.Calls(apimock.StaticImage), a.vision.Calls(apimock.ChatPath), a.vision.Calls(apimock.EmbeddingsPath))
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
	anchors := store.History(10).Anchors
	if len(anchors) != 1 || !anchors[0].HasImage {
		t.Fatalf("captain's log wasn't fully stored: %#v", anchors)
	}
	image, err := store.AnchorImage(anchors[0].ID)
	if err != nil || len(image) == 0 {
		t.Fatalf("captain's log image missing from DB: %v", err)
	}
	if o := h.Step(ctx, DropAnchor, map[string]string{"title": "again", "observation": "again"}); !strings.Contains(o.Text, "SKIPPED") {
		t.Fatalf("dedup: %q", o.Text)
	}
	_, recallEvents, cancel := h.Bus.Subscribe()
	defer cancel()
	if o := h.Step(ctx, Recall, map[string]string{"query": "a place called MODI"}); !strings.Contains(o.Text, "exact") || !strings.Contains(o.Text, "Shibuya") || !strings.Contains(o.Text, "weather clear") {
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
	g := novelty.NewGate(novelty.Thresholds{Familiar: 0.80, Duplicate: 0.92, RevisitMeters: 12})
	tests := []struct {
		name      string
		matches   []novelty.Match
		available bool
		revisit   int
		want      string
		wantVisit int
	}{
		{name: "no prior scenes", available: true, want: novelty.StatusNovel},
		{name: "low similarity", matches: []novelty.Match{{Similarity: 0.79}}, available: true, want: novelty.StatusNovel},
		{name: "threshold similarity", matches: []novelty.Match{{Similarity: 0.80}}, available: true, want: novelty.StatusFamiliar},
		{name: "same panorama remains embedding-novel", matches: []novelty.Match{{Similarity: 0.2}}, available: true, revisit: 1, want: novelty.StatusNovel, wantVisit: 1},
		{name: "memory unavailable", available: false, want: novelty.StatusUnknown},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := g.Assess(tt.matches, tt.available, novelty.Place{}, nil, tt.revisit)
			if got.Status != tt.want {
				t.Fatalf("assessment = %q; want %q", got.Status, tt.want)
			}
			if got.Revisit.TimesBefore != tt.wantVisit {
				t.Fatalf("revisit count = %d; want %d", got.Revisit.TimesBefore, tt.wantVisit)
			}
		})
	}
}

func TestRecurringNameDoesNotSuppressNovelty(t *testing.T) {
	sc := &memory.Scene{ID: 2, Description: "A new scene with an old shop name."}
	n := SceneNotes{
		shared:     []memory.EntityHit{{Entity: "MODI", Match: "exact", SceneID: 1}},
		assessment: novelty.NewGate(novelty.DefaultThresholds()).Assess(nil, true, novelty.Place{}, nil, 0),
	}
	text := sceneText(sc, n)
	if !strings.Contains(text, "SCENE NOVELTY: NOVEL") || !strings.Contains(text, "RECURRING NAME") || strings.Contains(text, "SALIENT") {
		t.Fatalf("recurring name changed novelty assessment: %q", text)
	}
}

func TestSceneText_ProximityUnknown(t *testing.T) {
	sc := &memory.Scene{ID: 1, Description: "a red door"}
	n := SceneNotes{assessment: novelty.Assessment{Status: novelty.StatusNovel, Revisit: novelty.Revisit{ProximityUnknown: true}}}
	text := sceneText(sc, n)
	if !strings.Contains(text, "PLACE REVISIT: proximity check unavailable") {
		t.Fatalf("observation = %q", text)
	}
	if strings.Contains(text, "within") {
		t.Fatalf("a failed proximity check must not look like a distance revisit: %q", text)
	}
}

func TestSystemPromptUsesEngineNoveltyAssessment(t *testing.T) {
	for _, phrase := range []string{"Treat NOVEL as a salience candidate", "A RECURRING NAME is context only", "If memory is UNKNOWN, do not assume the scene is new", "visual embedding"} {
		if !strings.Contains(SystemPrompt, phrase) {
			t.Errorf("system prompt missing %q", phrase)
		}
	}
	if strings.Contains(SystemPrompt, "SALIENT — follow it up") {
		t.Fatal("system prompt still treats repeated names as salient")
	}
	if strings.Contains(SystemPrompt, "place context") {
		t.Fatal("system prompt still includes place context in the scene embedding")
	}
}

func TestLLMDriverReceivesEngineNoveltyAssessment(t *testing.T) {
	h, _ := newHarness(t)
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
	h, _ := newHarness(t)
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
	h, _ := newHarness(t)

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
	tsArr := history.Thoughts
	if len(tsArr) != 1 {
		t.Fatalf("expected one thought in history; got %#v", history.Thoughts)
	}
	if raw, _ := json.Marshal(tsArr[0]); strings.Contains(string(raw), "reasoning") {
		t.Fatalf("reasoning appeared in history thought — legacy column must stay out of API responses: %s", raw)
	}
	if tsArr[0].Thought != "I notice an unusual doorway and want to inspect it." {
		t.Fatalf("stored thought = %q", tsArr[0].Thought)
	}
}

func TestLLMDriverStopsAndReportsVisionFailure(t *testing.T) {
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	a.vision.FailAlways(apimock.Failure{Status: http.StatusPaymentRequired, Body: "insufficient credits"})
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
	if n := a.vision.Calls(apimock.ChatPath); n != 1 {
		t.Fatalf("driver retried permanent vision failure %d times; want 1", n)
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
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	a.vision.FailNext(2, apimock.Failure{Status: http.StatusServiceUnavailable, Body: "temporary upstream failure"})
	obs := h.Step(context.Background(), TakePicture, nil)
	if n := a.vision.Calls(apimock.ChatPath); strings.HasPrefix(obs.Text, "ERROR:") || n != 3 {
		t.Fatalf("picture after transient failures = %q; vision calls = %d", obs.Text, n)
	}
	if h.fatalErr != nil {
		t.Fatalf("transient vision failures stayed fatal: %v", h.fatalErr)
	}
}

func TestPictureStopsAfterTransientRetryLimit(t *testing.T) {
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	a.vision.FailNext(10, apimock.Failure{Status: http.StatusServiceUnavailable, Body: "temporary upstream failure"})
	obs := h.Step(context.Background(), TakePicture, nil)
	if n := a.vision.Calls(apimock.ChatPath); n != maxCaptureAttempts || !strings.HasPrefix(obs.Text, "ERROR: unable to see current scene:") {
		t.Fatalf("picture after retry limit = %q; vision calls = %d", obs.Text, n)
	}
	if h.fatalErr == nil {
		t.Fatal("exhausted vision retries did not stop the run")
	}
}

func TestPictureDoesNotMultiplyHTTPRetryBudget(t *testing.T) {
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	perceiver := h.Vis.(*vision.LLMPerceiver)
	perceiver.C.HTTP.Transport = &retryhttp.Transport{Config: retry.Config{
		MaxRetries: 1, BaseDelay: time.Millisecond, MaxDelay: time.Second,
	}}
	a.vision.FailAlways(apimock.Failure{Status: http.StatusBadGateway, Body: "temporary upstream failure"})
	obs := h.Step(context.Background(), TakePicture, nil)
	if n := a.vision.Calls(apimock.ChatPath); n != 2 || !strings.HasPrefix(obs.Text, "ERROR: unable to see current scene:") {
		t.Fatalf("picture after exhausted transport retries = %q; vision calls = %d, want exactly 2", obs.Text, n)
	}
}

func TestPictureRetriesTransientImageFetch(t *testing.T) {
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	a.google.FailImages(2, http.StatusServiceUnavailable)
	obs := h.Step(context.Background(), TakePicture, nil)
	if n := a.google.Calls(apimock.StaticImage); strings.HasPrefix(obs.Text, "ERROR:") || n != 3 {
		t.Fatalf("picture after transient fetch failures = %q; image calls = %d", obs.Text, n)
	}
	if h.fatalErr != nil {
		t.Fatalf("transient image failures stayed fatal: %v", h.fatalErr)
	}
}

func TestPictureDoesNotRetryCreditErrors(t *testing.T) {
	h, a := newHarness(t)
	h.Step(context.Background(), SearchAddress, map[string]string{"query": "Shibuya"})
	a.vision.FailAlways(apimock.Failure{Status: http.StatusPaymentRequired, Body: "insufficient credits"})
	obs := h.Step(context.Background(), TakePicture, nil)
	if !strings.Contains(obs.Text, "HTTP 402: insufficient credits") {
		t.Fatalf("picture error = %q", obs.Text)
	}
	if n := a.vision.Calls(apimock.ChatPath); n != 1 {
		t.Fatalf("credit failure retried %d times; want 1", n)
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
