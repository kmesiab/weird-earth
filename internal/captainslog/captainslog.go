// Package captainslog writes the human-readable captain's log: one dated markdown
// post + screenshot per dropped anchor, committed to the GitHub repo
// kmesiab/weird-earth (or to a local git repo when no GitHub token is configured).
package captainslog

import (
	"context"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/kmesiab/weird-earth/internal/entities"
)

// Entry is one log post.
type Entry struct {
	Time        time.Time
	Title       string
	Observation string
	PanoID      string
	Lat, Lon    float64
	Heading     float64
	Pitch, FOV  float64
	Region      string
	Weather     string
	Description string
	Entities    []entities.Entity
	Copyright   string
	Objects     []string
	Notes       []string // take_notes entries buffered since the last log entry
	Image       []byte
	SessionID   int64
	Turn        int
}

// Result identifies the commit that landed.
type Result struct {
	SHA string
	URL string // commit URL (GitHub) or local path
}

type Logger interface {
	Commit(ctx context.Context, e Entry) (Result, error)
	Where() string
}

func slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r < 128 && (unicode.IsLetter(r) || unicode.IsDigit(r)) {
			b.WriteRune(r)
			dash = false
		} else if !dash && b.Len() > 0 {
			b.WriteByte('-')
			dash = true
		}
	}
	out := strings.Trim(b.String(), "-")
	if len(out) > 48 {
		out = strings.Trim(out[:48], "-")
	}
	if out == "" {
		out = "anchor"
	}
	return out
}

// Paths returns the markdown and screenshot paths for an entry.
func Paths(e Entry) (md, img string) {
	base := "log/" + e.Time.UTC().Format("2006/01") + "/" + e.Time.UTC().Format("2006-01-02-150405") + "-" + slug(e.Title)
	return base + ".md", base + ".jpg"
}

// File is one path+content in a commit.
type File struct {
	Path    string
	Content []byte
}

// Files returns everything one entry commits.
func Files(e Entry) []File {
	md, img := Paths(e)
	return []File{{img, e.Image}, {md, []byte(Markdown(e, base(img)))}}
}

func base(p string) string { return p[strings.LastIndex(p, "/")+1:] }

// Markdown renders the post. imgName is relative to the markdown file.
func Markdown(e Entry, imgName string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "---\ntitle: %q\ndate: %s\npano_id: %s\nlat: %.6f\nlon: %.6f\nheading: %.1f\npitch: %.1f\nfov: %.1f\nsession: %d\nturn: %d\n---\n\n",
		e.Title, e.Time.Format(time.RFC3339), e.PanoID, e.Lat, e.Lon, e.Heading, e.Pitch, e.FOV, e.SessionID, e.Turn)
	fmt.Fprintf(&b, "# %s\n\n", e.Title)
	fmt.Fprintf(&b, "**Stardate** %s · **Position** [%.6f, %.6f](https://www.google.com/maps/@?api=1&map_action=pano&pano=%s&heading=%.0f&pitch=%.0f&fov=%.0f) · **Heading** %.0f°\n\n",
		e.Time.Format("2006-01-02 15:04 MST"), e.Lat, e.Lon, e.PanoID, e.Heading, e.Pitch, e.FOV, e.Heading)
	fmt.Fprintf(&b, "![view](%s)\n\n", imgName)
	fmt.Fprintf(&b, "## Why I stopped\n\n%s\n\n", e.Observation)
	if len(e.Notes) > 0 {
		b.WriteString("## Field notes since last entry\n\n")
		for _, n := range e.Notes {
			fmt.Fprintf(&b, "- %s\n", n)
		}
		b.WriteString("\n")
	}
	fmt.Fprintf(&b, "## What the eyes saw\n\n%s\n\n", e.Description)
	b.WriteString("## Named things in frame\n\n")
	if len(e.Entities) == 0 {
		b.WriteString("_none legible_\n")
	}
	for _, en := range e.Entities {
		fmt.Fprintf(&b, "- **%s** _(%s)_\n", en.Text, en.Type)
	}
	fmt.Fprintf(&b, "\n## Objects in frame\n\n%s\n", strings.Join(e.Objects, ", "))
	fmt.Fprintf(&b, "\n## Conditions\n\n- Region: %s\n- Weather: %s\n", e.Region, e.Weather)
	if e.Copyright != "" {
		fmt.Fprintf(&b, "\n<sub>Imagery %s</sub>\n", e.Copyright)
	}
	return b.String()
}
