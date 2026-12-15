// Package httpjson is the one place that issues a GET and decodes a JSON reply.
package httpjson

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"strings"
	"time"
)

// Get fetches u with c (a 15s-timeout client when nil), sets User-Agent when ua is
// non-empty, and decodes a 200 JSON body into out.
func Get(ctx context.Context, c *http.Client, u, ua string, out any) error {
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

// Root returns base without a trailing slash, or def when base is empty. Endpoint
// roots are overridable so tests can point clients at an httptest server.
func Root(base, def string) string {
	if base == "" {
		return def
	}
	return strings.TrimSuffix(base, "/")
}
