//go:build live

package walk

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/streetview"
)

// countingTransport counts Map Tiles (tile.googleapis.com) requests and never logs URLs (they carry the key).
type countingTransport struct {
	next  http.RoundTripper
	tiles atomic.Int64
}

func (c *countingTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if r.URL.Host == "tile.googleapis.com" {
		c.tiles.Add(1)
	}
	return c.next.RoundTrip(r)
}

// TestLive_Walk200m walks about 200 m on a real street and prints link spacing and latency.
// Run: GOOGLE_MAPS_API_KEY=... LIVE_LOCATION="lat,lng" LIVE_HEADING=94 go test -tags live -run TestLive -v ./internal/walk/
func TestLive_Walk200m(t *testing.T) {
	key := os.Getenv("GOOGLE_MAPS_API_KEY")
	if key == "" {
		t.Skip("GOOGLE_MAPS_API_KEY not set")
	}
	loc := os.Getenv("LIVE_LOCATION")
	if loc == "" {
		loc = "37.4208,-122.0844"
	}
	var heading float64 = 94
	if h := os.Getenv("LIVE_HEADING"); h != "" {
		fmt.Sscan(h, &heading)
	}
	ct := &countingTransport{next: http.DefaultTransport}
	sv := streetview.New(key, &http.Client{Transport: ct, Timeout: 20 * time.Second})
	ctx := context.Background()
	start, err := sv.Resolve(ctx, loc, "", 50)
	if err != nil {
		t.Fatalf("resolve start: %v", err)
	}
	cfg := DefaultConfig()
	cfg.MaxHops = 22
	t0 := time.Now()
	res, err := New(sv, sv, nil, cfg).Walk(ctx, Request{From: start, Heading: heading, DistanceM: 200, StopAtIntersection: false})
	if err != nil {
		t.Fatal(err)
	}
	el := time.Since(t0)
	var steps []string
	for _, h := range res.Hops {
		steps = append(steps, fmt.Sprintf("%.1f", h.StepM))
	}
	t.Logf("asked 200 m, covered %.1f m in %d hops, stop=%s (%s), passed %d intersections", res.CoveredM, len(res.Hops), res.Stop, res.Detail, res.Passed)
	t.Logf("hop spacing m: %s", strings.Join(steps, " "))
	if n := len(res.Hops); n > 0 {
		t.Logf("tiles calls (incl. createSession): %d; wall %s total, %s per hop; final bearing %.0f° (start heading %.0f°)", ct.tiles.Load(), el.Round(time.Millisecond), (el / time.Duration(n)).Round(time.Millisecond), res.Bearing, heading)
		t.Logf("links at end: %d (known=%v)", len(res.End.Links), res.LinksKnown)
	}

	// Option (b): project the target point and snap with one free Static metadata call.
	lat, lng := geo.Project(start.Lat, start.Lon, heading, 200)
	p, err := sv.Resolve(ctx, fmt.Sprintf("%.7f,%.7f", lat, lng), "", 25)
	if err != nil {
		t.Logf("projection snap: %v", err)
		return
	}
	last := res.End
	t.Logf("projection snap: pano %s is %.1f m from the projected point, %.1f m from the chained end pano, straight-line %.1f m from start (chain path %.1f m)",
		p.ID[:6]+"…", geo.HaversineM(lat, lng, p.Lat, p.Lon), geo.HaversineM(last.Lat, last.Lon, p.Lat, p.Lon), geo.HaversineM(start.Lat, start.Lon, p.Lat, p.Lon), res.CoveredM)
}
