package gemini

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/genai"
)

// ErrDisabled is returned when methods are called on a nil or unconfigured client.
var ErrDisabled = errors.New("gemini client is disabled")

// Client is a thin wrapper around google.golang.org/genai for the three
// model roles used by alwayson.
type Client struct {
	sdk    *genai.Client
	cfg    Config
	log    zerolog.Logger
	auth   string
	models Models
}

// Models is the resolved set of model IDs.
type Models struct {
	Decision string
	Fast     string
	Live     string
}

// Result is a text or JSON model response plus usage metadata.
type Result struct {
	Model string
	Text  string
	JSON  json.RawMessage
	Usage Usage
}

// Usage is token accounting from the API. Zero for some Decisions calls,
// which are documented as emitting no output tokens.
type Usage struct {
	PromptTokens    int32
	CandidateTokens int32
	TotalTokens     int32
}

// New builds a Gemini client. It contacts no models until a method is called,
// but NewClient may resolve credentials (ADC) for the Vertex backend.
func New(ctx context.Context, cfg Config, log zerolog.Logger) (*Client, error) {
	cfg = cfg.withDefaults()
	resolved, err := Resolve(cfg)
	if err != nil {
		return nil, err
	}
	sdk, err := genai.NewClient(ctx, resolved.Config)
	if err != nil {
		return nil, fmt.Errorf("creating gemini client: %w", err)
	}
	c := &Client{
		sdk:  sdk,
		cfg:  cfg,
		log:  log.With().Str("component", "gemini").Logger(),
		auth: resolved.Auth,
		models: Models{
			Decision: cfg.DecisionModel,
			Fast:     cfg.FastModel,
			Live:     cfg.LiveModel,
		},
	}
	evt := c.log.Info().
		Str("auth", resolved.Auth).
		Str("decisionModel", c.models.Decision).
		Str("fastModel", c.models.Fast).
		Str("liveModel", c.models.Live).
		Dur("timeout", cfg.Timeout).
		Str("apiVersion", resolved.Config.HTTPOptions.APIVersion)
	if resolved.Auth == AuthADC {
		evt = evt.Str("project", resolved.Project).Str("location", resolved.Location)
	}
	evt.Msg("gemini client ready")
	if resolved.Auth == AuthADC && strings.HasPrefix(c.models.Decision, "gemini-decision-") {
		c.log.Warn().Msg("gemini-decision-1 is documented as Gemini Developer API (v1beta) only, not Vertex AI")
	}
	return c, nil
}

// Auth returns the selected auth mode (apikey or adc), or empty if disabled.
func (c *Client) Auth() string {
	if c == nil {
		return ""
	}
	return c.auth
}

// SDK returns the underlying Gen AI client, or nil if c is disabled.
func (c *Client) SDK() *genai.Client {
	if c == nil {
		return nil
	}
	return c.sdk
}

// Models returns the configured model IDs.
func (c *Client) Models() Models {
	if c == nil {
		return Models{}
	}
	return c.models
}

func (c *Client) enabled() error {
	if c == nil || c.sdk == nil {
		return ErrDisabled
	}
	return nil
}

func (c *Client) withTimeout(ctx context.Context) (context.Context, context.CancelFunc) {
	d := c.cfg.Timeout
	if d <= 0 {
		d = 30 * time.Second
	}
	return context.WithTimeout(ctx, d)
}

// Decide asks the decision model to return structured JSON for prompt,
// with an optional system instruction and optional response schema.
//
// Officially, gemini-decision-1 is the Decisions API (client.Decisions.Create
// on v1beta), which returns calibrated probabilities for typed questions
// (noul / choice / score) rather than generated text. This method uses
// GenerateContent with ResponseMIMEType application/json so callers can
// request a JSON object. Use SDK().Decisions for the native Decisions API.
func (c *Client) Decide(ctx context.Context, system, prompt string, schema *genai.Schema) (*Result, error) {
	if err := c.enabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(prompt) == "" {
		return nil, fmt.Errorf("decide: prompt is required")
	}
	cfg := &genai.GenerateContentConfig{ResponseMIMEType: "application/json"}
	if strings.TrimSpace(system) != "" {
		cfg.SystemInstruction = &genai.Content{Parts: []*genai.Part{{Text: system}}}
	}
	if schema != nil {
		cfg.ResponseSchema = schema
	}
	return c.generate(ctx, c.models.Decision, prompt, cfg, true)
}

// Summarize uses the fast model (gemini-3.5-flash-lite) to summarize text.
func (c *Client) Summarize(ctx context.Context, text string) (*Result, error) {
	if err := c.enabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("summarize: text is required")
	}
	prompt := "Summarize the following text concisely.\n\n" + text
	return c.generate(ctx, c.models.Fast, prompt, nil, false)
}

// Classify uses the fast model to label text as structured JSON
// {"label": string, "reason": string}.
func (c *Client) Classify(ctx context.Context, text string) (*Result, error) {
	if err := c.enabled(); err != nil {
		return nil, err
	}
	if strings.TrimSpace(text) == "" {
		return nil, fmt.Errorf("classify: text is required")
	}
	schema := &genai.Schema{
		Type: genai.TypeObject,
		Properties: map[string]*genai.Schema{
			"label":  {Type: genai.TypeString},
			"reason": {Type: genai.TypeString},
		},
		Required: []string{"label", "reason"},
	}
	cfg := &genai.GenerateContentConfig{
		ResponseMIMEType: "application/json",
		ResponseSchema:   schema,
		SystemInstruction: &genai.Content{Parts: []*genai.Part{{
			Text: "Classify the input. Reply only with JSON object fields label and reason.",
		}}},
	}
	return c.generate(ctx, c.models.Fast, text, cfg, true)
}

func (c *Client) generate(ctx context.Context, model, prompt string, cfg *genai.GenerateContentConfig, expectJSON bool) (*Result, error) {
	ctx, cancel := c.withTimeout(ctx)
	defer cancel()
	start := time.Now()
	resp, err := c.sdk.Models.GenerateContent(ctx, model, genai.Text(prompt), cfg)
	latency := time.Since(start)
	if err != nil {
		c.log.Debug().Str("model", model).Dur("latency", latency).Err(err).Msg("generateContent failed")
		return nil, err
	}
	out := &Result{Model: model, Text: strings.TrimSpace(resp.Text()), Usage: usageFrom(resp)}
	if expectJSON && out.Text != "" {
		out.JSON = json.RawMessage(out.Text)
	}
	c.log.Debug().
		Str("model", model).
		Dur("latency", latency).
		Int32("promptTokens", out.Usage.PromptTokens).
		Int32("candidateTokens", out.Usage.CandidateTokens).
		Int32("totalTokens", out.Usage.TotalTokens).
		Msg("generateContent")
	return out, nil
}

func usageFrom(resp *genai.GenerateContentResponse) Usage {
	if resp == nil || resp.UsageMetadata == nil {
		return Usage{}
	}
	u := resp.UsageMetadata
	return Usage{
		PromptTokens:    u.PromptTokenCount,
		CandidateTokens: u.CandidatesTokenCount,
		TotalTokens:     u.TotalTokenCount,
	}
}

// ConnectLive opens a bidirectional Live API session on the live model.
// The underlying client must use API version v1beta (set in Resolve).
func (c *Client) ConnectLive(ctx context.Context, cfg *genai.LiveConnectConfig) (*LiveSession, error) {
	if err := c.enabled(); err != nil {
		return nil, err
	}
	start := time.Now()
	sess, err := c.sdk.Live.Connect(ctx, c.models.Live, cfg)
	if err != nil {
		c.log.Debug().Str("model", c.models.Live).Dur("latency", time.Since(start)).Err(err).Msg("live connect failed")
		return nil, err
	}
	c.log.Debug().Str("model", c.models.Live).Dur("latency", time.Since(start)).Msg("live connected")
	return &LiveSession{inner: sess, log: c.log, model: c.models.Live}, nil
}

// LiveSession is a bidirectional Live API connection.
type LiveSession struct {
	inner *genai.Session
	log   zerolog.Logger
	model string
}

// SendText sends a complete user turn.
func (s *LiveSession) SendText(text string) error {
	if s == nil || s.inner == nil {
		return ErrDisabled
	}
	turnComplete := true
	return s.inner.SendClientContent(genai.LiveClientContentInput{
		Turns:        []*genai.Content{{Parts: []*genai.Part{{Text: text}}}},
		TurnComplete: &turnComplete,
	})
}

// Receive blocks until the next server message.
func (s *LiveSession) Receive() (*genai.LiveServerMessage, error) {
	if s == nil || s.inner == nil {
		return nil, ErrDisabled
	}
	return s.inner.Receive()
}

// Close ends the session.
func (s *LiveSession) Close() error {
	if s == nil || s.inner == nil {
		return nil
	}
	return s.inner.Close()
}

// TextFromLiveMessage extracts concatenated text parts from a server message.
func TextFromLiveMessage(msg *genai.LiveServerMessage) string {
	if msg == nil || msg.ServerContent == nil || msg.ServerContent.ModelTurn == nil {
		return ""
	}
	var b strings.Builder
	for _, p := range msg.ServerContent.ModelTurn.Parts {
		if p != nil && p.Text != "" {
			b.WriteString(p.Text)
		}
	}
	return b.String()
}
