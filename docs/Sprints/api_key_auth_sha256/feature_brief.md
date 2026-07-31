# 1. Feature Definition and Core Value
Le chiavi API utilizzate per l'autenticazione nel gateway vengono gestite esclusivamente tramite digest hash SHA-256 in formato esadecimale e associate direttamente a un'identità logica del client (`client_id`). Le chiavi in chiaro non vengono mai salvate su disco, nè registrate nei file di configurazione (`gateway.yaml`) o nei log di sistema. Il loro utilizzo è limitato al momento dell'invio nell'header HTTP `X-API-Key` da parte del consumatore. L'associazione a metadati minimi di client e tier consente l'osservabilità, l'audit strutturato e l'iniezione dell'identità del chiamante nel contesto delle richieste per policy a valle.

# 2. Domain Boundaries and Business Rules
* **Logical Entities:**
  * **Client Identity Record:** Rappresenta il consumatore dell'API. Definito in configurazione tramite `client_id` (stringa univoca), `key_hash_sha256` (stringa esadecimale dell'hash SHA-256), `enabled` (booleano di stato) e `tier` (livello di servizio, es. `basic`, `premium`).
  * **Route Policy:** Estensione della configurazione delle rotte con il flag `auth_required` (`true`|`false`) per determinare l'applicazione dell'autenticazione sulla specifica rotta/upstream.
  * **Authenticated Context:** Insieme di attributi iniettati nel `context.Context` della richiesta HTTP in caso di esito positivo (`client_id`, `tier`, `auth_subject="api_key"`).
* **Business Rules:**
  * **Zero Plain-Text Persistence:** Nessun secret in chiaro viene memorizzato nel repository, nella configurazione o nei log.
  * **Constant-Time Verification:** La verifica della chiave avviene tramite calcolo dell'hash SHA-256 del valore in chiaro contenuto nell'header `X-API-Key` e confronto a tempo costante (`crypto/subtle.ConstantTimeCompare`) contro gli hash dei client abilitati.
  * **Route-Level Enforcement:** L'autenticazione è una capability globale ma il suo enforcement è definito a livello di singola rotta (`auth_required`). Le rotte pubbliche (es. `/healthz`) scavalcano l'autenticazione.
  * **State Verification:** Se un client ha `enabled: false` o l'hash della chiave fornita non trova corrispondenza, la richiesta viene immediatamente respinta con stato HTTP `401 Unauthorized`.
  * **Metric Cardinality Protection:** Nelle metriche Prometheus l'esito delle autenticazioni viene aggregato per `tier` per evitare problemi di cardinalità elevata legati al `client_id`. Il `client_id` viene riservato per i log strutturati.

# 3. Primary Requirements (User Stories)
* AS A Security Engineer I WANT all API keys stored in configuration as SHA-256 hex digests SO THAT plain-text credentials are never exposed at rest or committed to version control.
* AS A Gateway Administrator I WANT each API key to be bound to a unique client identity and tier SO THAT incoming requests can be audited, contextualized, and rate-limited downstream.
* AS A Gateway Administrator I WANT route-level control over authentication enforcement (auth_required) SO THAT public endpoints like health checks can bypass API key validation while protected routes enforce it.
* AS An API Consumer I WANT to authenticate via the X-API-Key header SO THAT my requests can safely reach backend upstreams.
* AS An Operator I WANT to disable or revoke client access via configuration (enabled: false) SO THAT compromised keys can be neutralized without altering core codebase logic.

# 4. Secondary Requirements and Logical Constraints
* **Header Handling:** L'header atteso per la verifica è `X-API-Key`. Se assente o vuoto su una rotta con `auth_required: true`, l'autenticazione fallisce immediatamente con risposta HTTP 401.
* **Hash Parsing & Validation:** All'avvio del gateway, la configurazione valida che i valori in `key_hash_sha256` siano stringhe esadecimali valide di 64 caratteri (SHA-256 digest). In caso contrario, l'avvio del processo si arresta con errore esplicito.
* **Context Injection:** In caso di esito positivo dell'autenticazione, il middleware inietta nel contesto HTTP le chiavi per `client_id`, `tier` e tipo soggetto `auth_subject`.
* **Structured Logging:** I log di audit devono includere `client_id`, `outcome` (`success`, `unauthorized`, `disabled`), `route` e `upstream`. L'header `X-API-Key` o il suo valore grezzo/parziale è rimosso da qualsiasi output di log.
* **Lifecycle & Rotation:** La rotazione delle chiavi e la revoca avvengono in questa fase tramite aggiornamento del file di configurazione e riavvio/redeploy del gateway.

# 5. Out of Scope (Discarded during sparring)
* Hot-reload dinamico della configurazione senza riavvio del processo.
* Integrazione con Secret Manager esterni o database (es. HashiCorp Vault, AWS KMS, PostgreSQL/Redis).
* Interfaccia o portale self-service per la gestione delle chiavi API.
* Lifecycle con chiavi attive multiple per singolo client o scadenze temporali automatiche (`expires_at`).
* Utilizzo di secret pepper o salatura degli hash gestita da KMS.
* Cifratura at-rest del file di configurazione YAML.
* Supporto a token JWT, OAuth2 o JWKS per questo modulo.
* DSL o motore di policy avanzato per rotta.
* Admin REST API per la rotazione o revoca dinamica in memoria.
