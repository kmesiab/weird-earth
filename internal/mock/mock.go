// Package mock is an http.RoundTripper that impersonates the Google Street View
// Static + Tiles endpoints from a local fixture. It exists so the full loop runs
// without a GOOGLE_MAPS_API_KEY. Imagery is CC0 Wikimedia Commons photos of Shibuya.
package mock

import (
	"bytes"
	"encoding/json"
	"fmt"
	"image"
	"image/jpeg"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/kmesiab/weird-earth/internal/geo"
)

type pano struct {
	ID       string
	Lat, Lon float64
	Photo    string
	Links    []string
}

// Shibuya fixture: Scramble Crossing -> Koen-dori (upper); Scramble -> Center-gai.
var panos = []pano{
	{"MOCK_shibuya_scramble", 35.659500, 139.700550, "p0.jpg", []string{"MOCK_koendori_entrance_1", "MOCK_centergai"}},
	{"MOCK_koendori_entrance_1", 35.661050, 139.700400, "p1.jpg", []string{"MOCK_shibuya_scramble", "MOCK_koendori_entrance_2"}},
	{"MOCK_koendori_entrance_2", 35.661350, 139.700250, "p2.jpg", []string{"MOCK_koendori_entrance_1", "MOCK_koendori_upper"}},
	{"MOCK_koendori_upper", 35.661900, 139.699800, "p3.jpg", []string{"MOCK_koendori_entrance_2"}},
	{"MOCK_centergai", 35.660100, 139.698700, "p4.jpg", []string{"MOCK_shibuya_scramble"}},
}

func byID(id string) *pano {
	for i := range panos {
		if panos[i].ID == id {
			return &panos[i]
		}
	}
	return nil
}

// Transport serves fixture responses. PhotoDir holds p0..p4.jpg.
type Transport struct{ PhotoDir string }

func reply(status int, ctype string, body []byte) *http.Response {
	return &http.Response{StatusCode: status, Header: http.Header{"Content-Type": {ctype}},
		Body: io.NopCloser(bytes.NewReader(body)), ContentLength: int64(len(body))}
}

func jsonReply(v any) *http.Response {
	b, _ := json.Marshal(v)
	return reply(200, "application/json", b)
}

func (t *Transport) RoundTrip(r *http.Request) (*http.Response, error) {
	q := r.URL.Query()
	switch {
	case r.URL.Host == "maps.googleapis.com" && r.URL.Path == "/maps/api/geocode/json":
		// Any address geocodes to the seed: Shibuya Scramble Crossing.
		return jsonReply(map[string]any{"status": "OK", "results": []any{map[string]any{
			"formatted_address": "Shibuya Scramble Crossing, 2 Chome-2-1 Dogenzaka, Shibuya City, Tokyo (mock)",
			"geometry":          map[string]any{"location": map[string]float64{"lat": 35.659480, "lng": 139.700530}}}}}), nil
	case r.URL.Host == "maps.googleapis.com" && strings.HasSuffix(r.URL.Path, "/streetview/metadata"):
		p := t.resolve(q.Get("pano"), q.Get("location"), q.Get("radius"))
		if p == nil {
			return jsonReply(map[string]string{"status": "ZERO_RESULTS"}), nil
		}
		return jsonReply(map[string]any{"status": "OK", "pano_id": p.ID, "date": "2021-09",
			"copyright": "© Wikimedia Commons contributors (CC0), mock fixture",
			"location":  map[string]float64{"lat": p.Lat, "lng": p.Lon}}), nil
	case r.URL.Host == "maps.googleapis.com" && strings.HasSuffix(r.URL.Path, "/streetview"):
		p := byID(q.Get("pano"))
		if p == nil {
			return reply(404, "text/plain", []byte("no pano")), nil
		}
		fov, _ := strconv.ParseFloat(q.Get("fov"), 64)
		img, err := t.render(p, fov)
		if err != nil {
			return nil, err
		}
		return reply(200, "image/jpeg", img), nil
	case r.URL.Host == "tile.googleapis.com" && r.URL.Path == "/v1/createSession":
		return jsonReply(map[string]string{"session": "MOCK_SESSION", "expiry": "4102444800", "tileWidth": "512", "imageFormat": "jpeg"}), nil
	case r.URL.Host == "tile.googleapis.com" && r.URL.Path == "/v1/streetview/metadata":
		p := byID(q.Get("panoId"))
		if p == nil {
			return reply(404, "application/json", []byte(`{"error":"not found"}`)), nil
		}
		links := []map[string]any{}
		for _, id := range p.Links {
			n := byID(id)
			links = append(links, map[string]any{"panoId": id, "heading": math.Round(geo.Bearing(p.Lat, p.Lon, n.Lat, n.Lon)*10) / 10, "text": ""})
		}
		return jsonReply(map[string]any{"panoId": p.ID, "lat": p.Lat, "lng": p.Lon, "links": links,
			"copyright": "© Wikimedia Commons contributors (CC0), mock fixture"}), nil
	}
	return reply(404, "text/plain", []byte("mock: unhandled "+r.URL.String())), nil
}

// resolve: pano id, or nearest fixture pano to "lat,lng", or any address -> the seed (Scramble Crossing).
func (t *Transport) resolve(id, loc, radius string) *pano {
	if id != "" {
		return byID(id)
	}
	var lat, lon float64
	if _, err := fmt.Sscanf(loc, "%f,%f", &lat, &lon); err != nil {
		return &panos[0] // geocoding is out of scope for the fixture
	}
	r, _ := strconv.ParseFloat(radius, 64)
	var best *pano
	bestD := math.Inf(1)
	for i := range panos {
		if d := geo.HaversineM(lat, lon, panos[i].Lat, panos[i].Lon); d < bestD {
			best, bestD = &panos[i], d
		}
	}
	if bestD > r {
		return nil
	}
	return best
}

// render crops the photo to a square whose size tracks fov (smaller fov = zoomed in), scaled to 640x640.
func (t *Transport) render(p *pano, fov float64) ([]byte, error) {
	f, err := os.Open(filepath.Join(t.PhotoDir, p.Photo))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	src, err := jpeg.Decode(f)
	if err != nil {
		return nil, err
	}
	b := src.Bounds()
	side := float64(min(b.Dx(), b.Dy())) * math.Min(math.Max(fov, 20), 120) / 120
	cx, cy := b.Min.X+b.Dx()/2, b.Min.Y+b.Dy()/2
	x0, y0 := cx-int(side/2), cy-int(side/2)
	const out = 640
	dst := image.NewRGBA(image.Rect(0, 0, out, out))
	for y := 0; y < out; y++ {
		for x := 0; x < out; x++ {
			dst.Set(x, y, src.At(x0+int(float64(x)*side/out), y0+int(float64(y)*side/out)))
		}
	}
	var buf bytes.Buffer
	err = jpeg.Encode(&buf, dst, &jpeg.Options{Quality: 85})
	return buf.Bytes(), err
}
