# 1. Feature Definition and Core Value

La prima slice del gateway ha dimostrato il ciclo minimo: ricevere una request, matchare una singola route, fare proxy verso un upstream, gestire timeout, body limit, failure contract e request correlation. Con una sola route configurata, però, il modello di routing non è mai stato realmente messo alla prova: non esiste selezione, non esiste precedence, non esiste rischio di ambiguità.

Questa slice introduce la vera capability di un gateway: una route table con più route reali, dove il gateway deve sempre scegliere la route corretta in modo deterministico o rifiutarsi esplicitamente di partire se la configurazione è ambigua. Il valore indispensabile è la prevedibilità: data una request e una route table non banale, il comportamento del gateway deve essere sempre lo stesso, mai dipendente dall'ordine del file YAML, mai frutto di un'euristica implicita.

Senza questa capability, il gateway resta una demo "single happy route" e non può reggere l'introduzione di policy di dominio successive (auth, rate limiting), che si appoggiano tutte sull'assunto che la selezione dell'upstream sia già corretta e affidabile.

# 2. Domain Boundaries and Business Rules

**Entità coinvolte:**
- **Route**: entità di configurazione con `name`, `method`, `path_prefix`, `upstream_base_url`. Nessun campo aggiuntivo in questa slice.
- **Route Table**: collezione di Route, validata come unità all'avvio del processo. Non esiste stato runtime mutabile della route table in questa slice.
- **Request in ingresso**: sorgente del match, caratterizzata da `method` e `path`.
- **Upstream**: destinazione del proxy, identificato da `upstream_base_url`; nessuna logica di load balancing o multi-upstream per route.

**Regole di dominio (ironclad):**

1. **Matching**: una request matcha una route se il `method` coincide esattamente e il `path` della request soddisfa il confronto segment-aware con `path_prefix` (match se il path è identico al prefix, oppure se il path inizia con `prefix + "/"`). Il matching non è mai basato su semplice confronto di stringa grezzo (`HasPrefix` puro).
2. **Precedence**: tra più route che matchano la stessa request, vince quella con `path_prefix` più lungo. Non esiste nessun altro tie-break: la combinazione stesso `method` + stesso `path_prefix` è per definizione una configurazione invalida, quindi non può mai presentarsi a runtime.
3. **Canonicità della configurazione**: `path_prefix` deve essere in forma canonica (deve iniziare con `/`, non deve terminare con `/` salvo il caso `/` stesso, non deve contenere `//`). Questo elimina rappresentazioni multiple equivalenti dello stesso prefix e rende affidabile il controllo dei duplicati.
4. **Validazione fail-fast**: la route table è validata come unità atomica all'avvio. Non esiste un concetto di route "parzialmente valida" o di avvio con warning: o l'intera configurazione è valida, o il processo non parte.
5. **Isolamento di dominio**: questa slice resta interamente nel dominio del routing/selezione-upstream. Non introduce middleware di traffico o sicurezza, non tocca il ciclo di vita della request oltre alla selezione della route, non introduce concetti di stato condiviso tra route (nessuna priorità esplicita, nessun peso, nessun predicate aggiuntivo). Questo mantiene la slice isolabile in un proprio `internal/<slice>` senza dipendenze incrociate verso capability future (auth, rate limiting, retries).

# 3. Primary Requirements (User Stories)

* AS A gateway operator I WANT configurare più route nella route table SO THAT posso esporre diversi path verso diversi upstream con un singolo gateway
* AS A gateway operator I WANT che il gateway scelga sempre la route più specifica quando più prefix matchano SO THAT il comportamento di routing è prevedibile anche con path annidati (es. `/api` e `/api/users`)
* AS A gateway operator I WANT che il gateway rifiuti l'avvio se la route table contiene configurazioni duplicate o ambigue SO THAT non esiste mai un comportamento di routing indefinito o dipendente dall'ordine del file
* AS A client del gateway I WANT ricevere una risposta `404` quando nessuna route matcha method e path della mia request SO THAT il fallimento è esplicito e coerente con il contratto già stabilito nella prima slice
* AS A gateway operator I WANT messaggi di errore di validazione che indicano chiaramente quale route o campo è responsabile del fallimento SO THAT posso correggere la configurazione senza dover indagare a tentativi

# 4. Secondary Requirements and Logical Constraints

**Regole di matching:**
- Il matching su `path_prefix` è segment-boundary-aware: `path_prefix = /api` matcha `/api` e `/api/users`, ma non matcha `/apikey` o qualsiasi altro path che condivide solo il prefisso di stringa senza confine di segmento.
- A parità di nessuna route matchante (method o path non coperti da nessuna route), la risposta è `404`, coerente con il contratto della prima slice.

**Regole di validazione (config rifiutata all'avvio se):**
- `name` vuoto
- `name` duplicato tra due o più route
- `method` vuoto o non appartenente alla whitelist esplicita di metodi HTTP supportati (whitelist chiusa, non stringa libera)
- `path_prefix` vuoto
- `path_prefix` non canonico (non inizia con `/`, termina con `/` salvo root, contiene `//`)
- `upstream_base_url` vuoto
- `upstream_base_url` non valido
- due route con stesso `method` e stesso `path_prefix` (duplicato esatto)

**Failure mode:**
- Se la route table è invalida, il processo termina all'avvio (fail-fast), senza fallback runtime e senza stati intermedi "operativo con warning".
- Il messaggio di errore deve indicare esplicitamente route e/o campo responsabile del fallimento.

**Vincoli temporali/stato:**
- La route table è risolta una sola volta, all'avvio. Nessun reload dinamico, nessuna mutazione a runtime in questa slice.
- I contratti di failure già stabiliti nella prima slice (`404`, `413`, `502`, `504`, request ID, JSON error body, timeout, graceful shutdown) devono restare invariati e non essere influenzati dall'introduzione di più route.

**Scenario minimo di validazione:**
- Route di esempio: `GET /api`, `GET /api/users`, `GET /api/admin`.
- `GET /api/users/42` deve matchare `/api/users` (non `/api`).
- `GET /api/admin/settings` deve matchare `/api/admin`.
- `GET /api/health` deve matchare `/api` (nessuna route più specifica applicabile).
- `POST /api/users` deve risultare in `404` se esiste solo `GET /api/users`.

# 5. Out of Scope (Discarded during sparring)

- Host-based routing
- Header matching
- Query parameter matching
- Distinzione tra exact path e prefix path come tipi distinti
- Regex routing
- Weighted routing
- Multi-upstream per route
- Load balancing
- Service discovery
- Auth / API keys
- Rate limiting
- Retries / circuit breaker
- Caching
- Readiness endpoint
- Docker Compose
- Dynamic config reload / admin API
- Plugin system
- Priority field esplicito e configurabile (la precedence è derivata unicamente dalla lunghezza del `path_prefix`, non da un valore dichiarato)
- Tie-break su parità di lunghezza del prefix: scartato perché matematicamente impossibile in un modello di prefix reale — una parità di lunghezza con overlap reale implica stringhe identiche, già coperto dal controllo di duplicato esatto (`method` + `path_prefix` uguali)
- Router engine sofisticato: la selezione resta un confronto lineare su lista ordinata/validata, nessuna struttura dati avanzata (trie, radix tree) giustificata a questo volume di route
