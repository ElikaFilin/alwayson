package config

import (
	"flag"
	"fmt"
	"strings"
	"time"
)

// Config holds process flags for alwayson.
type Config struct {
	Kubeconfig          string
	Context             string
	Master              string
	Namespace           string
	Resync              time.Duration
	LogLevel            string
	LogFormat           string
	SkipInfo            bool
	Dedup               bool
	DedupWindow         time.Duration
	DedupMaxKeys        int
	Gemini              bool
	GeminiAuth          string
	GeminiProject       string
	GeminiLocation      string
	GeminiDecisionModel string
	GeminiFastModel     string
	GeminiLiveModel     string
	GeminiTimeout       time.Duration
	MCPServers          []MCPServer
	MCPHeaders          []MCPHeader
	MCPListen           string
	XRayServer          string
	XRayMap             string
	XRayMemoryMap       string
	Workspace           string
	ThresholdWarning    float64
	ThresholdCritical   float64
	DecisionsSeverity   bool
	DecisionTimeout     time.Duration
	QPS                 float64
	Burst               int
}

// Default returns flag defaults. An empty Kubeconfig means "use the KUBECONFIG
// env var if set, otherwise ~/.kube/config". In-cluster config is used only
// when no kubeconfig file is found.
func Default() Config {
	return Config{
		Resync:              0,
		LogLevel:            "info",
		LogFormat:           "console",
		SkipInfo:            true,
		Dedup:               true,
		DedupWindow:         5 * time.Minute,
		DedupMaxKeys:        10000,
		Gemini:              false,
		GeminiAuth:          "auto",
		GeminiLocation:      "global",
		GeminiDecisionModel: "gemini-decision-1",
		GeminiFastModel:     "gemini-3.5-flash-lite",
		GeminiLiveModel:     "gemini-3.8-live",
		GeminiTimeout:       30 * time.Second,
		XRayServer:          "xray",
		XRayMemoryMap:       "session",
		ThresholdWarning:    0.2,
		ThresholdCritical:   0.5,
		DecisionsSeverity:   true,
		DecisionTimeout:     20 * time.Second,
		QPS:                 50,
		Burst:               100,
	}
}

// AddFlags registers flags on fs.
func (c *Config) AddFlags(fs *flag.FlagSet) {
	fs.StringVar(&c.Kubeconfig, "kubeconfig", c.Kubeconfig,
		"Path to a kubeconfig file. Defaults to $KUBECONFIG or ~/.kube/config. If no file is found, in-cluster config is used.")
	fs.StringVar(&c.Context, "context", c.Context,
		"Kubeconfig context to use. Defaults to the current-context.")
	fs.StringVar(&c.Master, "master", c.Master,
		"Optional Kubernetes API server URL, overriding the value in the selected context.")
	fs.StringVar(&c.Namespace, "namespace", c.Namespace,
		"Namespace to watch. Empty (default) watches Events in all namespaces.")
	fs.DurationVar(&c.Resync, "resync", c.Resync,
		"Informer resync period. 0 disables periodic resync (default).")
	fs.StringVar(&c.LogLevel, "log-level", c.LogLevel,
		"Log level: trace, debug, info, warn, or error.")
	fs.StringVar(&c.LogFormat, "log-format", c.LogFormat,
		"Log format: json or console.")
	fs.BoolVar(&c.SkipInfo, "skip-info", c.SkipInfo,
		"Skip logging events that would be written at info level (Normal event adds). Warning events and controller lifecycle logs are still written. Normal update/delete logs stay at debug and still follow --log-level.")
	fs.BoolVar(&c.Dedup, "dedup", c.Dedup,
		"Deduplicate repeated Events that share type, reason, involved object, note, and reporting controller. The first occurrence is logged; later adds/updates in --dedup-window are suppressed and summarized.")
	fs.DurationVar(&c.DedupWindow, "dedup-window", c.DedupWindow,
		"Window for Event deduplication. After it expires, a summary line is logged for any suppressed repeats.")
	fs.IntVar(&c.DedupMaxKeys, "dedup-max-keys", c.DedupMaxKeys,
		"Maximum number of Event keys to track for deduplication. Idle keys older than twice --dedup-window are dropped; if the cap is hit, the least recently updated keys are evicted.")
	fs.BoolVar(&c.Gemini, "gemini", c.Gemini,
		"Enable the Gemini client at startup. Required for the EventAnalyzer decision loop (decisions.severity). Auth is --gemini-auth (auto, apikey, or adc).")
	fs.StringVar(&c.GeminiAuth, "gemini-auth", c.GeminiAuth,
		"Gemini auth: auto (default; GEMINI_API_KEY if set, otherwise ADC), apikey (GEMINI_API_KEY, Developer API), or adc (gcloud application-default credentials, Vertex AI).")
	fs.StringVar(&c.GeminiProject, "gemini-project", c.GeminiProject,
		"Google Cloud project for ADC/Vertex. Defaults to $GOOGLE_CLOUD_PROJECT, then the current gcloud project.")
	fs.StringVar(&c.GeminiLocation, "gemini-location", c.GeminiLocation,
		"Vertex AI location for ADC auth. Defaults to global (use us-central1 if a model requires a regional endpoint).")
	fs.StringVar(&c.GeminiDecisionModel, "gemini-decision-model", c.GeminiDecisionModel,
		"Model ID for Decide (default gemini-decision-1, Decisions API).")
	fs.StringVar(&c.GeminiFastModel, "gemini-fast-model", c.GeminiFastModel,
		"Model ID for Summarize/Classify (default gemini-3.5-flash-lite).")
	fs.StringVar(&c.GeminiLiveModel, "gemini-live-model", c.GeminiLiveModel,
		"Model ID for Live sessions (default gemini-3.8-live).")
	fs.DurationVar(&c.GeminiTimeout, "gemini-timeout", c.GeminiTimeout,
		"Timeout for each Gemini request (default 30s).")
	fs.Var((*mcpServerList)(&c.MCPServers), "mcp-server",
		"Upstream MCP server to call, repeatable. Format name=url (Streamable HTTP) or name=cmd:command args (stdio). A URL with an empty path gets /mcp appended.")
	fs.Var((*mcpHeaderList)(&c.MCPHeaders), "mcp-header",
		"Extra HTTP header for an upstream MCP server, repeatable. Format name:Key=Value. A bearer token can also come from MCP_<NAME>_TOKEN.")
	fs.StringVar(&c.MCPListen, "mcp-listen", c.MCPListen,
		"Listen address for the alwayson MCP server (Streamable HTTP at /mcp). Empty (default) disables it. Example: :8090.")
	fs.StringVar(&c.XRayServer, "xray-server", c.XRayServer,
		"Name of the --mcp-server that exposes x-ray tools (search_graph, remember, recall, ...). Default xray. The ingest pipeline is enabled only when this name is configured as an --mcp-server.")
	fs.StringVar(&c.XRayMap, "xray-map", c.XRayMap,
		"x-ray graph map to search for services (search_graph map parameter). Empty (default) omits map and searches the server default. Example: trial-triage-services. get_graph_node does not send map; the qn already starts with the map name.")
	fs.StringVar(&c.XRayMemoryMap, "xray-memory-map", c.XRayMemoryMap,
		"x-ray map used to look up saved history before remember (search_graph map, default session). recall does not send map. Service details still use --xray-map.")
	fs.StringVar(&c.Workspace, "workspace", c.Workspace,
		"Workspace name used as the decisions.severity config key and on remembered issues. Defaults to the kube context.")
	fs.Float64Var(&c.ThresholdWarning, "threshold-warning", c.ThresholdWarning,
		"Blast-radius lower bound for a warning issue (default 0.2). Blast in [warning, critical) opens a warning issue; below this the event is only remembered.")
	fs.Float64Var(&c.ThresholdCritical, "threshold-critical", c.ThresholdCritical,
		"Blast-radius lower bound for a critical issue (default 0.5, inclusive).")
	fs.BoolVar(&c.DecisionsSeverity, "decisions-severity", c.DecisionsSeverity,
		"Run the decision model (gemini-decision-1) on new issues (decisions.severity). On by default. If off, Gemini is disabled, the call fails, or it exceeds --decision-timeout, the starting severity stays.")
	fs.DurationVar(&c.DecisionTimeout, "decision-timeout", c.DecisionTimeout,
		"Timeout for a decision-model call (default 20s). On timeout the starting severity stays.")
	fs.Float64Var(&c.QPS, "qps", c.QPS,
		"Maximum queries per second to the API server.")
	fs.IntVar(&c.Burst, "burst", c.Burst,
		"Burst size for API server rate limiting.")
}

// Validate checks flag values that can be rejected without talking to a cluster.
func (c *Config) Validate() error {
	if err := ParseLogLevel(c.LogLevel); err != nil {
		return err
	}
	switch strings.ToLower(c.LogFormat) {
	case "json", "console":
	default:
		return fmt.Errorf("invalid --log-format %q (want json or console)", c.LogFormat)
	}
	if c.QPS < 0 {
		return fmt.Errorf("invalid --qps %v (must be >= 0)", c.QPS)
	}
	if c.Burst < 0 {
		return fmt.Errorf("invalid --burst %d (must be >= 0)", c.Burst)
	}
	if c.Resync < 0 {
		return fmt.Errorf("invalid --resync %s (must be >= 0)", c.Resync)
	}
	if c.DedupWindow < 0 {
		return fmt.Errorf("invalid --dedup-window %s (must be >= 0)", c.DedupWindow)
	}
	if c.DedupMaxKeys < 0 {
		return fmt.Errorf("invalid --dedup-max-keys %d (must be >= 0)", c.DedupMaxKeys)
	}
	switch strings.ToLower(strings.TrimSpace(c.GeminiAuth)) {
	case "", "auto", "apikey", "adc":
	default:
		return fmt.Errorf("invalid --gemini-auth %q (want auto, apikey, or adc)", c.GeminiAuth)
	}
	if c.GeminiTimeout < 0 {
		return fmt.Errorf("invalid --gemini-timeout %s (must be >= 0)", c.GeminiTimeout)
	}
	if c.DecisionTimeout < 0 {
		return fmt.Errorf("invalid --decision-timeout %s (must be >= 0)", c.DecisionTimeout)
	}
	if c.ThresholdWarning < 0 || c.ThresholdWarning > 1 {
		return fmt.Errorf("invalid --threshold-warning %v (must be in [0,1])", c.ThresholdWarning)
	}
	if c.ThresholdCritical < 0 || c.ThresholdCritical > 1 {
		return fmt.Errorf("invalid --threshold-critical %v (must be in [0,1])", c.ThresholdCritical)
	}
	if c.ThresholdWarning > c.ThresholdCritical {
		return fmt.Errorf("invalid thresholds: --threshold-warning %v must be <= --threshold-critical %v", c.ThresholdWarning, c.ThresholdCritical)
	}
	if strings.TrimSpace(c.XRayServer) == "" {
		c.XRayServer = "xray"
	}
	seen := make(map[string]struct{}, len(c.MCPServers))
	for _, s := range c.MCPServers {
		if _, ok := seen[s.Name]; ok {
			return fmt.Errorf("duplicate --mcp-server name %q", s.Name)
		}
		seen[s.Name] = struct{}{}
	}
	return nil
}

// ParseLogLevel accepts the levels advertised in --log-level help.
func ParseLogLevel(level string) error {
	switch strings.ToLower(strings.TrimSpace(level)) {
	case "trace", "debug", "info", "warn", "error":
		return nil
	default:
		return fmt.Errorf("invalid --log-level %q (want trace, debug, info, warn, or error)", level)
	}
}

// XRayConfigured reports whether --xray-server matches a configured --mcp-server.
func (c Config) XRayConfigured() bool {
	name := strings.TrimSpace(c.XRayServer)
	if name == "" {
		name = "xray"
	}
	for _, s := range c.MCPServers {
		if s.Name == name {
			return true
		}
	}
	return false
}
