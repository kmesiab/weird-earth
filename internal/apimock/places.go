package apimock

import (
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/kmesiab/weird-earth/internal/geoctx"
)

// Places mocks the keyless context lookups: Open-Meteo current weather and Nominatim reverse geocoding.
type Places struct {
	URL string

	mu          sync.Mutex
	weatherCode int
	address     map[string]string
}

// NewPlaces starts the server: clear weather (WMO 0) and a Shibuya address by default.
func NewPlaces(t testing.TB) *Places {
	t.Helper()
	p := &Places{address: map[string]string{"neighbourhood": "Shibuya", "city": "Tokyo", "country": "Japan"}}
	srv := httptest.NewServer(http.HandlerFunc(p.serve))
	t.Cleanup(srv.Close)
	p.URL = srv.URL
	return p
}

// Fetcher is the production context fetcher aimed at this server.
func (p *Places) Fetcher() *geoctx.Fetcher {
	f := geoctx.New()
	f.HTTP = &http.Client{}
	f.WeatherBaseURL, f.NominatimBaseURL = p.URL, p.URL
	return f
}

// SetAddress replaces the reverse-geocoded address parts.
func (p *Places) SetAddress(parts map[string]string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.address = parts
}

func (p *Places) serve(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	code, addr := p.weatherCode, p.address
	p.mu.Unlock()
	switch r.URL.Path {
	case "/v1/forecast":
		writeJSON(w, http.StatusOK, map[string]any{"current_weather": map[string]any{"temperature": 12.5, "windspeed": 8, "weathercode": code, "is_day": 1}})
	case "/reverse":
		writeJSON(w, http.StatusOK, map[string]any{"address": addr})
	default:
		http.Error(w, "apimock: unhandled "+r.URL.Path, http.StatusNotFound)
	}
}
