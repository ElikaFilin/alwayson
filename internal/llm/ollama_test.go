package llm

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/triageagent-dev/alwayson/internal/usage"
)

func TestOllamaGenerateTranslatesTurnsToolsAndUsage(t *testing.T) {
	var got ollamaChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/chat" {
			t.Fatalf("request = %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{
			"model":"qwen-local:3b",
			"message":{"role":"assistant","content":"private draft reasoning</think>","tool_calls":[{"id":"call-current","function":{"name":"get_events","arguments":{"namespace":"alwayson-lab","limit":3}}}]},
			"prompt_eval_count":11,
			"eval_count":7
		}`))
	}))
	defer server.Close()

	tracker := usage.New(usage.Config{Location: time.UTC})
	model := Ollama{BaseURL: server.URL, HTTPClient: server.Client(), Tracker: tracker, Name: usage.ComponentChat, UsageModel: "ollama/test-qwen"}
	response, err := model.Generate(context.Background(), Request{
		Model:  "ollama/qwen-local:3b",
		System: "Be concise.",
		Turns: []Turn{
			{Role: "user", Text: "What is open?"},
			{Role: "model", Calls: []ToolCall{{ID: "prior", Name: "get_issues", Args: map[string]any{"status": "open"}}}},
			{Role: "tool", Results: []ToolResult{{ID: "prior", Name: "get_issues", Response: map[string]any{"total": 1}}}},
		},
		Tools: []ToolDecl{{Name: "get_events", Description: "List warning events.", Schema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}

	if got.Model != "qwen-local:3b" || got.Stream || got.Think {
		t.Fatalf("request model/stream = %+v", got)
	}
	if len(got.Messages) != 4 {
		t.Fatalf("messages = %+v", got.Messages)
	}
	if got.Messages[0].Role != "system" || got.Messages[0].Content != "Be concise." {
		t.Fatalf("system = %+v", got.Messages[0])
	}
	if got.Messages[1].Role != "user" || got.Messages[1].Content != "What is open?" {
		t.Fatalf("user = %+v", got.Messages[1])
	}
	if got.Messages[2].Role != "assistant" || len(got.Messages[2].ToolCalls) != 1 || got.Messages[2].ToolCalls[0].ID != "prior" || got.Messages[2].ToolCalls[0].Function.Name != "get_issues" {
		t.Fatalf("assistant tool call = %+v", got.Messages[2])
	}
	var toolResult map[string]any
	if err := json.Unmarshal([]byte(got.Messages[3].Content), &toolResult); err != nil {
		t.Fatal(err)
	}
	if got.Messages[3].Role != "tool" || got.Messages[3].ToolName != "get_issues" || !reflect.DeepEqual(toolResult, map[string]any{"total": float64(1)}) {
		t.Fatalf("tool result = %+v (%v)", got.Messages[3], toolResult)
	}
	if len(got.Tools) != 1 || got.Tools[0].Type != "function" || got.Tools[0].Function.Name != "get_events" {
		t.Fatalf("tools = %+v", got.Tools)
	}
	if response.Model != "qwen-local:3b" || response.Text != "" || len(response.Calls) != 1 {
		t.Fatalf("response = %+v", response)
	}
	call := response.Calls[0]
	if call.ID != "call-current" || call.Name != "get_events" || !reflect.DeepEqual(call.Args, map[string]any{"namespace": "alwayson-lab", "limit": float64(3)}) {
		t.Fatalf("tool call = %+v", call)
	}

	snapshot := tracker.Snapshot()
	if len(snapshot.Models) != 1 || snapshot.Models[0].Model != "ollama/test-qwen" {
		t.Fatalf("usage models = %+v", snapshot.Models)
	}
	component := snapshot.Models[0].Components[0]
	if component.Component != usage.ComponentChat || component.Requests != 1 || component.Input != 11 || component.Output != 7 || component.Tokens != 18 {
		t.Fatalf("usage component = %+v", component)
	}
}

func TestStripOllamaThinking(t *testing.T) {
	tests := map[string]struct {
		content string
		want    string
	}{
		"standard thinking tags": {
			content: "<think>private draft</think>final answer",
			want:    "final answer",
		},
		"closing tag without opening tag": {
			content: "private draft</think>\n\nfinal answer",
			want:    "final answer",
		},
		"unfinished thinking": {
			content: "<think>private draft",
			want:    "",
		},
		"ordinary answer": {
			content: "  ready  ",
			want:    "ready",
		},
	}
	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			if got := stripOllamaThinking(tt.content); got != tt.want {
				t.Fatalf("stripOllamaThinking(%q) = %q, want %q", tt.content, got, tt.want)
			}
		})
	}
}

func TestOllamaResponseRejectsThinkingOnlyAnswer(t *testing.T) {
	_, err := ollamaResponse(&ollamaChatResponse{
		Message: ollamaResponseMessage{Role: "assistant", Content: "<think>private draft"},
	}, "qwen-local:3b")
	if err == nil || err.Error() != "Ollama returned no final answer" {
		t.Fatalf("err = %v", err)
	}
}

func TestOllamaGenerateRetriesTransientHTTPFailure(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if calls.Add(1) == 1 {
			http.Error(w, `{"error":"temporary"}`, http.StatusServiceUnavailable)
			return
		}
		_, _ = w.Write([]byte(`{"model":"qwen-local:3b","message":{"role":"assistant","content":"ready"}}`))
	}))
	defer server.Close()

	model := Ollama{BaseURL: server.URL, HTTPClient: server.Client(), Backoff: time.Millisecond}
	response, err := model.Generate(context.Background(), Request{Model: "qwen-local:3b", Turns: []Turn{{Role: "user", Text: "hello"}}})
	if err != nil {
		t.Fatal(err)
	}
	if calls.Load() != 2 || response.Text != "ready" {
		t.Fatalf("calls=%d response=%+v", calls.Load(), response)
	}
}

func TestOllamaGenerateGuidesForcedToolSelection(t *testing.T) {
	var got ollamaChatRequest
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		_, _ = w.Write([]byte(`{"model":"qwen-local:3b","message":{"role":"assistant","tool_calls":[{"function":{"name":"submit_reflection","arguments":{"health_summary":"stable"}}}]}}`))
	}))
	defer server.Close()

	response, err := (Ollama{BaseURL: server.URL, HTTPClient: server.Client()}).Generate(context.Background(), Request{
		Model:     "qwen-local:3b",
		System:    "Review the workspace.",
		ForceTool: "submit_reflection",
		Tools:     []ToolDecl{{Name: "submit_reflection", Schema: map[string]any{"type": "object"}}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Messages) != 1 || !strings.Contains(got.Messages[0].Content, "must call the submit_reflection tool now") {
		t.Fatalf("system prompt = %+v", got.Messages)
	}
	if len(response.Calls) != 1 || response.Calls[0].Name != "submit_reflection" {
		t.Fatalf("response = %+v", response)
	}
}

func TestOllamaGenerateRejectsInvalidToolArguments(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"model":"qwen-local:3b","message":{"role":"assistant","tool_calls":[{"function":{"name":"get_events","arguments":["not","an","object"]}}]}}`))
	}))
	defer server.Close()

	model := Ollama{BaseURL: server.URL, HTTPClient: server.Client(), Retries: -1}
	if _, err := model.Generate(context.Background(), Request{Model: "qwen-local:3b", Turns: []Turn{{Role: "user", Text: "hello"}}}); err == nil {
		t.Fatal("expected invalid tool arguments to fail")
	}
}
