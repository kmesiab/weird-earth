package novelty

import "testing"

func TestGate_AssessThresholds(t *testing.T) {
	g := NewGate(Thresholds{Familiar: 0.80, Duplicate: 0.92, RevisitMeters: 12})
	here := Place{ID: 9, PanoID: "here", Lat: 0, Lon: 0}
	tests := []struct {
		name       string
		matches    []Match
		ok         bool
		prior      []Place
		panoBefore int
		wantStatus string
		wantNear   bool
		wantPano   bool
	}{
		{name: "no prior scenes", ok: true, wantStatus: StatusNovel},
		{name: "below familiar", ok: true, matches: []Match{{Similarity: 0.79}}, wantStatus: StatusNovel},
		{name: "at familiar", ok: true, matches: []Match{{ID: 1, Similarity: 0.80}}, wantStatus: StatusFamiliar},
		{name: "memory down", ok: false, matches: []Match{{Similarity: 0.99}}, wantStatus: StatusUnknown},
		{
			name:       "same pano stays novel when the picture differs",
			ok:         true,
			matches:    []Match{{Similarity: 0.2}},
			panoBefore: 2,
			wantStatus: StatusNovel,
			wantPano:   true,
		},
		{
			name:       "nearby meters is a revisit even when the embedding is novel",
			ok:         true,
			matches:    []Match{{Similarity: 0.1}},
			prior:      []Place{{ID: 1, Lat: 0, Lon: 0.00005}},
			wantStatus: StatusNovel,
			wantNear:   true,
		},
		{
			name:       "far scene is not a distance revisit",
			ok:         true,
			matches:    []Match{{Similarity: 0.99, ID: 3}},
			prior:      []Place{{ID: 3, Lat: 1, Lon: 1}},
			wantStatus: StatusFamiliar,
			wantNear:   false,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := g.Assess(tt.matches, tt.ok, here, tt.prior, tt.panoBefore)
			if got.Status != tt.wantStatus {
				t.Fatalf("status = %s, want %s", got.Status, tt.wantStatus)
			}
			if got.Revisit.Nearby != tt.wantNear || got.Revisit.SamePano != tt.wantPano {
				t.Fatalf("revisit = %+v", got.Revisit)
			}
			if got.Status == StatusFamiliar && got.Threshold != 0.80 {
				t.Fatalf("threshold = %v", got.Threshold)
			}
		})
	}
}

func TestGate_Duplicate(t *testing.T) {
	g := NewGate(DefaultThresholds())
	same := &AnchorRef{ID: 4, SceneID: 8, Title: "boats"}
	if got := g.Duplicate(same, nil); got == nil || got.Similarity != 1 || got.Title != "boats" {
		t.Fatalf("same pano = %+v", got)
	}
	matches := []Match{
		{ID: 1, Similarity: 0.97, Anchored: false},
		{ID: 2, Similarity: 0.93, Anchored: true},
		{ID: 3, Similarity: 0.91, Anchored: true},
	}
	got := g.Duplicate(nil, matches)
	if got == nil || got.SceneID != 2 || got.Similarity != 0.93 {
		t.Fatalf("duplicate = %+v", got)
	}
	if g.Duplicate(nil, []Match{{ID: 3, Similarity: 0.91, Anchored: true}}) != nil {
		t.Fatal("below 0.92 must not dedup")
	}
}

func TestGate_AssessExcludesCurrentSceneAndUsesNearestPriorPlace(t *testing.T) {
	g := NewGate(Thresholds{RevisitMeters: 10})
	here := Place{ID: 7, PanoID: "current"}
	t.Run("current scene alone is not a revisit", func(t *testing.T) {
		got := g.Assess(nil, true, here, []Place{here}, 0)
		if got.Revisit.SamePano || got.Revisit.Nearby || got.Revisit.NearestM != -1 {
			t.Fatalf("current scene was counted as a prior place: %+v", got.Revisit)
		}
	})
	t.Run("nearest different scene determines distance", func(t *testing.T) {
		prior := []Place{here, {ID: 8, Lon: 0.0002}, {ID: 9, Lon: 0.00008}}
		got := g.Assess([]Match{{Similarity: 0.90}, {Similarity: 0.80}, {Similarity: 0.79}}, true, here, prior, 0)
		if got.Status != StatusFamiliar || got.FamiliarCount != 2 {
			t.Errorf("visual status = %s, familiar count = %d; want FAMILIAR and 2", got.Status, got.FamiliarCount)
		}
		if got.Revisit.SamePano || !got.Revisit.Nearby || got.Revisit.NearestM < 8 || got.Revisit.NearestM > 9 {
			t.Fatalf("revisit = %+v; want the distinct scene about 8.9 m away", got.Revisit)
		}
	})
}

func TestGate_DuplicateIncludesExactThresholdButRequiresAnchor(t *testing.T) {
	g := NewGate(Thresholds{})
	matches := []Match{
		{ID: 1, Similarity: 0.99},
		{ID: 2, Similarity: 0.92, Anchored: true},
	}
	if got := g.Duplicate(nil, matches); got == nil || got.SceneID != 2 || got.Similarity != 0.92 {
		t.Fatalf("duplicate = %+v; want scene 2 at the threshold", got)
	}
}
