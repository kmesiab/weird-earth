// Package geocode turns an address/place name into lat/lng: Google Geocoding API when a
// key is configured, OpenStreetMap Nominatim (keyless) as the fallback.
package geocode

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"github.com/kmesiab/weird-earth/internal/httpjson"
)

type Result struct {
	Lat, Lng  float64
	Formatted string
	Source    string
}

// Default endpoint roots. Google.BaseURL and Nominatim.BaseURL override them.
const (
	DefaultGoogleBaseURL    = "https://maps.googleapis.com"
	DefaultNominatimBaseURL = "https://nominatim.openstreetmap.org"
)

type Google struct {
	Key     string
	HTTP    *http.Client
	BaseURL string // empty means DefaultGoogleBaseURL
}

func (g Google) Geocode(ctx context.Context, q string) (Result, error) {
	u := httpjson.Root(g.BaseURL, DefaultGoogleBaseURL) + "/maps/api/geocode/json?" + url.Values{"address": {q}, "key": {g.Key}}.Encode()
	var r struct {
		Status  string `json:"status"`
		Results []struct {
			Formatted string `json:"formatted_address"`
			Geometry  struct {
				Location struct{ Lat, Lng float64 } `json:"location"`
			} `json:"geometry"`
		} `json:"results"`
	}
	if err := httpjson.Get(ctx, g.HTTP, u, "", &r); err != nil {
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
	BaseURL   string // empty means DefaultNominatimBaseURL
}

func (n Nominatim) Geocode(ctx context.Context, q string) (Result, error) {
	u := httpjson.Root(n.BaseURL, DefaultNominatimBaseURL) + "/search?" + url.Values{"q": {q}, "format": {"jsonv2"}, "limit": {"1"}}.Encode()
	var r []struct {
		Lat, Lon    string
		DisplayName string `json:"display_name"`
	}
	if err := httpjson.Get(ctx, n.HTTP, u, n.UserAgent, &r); err != nil {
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
