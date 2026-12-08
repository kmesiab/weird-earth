package vision

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/kmesiab/weird-earth/internal/llm"
)

func TestLLMPerceiverDisablesReasoningAndParsesContent(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Reasoning map[string]any `json:"reasoning"`
			MaxTokens int            `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.Reasoning["enabled"] != false {
			t.Errorf("reasoning config = %#v; want reasoning disabled", req.Reasoning)
		}
		if req.MaxTokens != 2048 {
			t.Errorf("max_tokens = %d; want configured value 2048", req.MaxTokens)
		}
		if err := json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": map[string]any{
			"content": `{"description":"A street.","proper_nouns":[],"objects":["car"]}`,
		}}}}); err != nil {
			t.Error(err)
		}
	}))
	defer server.Close()

	client := llm.NewOpenRouter("test")
	client.BaseURL = server.URL
	client.HTTP = server.Client()
	got, err := (&LLMPerceiver{C: client, Model: "provider/vision-model", MaxTokens: 2048}).Perceive(context.Background(), []byte("jpeg"))
	if err != nil {
		t.Fatal(err)
	}
	if got.Description != "A street." || len(got.Objects) != 1 || got.Objects[0] != "car" {
		t.Fatalf("perception = %+v", got)
	}
}

func TestLLMPerceiverDefaultsTokenBudget(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			MaxTokens int `json:"max_tokens"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			t.Error(err)
		}
		if req.MaxTokens != 4096 {
			t.Errorf("max_tokens = %d; want default value 4096", req.MaxTokens)
		}
		_, _ = w.Write([]byte(`{"choices":[{"message":{"content":"{\"description\":\"A street.\",\"proper_nouns\":[],\"objects\":[\"car\"]}"}}]}`))
	}))
	defer server.Close()
	client := llm.NewOpenRouter("test")
	client.BaseURL, client.HTTP = server.URL, server.Client()
	if _, err := (&LLMPerceiver{C: client, Model: "provider/vision-model"}).Perceive(context.Background(), []byte("jpeg")); err != nil {
		t.Fatal(err)
	}
}

func TestLLMPerceiverExplainsEmptyModelOutput(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"choices":[{"finish_reason":"length","message":{"content":""}}],"usage":{"completion_tokens":8192,"completion_tokens_details":{"reasoning_tokens":8192}}}`))
	}))
	defer server.Close()
	client := llm.NewOpenRouter("test")
	client.BaseURL, client.HTTP = server.URL, server.Client()
	_, err := (&LLMPerceiver{C: client, Model: "provider/vision-model", MaxTokens: 4096}).Perceive(context.Background(), []byte("jpeg"))
	if err == nil || !strings.Contains(err.Error(), "finish_reason=\"length\"") || !strings.Contains(err.Error(), "reasoning_tokens=8192") {
		t.Fatalf("expected token-budget diagnostic, got %v", err)
	}
}

func TestParseRaw(t *testing.T) {
	p, err := ParseRaw("```json\n" + `{"description":" A street. ","proper_nouns":[{"entity":"MODI","type":"Business"},{"entity":"modi","type":"x"},{"entity":" ","type":""}],"objects":["Tree","tree"," taxi "]}` + "\n```")
	if err != nil {
		t.Fatal(err)
	}
	if p.Description != "A street." || len(p.ProperNouns) != 1 || p.ProperNouns[0].Type != "business" {
		t.Fatalf("bad parse: %+v", p)
	}
	if len(p.Objects) != 2 || p.Objects[0] != "tree" || p.Objects[1] != "taxi" {
		t.Fatalf("objects: %v", p.Objects)
	}
}

func TestHashEmbedderSimilarity(t *testing.T) {
	e := HashEmbedder{D: 256}
	a, _ := e.Embed(context.Background(), "red house with a mural")
	b, _ := e.Embed(context.Background(), "a red house mural")
	c, _ := e.Embed(context.Background(), "vending machine in snow")
	if cos(a, b) <= cos(a, c) {
		t.Fatalf("expected related texts closer: %v vs %v", cos(a, b), cos(a, c))
	}
}

func cos(a, b []float32) float64 {
	var s float64
	for i := range a {
		s += float64(a[i] * b[i])
	}
	return s
}
