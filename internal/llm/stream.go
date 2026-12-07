package llm

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"sort"
	"strings"
)

// ChatStream is Chat with stream=true; onDelta receives content tokens as they arrive and
// onReasoning receives reasoning tokens (OpenRouter's delta.reasoning) when the model emits them.
// Callers that publish user-visible text should keep these separate from onDelta.
// Tool-call fragments are accumulated by index and returned on the final message.
func (c *Client) ChatStream(ctx context.Context, req ChatRequest, onDelta, onReasoning func(string)) (Message, error) {
	body, err := json.Marshal(struct {
		ChatRequest
		Stream bool `json:"stream"`
	}{req, true})
	if err != nil {
		return Message{}, err
	}
	hr, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Message{}, err
	}
	hr.Header.Set("Authorization", "Bearer "+c.Key)
	hr.Header.Set("Content-Type", "application/json")
	hr.Header.Set("X-Title", "weird-earth")
	resp, err := c.HTTP.Do(hr)
	if err != nil {
		return Message{}, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		b, _ := io.ReadAll(resp.Body)
		return Message{}, &HTTPError{Path: "chat stream", StatusCode: resp.StatusCode, Body: string(b), RetryAfterHeader: resp.Header.Get("Retry-After")}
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
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	m := Message{Role: "assistant", Content: content.String()}
	for _, i := range idx {
		m.ToolCalls = append(m.ToolCalls, *calls[i])
	}
	return m, nil
}
