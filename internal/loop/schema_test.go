package loop

import (
	"encoding/json"
	"reflect"
	"testing"
)

// legacySchemas is what each tool's Schema() returned as map[string]any before
// llm.Schema; the typed schema must encode to the same JSON value.
func legacySchemas() map[string]any {
	empty := map[string]any{"type": "object", "properties": map[string]any{}}
	str := func(required []string, props map[string]string) map[string]any {
		p := map[string]any{}
		for k, d := range props {
			p[k] = map[string]any{"type": "string", "description": d}
		}
		return map[string]any{"type": "object", "properties": p, "required": required}
	}
	return map[string]any{
		TurnLeft: empty, TurnRight: empty, PanUp: empty, PanDown: empty, ZoomIn: empty, ZoomOut: empty, TakePicture: empty,
		GoForward: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"distance": map[string]any{
					"type": "number", "exclusiveMinimum": 0, "maximum": 100000,
					"description": "How far to walk along the road, in the given unit. Omit to take a single step (about 10 m). Anything over one mile is clamped to one mile.",
				},
				"unit": map[string]any{
					"type": "string", "enum": []string{"meters", "feet", "kilometers", "miles"}, "default": "meters",
					"description": "Unit for distance. Defaults to meters.",
				},
				"stop_at_intersection": map[string]any{
					"type": "boolean", "default": true,
					"description": "Stop on the first panorama where the road branches, so you can look and choose (default true). Set false to drive straight through junctions.",
				},
			},
		},
		SearchAddress: str([]string{"query"}, map[string]string{"query": "Address or place name"}),
		TakeNotes:     str([]string{"note"}, map[string]string{"note": "The note text"}),
		Recall:        str([]string{"query"}, map[string]string{"query": "What to look up"}),
		DropAnchor: str([]string{"title", "observation"}, map[string]string{
			"title":       "Short headline for the oddity",
			"observation": "A 4–7 sentence field entry: vivid details, why they feel surprising or meaningful, what they might reveal about this place, and one question or comparison. Distinguish visible facts from guesses; be curious, warm, and specific.",
		}),
	}
}

func decodeJSON(t *testing.T, v any) any {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	var out any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestToolSchemasMatchLegacyJSON(t *testing.T) {
	h, _ := newHarness(t)
	want := legacySchemas()
	tools := ToolSchemas(h.Tools())
	if len(tools) != len(want) {
		t.Fatalf("got %d tools, want %d", len(tools), len(want))
	}
	for _, tool := range tools {
		t.Run(tool.Function.Name, func(t *testing.T) {
			legacy, ok := want[tool.Function.Name]
			if !ok {
				t.Fatalf("no legacy schema for %s", tool.Function.Name)
			}
			if got, exp := decodeJSON(t, tool.Function.Parameters), decodeJSON(t, legacy); !reflect.DeepEqual(got, exp) {
				t.Fatalf("schema JSON differs\ngot  %v\nwant %v", got, exp)
			}
		})
	}
}
