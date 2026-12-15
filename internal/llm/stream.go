package llm

import (
	"bufio"
	"context"
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
)

// ChatStream is Chat with stream=true; onDelta receives content tokens as they arrive and
// onReasoning receives reasoning tokens (OpenRouter's delta.reasoning) when the model emits them.
// Callers that publish user-visible text should keep these separate from onDelta.
// Tool-call fragments are accumulated by index and returned on the final message.
func (c *Client) ChatStream(ctx context.Context, req ChatRequest, onDelta, onReasoning func(string)) (Message, error) {
	hr, err := c.newPost(ctx, "/chat/completions", struct {
		ChatRequest
		Stream bool `json:"stream"`
	}{req, true})
	if err != nil {
		return Message{}, err
	}
	resp, err := c.HTTP.Do(hr)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return Message{}, httpError("chat stream", resp)
	}
	var content strings.Builder
	calls := map[int]*ToolCall{}
	sc := bufio.NewScanner(resp.Body)
	sc.Buffer(make([]byte, 1<<20), 1<<22)
	for sc.Scan() {
		line := sc.Text()
		if !strings.HasPrefix(line, "data: ") {
			continue // SSE comments / keep-alives
		}
		data := strings.TrimPrefix(line, "data: ")
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					Reasoning string `json:"reasoning"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
			} `json:"choices"`
		}
		if json.Unmarshal([]byte(data), &chunk) != nil || len(chunk.Choices) == 0 {
			continue
		}
		d := chunk.Choices[0].Delta
		if d.Content != "" {
			content.WriteString(d.Content)
			if onDelta != nil {
				onDelta(d.Content)
			}
		}
		if d.Reasoning != "" && onReasoning != nil {
			onReasoning(d.Reasoning)
		}
		for _, tc := range d.ToolCalls {
			cur := calls[tc.Index]
			if cur == nil {
				cur = &ToolCall{Type: "function"}
				calls[tc.Index] = cur
			}
			if tc.ID != "" {
				cur.ID = tc.ID
			}
			cur.Function.Name += tc.Function.Name
			cur.Function.Arguments += tc.Function.Arguments
		}
	}
	if err := sc.Err(); err != nil {
		return Message{}, err
	}
	m := Message{Role: "assistant", Content: content.String()}
	for _, i := range slices.Sorted(maps.Keys(calls)) {
		m.ToolCalls = append(m.ToolCalls, *calls[i])
	}
	return m, nil
}
