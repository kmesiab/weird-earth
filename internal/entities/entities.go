// Package entities defines the named-entity (proper noun) type and its cleanup.
// Extraction itself happens inside the single structured vision pass (package vision).
package entities

import "strings"

// Entity is one named thing seen in a scene.
type Entity struct {
	Text string `json:"entity"`
	Type string `json:"type"` // business | street | landmark | signage | brand | other
}

// Clean trims, drops empties, and de-duplicates case-insensitively.
func Clean(in []Entity) []Entity {
	seen := map[string]bool{}
	var out []Entity
	for _, e := range in {
		e.Text = strings.TrimSpace(e.Text)
		e.Type = strings.ToLower(strings.TrimSpace(e.Type))
		k := strings.ToLower(e.Text)
		if e.Text == "" || seen[k] {
			continue
		}
		seen[k] = true
		if e.Type == "" {
			e.Type = "other"
		}
		out = append(out, e)
	}
	return out
}
