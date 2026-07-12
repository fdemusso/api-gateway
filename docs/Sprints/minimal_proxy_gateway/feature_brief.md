# 1. Feature Definition and Core Value

Il progetto non ha ancora una baseline eseguibile. Prima di poter aggiungere qualunque capability di dominio (autenticazione, rate limiting, circuit breaker), serve un gateway HTTP minimo ma reale: riceve una richiesta, la matcha contro una route table configurata, la inoltra a un upstream, e restituisce la risposta — distinguendo esplicitamente i modi in cui questo può fallire.

Il valore indispensabile di questa slice non è "un server che fa proxy", ma un **attore operativo verificabile**: un processo che si comporta in modo osservabile e prevedibile sotto successo, fallimento di matching, fallimento di rete, timeout, e shutdown. Senza questa base, ogni slice futura erediterebbe un gateway-giocattolo che non distingue un 404 da un 502, non ha un ciclo di vita definito, e non produce segnali correlabili — costringendo a rifare il lavoro fondazionale più avanti sotto pressione di feature reali.

Percorso end-to-end che questa slice rende possibile:
`client -> gateway (match + limiti + timeout) -> upstream -> response (o errore classificato)`

# 2. Domain Boundaries and Business Rules

## Entità logiche

- **Route**: entry di configurazione che lega `(method, path prefix)` a un singolo upstream target. La route table è una lista configurata (config-list model), anche se in questo sprint contiene una sola entry popolata.
- **Upstream**: destinazione HTTP verso cui una route inoltra la richiesta. Un solo target per route — nessun load balancing, nessuna service discovery, nessuno stato di salute persistito.
- **Request in ingresso**: la richiesta del client. Porta un body di dimensione limitata e opzionalmente un header di correlazione.
- **Request ID**: identificatore di correlazione, propagato o generato dal gateway, presente in log, header upstream, e body di errore.
- **Client**: consumer HTTP esterno del gateway. Non ha visibilità sulla route table, solo sul contratto di risposta (successo o errore classificato).

## Regole di dominio (ironclad)

1. **Matching**: una richiesta matcha una route se e solo se `method` e `path prefix` corrispondono a un'entry della route table. Nessun matching su host, header, query string o regex in questa slice.
2. **Un target per route**: ogni route risolve a esattamente un upstream. Nessuna ambiguità, nessuna selezione dinamica.
3. **Contratto di fallimento a quattro classi**, ciascuna con status code distinto e body JSON `{"error": "<code>", "message": "<human-readable>", "request_id": "<id>"}`:
   - `404 Not Found` — nessuna route matcha `method + path`.
   - `413 Request Entity Too Large` — il body della richiesta eccede `max_request_body_bytes`, verificato **prima** del proxying.
   - `502 Bad Gateway` — la route esiste ma l'upstream non è raggiungibile (DNS, connection refused, errore di connessione).
   - `504 Gateway Timeout` — la route esiste, la richiesta è stata inoltrata, ma `upstream_request_timeout` è scaduto prima del completamento.
4. **Request correlation obbligatoria**: se il client invia `X-Request-Id`, il gateway lo propaga; altrimenti lo genera. In entrambi i casi lo logga, lo inoltra all'upstream nello stesso header, e lo include nel body di errore quando applicabile.
5. **Timeout come deadline unica**: `upstream_request_timeout` è un solo knob che copre connessione + elaborazione upstream + ricezione risposta come deadline complessiva. Nessuna separazione tra dial timeout, header timeout, body timeout in questa slice.
6. **Shutdown come knob separato dal timeout upstream**: `shutdown_drain_timeout` (default 5s) è un knob indipendente da `upstream_request_timeout`. Su segnale di terminazione, il gateway smette di accettare nuove connessioni e attende il drain delle richieste in-flight fino al limite del drain timeout, poi forza la chiusura.
7. **Body cap enforcement**: `max_request_body_bytes` (default 1MiB) è applicato sul body in ingresso prima di iniziare il proxying verso l'upstream. Non è un limite lato upstream, è un limite lato gateway.
8. **Logging strutturato per ogni richiesta completata**: campi minimi obbligatori — `method`, `path`, `status`, `latency`, `upstream`, `request_id`.
9. **Health check unico**: `GET /healthz` riporta solo la vitalità del processo. Nessuna readiness separata in questa slice — non esistono ancora dipendenze esterne il cui stato giustifichi una distinzione semantica da liveness.

## Confini che questa slice NON attraversa

- Non decide policy di sicurezza (auth, API key, rate limit).
- Non decide strategie di resilienza (retry, circuit breaker, backoff).
- Non gestisce stato persistente o configurazione dinamica a runtime.
- Non introduce astrazioni (interfacce, plugin, layer) per cui esiste una sola implementazione reale.

# 3. Primary Requirements (User Stories)

* AS A client dell'API I WANT inviare una richiesta HTTP al gateway su una route configurata SO THAT ricevo la risposta dell'upstream corrispondente senza dover conoscere l'indirizzo reale del servizio.

* AS A operatore del gateway I WANT che ogni richiesta produca un log strutturato con method, path, status, latency, upstream e request ID SO THAT posso diagnosticare comportamento e performance senza strumentazione aggiuntiva.

* AS A client dell'API I WANT ricevere un errore classificato (404, 413, 502, 504) con un body JSON coerente quando qualcosa fallisce SO THAT posso distinguere programmaticamente un problema di routing da un problema di rete da un problema di timeout da un problema di dimensione della richiesta.

* AS A operatore del gateway I WANT correlare i log del gateway con i log dell'upstream tramite un request ID condiviso SO THAT posso ricostruire il percorso di una singola richiesta sotto concorrenza.

* AS A operatore che effettua un deploy I WANT che il gateway si arresti in modo controllato su segnale di terminazione, drenando le richieste in-flight entro un tempo limite SO THAT non perdo richieste in corso né lascio il processo appeso indefinitamente.

* AS A operatore del gateway I WANT verificare la vitalità del processo tramite un endpoint dedicato SO THAT posso collegare un liveness check minimale senza inventare stato che non esiste ancora.

* AS A client dell'API I WANT che richieste con body oversize vengano rifiutate prima di raggiungere l'upstream SO THAT il gateway non diventi un vettore di esaurimento risorse verso i servizi a valle.

# 4. Secondary Requirements and Logical Constraints

- **Ordine di validazione**: il controllo su `max_request_body_bytes` deve avvenire prima del tentativo di proxying — un body oversize non deve mai raggiungere la fase di connessione upstream.
- **Determinismo del matching**: con una sola route popolata in questo sprint, non emergono ancora casi di ambiguità tra route sovrapposte; la regola di priorità tra prefissi multipli è esplicitamente rimandata a quando esisteranno realmente più entry in conflitto.
- **Distinzione 502 vs 504**: un fallimento di connessione (DNS, connection refused) e uno scadere della deadline sono eventi diversi e devono produrre codici diversi — un unico "proxy failed" generico è esplicitamente rifiutato perché nasconde l'informazione più utile del comportamento del gateway.
- **Il drain timeout non riusa il timeout upstream**: sono due concetti distinti (tempo di vita di una singola richiesta upstream vs tempo massimo di spegnimento del processo) e devono restare knob separati anche se in questo sprint hanno valori comparabili.
- **Verificabilità del contratto di fallimento**: l'upstream mock deve esporre un modo controllabile di produrre latenza sufficiente a superare `upstream_request_timeout` (per provare il path 504). Il path 502 non richiede una feature dedicata del mock — è sufficiente configurare una route verso un target non raggiungibile.
- **Header di correlazione bidirezionale**: il request ID generato o propagato dal gateway deve comparire sia nell'header inoltrato all'upstream sia, quando la risposta è un errore, nel body JSON restituito al client.
- **Nessuna configurazione dinamica**: la route table, i timeout e i limiti sono caricati all'avvio. Un cambiamento richiede un riavvio del processo — non è prevista alcuna forma di reload a runtime in questa slice.
- **Ambiente locale a due processi**: il flusso di sviluppo previsto è due processi separati avviati con `go run` (gateway e upstream mock) in terminali distinti, senza orchestrazione container.

# 5. Out of Scope (Discarded during sparring)

- Readiness endpoint separato da liveness — scartato perché senza dipendenze esterne variabili non aggiunge informazione distinta da `/healthz`.
- Docker Compose per l'ambiente di sviluppo locale — scartato per questo sprint: nessun onboarding di altri contributor, nessuna CI/dev parity da garantire ancora, nessun secondo servizio reale da coordinare oltre al mock. Riconsiderare quando una di queste condizioni diventa vera.
- Matching su host, header, query string o pattern regex — rimandato: il matching su method + path prefix è il minimo sufficiente per questa slice.
- Load balancing e service discovery — nessun target multiplo per route, nessuno stato di salute upstream da tracciare.
- Timeout granulari separati (dial timeout, response header timeout, body timeout) — sostituiti da un'unica deadline end-to-end sulla richiesta proxata; la granularità è tuning prematuro rispetto all'MVP.
- Riuso del timeout upstream come drain timeout di shutdown — i due concetti restano knob indipendenti.
- Reload dinamico della configurazione, admin API, persistenza, Redis, plugin system — nessuna di queste ha un secondo consumer reale che ne giustifichi l'introduzione ora.
- Autenticazione (JWT, API key), rate limiting, retry, circuit breaker, caching — esplicitamente riservati a slice successive; introdurli ora significherebbe costruire su una base di proxying non ancora provata.
- Trasformazione avanzata di request/response — questa slice inoltra il body così com'è, entro il limite di `max_request_body_bytes`.
- Benchmark di performance seri — la validazione di questa slice è funzionale (comportamento corretto sotto successo e sotto le quattro classi di fallimento), non prestazionale.
- Tracing distribuito, `traceparent`, span, OpenTelemetry — il request ID è il minimo sufficiente per la correlazione manuale; l'osservabilità enterprise resta fuori scope.
