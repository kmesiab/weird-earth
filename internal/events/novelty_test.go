package events

import (
	"encoding/json"
	"testing"
)

// TestNoveltyJSONKeys pins the KindNovelty payload keys the dashboard reads.
func TestNoveltyJSONKeys(t *testing.T) {
	raw, err := json.Marshal(Novelty{})
	if err != nil {
		t.Fatal(err)
	}
	const want = `{"scene_id":0,"pano":"","turn":0,"status":"","similarity":null,"threshold":0,"closest_scene_id":null,"familiar":0,"pano_revisits":0,"same_pano":false,"nearby":false,"proximity_unknown":false}`
	if string(raw) != want {
		t.Fatalf("Novelty JSON = %s\nwant %s", raw, want)
	}
	if KindNovelty != "novelty" {
		t.Fatalf("KindNovelty = %q", KindNovelty)
	}
}
