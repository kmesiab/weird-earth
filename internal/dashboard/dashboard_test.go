package dashboard

import (
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"testing"

	"github.com/kmesiab/weird-earth/internal/apimock"
	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/memory"
)

func TestAnchorImageServedFromDatabase(t *testing.T) {
	emb := apimock.NewOpenRouter(t, 8).Embedder()
	store, err := memory.Open(filepath.Join(t.TempDir(), "memory.db"), emb.Name(), emb.Dim())
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.StartSession("test", "test"); err != nil {
		t.Fatal(err)
	}
	scene := &memory.Scene{PanoID: "pano", ImagePath: "", Description: "test scene", EmbedModel: emb.Name(), Perceiver: "test"}
	vec, err := emb.Embed(t.Context(), "test scene")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.InsertScene(scene, vec); err != nil {
		t.Fatal(err)
	}
	const image = "database jpeg"
	if _, err := store.InsertAnchor(memory.AnchorEntry{SceneID: scene.ID, Title: "Test", Observation: "Test observation", Image: []byte(image)}); err != nil {
		t.Fatal(err)
	}

	r := httptest.NewRecorder()
	Handler(events.NewBus(1), store).ServeHTTP(r, httptest.NewRequest(http.MethodGet, "/anchor-images/1", nil))
	if r.Code != http.StatusOK || r.Header().Get("Content-Type") != "image/jpeg" {
		t.Fatalf("response status/type = %d/%q", r.Code, r.Header().Get("Content-Type"))
	}
	body, err := io.ReadAll(r.Result().Body)
	if err != nil || string(body) != image {
		t.Fatalf("response body = %q, %v", body, err)
	}
}
