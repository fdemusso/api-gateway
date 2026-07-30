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

func TestLoad_APIKeys(t *testing.T) {
	path := writeTempConfig(t, `
api_keys:
  - "key1"
  - "key2"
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
	if len(cfg.APIKeys) != 2 || cfg.APIKeys[0] != "key1" || cfg.APIKeys[1] != "key2" {
		t.Errorf("APIKeys = %v, want [key1 key2]", cfg.APIKeys)
	}

	t.Setenv("GATEWAY_API_KEYS", "envkey1, envkey2")
	cfgEnv, err := Load(path)
	if err != nil {
		t.Fatalf("Load with env override: %v", err)
	}
	if len(cfgEnv.APIKeys) != 2 || cfgEnv.APIKeys[0] != "envkey1" || cfgEnv.APIKeys[1] != "envkey2" {
		t.Errorf("APIKeys from env = %v, want [envkey1 envkey2]", cfgEnv.APIKeys)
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
		"empty api key": `
api_keys:
  - "valid-key"
  - "  "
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
