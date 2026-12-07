package captainslog

import (
	"strings"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/entities"
)

func TestMarkdownAndPaths(t *testing.T) {
	e := Entry{Time: time.Date(2026, 12, 6, 12, 0, 0, 0, time.UTC), Title: "The Wall That Watches!", Observation: "eyes",
		PanoID: "P", Lat: 1, Lon: 2, Entities: []entities.Entity{{Text: "MODI", Type: "business"}}, Objects: []string{"screen"},
		Notes: []string{"n1"}, Image: []byte{1}}
	md, img := Paths(e)
	if md != "log/2026/12/2026-12-06-120000-the-wall-that-watches.md" || !strings.HasSuffix(img, ".jpg") {
		t.Fatalf("paths %s %s", md, img)
	}
	m := Markdown(e, "x.jpg")
	for _, want := range []string{"# The Wall That Watches!", "**MODI**", "screen", "Field notes", "n1", "![view](x.jpg)"} {
		if !strings.Contains(m, want) {
			t.Errorf("markdown missing %q", want)
		}
	}
}
