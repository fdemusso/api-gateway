# 1. Feature Definition and Core Value
Proteggere i servizi upstream e l'infrastruttura del gateway da sovraccarichi, attacchi DoS involontari o abusivi applicando un meccanismo di Rate Limiting in-memory per ciascuna API Key autenticata. La feature garantisce stabilità e fair use del data port `:8080` senza aggiungere dipendenze esterne.

# 2. Domain Boundaries and Business Rules
* **Entità coinvolte**: `APIKey` (identificatore del client autenticato), `TokenBucket` (stato del bucket per singola chiave), `RateLimitPolicy` (definizione globale dei limiti).
* **Posizionamento in Pipeline**: Il Rate Limiter deve essere eseguito esclusivamente DOPO l'esito positivo del middleware di API Key Authentication e PRIMA dell'inoltro (proxying) verso l'upstream.
* **Isolamento dell'Amministrazione**: La porta di metriche/management `:9090` è del tutto esclusa dalla logica di rate limiting.
* **Isolamento di Stato**: Lo stato dei bucket risiede interamente in memoria locale (mono-istanza). Nessuna dipendenza da storage distribuito (es. Redis) o persistenza.
* **Regola di Allocazione (Lazy Allocation)**: I Token Bucket vengono allocati in memoria in maniera lazy alla prima richiesta autenticata ricevuta da una specifica API Key.
* **Configurazione Globale Uniforme**: Tutte le API Key condividono la medesima configurazione globale composta da due parametri: `capacity` (numero massimo di token accumulabili/burst max) e `refill_rate_per_sec` (frequenza di rigenerazione token al secondo).

# 3. Primary Requirements (User Stories)
* AS AN API Operator I WANT TO enforce a global per-API-key rate limit SO THAT no single valid client can overwhelm the upstream services with excess requests.
* AS AN API Consumer I WANT TO receive a 429 Too Many Requests response with a Retry-After header when exceeding my allowed request rate SO THAT I know when it is safe to resume sending requests.
* AS AN Operations Engineer I WANT rate limiting events logged and exposed as metrics with status 429 and outcome "rate_limited" SO THAT I can monitor client throttling in real time.

# 4. Secondary Requirements and Logical Constraints
* **Algoritmo Token Bucket**: Ogni API Key autenticata possiede un Token Bucket in-memory che memorizza il conteggio token corrente e il timestamp dell'ultimo aggiornamento.
* **Calcolo del Refill**: Al momento dell'arrivo di una richiesta, i nuovi token vengono calcolati in funzione del tempo trascorso dall'ultima richiesta e del `refill_rate_per_sec`, fino a un massimo pari a `capacity`. Se è presente almeno 1 token, la richiesta procede e il conteggio token viene decrementato di 1.
* **Gestione Superamento Limite (HTTP 429)**: Se i token sono insufficienti (< 1), la richiesta viene immediatamente bloccata restituendo uno status HTTP `429 Too Many Requests` con body generico.
* **Header `Retry-After`**: Le risposte HTTP `429` devono includere l'header HTTP `Retry-After` valorizzato con il tempo stimato (in secondi interi arrotondati per eccesso / `ceil`) necessario affinché il bucket rigeneri almeno 1 token. Il valore minimo consentito dell'header `Retry-After` è `1`.
* **Sicurezza di Concorrenza**: La mappa in-memory contenente i bucket deve essere protetta da accessi concorrenti tramite adeguati meccanismi di sincronizzazione (es. `sync.Mutex`, `sync.RWMutex` o `sync.Map`).
* **Osservabilità e Logging**: Per ogni richiesta bloccata da rate limit, il gateway deve registrare nel log strutturato e nelle metriche Prometheus l'etichetta `status=429` e l'outcome `outcome="rate_limited"`.

# 5. Out of Scope (Discarded during sparring)
* **Header `X-RateLimit-*`**: Esclusi gli header `X-RateLimit-Limit`, `X-RateLimit-Remaining` e `X-RateLimit-Reset` per questa slice (rinviati a slice successive per mantenere la baseline minimale).
* **Rate Limiting per Route o per IP**: Escluso qualsiasi raggruppamento per endpoint, metodo HTTP o indirizzo IP client.
* **Rate Limiting Distribuito / Redis**: Escluso il supporto a cluster distribuiti o storage esterno.
* **Tiering / Limiti Differenziati per API Key**: Esclusa la configurazione di limiti diversi (basic/premium) per specifiche API Key.
* **Hot-Reload della Configurazione**: La configurazione di rate limiting viene caricata esclusivamente all'avvio dell'applicazione.
