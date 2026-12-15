// Package llm is a minimal OpenAI-compatible client (OpenRouter by default):
// chat completions with tools + images, and embeddings.
package llm

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"syscall"
	"time"
)

type Client struct {
	BaseURL string
	Key     string
	HTTP    *http.Client
}

type HTTPError struct {
	Path             string
	StatusCode       int
	Body             string
	RetryAfterHeader string
}

func (e *HTTPError) Error() string {
	return fmt.Sprintf("%s HTTP %d: %.300s", e.Path, e.StatusCode, e.Body)
}

func (e *HTTPError) Retryable() bool {
	return e.StatusCode == http.StatusRequestTimeout || e.StatusCode == http.StatusTooManyRequests || e.StatusCode >= 500 && e.StatusCode <= 599
}

func (e *HTTPError) RetryAfter() string { return e.RetryAfterHeader }

// Retryable reports transient HTTP and transport errors that may succeed on retry.
func Retryable(err error) bool {
	var status interface{ Retryable() bool }
	if errors.As(err, &status) {
		return status.Retryable()
	}
	if errors.Is(err, context.Canceled) {
		return false
	}
	var netErr net.Error
	return errors.As(err, &netErr) && netErr.Timeout() ||
		errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) ||
		errors.Is(err, syscall.ECONNRESET) || errors.Is(err, syscall.ECONNREFUSED) || errors.Is(err, syscall.EPIPE)
}

func NewOpenRouter(key string) *Client {
	return &Client{BaseURL: "https://openrouter.ai/api/v1", Key: key, HTTP: &http.Client{Timeout: 90 * time.Second}}
}

// Message content is either a string or []Part.
type Message struct {
	Role             string     `json:"role"`
	Content          any        `json:"content"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
	FinishReason     string     `json:"finish_reason,omitempty"`
	CompletionTokens int        `json:"completion_tokens,omitempty"`
	ReasoningTokens  int        `json:"reasoning_tokens,omitempty"`
}

type Part struct {
	Type     string    `json:"type"`
	Text     string    `json:"text,omitempty"`
	ImageURL *ImageURL `json:"image_url,omitempty"`
}

type ImageURL struct {
	URL string `json:"url"`
}

type ToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type Tool struct {
	Type     string       `json:"type"`
	Function ToolFunction `json:"function"`
}

type ToolFunction struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Parameters  Schema `json:"parameters"`
}

// JPEGPart wraps image bytes as a data-URL image part.
func JPEGPart(img []byte) Part {
	return Part{Type: "image_url", ImageURL: &ImageURL{URL: "data:image/jpeg;base64," + base64.StdEncoding.EncodeToString(img)}}
}

// newPost builds an authenticated JSON POST to path.
func (c *Client) newPost(ctx context.Context, path string, in any) (*http.Request, error) {
	body, err := json.Marshal(in)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.BaseURL+path, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Authorization", "Bearer "+c.Key)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Title", "weird-earth")
	return req, nil
}

// httpError reads a non-200 reply into an *HTTPError labelled with path.
func httpError(path string, resp *http.Response) *HTTPError {
	b, _ := io.ReadAll(resp.Body)
	return &HTTPError{Path: path, StatusCode: resp.StatusCode, Body: string(b), RetryAfterHeader: resp.Header.Get("Retry-After")}
}

func (c *Client) post(ctx context.Context, path string, in, out any) error {
	req, err := c.newPost(ctx, path, in)
	if err != nil {
		return err
	}
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return httpError(path, resp)
	}
	b, _ := io.ReadAll(resp.Body)
	return json.Unmarshal(b, out)
}

type ChatRequest struct {
	Model          string          `json:"model"`
	Messages       []Message       `json:"messages"`
	Tools          []Tool          `json:"tools,omitempty"`
	MaxTokens      int             `json:"max_tokens,omitempty"`
	Temperature    *float64        `json:"temperature,omitempty"`
	ResponseFormat *ResponseFormat `json:"response_format,omitempty"`
	Reasoning      *Reasoning      `json:"reasoning,omitempty"` // OpenRouter unified reasoning control
}

// ResponseFormat is the chat response_format object, e.g. {"type": "json_object"}.
type ResponseFormat struct {
	Type string `json:"type"`
}

// Reasoning is OpenRouter's unified reasoning control.
type Reasoning struct {
	Enabled bool `json:"enabled"`
}

// ReasoningOff disables provider reasoning tokens.
func ReasoningOff() *Reasoning { return &Reasoning{Enabled: false} }

// Chat returns the first choice's message.
func (c *Client) Chat(ctx context.Context, req ChatRequest) (Message, error) {
	var out struct {
		Choices []struct {
			Message struct {
				Role      string     `json:"role"`
				Content   *string    `json:"content"`
				ToolCalls []ToolCall `json:"tool_calls"`
			} `json:"message"`
			FinishReason string `json:"finish_reason"`
		} `json:"choices"`
		Usage struct {
			CompletionTokens  int `json:"completion_tokens"`
			CompletionDetails struct {
				ReasoningTokens int `json:"reasoning_tokens"`
			} `json:"completion_tokens_details"`
		} `json:"usage"`
	}
	if err := c.post(ctx, "/chat/completions", req, &out); err != nil {
		return Message{}, err
	}
	if len(out.Choices) == 0 {
		return Message{}, fmt.Errorf("chat: no choices")
	}
	m := out.Choices[0].Message
	content := ""
	if m.Content != nil {
		content = *m.Content
	}
	return Message{
		Role: "assistant", Content: content, ToolCalls: m.ToolCalls,
		FinishReason: out.Choices[0].FinishReason, CompletionTokens: out.Usage.CompletionTokens,
		ReasoningTokens: out.Usage.CompletionDetails.ReasoningTokens,
	}, nil
}

type embedRequest struct {
	Model string `json:"model"`
	Input string `json:"input"`
}

// Embed returns one embedding vector.
func (c *Client) Embed(ctx context.Context, model, text string) ([]float32, error) {
	var out struct {
		Data []struct {
			Embedding []float32 `json:"embedding"`
		} `json:"data"`
	}
	if err := c.post(ctx, "/embeddings", embedRequest{Model: model, Input: text}, &out); err != nil {
		return nil, err
	}
	if len(out.Data) == 0 {
		return nil, fmt.Errorf("embeddings: empty response")
	}
	return out.Data[0].Embedding, nil
}
