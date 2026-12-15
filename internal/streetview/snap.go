package streetview

import (
	"context"
	"fmt"
	"log"
	"strings"

	"github.com/kmesiab/weird-earth/internal/geo"
)

// Address snaps (the seed and search_address) must land on a panorama the agent can walk
// from. Google returns user-uploaded photospheres even with source=outdoor, and those are
// usually not joined to the road graph. Static metadata always returns the panorama nearest
// the query point, so widening the radius at the same point returns the same photosphere;
// the search instead widens the area by querying points on rings around the address.
const (
	userPanoPrefix = "CAoSF" // Google's ID prefix for user-uploaded (Photo Sphere) panoramas
	snapMaxRadiusM = 300     // farthest ring searched around the address
	snapBearings   = 8       // query points per ring, every 45°
)

// UserPano reports whether id belongs to a user-uploaded photosphere.
func UserPano(id string) bool { return strings.HasPrefix(id, userPanoPrefix) }

// ResolveAddress snaps location (an address or "lat,lng") to a panorama within radiusM,
// like Resolve, but rejects a user photosphere or a panorama with no road links and
// searches outward in rings up to snapMaxRadiusM for the acceptable panorama nearest the
// address. When Tiles link data is unavailable, only the photosphere prefix is checked.
// If nothing acceptable is found, the original snap is returned and the miss is logged.
func (c *Client) ResolveAddress(ctx context.Context, location string, radiusM int) (Pano, error) {
	first, err := c.Resolve(ctx, location, "", radiusM)
	if err != nil {
		return Pano{}, err
	}
	var lat, lng float64
	if _, err := fmt.Sscanf(location, "%f,%f", &lat, &lng); err != nil {
		lat, lng = first.Lat, first.Lon // an address string: centre the rings on the snap
	}
	why := c.unwalkable(ctx, first)
	if why == "" {
		return first, nil
	}
	log.Printf("snap %s at %q rejected: %s; searching up to %d m for a linked panorama", first.ID, location, why, snapMaxRadiusM)
	step := radiusM
	if step <= 0 {
		step = 50
	}
	seen := map[string]bool{first.ID: true}
	for ring := step; ring <= snapMaxRadiusM; ring += step {
		best, bestD := Pano{}, 0.0
		probe := func(p Pano, err error) {
			if err != nil || seen[p.ID] {
				return
			}
			seen[p.ID] = true
			d := geo.HaversineM(lat, lng, p.Lat, p.Lon)
			if d > snapMaxRadiusM || (best.ID != "" && d >= bestD) || c.unwalkable(ctx, p) != "" {
				return
			}
			best, bestD = p, d
		}
		probe(c.Resolve(ctx, location, "", ring)) // wider radius at the address itself
		for i := range snapBearings {
			plat, plng := geo.Project(lat, lng, float64(i)*360/snapBearings, float64(ring))
			probe(c.Resolve(ctx, fmt.Sprintf("%.7f,%.7f", plat, plng), "", step))
		}
		if best.ID != "" {
			log.Printf("snap %q moved from %s to linked panorama %s, %.0f m from the address", location, first.ID, best.ID, bestD)
			return best, nil
		}
	}
	log.Printf("snap %q: no linked panorama within %d m; keeping %s", location, snapMaxRadiusM, first.ID)
	return first, nil
}

// unwalkable returns why p is a bad address snap, or "" when it is acceptable.
func (c *Client) unwalkable(ctx context.Context, p Pano) string {
	if UserPano(p.ID) {
		return "user-uploaded photosphere"
	}
	if links, ok := c.Links(ctx, p.ID); ok && len(links) == 0 {
		return "no road links"
	}
	return ""
}
