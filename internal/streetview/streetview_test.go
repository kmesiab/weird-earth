package streetview

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"sync/atomic"
	"testing"
)

func TestImage_RequestsConfiguredSizeAndParameters(t *testing.T) {
	const key, panoID = "test-key", "pano-123"
	requests := make(chan url.Values, 2)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/maps/api/streetview" {
			t.Errorf("request = %s %s, want GET /maps/api/streetview", r.Method, r.URL.Path)
		}
		requests <- r.URL.Query()
		w.Header().Set("Content-Type", "image/jpeg")
		_, _ = w.Write([]byte("jpeg"))
	}))
	t.Cleanup(server.Close)

	c := New(key, server.Client())
	c.MapsBaseURL = server.URL
	if c.ImageSize != "640x360" {
		t.Fatalf("default ImageSize = %q, want 640x360", c.ImageSize)
	}
	for _, size := range []string{c.ImageSize, "320x180"} {
		if size == "320x180" {
			c.ImageSize = size
		}
		if _, err := c.Image(t.Context(), panoID, 12.3, -4.5, 75); err != nil {
			t.Fatalf("Image(size %q) error = %v", c.ImageSize, err)
		}
		got := <-requests
		want := url.Values{
			"size":              {size},
			"pano":              {panoID},
			"key":               {key},
			"return_error_code": {"true"},
			"heading":           {"12.3"},
			"pitch":             {"-4.5"},
			"fov":               {"75.0"},
		}
		if !reflect.DeepEqual(got, want) {
			t.Errorf("request parameters = %v, want %v", got, want)
		}
	}
}

func TestNode_MapsMetadataAndRecoversAfterTemporaryFailure(t *testing.T) {
	const key = "test+key"
	var sessions, metadata atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		if q.Get("key") != key {
			t.Errorf("key = %q, want %q", q.Get("key"), key)
		}
		switch r.Method + " " + r.URL.Path {
		case "POST /tiles/v1/createSession":
			sessions.Add(1)
			var got map[string]string
			want := map[string]string{"mapType": "streetview", "language": "en-US", "region": "US"}
			if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
				t.Errorf("session request = %v, %v; want %v", got, err, want)
			}
			fmt.Fprint(w, `{"session":"session-token"}`)
		case "GET /tiles/v1/streetview/metadata":
			metadata.Add(1)
			if q.Get("session") != "session-token" {
				t.Errorf("session = %q", q.Get("session"))
			}
			switch q.Get("panoId") {
			case "start":
				fmt.Fprint(w, `{"panoId":"canonical","lat":-33.04,"lng":-71.62,"copyright":"Map credits","date":"2024-03","links":[{"panoId":"next","heading":92.5}]}`)
			case "unavailable":
				w.WriteHeader(http.StatusServiceUnavailable)
			case "malformed":
				fmt.Fprint(w, `{"links":`)
			case "next":
				fmt.Fprint(w, `{"lat":-33.04,"lng":-71.61,"links":[]}`)
			default:
				http.NotFound(w, r)
			}
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	c := New(key, server.Client())
	c.TilesBaseURL = server.URL + "/tiles/"

	got, ok := c.Node(t.Context(), "start")
	want := Node{
		Pano:  Pano{ID: "canonical", Lat: -33.04, Lon: -71.62, Copyright: "Map credits", Date: "2024-03"},
		Links: []Link{{PanoID: "next", Heading: 92.5}},
	}
	if !ok || !reflect.DeepEqual(got, want) {
		t.Fatalf("Node(start) = %+v, %v; want %+v, true", got, ok, want)
	}
	for _, id := range []string{"unavailable", "malformed"} {
		if node, ok := c.Node(t.Context(), id); ok {
			t.Errorf("Node(%q) returned usable metadata: %+v", id, node)
		}
	}
	if node, ok := c.Node(t.Context(), "next"); !ok || node.ID != "next" || len(node.Links) != 0 {
		t.Fatalf("Node(next) = %+v, %v; want requested ID and a known dead end", node, ok)
	}
	if n := sessions.Load(); n != 1 {
		t.Errorf("session requests = %d, want 1", n)
	}
	if n := metadata.Load(); n != 4 {
		t.Errorf("metadata requests = %d, want 4", n)
	}
}

func TestNode_InitiallyDisabledTilesUsesStaticOverride(t *testing.T) {
	var tilesCalls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.Method + " " + r.URL.Path {
		case "POST /tiles/v1/createSession":
			tilesCalls.Add(1)
			w.WriteHeader(http.StatusForbidden)
		case "GET /maps/maps/api/streetview/metadata":
			if got := r.URL.Query().Get("pano"); got != "start" {
				t.Errorf("static pano = %q, want start", got)
			}
			io.WriteString(w, `{"status":"OK","pano_id":"start","location":{"lat":1,"lng":2}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(server.Close)
	c := New("test", server.Client())
	c.TilesBaseURL = server.URL + "/tiles"
	c.MapsBaseURL = server.URL + "/maps/"

	for range 2 {
		if node, ok := c.Node(t.Context(), "start"); ok {
			t.Errorf("Node returned usable metadata despite denied session: %+v", node)
		}
	}
	if n := tilesCalls.Load(); n != 1 {
		t.Errorf("session requests after denial = %d, want 1", n)
	}
	got, err := c.Resolve(t.Context(), "", "start", 50)
	if err != nil || got.ID != "start" || got.Lat != 1 || got.Lon != 2 {
		t.Fatalf("Resolve via Static API after Tiles denial = %+v, %v", got, err)
	}
}
