// Package apimock stands httptest servers in for the external HTTP APIs the harness
// calls: Google Street View Static + Map Tiles + Geocoding, OpenRouter chat + embeddings,
// and the Open-Meteo / Nominatim context lookups. Tests build the real production clients
// pointed at these servers, so the agent loop, tools and walker run unmodified and only
// the network edge is mocked. Each test declares its own panoramas; nothing is shared.
package apimock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"math"
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/geocode"
	"github.com/kmesiab/weird-earth/internal/streetview"
)

// Key is the API key the mock clients send; the Google mock rejects any other.
const Key = "apimock-key"

// Copyright is the attribution every mock panorama carries.
const Copyright = "© apimock"

// Endpoint names a mocked Google route, for call counting.
type Endpoint string

// Google endpoints.
const (
	Geocode        Endpoint = "geocode"
	StaticMetadata Endpoint = "static-metadata"
	StaticImage    Endpoint = "static-image"
	TilesSession   Endpoint = "tiles-session"
	TilesMetadata  Endpoint = "tiles-metadata"
)

// Google mocks maps.googleapis.com (Static metadata, Static image, Geocoding) and
// tile.googleapis.com (createSession, Street View metadata) over a road graph the test builds.
type Google struct {
	URL string

	mu            sync.Mutex
	nodes         map[string]*streetview.Node
	geocode       *geocode.Result
	tilesDisabled bool
	failNode      map[string]bool
	imageFails    int
	imageStatus   int
	calls         map[Endpoint]int
	onTilesMeta   func(n int)
	jpeg          []byte
}

// NewGoogle starts the server; it is closed when the test ends.
func NewGoogle(t testing.TB) *Google {
	t.Helper()
	g := &Google{nodes: map[string]*streetview.Node{}, failNode: map[string]bool{}, calls: map[Endpoint]int{}, jpeg: tinyJPEG()}
	srv := httptest.NewServer(http.HandlerFunc(g.serve))
	t.Cleanup(srv.Close)
	g.URL = srv.URL
	return g
}

// StreetView is the production client aimed at this server.
func (g *Google) StreetView() *streetview.Client {
	c := streetview.New(Key, &http.Client{})
	c.MapsBaseURL, c.TilesBaseURL = g.URL, g.URL
	return c
}

// Geocoder is the production Google geocoder aimed at this server.
func (g *Google) Geocoder() geocode.Google {
	return geocode.Google{Key: Key, HTTP: &http.Client{}, BaseURL: g.URL}
}

// AddPano places a panorama.
func (g *Google) AddPano(id string, lat, lng float64) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.nodes[id] = &streetview.Node{Pano: streetview.Pano{ID: id, Lat: lat, Lon: lng, Copyright: Copyright, Date: "2024-05"}}
}

// Link joins a and b both ways, with headings computed from their positions.
func (g *Google) Link(a, b string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	na, nb := g.nodes[a], g.nodes[b]
	na.Links = append(na.Links, streetview.Link{PanoID: b, Heading: geo.Bearing(na.Lat, na.Lon, nb.Lat, nb.Lon)})
	nb.Links = append(nb.Links, streetview.Link{PanoID: a, Heading: geo.Bearing(nb.Lat, nb.Lon, na.Lat, na.Lon)})
}

// Road lays prefix0..prefixN from (lat, lng) along heading, linked in order, with the given gaps in metres.
func (g *Google) Road(prefix string, lat, lng, heading float64, gaps ...float64) {
	g.AddPano(prefix+"0", lat, lng)
	for i, gap := range gaps {
		lat, lng = geo.Project(lat, lng, heading, gap)
		g.AddPano(fmt.Sprintf("%s%d", prefix, i+1), lat, lng)
		g.Link(fmt.Sprintf("%s%d", prefix, i), fmt.Sprintf("%s%d", prefix, i+1))
	}
}

// Even returns n equal gaps.
func Even(n int, gap float64) []float64 {
	out := make([]float64, n)
	for i := range out {
		out[i] = gap
	}
	return out
}

// Pano returns a placed panorama (zero value if unknown).
func (g *Google) Pano(id string) streetview.Pano {
	g.mu.Lock()
	defer g.mu.Unlock()
	if n, ok := g.nodes[id]; ok {
		return n.Pano
	}
	return streetview.Pano{}
}

// SetGeocode makes every address geocode to (lat, lng). Unset, geocoding returns ZERO_RESULTS.
func (g *Google) SetGeocode(lat, lng float64, formatted string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.geocode = &geocode.Result{Lat: lat, Lng: lng, Formatted: formatted}
}

// DisableTiles makes createSession return 403, as when the Map Tiles API is not enabled.
func (g *Google) DisableTiles() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.tilesDisabled = true
}

// FailTilesMetadata makes Tiles metadata for id return HTTP 500 (a transient Tiles error).
func (g *Google) FailTilesMetadata(id string) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.failNode[id] = true
}

// FailImages makes the next n Static image requests return status.
func (g *Google) FailImages(n, status int) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.imageFails, g.imageStatus = n, status
}

// OnTilesMetadata runs fn with the 1-based Tiles metadata call count before each reply.
func (g *Google) OnTilesMetadata(fn func(n int)) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.onTilesMeta = fn
}

// Calls reports how many requests reached e.
func (g *Google) Calls(e Endpoint) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return g.calls[e]
}

// Image is the JPEG the Static image endpoint serves.
func (g *Google) Image() []byte { return g.jpeg }

func (g *Google) serve(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	if q.Get("key") != Key {
		writeJSON(w, http.StatusForbidden, map[string]string{"error_message": "The provided API key is invalid.", "status": "REQUEST_DENIED"})
		return
	}
	switch {
	case r.Method == http.MethodGet && r.URL.Path == "/maps/api/geocode/json":
		g.count(Geocode)
		g.mu.Lock()
		res := g.geocode
		g.mu.Unlock()
		if res == nil {
			writeJSON(w, http.StatusOK, map[string]any{"status": "ZERO_RESULTS", "results": []any{}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "OK", "results": []any{map[string]any{
			"formatted_address": res.Formatted,
			"geometry":          map[string]any{"location": map[string]float64{"lat": res.Lat, "lng": res.Lng}}}}})
	case r.Method == http.MethodGet && r.URL.Path == "/maps/api/streetview/metadata":
		g.count(StaticMetadata)
		radius, _ := strconv.Atoi(q.Get("radius"))
		p, ok := g.resolve(q.Get("pano"), q.Get("location"), radius)
		if !ok {
			writeJSON(w, http.StatusOK, map[string]string{"status": "ZERO_RESULTS"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"status": "OK", "pano_id": p.ID, "date": p.Date, "copyright": p.Copyright,
			"location": map[string]float64{"lat": p.Lat, "lng": p.Lon}})
	case r.Method == http.MethodGet && r.URL.Path == "/maps/api/streetview":
		g.count(StaticImage)
		g.mu.Lock()
		_, known := g.nodes[q.Get("pano")]
		fail := g.imageFails > 0
		status := g.imageStatus
		if fail {
			g.imageFails--
		}
		g.mu.Unlock()
		switch {
		case fail:
			http.Error(w, "mock upstream failure", status)
		case !known:
			http.Error(w, "no imagery for pano", http.StatusNotFound)
		default:
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(g.jpeg)
		}
	case r.Method == http.MethodPost && r.URL.Path == "/v1/createSession":
		g.count(TilesSession)
		g.mu.Lock()
		disabled := g.tilesDisabled
		g.mu.Unlock()
		if disabled {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": map[string]any{"code": 403, "message": "Map Tiles API has not been used in this project"}})
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"session": "apimock-session", "expiry": "4102444800", "tileWidth": "512", "imageFormat": "jpeg"})
	case r.Method == http.MethodGet && r.URL.Path == "/v1/streetview/metadata":
		n := g.count(TilesMetadata)
		g.mu.Lock()
		hook := g.onTilesMeta
		g.mu.Unlock()
		if hook != nil {
			hook(n)
		}
		if q.Get("session") != "apimock-session" {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": map[string]any{"code": 401, "message": "invalid session"}})
			return
		}
		g.mu.Lock()
		node, ok := g.nodes[q.Get("panoId")]
		failing := g.failNode[q.Get("panoId")]
		var body map[string]any
		if ok {
			links := make([]map[string]any, len(node.Links))
			for i, l := range node.Links {
				links[i] = map[string]any{"panoId": l.PanoID, "heading": l.Heading, "text": ""}
			}
			body = map[string]any{"panoId": node.ID, "lat": node.Lat, "lng": node.Lon, "date": node.Date, "copyright": node.Copyright, "links": links}
		}
		g.mu.Unlock()
		switch {
		case failing:
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": map[string]any{"code": 500, "message": "backend error"}})
		case !ok:
			writeJSON(w, http.StatusNotFound, map[string]any{"error": map[string]any{"code": 404, "message": "panorama not found"}})
		default:
			writeJSON(w, http.StatusOK, body)
		}
	default:
		http.Error(w, "apimock: unhandled "+r.Method+" "+r.URL.Path, http.StatusNotFound)
	}
}

func (g *Google) count(e Endpoint) int {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.calls[e]++
	return g.calls[e]
}

// resolve mirrors Static metadata: by pano ID, else the nearest panorama to "lat,lng"
// (or to the geocoded address) within radius metres.
func (g *Google) resolve(id, location string, radius int) (streetview.Pano, bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if id != "" {
		n, ok := g.nodes[id]
		if !ok {
			return streetview.Pano{}, false
		}
		return n.Pano, true
	}
	var lat, lng float64
	if _, err := fmt.Sscanf(location, "%f,%f", &lat, &lng); err != nil {
		if g.geocode == nil {
			return streetview.Pano{}, false
		}
		lat, lng = g.geocode.Lat, g.geocode.Lng
	}
	var best streetview.Pano
	bestD := math.Inf(1)
	for _, n := range g.nodes {
		if d := geo.HaversineM(lat, lng, n.Lat, n.Lon); d < bestD || d == bestD && n.ID < best.ID {
			best, bestD = n.Pano, d
		}
	}
	if bestD > float64(radius) {
		return streetview.Pano{}, false
	}
	return best, true
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func tinyJPEG() []byte {
	img := image.NewRGBA(image.Rect(0, 0, 16, 16))
	for y := range 16 {
		for x := range 16 {
			img.Set(x, y, color.RGBA{uint8(x * 16), uint8(y * 16), 128, 255})
		}
	}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, img, nil)
	return b.Bytes()
}
