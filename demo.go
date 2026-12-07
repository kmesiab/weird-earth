package main

import "github.com/kmesiab/weird-earth/internal/loop"

const mysteryNote = "something off about that mural — the painted figure on the wall seems to be watching the street"

// demoScript exercises every verb, a familiar-scene hit, notes changing recall, an anchor + dedup skip,
// and entity / proximity recall.
func demoScript(seed string) []loop.ScriptStep {
	a := func(kv ...string) map[string]string {
		m := map[string]string{}
		for i := 0; i+1 < len(kv); i += 2 {
			m[kv[i]] = kv[i+1]
		}
		return m
	}
	return []loop.ScriptStep{
		{Thought: "No destination. Start somewhere dense and loud: Shibuya.", Verb: loop.SearchAddress, Args: a("query", seed)},
		{Thought: "Look before walking.", Verb: loop.TakePicture, Show: true},
		{Thought: "North looks unexplored. Walk.", Verb: loop.GoForward},
		{Thought: "New block — picture.", Verb: loop.TakePicture, Show: true},
		{Thought: "Keep going up the street.", Verb: loop.GoForward},
		{Thought: "Another frame; memory may say this looks familiar.", Verb: loop.TakePicture, Show: true},
		{Thought: "Have I seen a mural that felt wrong anywhere?", Verb: loop.Recall, Args: a("query", mysteryNote), Show: true},
		{Thought: "That wall bugs me. Jot it down before I forget.", Verb: loop.TakeNotes, Args: a("note", mysteryNote), Show: true},
		{Thought: "Same question again — does the note change what memory surfaces?", Verb: loop.Recall, Args: a("query", mysteryNote), Show: true},
		{Thought: "Look around without moving.", Verb: loop.TurnLeft},
		{Thought: "Back.", Verb: loop.TurnRight},
		{Thought: "Check the rooftops.", Verb: loop.PanUp},
		{Thought: "Level.", Verb: loop.PanDown},
		{Thought: "Zoom on the wall.", Verb: loop.ZoomIn},
		{Thought: "Wide again.", Verb: loop.ZoomOut},
		{Thought: "Worth logging.", Verb: loop.DropAnchor, Args: a("title", "The wall that watches Koen-dori",
			"observation", "A street-level wall whose imagery reads like it is looking back at passers-by. Nothing else on the block has that quality; I stopped because it felt staged rather than incidental."), Show: true},
		{Thought: "Try logging it again (should be refused as a duplicate).", Verb: loop.DropAnchor, Args: a("title", "Watching wall again",
			"observation", "Same wall, same feeling."), Show: true},
		{Thought: "Have I seen a place called Shibuya before?", Verb: loop.Recall, Args: a("query", "have I seen a place called 'Shibuya'?"), Show: true},
		{Thought: "Have I been near here?", Verb: loop.Recall, Args: a("query", "have I been near here before?"), Show: true},
	}
}
