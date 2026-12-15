package apimock

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/json"
	"io"
	"math"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/kmesiab/weird-earth/internal/llm"
	"github.com/kmesiab/weird-earth/internal/vision"
)

// OpenRouter routes.
const (
	ChatPath       = "/chat/completions"
	EmbeddingsPath = "/embeddings"
)

// Failure is one scripted error reply.
type Failure struct {
	Status     int
	Body       string
	RetryAfter string
}

// OpenRouter mocks the OpenRouter vision (non-streaming chat with an image) and
// embeddings endpoints. Chat replies carry a fixed perception JSON; embeddings are a
// deterministic bag-of-words hash of the input, so identical scene text embeds identically.
type OpenRouter struct {
	URL string

	mu         sync.Mutex
	perception string
	queued     []Failure
	always     *Failure
	dim        int
	calls      map[string]int
}

// NewOpenRouter starts the server with embedding dimension dim; it is closed when the test ends.
func NewOpenRouter(t testing.TB, dim int) *OpenRouter {
	t.Helper()
	o := &OpenRouter{dim: dim, calls: map[string]int{},
		perception: `{"description":"A street scene.","proper_nouns":[],"objects":["street"]}`}
	srv := httptest.NewServer(http.HandlerFunc(o.serve))
	t.Cleanup(srv.Close)
	o.URL = srv.URL
	return o
}

// Client is the production OpenRouter client aimed at this server.
func (o *OpenRouter) Client() *llm.Client {
	c := llm.NewOpenRouter(Key)
	c.BaseURL, c.HTTP = o.URL, &http.Client{}
	return c
}

// Perceiver is the production vision pass aimed at this server.
func (o *OpenRouter) Perceiver() *vision.LLMPerceiver {
	return &vision.LLMPerceiver{C: o.Client(), Model: "apimock/vision"}
}

// Embedder is the production embedder aimed at this server.
func (o *OpenRouter) Embedder() vision.LLMEmbedder {
	return vision.LLMEmbedder{C: o.Client(), Model: "apimock/embed", D: o.dim}
}

// SetPerception sets the JSON the vision model returns.
func (o *OpenRouter) SetPerception(raw string) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.perception = raw
}

// FailNext makes the next n chat requests fail with f.
func (o *OpenRouter) FailNext(n int, f Failure) {
	o.mu.Lock()
	defer o.mu.Unlock()
	for range n {
		o.queued = append(o.queued, f)
	}
}

// FailAlways makes every chat request fail with f.
func (o *OpenRouter) FailAlways(f Failure) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.always = &f
}

// Calls reports how many requests reached path (ChatPath or EmbeddingsPath).
func (o *OpenRouter) Calls(path string) int {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.calls[path]
}

func (o *OpenRouter) serve(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost || r.Header.Get("Authorization") != "Bearer "+Key {
		writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": 401, "message": "No auth credentials found"}})
		return
	}
	o.mu.Lock()
	o.calls[r.URL.Path]++
	o.mu.Unlock()
	switch r.URL.Path {
	case ChatPath:
		o.chat(w, r)
	case EmbeddingsPath:
		var req struct {
			Model string `json:"model"`
			Input string `json:"input"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.Input == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"code": 400, "message": "input required"}})
			return
		}
		vec := hashVector(req.Input, o.dim)
		writeJSON(w, http.StatusOK, map[string]any{"object": "list", "model": req.Model, "data": []any{map[string]any{"object": "embedding", "index": 0, "embedding": vec}}})
	default:
		http.Error(w, "apimock: unhandled "+r.URL.Path, http.StatusNotFound)
	}
}

func (o *OpenRouter) chat(w http.ResponseWriter, r *http.Request) {
	o.mu.Lock()
	var fail *Failure
	switch {
	case len(o.queued) > 0:
		f := o.queued[0]
		o.queued = o.queued[1:]
		fail = &f
	case o.always != nil:
		fail = o.always
	}
	content := o.perception
	o.mu.Unlock()
	if fail != nil {
		if fail.RetryAfter != "" {
			w.Header().Set("Retry-After", fail.RetryAfter)
		}
		http.Error(w, fail.Body, fail.Status)
		return
	}
	body, err := io.ReadAll(r.Body)
	if err != nil || !strings.Contains(string(body), "data:image/jpeg;base64,") {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": map[string]any{"code": 400, "message": "vision request needs a JPEG image part"}})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"choices": []any{map[string]any{"message": map[string]any{"role": "assistant", "content": content}, "finish_reason": "stop"}},
		"usage":   map[string]any{"completion_tokens": 42},
	})
}

// hashVector is the mock embeddings endpoint's deterministic bag-of-words hash:
// each word picks a slot and sign from its SHA-256, and the vector is unit length,
// so identical text embeds identically and texts that share words score closer.
func hashVector(text string, dim int) []float32 {
	v := make([]float32, dim)
	for _, w := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < '0' || r > '9')
	}) {
		s := sha256.Sum256([]byte(w))
		i := binary.BigEndian.Uint32(s[:4]) % uint32(dim)
		if s[4]&1 == 1 {
			v[i]--
		} else {
			v[i]++
		}
	}
	var n float64
	for _, x := range v {
		n += float64(x * x)
	}
	for i := range v {
		if n > 0 {
			v[i] /= float32(math.Sqrt(n))
		}
	}
	return v
}
