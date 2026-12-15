// Package probe performs HTTP checks against configured targets.
package probe

import (
	"context"
	"fmt"
	"net/http"
	"time"

	"github.com/rootofpower/pulse/internal/config"
)

// Result is the outcome of a single check.
type Result struct {
	Target     string        // target name from the config
	Success    bool          // true if the request succeeded with the expected status
	StatusCode int           // HTTP status, 0 if no response was received
	Duration   time.Duration // time until response headers arrived (or failure)
	CertExpiry time.Time     // leaf TLS certificate NotAfter; zero value for plain HTTP
	Err        error         // why the check failed; nil on success
}

// Prober runs checks. Its HTTP client is a field, so tests can swap in their own.
type Prober struct {
	Client *http.Client
}

// New returns a Prober with a client suited to uptime checks.
func New() *Prober {
	return &Prober{
		Client: &http.Client{
			Transport: &http.Transport{
				Proxy: http.ProxyFromEnvironment,
				// Open a new connection for every probe. Reusing connections would
				// hide DNS, TCP and TLS problems and make latency look better
				// than a real user would see.
				DisableKeepAlives: true,
			},
			// No Client.Timeout here: each request gets a per-target deadline
			// through its context instead (see Check).
		},
	}
}

// Check sends a GET request to the target and reports what happened.
//
// It never returns an error itself. Failures are part of the Result,
// because for a monitor a "down" target is a normal result, not a bug.
func (p *Prober) Check(ctx context.Context, t config.Target) Result {
	// A context carries deadlines and cancellation signals. The derived ctx
	// is cancelled when the timeout fires OR when the parent is cancelled
	// (for example on shutdown). Always call cancel to release its resources.
	ctx, cancel := context.WithTimeout(ctx, t.Timeout)
	defer cancel()

	res := Result{Target: t.Name}

	req, err := http.NewRequestWithContext(ctx, http.MethodGet, t.URL, nil)
	if err != nil {
		res.Err = fmt.Errorf("build request: %w", err)
		return res
	}
	req.Header.Set("User-Agent", "pulse")

	start := time.Now()
	resp, err := p.Client.Do(req)
	res.Duration = time.Since(start)
	if err != nil {
		// DNS failures, refused connections, TLS errors (such as an expired
		// certificate) and timeouts all end up here.
		res.Err = err
		return res
	}
	// The body must always be closed, or the connection leaks.
	defer resp.Body.Close()

	res.StatusCode = resp.StatusCode

	// resp.TLS is nil for plain HTTP. PeerCertificates[0] is the leaf
	// certificate, the one issued for this domain and the one you renew.
	if resp.TLS != nil && len(resp.TLS.PeerCertificates) > 0 {
		res.CertExpiry = resp.TLS.PeerCertificates[0].NotAfter
	}

	if resp.StatusCode != t.ExpectedStatus {
		res.Err = fmt.Errorf("unexpected status %d, want %d", resp.StatusCode, t.ExpectedStatus)
		return res
	}

	res.Success = true
	return res
}
