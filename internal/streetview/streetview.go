// Package streetview wraps the Street View Static API (images + free metadata)
// and the Map Tiles API Street View metadata (adjacent-panorama links).
package streetview

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"
)

const (
	staticImageURL = "https://maps.googleapis.com/maps/api/streetview"
	staticMetaURL  = "https://maps.googleapis.com/maps/api/streetview/metadata"
	tilesSession   = "https://tile.googleapis.com/v1/createSession"
	tilesMetaURL   = "https://tile.googleapis.com/v1/streetview/metadata"
)

// Pano is one Street View panorama.
type Pano struct {
	ID        string
	Lat, Lon  float64
	Copyright string
	Date      string
}

// Link is an adjacent panorama reachable along the road graph.
type Link struct {
	PanoID  string  `json:"panoId"`
	Heading float64 `json:"heading"`
}

// Client talks to Google. HTTP is injectable so a fixture RoundTripper can stand in for Google.
type Client struct {
	Key       string
	HTTP      *http.Client
	ImageSize string

	mu            sync.Mutex
	session       string
	sessionExpiry time.Time
	tilesDisabled bool // Tiles never worked (not enabled / no access): stop trying
	tilesWorked   bool
}

func New(key string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{Key: key, HTTP: httpClient, ImageSize: "640x640"}
}

// reply is a fully-read HTTP response.
type reply struct {
	status     int
	ctype      string
	body       []byte
	retryAfter string
}

type HTTPError struct {
	StatusCode       int
	Body             string
	RetryAfterHeader string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("static image HTTP %d: %.200s", e.StatusCode, e.Body)
}

func (e *HTTPError) Retryable() bool {
	return e.StatusCode == http.StatusRequestTimeout || e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500 && e.StatusCode <= 599
}

func (e *HTTPError) RetryAfter() string { return e.RetryAfterHeader }

func (c *Client) get(ctx context.Context, base string, q url.Values) (reply, error) {
	u, err := url.Parse(base + "?" + q.Encode())
	if err != nil {
		return reply{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return reply{}, err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return reply{}, err
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	return reply{resp.StatusCode, resp.Header.Get("Content-Type"), body, resp.Header.Get("Retry-After")}, err
}

// Resolve maps an address, "lat,lng", or pano ID to a panorama via the free metadata endpoint.
func (c *Client) Resolve(ctx context.Context, location, panoID string, radiusM int) (Pano, error) {
	q := url.Values{"key": {c.Key}, "source": {"outdoor"}, "radius": {fmt.Sprint(radiusM)}}
	if panoID != "" {
		q.Set("pano", panoID)
	} else {
		q.Set("location", location)
	}
	r, err := c.get(ctx, staticMetaURL, q)
	if err != nil {
		return Pano{}, err
	}
	body := r.body
	var m struct {
		Status    string                     `json:"status"`
		ErrorMsg  string                     `json:"error_message"`
		PanoID    string                     `json:"pano_id"`
		Copyright string                     `json:"copyright"`
		Date      string                     `json:"date"`
		Location  struct{ Lat, Lng float64 } `json:"location"`
	}
	if err := json.Unmarshal(body, &m); err != nil {
		return Pano{}, fmt.Errorf("metadata: %w", err)
	}
	if m.Status != "OK" {
		return Pano{}, fmt.Errorf("metadata status %s %s", m.Status, m.ErrorMsg)
	}
	return Pano{ID: m.PanoID, Lat: m.Location.Lat, Lon: m.Location.Lng, Copyright: m.Copyright, Date: m.Date}, nil
}

// Image fetches the Static API JPEG for a camera pose.
func (c *Client) Image(ctx context.Context, panoID string, heading, pitch, fov float64) ([]byte, error) {
	q := url.Values{
		"size": {c.ImageSize}, "pano": {panoID}, "key": {c.Key}, "return_error_code": {"true"},
		"heading": {fmt.Sprintf("%.1f", heading)}, "pitch": {fmt.Sprintf("%.1f", pitch)}, "fov": {fmt.Sprintf("%.1f", fov)},
	}
	r, err := c.get(ctx, staticImageURL, q)
	if err != nil {
		return nil, err
	}
	if r.status != http.StatusOK || !strings.HasPrefix(r.ctype, "image/") {
		return nil, &HTTPError{StatusCode: r.status, Body: string(r.body), RetryAfterHeader: r.retryAfter}
	}
	return r.body, nil
}

func (c *Client) tilesSessionToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != "" && time.Until(c.sessionExpiry) > time.Minute {
		return c.session, nil
	}
	body, _ := json.Marshal(map[string]string{"mapType": "streetview", "language": "en-US", "region": "US"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, tilesSession+"?key="+url.QueryEscape(c.Key), bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return "", fmt.Errorf("createSession HTTP %d: %.200s", resp.StatusCode, b)
	}
	var s struct {
		Session string `json:"session"`
		Expiry  string `json:"expiry"` // unix seconds as a string
	}
	if err := json.NewDecoder(resp.Body).Decode(&s); err != nil {
		return "", err
	}
	c.session, c.sessionExpiry = s.Session, time.Now().Add(time.Hour)
	var sec int64
	if _, err := fmt.Sscan(s.Expiry, &sec); err == nil && sec > 0 {
		c.sessionExpiry = time.Unix(sec, 0)
	}
	return c.session, nil
}

// Links returns adjacent panoramas from the Tiles API. ok=false means Tiles is unavailable.
func (c *Client) Links(ctx context.Context, panoID string) (links []Link, ok bool) {
	if c.tilesDisabled {
		return nil, false
	}
	tok, err := c.tilesSessionToken(ctx)
	if err == nil {
		var r reply
		r, err = c.get(ctx, tilesMetaURL, url.Values{"session": {tok}, "key": {c.Key}, "panoId": {panoID}})
		if err == nil && r.status == http.StatusOK {
			var m struct {
				Links []Link `json:"links"`
			}
			if json.Unmarshal(r.body, &m) == nil {
				c.tilesWorked = true
				return m.Links, true
			}
		}
	}
	if c.tilesWorked {
		return nil, false // transient failure: fall back for this step only
	}
	c.tilesDisabled = true
	return nil, false
}
