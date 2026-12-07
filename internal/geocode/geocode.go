// Package geocode turns an address/place name into lat/lng: Google Geocoding API when a
// key is configured, OpenStreetMap Nominatim (keyless) as the fallback.
package geocode

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

type Result struct {
	Lat, Lng  float64
	Formatted string
	Source    string
}

type Google struct {
	Key  string
	HTTP *http.Client
}

func (g Google) Geocode(ctx context.Context, q string) (Result, error) {
	u := "https://maps.googleapis.com/maps/api/geocode/json?" + url.Values{"address": {q}, "key": {g.Key}}.Encode()
	var r struct {
		Status  string `json:"status"`
		Results []struct {
			Formatted string `json:"formatted_address"`
			Geometry  struct {
				Location struct{ Lat, Lng float64 } `json:"location"`
			} `json:"geometry"`
		} `json:"results"`
	}
	if err := getJSON(ctx, g.HTTP, u, "", &r); err != nil {
		return Result{}, err
	}
	if r.Status != "OK" || len(r.Results) == 0 {
		return Result{}, fmt.Errorf("geocoding status %s", r.Status)
	}
	x := r.Results[0]
	return Result{x.Geometry.Location.Lat, x.Geometry.Location.Lng, x.Formatted, "google-geocoding"}, nil
}

type Nominatim struct {
	UserAgent string
	HTTP      *http.Client
}

func (n Nominatim) Geocode(ctx context.Context, q string) (Result, error) {
	u := "https://nominatim.openstreetmap.org/search?" + url.Values{"q": {q}, "format": {"jsonv2"}, "limit": {"1"}}.Encode()
	var r []struct {
		Lat, Lon    string
		DisplayName string `json:"display_name"`
	}
	if err := getJSON(ctx, n.HTTP, u, n.UserAgent, &r); err != nil {
		return Result{}, err
	}
	if len(r) == 0 {
		return Result{}, fmt.Errorf("nominatim: no result for %q", q)
	}
	lat, err1 := strconv.ParseFloat(r[0].Lat, 64)
	lng, err2 := strconv.ParseFloat(r[0].Lon, 64)
	if err1 != nil || err2 != nil {
		return Result{}, fmt.Errorf("nominatim: bad coordinates %q,%q", r[0].Lat, r[0].Lon)
	}
	return Result{Lat: lat, Lng: lng, Formatted: r[0].DisplayName, Source: "nominatim"}, nil
}

// Fallback tries each geocoder in order.
type Fallback []interface {
	Geocode(context.Context, string) (Result, error)
}

func (f Fallback) Geocode(ctx context.Context, q string) (Result, error) {
	var last error
	for _, g := range f {
		r, err := g.Geocode(ctx, q)
		if err == nil {
			return r, nil
		}
		last = err
	}
	return Result{}, last
}

func getJSON(ctx context.Context, c *http.Client, u, ua string, out any) error {
	if c == nil {
		c = &http.Client{Timeout: 15 * time.Second}
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return err
	}
	if ua != "" {
		req.Header.Set("User-Agent", ua)
	}
	resp, err := c.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%s: HTTP %d", req.URL.Host, resp.StatusCode)
	}
	return json.NewDecoder(resp.Body).Decode(out)
}
