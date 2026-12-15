// Package policy holds behavior policies and the Engine that evaluates them.
// A policy reads a typed snapshot of travel state and returns Advice: text
// appended to the observation. Policies advise; they do not choose or block
// the next action.
package policy

import "github.com/kmesiab/weird-earth/internal/explore"

// Visit is one recorded stop, oldest first. A distance walk records one stop
// per hop, all with the same Turn, so stops are not model turns.
type Visit struct {
	Turn   int
	PanoID string
}

// State is the snapshot every policy evaluates.
type State struct {
	Recent     []Visit                 // newest stops, oldest first; at most Engine.Lookback() of them
	Roads      []explore.AnnotatedLink // road links from the current panorama with visit counts
	RoadsKnown bool                    // false when link data was unavailable
}

// Advice is what a fired policy contributes to the observation.
type Advice struct {
	Policy string // Name() of the policy that produced it
	Text   string // observation fragment, appended after the road facts
}
