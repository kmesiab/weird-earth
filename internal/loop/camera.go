package loop

import (
	"fmt"

	"github.com/kmesiab/weird-earth/internal/geo"
)

// Camera is the explorer's pose. Lat/Lng always mirror the current pano.
type Camera struct {
	Pano      string
	Lat, Lng  float64
	Heading   float64 // degrees, 0 = north
	Pitch     float64 // -90..90
	FOV       float64 // 20..120; smaller = zoomed in
	Copyright string  // attribution string for the current pano
}

// Config holds step sizes and thresholds.
type Config struct {
	TurnStep            float64 // degrees per turn_left/turn_right
	PitchStep           float64 // degrees per pan_up/pan_down
	FOVStep             float64 // degrees per zoom_in/zoom_out
	MinFOV, MaxFOV      float64
	MaxForwardTurn      float64 // go_forward refuses links further than this off-heading
	SearchRadiusM       int     // Static metadata radius when snapping a geocode to a pano
	FamiliarSimilarity  float64 // surface "you've seen something like this before"
	DuplicateSimilarity float64 // drop_anchor treats as an already-logged oddity
	JournalPath         string  // take_notes scratchpad
	FrameDir            string  // where captured JPEGs go
}

func DefaultConfig() Config {
	return Config{TurnStep: 90, PitchStep: 30, FOVStep: 20, MinFOV: 20, MaxFOV: 120, MaxForwardTurn: 67.5,
		SearchRadiusM: 50, FamiliarSimilarity: 0.80, DuplicateSimilarity: 0.92,
		JournalPath: "/workspace/weird-earth/journal.md", FrameDir: "/workspace/weird-earth/frames"}
}

func (c Camera) String() string {
	return fmt.Sprintf("pano %s at (%.5f, %.5f), heading %.0f°, pitch %.0f°, fov %.0f°", c.Pano, c.Lat, c.Lng, c.Heading, c.Pitch, c.FOV)
}

func (c *Camera) turn(d float64)         { c.Heading = geo.Norm(c.Heading + d) }
func (c *Camera) tilt(d float64)         { c.Pitch = clamp(c.Pitch+d, -90, 90) }
func (c *Camera) zoom(d, lo, hi float64) { c.FOV = clamp(c.FOV+d, lo, hi) }
func clamp(v, lo, hi float64) float64    { return max(lo, min(hi, v)) }
