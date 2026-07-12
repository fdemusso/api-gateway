// Package config loads the gateway's YAML configuration file and applies
// environment variable overrides.
package config

import (
	"errors"
	"fmt"
	"net/url"
	"os"
	"time"

	"gopkg.in/yaml.v3"
)

// Route is a single method + path-prefix mapping to an upstream target.
type Route struct {
	// Method is the HTTP method to match (e.g., "GET", "POST").
	Method     string `yaml:"method"`
	// PathPrefix is the URL path prefix to match.
	PathPrefix string `yaml:"path_prefix"`
	// Upstream is the URL of the upstream server to forward matching requests to.
	Upstream   string `yaml:"upstream"`
}

// Config is the fully parsed, typed gateway configuration.
type Config struct {
	// ListenAddr is the network address (host:port) the gateway listens on.
	ListenAddr             string
	// ShutdownDrainTimeout is the duration to allow active connections to finish before shutdown.
	ShutdownDrainTimeout   time.Duration
	// MaxRequestBodyBytes is the maximum allowed size for request bodies.
	MaxRequestBodyBytes    int64
	// UpstreamRequestTimeout is the timeout duration for proxy requests to upstream servers.
	UpstreamRequestTimeout time.Duration
	// Routes is the list of configured routing rules.
	Routes                 []Route
}

// rawConfig mirrors Config but keeps durations as strings, since yaml.v3
// does not decode time.Duration from values like "5s" natively.
type rawConfig struct {
	ListenAddr             string  `yaml:"listen_addr"`
	ShutdownDrainTimeout   string  `yaml:"shutdown_drain_timeout"`
	MaxRequestBodyBytes    int64   `yaml:"max_request_body_bytes"`
	UpstreamRequestTimeout string  `yaml:"upstream_request_timeout"`
	Routes                 []Route `yaml:"routes"`
}

const (
	defaultListenAddr             = ":8080"
	defaultShutdownDrainTimeout   = 5 * time.Second
	defaultMaxRequestBodyBytes    = 1048576
	defaultUpstreamRequestTimeout = 15 * time.Second
)

// Load reads path (YAML), applies defaults for zero values, then applies
// env overrides, then validates.
func Load(path string) (Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return Config{}, fmt.Errorf("config: read %s: %w", path, err)
	}

	var raw rawConfig
	if err := yaml.Unmarshal(data, &raw); err != nil {
		return Config{}, fmt.Errorf("config: parse %s: %w", path, err)
	}

	cfg := Config{
		ListenAddr:          raw.ListenAddr,
		MaxRequestBodyBytes: raw.MaxRequestBodyBytes,
		Routes:              raw.Routes,
	}

	if raw.ShutdownDrainTimeout != "" {
		d, err := time.ParseDuration(raw.ShutdownDrainTimeout)
		if err != nil {
			return Config{}, fmt.Errorf("config: parse shutdown_drain_timeout: %w", err)
		}
		cfg.ShutdownDrainTimeout = d
	}
	if raw.UpstreamRequestTimeout != "" {
		d, err := time.ParseDuration(raw.UpstreamRequestTimeout)
		if err != nil {
			return Config{}, fmt.Errorf("config: parse upstream_request_timeout: %w", err)
		}
		cfg.UpstreamRequestTimeout = d
	}

	applyDefaults(&cfg)

	if err := applyEnvOverrides(&cfg); err != nil {
		return Config{}, err
	}

	if err := validate(cfg); err != nil {
		return Config{}, err
	}

	return cfg, nil
}

func applyDefaults(cfg *Config) {
	if cfg.ListenAddr == "" {
		cfg.ListenAddr = defaultListenAddr
	}
	if cfg.ShutdownDrainTimeout == 0 {
		cfg.ShutdownDrainTimeout = defaultShutdownDrainTimeout
	}
	if cfg.MaxRequestBodyBytes == 0 {
		cfg.MaxRequestBodyBytes = defaultMaxRequestBodyBytes
	}
	if cfg.UpstreamRequestTimeout == 0 {
		cfg.UpstreamRequestTimeout = defaultUpstreamRequestTimeout
	}
}

func applyEnvOverrides(cfg *Config) error {
	if v := os.Getenv("GATEWAY_LISTEN_ADDR"); v != "" {
		cfg.ListenAddr = v
	}
	if v := os.Getenv("GATEWAY_SHUTDOWN_DRAIN_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("config: parse GATEWAY_SHUTDOWN_DRAIN_TIMEOUT: %w", err)
		}
		cfg.ShutdownDrainTimeout = d
	}
	if v := os.Getenv("GATEWAY_MAX_REQUEST_BODY_BYTES"); v != "" {
		var n int64
		if _, err := fmt.Sscanf(v, "%d", &n); err != nil {
			return fmt.Errorf("config: parse GATEWAY_MAX_REQUEST_BODY_BYTES: %w", err)
		}
		cfg.MaxRequestBodyBytes = n
	}
	if v := os.Getenv("GATEWAY_UPSTREAM_REQUEST_TIMEOUT"); v != "" {
		d, err := time.ParseDuration(v)
		if err != nil {
			return fmt.Errorf("config: parse GATEWAY_UPSTREAM_REQUEST_TIMEOUT: %w", err)
		}
		cfg.UpstreamRequestTimeout = d
	}
	return nil
}

func validate(cfg Config) error {
	if len(cfg.Routes) == 0 {
		return errors.New("config: at least one route is required")
	}
	for i, r := range cfg.Routes {
		if r.Method == "" {
			return fmt.Errorf("config: route %d: method is required", i)
		}
		if r.PathPrefix == "" {
			return fmt.Errorf("config: route %d: path_prefix is required", i)
		}
		if r.Upstream == "" {
			return fmt.Errorf("config: route %d: upstream is required", i)
		}
		if _, err := url.Parse(r.Upstream); err != nil {
			return fmt.Errorf("config: route %d: invalid upstream URL: %w", i, err)
		}
	}
	return nil
}
