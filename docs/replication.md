# Cartelle multi-policy (ridondanza dei file)

Stato: **implementato lato backend e UI cartella** (configurazione, replica asincrona, failover locale, cascata di cancellazione).

## Configurazione

Una cartella può montare:

- una **policy primaria** (`files.storage_policy_files`);
- un elenco di **policy di replica** (`files.mirror_policies`, JSON).

La configurazione più vicina vince in blocco: una cartella con mount e lista repliche vuota
interrompe l'ereditarietà del genitore. Ogni policy (primaria o replica) deve appartenere al
pool del gruppo del proprietario. Le policy virtuali `load_balance` non possono essere repliche.

API:

- `GET /api/v4/file/policy?uri=...` → `mounted`, `mirrors`, `effective`, `policies`
- `PATCH /api/v4/file/policy` con `{ "uri": "...", "policy_id": "...", "mirror_policy_ids": ["..."] }`

## Flusso di replica

1. `PrepareUpload` risolve la policy primaria e le repliche effettive della cartella.
   La sessione di upload porta con sé `MirrorPolicyIDs`.
2. L'upload primario resta invariato (diretto o relay).
3. A `CompleteUpload` viene accodato un task `replicate_entity` per ogni replica.
4. Il task apre l'entità primaria, la decifra se necessario, la cifra con la chiave della
   policy di destinazione (se richiesto) e la scrive con le regole di path della destinazione.
5. Ogni copia è registrata in `entity_replicas` con stato `pending` / `ready` / `error`,
   tentativi, ultimo errore e timestamp di verifica.

La replica è **asincrona** e idempotente: un task riparte dalle sole repliche non ancora `ready`.
Non vengono replicate le thumbnail (rigenerabili) e le entità non ancora completate.

## Quota e statistiche

- La quota utente conta il file **una sola volta** (dimensione logica).
- Lo spazio fisico occupato dalle repliche è visibile nelle statistiche per policy.
- Le repliche non producono `StorageDiff`.

## Lettura e failover

`resolveReadableEntity` prova la copia primaria e, se non è leggibile, una replica `ready`.
Per le policy locali la leggibilità viene verificata con `os.Stat` sul path fisico.
Per le policy remote la generazione dell'URL non può rilevare un oggetto mancante: il
failover scatta solo se il driver o la policy non sono disponibili. I link diretti presigned
mantengono questo limite.

## Cancellazione e relocation

- La cancellazione definitiva di un'entità rimuove prima gli oggetti fisici delle repliche
  (raggruppati per policy) e poi le righe `entity_replicas`.
- La cancellazione di una policy è bloccata se è usata come mount, come replica o da entità.
- La relocation di un'entità non condivisa ri-punta le repliche alla nuova entità; se il target
  coincide con una policy di replica, la replica duplicata viene eliminata. Per le entità
  condivise le repliche restano sul blob condiviso e il nuovo file non viene replicato
  automaticamente.

## Backfill esplicito

Il pulsante **Replica file esistenti** nei dettagli della cartella (o
`POST /api/v4/workflow/replicate` con `{ "src": ["cloudreve://my/folder"] }`) cammina la
cartella, risolve la configurazione di replica effettiva di ogni file e accoda un task
`replicate_entity` per ogni versione. La risposta contiene `files` ed `entities` accodati.
I file già provvisti di replica `ready` vengono saltati dai task.

## Limiti attuali

- Il backfill è manuale: i nuovi upload sono replicati subito, i file preesistenti solo
  dopo l'azione esplicita.
- Nessuna verifica periodica/riparazione automatica delle repliche.
- Failover completo solo per download proxy/relay e per copie locali mancanti.
- La relocation di un'entità condivisa non clona le repliche sul nuovo blob.
