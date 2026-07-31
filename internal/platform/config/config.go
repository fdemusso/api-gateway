// Package config loads the gateway's YAML configuration file and applies
// environment variable overrides.
package config

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"strings"
	"time"

	"gopkg.in/yaml.v3"
)

// ClientConfig holds SHA-256 key hash and client metadata.
type ClientConfig struct {
	ClientID      string `yaml:"client_id" json:"client_id"`
	KeyHashSHA256 string `yaml:"key_hash_sha256" json:"key_hash_sha256"`
	Enabled       bool   `yaml:"enabled" json:"enabled"`
	Tier          string `yaml:"tier" json:"tier"`
}

// Route is a single method + path-prefix mapping to an upstream target.
type Route struct {
	// Name is the unique, operator-facing identifier for the route.
	Name string `yaml:"name"`
	// Method is the HTTP method to match (e.g., "GET", "POST").
	Method string `yaml:"method"`
	// PathPrefix is the URL path prefix to match.
	PathPrefix string `yaml:"path_prefix"`
	// Upstream is the URL of the upstream server to forward matching requests to.
	Upstream string `yaml:"upstream"`
	// AuthRequired indicates if API key authentication is required for this route.
	AuthRequired bool `yaml:"auth_required"`
}

// allowedMethods is the closed set of HTTP methods a route may declare.
var allowedMethods = map[string]struct{}{
	http.MethodGet:     {},
	http.MethodPost:    {},
	http.MethodPut:     {},
	http.MethodPatch:   {},
	http.MethodDelete:  {},
	http.MethodHead:    {},
	http.MethodOptions: {},
}

// RateLimitConfig holds token bucket rate limiter configuration.
type RateLimitConfig struct {
	Capacity         float64       `yaml:"capacity"`
	RefillRatePerSec float64       `yaml:"refill_rate_per_sec"`
	RedisAddr        string        `yaml:"redis_addr"`
	RedisTimeout     time.Duration `yaml:"redis_timeout_ms"`
}

// Config is the fully parsed, typed gateway configuration.
type Config struct {
	// ListenAddr is the network address (host:port) the gateway listens on.
	ListenAddr string
	// MetricsAddr is the network address (host:port) the management server serves telemetry on.
	MetricsAddr string
	// ShutdownDrainTimeout is the duration to allow active connections to finish before shutdown.
	ShutdownDrainTimeout time.Duration
	// MaxRequestBodyBytes is the maximum allowed size for request bodies.
	MaxRequestBodyBytes int64
	// UpstreamRequestTimeout is the timeout duration for proxy requests to upstream servers.
	UpstreamRequestTimeout time.Duration
	// Clients is the list of configured clients for authentication.
	Clients []ClientConfig
	// RateLimit is the token bucket rate limiter configuration.
	RateLimit RateLimitConfig
	// Routes is the list of configured routing rules.
	Routes []Route
}

type rawRateLimitConfig struct {
	Capacity         float64 `yaml:"capacity"`
	RefillRatePerSec float64 `yaml:"refill_rate_per_sec"`
	RedisAddr        string  `yaml:"redis_addr"`
	RedisTimeoutMS   int     `yaml:"redis_timeout_ms"`
}

// rawConfig mirrors Config but keeps durations as strings, since yaml.v3
// does not decode time.Duration from values like "5s" natively.
type rawConfig struct {
	ListenAddr             string             `yaml:"listen_addr"`
	MetricsAddr            string             `yaml:"metrics_addr"`
	ShutdownDrainTimeout   string             `yaml:"shutdown_drain_timeout"`
	MaxRequestBodyBytes    int64              `yaml:"max_request_body_bytes"`
	UpstreamRequestTimeout string             `yaml:"upstream_request_timeout"`
	Clients                []ClientConfig     `yaml:"clients"`
	RateLimit              rawRateLimitConfig `yaml:"rate_limit"`
	Routes                 []Route            `yaml:"routes"`
}

const (
	defaultListenAddr             = ":8080"
	defaultMetricsAddr            = ":9090"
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
		MetricsAddr:         raw.MetricsAddr,
		MaxRequestBodyBytes: raw.MaxRequestBodyBytes,
		Clients:             raw.Clients,
		RateLimit: RateLimitConfig{
			Capacity:         raw.RateLimit.Capacity,
			RefillRatePerSec: raw.RateLimit.RefillRatePerSec,
			RedisAddr:        raw.RateLimit.RedisAddr,
		},
		Routes: raw.Routes,
	}

	if raw.RateLimit.RedisTimeoutMS > 0 {
		cfg.RateLimit.RedisTimeout = time.Duration(raw.RateLimit.RedisTimeoutMS) * time.Millisecond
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
	if cfg.MetricsAddr == "" {
		cfg.MetricsAddr = defaultMetricsAddr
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
	if cfg.RateLimit.Capacity == 0 {
		cfg.RateLimit.Capacity = 100
	}
	if cfg.RateLimit.RefillRatePerSec == 0 {
		cfg.RateLimit.RefillRatePerSec = 10
	}
	if cfg.RateLimit.RedisAddr == "" {
		cfg.RateLimit.RedisAddr = "localhost:6379"
	}
	if cfg.RateLimit.RedisTimeout == 0 {
		cfg.RateLimit.RedisTimeout = 200 * time.Millisecond
	}
}

func applyEnvOverrides(cfg *Config) error {
	if v := os.Getenv("GATEWAY_LISTEN_ADDR"); v != "" {
		cfg.ListenAddr = v
	}
	if v := os.Getenv("GATEWAY_METRICS_ADDR"); v != "" {
		cfg.MetricsAddr = v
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
	if v := os.Getenv("GATEWAY_CLIENTS_JSON"); v != "" {
		var clients []ClientConfig
		if err := json.Unmarshal([]byte(v), &clients); err != nil {
			return fmt.Errorf("config: parse GATEWAY_CLIENTS_JSON: %w", err)
		}
		cfg.Clients = clients
	}
	if v := os.Getenv("GATEWAY_RATE_LIMIT_CAPACITY"); v != "" {
		var f float64
		if _, err := fmt.Sscanf(v, "%f", &f); err != nil {
			return fmt.Errorf("config: parse GATEWAY_RATE_LIMIT_CAPACITY: %w", err)
		}
		cfg.RateLimit.Capacity = f
	}
	if v := os.Getenv("GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC"); v != "" {
		var f float64
		if _, err := fmt.Sscanf(v, "%f", &f); err != nil {
			return fmt.Errorf("config: parse GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC: %w", err)
		}
		cfg.RateLimit.RefillRatePerSec = f
	}
	if v := os.Getenv("GATEWAY_REDIS_ADDR"); v != "" {
		cfg.RateLimit.RedisAddr = v
	}
	if v := os.Getenv("GATEWAY_REDIS_TIMEOUT_MS"); v != "" {
		var ms int
		if _, err := fmt.Sscanf(v, "%d", &ms); err != nil {
			return fmt.Errorf("config: parse GATEWAY_REDIS_TIMEOUT_MS: %w", err)
		}
		cfg.RateLimit.RedisTimeout = time.Duration(ms) * time.Millisecond
	}
	return nil
}

func validate(cfg Config) error {
	if cfg.RateLimit.Capacity <= 0 {
		return errors.New("config: rate_limit capacity must be > 0")
	}
	if cfg.RateLimit.RefillRatePerSec <= 0 {
		return errors.New("config: rate_limit refill_rate_per_sec must be > 0")
	}
	if cfg.RateLimit.RedisAddr == "" {
		return errors.New("config: rate_limit redis_addr must not be empty")
	}
	if cfg.RateLimit.RedisTimeout <= 0 {
		return errors.New("config: rate_limit redis_timeout_ms must be > 0")
	}
	for _, c := range cfg.Clients {
		if strings.TrimSpace(c.ClientID) == "" {
			return errors.New("config: client client_id is required")
		}
		if strings.TrimSpace(c.Tier) == "" {
			return fmt.Errorf("config: client %q: tier is required", c.ClientID)
		}
		if len(c.KeyHashSHA256) != 64 {
			return fmt.Errorf("config: client %q: key_hash_sha256 must be a 64-character hex string", c.ClientID)
		}
		if _, err := hex.DecodeString(c.KeyHashSHA256); err != nil {
			return fmt.Errorf("config: client %q: key_hash_sha256 must be a 64-character hex string", c.ClientID)
		}
	}
	if len(cfg.Routes) == 0 {
		return errors.New("config: at least one route is required")
	}

	seenNames := make(map[string]struct{}, len(cfg.Routes))
	seenPairs := make(map[string]struct{}, len(cfg.Routes))

	for i, r := range cfg.Routes {
		if r.Name == "" {
			return fmt.Errorf("config: route %d: name is required", i)
		}
		if _, dup := seenNames[r.Name]; dup {
			return fmt.Errorf("config: duplicate route name %q", r.Name)
		}
		seenNames[r.Name] = struct{}{}

		if _, ok := allowedMethods[r.Method]; !ok {
			return fmt.Errorf("config: route %q: unsupported method %q", r.Name, r.Method)
		}

		if err := validatePrefix(r.PathPrefix); err != nil {
			return fmt.Errorf("config: route %q: path_prefix %q %w", r.Name, r.PathPrefix, err)
		}

		u, err := url.Parse(r.Upstream)
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" {
			return fmt.Errorf("config: route %q: invalid upstream URL %q", r.Name, r.Upstream)
		}

		pairKey := r.Method + " " + r.PathPrefix
		if _, dup := seenPairs[pairKey]; dup {
			return fmt.Errorf("config: duplicate route: method %s prefix %q", r.Method, r.PathPrefix)
		}
		seenPairs[pairKey] = struct{}{}
	}
	return nil
}

// validatePrefix enforces a canonical path_prefix: leading "/", no trailing
// "/" except the root, and no "//" segment collapse.
func validatePrefix(p string) error {
	if !strings.HasPrefix(p, "/") {
		return errors.New(`must start with "/"`)
	}
	if p != "/" && strings.HasSuffix(p, "/") {
		return errors.New(`must not end with "/"`)
	}
	if strings.Contains(p, "//") {
		return errors.New(`must not contain "//"`)
	}
	return nil
}
