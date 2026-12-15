package probe

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/rootofpower/pulse/internal/config"
)

// target builds a config.Target with sensible test defaults.
func target(url string) config.Target {
	return config.Target{
		Name:           "test",
		URL:            url,
		Interval:       time.Second,
		Timeout:        time.Second,
		ExpectedStatus: http.StatusOK,
	}
}

// statusHandler returns a handler that always answers with the given code.
// A function that returns a function is called a closure: the inner function
// "remembers" the code variable.
func statusHandler(code int) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(code)
	})
}

func TestCheckSuccess(t *testing.T) {
	// httptest starts a real HTTP server on a random local port: no internet needed.
	srv := httptest.NewServer(statusHandler(http.StatusOK))
	defer srv.Close()

	res := New().Check(context.Background(), target(srv.URL))

	if !res.Success || res.Err != nil {
		t.Fatalf("Check() = %+v, want success", res)
	}
	if res.StatusCode != http.StatusOK {
		t.Errorf("StatusCode = %d, want 200", res.StatusCode)
	}
	if res.Duration <= 0 {
		t.Errorf("Duration = %s, want > 0", res.Duration)
	}
	if !res.CertExpiry.IsZero() {
		t.Errorf("CertExpiry = %s, want zero for plain HTTP", res.CertExpiry)
	}
}

func TestCheckUnexpectedStatus(t *testing.T) {
	srv := httptest.NewServer(statusHandler(http.StatusServiceUnavailable))
	defer srv.Close()

	res := New().Check(context.Background(), target(srv.URL))

	if res.Success {
		t.Fatal("Success = true, want false")
	}
	if res.StatusCode != http.StatusServiceUnavailable {
		t.Errorf("StatusCode = %d, want 503", res.StatusCode)
	}
	if res.Err == nil || !strings.Contains(res.Err.Error(), "unexpected status 503") {
		t.Errorf("Err = %v, want unexpected status", res.Err)
	}
}

func TestCheckCustomExpectedStatus(t *testing.T) {
	srv := httptest.NewServer(statusHandler(http.StatusTeapot))
	defer srv.Close()

	tgt := target(srv.URL)
	tgt.ExpectedStatus = http.StatusTeapot

	if res := New().Check(context.Background(), tgt); !res.Success {
		t.Fatalf("Check() = %+v, want success for expected 418", res)
	}
}

func TestCheckTimeout(t *testing.T) {
	// This handler hangs until the client gives up (or 5s pass, as a safety net).
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		select {
		case <-r.Context().Done():
		case <-time.After(5 * time.Second):
		}
	}))
	defer srv.Close()

	tgt := target(srv.URL)
	tgt.Timeout = 50 * time.Millisecond

	res := New().Check(context.Background(), tgt)

	if res.Success {
		t.Fatal("Success = true, want false")
	}
	if !errors.Is(res.Err, context.DeadlineExceeded) {
		t.Errorf("Err = %v, want context.DeadlineExceeded", res.Err)
	}
	if res.Duration > time.Second {
		t.Errorf("Duration = %s, the timeout was not respected", res.Duration)
	}
}

func TestCheckConnectionRefused(t *testing.T) {
	// Start a server and close it right away: its address now refuses connections.
	srv := httptest.NewServer(statusHandler(http.StatusOK))
	url := srv.URL
	srv.Close()

	res := New().Check(context.Background(), target(url))

	if res.Success || res.Err == nil {
		t.Fatalf("Check() = %+v, want failure", res)
	}
	if res.StatusCode != 0 {
		t.Errorf("StatusCode = %d, want 0 when no response", res.StatusCode)
	}
}

func TestCheckTLSCertExpiry(t *testing.T) {
	srv := httptest.NewTLSServer(statusHandler(http.StatusOK))
	defer srv.Close()

	// srv.Client() trusts the test server's self-signed certificate.
	p := &Prober{Client: srv.Client()}
	res := p.Check(context.Background(), target(srv.URL))

	if !res.Success {
		t.Fatalf("Check() = %+v, want success", res)
	}
	want := srv.Certificate().NotAfter
	if !res.CertExpiry.Equal(want) {
		t.Errorf("CertExpiry = %s, want %s", res.CertExpiry, want)
	}
}

func TestCheckUntrustedCert(t *testing.T) {
	srv := httptest.NewTLSServer(statusHandler(http.StatusOK))
	defer srv.Close()

	// The default client does not trust the self-signed test certificate,
	// just as an expired or misconfigured cert would fail in production.
	res := New().Check(context.Background(), target(srv.URL))

	if res.Success || res.Err == nil {
		t.Fatalf("Check() = %+v, want TLS failure", res)
	}
	if !strings.Contains(res.Err.Error(), "certificate") {
		t.Errorf("Err = %v, want a certificate error", res.Err)
	}
}
