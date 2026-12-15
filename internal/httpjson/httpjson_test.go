package httpjson

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestGet(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/bad" {
			http.Error(w, "no", http.StatusInternalServerError)
			return
		}
		w.Write([]byte(`{"ua":"` + r.UserAgent() + `"}`))
	}))
	defer srv.Close()

	var out struct{ UA string }
	if err := Get(context.Background(), srv.Client(), srv.URL+"/ok", "we-test", &out); err != nil || out.UA != "we-test" {
		t.Fatalf("Get = %+v, %v", out, err)
	}
	err := Get(context.Background(), nil, srv.URL+"/bad", "", &out)
	if err == nil || !strings.Contains(err.Error(), "HTTP 500") {
		t.Fatalf("want HTTP 500 error, got %v", err)
	}
}
