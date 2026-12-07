package vision

import (
	"context"
	"testing"
)

func TestParseRaw(t *testing.T) {
	p, err := ParseRaw("```json\n" + `{"description":" A street. ","proper_nouns":[{"entity":"MODI","type":"Business"},{"entity":"modi","type":"x"},{"entity":" ","type":""}],"objects":["Tree","tree"," taxi "]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "A street." || len(p.ProperNouns) != 1 || p.ProperNouns[0].Type != "business" {
		t.Fatalf("bad parse: %+v", p)
	}
	if len(p.Objects) != 2 || p.Objects[0] != "tree" || p.Objects[1] != "taxi" {
		t.Fatalf("objects: %v", p.Objects)
	}
}

func TestHashEmbedderSimilarity(t *testing.T) {
	e := HashEmbedder{D: 256}
	a, _ := e.Embed(context.Background(), "red house with a mural")
	b, _ := e.Embed(context.Background(), "a red house mural")
	c, _ := e.Embed(context.Background(), "vending machine in snow")
	if cos(a, b) <= cos(a, c) {
		t.Fatalf("expected related texts closer: %v vs %v", cos(a, b), cos(a, c))
	}
}

func cos(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i] * b[i])
	}
	return s
}
