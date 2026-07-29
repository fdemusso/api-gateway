# idea.md

## Titolo
Evoluzione della Route Table: più route reali, precedence deterministica e validazione fail-fast della configurazione

## Perché esiste
La prima slice ha dimostrato che il gateway può ricevere una request, matchare una route, fare proxy verso un upstream e gestire in modo corretto timeout, body limit, failure contract e request correlation. Quella base è sufficiente per una demo tecnica minima, ma non ancora per un gateway credibile: una route sola non esercita davvero il modello di routing.

La prossima capability reale del sistema è rendere la route table qualcosa di più vicino a un gateway vero:
- più route reali in configurazione
- matching deterministico
- precedence chiara in presenza di overlap
- invalidazione esplicita di configurazioni ambigue o rotte duplicate

Questa slice non introduce nuove policy di sicurezza o traffico. Rafforza il cuore del dominio gateway: la selezione corretta e prevedibile dell’upstream target.

## Problema
Con una sola route configurata, il modello attuale non prova ancora diversi aspetti critici:
- se più route coexistono senza ambiguità
- quale route vince quando più path prefix matchano la stessa request
- come il gateway si comporta davanti a configurazioni duplicate o incoerenti
- se il bootstrap fallisce in modo sicuro quando la route table è invalida

Senza questa slice, il gateway resta troppo vicino a una demo “single happy route” e troppo lontano da una base solida per introdurre slice successive come auth o rate limiting.

## Obiettivo
Estendere il gateway per supportare una route table con più route reali, mantenendo il contratto di routing semplice ma rigoroso:
- route match su `method + path_prefix`
- precedence deterministica
- configurazione validata all’avvio
- nessuna ambiguità silenziosa
- nessun comportamento dipendente dall’ordine casuale del file YAML

## Scope
Incluso:
- supporto effettivo a più route nella configurazione
- almeno 3 route reali nello scenario di esempio
- validazione strutturale della route table all’avvio
- matching deterministico su `method + path_prefix`
- regola esplicita di precedence tra path prefix sovrapposti
- bootstrap fail-fast se la config è invalida
- test automatici per route precedence e config invalid
- aggiornamento della documentazione minima di configurazione

Escluso:
- host-based routing
- header matching
- query matching
- exact path vs prefix path come tipi distinti
- regex routing
- weighted routing
- multi-upstream per route
- load balancing
- service discovery
- auth
- api keys
- rate limiting
- retries
- circuit breaker
- caching
- readiness endpoint
- Docker Compose
- dynamic config reload
- admin API
- plugin system

## Scelta intenzionale
Questa slice resta nel dominio del routing puro. Non aggiunge middleware nuovi e non anticipa capability future.

L’obiettivo non è “preparare” il gateway a tutto, ma rendere corretto e credibile il suo comportamento quando esistono più route. La domanda guida è semplice:

“data una request e una route table non banale, il gateway sceglie sempre la route giusta o fallisce in modo esplicito?”

## Modello di route
Per questa slice, ogni route continua ad avere esattamente questi campi:
- `name`
- `method`
- `path_prefix`
- `upstream_base_url`

Non si introducono nuovi campi.

Motivo:
- il modello attuale è sufficiente per esercitare il problema reale
- aggiungere host, priority esplicita o header predicates allargherebbe il dominio troppo presto

## Regola di matching
Una request matcha una route se:
- il metodo HTTP coincide
- il path della request inizia con `path_prefix`

## Regola di precedence
Se più route matchano la stessa request, vince:
1. la route con `path_prefix` più lungo
2. a parità di lunghezza, la configurazione è considerata invalida e il gateway deve fallire all’avvio

Questa è una decisione deliberata.

Motivo:
- il path prefix più specifico è una regola naturale e coerente con il comportamento di molti sistemi gateway e routing path-based [web:176][web:177][web:178]
- introdurre tie-break impliciti basati sull’ordine nel file YAML renderebbe il comportamento fragile e meno leggibile
- se due route hanno stesso metodo e stesso prefisso, o sono semanticamente indistinguibili, il sistema deve respingere la config

## Configurazioni invalide
La configurazione deve essere rifiutata all’avvio nei seguenti casi:
- `name` vuoto
- `method` vuoto o non valido
- `path_prefix` vuoto
- `path_prefix` non assoluto o malformato
- `upstream_base_url` vuoto
- `upstream_base_url` non valido
- due route con stesso `method` e stesso `path_prefix`
- due route che producono lo stesso livello di precedenza per lo stesso metodo senza una regola deterministica per distinguerle

Il gateway non deve mai partire con una route table “più o meno valida”.

## Failure mode della configurazione
Se la route table è invalida:
- il processo deve fallire all’avvio
- il messaggio di errore deve essere leggibile e indicare la route o il campo responsabile
- non deve esistere fallback runtime
- non devono esistere warning che lasciano il gateway operativo in stato ambiguo

Questa scelta è parte del dominio operativo del progetto: config rotta = boot negato.

## Outcome atteso
Alla fine dello sprint deve essere possibile:
1. definire più route reali nel file di configurazione
2. avviare il gateway con una route table valida
3. inoltrare correttamente richieste diverse verso upstream diversi
4. verificare che una route più specifica vinca su una più generica
5. verificare che route duplicate o ambigue blocchino l’avvio
6. mantenere invariati i contratti già fissati nella prima slice: `404`, `413`, `502`, `504`, request ID, JSON error body, timeout e graceful shutdown

## Scenario minimo di esempio
La configurazione di esempio deve includere almeno route come:
- `GET /api`
- `GET /api/users`
- `GET /api/admin`

Con questa semantica attesa:
- `GET /api/users/42` -> matcha `/api/users`
- `GET /api/admin/settings` -> matcha `/api/admin`
- `GET /api/health` -> matcha `/api`
- `POST /api/users` -> non matcha nessuna route se esiste solo `GET /api/users`, quindi `404`

## Deliverable
- route table multi-route funzionante
- regola di precedence implementata e documentata
- validazione fail-fast della configurazione
- config di esempio aggiornata con più route
- test automatici su matching e precedence
- test automatici su config invalida
- aggiornamento README/config docs minimi

## Validation
Validazione minima accettata:
- `go test ./...`
- test di matching corretto su più route
- test che il prefisso più lungo vinca sempre
- test che route duplicate blocchino l’avvio
- test che upstream URL invalidi blocchino l’avvio
- test che method invalidi blocchino l’avvio
- verifica che i failure contract della prima slice restino invariati

## Design constraints
- niente router engine sofisticato se basta ordinare e validare una lista
- niente priority field configurabile in questa fase
- niente astrazioni premature per supportare future strategie di matching
- niente dipendenza dall’ordine accidentale delle route nel file YAML
- niente nuove capability di traffico o sicurezza in questa slice
- niente refactor cosmetici scollegati dal routing multi-route

## Note di processo
Questa slice chiude il tema “routing minimo credibile”. Dopo di essa, il gateway non sarà più una pipeline single-route ma una base solida per introdurre vere policy di dominio sopra una selezione dell’upstream già affidabile.

Il criterio di successo non è “più codice”, ma questo:
- la route scelta è sempre prevedibile
- la config invalida viene rifiutata subito
- non esistono ambiguità silenziose