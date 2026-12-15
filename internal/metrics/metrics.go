// Package metrics exposes probe results as Prometheus metrics.
package metrics

import (
	"net/http"
	"runtime"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"

	"github.com/rootofpower/pulse/internal/probe"
)

const namespace = "pulse"

// Metrics holds every Prometheus collector pulse exports.
//
// A "Vec" is a family of metrics split by labels: one time series
// per target, e.g. pulse_probe_up{target="github"}.
type Metrics struct {
	registry   *prometheus.Registry
	up         *prometheus.GaugeVec
	duration   *prometheus.HistogramVec
	statusCode *prometheus.GaugeVec
	certExpiry *prometheus.GaugeVec
	probes     *prometheus.CounterVec
}

// New creates the collectors and registers them on a private registry.
//
// A private registry (instead of the global default) keeps tests isolated
// and makes it explicit what /metrics will contain.
func New(version string) *Metrics {
	reg := prometheus.NewRegistry()

	// Standard runtime metrics: goroutines, memory, GC, CPU, open fds...
	reg.MustRegister(
		collectors.NewGoCollector(),
		collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}),
	)

	// promauto.With(reg) creates a collector and registers it in one step.
	factory := promauto.With(reg)

	// Gauge: a value that goes up and down. Counter: a value that only goes up.
	// Histogram: counts observations in buckets, so Prometheus can compute
	// percentiles (p95, p99) with histogram_quantile().
	m := &Metrics{
		registry: reg,
		up: factory.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "probe_up",
			Help:      "Whether the last probe succeeded (1) or failed (0).",
		}, []string{"target"}),
		duration: factory.NewHistogramVec(prometheus.HistogramOpts{
			Namespace: namespace,
			Name:      "probe_duration_seconds",
			Help:      "Time until response headers were received.",
			Buckets:   prometheus.DefBuckets,
		}, []string{"target"}),
		statusCode: factory.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "http_status_code",
			Help:      "HTTP status code of the last probe, 0 if no response.",
		}, []string{"target"}),
		certExpiry: factory.NewGaugeVec(prometheus.GaugeOpts{
			Namespace: namespace,
			Name:      "ssl_cert_expiry_timestamp_seconds",
			Help:      "Unix time when the leaf TLS certificate expires.",
		}, []string{"target"}),
		probes: factory.NewCounterVec(prometheus.CounterOpts{
			Namespace: namespace,
			Name:      "probes_total",
			Help:      "Total number of probes by result.",
		}, []string{"target", "result"}),
	}

	// The "info metric" pattern: a constant 1 whose labels carry metadata.
	factory.NewGauge(prometheus.GaugeOpts{
		Namespace:   namespace,
		Name:        "build_info",
		Help:        "Build information; the value is always 1.",
		ConstLabels: prometheus.Labels{"version": version, "goversion": runtime.Version()},
	}).Set(1)

	return m
}

// Record updates every metric from one probe result.
// Collectors are safe for concurrent use, so goroutines can call this freely.
func (m *Metrics) Record(r probe.Result) {
	up, result := 0.0, "failure"
	if r.Success {
		up, result = 1, "success"
	}

	m.up.WithLabelValues(r.Target).Set(up)
	m.duration.WithLabelValues(r.Target).Observe(r.Duration.Seconds())
	m.statusCode.WithLabelValues(r.Target).Set(float64(r.StatusCode))
	m.probes.WithLabelValues(r.Target, result).Inc()

	// Only update expiry when we actually saw a certificate. If the TLS
	// handshake fails (for example an expired cert), the probe is already
	// down, and pulse_probe_up == 0 covers the alert.
	if !r.CertExpiry.IsZero() {
		m.certExpiry.WithLabelValues(r.Target).Set(float64(r.CertExpiry.Unix()))
	}
}

// Handler serves the metrics in Prometheus text format.
//
// It returns an http.Handler, an interface with one method:
// ServeHTTP(ResponseWriter, *Request). Anything with that method can serve HTTP.
func (m *Metrics) Handler() http.Handler {
	return promhttp.HandlerFor(m.registry, promhttp.HandlerOpts{Registry: m.registry})
}
