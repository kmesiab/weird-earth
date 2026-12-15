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
