package llm

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"github.com/triageagent-dev/alwayson/internal/usage"
)

// DefaultOllamaURL is the endpoint exposed by a local Ollama installation.
const DefaultOllamaURL = "http://127.0.0.1:11434"

const ollamaMaxResponseBytes = 16 << 20

// Ollama implements LLM through Ollama's native, local /api/chat endpoint.
// It supports the same turn and tool-call contract as Gemini, so chat can
// continue its normal model -> tool -> model loop without a cloud provider.
type Ollama struct {
	BaseURL    string
	HTTPClient *http.Client
	Timeout    time.Duration
	Retries    int            // retries on transient HTTP failures; zero defaults to one
	Backoff    time.Duration  // delay before a retry; defaults to two seconds
	Log        zerolog.Logger // per-turn latency at debug
	Name       string         // usage component and log component, normally chat
	Tracker    *usage.Tracker
	UsageModel string // tracker label; defaults to ollama/<model>
}

// Generate implements LLM.
func (o Ollama) Generate(ctx context.Context, req Request) (Response, error) {
	model := ollamaModelName(req.Model)
	if model == "" {
		return Response{}, fmt.Errorf("model is not set")
	}
	endpoint, err := o.endpoint()
	if err != nil {
		return Response{}, err
	}
	body, err := json.Marshal(ollamaRequest(req, model))
	if err != nil {
		return Response{}, fmt.Errorf("encode Ollama chat request: %w", err)
	}

	component := firstNonEmpty(strings.TrimSpace(o.Name), usage.ComponentChat)
	usageModel := strings.TrimSpace(o.UsageModel)
	if usageModel == "" {
		usageModel = ollamaUsageModel(model)
	}
	if o.Tracker != nil {
		if err := o.Tracker.Allow(usageModel, component); err != nil {
			return Response{}, err
		}
	}

	retries := o.Retries
	if retries == 0 {
		retries = 1
	}
	backoff := o.Backoff
	if backoff <= 0 {
		backoff = 2 * time.Second
	}

	for attempt := 0; ; attempt++ {
		deadline, hasDeadline := ctx.Deadline()
		timeout := CallTimeout(time.Now(), deadline, hasDeadline, o.Timeout)
		if timeout <= 0 {
			return Response{}, context.DeadlineExceeded
		}
		callCtx, cancel := context.WithTimeout(ctx, timeout)
		started := time.Now()
		response, callErr := o.call(callCtx, endpoint, body)
		cancel()
		latency := time.Since(started)
		o.recordUsage(usageModel, component, response, latency, callErr)

		event := o.Log.Debug().Str("component", component).Str("model", model).Int("attempt", attempt+1).
			Dur("timeout", timeout).Int64("latency_ms", latency.Milliseconds())
		if callErr == nil {
			event = event.Int64("promptTokens", response.PromptEvalCount).Int64("totalTokens", response.PromptEvalCount+response.EvalCount)
			event.Msg("model turn")
			return ollamaResponse(response, model)
		}
		event.Err(callErr).Msg("model turn failed")
		if attempt >= retries || !Retryable(callErr) || ctx.Err() != nil {
			return Response{}, callErr
		}
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) < backoff+minRetryBudget {
			return Response{}, callErr
		}
		select {
		case <-ctx.Done():
			return Response{}, callErr
		case <-time.After(backoff):
		}
	}
}

func (o Ollama) endpoint() (string, error) {
	base := strings.TrimSpace(o.BaseURL)
	if base == "" {
		base = DefaultOllamaURL
	}
	u, err := url.Parse(base)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("invalid Ollama URL %q", base)
	}
	path := strings.TrimRight(u.Path, "/")
	switch path {
	case "", "/":
		u.Path = "/api/chat"
	case "/api", "/api/chat":
		u.Path = "/api/chat"
	default:
		u.Path = path + "/api/chat"
	}
	return u.String(), nil
}

func (o Ollama) call(ctx context.Context, endpoint string, body []byte) (*ollamaChatResponse, error) {
	httpClient := o.HTTPClient
	if httpClient == nil {
		httpClient = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, fmt.Errorf("create Ollama request: %w", err)
	}
	req.Header.Set("Accept", "application/json")
	req.Header.Set("Content-Type", "application/json")
	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, fmt.Errorf("call Ollama: %w", err)
	}
	defer resp.Body.Close()

	responseBody, err := io.ReadAll(io.LimitReader(resp.Body, ollamaMaxResponseBytes+1))
	if err != nil {
		return nil, fmt.Errorf("read Ollama response: %w", err)
	}
	if len(responseBody) > ollamaMaxResponseBytes {
		return nil, fmt.Errorf("Ollama response exceeds %d bytes", ollamaMaxResponseBytes)
	}
	if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
		return nil, ollamaError(resp.StatusCode, responseBody)
	}
	var out ollamaChatResponse
	if err := json.Unmarshal(responseBody, &out); err != nil {
		return nil, fmt.Errorf("decode Ollama response: %w", err)
	}
	return &out, nil
}

func (o Ollama) recordUsage(model, component string, response *ollamaChatResponse, latency time.Duration, callErr error) {
	if o.Tracker == nil {
		return
	}
	event := usage.Event{Model: model, Component: component, Latency: latency, Err: callErr != nil}
	if response != nil {
		event.Input = response.PromptEvalCount
		event.Output = response.EvalCount
		event.Tokens = response.PromptEvalCount + response.EvalCount
	}
	o.Tracker.Record(event)
}

func ollamaRequest(req Request, model string) ollamaChatRequest {
	messages := make([]ollamaMessage, 0, len(req.Turns)+1)
	if system := strings.TrimSpace(req.System); system != "" {
		if force := strings.TrimSpace(req.ForceTool); force != "" {
			system += "\n\nYou must call the " + force + " tool now. Do not reply with prose or call another tool."
		}
		messages = append(messages, ollamaMessage{Role: "system", Content: system})
	} else if force := strings.TrimSpace(req.ForceTool); force != "" {
		messages = append(messages, ollamaMessage{Role: "system", Content: "You must call the " + force + " tool now. Do not reply with prose or call another tool."})
	}
	for _, turn := range req.Turns {
		switch turn.Role {
		case "model", "assistant":
			calls := make([]ollamaToolCall, 0, len(turn.Calls))
			for _, call := range turn.Calls {
				name := strings.TrimSpace(call.Name)
				if name == "" {
					continue
				}
				args := call.Args
				if args == nil {
					args = map[string]any{}
				}
				calls = append(calls, ollamaToolCall{ID: strings.TrimSpace(call.ID), Function: ollamaToolCallFunction{Name: name, Arguments: args}})
			}
			if text := strings.TrimSpace(turn.Text); text != "" || len(calls) > 0 {
				messages = append(messages, ollamaMessage{Role: "assistant", Content: strings.TrimSpace(turn.Text), ToolCalls: calls})
			}
		case "tool":
			for _, result := range turn.Results {
				body, err := json.Marshal(result.Response)
				if err != nil {
					body = []byte(`{"error":"could not encode tool response"}`)
				}
				messages = append(messages, ollamaMessage{Role: "tool", Content: string(body), ToolName: strings.TrimSpace(result.Name)})
			}
		default:
			if text := strings.TrimSpace(turn.Text); text != "" {
				messages = append(messages, ollamaMessage{Role: "user", Content: text})
			}
		}
	}

	tools := make([]ollamaTool, 0, len(req.Tools))
	for _, decl := range req.Tools {
		name := strings.TrimSpace(decl.Name)
		if name == "" {
			continue
		}
		parameters := decl.Schema
		if parameters == nil {
			parameters = map[string]any{"type": "object"}
		}
		tools = append(tools, ollamaTool{
			Type: "function",
			Function: ollamaToolDefinition{
				Name:        name,
				Description: strings.TrimSpace(decl.Description),
				Parameters:  parameters,
			},
		})
	}
	return ollamaChatRequest{Model: model, Messages: messages, Tools: tools, Stream: false, Think: false}
}

func ollamaResponse(response *ollamaChatResponse, fallbackModel string) (Response, error) {
	if response == nil {
		return Response{}, fmt.Errorf("Ollama returned no response")
	}
	message := response.Message
	if strings.TrimSpace(message.Role) == "" && strings.TrimSpace(message.Content) == "" && len(message.ToolCalls) == 0 {
		return Response{}, fmt.Errorf("Ollama returned no message")
	}
	message.Content = stripOllamaThinking(message.Content)
	if message.Content == "" && len(message.ToolCalls) == 0 {
		return Response{}, fmt.Errorf("Ollama returned no final answer")
	}
	out := Response{
		Text:  message.Content,
		Raw:   message,
		Model: firstNonEmpty(strings.TrimSpace(response.Model), fallbackModel),
	}
	for index, call := range message.ToolCalls {
		name := strings.TrimSpace(call.Function.Name)
		if name == "" {
			return Response{}, fmt.Errorf("Ollama returned a tool call without a name")
		}
		args, err := ollamaArguments(call.Function.Arguments)
		if err != nil {
			return Response{}, fmt.Errorf("decode arguments for Ollama tool %q: %w", name, err)
		}
		id := strings.TrimSpace(call.ID)
		if id == "" {
			id = fmt.Sprintf("ollama-%d", index+1)
		}
		out.Calls = append(out.Calls, ToolCall{
			ID:   id,
			Name: name,
			Args: args,
		})
	}
	return out, nil
}

// stripOllamaThinking is a defensive fallback for local models that return
// draft reasoning in content despite a think:false request. Ollama tool calls
// are independent of content, so this leaves function calling unchanged.
func stripOllamaThinking(content string) string {
	content = strings.TrimSpace(content)
	if end := strings.LastIndex(content, "</think>"); end >= 0 {
		return strings.TrimSpace(content[end+len("</think>"):])
	}
	if strings.HasPrefix(content, "<think>") {
		return ""
	}
	return content
}

func ollamaArguments(raw json.RawMessage) (map[string]any, error) {
	if len(raw) == 0 || strings.TrimSpace(string(raw)) == "null" {
		return map[string]any{}, nil
	}
	var args map[string]any
	if err := json.Unmarshal(raw, &args); err == nil && args != nil {
		return args, nil
	}
	var encoded string
	if err := json.Unmarshal(raw, &encoded); err != nil {
		return nil, fmt.Errorf("want an object")
	}
	if err := json.Unmarshal([]byte(encoded), &args); err != nil || args == nil {
		return nil, fmt.Errorf("want an object")
	}
	return args, nil
}

func ollamaModelName(model string) string {
	return strings.TrimPrefix(strings.TrimSpace(model), "ollama/")
}

func ollamaUsageModel(model string) string {
	return "ollama/" + ollamaModelName(model)
}

type ollamaChatRequest struct {
	Model    string          `json:"model"`
	Messages []ollamaMessage `json:"messages"`
	Tools    []ollamaTool    `json:"tools,omitempty"`
	Stream   bool            `json:"stream"`
	Think    bool            `json:"think"`
}

type ollamaMessage struct {
	Role      string           `json:"role"`
	Content   string           `json:"content"`
	ToolName  string           `json:"tool_name,omitempty"`
	ToolCalls []ollamaToolCall `json:"tool_calls,omitempty"`
}

type ollamaTool struct {
	Type     string               `json:"type"`
	Function ollamaToolDefinition `json:"function"`
}

type ollamaToolDefinition struct {
	Name        string `json:"name"`
	Description string `json:"description,omitempty"`
	Parameters  any    `json:"parameters"`
}

type ollamaToolCall struct {
	ID       string                 `json:"id,omitempty"`
	Function ollamaToolCallFunction `json:"function"`
}

type ollamaToolCallFunction struct {
	Name      string         `json:"name"`
	Arguments map[string]any `json:"arguments"`
}

type ollamaChatResponse struct {
	Model           string                `json:"model"`
	Message         ollamaResponseMessage `json:"message"`
	PromptEvalCount int64                 `json:"prompt_eval_count"`
	EvalCount       int64                 `json:"eval_count"`
}

type ollamaResponseMessage struct {
	Role      string                   `json:"role"`
	Content   string                   `json:"content"`
	ToolCalls []ollamaResponseToolCall `json:"tool_calls"`
}

type ollamaResponseToolCall struct {
	ID       string                     `json:"id"`
	Function ollamaResponseToolFunction `json:"function"`
}

type ollamaResponseToolFunction struct {
	Name      string          `json:"name"`
	Arguments json.RawMessage `json:"arguments"`
}

type ollamaHTTPError struct {
	StatusCode int
	Message    string
}

func (e *ollamaHTTPError) Error() string {
	if strings.TrimSpace(e.Message) == "" {
		return fmt.Sprintf("Error %d", e.StatusCode)
	}
	return fmt.Sprintf("Error %d, Message: %s", e.StatusCode, e.Message)
}

func ollamaError(status int, body []byte) error {
	var response struct {
		Error string `json:"error"`
	}
	_ = json.Unmarshal(body, &response)
	message := strings.TrimSpace(response.Error)
	if message == "" {
		message = strings.TrimSpace(string(body))
	}
	if message == "" {
		message = http.StatusText(status)
	}
	return &ollamaHTTPError{StatusCode: status, Message: message}
}
