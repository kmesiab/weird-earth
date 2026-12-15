package memory

import (
	"fmt"
	"strings"

	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/geo"
	"github.com/kmesiab/weird-earth/internal/textutil"
)

// EmbedText is the visual text that gets embedded, in this order:
// note(s), description, proper nouns, and object labels.
// Latitude, longitude, weather, and region stay on the scene and are not embedded.
func EmbedText(note, desc string, ents []entities.Entity, objs []string) string {
	names := make([]string, len(ents))
	for i, e := range ents {
		names[i] = e.Text
	}
	var b strings.Builder
	if strings.TrimSpace(note) != "" {
		fmt.Fprintf(&b, "NOTE: %s\n", strings.TrimSpace(note))
	}
	fmt.Fprintf(&b, "VISUAL: %s\nNAMES: %s\nOBJECTS: %s",
		desc, strings.Join(names, "; "), strings.Join(objs, ", "))
	return b.String()
}

// EmbedTextFor rebuilds the embed text of a stored scene from its visual fields.
// Latitude, longitude, weather, and region stay on the scene and are not embedded.
func EmbedTextFor(sc *Scene) string {
	return EmbedText(sc.Note, sc.Description, sc.Entities, sc.Objects)
}

// Digest is the memory block injected into the model's context at session start.
func (s *Store) Digest(lat, lon float64) string {
	var nScenes, nVisits, nAnchors int
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM scenes`).Scan(&nScenes)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM visits`).Scan(&nVisits)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM anchors`).Scan(&nAnchors)
	var b strings.Builder
	fmt.Fprintf(&b, "LONG-TERM MEMORY: %d panorama visits, %d described scenes, %d logged oddities.\n", nVisits, nScenes, nAnchors)
	if near, _ := s.Nearby(lat, lon, 400, 8); len(near) > 0 {
		b.WriteString("Scenes you already saw within 400 m of this start:\n")
		for _, h := range near {
			fmt.Fprintf(&b, "  - %.0f m @ %.0f°: %s\n", h.DistM, geo.Bearing(lat, lon, h.Scene.Lat, h.Scene.Lon), textutil.Clip(h.Scene.Description, 110))
		}
	}
	rows, err := s.DB.Query(`SELECT title FROM anchors ORDER BY id DESC LIMIT 10`)
	if err == nil {
		var titles []string
		for rows.Next() {
			var t string
			if rows.Scan(&t) == nil {
				titles = append(titles, t)
			}
		}
		rows.Close()
		if len(titles) > 0 {
			b.WriteString("Already logged as weird — do not re-report: " + strings.Join(titles, " | ") + "\n")
		}
	}
	rows, err = s.DB.Query(`SELECT verb, COALESCE(arg,''), result FROM working WHERE session_id=(SELECT MAX(session_id) FROM working WHERE session_id<>?) ORDER BY id DESC LIMIT 6`, s.SessionID)
	if err == nil {
		var last []string
		for rows.Next() {
			var v, a, r string
			if rows.Scan(&v, &a, &r) == nil {
				last = append([]string{fmt.Sprintf("  - %s(%s) -> %s", v, a, textutil.Clip(r, 100))}, last...)
			}
		}
		rows.Close()
		if len(last) > 0 {
			b.WriteString("Your previous session ended with:\n" + strings.Join(last, "\n") + "\n")
		}
	}
	return b.String()
}
