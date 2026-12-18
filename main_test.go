package main

import (
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

type startupTransport func(*http.Request) (*http.Response, error)

func (f startupTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	return f(req)
}

func TestRunStopsWhenSeedHasNoPanorama(t *testing.T) {
	t.Setenv("GOOGLE_MAPS_API_KEY", "test")
	t.Setenv("OPENROUTER_API_KEY", "test")
	t.Setenv("WEIRD_TURNS", "1")

	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = startupTransport(func(req *http.Request) (*http.Response, error) {
		var body string
		switch req.URL.Host + req.URL.Path {
		case "maps.googleapis.com/maps/api/geocode/json":
			body = `{"status":"OK","results":[{"formatted_address":"Petra, Jordan","geometry":{"location":{"lat":30.3285,"lng":35.4444}}}]}`
		case "maps.googleapis.com/maps/api/streetview/metadata":
			body = `{"status":"ZERO_RESULTS"}`
		default:
			t.Fatalf("unexpected request to %s%s", req.URL.Host, req.URL.Path)
		}
		return &http.Response{StatusCode: http.StatusOK, Body: io.NopCloser(strings.NewReader(body))}, nil
	})

	dir := t.TempDir()
	err := run(t.Context(), []string{"-seed", "Petra, Jordan", "-http", "", "-data", dir, "-db", filepath.Join(dir, "memory.db")})
	if err == nil || !strings.Contains(err.Error(), `cannot start at "Petra, Jordan"`) || !strings.Contains(err.Error(), "ZERO_RESULTS") {
		t.Fatalf("expected starting panorama error, got %v", err)
	}
}

func TestResolveTier(t *testing.T) {
	// Unset tier preserves the flag defaults exactly (back-compat).
	d, v, err := resolveTier("", "d0", "v0", false, false)
	if err != nil || d != "d0" || v != "v0" {
		t.Fatalf("unset tier = %q, %q, %v", d, v, err)
	}
	for name, want := range map[string][2]string{
		"free":  {"nvidia/nemotron-3.5-super-vl:free", "nvidia/nemotron-3.5-super-vl:free"},
		"cheap": {"deepseek/deepseek-v4.1-flash-1214", "qwen/qwen3.8-flash"},
		"mid":   {"openai/gpt-6.1-terra", "qwen/qwen4-max"},
		"TOP":   {"anthropic/claude-opus-5", "anthropic/claude-opus-5"},
	} {
		if d, v, err = resolveTier(name, "d0", "v0", false, false); err != nil || d != want[0] || v != want[1] {
			t.Errorf("tier %s = %q, %q, %v; want %q, %q", name, d, v, err, want[0], want[1])
		}
	}
	// Explicit flags win over the tier.
	if d, v, err = resolveTier("top", "mine", "v0", true, false); err != nil || d != "mine" || v != "anthropic/claude-opus-5" {
		t.Fatalf("explicit driver = %q, %q, %v", d, v, err)
	}
	if _, _, err = resolveTier("bogus", "d0", "v0", false, false); err == nil || !strings.Contains(err.Error(), "free, cheap, mid, or top") {
		t.Fatalf("bogus tier err = %v", err)
	}
	if err := run(t.Context(), []string{"-model-tier", "bogus", "-http", ""}); err == nil || !strings.Contains(err.Error(), "unknown model tier") {
		t.Fatalf("run bogus tier err = %v", err)
	}
}

func TestRunRequiresOpenRouterBeforeCreatingMemory(t *testing.T) {
	t.Setenv("GOOGLE_MAPS_API_KEY", "test")
	t.Setenv("OPENROUTER_API_KEY", "")

	original := http.DefaultTransport
	t.Cleanup(func() { http.DefaultTransport = original })
	http.DefaultTransport = startupTransport(func(req *http.Request) (*http.Response, error) {
		t.Fatalf("unexpected request to %s%s", req.URL.Host, req.URL.Path)
		return nil, nil
	})

	dir := t.TempDir()
	dbPath := filepath.Join(dir, "memory.db")
	err := run(t.Context(), []string{"-seed", "Petra, Jordan", "-http", "", "-data", dir, "-db", dbPath})
	if err == nil || !strings.Contains(err.Error(), "OPENROUTER_API_KEY is required") {
		t.Fatalf("run error = %v, want missing OpenRouter key error", err)
	}
	if _, err := os.Stat(dbPath); !os.IsNotExist(err) {
		t.Fatalf("memory DB should not be created without an OpenRouter key; stat error = %v", err)
	}
}
