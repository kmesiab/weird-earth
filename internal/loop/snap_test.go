package loop

import (
	"context"
	"testing"

	"github.com/kmesiab/weird-earth/internal/geo"
)

// TestSearchAddress_SkipsPhotosphere checks the seed/search_address path lands on a linked
// street panorama when the nearest panorama is a user photosphere.
func TestSearchAddress_SkipsPhotosphere(t *testing.T) {
	h, a := newBareHarness(t)
	a.google.SetGeocode(seedLat, seedLng, "Rossio, Lisbon (apimock)")
	a.google.AddPano("CAoSF0NJSE0wb2dLRUlDQWdJRDRpUEd1dVFF", seedLat, seedLng)
	lat, lng := geo.Project(seedLat, seedLng, 0, 80)
	a.google.AddPano("street0", lat, lng)
	lat, lng = geo.Project(lat, lng, 0, 10)
	a.google.AddPano("street1", lat, lng)
	a.google.Link("street0", "street1")

	o := h.Step(context.Background(), SearchAddress, map[string]string{"query": "Lisbon, Portugal"})
	if h.Cam.Pano != "street0" {
		t.Fatalf("search_address landed on %s, want street0: %q", h.Cam.Pano, o.Text)
	}
}
