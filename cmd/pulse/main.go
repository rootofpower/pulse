// Command pulse is a lightweight uptime and TLS certificate monitor
// that exposes its results as Prometheus metrics.
//
// Every Go program starts in package "main" with a func main().
// Code under cmd/<name>/ is the convention for buildable binaries.
package main

import (
	"context"
	"flag"
	"fmt"
	"log/slog"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rootofpower/pulse/internal/config"
	"github.com/rootofpower/pulse/internal/probe"
)

// version is overwritten at build time:
//
//	go build -ldflags "-X main.version=v1.0.0" ./cmd/pulse
var version = "dev"

func main() {
	// Keep main tiny: all the logic lives in run(), which returns an error.
	// That makes the exit path explicit and leaves one place that calls os.Exit.
	if err := run(); err != nil {
		slog.Error("fatal", "err", err)
		os.Exit(1)
	}
}

func run() error {
	// flag.String returns a *string. The value is filled in by flag.Parse().
	configPath := flag.String("config", "config.yaml", "path to the YAML config file")
	logFormat := flag.String("log-format", "text", "log format: text or json")
	showVersion := flag.Bool("version", false, "print version and exit")
	flag.Parse()

	if *showVersion {
		fmt.Println("pulse", version)
		return nil
	}

	logger, err := newLogger(*logFormat)
	if err != nil {
		return err
	}
	slog.SetDefault(logger)

	cfg, err := config.Load(*configPath)
	if err != nil {
		return err
	}

	// ctx is cancelled on Ctrl+C (SIGINT) or SIGTERM. SIGTERM is what Docker
	// and Kubernetes send when they stop a container.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	slog.Info("starting pulse", "version", version, "config", *configPath, "targets", len(cfg.Targets))

	// Run blocks until ctx is cancelled and every probe goroutine has exited.
	probe.Run(ctx, probe.New(), cfg.Targets, logResult)

	slog.Info("shutting down")
	return nil
}

// newLogger builds a structured logger. slog writes key=value pairs (text)
// or JSON objects, which log systems like Loki or ELK can parse.
func newLogger(format string) (*slog.Logger, error) {
	switch format {
	case "text":
		return slog.New(slog.NewTextHandler(os.Stderr, nil)), nil
	case "json":
		return slog.New(slog.NewJSONHandler(os.Stderr, nil)), nil
	default:
		return nil, fmt.Errorf("unknown log format %q (want text or json)", format)
	}
}

// logResult prints one line per probe.
func logResult(r probe.Result) {
	// []any is a slice that can hold values of any type: here, alternating keys and values.
	attrs := []any{
		"target", r.Target,
		"status", r.StatusCode,
		"duration", r.Duration.Round(time.Millisecond),
	}
	if !r.CertExpiry.IsZero() {
		daysLeft := int(time.Until(r.CertExpiry).Hours() / 24)
		attrs = append(attrs, "cert_days_left", daysLeft)
	}

	if r.Success {
		slog.Info("probe ok", attrs...) // the ... spreads the slice into separate arguments
		return
	}
	attrs = append(attrs, "err", r.Err)
	slog.Warn("probe failed", attrs...)
}
