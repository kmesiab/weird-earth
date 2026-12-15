// Package explore turns road links and visit counts into road facts the
// model can read. It does not choose the next action; behavior hints such as
// LOOP come from internal/policy.
package explore

import (
	"fmt"
	"strings"
)

// Link is one Map Tiles road connection.
type Link struct {
	PanoID  string
	Heading float64
	Bearing string // ahead, left, right, behind; filled by the caller
}

// LinkState says whether a link's panorama has been visited.
type LinkState string

const (
	Unexplored LinkState = "unexplored"
	Visited    LinkState = "visited"
)

// AnnotatedLink is a road link plus how often that panorama was visited.
type AnnotatedLink struct {
	Link
	Visits int
	State  LinkState
}

// VisitCounter reports how many stops were recorded at a panorama.
type VisitCounter interface {
	VisitCount(pano string) int
}

// Roads is the road fact line for one position.
type Roads struct {
	Links []AnnotatedLink // nil when link data was unavailable or a dead end
	Known bool            // false when link data was unavailable
	Text  string
}

// Annotate marks each link unexplored or visited with its visit count.
func Annotate(links []Link, counts VisitCounter) []AnnotatedLink {
	out := make([]AnnotatedLink, len(links))
	for i, l := range links {
		n := counts.VisitCount(l.PanoID)
		state := Unexplored
		if n > 0 {
			state = Visited
		}
		out[i] = AnnotatedLink{Link: l, Visits: n, State: state}
	}
	return out
}

// Describe builds the road fact line. linksOK is false when link data was
// unavailable.
func Describe(links []Link, linksOK bool, counts VisitCounter) Roads {
	if !linksOK {
		return Roads{Text: "Roads: (link data unavailable; go_forward probes ahead)."}
	}
	if len(links) == 0 {
		return Roads{Known: true, Text: "Roads: dead end."}
	}
	annotated := Annotate(links, counts)
	parts := make([]string, len(annotated))
	for i, l := range annotated {
		parts[i] = fmt.Sprintf("%.0f° (%s, %s, visits %d)", l.Heading, l.Bearing, l.State, l.Visits)
	}
	return Roads{Links: annotated, Known: true, Text: "Roads from here: " + strings.Join(parts, "; ") + "."}
}
