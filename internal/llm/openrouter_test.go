package llm

import (
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kmesiab/weird-earth/internal/retry"
	"github.com/kmesiab/weird-earth/internal/retryhttp"
)

func TestOpenRouter_RequestJSON(t *testing.T) {
	tests := []struct {
		name, path, request, response string
		call                          func(*testing.T, *Client)
	}{
		{
			name: "chat controls and empty tool schema", path: "/chat/completions",
			request:  `{"model":"vision","messages":[{"role":"user","content":"describe this"}],"reasoning":{"enabled":false},"response_format":{"type":"json_object"},"tools":[{"type":"function","function":{"name":"look","description":"Inspect","parameters":{"type":"object","properties":{}}}}]}`,
			response: `{"choices":[{"message":{"content":"a red door"}}]}`,
			call: func(t *testing.T, c *Client) {
				msg, err := c.Chat(t.Context(), ChatRequest{
					Model:          "vision",
					Messages:       []Message{{Role: "user", Content: "describe this"}},
					Reasoning:      ReasoningOff(),
					ResponseFormat: &ResponseFormat{Type: "json_object"},
					Tools: []Tool{{Type: "function", Function: ToolFunction{
						Name: "look", Description: "Inspect", Parameters: ObjectSchema(nil),
					}}},
				})
				if err != nil || msg.Content != "a red door" {
					t.Fatalf("Chat = %+v, %v", msg, err)
				}
			},
		},
		{
			name: "embedding sends visual text verbatim", path: "/embeddings",
			request:  `{"model":"embed","input":"VISUAL: café\nOBJECTS: door"}`,
			response: `{"data":[{"embedding":[0.25,-0.5]}]}`,
			call: func(t *testing.T, c *Client) {
				got, err := c.Embed(t.Context(), "embed", "VISUAL: café\nOBJECTS: door")
				if err != nil || !reflect.DeepEqual(got, []float32{0.25, -0.5}) {
					t.Fatalf("Embed = %v, %v", got, err)
				}
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var want any
			if err := json.Unmarshal([]byte(tt.request), &want); err != nil {
				t.Fatal(err)
			}
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.Method != http.MethodPost || r.URL.Path != "/api/v1"+tt.path {
					t.Errorf("request = %s %s, want POST /api/v1%s", r.Method, r.URL.Path, tt.path)
				}
				for name, want := range map[string]string{
					"Authorization": "Bearer test-key", "Content-Type": "application/json", "X-Title": "weird-earth",
				} {
					if got := r.Header.Get(name); got != want {
						t.Errorf("%s = %q, want %q", name, got, want)
					}
				}
				var got any
				if err := json.NewDecoder(r.Body).Decode(&got); err != nil || !reflect.DeepEqual(got, want) {
					t.Errorf("request body = %v, %v; want %v", got, err, want)
				}
				io.WriteString(w, tt.response)
			}))
			t.Cleanup(srv.Close)
			tt.call(t, &Client{BaseURL: srv.URL + "/api/v1", Key: "test-key", HTTP: srv.Client()})
		})
	}
}

func TestOpenRouter_HTTPErrorForChatAndStream(t *testing.T) {
	tests := []struct {
		name, label string
		call        func(*testing.T, *Client) (Message, error)
	}{
		{
			name: "chat", label: "/chat/completions",
			call: func(t *testing.T, c *Client) (Message, error) {
				return c.Chat(t.Context(), ChatRequest{Model: "test"})
			},
		},
		{
			name: "stream", label: "chat stream",
			call: func(t *testing.T, c *Client) (Message, error) {
				return c.ChatStream(t.Context(), ChatRequest{Model: "test"}, func(text string) {
					t.Errorf("received content on HTTP failure: %q", text)
				}, nil)
			},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Retry-After", "7")
				w.WriteHeader(http.StatusTooManyRequests)
				io.WriteString(w, "provider throttled request")
			}))
			t.Cleanup(srv.Close)
			_, err := tt.call(t, &Client{BaseURL: srv.URL, HTTP: srv.Client()})
			var got *HTTPError
			if !errors.As(err, &got) {
				t.Fatalf("error = %v, want *HTTPError", err)
			}
			if got.Path != tt.label || got.StatusCode != http.StatusTooManyRequests ||
				got.Body != "provider throttled request" || got.RetryAfter() != "7" || !Retryable(err) {
				t.Fatalf("HTTP error lost provider details: %+v", got)
			}
		})
	}
}

func TestOpenRouterExhaustedRetriesPreserveHTTPError(t *testing.T) {
	var calls int
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.WriteHeader(http.StatusBadGateway)
		io.WriteString(w, "upstream unavailable")
	}))
	t.Cleanup(srv.Close)
	c := &Client{
		BaseURL: srv.URL,
		HTTP: &http.Client{Transport: &retryhttp.Transport{
			Config: retry.Config{MaxRetries: 2, BaseDelay: time.Millisecond, MaxDelay: time.Second},
		}},
	}
	_, err := c.Chat(t.Context(), ChatRequest{Model: "test"})
	var got *HTTPError
	if !errors.As(err, &got) {
		t.Fatalf("error = %v; want HTTPError", err)
	}
	if calls != 3 || got.StatusCode != http.StatusBadGateway || got.Body != "upstream unavailable" || !got.RetryExhausted || Retryable(err) {
		t.Fatalf("calls=%d error=%+v retryable=%t; want final 502 preserved and not retried by outer layer", calls, got, Retryable(err))
	}
}

func TestChatStream_ReturnsFragmentedCallsInIndexOrder(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct{ Stream bool }
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil || !request.Stream {
			t.Errorf("streaming request = %+v, %v", request, err)
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, `: keepalive

data: {"choices":[{"delta":{"content":"One ","reasoning":"private","tool_calls":[{"index":2,"id":"second","function":{"name":"look","arguments":"{}"}}]}}]}

data: {"choices":[{"delta":{"tool_calls":[{"index":0,"id":"first","function":{"name":"go_","arguments":"{\"distance\":"}}]}}]}

data: {"choices":[{"delta":{"content":"step","tool_calls":[{"index":0,"function":{"name":"forward","arguments":"10}"}}]}}]}

data: [DONE]

data: {"choices":[{"delta":{"content":"ignored"}}]}

`)
	}))
	t.Cleanup(srv.Close)
	c := &Client{BaseURL: srv.URL, HTTP: srv.Client()}
	var content, reasoning strings.Builder
	got, err := c.ChatStream(t.Context(), ChatRequest{Model: "test"}, func(s string) {
		content.WriteString(s)
	}, func(s string) {
		reasoning.WriteString(s)
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Content != "One step" || content.String() != "One step" || reasoning.String() != "private" {
		t.Fatalf("message content = %q; streamed content = %q; reasoning = %q", got.Content, content.String(), reasoning.String())
	}
	if len(got.ToolCalls) != 2 {
		t.Fatalf("tool calls = %+v, want two", got.ToolCalls)
	}
	first, second := got.ToolCalls[0], got.ToolCalls[1]
	if first.ID != "first" || first.Function.Name != "go_forward" || first.Function.Arguments != `{"distance":10}` ||
		second.ID != "second" || second.Function.Name != "look" || second.Function.Arguments != "{}" {
		t.Fatalf("tool calls were not assembled in index order: %+v", got.ToolCalls)
	}
}
