package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func writeTempConfig(t *testing.T, body string) string {
	t.Helper()
	dir := t.TempDir()
	path := filepath.Join(dir, "gateway.yaml")
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatalf("write temp config: %v", err)
	}
	return path
}

const validYAML = `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`

func TestLoad_Defaults(t *testing.T) {
	path := writeTempConfig(t, validYAML)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != defaultListenAddr {
		t.Errorf("ListenAddr = %q, want %q", cfg.ListenAddr, defaultListenAddr)
	}
	if cfg.MetricsAddr != defaultMetricsAddr {
		t.Errorf("MetricsAddr = %q, want %q", cfg.MetricsAddr, defaultMetricsAddr)
	}
	if cfg.ShutdownDrainTimeout != defaultShutdownDrainTimeout {
		t.Errorf("ShutdownDrainTimeout = %v, want %v", cfg.ShutdownDrainTimeout, defaultShutdownDrainTimeout)
	}
	if cfg.MaxRequestBodyBytes != defaultMaxRequestBodyBytes {
		t.Errorf("MaxRequestBodyBytes = %d, want %d", cfg.MaxRequestBodyBytes, defaultMaxRequestBodyBytes)
	}
	if cfg.UpstreamRequestTimeout != defaultUpstreamRequestTimeout {
		t.Errorf("UpstreamRequestTimeout = %v, want %v", cfg.UpstreamRequestTimeout, defaultUpstreamRequestTimeout)
	}
	if cfg.RateLimit.Capacity != 100 {
		t.Errorf("RateLimit.Capacity = %v, want 100", cfg.RateLimit.Capacity)
	}
	if cfg.RateLimit.RefillRatePerSec != 10 {
		t.Errorf("RateLimit.RefillRatePerSec = %v, want 10", cfg.RateLimit.RefillRatePerSec)
	}
	if cfg.RateLimit.RedisAddr != "localhost:6379" {
		t.Errorf("RateLimit.RedisAddr = %q, want localhost:6379", cfg.RateLimit.RedisAddr)
	}
	if cfg.RateLimit.RedisTimeout != 200*time.Millisecond {
		t.Errorf("RateLimit.RedisTimeout = %v, want 200ms", cfg.RateLimit.RedisTimeout)
	}
}

func TestLoad_DurationParsing(t *testing.T) {
	path := writeTempConfig(t, `
listen_addr: ":9090"
shutdown_drain_timeout: "10s"
upstream_request_timeout: "2m"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ShutdownDrainTimeout != 10*time.Second {
		t.Errorf("ShutdownDrainTimeout = %v, want 10s", cfg.ShutdownDrainTimeout)
	}
	if cfg.UpstreamRequestTimeout != 2*time.Minute {
		t.Errorf("UpstreamRequestTimeout = %v, want 2m", cfg.UpstreamRequestTimeout)
	}
}

func TestLoad_EnvOverridesWinOverFile(t *testing.T) {
	path := writeTempConfig(t, `
listen_addr: ":9090"
metrics_addr: ":9091"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`)

	t.Setenv("GATEWAY_LISTEN_ADDR", ":7070")
	t.Setenv("GATEWAY_METRICS_ADDR", ":9099")
	t.Setenv("GATEWAY_UPSTREAM_REQUEST_TIMEOUT", "30s")
	t.Setenv("GATEWAY_RATE_LIMIT_CAPACITY", "50")
	t.Setenv("GATEWAY_RATE_LIMIT_REFILL_RATE_PER_SEC", "5")
	t.Setenv("GATEWAY_REDIS_ADDR", "redis-host:6380")
	t.Setenv("GATEWAY_REDIS_TIMEOUT_MS", "500")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":7070" {
		t.Errorf("ListenAddr = %q, want :7070 (env override)", cfg.ListenAddr)
	}
	if cfg.MetricsAddr != ":9099" {
		t.Errorf("MetricsAddr = %q, want :9099 (env override)", cfg.MetricsAddr)
	}
	if cfg.UpstreamRequestTimeout != 30*time.Second {
		t.Errorf("UpstreamRequestTimeout = %v, want 30s (env override)", cfg.UpstreamRequestTimeout)
	}
	if cfg.RateLimit.Capacity != 50 {
		t.Errorf("RateLimit.Capacity = %v, want 50 (env override)", cfg.RateLimit.Capacity)
	}
	if cfg.RateLimit.RefillRatePerSec != 5 {
		t.Errorf("RateLimit.RefillRatePerSec = %v, want 5 (env override)", cfg.RateLimit.RefillRatePerSec)
	}
	if cfg.RateLimit.RedisAddr != "redis-host:6380" {
		t.Errorf("RateLimit.RedisAddr = %q, want redis-host:6380", cfg.RateLimit.RedisAddr)
	}
	if cfg.RateLimit.RedisTimeout != 500*time.Millisecond {
		t.Errorf("RateLimit.RedisTimeout = %v, want 500ms", cfg.RateLimit.RedisTimeout)
	}
}

func TestLoad_Clients(t *testing.T) {
	path := writeTempConfig(t, `
clients:
  - client_id: "c1"
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8"
    enabled: true
    tier: "premium"
  - client_id: "c2"
    key_hash_sha256: "6b86b273ff34fce19d6b804eff5a3f5747ada4eaa22f1d49c01e52ddb7875b4b"
    enabled: false
    tier: "basic"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
    auth_required: true
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if len(cfg.Clients) != 2 || cfg.Clients[0].ClientID != "c1" || cfg.Clients[1].ClientID != "c2" {
		t.Errorf("Clients = %v, want [c1 c2]", cfg.Clients)
	}
	if !cfg.Routes[0].AuthRequired {
		t.Errorf("AuthRequired = false, want true")
	}

	t.Setenv("GATEWAY_CLIENTS_JSON", `[{"client_id":"env_c1","key_hash_sha256":"5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8","enabled":true,"tier":"pro"}]`)
	cfgEnv, err := Load(path)
	if err != nil {
		t.Fatalf("Load with env override: %v", err)
	}
	if len(cfgEnv.Clients) != 1 || cfgEnv.Clients[0].ClientID != "env_c1" {
		t.Errorf("Clients from env = %v, want [env_c1]", cfgEnv.Clients)
	}
}

func TestLoad_ValidationRejectsBadRoute(t *testing.T) {
	cases := map[string]string{
		"missing name": `
routes:
  - method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"duplicate name": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://localhost:9000"
  - name: "root"
    method: "GET"
    path_prefix: "/api/users"
    upstream: "http://localhost:9000"
`,
		"missing method": `
routes:
  - name: "root"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"method not in whitelist": `
routes:
  - name: "root"
    method: "TRACE"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"missing path_prefix": `
routes:
  - name: "root"
    method: "GET"
    upstream: "http://localhost:9000"
`,
		"path_prefix missing leading slash": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "api"
    upstream: "http://localhost:9000"
`,
		"path_prefix trailing slash": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/api/"
    upstream: "http://localhost:9000"
`,
		"path_prefix double slash": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/api//x"
    upstream: "http://localhost:9000"
`,
		"missing upstream": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
`,
		"upstream unsupported scheme": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "ftp://localhost:9000"
`,
		"upstream missing host": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://"
`,
		"upstream host-less with port": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://:9000"
`,
		"duplicate method+path_prefix pair": `
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://localhost:9000"
  - name: "root-again"
    method: "GET"
    path_prefix: "/api"
    upstream: "http://localhost:9001"
`,
		"no routes": `
listen_addr: ":8080"
`,
		"empty client_id": `
clients:
  - client_id: " "
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8"
    enabled: true
    tier: "standard"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"empty tier": `
clients:
  - client_id: "c1"
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542d8"
    enabled: true
    tier: " "
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"invalid key_hash_sha256 length": `
clients:
  - client_id: "c1"
    key_hash_sha256: "too-short"
    enabled: true
    tier: "standard"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"invalid key_hash_sha256 non-hex": `
clients:
  - client_id: "c1"
    key_hash_sha256: "5e884898da28047151d0e56f8dc6292773603d0d6aabbdd62a11ef721d1542ZZ"
    enabled: true
    tier: "standard"
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"rate_limit capacity <= 0": `
rate_limit:
  capacity: -1
  refill_rate_per_sec: 10
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"rate_limit refill_rate_per_sec <= 0": `
rate_limit:
  capacity: 100
  refill_rate_per_sec: -1
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"circuit_breaker failure_threshold <= 0": `
circuit_breaker:
  enabled: true
  failure_threshold: -1
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`,
	}

	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			path := writeTempConfig(t, body)
			if _, err := Load(path); err == nil {
				t.Fatalf("Load: expected error, got nil")
			}
		})
	}
}

func TestLoad_CircuitBreaker(t *testing.T) {
	path := writeTempConfig(t, `
circuit_breaker:
  enabled: true
  failure_threshold: 3
  open_timeout: "5s"
  half_open_max_probes: 2
  half_open_success_threshold: 2
  count_http_500: true
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
    upstream_ref: "auth-service"
    circuit_breaker:
      enabled: true
      failure_threshold: 10
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if !cfg.CircuitBreaker.Enabled {
		t.Errorf("CircuitBreaker.Enabled = false, want true")
	}
	if cfg.CircuitBreaker.FailureThreshold != 3 {
		t.Errorf("CircuitBreaker.FailureThreshold = %d, want 3", cfg.CircuitBreaker.FailureThreshold)
	}
	if cfg.CircuitBreaker.OpenTimeout != 5*time.Second {
		t.Errorf("CircuitBreaker.OpenTimeout = %v, want 5s", cfg.CircuitBreaker.OpenTimeout)
	}
	if cfg.Routes[0].UpstreamRef != "auth-service" {
		t.Errorf("UpstreamRef = %q, want 'auth-service'", cfg.Routes[0].UpstreamRef)
	}
	if cfg.Routes[0].CircuitBreaker == nil || cfg.Routes[0].CircuitBreaker.FailureThreshold != 10 {
		t.Errorf("Route CircuitBreaker.FailureThreshold = %v, want 10", cfg.Routes[0].CircuitBreaker)
	}
}

func TestLoad_RateLimit_CircuitBreaker(t *testing.T) {
	path := writeTempConfig(t, `
rate_limit:
  capacity: 100
  refill_rate_per_sec: 10
  redis_addr: "localhost:6379"
  redis_timeout_ms: 200
  circuit_breaker:
    enabled: true
    failure_threshold: 4
    open_timeout: "8s"
    half_open_max_probes: 3
    half_open_success_threshold: 3
routes:
  - name: "root"
    method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}

	if cfg.RateLimit.CircuitBreaker == nil {
		t.Fatalf("RateLimit.CircuitBreaker is nil, want non-nil")
	}
	if !cfg.RateLimit.CircuitBreaker.Enabled {
		t.Errorf("RateLimit.CircuitBreaker.Enabled = false, want true")
	}
	if cfg.RateLimit.CircuitBreaker.FailureThreshold != 4 {
		t.Errorf("RateLimit.CircuitBreaker.FailureThreshold = %d, want 4", cfg.RateLimit.CircuitBreaker.FailureThreshold)
	}
	if cfg.RateLimit.CircuitBreaker.OpenTimeout != 8*time.Second {
		t.Errorf("RateLimit.CircuitBreaker.OpenTimeout = %v, want 8s", cfg.RateLimit.CircuitBreaker.OpenTimeout)
	}
}
