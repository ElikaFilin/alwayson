package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/triageagent-dev/alwayson/internal/analyzer"
	"github.com/triageagent-dev/alwayson/internal/config"
	"github.com/triageagent-dev/alwayson/internal/controller"
	"github.com/triageagent-dev/alwayson/internal/gemini"
	"github.com/triageagent-dev/alwayson/internal/kube"
	"github.com/triageagent-dev/alwayson/internal/logger"
	mcpclient "github.com/triageagent-dev/alwayson/internal/mcp/client"
	mcpserver "github.com/triageagent-dev/alwayson/internal/mcp/server"
	"github.com/triageagent-dev/alwayson/internal/version"
	"github.com/triageagent-dev/alwayson/internal/xray"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintf(os.Stderr, "alwayson: %v\n", err)
		os.Exit(1)
	}
}

func run() error {
	cfg := config.Default()
	fs := flag.NewFlagSet(os.Args[0], flag.ExitOnError)
	cfg.AddFlags(fs)
	if err := fs.Parse(os.Args[1:]); err != nil {
		return err
	}
	if err := cfg.Validate(); err != nil {
		return err
	}

	log, err := logger.New(cfg.LogLevel, cfg.LogFormat)
	if err != nil {
		return err
	}

	restCfg, cluster, err := kube.LoadRESTConfig(kube.Options{
		Kubeconfig: cfg.Kubeconfig,
		Context:    cfg.Context,
		Master:     cfg.Master,
		QPS:        float32(cfg.QPS),
		Burst:      cfg.Burst,
	})
	if err != nil {
		return err
	}

	ns := cfg.Namespace
	if ns == "" {
		ns = "all"
	}
	source := cluster.Kubeconfig
	if cluster.InCluster {
		source = "in-cluster"
	}
	log.Info().
		Str("context", cluster.Context).
		Str("server", cluster.Server).
		Str("kubeconfig", source).
		Str("namespace", ns).
		Dur("resync", cfg.Resync).
		Bool("skipInfo", cfg.SkipInfo).
		Bool("dedup", cfg.Dedup).
		Dur("dedupWindow", cfg.DedupWindow).
		Int("dedupMaxKeys", cfg.DedupMaxKeys).
		Bool("gemini", cfg.Gemini).
		Str("geminiAuth", cfg.GeminiAuth).
		Int("mcpServers", len(cfg.MCPServers)).
		Str("mcpListen", cfg.MCPListen).
		Str("version", version.Version).
		Float32("qps", restCfg.QPS).
		Int("burst", restCfg.Burst).
		Msg("connected to cluster")

	client, err := kube.NewClientset(restCfg)
	if err != nil {
		return err
	}

	var gem *gemini.Client
	if cfg.Gemini {
		gem, err = gemini.New(context.Background(), gemini.Config{
			Auth:          cfg.GeminiAuth,
			Project:       cfg.GeminiProject,
			Location:      cfg.GeminiLocation,
			DecisionModel: cfg.GeminiDecisionModel,
			FastModel:     cfg.GeminiFastModel,
			LiveModel:     cfg.GeminiLiveModel,
			Timeout:       cfg.GeminiTimeout,
		}, log)
		if err != nil {
			return err
		}
	}

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	var mcpMgr *mcpclient.Manager
	if len(cfg.MCPServers) > 0 {
		mcpMgr = mcpclient.Connect(ctx, cfg.MCPClientSpecs(), log)
		defer func() {
			if err := mcpMgr.Close(); err != nil {
				log.Warn().Err(err).Msg("mcp client close")
			}
		}()
	}

	if cfg.MCPListen != "" {
		info := version.Current(cluster.Context, cluster.Server)
		srv := mcpserver.New(cfg.MCPListen, info, log)
		if err := srv.Start(ctx); err != nil {
			return fmt.Errorf("mcp listen %s: %w", cfg.MCPListen, err)
		}
	}

	workspace := cfg.Workspace
	if workspace == "" {
		workspace = cluster.Context
	}

	var warningHandler controller.WarningHandler
	xrayName := cfg.XRayServer
	if xrayName == "" {
		xrayName = "xray"
	}
	xrayConfigured := cfg.XRayConfigured()
	xrayConnected := mcpMgr != nil && mcpMgr.HasServer(xrayName)
	decisionsOn := cfg.DecisionsSeverity && cfg.Gemini && gem != nil
	pipelineOn := xrayConfigured && xrayConnected

	log.Info().
		Bool("pipeline", pipelineOn).
		Bool("xrayConfigured", xrayConfigured).
		Bool("xrayConnected", xrayConnected).
		Str("xrayServer", xrayName).
		Str("xrayMap", cfg.XRayMap).
		Str("xrayMemoryMap", cfg.XRayMemoryMap).
		Str("workspace", workspace).
		Bool("decisions.severity", decisionsOn).
		Bool("decisions.flag", cfg.DecisionsSeverity).
		Bool("gemini", cfg.Gemini).
		Float64("thresholdWarning", cfg.ThresholdWarning).
		Float64("thresholdCritical", cfg.ThresholdCritical).
		Dur("decisionTimeout", cfg.DecisionTimeout).
		Msg("event pipeline")

	var an *analyzer.Analyzer
	if pipelineOn {
		xr := xray.New(mcpMgr, xrayName, log).WithMap(cfg.XRayMap).WithMemoryMap(cfg.XRayMemoryMap)
		if err := xr.DiscoverTools(ctx); err != nil {
			log.Warn().Err(err).Str("server", xrayName).Msg("x-ray tool schema discovery failed; using documented argument names")
		}
		var decider analyzer.Decider
		if decisionsOn {
			decider = &analyzer.GeminiDecider{Client: gem}
		} else if cfg.DecisionsSeverity && !cfg.Gemini {
			log.Info().Msg("decisions.severity is on but --gemini is off; starting severity will be kept")
		}
		an = analyzer.New(analyzer.Options{
			Memory:            analyzer.Adapter{Client: xr},
			Decider:           decider,
			Workspace:         workspace,
			ThresholdWarning:  cfg.ThresholdWarning,
			ThresholdCritical: cfg.ThresholdCritical,
			DecisionsEnabled:  decisionsOn,
			DecisionTimeout:   cfg.DecisionTimeout,
		}, log)
		an.Start(ctx)
		defer an.Stop()
		warningHandler = an
	} else if xrayConfigured && !xrayConnected {
		log.Warn().Str("server", xrayName).Msg("x-ray is configured but not connected; ingest disabled, logging only")
	}

	ctrl := controller.New(client, controller.Options{
		Namespace:      cfg.Namespace,
		Resync:         cfg.Resync,
		SkipInfo:       cfg.SkipInfo,
		Dedup:          cfg.Dedup,
		DedupWindow:    cfg.DedupWindow,
		DedupMaxKeys:   cfg.DedupMaxKeys,
		Gemini:         gem,
		MCP:            mcpMgr,
		WarningHandler: warningHandler,
	}, log)

	return ctrl.Run(ctx)
}
