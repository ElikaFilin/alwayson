package main

import (
	"context"
	"flag"
	"fmt"
	"os"
	"os/signal"
	"syscall"

	"github.com/triageagent-dev/alwayson/internal/config"
	"github.com/triageagent-dev/alwayson/internal/controller"
	"github.com/triageagent-dev/alwayson/internal/gemini"
	"github.com/triageagent-dev/alwayson/internal/kube"
	"github.com/triageagent-dev/alwayson/internal/logger"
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

	ctrl := controller.New(client, controller.Options{
		Namespace:    cfg.Namespace,
		Resync:       cfg.Resync,
		SkipInfo:     cfg.SkipInfo,
		Dedup:        cfg.Dedup,
		DedupWindow:  cfg.DedupWindow,
		DedupMaxKeys: cfg.DedupMaxKeys,
		Gemini:       gem,
	}, log)

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	return ctrl.Run(ctx)
}
