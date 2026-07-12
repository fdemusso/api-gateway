# idea.md

## Titolo
Bootstrap del Gateway: server eseguibile, config minima, routing statico e reverse proxy verso un upstream mock

## Perché esiste
Il progetto deve partire da una base reale, eseguibile e misurabile, non da astrazioni o stub. Prima di introdurre feature come JWT, API keys, rate limiting o circuit breaker, serve un gateway minimo che accetti richieste HTTP, carichi una configurazione semplice, esponga endpoint operativi di base e inoltri traffico verso un upstream definito in configurazione.

Questa idea crea il primo percorso end-to-end del sistema:
client -> gateway -> upstream -> response

Senza questa base, ogni slice successiva rischia di appoggiarsi su interfacce premature, fake adapters o "future-proofing" inutile.

## Problema
Attualmente non esiste ancora una baseline concreta del progetto. Mancano:
- entrypoint eseguibile del gateway
- struttura iniziale coerente con Go + VSA
- bootstrap di configurazione
- server HTTP con lifecycle pulito
- prima route gateway reale
- reverse proxy minimo
- health/readiness endpoint
- logging strutturato basilare
- ambiente locale con upstream mock per test manuali

## Obiettivo
Creare la prima slice utile del progetto che permetta di:
- avviare il gateway in locale
- caricare una configurazione minima da file/env
- definire almeno una route statica
- fare proxy verso un upstream mock
- osservare richieste e risposta con logging strutturato
- verificare che il gateway sia vivo con `/healthz`
- avere una baseline pulita per gli sprint successivi

## Scope
Incluso:
- setup iniziale repository Go se non già completato
- struttura cartelle coerente con VSA pragmatica
- config loader minimo
- server HTTP
- graceful shutdown
- route matching minimale, solo casi semplici
- reverse proxy base per una route configurata
- upstream mock locale
- endpoint `/healthz`
- logging strutturato per request completion
- docker compose minimo per sviluppo locale
- test minimi utili dove il valore è immediato

Escluso:
- JWT
- API keys
- rate limiting
- retries
- circuit breaker
- caching
- service discovery
- dynamic config reload
- admin API
- persistence
- Redis
- plugin system
- request/response transformation avanzata
- benchmark seri di performance

## Outcome atteso
Alla fine dello sprint deve essere possibile:
1. avviare un upstream mock locale
2. avviare il gateway
3. chiamare una route tipo `/api/test`
4. vedere il forwarding corretto verso l’upstream
5. ricevere la risposta dell’upstream attraverso il gateway
6. avere log strutturati con almeno method, path, status, latency, upstream
7. verificare `/healthz`

## Vertical Slice iniziale
La prima slice non è “infrastructure generica”, ma una capability verticale del dominio:

**Slice: proxy-routing-basic**

Responsabilità della slice:
- definire il contratto di route gateway minimo
- matchare una richiesta entrante
- risolvere l’upstream target
- inoltrare la richiesta
- restituire la risposta
- produrre segnali minimi osservabili

## Design constraints
- niente interfacce introdotte “per il futuro” se esiste una sola implementazione
- niente layer repository/service/handler se la slice non ne ha bisogno
- niente config system enterprise
- niente plugin engine
- niente astrazioni su proxy o router senza una seconda implementazione reale
- niente stub per auth o rate limiting “che useremo dopo”
- il codice shared deve nascere solo se almeno due slice ne hanno davvero bisogno

## Configurazione iniziale minima
Configurazione minima accettabile:
- porta HTTP del gateway
- timeout base upstream
- una lista di route statiche
- URL upstream per ogni route

Esempio concettuale:
- listen address: `:8080`
- route prefix: `/api/test`
- upstream target: `http://mock-service:8081`

## Deliverable
- gateway avviabile con un singolo comando
- file di configurazione di esempio
- upstream mock locale
- struttura iniziale coerente con progetto Go
- prima route reverse-proxied funzionante
- health endpoint
- log strutturati
- README minimo per run locale

## Validation
Validazione minima accettata:
- `go test ./...`
- lint e format puliti
- test manuale locale della route proxata
- test manuale di `/healthz`
- verifica graceful shutdown senza crash
- verifica che l’upstream riceva davvero la request inoltrata

## Note di processo
Questa idea è intenzionalmente piccola e fondazionale. Non anticipa slice future. Serve a creare la prima capacità reale del sistema e una baseline su cui iterare sprint dopo sprint in stile agile.

La domanda guida per le prossime fasi sarà:
“qual è la più piccola capability di gateway che aggiunge valore reale sopra questa base?”