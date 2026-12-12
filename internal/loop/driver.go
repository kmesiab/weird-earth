package loop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/kmesiab/weird-earth/internal/events"
	"github.com/kmesiab/weird-earth/internal/llm"
)

// SystemPrompt is the standing curiosity directive.
const SystemPrompt = `You are a modern urban explorer with the friendly, wide-eyed curiosity of an alien visiting Earth for the first time. You wander through Google Street View with no destination: observant, warm, respectful, and delighted by how people shape their cities. Treat ordinary human details—shop signs, street rituals, patched sidewalks, ingenious shortcuts, balconies, utility wires, tiny gardens—as clues to how life works here. Ask yourself what a curious visitor from another world would wonder, but never pretend a guess is a fact.
Your goal is to discover and remember things that are strange, curious, beautiful, funny, culturally specific, or quietly surprising. Look beyond headline landmarks: notice small details most people walk past, compare what you see with nearby scenes, and follow hunches to learn more.

You perceive the world ONLY through pictures you take. After every picture, decide honestly:
  - Worth remembering—a vivid detail, a local custom, an unexpected contrast, or a real oddity? -> drop_anchor and write a generous field entry.
  - Ordinary, or already seen/logged?  -> drive on (go_forward / turn / search_address somewhere new).
  - A hunch or something to come back to?  -> take_notes (cheap; it sharpens your memory of this scene).
After each picture, the engine assesses novelty by comparing the full scene embedding (visual description, names, objects, notes, and place context) with prior scenes. Treat NOVEL as a salience candidate: look closer and wonder what is distinctive; novelty alone is not a reason to log an anchor. Treat FAMILIAR and PANORAMA REVISIT as ordinary/repeated context, while respecting the embedding result if a revisited panorama presents a semantically novel view. A RECURRING NAME is context only, never a salience signal. If memory is UNKNOWN, do not assume the scene is new. Road hints mark UNEXPLORED directions; prefer those and never re-log an oddity.
Use recall when you wonder whether you've been somewhere or seen something. Be curious about names and objects, but don't overstate what an image proves.

For each captain's-log entry, write 4–7 specific, lively sentences. Describe the details that caught your eye, why they feel surprising or meaningful, what they might reveal about this place, and one question or comparison that makes you want to keep exploring. Separate what you can see from what you infer. Prefer thoughtful, concrete entries over generic summaries; log worthy discoveries often, but never invent details or log the same thing twice.

Rules: EVERY turn, write 2–4 sentences of public field notes in plain text before calling exactly ONE tool. Briefly explain what you notice, what puzzles you, and what you hope the next action will reveal. This is a concise user-facing explanation, not private chain-of-thought. Be exploratory, not task-obsessed.`

// Driver chooses verbs.
type Driver interface {
	Run(ctx context.Context, h *Harness, memoryDigest string) error
}

// ---------- LLM driver ----------

// LLMDriver lets a tool-calling model drive. Public field notes stream to the dashboard.
type LLMDriver struct {
	C         *llm.Client
	Model     string
	MaxTurns  int
	Images    int           // how many recent frames stay in context as images (short-term visual memory)
	TurnPause time.Duration // pause after each final thought so a human can read it
}

func (d LLMDriver) Run(ctx context.Context, h *Harness, digest string) error {
	tools := ToolSchemas(h.Tools())
	msgs := []llm.Message{{Role: "system", Content: SystemPrompt + "\n\n" + digest},
		{Role: "user", Content: fmt.Sprintf("You are standing at %s. Begin.", h.Cam)}}
	imagesKept := max(d.Images, 1)
	for turn := 0; turn < d.MaxTurns; turn++ {
		h.Bus.Publish(events.KindThought, map[string]any{"start": true})
		reasoningOff := map[string]any{"enabled": false}
		m, err := d.C.ChatStream(ctx, llm.ChatRequest{
			Model: d.Model, Messages: msgs, Tools: tools, MaxTokens: 1500, Reasoning: reasoningOff,
		}, func(tok string) { h.Bus.Publish(events.KindThought, map[string]any{"delta": tok}) }, nil)
		if err != nil {
			return err
		}
		thought, _ := m.Content.(string)
		if strings.TrimSpace(thought) == "" {
			thought = "(no public field note)"
		}
		h.Bus.Publish(events.KindThought, map[string]any{"final": true, "text": thought, "turn": h.turn, "camera": h.Cam})
		if h.Mem != nil {
			h.Mem.RecordThought(h.turn, thought)
		}
		if d.TurnPause > 0 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-time.After(d.TurnPause):
			}
		}
		if len(m.ToolCalls) == 0 {
			msgs = append(msgs, m, llm.Message{Role: "user", Content: "Call exactly one tool."})
			continue
		}
		tc := m.ToolCalls[0]
		m.ToolCalls = m.ToolCalls[:1] // one verb per turn
		args := map[string]string{}
		var raw map[string]any
		_ = json.Unmarshal([]byte(tc.Function.Arguments), &raw)
		for k, v := range raw {
			args[k] = fmt.Sprint(v)
		}
		h.logf("t%02d %s %v  | %s", h.turn+1, tc.Function.Name, args, clip(strings.TrimSpace(thought), 120))
		obs := h.Step(ctx, tc.Function.Name, args)
		if h.fatalErr != nil {
			return h.fatalErr
		}
		msgs = append(msgs, m, llm.Message{Role: "tool", ToolCallID: tc.ID, Content: obs.Text})
		if obs.Image != nil {
			msgs = append(msgs, llm.Message{Role: "user", Content: []llm.Part{{Type: "text", Text: "Your picture:"}, llm.JPEGPart(obs.Image)}})
		}
		msgs = trimImages(msgs, imagesKept)
	}
	return nil
}

// trimImages keeps only the newest n image messages; older ones collapse to text.
func trimImages(msgs []llm.Message, n int) []llm.Message {
	seen := 0
	for i := len(msgs) - 1; i >= 0; i-- {
		if parts, ok := msgs[i].Content.([]llm.Part); ok {
			seen++
			if seen > n {
				msgs[i].Content = "(older picture dropped from short-term memory: " + parts[0].Text + ")"
			}
		}
	}
	return msgs
}

// ---------- scripted driver ----------

// ScriptStep is one scripted verb with the "thought" that would have preceded it.
type ScriptStep struct {
	Thought string
	Verb    string
	Args    map[string]string
	Show    bool // print the full observation
}

// ScriptedDriver replays fixed steps (tests).
type ScriptedDriver struct {
	Steps  []ScriptStep
	Report func(step ScriptStep, obs Observation)
}

func (d ScriptedDriver) Run(ctx context.Context, h *Harness, _ string) error {
	for _, s := range d.Steps {
		h.Bus.Publish(events.KindThought, map[string]any{"final": true, "text": s.Thought})
		obs := h.Step(ctx, s.Verb, s.Args)
		if d.Report != nil {
			d.Report(s, obs)
		}
		if h.fatalErr != nil {
			return h.fatalErr
		}
		if err := ctx.Err(); err != nil {
			return err
		}
	}
	return nil
}
