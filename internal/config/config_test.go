package config

import (
	"flag"
	"testing"
	"time"
)

func TestDefaultFlags(t *testing.T) {
	c := Default()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	c.AddFlags(fs)
	if err := fs.Parse(nil); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.LogLevel != "info" || c.LogFormat != "console" {
		t.Fatalf("defaults: level=%s format=%s", c.LogLevel, c.LogFormat)
	}
	if c.Resync != 0 {
		t.Fatalf("resync default = %s, want 0", c.Resync)
	}
	if !c.SkipInfo {
		t.Fatal("SkipInfo default = false, want true")
	}
	if !c.Dedup {
		t.Fatal("Dedup default = false, want true")
	}
	if c.DedupWindow != 5*time.Minute {
		t.Fatalf("DedupWindow default = %s, want 5m", c.DedupWindow)
	}
	if c.DedupMaxKeys != 10000 {
		t.Fatalf("DedupMaxKeys default = %d, want 10000", c.DedupMaxKeys)
	}
	if c.Gemini {
		t.Fatal("Gemini default = true, want false")
	}
	if c.GeminiAuth != "auto" || c.GeminiLocation != "global" {
		t.Fatalf("gemini auth defaults: auth=%s location=%s", c.GeminiAuth, c.GeminiLocation)
	}
	if c.GeminiDecisionModel != "gemini-decision-1" || c.GeminiFastModel != "gemini-3.5-flash-lite" || c.GeminiLiveModel != "gemini-3.8-live" {
		t.Fatalf("gemini model defaults: decision=%s fast=%s live=%s", c.GeminiDecisionModel, c.GeminiFastModel, c.GeminiLiveModel)
	}
	if c.GeminiTimeout != 30*time.Second {
		t.Fatalf("GeminiTimeout default = %s, want 30s", c.GeminiTimeout)
	}
}

func TestParseFlags(t *testing.T) {
	c := Default()
	fs := flag.NewFlagSet("test", flag.ContinueOnError)
	c.AddFlags(fs)
	args := []string{
		"--kubeconfig=/tmp/cfg",
		"--context=trial",
		"--namespace=default",
		"--resync=10m",
		"--log-level=debug",
		"--log-format=json",
		"--qps=25",
		"--burst=50",
		"--master=https://k8s.example",
		"--skip-info=false",
		"--dedup=false",
		"--dedup-window=1m",
		"--dedup-max-keys=50",
		"--gemini",
		"--gemini-auth=adc",
		"--gemini-project=my-proj",
		"--gemini-location=us-central1",
		"--gemini-decision-model=gemini-decision-1",
		"--gemini-fast-model=gemini-3.5-flash-lite",
		"--gemini-live-model=gemini-3.8-live",
		"--gemini-timeout=15s",
	}
	if err := fs.Parse(args); err != nil {
		t.Fatal(err)
	}
	if err := c.Validate(); err != nil {
		t.Fatal(err)
	}
	if c.Kubeconfig != "/tmp/cfg" || c.Context != "trial" || c.Namespace != "default" {
		t.Fatalf("unexpected identity flags: %+v", c)
	}
	if c.Resync != 10*time.Minute {
		t.Fatalf("resync = %s", c.Resync)
	}
	if c.LogLevel != "debug" || c.LogFormat != "json" {
		t.Fatalf("log flags: %s %s", c.LogLevel, c.LogFormat)
	}
	if c.QPS != 25 || c.Burst != 50 || c.Master != "https://k8s.example" {
		t.Fatalf("client flags: %+v", c)
	}
	if c.SkipInfo {
		t.Fatal("SkipInfo = true, want false")
	}
	if c.Dedup {
		t.Fatal("Dedup = true, want false")
	}
	if c.DedupWindow != time.Minute {
		t.Fatalf("DedupWindow = %s, want 1m", c.DedupWindow)
	}
	if c.DedupMaxKeys != 50 {
		t.Fatalf("DedupMaxKeys = %d, want 50", c.DedupMaxKeys)
	}
	if !c.Gemini || c.GeminiAuth != "adc" || c.GeminiProject != "my-proj" || c.GeminiLocation != "us-central1" {
		t.Fatalf("gemini flags: %+v", c)
	}
	if c.GeminiTimeout != 15*time.Second {
		t.Fatalf("GeminiTimeout = %s, want 15s", c.GeminiTimeout)
	}
}

func TestValidateRejectsBadValues(t *testing.T) {
	c := Default()
	c.LogLevel = "verbose"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid log-level to fail")
	}
	c = Default()
	c.LogFormat = "text"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid log-format to fail")
	}
	c = Default()
	c.DedupWindow = -time.Second
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid dedup-window to fail")
	}
	c = Default()
	c.DedupMaxKeys = -1
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid dedup-max-keys to fail")
	}
	c = Default()
	c.GeminiAuth = "oauth"
	if err := c.Validate(); err == nil {
		t.Fatal("expected invalid gemini-auth to fail")
	}
}
