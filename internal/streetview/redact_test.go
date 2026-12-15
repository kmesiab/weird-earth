package streetview_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"github.com/kmesiab/weird-earth/internal/streetview"
)

// TestClient_TransportErrorsHideAPIKey points the client at a closed httptest
// server so every request fails in transport, then checks that no error text
// carries the key while the *url.Error cause stays unwrappable.
func TestClient_TransportErrorsHideAPIKey(t *testing.T) {
	const key = "SECRETKEY123"
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	base := srv.URL
	srv.Close()
	c := streetview.New(key, &http.Client{})
	c.MapsBaseURL, c.TilesBaseURL = base, base
	ctx := context.Background()

	_, resolveErr := c.Resolve(ctx, "1,2", "", 50)
	_, imageErr := c.Image(ctx, "p1", 0, 0, 90)
	_, tilesOK := c.Node(ctx, "p1")
	if tilesOK {
		t.Fatal("Node succeeded against a closed server")
	}
	for name, err := range map[string]error{"Resolve": resolveErr, "Image": imageErr} {
		if err == nil {
			t.Fatalf("%s succeeded against a closed server", name)
		}
		if strings.Contains(err.Error(), key) {
			t.Errorf("%s error leaks the API key: %v", name, err)
		}
		var ue *url.Error
		if !errors.As(err, &ue) {
			t.Errorf("%s error no longer unwraps to *url.Error: %v", name, err)
		}
	}
}

func TestClient_CanceledTransportErrorStillIsContextCanceled(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	defer srv.Close()
	c := streetview.New("SECRETKEY123", &http.Client{})
	c.MapsBaseURL = srv.URL
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_, err := c.Resolve(ctx, "1,2", "", 50)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("err = %v, want context.Canceled", err)
	}
}
