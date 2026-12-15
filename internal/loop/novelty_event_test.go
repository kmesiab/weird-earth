package loop

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/novelty"
)

// TestNoveltyEventPerCapture asserts each capture step publishes exactly one
// KindNovelty event carrying the scene, panorama, turn, label and top similarity,
// and writes the same result to the run log.
func TestNoveltyEventPerCapture(t *testing.T) {
	h, a := newHarness(t)
	ctx := context.Background()
	var logs []string
	h.Logf = func(f string, args ...any) { logs = append(logs, fmt.Sprintf(f, args...)) }
	h.Step(ctx, SearchAddress, map[string]string{"query": "Shibuya"})
	_, ch, cancel := h.Bus.Subscribe()
	defer cancel()

	drain := func() []events.Novelty {
		var out []events.Novelty
		for {
			select {
			case e := <-ch:
				if e.Kind != events.KindNovelty {
					continue
				}
				n, ok := e.Data.(events.Novelty)
				if !ok {
					t.Fatalf("novelty event data is %T, want events.Novelty", e.Data)
				}
				out = append(out, n)
			default:
				return out
			}
		}
	}

	captures := 0
	capture := func(step string) events.Novelty {
		t.Helper()
		if o := h.Step(ctx, step, nil); strings.HasPrefix(o.Text, "ERROR:") {
			t.Fatalf("%s: %q", step, o.Text)
		}
		captures++
		got := drain()
		if len(got) != 1 {
			t.Fatalf("%s: %d novelty events, want exactly 1", step, len(got))
		}
		return got[0]
	}

	first := capture(TakePicture)
	if first.Status != novelty.StatusNovel || first.Similarity != nil || first.ClosestSceneID != nil {
		t.Fatalf("first capture (no prior scenes) = %+v; want NOVEL with null similarity", first)
	}
	if first.SceneID == 0 || first.Pano != h.Cam.Pano || first.Turn != h.turn || first.Threshold != h.Cfg.FamiliarSimilarity {
		t.Fatalf("first capture ids = %+v; pano %s turn %d", first, h.Cam.Pano, h.turn)
	}

	second := capture(TakePicture) // same view again: identical embedding, similarity 1
	if second.Status != novelty.StatusFamiliar || second.Similarity == nil || *second.Similarity < h.Cfg.FamiliarSimilarity {
		t.Fatalf("repeat capture = %+v; want FAMILIAR at or above %.2f", second, h.Cfg.FamiliarSimilarity)
	}
	if second.ClosestSceneID == nil || *second.ClosestSceneID != first.SceneID || second.SceneID == first.SceneID {
		t.Fatalf("repeat capture closest = %+v; want scene #%d", second, first.SceneID)
	}
	if second.FamiliarCount < 1 || second.PanoRevisits < 1 || !second.SamePano {
		t.Fatalf("repeat capture revisit flags = %+v", second)
	}

	a.vision.SetPerception(`{"description":"snowy mountain ridge above a frozen lake","proper_nouns":[],"objects":["glacier","pine"]}`)
	third := capture(TakePicture)
	if third.Status != novelty.StatusNovel || third.Similarity == nil || *third.Similarity >= h.Cfg.FamiliarSimilarity {
		t.Fatalf("different view = %+v; want NOVEL below %.2f", third, h.Cfg.FamiliarSimilarity)
	}

	var noveltyLogs []string
	for _, l := range logs {
		if strings.Contains(l, "novelty ") {
			noveltyLogs = append(noveltyLogs, strings.TrimSpace(l))
		}
	}
	if len(noveltyLogs) != captures {
		t.Fatalf("%d novelty log lines for %d captures: %q", len(noveltyLogs), captures, noveltyLogs)
	}
	if !strings.HasPrefix(noveltyLogs[0], "novelty NOVEL sim=n/a thr=0.80 scene=#1 ") ||
		!strings.HasPrefix(noveltyLogs[1], "novelty FAMILIAR sim=1.00 thr=0.80 scene=#2 closest=#1 ") {
		t.Fatalf("novelty log lines = %q", noveltyLogs)
	}
	t.Logf("log lines: %q", noveltyLogs)
}
