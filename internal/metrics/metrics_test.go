package metrics

import (
	"errors"
	"io"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/prometheus/client_golang/prometheus/testutil"

	"github.com/rootofpower/pulse/internal/probe"
)

func TestRecordSuccess(t *testing.T) {
	m := New("test")
	expiry := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)

	m.Record(probe.Result{
		Target:     "a",
		Success:    true,
		StatusCode: 200,
		Duration:   150 * time.Millisecond,
		CertExpiry: expiry,
	})

	// testutil.ToFloat64 reads the current value of a single metric.
	if got := testutil.ToFloat64(m.up.WithLabelValues("a")); got != 1 {
		t.Errorf("probe_up = %v, want 1", got)
	}
	if got := testutil.ToFloat64(m.statusCode.WithLabelValues("a")); got != 200 {
		t.Errorf("http_status_code = %v, want 200", got)
	}
	if got := testutil.ToFloat64(m.certExpiry.WithLabelValues("a")); got != float64(expiry.Unix()) {
		t.Errorf("ssl_cert_expiry_timestamp_seconds = %v, want %v", got, expiry.Unix())
	}
	if got := testutil.ToFloat64(m.probes.WithLabelValues("a", "success")); got != 1 {
		t.Errorf("probes_total{result=success} = %v, want 1", got)
	}
}

func TestRecordFailure(t *testing.T) {
	m := New("test")

	m.Record(probe.Result{Target: "b", Err: errors.New("boom")})
	m.Record(probe.Result{Target: "b", Err: errors.New("boom")})

	if got := testutil.ToFloat64(m.up.WithLabelValues("b")); got != 0 {
		t.Errorf("probe_up = %v, want 0", got)
	}
	if got := testutil.ToFloat64(m.probes.WithLabelValues("b", "failure")); got != 2 {
		t.Errorf("probes_total{result=failure} = %v, want 2", got)
	}
	// No certificate was seen, so no expiry series should exist for "b".
	if n := testutil.CollectAndCount(m.certExpiry); n != 0 {
		t.Errorf("cert expiry series = %d, want 0", n)
	}
}

func TestHandlerExposesMetrics(t *testing.T) {
	m := New("v1.2.3")
	m.Record(probe.Result{Target: "a", Success: true, StatusCode: 200, Duration: time.Millisecond})

	// httptest.NewRecorder captures what a handler writes, so no server is needed.
	rec := httptest.NewRecorder()
	m.Handler().ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), "GET", "/metrics", nil))

	body, _ := io.ReadAll(rec.Body)
	for _, want := range []string{
		`pulse_probe_up{target="a"} 1`,
		`pulse_probe_duration_seconds_count{target="a"} 1`,
		`pulse_build_info{goversion="`,
		`version="v1.2.3"`,
		`go_goroutines`,
	} {
		if !strings.Contains(string(body), want) {
			t.Errorf("/metrics output is missing %q", want)
		}
	}
}
