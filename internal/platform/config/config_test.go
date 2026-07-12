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
  - method: "GET"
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
	if cfg.ShutdownDrainTimeout != defaultShutdownDrainTimeout {
		t.Errorf("ShutdownDrainTimeout = %v, want %v", cfg.ShutdownDrainTimeout, defaultShutdownDrainTimeout)
	}
	if cfg.MaxRequestBodyBytes != defaultMaxRequestBodyBytes {
		t.Errorf("MaxRequestBodyBytes = %d, want %d", cfg.MaxRequestBodyBytes, defaultMaxRequestBodyBytes)
	}
	if cfg.UpstreamRequestTimeout != defaultUpstreamRequestTimeout {
		t.Errorf("UpstreamRequestTimeout = %v, want %v", cfg.UpstreamRequestTimeout, defaultUpstreamRequestTimeout)
	}
}

func TestLoad_DurationParsing(t *testing.T) {
	path := writeTempConfig(t, `
listen_addr: ":9090"
shutdown_drain_timeout: "10s"
upstream_request_timeout: "2m"
routes:
  - method: "GET"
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
routes:
  - method: "GET"
    path_prefix: "/"
    upstream: "http://localhost:9000"
`)

	t.Setenv("GATEWAY_LISTEN_ADDR", ":7070")
	t.Setenv("GATEWAY_UPSTREAM_REQUEST_TIMEOUT", "30s")

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load: %v", err)
	}
	if cfg.ListenAddr != ":7070" {
		t.Errorf("ListenAddr = %q, want :7070 (env override)", cfg.ListenAddr)
	}
	if cfg.UpstreamRequestTimeout != 30*time.Second {
		t.Errorf("UpstreamRequestTimeout = %v, want 30s (env override)", cfg.UpstreamRequestTimeout)
	}
}

func TestLoad_ValidationRejectsBadRoute(t *testing.T) {
	cases := map[string]string{
		"missing method": `
routes:
  - path_prefix: "/"
    upstream: "http://localhost:9000"
`,
		"missing path_prefix": `
routes:
  - method: "GET"
    upstream: "http://localhost:9000"
`,
		"missing upstream": `
routes:
  - method: "GET"
    path_prefix: "/"
`,
		"no routes": `
listen_addr: ":8080"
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
