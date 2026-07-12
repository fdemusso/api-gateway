# API Gateway — Minimal Proxy Gateway

Single-target HTTP reverse-proxy gateway: matches a request against a
configured route table by method + path prefix, forwards it to the route's
upstream under an end-to-end deadline and a request body cap, and returns
either the upstream response or one of four classified errors
(`404` / `413` / `502` / `504`) with a correlation id.

## Run locally (two processes)

**Terminal 1 — mock upstream:**

```sh
go run ./cmd/mockupstream
```

Listens on `:9000` by default (`-addr` to override). Echoes the received
`X-Request-Id` and supports `?delay=<duration>` to simulate a slow response.

**Terminal 2 — gateway:**

```sh
cp configs/gateway.example.yaml configs/gateway.yaml
go run ./cmd/gateway
```

Listens on `:8080` by default. Config path can be overridden with
`-config <path>` or `GATEWAY_CONFIG_PATH`.

## Try each outcome

```sh
# 200 — success passthrough
curl -i http://localhost:8080/

# 404 — no route matches
curl -i http://localhost:8080/does-not-exist-as-a-route-prefix-mismatch
# (with the example config's "/" prefix this always matches; remove/adjust
# the route or request a different method to see 404)
curl -i -X DELETE http://localhost:8080/

# 413 — oversized body
head -c 2000000 </dev/urandom > /tmp/big.bin
curl -i --data-binary @/tmp/big.bin http://localhost:8080/

# 502 — upstream unreachable (point the example config's upstream at a closed port, e.g. :9999)
curl -i http://localhost:8080/

# 504 — upstream slower than upstream_request_timeout
curl -i "http://localhost:9000/?delay=30s"   # direct call to mock upstream to confirm the knob works
# then, with upstream_request_timeout below the delay:
curl -i "http://localhost:8080/?delay=30s"

# graceful shutdown: send SIGTERM to the gateway process while a request is
# in flight (e.g. during a slow /?delay= call) — the in-flight request
# completes before the process exits.
```

## Config

See `configs/gateway.example.yaml`. Durations are strings (`"5s"`, `"15s"`).
Env overrides (win over the YAML file): `GATEWAY_LISTEN_ADDR`,
`GATEWAY_SHUTDOWN_DRAIN_TIMEOUT`, `GATEWAY_MAX_REQUEST_BODY_BYTES`,
`GATEWAY_UPSTREAM_REQUEST_TIMEOUT`. Routes are file-only.

## Tests

```sh
go test ./...
go test -race ./...
go test -tags=integration ./test/integration/...
```
