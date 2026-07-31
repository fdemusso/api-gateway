# Idea: Resilienza Rate Limiter (Fallback In-Memory) e Circuit Breaker

## 1. Problema e Contesto
Attualmente l'API Gateway adotta una strategia *Fail-Open* pura quando la componente di Rate Limiting basata su Redis subisce latenze elevate o un outage totale. In queste condizioni:
* Ogni richiesta attende il timeout di connessione/esecuzione verso Redis.
* Se Redis non risponde o fallisce, il Rate Limiter lascia passare incondizionatamente il 100% del traffico verso gli upstream.
* Questo provoca un effetto **Thundering Herd** (sovraccarico simultaneo di goroutine e connessioni in attesa) che rischia di causare un crash a catena dell'infrastruttura sottostante.

## 2. Proposta di Soluzione (Raw Concept)

L'idea consiste nell'integrare due meccanismi complementari di resilienza:

### A. Rate Limiter Locale di Fallback (In-Memory)
* In presenza di fallimenti o timeout della chiamata a Redis, il Rate Limiter attiva automaticamente un fallback basato su un Token Bucket in-memory locale (per-istanza).
* Invece di lasciar passare indiscriminatamente ogni richiesta in *Fail-Open*, l'istanza applica dei limiti di protezione locali per contenere la raffica di traffico durante il disservizio di Redis.

### B. Circuit Breaker
* Integrare un pattern **Circuit Breaker** (con gli stati canonici `Closed`, `Open`, `Half-Open`) per monitorare la salute dei dipendenti (Redis / servizi Upstream).
* Quando la percentuale di errori o di timeout supera una soglia configurabile, il circuito scatta in stato `Open`.
* In stato `Open`, le richieste vengono rifiutate immediatamente con fallimento rapido (*fail-fast* con codice `503 Service Unavailable` o `429 Too Many Requests`), evitando il sovraccarico delle risorse e permettendo al servizio degradato di recuperare.

## 3. Obiettivi Principali
* Eliminare il rischio di crash a catena (*cascading failure*) durante disservizi di Redis.
* Offrire degradazione controllata (*graceful degradation*) del servizio di Rate Limiting.
* Proteggere la disponibilità ed i tempi di risposta degli upstream in scenari di carico estremo o guasto parziale.
