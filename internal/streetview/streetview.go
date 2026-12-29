// Package streetview wraps the Street View Static API (images + free metadata)
// and the Map Tiles API Street View metadata (adjacent-panorama links).
package streetview

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/kmesiab/weird-earth/internal/retry"
	"github.com/kmesiab/weird-earth/internal/retryhttp"
)

// Default endpoint roots. Client.MapsBaseURL and Client.TilesBaseURL override them.
const (
	DefaultMapsBaseURL  = "https://maps.googleapis.com"
	DefaultTilesBaseURL = "https://tile.googleapis.com"

	staticImagePath = "/maps/api/streetview"
	staticMetaPath  = "/maps/api/streetview/metadata"
	tilesSession    = "/v1/createSession"
	tilesMetaPath   = "/v1/streetview/metadata"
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

// Client talks to Google. The endpoint roots and HTTP client are injectable so tests
// can point it at an httptest server that mocks the Static and Tiles endpoints.
type Client struct {
	Key          string
	HTTP         *http.Client
	ImageSize    string
	MapsBaseURL  string // Street View Static API root; empty means DefaultMapsBaseURL
	TilesBaseURL string // Map Tiles API root; empty means DefaultTilesBaseURL

	mu            sync.Mutex
	session       string
	sessionExpiry time.Time
	tilesDisabled bool // createSession was denied (Tiles not enabled / no access): stop trying
}

func New(key string, httpClient *http.Client) *Client {
	if httpClient == nil {
		httpClient = &http.Client{Timeout: 20 * time.Second}
	}
	return &Client{Key: key, HTTP: httpClient, ImageSize: "640x360", MapsBaseURL: DefaultMapsBaseURL, TilesBaseURL: DefaultTilesBaseURL}
}

func (c *Client) mapsURL(path string) string {
	if c.MapsBaseURL == "" {
		return DefaultMapsBaseURL + path
	}
	return strings.TrimSuffix(c.MapsBaseURL, "/") + path
}

func (c *Client) tilesURL(path string) string {
	if c.TilesBaseURL == "" {
		return DefaultTilesBaseURL + path
	}
	return strings.TrimSuffix(c.TilesBaseURL, "/") + path
}

// reply is a fully-read HTTP response.
type reply struct {
	status         int
	ctype          string
	body           []byte
	retryAfter     string
	retryExhausted bool
}

type HTTPError struct {
	StatusCode       int
	Body             string
	RetryAfterHeader string
	RetryExhausted   bool
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("static image HTTP %d: %.200s", e.StatusCode, e.Body)
}

func (e *HTTPError) Retryable() bool {
	return !e.RetryExhausted && (e.StatusCode == http.StatusRequestTimeout || e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500 && e.StatusCode <= 599)
}

func (e *HTTPError) RetryAfter() string { return e.RetryAfterHeader }

func (c *Client) get(ctx context.Context, base string, q url.Values) (reply, error) {
	u, err := url.Parse(base + "?" + q.Encode())
	if err != nil {
		return reply{}, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return reply{}, c.redactKey(err)
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return reply{}, c.redactKey(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		// Preserve exhaustion marker even if body read fails
		if retryhttp.Exhausted(resp) {
			// Create a non-retryable error that preserves the exhaustion
			return reply{}, &retry.ExhaustedError{Err: c.redactKey(err)}
		}
		return reply{}, c.redactKey(err)
	}
	return reply{resp.StatusCode, resp.Header.Get("Content-Type"), body, resp.Header.Get("Retry-After"), retryhttp.Exhausted(resp)}, nil
}

// redactedError hides the API key in an error message while keeping the cause
// available to errors.Is and errors.As.
type redactedError struct {
	msg string
	err error
}

func (e *redactedError) Error() string { return e.msg }
func (e *redactedError) Unwrap() error { return e.err }

// redactKey removes the API key from err's message. Transport errors from
// net/http are *url.Error values that quote the full request URL, key included.
func (c *Client) redactKey(err error) error {
	if err == nil || c.Key == "" {
		return err
	}
	msg := err.Error()
	red := strings.ReplaceAll(msg, c.Key, "REDACTED")
	red = strings.ReplaceAll(red, url.QueryEscape(c.Key), "REDACTED")
	if red == msg {
		return err
	}
	return &redactedError{msg: red, err: err}
}

// Resolve maps an address, "lat,lng", or pano ID to a panorama via the free metadata endpoint.
func (c *Client) Resolve(ctx context.Context, location, panoID string, radiusM int) (Pano, error) {
	q := url.Values{"key": {c.Key}, "source": {"outdoor"}, "radius": {fmt.Sprint(radiusM)}}
	if panoID != "" {
		q.Set("pano", panoID)
	} else {
		q.Set("location", location)
	}
	r, err := c.get(ctx, c.mapsURL(staticMetaPath), q)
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
	r, err := c.get(ctx, c.mapsURL(staticImagePath), q)
	if err != nil {
		return nil, err
	}
	if r.status != http.StatusOK || !strings.HasPrefix(r.ctype, "image/") {
		return nil, &HTTPError{StatusCode: r.status, Body: string(r.body), RetryAfterHeader: r.retryAfter, RetryExhausted: r.retryExhausted}
	}
	return r.body, nil
}

// tilesSessionRequest is the Map Tiles createSession body.
type tilesSessionRequest struct {
	MapType  string `json:"mapType"`
	Language string `json:"language"`
	Region   string `json:"region"`
}

func (c *Client) tilesSessionToken(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.session != "" && time.Until(c.sessionExpiry) > time.Minute {
		return c.session, nil
	}
	body, _ := json.Marshal(tilesSessionRequest{MapType: "streetview", Language: "en-US", Region: "US"})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.tilesURL(tilesSession)+"?key="+url.QueryEscape(c.Key), bytes.NewReader(body))
	if err != nil {
		return "", c.redactKey(err)
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return "", c.redactKey(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		err := fmt.Errorf("createSession HTTP %d: %.200s", resp.StatusCode, b)
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			err = fmt.Errorf("%w: %w", errTilesDenied, err)
		}
		return "", err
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

// errTilesDenied marks a createSession refusal (HTTP 401/403): the key cannot use
// the Map Tiles API, so retrying on later steps would only spend requests.
var errTilesDenied = errors.New("map tiles access denied")

// Node is a panorama together with its outgoing road links: one Tiles metadata call
// yields position, attribution and neighbours, so a multi-hop walk needs one call per hop.
type Node struct {
	Pano
	Links []Link
}

// Node fetches position, copyright and links for panoID from the Tiles metadata endpoint.
// ok=false means Tiles is unavailable (not enabled, transient failure, or unknown pano).
// Only a denied session (Tiles not enabled for the key) switches Tiles off for the
// client's lifetime; any other failure falls back for this step only.
func (c *Client) Node(ctx context.Context, panoID string) (n Node, ok bool) {
	if c.tilesDisabled {
		return Node{}, false
	}
	tok, err := c.tilesSessionToken(ctx)
	if errors.Is(err, errTilesDenied) {
		c.tilesDisabled = true
		return Node{}, false
	}
	if err != nil {
		return Node{}, false
	}
	r, err := c.get(ctx, c.tilesURL(tilesMetaPath), url.Values{"session": {tok}, "key": {c.Key}, "panoId": {panoID}})
	if err != nil || r.status != http.StatusOK {
		return Node{}, false
	}
	var m struct {
		PanoID    string  `json:"panoId"`
		Lat       float64 `json:"lat"`
		Lng       float64 `json:"lng"`
		Copyright string  `json:"copyright"`
		Date      string  `json:"date"`
		Links     []Link  `json:"links"`
	}
	if json.Unmarshal(r.body, &m) != nil {
		return Node{}, false
	}
	id := m.PanoID
	if id == "" {
		id = panoID
	}
	return Node{Pano: Pano{ID: id, Lat: m.Lat, Lon: m.Lng, Copyright: m.Copyright, Date: m.Date}, Links: m.Links}, true
}

// Links returns adjacent panoramas from the Tiles API. ok=false means Tiles is unavailable.
func (c *Client) Links(ctx context.Context, panoID string) (links []Link, ok bool) {
	n, ok := c.Node(ctx, panoID)
	return n.Links, ok
}
