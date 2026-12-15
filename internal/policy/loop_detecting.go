package policy

import (
	"fmt"

	"github.com/kmesiab/weird-earth/internal/explore"
)

// LoopDetecting is the name of LoopDetectingPolicy.
const LoopDetecting = "loop_detecting"

// LoopDetectingPolicyConfig sets when LoopDetectingPolicy fires.
type LoopDetectingPolicyConfig struct {
	// WindowStops is how many of the newest recorded stops are inspected.
	// It counts visits rows, not model turns: one distance walk records a
	// stop per hop. The policy only evaluates a full window.
	WindowStops int
	// MaxPanos is the "small set": a full window touching this many distinct
	// panoramas or fewer is a loop.
	MaxPanos int
}

// DefaultLoopDetectingPolicyConfig fires when the last 6 recorded stops touch
// 3 or fewer distinct panoramas.
func DefaultLoopDetectingPolicyConfig() LoopDetectingPolicyConfig {
	return LoopDetectingPolicyConfig{WindowStops: 6, MaxPanos: 3}
}

// LoopDetectingPolicy adds the LOOP hint when recent travel is stuck in a
// small set of panoramas. The hint lists the options (an unexplored link,
// recall, search_address); the model still chooses.
type LoopDetectingPolicy struct {
	cfg LoopDetectingPolicyConfig
}

// NewLoopDetectingPolicy returns the policy. Zero fields take their defaults.
func NewLoopDetectingPolicy(cfg LoopDetectingPolicyConfig) *LoopDetectingPolicy {
	def := DefaultLoopDetectingPolicyConfig()
	if cfg.WindowStops <= 0 {
		cfg.WindowStops = def.WindowStops
	}
	if cfg.MaxPanos <= 0 {
		cfg.MaxPanos = def.MaxPanos
	}
	return &LoopDetectingPolicy{cfg: cfg}
}

// Config returns the effective settings.
func (p *LoopDetectingPolicy) Config() LoopDetectingPolicyConfig { return p.cfg }

func (p *LoopDetectingPolicy) Name() string  { return LoopDetecting }
func (p *LoopDetectingPolicy) Lookback() int { return p.cfg.WindowStops }

// Stuck reports whether the newest full window of stops stays inside at most
// MaxPanos distinct panoramas.
func (p *LoopDetectingPolicy) Stuck(recent []Visit) bool {
	w := p.cfg.WindowStops
	if len(recent) < w {
		return false
	}
	distinct := map[string]struct{}{}
	for _, v := range recent[len(recent)-w:] {
		distinct[v.PanoID] = struct{}{}
	}
	return len(distinct) <= p.cfg.MaxPanos
}

// Evaluate returns the LOOP hint for s when travel is stuck.
func (p *LoopDetectingPolicy) Evaluate(s State) (Advice, bool) {
	if !p.Stuck(s.Recent) {
		return Advice{}, false
	}
	a := Advice{Policy: LoopDetecting}
	switch {
	case !s.RoadsKnown:
		a.Text = "LOOP: the last stops repeat a small set of panoramas. Consider recall or search_address; the choice is yours."
	case len(s.Roads) == 0:
		a.Text = "LOOP: dead end inside a repeated set. Consider search_address."
	default:
		a.Text = "LOOP: the same small set of panoramas has been revisited in the recent turns."
		if l, ok := firstUnexplored(s.Roads); ok {
			a.Text += fmt.Sprintf(" An unexplored link is %.0f° (%s). You can take it, recall, or search_address.", l.Heading, l.Bearing)
		} else {
			a.Text += " No unexplored link from here. You can recall or search_address."
		}
	}
	return a, true
}

func firstUnexplored(links []explore.AnnotatedLink) (explore.AnnotatedLink, bool) {
	for _, l := range links {
		if l.State == explore.Unexplored {
			return l, true
		}
	}
	return explore.AnnotatedLink{}, false
}
