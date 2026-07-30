# 1. Feature Definition and Core Value
Sostituire l'implementazione in-memory del Rate Limiter con un backend **Redis distribuito e atomico**. Questa feature consente al gateway di mantenere un enforcement del rate limit coerente e distribuito tra più repliche del gateway scalate orizzontalmente in ambiente containerizzato (Docker Compose), senza alterare l'esperienza dell'API Consumer in condizioni di operatività standard.

# 2. Domain Boundaries and Business Rules
- **Entità del Dominio**:
  - `API Key / Client`: Identificatore dell'utente autenticato soggetto a quota di rate limit.
  - `Rate Limiter Policy`: Regola contenente `capacity` e `refill_rate`.
  - `Redis Storage & Lua Script`: Backend centralizzato per lo stato atomico dei token bucket.
- **Regole di Business Ferree**:
  1. **Prerequisito di Autenticazione:** Il Rate Limiter si attiva esclusivamente dopo l'esito positivo dello stadio Auth. Le richieste prive di `api_key` valida non invocano la logica su Redis e scavalcano il limiter.
  2. **Atomicità e Clock Unico:** L'elaborazione del token bucket (refill, check, consume) avvengono in un singolo script Lua atomico su Redis. La sorgente temporale per il calcolo del tempo trascorso è l'orologio interno di Redis (`redis.call('TIME')`).
  3. **Resilienza (Fail-Open):** In caso di disconnessione, timeout o indisponibilità di Redis, il gateway deve adottare la politica **fail-open** lasciando passare la richiesta all'upstream. L'evento deve essere tracciato nei log di errore ed emissione di metrica con outcome dedicato `rate_limit_backend_unavailable`.
  4. **Gestione della Memoria (TTL):** Ogni operazione di scrittura o aggiornamento del bucket su Redis imposta un TTL calcolato in modo dinamico all'interno dello script Lua secondo la formula `ceil(capacity / refill_rate) + buffer_seconds`, garantendo l'epurazione automatica dei client inattivi.

# 3. Primary Requirements (User Stories)
* AS A DevOps Engineer I WANT rate limit state stored in a shared Redis instance SO THAT rate limit policies are strictly enforced across multiple scaled gateway replicas.
* AS AN API Consumer I WANT rate limit decisions to be evaluated atomically using a Token Bucket algorithm SO THAT legitimate requests within my quota are never incorrectly throttled due to race conditions.
* AS AN API Owner I WANT the API Gateway to fail-open when Redis is unavailable SO THAT an outage of the rate limiter backend does not cascade into a service outage for upstream APIs.
* AS A System Administrator I WANT rate limit keys in Redis to automatically expire via a dynamic TTL SO THAT inactive client buckets do not permanently consume Redis memory.

# 4. Secondary Requirements and Logical Constraints
- **Gestione delle Connessioni e Timeout:**
  - Client Redis configurabile tramite `redis_addr` / `GATEWAY_REDIS_ADDR` e `redis_timeout_ms`.
  - Intercettazione di errori di rete/timeout verso Redis senza bloccare la pipeline HTTP.
- **Algoritmo Lua su Redis:**
  - Chiave di memoria: `ratelimit:{api_key}`.
  - Calcolo token rimanenti e tempo di attesa (`retry_after_seconds`).
  - Aggiornamento timestamp e token residui in un'unica transazione Lua.
  - Assegnazione del TTL dinamico alla chiave tramite `EXPIRE` nello script Lua.
- **Osservabilità e Telemetria:**
  - Registrazione log strutturati per ogni decisione (`allowed`, `rate_limited`, `rate_limit_backend_unavailable`).
  - Aggiornamento delle metriche Prometheus (`requests_total`, `request_duration_seconds_total`) con label `outcome="rate_limit_backend_unavailable"` in caso di failure del backend.
- **Ambiente di Sviluppo & Deployment:**
  - Configurazione `docker-compose.yml` contenente i servizi: `gateway`, `redis`, e `mock-upstream`.

# 5. Out of Scope (Discarded during sparring)
- **Fail-Closed su Redis Outage:** Escluso per evitare che l'indisponibilità di un componente ausiliario di controllo abbatta il traffico diretto agli upstream.
- **Risposte 429 o 503 per errori Redis:** Escluse in virtù della scelta fail-open.
- **Uso di `time.Now()` dal Gateway:** Escluso per evitare problemi di clock skew tra repliche distinte.
- **Rate Limiting basato su IP o per utenti non autenticati:** Escluso per mantenere la responsabilità della slice focalizzata esclusivamente sulle richieste autenticate.
- **Redis Cluster / Sentinel / Setup ad alta disponibilità:** Escluso per focalizzare la slice sull'integrazione base distribuita tramite docker-compose (YAGNI).
- **Rate Limiting differenziato per rotta o tier utente:** Escluso in questo sprint.
