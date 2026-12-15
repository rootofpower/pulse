// Package config loads and validates pulse's YAML configuration.
//
// Packages under internal/ can only be imported by code inside this module,
// which keeps them private to this project.
package config

import (
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"time"

	"go.yaml.in/yaml/v3"
)

// Default values applied when a field is omitted in the config file.
const (
	DefaultInterval       = 30 * time.Second
	DefaultTimeout        = 5 * time.Second
	DefaultExpectedStatus = http.StatusOK

	// MinInterval stops a typo like "1ms" from hammering a target.
	MinInterval = time.Second
)

// Config is the root of the configuration file.
//
// The text in backticks after each field is a "struct tag". The YAML library
// reads it to map YAML keys (snake_case) onto Go fields (CamelCase).
type Config struct {
	Defaults Defaults `yaml:"defaults"`
	Targets  []Target `yaml:"targets"`
}

// Defaults holds values inherited by every target that doesn't set its own.
type Defaults struct {
	Interval time.Duration `yaml:"interval"`
	Timeout  time.Duration `yaml:"timeout"`
}

// Target is a single endpoint to probe.
type Target struct {
	Name           string        `yaml:"name"`
	URL            string        `yaml:"url"`
	Interval       time.Duration `yaml:"interval"`
	Timeout        time.Duration `yaml:"timeout"`
	ExpectedStatus int           `yaml:"expected_status"`
}

// Load reads the config file at path, applies defaults and validates it.
//
// Go functions often return (value, error). A non-nil error means failure,
// and the caller must check it. Go has no exceptions.
func Load(path string) (*Config, error) {
	f, err := os.Open(path)
	if err != nil {
		// %w wraps the original error, so callers can still inspect it
		// with errors.Is / errors.As while getting extra context.
		return nil, fmt.Errorf("open config: %w", err)
	}
	// defer runs when the surrounding function returns, whichever way it returns.
	defer f.Close()

	return Parse(f)
}

// Parse reads configuration from any io.Reader (a file, a string, a network
// stream...). Accepting an interface instead of a file path keeps it easy to test.
func Parse(r io.Reader) (*Config, error) {
	var cfg Config

	dec := yaml.NewDecoder(r)
	// Reject unknown keys: a typo like "intreval" fails instead of being ignored.
	dec.KnownFields(true)

	if err := dec.Decode(&cfg); err != nil {
		if errors.Is(err, io.EOF) {
			return nil, errors.New("config is empty")
		}
		return nil, fmt.Errorf("parse config: %w", err)
	}

	cfg.applyDefaults()
	if err := cfg.validate(); err != nil {
		return nil, fmt.Errorf("invalid config: %w", err)
	}
	return &cfg, nil
}

// applyDefaults fills zero-valued fields. In Go every type has a "zero value"
// (0, "", nil, false), which we treat as "not set".
//
// (c *Config) makes this a method with a pointer receiver, so it can modify
// the Config it is called on.
func (c *Config) applyDefaults() {
	if c.Defaults.Interval == 0 {
		c.Defaults.Interval = DefaultInterval
	}
	if c.Defaults.Timeout == 0 {
		c.Defaults.Timeout = DefaultTimeout
	}

	for i := range c.Targets {
		// Take a pointer to the slice element. `for _, t := range` would give
		// us a copy, and changes to a copy would be lost.
		t := &c.Targets[i]
		if t.Interval == 0 {
			t.Interval = c.Defaults.Interval
		}
		if t.Timeout == 0 {
			t.Timeout = c.Defaults.Timeout
		}
		if t.ExpectedStatus == 0 {
			t.ExpectedStatus = DefaultExpectedStatus
		}
	}
}

// validate collects every problem instead of stopping at the first one,
// so the user can fix the whole file in one go.
func (c *Config) validate() error {
	if len(c.Targets) == 0 {
		return errors.New("no targets defined")
	}

	var errs []error
	seen := make(map[string]bool, len(c.Targets))

	for i, t := range c.Targets {
		// Prefix messages with the target's position so they're easy to find.
		prefix := fmt.Sprintf("targets[%d]", i)
		if t.Name != "" {
			prefix = fmt.Sprintf("targets[%d] (%s)", i, t.Name)
		}

		switch {
		case t.Name == "":
			errs = append(errs, fmt.Errorf("%s: name is required", prefix))
		case seen[t.Name]:
			errs = append(errs, fmt.Errorf("%s: duplicate name", prefix))
		}
		seen[t.Name] = true

		if err := validateURL(t.URL); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", prefix, err))
		}
		if t.Interval < MinInterval {
			errs = append(errs, fmt.Errorf("%s: interval must be at least %s, got %s", prefix, MinInterval, t.Interval))
		}
		if t.Timeout <= 0 {
			errs = append(errs, fmt.Errorf("%s: timeout must be positive, got %s", prefix, t.Timeout))
		} else if t.Timeout > t.Interval {
			errs = append(errs, fmt.Errorf("%s: timeout (%s) must not exceed interval (%s)", prefix, t.Timeout, t.Interval))
		}
		if t.ExpectedStatus < 100 || t.ExpectedStatus > 599 {
			errs = append(errs, fmt.Errorf("%s: expected_status must be a valid HTTP status, got %d", prefix, t.ExpectedStatus))
		}
	}

	// errors.Join returns nil when errs is empty.
	return errors.Join(errs...)
}

func validateURL(raw string) error {
	if raw == "" {
		return errors.New("url is required")
	}
	u, err := url.Parse(raw)
	if err != nil {
		return fmt.Errorf("invalid url: %w", err)
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return fmt.Errorf("url scheme must be http or https, got %q", u.Scheme)
	}
	if u.Host == "" {
		return fmt.Errorf("url %q has no host", raw)
	}
	return nil
}
