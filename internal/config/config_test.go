package config

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Test functions must start with "Test" and take *testing.T.
// Run them with: go test ./...
func TestParseAppliesDefaults(t *testing.T) {
	const input = `
defaults:
  interval: 1m
targets:
  - name: a
    url: https://a.example
  - name: b
    url: http://b.example/health
    interval: 10s
    timeout: 2s
    expected_status: 204
`
	cfg, err := Parse(strings.NewReader(input))
	if err != nil {
		t.Fatalf("Parse() error = %v", err) // Fatalf stops this test immediately
	}

	a, b := cfg.Targets[0], cfg.Targets[1]

	// "a" inherits the defaults: the interval from the file, the rest built in.
	if a.Interval != time.Minute {
		t.Errorf("a.Interval = %s, want 1m", a.Interval) // Errorf records a failure and keeps going
	}
	if a.Timeout != DefaultTimeout {
		t.Errorf("a.Timeout = %s, want %s", a.Timeout, DefaultTimeout)
	}
	if a.ExpectedStatus != 200 {
		t.Errorf("a.ExpectedStatus = %d, want 200", a.ExpectedStatus)
	}

	// "b" overrides everything.
	if b.Interval != 10*time.Second || b.Timeout != 2*time.Second || b.ExpectedStatus != 204 {
		t.Errorf("b = %+v, want overrides kept", b)
	}
}

// A "table-driven test": one slice of cases, one loop. This is the
// idiomatic way to test many inputs in Go.
func TestParseErrors(t *testing.T) {
	tests := []struct {
		name    string
		input   string
		wantErr string // substring expected in the error message
	}{
		{
			name:    "empty file",
			input:   "",
			wantErr: "config is empty",
		},
		{
			name:    "no targets",
			input:   "defaults:\n  interval: 10s\n",
			wantErr: "no targets defined",
		},
		{
			name:    "unknown field",
			input:   "targets:\n  - name: a\n    url: https://a.example\n    intreval: 5s\n",
			wantErr: "intreval",
		},
		{
			name:    "missing name",
			input:   "targets:\n  - url: https://a.example\n",
			wantErr: "name is required",
		},
		{
			name:    "duplicate name",
			input:   "targets:\n  - name: a\n    url: https://a.example\n  - name: a\n    url: https://b.example\n",
			wantErr: "duplicate name",
		},
		{
			name:    "missing url",
			input:   "targets:\n  - name: a\n",
			wantErr: "url is required",
		},
		{
			name:    "bad scheme",
			input:   "targets:\n  - name: a\n    url: ftp://a.example\n",
			wantErr: "scheme must be http or https",
		},
		{
			name:    "interval too small",
			input:   "targets:\n  - name: a\n    url: https://a.example\n    interval: 100ms\n    timeout: 50ms\n",
			wantErr: "interval must be at least",
		},
		{
			name:    "timeout exceeds interval",
			input:   "targets:\n  - name: a\n    url: https://a.example\n    interval: 5s\n    timeout: 10s\n",
			wantErr: "must not exceed interval",
		},
		{
			name:    "invalid status",
			input:   "targets:\n  - name: a\n    url: https://a.example\n    expected_status: 999\n",
			wantErr: "expected_status",
		},
		{
			name:    "bad duration",
			input:   "targets:\n  - name: a\n    url: https://a.example\n    interval: soon\n",
			wantErr: "parse config",
		},
	}

	for _, tc := range tests {
		// t.Run creates a named subtest: go test -run 'TestParseErrors/bad_scheme'
		t.Run(tc.name, func(t *testing.T) {
			_, err := Parse(strings.NewReader(tc.input))
			if err == nil {
				t.Fatalf("Parse() error = nil, want error containing %q", tc.wantErr)
			}
			if !strings.Contains(err.Error(), tc.wantErr) {
				t.Errorf("Parse() error = %q, want it to contain %q", err, tc.wantErr)
			}
		})
	}
}

func TestParseReportsAllErrors(t *testing.T) {
	const input = `
targets:
  - name: a
  - url: ftp://b.example
`
	_, err := Parse(strings.NewReader(input))
	if err == nil {
		t.Fatal("Parse() error = nil, want errors")
	}
	for _, want := range []string{"targets[0] (a): url is required", "targets[1]: name is required", "targets[1]: url scheme"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error %q does not mention %q", err, want)
		}
	}
}

func TestLoad(t *testing.T) {
	// t.TempDir is removed automatically when the test finishes.
	path := filepath.Join(t.TempDir(), "pulse.yaml")
	if err := os.WriteFile(path, []byte("targets:\n  - name: a\n    url: https://a.example\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if len(cfg.Targets) != 1 || cfg.Targets[0].Name != "a" {
		t.Errorf("Load() targets = %+v, want one target named a", cfg.Targets)
	}
}

func TestLoadMissingFile(t *testing.T) {
	_, err := Load(filepath.Join(t.TempDir(), "nope.yaml"))
	// errors.Is looks through every %w-wrapped layer for the target error.
	if !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Load() error = %v, want a not-exist error", err)
	}
}

// The example config ships in the repo, so make sure it always stays valid.
func TestExampleConfigIsValid(t *testing.T) {
	if _, err := Load("../../config.example.yaml"); err != nil {
		t.Fatalf("config.example.yaml is invalid: %v", err)
	}
}
