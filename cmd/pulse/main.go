// Command pulse is a lightweight uptime and TLS certificate monitor
// that exposes its results as Prometheus metrics.
//
// Every Go program starts in package "main" with a func main().
// Code under cmd/<name>/ is the convention for buildable binaries.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/rootofpower/pulse/internal/config"
	"github.com/rootofpower/pulse/internal/metrics"
	"github.com/rootofpower/pulse/internal/probe"
)

// shutdownTimeout bounds how long we wait for in-flight HTTP requests on exit.
const shutdownTimeout = 5 * time.Second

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
	listenAddr := flag.String("listen", ":8080", "address for the /metrics and /healthz HTTP server")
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

	m := metrics.New(version)

	// Listen before starting anything else, so "port already in use" fails
	// fast with a clear error instead of happening in the background.
	var lc net.ListenConfig
	ln, err := lc.Listen(ctx, "tcp", *listenAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", *listenAddr, err)
	}

	srv := &http.Server{
		Handler: newMux(m),
		// Guards against clients that open a connection and send headers
		// very slowly (the "Slowloris" attack).
		ReadHeaderTimeout: 5 * time.Second,
	}

	// A buffered channel with room for one value, so the goroutine never blocks on send.
	serverErr := make(chan error, 1)
	go func() {
		// Serve blocks until Shutdown is called, then returns http.ErrServerClosed.
		if err := srv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
			serverErr <- err
			stop() // the server died, so stop probing too
		}
	}()

	slog.Info("starting pulse",
		"version", version,
		"config", *configPath,
		"targets", len(cfg.Targets),
		"listen", ln.Addr().String(),
	)

	// Run blocks until ctx is cancelled and every probe goroutine has exited.
	probe.Run(ctx, probe.New(), cfg.Targets, func(r probe.Result) {
		m.Record(r)
		logResult(r)
	})

	slog.Info("shutting down")

	// Use a fresh context here: ctx is already cancelled, and Shutdown needs
	// a live one to wait for open requests.
	shutdownCtx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		return fmt.Errorf("shutdown http server: %w", err)
	}

	// A non-blocking receive: select with a default branch.
	select {
	case err := <-serverErr:
		return fmt.Errorf("http server: %w", err)
	default:
		return nil
	}
}

// newMux wires up the HTTP routes. Since Go 1.22 the standard library router
// supports methods and wildcards in patterns, such as "GET /metrics".
func newMux(m *metrics.Metrics) *http.ServeMux {
	mux := http.NewServeMux()
	mux.Handle("GET /metrics", m.Handler())
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte("ok\n"))
	})
	return mux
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
		// String() gives "130ms" in both formats; JSON would otherwise log raw nanoseconds.
		"duration", r.Duration.Round(time.Millisecond).String(),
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
