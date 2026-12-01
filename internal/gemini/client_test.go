package gemini

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"google.golang.org/genai"
)

func TestAPIKeyFromEnv(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "from-gemini")
	t.Setenv("GOOGLE_API_KEY", "from-google")
	got := APIKeyFromEnv()
	if got != "from-gemini" {
		t.Fatal("expected GEMINI_API_KEY only; GOOGLE_API_KEY must be ignored")
	}
	t.Setenv("GEMINI_API_KEY", "")
	if APIKeyFromEnv() != "" {
		t.Fatal("empty GEMINI_API_KEY should yield no key, even if GOOGLE_API_KEY is set")
	}
}

func TestResolveAutoPrefersAPIKey(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "test-key")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "should-not-use")
	res, err := Resolve(Config{Auth: AuthAuto})
	if err != nil {
		t.Fatal(err)
	}
	if res.Auth != AuthAPIKey {
		t.Fatalf("auth = %q, want apikey", res.Auth)
	}
	if res.Config.Backend != genai.BackendGeminiAPI {
		t.Fatalf("backend = %v, want BackendGeminiAPI", res.Config.Backend)
	}
	if res.Config.APIKey != "test-key" {
		t.Fatal("API key was not copied into ClientConfig")
	}
	if res.Config.HTTPOptions.APIVersion != "v1beta" {
		t.Fatalf("APIVersion = %q, want v1beta", res.Config.HTTPOptions.APIVersion)
	}
}

func TestResolveAPIKeyRequiresEnv(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	_, err := Resolve(Config{Auth: AuthAPIKey})
	if err == nil {
		t.Fatal("expected error when GEMINI_API_KEY is unset")
	}
}

func TestResolveADCUsesFlagProject(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "ignored-when-adc")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "from-env")
	old := lookupGcloudProject
	lookupGcloudProject = func() string { return "from-gcloud" }
	t.Cleanup(func() { lookupGcloudProject = old })

	res, err := Resolve(Config{Auth: AuthADC, Project: "from-flag"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Auth != AuthADC {
		t.Fatalf("auth = %q, want adc", res.Auth)
	}
	if res.Config.Backend != genai.BackendVertexAI {
		t.Fatalf("backend = %v, want BackendVertexAI", res.Config.Backend)
	}
	if res.Project != "from-flag" || res.Config.Project != "from-flag" {
		t.Fatalf("project = %q, want from-flag", res.Project)
	}
	if res.Location != "global" || res.Config.Location != "global" {
		t.Fatalf("location = %q, want global", res.Location)
	}
	if res.Config.APIKey != "" {
		t.Fatal("adc config should not set an API key")
	}
}

func TestResolveADCUsesEnvThenGcloud(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "from-env")
	old := lookupGcloudProject
	lookupGcloudProject = func() string { return "from-gcloud" }
	t.Cleanup(func() { lookupGcloudProject = old })

	res, err := Resolve(Config{Auth: AuthAuto})
	if err != nil {
		t.Fatal(err)
	}
	if res.Auth != AuthADC || res.Project != "from-env" {
		t.Fatalf("got auth=%s project=%s, want adc/from-env", res.Auth, res.Project)
	}

	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	res, err = Resolve(Config{Auth: AuthADC})
	if err != nil {
		t.Fatal(err)
	}
	if res.Project != "from-gcloud" {
		t.Fatalf("project = %q, want from-gcloud", res.Project)
	}
}

func TestResolveADCRequiresProject(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	t.Setenv("GOOGLE_CLOUD_PROJECT", "")
	old := lookupGcloudProject
	lookupGcloudProject = func() string { return "" }
	t.Cleanup(func() { lookupGcloudProject = old })
	_, err := Resolve(Config{Auth: AuthADC})
	if err == nil {
		t.Fatal("expected error when no project can be resolved")
	}
}

func TestResolveADCHonorsLocation(t *testing.T) {
	t.Setenv("GEMINI_API_KEY", "")
	res, err := Resolve(Config{Auth: AuthADC, Project: "p", Location: "us-central1"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Location != "us-central1" {
		t.Fatalf("location = %q, want us-central1", res.Location)
	}
}

func TestResolveUnknownAuth(t *testing.T) {
	_, err := Resolve(Config{Auth: "oauth", APIKey: "x"})
	if err == nil {
		t.Fatal("expected unknown auth error")
	}
}

func TestNilClientMethods(t *testing.T) {
	var c *Client
	ctx := context.Background()
	if _, err := c.Decide(ctx, "", "prompt", nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Decide: %v", err)
	}
	if _, err := c.Summarize(ctx, "text"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Summarize: %v", err)
	}
	if _, err := c.Classify(ctx, "text"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("Classify: %v", err)
	}
	if _, err := c.ConnectLive(ctx, nil); !errors.Is(err, ErrDisabled) {
		t.Fatalf("ConnectLive: %v", err)
	}
	if c.SDK() != nil || c.Auth() != "" {
		t.Fatal("SDK/Auth on nil client should be empty")
	}
	var s *LiveSession
	if err := s.SendText("hi"); !errors.Is(err, ErrDisabled) {
		t.Fatalf("SendText: %v", err)
	}
	if err := s.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}
}

func TestDefaultModels(t *testing.T) {
	cfg := (Config{}).withDefaults()
	if cfg.DecisionModel != "gemini-decision-1" || cfg.FastModel != "gemini-3.5-flash-lite" || cfg.LiveModel != "gemini-3.8-live" {
		t.Fatalf("defaults: %+v", cfg)
	}
	if cfg.Timeout != 30*time.Second || cfg.Location != "global" || cfg.Auth != AuthAuto {
		t.Fatalf("defaults: %+v", cfg)
	}
}

func TestSmokeFlashLite(t *testing.T) {
	if APIKeyFromEnv() == "" {
		t.Skip("GEMINI_API_KEY not set")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	c, err := New(ctx, Config{Auth: AuthAPIKey, FastModel: "gemini-3.5-flash-lite", Timeout: 30 * time.Second}, zerolog.Nop())
	if err != nil {
		t.Fatalf("New: %v", err)
	}
	res, err := c.Summarize(ctx, "Say ok.")
	if err != nil {
		t.Fatalf("Summarize: %v", err)
	}
	if strings.TrimSpace(res.Text) == "" {
		t.Fatal("empty model response")
	}
}
