### A. Autenticazione API Key in Chiaro (Sicurezza)
* **Criticità:** Le chiavi API sono gestite in chiaro all'interno del file di configurazione `gateway.yaml` (`api_keys: ["dev-key-12345"]`).
* **Rischio:** Anche se il confronto in memoria avviene tramite `crypto/subtle.ConstantTimeCompare` per prevenire timing attacks, salvare chiavi in chiaro nel file di config viola i principi base di sicurezza (KMS/Vault).
* **Soluzione consigliata:** Memorizzare e confrontare gli hash SHA-256 delle chiavi API anziché le stringhe in chiaro. 
Bisogna implementare un asoluzione production ready