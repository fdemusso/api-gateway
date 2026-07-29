Perfetto: **questa fase è chiusa**.

## Stato
Hai implementato la slice di **API Key Authentication baseline**.

## Cosa comporta
Ora il gateway ha:
- controllo globale su `X-API-Key`
- confronto constant-time
- chiavi statiche caricate all’avvio
- nessun hot-reload
- `401 Unauthorized` con body generico
- outcome `unauthorized` nei log/metriche
- `:9090` isolata dall’auth
- nessun bypass sul data port `:8080`

## Prossimo passo
La prossima slice sensata è:

**Rate limiting baseline**

## Ordine consigliato
1. Rate limiting per API key
2. Poi rate limiting per route
3. Poi eventualmente JWT se vuoi aggiungere un secondo modello auth
4. Poi retries / circuit breaker

## Scelta consigliata per il limite
Per non allargare troppo il dominio:
- **prima solo per API key**
- niente per-route, niente per-IP, niente bucket multipli ancora

Quindi: **prossimo step = rate limiting semplice e globale per chiave API**.