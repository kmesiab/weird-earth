// Package geoctx fetches the non-visual context of a scene: current weather
// (Open-Meteo, keyless) and region/road name (OpenStreetMap Nominatim reverse geocode, keyless).
package geoctx

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kmesiab/weird-earth/internal/httpjson"
)

// Default endpoint roots. Fetcher.WeatherBaseURL and Fetcher.NominatimBaseURL override them.
const (
	DefaultWeatherBaseURL   = "https://api.open-meteo.com"
	DefaultNominatimBaseURL = "https://nominatim.openstreetmap.org"
)

type Fetcher struct {
	HTTP             *http.Client
	UserAgent        string
	WeatherBaseURL   string // empty means DefaultWeatherBaseURL
	NominatimBaseURL string // empty means DefaultNominatimBaseURL

	mu        sync.Mutex
	cache     map[string]string
	lastNomin time.Time
}

func New() *Fetcher {
	return &Fetcher{HTTP: &http.Client{Timeout: 15 * time.Second}, UserAgent: "weird-earth-harness/0.1 (github.com/kmesiab)", cache: map[string]string{},
		WeatherBaseURL: DefaultWeatherBaseURL, NominatimBaseURL: DefaultNominatimBaseURL}
}

func (f *Fetcher) cached(key string, fn func() (string, error)) string {
	f.mu.Lock()
	if v, ok := f.cache[key]; ok {
		f.mu.Unlock()
		return v
	}
	f.mu.Unlock()
	v, err := fn()
	if err != nil {
		return "unknown (" + err.Error() + ")"
	}
	f.mu.Lock()
	f.cache[key] = v
	f.mu.Unlock()
	return v
}

var wmo = map[int]string{0: "clear", 1: "mainly clear", 2: "partly cloudy", 3: "overcast", 45: "fog", 48: "rime fog",
	51: "light drizzle", 53: "drizzle", 55: "heavy drizzle", 61: "light rain", 63: "rain", 65: "heavy rain",
	71: "light snow", 73: "snow", 75: "heavy snow", 80: "rain showers", 81: "rain showers", 82: "violent showers",
	95: "thunderstorm", 96: "thunderstorm w/ hail", 99: "thunderstorm w/ hail"}

// Weather returns e.g. "overcast, 8.1°C, wind 12 km/h, night". Cached per ~1 km cell.
func (f *Fetcher) Weather(ctx context.Context, lat, lon float64) string {
	return f.cached(fmt.Sprintf("w:%.2f,%.2f", lat, lon), func() (string, error) {
		var r struct {
			Current struct {
				Temperature float64 `json:"temperature"`
				Windspeed   float64 `json:"windspeed"`
				Weathercode int     `json:"weathercode"`
				IsDay       int     `json:"is_day"`
			} `json:"current_weather"`
		}
		u := fmt.Sprintf("%s/v1/forecast?latitude=%.4f&longitude=%.4f&current_weather=true", httpjson.Root(f.WeatherBaseURL, DefaultWeatherBaseURL), lat, lon)
		if err := httpjson.Get(ctx, f.HTTP, u, f.UserAgent, &r); err != nil {
			return "", err
		}
		cond, ok := wmo[r.Current.Weathercode]
		if !ok {
			cond = fmt.Sprintf("wmo-%d", r.Current.Weathercode)
		}
		day := "night"
		if r.Current.IsDay == 1 {
			day = "day"
		}
		return fmt.Sprintf("%s, %.1f°C, wind %.0f km/h, %s (live now, not at capture time)", cond, r.Current.Temperature, r.Current.Windspeed, day), nil
	})
}

// Region returns "road, neighbourhood, city, country". Cached per ~100 m cell; Nominatim asks for <=1 req/s.
func (f *Fetcher) Region(ctx context.Context, lat, lon float64) string {
	return f.cached(fmt.Sprintf("r:%.3f,%.3f", lat, lon), func() (string, error) {
		f.mu.Lock()
		if wait := time.Second - time.Since(f.lastNomin); wait > 0 {
			time.Sleep(wait)
		}
		f.lastNomin = time.Now()
		f.mu.Unlock()
		var r struct {
			Address map[string]string `json:"address"`
		}
		q := url.Values{"lat": {fmt.Sprintf("%.6f", lat)}, "lon": {fmt.Sprintf("%.6f", lon)}, "format": {"jsonv2"}, "zoom": {"17"}, "accept-language": {"en"}}
		if err := httpjson.Get(ctx, f.HTTP, httpjson.Root(f.NominatimBaseURL, DefaultNominatimBaseURL)+"/reverse?"+q.Encode(), f.UserAgent, &r); err != nil {
			return "", err
		}
		var parts []string
		for _, k := range []string{"road", "neighbourhood", "quarter", "suburb", "city_district", "city", "state", "country"} {
			if v := r.Address[k]; v != "" {
				parts = append(parts, v)
			}
		}
		return strings.Join(parts, ", "), nil
	})
}
