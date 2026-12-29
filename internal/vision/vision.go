// Package vision is perception: one structured vision-model pass per frame that returns
// a description, proper nouns, and object boxes; plus text embedding.
package vision

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/kmesiab/weird-earth/internal/entities"
	"github.com/kmesiab/weird-earth/internal/llm"
)

// Perception is the stored per-scene output schema (one model call produces all of it).
type Perception struct {
	Description string            `json:"description"`
	ProperNouns []entities.Entity `json:"proper_nouns"`
	Objects     []string          `json:"objects"` // plain class labels, e.g. "street lamp"
}

// Perceiver turns one frame into a Perception.
type Perceiver interface {
	Perceive(ctx context.Context, jpeg []byte) (Perception, error)
	Name() string
}

const perceivePrompt = `You are the curious, observant eyes of an urban explorer. Describe this single Street View frame so vividly that someone who cannot see it would feel present and intrigued.

Return ONLY a JSON object with exactly these keys:

{
  "description": string,   // 4-7 vivid sentences. Paint what this place feels like: the light, the textures, the mood. Notice juxtapositions (old beside new, cared-for beside neglected, formal beside improvised). Look for traces of human life — parked vehicles, open doors, goods on display, laundry, graffiti, plants on windowsills, chairs pulled onto the sidewalk. What tells you this is a specific place and not anywhere else? What's surprising, beautiful, funny, unsettling, or worth a second look? What's missing or out of place? Write in present tense. Be specific, not generic. Don't guess facts you cannot see, but noticing what seems unusual or evocative is exactly your job.
  "proper_nouns": [ {"entity": string, "type": "business|street|landmark|signage|brand|other"} ],
                            // every specific named thing VISIBLE: shop/brand names, street names, landmark names, legible sign text verbatim (original script; add English/romaji in parentheses if obvious). Include names on vehicles, posters, and temporary signs. No generic nouns.
  "objects": [ string ]    // up to 20 salient object class labels, lowercase singular nouns ("street lamp", "taxi", "vending machine", "shrine", "flower pot")
}

CRITICAL: DO NOT return bounding boxes, coordinates, or detection formats. Return ONLY the JSON structure shown above with description, proper_nouns, and objects keys.

Ignore Street View interface overlays, watermarks, and image-provider credits: do not mention them in the description, proper_nouns, or objects. In particular, the Google logo or © Google credit at the frame edge is attribution, not a scene brand. Still report Google or any other brand when it appears on an actual sign, vehicle, storefront, or object in the photographed scene.`

// LLMPerceiver does description + proper nouns + object labels in ONE chat call with JSON output.
type LLMPerceiver struct {
	C         *llm.Client
	Model     string
	MaxTokens int
	Raw       string // last raw model output (for debugging / reporting)
}

func (p *LLMPerceiver) Name() string { return p.Model }

func (p *LLMPerceiver) Perceive(ctx context.Context, jpeg []byte) (Perception, error) {
	t := 0.0
	maxTokens := p.MaxTokens
	if maxTokens <= 0 {
		maxTokens = 4096
	}
	m, err := p.C.Chat(ctx, llm.ChatRequest{
		Model: p.Model, MaxTokens: maxTokens, Temperature: &t,
		ResponseFormat: &llm.ResponseFormat{Type: "json_object"},
		Reasoning:      llm.ReasoningOff(),
		Messages:       []llm.Message{{Role: "user", Content: []llm.Part{{Type: "text", Text: perceivePrompt}, llm.JPEGPart(jpeg)}}},
	})
	if err != nil {
		return Perception{}, err
	}
	content, ok := m.Content.(string)
	if !ok || strings.TrimSpace(content) == "" {
		return Perception{}, fmt.Errorf("vision model %q returned no visible content (finish_reason=%q, completion_tokens=%d, reasoning_tokens=%d); check image/JSON support and the -vision-max-tokens budget", p.Model, m.FinishReason, m.CompletionTokens, m.ReasoningTokens)
	}
	p.Raw = content
	return ParseRaw(p.Raw)
}

// ParseRaw decodes the model's JSON and cleans it.
func ParseRaw(s string) (Perception, error) {
	s = strings.TrimSpace(s)
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimPrefix(strings.TrimPrefix(s, "```json"), "```"), "```"))
	var p Perception
	if err := json.Unmarshal([]byte(s), &p); err != nil {
		return Perception{}, fmt.Errorf("perception JSON: %w (%.200s)", err, s)
	}
	p.Description = strings.TrimSpace(p.Description)
	p.ProperNouns = entities.Clean(p.ProperNouns)
	seen := map[string]bool{}
	objs := p.Objects[:0]
	for _, o := range p.Objects {
		o = strings.ToLower(strings.TrimSpace(o))
		if o != "" && !seen[o] {
			seen[o] = true
			objs = append(objs, o)
		}
	}
	p.Objects = objs
	return p, nil
}

// ---------- embeddings ----------

type Embedder interface {
	Embed(ctx context.Context, text string) ([]float32, error)
	Dim() int
	Name() string
}

type LLMEmbedder struct {
	C     *llm.Client
	Model string
	D     int
}

func (e LLMEmbedder) Name() string { return e.Model }
func (e LLMEmbedder) Dim() int     { return e.D }
func (e LLMEmbedder) Embed(ctx context.Context, text string) ([]float32, error) {
	return e.C.Embed(ctx, e.Model, text)
}
