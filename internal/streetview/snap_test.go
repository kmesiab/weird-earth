package streetview_test

import (
	"fmt"
	"testing"

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/streetview"
)

const (
	snapLat, snapLng = 38.7222524, -9.1393366 // Lisbon geocode, where the 50-turn run snapped to a photosphere
	photoID          = "CAoSF0NJSE0wb2dLRUlDQWdJRDRpUEd1dVFF"
)

func ll(lat, lng float64) string { return fmt.Sprintf("%.7f,%.7f", lat, lng) }

// photosphereThenStreet puts the Lisbon photosphere on the address and a linked street
// panorama streetM metres north of it.
func photosphereThenStreet(g *apimock.Google, streetM float64) {
	g.AddPano(photoID, snapLat, snapLng)
	lat, lng := geo.Project(snapLat, snapLng, 0, streetM)
	g.AddPano("street0", lat, lng)
	lat, lng = geo.Project(lat, lng, 0, 10)
	g.AddPano("street1", lat, lng)
	g.Link("street0", "street1")
}

func TestResolveAddress_PhotosphereSnapMovesToLinkedPano(t *testing.T) {
	g := apimock.NewGoogle(t)
	photosphereThenStreet(g, 80)
	c := g.StreetView()

	if p, err := c.Resolve(t.Context(), ll(snapLat, snapLng), "", 50); err != nil || p.ID != photoID {
		t.Fatalf("plain Resolve = %+v, %v; want the photosphere (the bug being fixed)", p, err)
	}
	got, err := c.ResolveAddress(t.Context(), ll(snapLat, snapLng), 50)
	if err != nil || got.ID != "street0" {
		t.Fatalf("ResolveAddress = %+v, %v; want street0", got, err)
	}
}

func TestResolveAddress_LinkedPanoUnchanged(t *testing.T) {
	g := apimock.NewGoogle(t)
	g.Road("s", snapLat, snapLng, 90, apimock.Even(3, 10)...)
	c := g.StreetView()

	plain, err := c.Resolve(t.Context(), ll(snapLat, snapLng), "", 50)
	if err != nil {
		t.Fatal(err)
	}
	got, err := c.ResolveAddress(t.Context(), ll(snapLat, snapLng), 50)
	if err != nil || got != plain || got.ID != "s0" {
		t.Fatalf("ResolveAddress = %+v, %v; want unchanged %+v", got, err, plain)
	}
	if n := g.Calls(apimock.StaticMetadata); n != 2 {
		t.Errorf("static metadata calls = %d, want 2 (no search for an acceptable snap)", n)
	}
}

func TestResolveAddress_LinklessOfficialPanoMovesToLinkedPano(t *testing.T) {
	g := apimock.NewGoogle(t)
	g.AddPano("lonely", snapLat, snapLng) // official ID, but no links
	lat, lng := geo.Project(snapLat, snapLng, 90, 70)
	g.AddPano("street0", lat, lng)
	lat, lng = geo.Project(lat, lng, 90, 10)
	g.AddPano("street1", lat, lng)
	g.Link("street0", "street1")

	got, err := g.StreetView().ResolveAddress(t.Context(), ll(snapLat, snapLng), 50)
	if err != nil || got.ID != "street0" {
		t.Fatalf("ResolveAddress = %+v, %v; want street0", got, err)
	}
}

func TestResolveAddress_TilesUnavailableFallsBackToPrefix(t *testing.T) {
	// Official pano with no links: links cannot be checked, so it is kept.
	g := apimock.NewGoogle(t)
	g.DisableTiles()
	g.AddPano("lonely", snapLat, snapLng)
	lat, lng := geo.Project(snapLat, snapLng, 90, 70)
	g.Road("s", lat, lng, 90, 10)
	if got, err := g.StreetView().ResolveAddress(t.Context(), ll(snapLat, snapLng), 50); err != nil || got.ID != "lonely" {
		t.Fatalf("ResolveAddress without Tiles = %+v, %v; want lonely", got, err)
	}

	// Photosphere: the prefix alone rejects it, and the street panorama is found.
	g2 := apimock.NewGoogle(t)
	g2.DisableTiles()
	photosphereThenStreet(g2, 80)
	if got, err := g2.StreetView().ResolveAddress(t.Context(), ll(snapLat, snapLng), 50); err != nil || got.ID != "street0" {
		t.Fatalf("ResolveAddress without Tiles = %+v, %v; want street0", got, err)
	}
}

func TestResolveAddress_NoLinkedPanoKeepsOriginalSnap(t *testing.T) {
	g := apimock.NewGoogle(t)
	g.AddPano(photoID, snapLat, snapLng)
	lat, lng := geo.Project(snapLat, snapLng, 45, 120)
	g.AddPano(photoID+"x", lat, lng)

	got, err := g.StreetView().ResolveAddress(t.Context(), ll(snapLat, snapLng), 50)
	if err != nil || got.ID != photoID {
		t.Fatalf("ResolveAddress = %+v, %v; want the original snap %s", got, err, photoID)
	}
}

func TestResolveAddress_NoPanoWithinRadiusStillErrors(t *testing.T) {
	g := apimock.NewGoogle(t)
	lat, lng := geo.Project(snapLat, snapLng, 0, 500)
	g.Road("s", lat, lng, 0, 10)
	if got, err := g.StreetView().ResolveAddress(t.Context(), ll(snapLat, snapLng), 50); err == nil {
		t.Fatalf("ResolveAddress = %+v, want error", got)
	}
}

func TestUserPano(t *testing.T) {
	for id, want := range map[string]bool{photoID: true, "xJKi71XFU50WIi9vwpQGlw": false, "": false} {
		if got := streetview.UserPano(id); got != want {
			t.Errorf("UserPano(%q) = %v, want %v", id, got, want)
		}
	}
}
