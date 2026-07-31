# 1. Feature Definition and Core Value

L'API Gateway attualmente non dispone di una protezione fail-fast quando i servizi upstream HTTP subiscono degrado, outage o indisponibilità di rete. In tali condizioni, le richieste HTTP in arrivo rimangono bloccate in attesa dei timeout di connessione/esecuzione, causando un accumulo incontrollato di goroutine e connessioni aperte nel Gateway (effetto *Thundering Herd*) con conseguente rischio di crash a catena dell'intera infrastruttura.

**Valore Principale:** Implementare un meccanismo di **Circuit Breaker per Upstream HTTP** operante *in-memory* per singola istanza Gateway. Il Circuit Breaker monitora lo stato di salute dei servizi upstream logici e intercetta tempestivamente i guasti, bloccando le richieste con un fallimento rapido (*fail-fast* `503 Service Unavailable` ed header di diagnostica) in stato `Open`, permettendo all'upstream degradato di recuperare senza essere sopraffatto e garantendo la ripresa controllata tramite probe in stato `Half-Open`.

---

# 2. Domain Boundaries and Business Rules

- **Entità Logica Target:** Il circuito è associato unicamente all'**Upstream Logico** (identificato da `upstream_ref` / `upstream.name`).
- **Isolamento dello Stato:** 
  - Lo stato di ciascun Circuit Breaker vive esclusivamente *in-memory* nella singola istanza/pod di API Gateway. Nessuna sincronizzazione distribuita o coordinazione cluster-wide tra i pod.
  - Rotte differenti che fanno riferimento allo stesso upstream logico condividono lo stesso circuito. Rotte con upstream distinti hanno circuiti completamente isolati.
  - Nessuna dipendenza o accoppiamento con il modulo di Rate Limiting o con Redis (il comportamento del Rate Limiter durante outage Redis rimane separato e in *fail-open*).
- **Concorrenza e Thread Safety:** Lo stato del circuito per ciascun upstream deve essere completamente thread-safe (protetto da mutex o primitive atomiche), consentendo l'accesso e l'aggiornamento sicuro da goroutine concorrenti.
- **Regole della State Machine:**
  - `Closed` (Stato normale): Le richieste trasmettono regolarmente all'upstream. Si contano i fallimenti consecutivi su tutte le richieste normali. Se i fallimenti consecutivi raggiungono `failure_threshold`, il circuito transita a `Open`.
  - `Open` (Stato di blocco fail-fast): Tutte le richieste verso l'upstream vengono rifiutate immediatamente con risposte `503 Service Unavailable` e non viene inviato alcun traffico di rete verso l'upstream. Rimane in questo stato per la durata definita da `open_timeout`. Scaduto il timeout, transita a `Half-Open`.
  - `Half-Open` (Stato di verifica/probe): Permette il passaggio di un numero limitato di richieste probe (`half_open_max_probes`). I fallimenti in questo stato sono tracciati separatamente sulle sole richieste probe. Se vengono accumulati `half_open_success_threshold` successi consecutivi, il circuito si richiude tornando in `Closed`. Al primo singolo errore su una richiesta probe, il circuito torna immediatamente in `Open`.

---

# 3. Primary Requirements (User Stories)

* AS A Gateway Administrator I WANT to configure an HTTP Circuit Breaker per logical upstream SO THAT the gateway automatically detects upstream failure and isolates unhealthy backend services.
* AS A Client Application I WANT to receive an immediate 503 response with explicit diagnostic headers when an upstream is unavailable SO THAT my call fails fast without hanging and can schedule retries using `Retry-After`.
* AS AN Upstream Service Developer I WANT my service to be shielded from gateway traffic during outages SO THAT it can recover cleanly without experiencing thundering herds upon restart.

---

# 4. Secondary Requirements and Logical Constraints

- **Classificazione dei Fallimenti:**
  - *Transport Errors:* Errore di connessione (connection refused, TCP reset, unexpected EOF, TLS handshake failure).
  - *Timeouts:* Timeout di connessione o di read/write round-trip verso l'upstream.
  - *HTTP Failure Statuses:* Risposte HTTP `502 Bad Gateway`, `503 Service Unavailable`, `504 Gateway Timeout`.
  - *HTTP 500 Internal Server Error:* Escluso di default dai conteggi di errore per evitare falsi positivi da bug applicativi, ma reso opzionalmente abilitabile tramite il flag `count_http_500`.
  - *Latenza:* La lentezza di risposta NON è considerata come trigger di fallimento in questo sprint.
- **Parametri Configurabili del Circuito:**
  - `failure_threshold`: Numero di errori consecutivi in `Closed` per aprire il circuito (default: 5).
  - `open_timeout`: Durata dello stato Open prima di tentare il probe (default: 10s).
  - `half_open_max_probes`: Numero massimo di richieste probe simultanee ammesse in Half-Open (default: 3).
  - `half_open_success_threshold`: Numero di successi consecutivi in Half-Open richiesti per tornare in Closed (default: 3).
- **Formattazione Risposta Fail-Fast (Stati Open o Half-Open saturo):**
  - **Status Code:** `503 Service Unavailable`.
  - **Header HTTP:**
    - `X-Circuit-Breaker: open`
    - `X-Upstream: <upstream_ref>`
    - `Retry-After: <open_timeout_in_seconds>` (valore intero fisso pari a `open_timeout`, es. `10`).
  - **Payload JSON:**
    ```json
    {
      "error": "circuit_breaker_open",
      "upstream": "<upstream_ref>",
      "message": "upstream temporarily unavailable"
    }
    ```
- **Requisiti di Osservabilità e Metriche:**
  - `circuit_breaker_state{upstream}` (Gauge: `0` = Closed, `1` = Open, `2` = Half-Open).
  - `circuit_breaker_trip_total{upstream}` (Counter: totale scatti in stato Open).
  - `circuit_breaker_requests_short_circuited_total{upstream}` (Counter: totale richieste bloccate in fail-fast).
  - `circuit_breaker_half_open_probes_total{upstream, result}` (Counter: totale richieste probe eseguite e relativo esito `success` o `failure`).

---

# 5. Out of Scope (Discarded during sparring)

- **Fallback In-Memory del Rate Limiter per Outage Redis:** Discardato dal pacchetto per evitare sovraccarico di dominio. La gestione Redis resta fail-open nel middleware di rate limit.
- **Circuit Breaker Distribuito / Sincronizzato:** Nessun coordinamento via Redis/gRPC tra le istanze del gateway; lo stato rimane strictly in-memory locale al pod per garantire basse latenze ed evitare Single Point of Failure.
- **Latenza o Sliding-Window Statistical Triggers:** Esclusi calcoli percentuali complessi o finestre temporali scorrevoli basate sulla latenza per evitare falsi positivi dovuti a spike di traffico transitori.
- **Granularità per Singola Rotta URL o per Client IP:** Il circuito non traccia la rotta completa né i singoli client consumer, ma esclusivamente il backend target (`upstream_ref`).
