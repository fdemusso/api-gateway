# Sprint Plan: Redis-Backed Distributed Rate Limiting

## Obiettivo
Sostituire il rate limiting in-memory con un'implementazione basata su **Redis**, così che il limite sia **coerente tra più istanze del gateway** e il progetto sia pronto per un deployment containerizzato. Questa slice trasforma il gateway in un sistema **distribuito e deployabile via Docker Compose**, senza cambiare la logica di rate limiting (token bucket, 429, Retry-After).

## Perché esiste
Con la baseline in-memory, ogni istanza del gateway ha il proprio stato di rate limiting. Questo è accettabile per test locali, ma:
- non riproduce un comportamento reale da gateway distribuito
- non permette di mostrare un progetto “production-like” su CV
- non giustifica l’uso di Docker Compose con Redis

Questa slice colma il gap: il gateway diventa un componente che **richiede Redis** e che può essere scalato orizzontalmente mantenendo enforcement coerente del rate limit.

## Contesto
- Il rate limiting esiste già (token bucket, per API key, 429, Retry-After).
- La pipeline è: `Auth → Rate Limit → Proxy`.
- L’osservabilità ha già `outcome="rate_limited"`.

## Scope
- Introduzione di un **client Redis** (Go) configurabile tramite `redis_addr` / `GATEWAY_REDIS_ADDR`.
- Spostamento dello stato del token bucket in **Redis**, con schema di chiavi tipo `ratelimit:{api_key}`.
- Implementazione di un **Lua script atomico** che esegue:
  - calcolo refill token
  - check availability
  - consume 1 token
  - ritorno: `allowed` / `rejected` + `retry_after_seconds`
- Mantenimento della **stessa logica di rate limiting** (capacity, refill_rate) già esistente.
- Configurazione del **docker-compose** con:
  - gateway
  - Redis
  - mock upstream
  - rete interna
- Gestione del **fallback Redis down**:
  - comportamento scelto: **fail-closed** (429/503) con log e outcome dedicato.
- Aggiornamento di:
  - logging strutturato (outcome tipo `redis_unreachable` o `gateway_error`)
  - metriche (nuovo outcome per fallimenti Redis).

## Non-Goals
- Redis Cluster / Sentinel.
- Rate limiting per route, per IP, o per consumer tier.
- Dashboard di monitoring.
- Ottimizzazioni premature (es. connessioni Redis multiple, pooling avanzato).
- JWT / altre forme di auth.

## Design Decisions
- **Algoritmo:** token bucket, identico alla baseline.
- **Chiave Redis:** `ratelimit:{api_key}`.
- **Atomicità:** tutto il check-and-consume in un **singolo Lua script**.
- **Fail policy:** Redis non disponibile → **fail-closed** (429/503), non bypass.
- **Configurazione:**
  - `redis_addr` / `GATEWAY_REDIS_ADDR`
  - `redis_timeout_ms` (opzionale)
- **Docker:**
  - Redis come servizio separato in `docker-compose.yml`
  - gateway configurato con `REDIS_ADDR=redis:6379`
  - mock upstream incluso nel compose per test end-to-end

## Posizione nel flusso
La pipeline resta:
1. `X-API-Key` validation
2. **Rate limit su Redis**
3. Proxy verso upstream

## Osservabilità
- Log: stesso formato, con outcome:
  - `rate_limited` (429)
  - `redis_unreachable` (fallback Redis down)
- Metriche:
  - `requests_total` / `request_duration_seconds_total` con outcome `redis_unreachable`
  - `rate_limited` resta invariato

## Outcome atteso
Alla fine dello sprint:
- `docker compose up` avvia gateway + Redis + upstream
- rate limit coerente anche con più repliche del gateway
- fallback Redis down gestito e registrato
- README aggiornato con istruzioni di avvio dello stack

## Prossimo passo dopo questo
- Benchmark reali con più istanze del gateway
- Hardening finale e polish README per CV