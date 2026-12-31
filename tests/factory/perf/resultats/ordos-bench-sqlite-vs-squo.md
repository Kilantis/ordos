# Bench factory ordos : SQLite contre squo

Date : 2026-12-31. Profil `full` du bench `tests/factory/perf` (branche ordos
`feat/squo-integration-bench`, non commitée), 3 répétitions par nombre de clients
et par phase.

## Conditions

| | Run SQLite | Run squo |
|---|---|---|
| Commande | `bench.py full --store s3 --repetitions 3` | `bench.py full --database squo --repetitions 3` |
| Base ordos | `modernc.org/sqlite` (fichier local) | squo, répertoire local `ordos-db` publié sur RustFS |
| Store ordos | S3 (RustFS) | S3 (RustFS) |
| Image ordos | `ordos-factory-ordos` | `ordos-factory-ordos-squo` (squo `be614a4f`) |
| Résultats | `/tmp/ordos-perf-ka6gb_qr` | `/tmp/ordos-perf-pu2hhmap` |
| Horaires (UTC) | 09:26 – 09:51 | 09:51 – 10:18 |

Les deux runs utilisent le même store S3. La seule différence est donc le moteur de
base de données d'ordos. Board, Gitea, Rooms et Postgres sont identiques dans les deux
runs, et Board utilise SQLite dans les deux : ses mesures servent de témoin pour le
bruit de la machine.

Paramètres squo utilisés par ordos (`internal/db/internal/squo/squo.go`) :
`sync=full`, `confirm=local`, `max_buffer_delay=500ms`, `memtable_bytes=128MiB`,
`block_cache_bytes=128MiB`, `tail_max_bytes=256MiB`, `tail_max_records=10000`,
`tail_max_age=1h`. Il y a un pool d'écriture à une connexion (`BEGIN IMMEDIATE`) et
un pool de lecture `query_only`.

Les deux runs ont été lancés une seule fois chacun, l'un après l'autre sur la même
machine.

## Résultat fonctionnel

| | SQLite | squo |
|---|---|---|
| Tickets en fin de run | 30 brouillons, 30 en revue d'intention, 20 en revue, 20 terminés | identique |
| Runs ordos | 416 (415 réussis, 1 encore en cours) | identique |
| Commentaires, workflows observés | 252, 183 | identique |
| Rafale de runs | 8 runs en ~8,1 s | 8 runs en ~8,1 s |
| Erreurs de requêtes | 0 | 0 |
| Messages de verrou (`database is locked`, `SQUO_BUSY`, `SQUO_CONFLICT`) | 0 | 0 |
| Livraisons relancées | 5 | 5 |

Les livraisons relancées ne viennent pas du moteur de base de données. Le merge est
refusé par Gitea (`Please try again later`) ; le scénario relance alors develop puis
deliver, au plus 3 fois.

## Latence de l'API

### Synthèse

Le tableau donne la moyenne, sur les opérations du service, du rapport entre la
médiane (p50) squo et la médiane SQLite :

| Phase | Service | 1 client | 4 clients | 8 clients |
|---|---|---:|---:|---:|
| baseline | ordos | **1,47** | 1,31 | 1,08 |
| baseline | board (témoin) | 1,07 | 1,03 | 0,96 |
| populated-read | ordos | **1,43** | 1,21 | 1,10 |
| populated-read | board (témoin) | 1,07 | 0,96 | 0,92 |
| populated-mixed | ordos | 1,26 | 1,16 | 1,13 |
| populated-mixed | board (témoin) | 1,00 | 0,95 | 1,01 |

- Le témoin Board reste entre 0,92 et 1,07 : l'écart d'ordos dépasse donc le bruit.
- À 1 client, squo ajoute **2 à 3,5 ms par requête**, soit environ 40 % de plus. Par
  exemple, `ordos.detail` en populated-read passe de 7,1 à 10,6 ms (p50) et de 9,3 à
  14,7 ms (p95).
- Avec la concurrence, l'écart absolu diminue : à 8 clients, il va de +0,4 à +2,2 ms.
  Je suppose que l'attente des requêtes dans ordos pèse alors plus que le coût de
  chaque requête dans la base ; cela reste à vérifier au profilage.
- `board.edit`, la seule écriture mesurée, passe par Board et non par ordos. Son
  rapport reste proche de 1.
- Les p95 à 1 client reposent sur 12 à 36 requêtes : il faut les lire comme des
  tendances.

### Détail par opération (3 essais réunis, requêtes sans erreur)

`n` est le nombre de requêtes réussies ; il est identique dans les deux runs (8190 au total).

| Phase | Operation | Clients | n | SQLite p50 / p95 (ms) | squo p50 / p95 (ms) | p50 ratio |
|---|---|---:|---:|---:|---:|---:|
| baseline | `board.comments` | 1 | 36 | 4.3 / 7.4 | 5.1 / 7.0 | 1.18 |
| baseline | `board.comments` | 4 | 144 | 7.1 / 9.5 | 7.1 / 9.5 | 1.00 |
| baseline | `board.comments` | 8 | 288 | 10.0 / 15.4 | 9.5 / 15.3 | 0.95 |
| baseline | `board.detail` | 1 | 36 | 5.1 / 7.3 | 5.3 / 7.2 | 1.04 |
| baseline | `board.detail` | 4 | 144 | 7.0 / 10.4 | 7.5 / 11.1 | 1.07 |
| baseline | `board.detail` | 8 | 288 | 10.7 / 16.1 | 10.3 / 15.3 | 0.96 |
| baseline | `board.list` | 1 | 36 | 5.9 / 8.2 | 5.8 / 7.0 | 0.98 |
| baseline | `board.list` | 4 | 144 | 7.5 / 11.3 | 7.7 / 10.9 | 1.03 |
| baseline | `board.list` | 8 | 288 | 10.8 / 16.8 | 10.3 / 15.7 | 0.96 |
| baseline | `ordos.detail` | 1 | 33 | 5.2 / 9.0 | 7.5 / 10.3 | 1.44 |
| baseline | `ordos.detail` | 4 | 132 | 7.4 / 11.2 | 10.5 / 13.2 | 1.42 |
| baseline | `ordos.detail` | 8 | 264 | 11.0 / 16.5 | 12.6 / 18.3 | 1.15 |
| baseline | `ordos.events` | 1 | 33 | 4.2 / 6.8 | 6.7 / 8.6 | 1.59 |
| baseline | `ordos.events` | 4 | 132 | 6.9 / 10.1 | 8.9 / 11.9 | 1.29 |
| baseline | `ordos.events` | 8 | 264 | 10.9 / 15.3 | 11.5 / 15.6 | 1.06 |
| baseline | `ordos.list` | 1 | 36 | 5.1 / 7.6 | 7.2 / 8.8 | 1.40 |
| baseline | `ordos.list` | 4 | 144 | 7.1 / 10.4 | 8.8 / 12.1 | 1.24 |
| baseline | `ordos.list` | 8 | 288 | 10.5 / 16.1 | 11.0 / 15.3 | 1.04 |
| populated-read | `board.comments` | 1 | 27 | 5.8 / 7.9 | 6.2 / 8.2 | 1.06 |
| populated-read | `board.comments` | 4 | 108 | 7.8 / 10.6 | 7.5 / 10.5 | 0.97 |
| populated-read | `board.comments` | 8 | 216 | 10.8 / 15.6 | 9.7 / 14.8 | 0.90 |
| populated-read | `board.detail` | 1 | 27 | 5.9 / 7.3 | 6.5 / 8.0 | 1.10 |
| populated-read | `board.detail` | 4 | 108 | 7.9 / 13.0 | 7.6 / 10.7 | 0.96 |
| populated-read | `board.detail` | 8 | 216 | 10.7 / 14.5 | 9.8 / 14.6 | 0.92 |
| populated-read | `board.later-page` | 1 | 18 | 8.5 / 11.7 | 9.1 / 11.0 | 1.07 |
| populated-read | `board.later-page` | 4 | 72 | 11.4 / 14.7 | 11.1 / 14.9 | 0.97 |
| populated-read | `board.later-page` | 8 | 144 | 15.3 / 24.2 | 15.1 / 21.3 | 0.99 |
| populated-read | `board.list` | 1 | 27 | 7.9 / 10.9 | 8.6 / 10.7 | 1.10 |
| populated-read | `board.list` | 4 | 108 | 10.1 / 14.1 | 10.0 / 14.4 | 0.99 |
| populated-read | `board.list` | 8 | 216 | 13.8 / 20.4 | 12.8 / 20.5 | 0.93 |
| populated-read | `board.proof` | 1 | 15 | 5.4 / 7.9 | 5.5 / 6.7 | 1.00 |
| populated-read | `board.proof` | 4 | 60 | 7.6 / 9.8 | 7.0 / 10.3 | 0.93 |
| populated-read | `board.proof` | 8 | 120 | 10.4 / 16.0 | 9.1 / 13.5 | 0.88 |
| populated-read | `ordos.detail` | 1 | 27 | 7.1 / 9.3 | 10.6 / 14.7 | 1.49 |
| populated-read | `ordos.detail` | 4 | 108 | 8.6 / 12.0 | 11.3 / 15.5 | 1.32 |
| populated-read | `ordos.detail` | 8 | 216 | 10.7 / 15.8 | 12.8 / 18.1 | 1.20 |
| populated-read | `ordos.events` | 1 | 24 | 6.2 / 8.4 | 8.1 / 10.6 | 1.29 |
| populated-read | `ordos.events` | 4 | 96 | 7.8 / 11.5 | 9.3 / 12.6 | 1.19 |
| populated-read | `ordos.events` | 8 | 192 | 10.3 / 14.4 | 11.6 / 15.6 | 1.13 |
| populated-read | `ordos.later-page` | 1 | 18 | 8.4 / 13.0 | 13.9 / 17.9 | 1.65 |
| populated-read | `ordos.later-page` | 4 | 72 | 12.9 / 16.0 | 14.8 / 19.4 | 1.15 |
| populated-read | `ordos.later-page` | 8 | 144 | 15.6 / 22.3 | 16.4 / 23.7 | 1.05 |
| populated-read | `ordos.list` | 1 | 27 | 11.9 / 16.5 | 15.4 / 18.9 | 1.30 |
| populated-read | `ordos.list` | 4 | 108 | 12.8 / 17.3 | 15.2 / 20.1 | 1.19 |
| populated-read | `ordos.list` | 8 | 216 | 15.7 / 22.1 | 16.1 / 23.7 | 1.02 |
| populated-mixed | `board.comments` | 1 | 27 | 5.7 / 7.9 | 5.6 / 9.1 | 0.97 |
| populated-mixed | `board.comments` | 4 | 108 | 8.1 / 11.0 | 7.3 / 10.4 | 0.90 |
| populated-mixed | `board.comments` | 8 | 216 | 10.4 / 15.2 | 10.3 / 15.0 | 0.98 |
| populated-mixed | `board.detail` | 1 | 27 | 6.3 / 9.3 | 6.1 / 9.1 | 0.98 |
| populated-mixed | `board.detail` | 4 | 108 | 8.4 / 11.2 | 7.8 / 12.0 | 0.93 |
| populated-mixed | `board.detail` | 8 | 216 | 10.7 / 14.7 | 10.9 / 16.2 | 1.02 |
| populated-mixed | `board.edit` | 1 | 12 | 9.8 / 12.4 | 10.2 / 13.2 | 1.05 |
| populated-mixed | `board.edit` | 4 | 48 | 10.6 / 16.3 | 10.8 / 14.5 | 1.02 |
| populated-mixed | `board.edit` | 8 | 96 | 14.0 / 21.2 | 13.6 / 20.0 | 0.97 |
| populated-mixed | `board.later-page` | 1 | 15 | 8.2 / 11.2 | 7.3 / 10.3 | 0.89 |
| populated-mixed | `board.later-page` | 4 | 60 | 11.4 / 16.1 | 10.5 / 14.8 | 0.92 |
| populated-mixed | `board.later-page` | 8 | 120 | 13.6 / 21.3 | 15.0 / 22.2 | 1.11 |
| populated-mixed | `board.list` | 1 | 27 | 7.8 / 11.5 | 8.7 / 12.3 | 1.11 |
| populated-mixed | `board.list` | 4 | 108 | 10.4 / 13.7 | 9.6 / 14.5 | 0.92 |
| populated-mixed | `board.list` | 8 | 216 | 13.8 / 20.2 | 13.4 / 20.6 | 0.97 |
| populated-mixed | `board.proof` | 1 | 12 | 5.2 / 5.5 | 5.3 / 7.0 | 1.02 |
| populated-mixed | `board.proof` | 4 | 48 | 6.6 / 9.2 | 6.6 / 9.3 | 1.00 |
| populated-mixed | `board.proof` | 8 | 96 | 10.2 / 15.7 | 10.3 / 14.1 | 1.01 |
| populated-mixed | `ordos.detail` | 1 | 27 | 7.0 / 8.3 | 9.5 / 13.8 | 1.37 |
| populated-mixed | `ordos.detail` | 4 | 108 | 8.2 / 11.9 | 10.7 / 14.7 | 1.30 |
| populated-mixed | `ordos.detail` | 8 | 216 | 10.9 / 15.4 | 13.1 / 18.6 | 1.20 |
| populated-mixed | `ordos.events` | 1 | 24 | 6.0 / 6.9 | 8.1 / 11.3 | 1.35 |
| populated-mixed | `ordos.events` | 4 | 96 | 7.8 / 9.9 | 9.0 / 13.1 | 1.14 |
| populated-mixed | `ordos.events` | 8 | 192 | 10.2 / 14.9 | 11.5 / 16.1 | 1.12 |
| populated-mixed | `ordos.later-page` | 1 | 12 | 10.3 / 11.3 | 12.4 / 16.8 | 1.20 |
| populated-mixed | `ordos.later-page` | 4 | 48 | 13.2 / 17.9 | 14.2 / 18.5 | 1.07 |
| populated-mixed | `ordos.later-page` | 8 | 96 | 15.9 / 21.5 | 18.1 / 22.5 | 1.14 |
| populated-mixed | `ordos.list` | 1 | 27 | 11.2 / 15.6 | 12.4 / 15.9 | 1.10 |
| populated-mixed | `ordos.list` | 4 | 108 | 12.7 / 16.3 | 14.4 / 19.3 | 1.13 |
| populated-mixed | `ordos.list` | 8 | 216 | 16.3 / 23.0 | 17.5 / 23.1 | 1.07 |

## Workflows

| Workflow | n | Durée totale p50, SQLite → squo | Attente en file p50 / p95, SQLite → squo |
|---|---:|---:|---:|
| refine | 70 | 3,5 s → 3,9 s | 18 / 522 ms → 72 / 623 ms |
| develop | 45 | 38,8 s → 39,0 s | 18 / 35 ms → 41 / 172 ms |
| deliver | 25 | 11,1 s → 11,4 s | 14 / 18 ms → 37 / 52 ms |
| intent-comments | 19 | 3,4 s → 3,7 s | 17 / 2316 ms → 46 / 2442 ms |
| brainstorming | 1 | 3,1 s → 3,6 s | 16 ms → 34 ms |
| review-comments | 1 | 2,9 s → 3,2 s | 16 ms → 36 ms |
| maintenance-log | 1 | 0,7 s → 1,5 s | 10 ms → 833 ms |

- La durée totale reste la même : le temps des agents domine.
- **L'attente en file est 2 à 4 fois plus longue avec squo** (p50 de 14–18 ms à
  37–72 ms). L'attente en file est le temps entre la création du run (`createdAt`)
  et son démarrage (`startedAt`), tels qu'ordos les enregistre.
- Les workflows à un seul exemplaire ne sont pas significatifs, en particulier
  maintenance-log.

## Ressources

Échantillons `docker stats` toutes les 20 s (63 pour SQLite, 64 pour squo).

| | SQLite | squo |
|---|---:|---:|
| CPU ordos moyen / p95 / max | 12,8 % / 43 % / 100 % | **18,4 % / 83 %** / 103 % |
| Mémoire max d'ordos | 754 MiB | 834 MiB |
| Octets écrits sur disque par ordos (cumul en fin de run) | 5,02 GB | **1,74 GB** |
| CPU RustFS moyen / p95 | 5,0 % / 16 % | 6,2 % / 16 % |
| Mémoire max de RustFS | 220 MiB | 348 MiB |

squo consomme environ 45 % de CPU ordos en plus en moyenne, mais écrit presque 3 fois
moins sur le disque local que SQLite (checkpoints du WAL SQLite).

## Stockage

État après l'arrêt propre de la stack (volumes conservés) :

| | SQLite | squo |
|---|---:|---:|
| Base locale | `ordos.db` 30,6 MB + `ordos.db-wal` 4,3 MB | tables 8,5 MB (2 fichiers) |
| WAL local | — | segment actif 39,7 MB + segment `spare` préalloué 67 MB |
| Bucket RustFS, préfixe de la base | — | `journal/` 106,2 MB (1400 objets), `table/` 8,5 MB, `meta/` 23 kB, `CONTROL` 5 kB |
| Bucket RustFS, autres préfixes (store ordos) | 2,4 MB | `log/` 5,6 MB, `resources/` 2,0 MB |

- Les 107 MB de WAL local mesurés pendant le run ne sont pas des données en attente :
  le WAL est formé de segments préalloués de 68 MiB (`docs/design/engine.md` §5). Un
  segment a été recyclé à 10:07 (`spare`).
- Les tables squo (8,5 MB) sont 3,6 fois plus petites que le fichier SQLite (30,6 MB).
- **Le journal publié dans le bucket n'est pas réduit pendant le run** : 1400 objets et
  106 MB, soit 12 fois la taille des tables. C'est cohérent avec les limites de la
  queue de journal configurées par ordos (256 MiB, 10 000 enregistrements, 1 h), qu'un
  run de 27 minutes n'atteint pas. Je ne l'ai pas encore vérifié dans le code : à
  confirmer avant d'en tirer une règle de dimensionnement.

## Conclusions

1. squo tient la charge de la factory : aucune erreur, aucun conflit de verrou, mêmes
   durées de workflow et même état final.
2. Les lectures de l'API ordos coûtent **environ 40 % de plus à 1 client** (+2 à
   3,5 ms) ; l'écart descend à 5–20 % à 8 clients. Le témoin Board montre que ce n'est
   pas du bruit.
3. Le CPU d'ordos augmente d'environ 45 %, et l'attente en file des workflows est 2 à
   4 fois plus longue, tout en restant sous 100 ms en médiane.
4. squo écrit 3 fois moins sur le disque local et ses tables sont 3,6 fois plus
   compactes. En revanche, le journal publié dans le bucket grossit jusqu'aux limites
   de la queue.

## Profilage des lectures à 1 client

Outils dans `ordos/tmp/profile/` (ignoré par git) :

- `run.sh sqlite|squo` relance ordos sur des copies des volumes du bench, avec pprof
  et la mesure intégrée de `GET /runs` (`ORDOS_PROFILE_RUN_LIST=1`). Il fait ensuite
  tourner un client pendant 40 s sur `list`, `detail` et `events` (`drive.py`).
- `storebench/store_test.go` appelle directement les stores ordos (sans HTTP ni TLS)
  sur des copies locales des deux bases : `TestMeasure` mesure les appels de store,
  `TestPhases` découpe un `SELECT 1` étape par étape.

### L'écart se reproduit hors de la stack

| 1 client, HTTP, p50 | SQLite | squo |
|---|---:|---:|
| detail | 6,81 ms | 9,72 ms |
| events | 5,88 ms | 7,61 ms |
| list | 10,74 ms | 12,91 ms |

D'après la mesure intégrée de `GET /runs`, les +2,1 ms se répartissent ainsi :
+0,7 ms avant le handler (authentification : une requête SQL dans sa propre
transaction), +1,1 ms sur les 2 requêtes de pipeline, +0,3 ms sur la requête
principale et +0,1 ms sur `BEGIN` et `COMMIT`.

### Cause : un coût fixe par appel au moteur

| Mesure (copies des bases, sans HTTP) | SQLite | squo |
|---|---:|---:|
| transaction de lecture vide | 1,6 µs | 58,6 µs |
| `SELECT 1` : prepare | 7,5 µs | 33,6 µs |
| `SELECT 1` : exécution | 4,2 µs | 60,2 µs |
| `SELECT 1` : `QueryContext` direct | 9,3 µs | 83,5 µs |
| `Authenticate` (session inconnue) | 59 µs | 243 µs |
| `GetRun` | 303 µs | 724 µs |
| `ListJobRuns 200` | 232 µs | 599 µs |
| `Summary` | 45 µs | 607 µs |
| `ListHistory 25` | 31 µs | 254 µs |
| `ListRuns 25` | 4749 µs | 5794 µs |

Chaque requête SQL coûte environ 75 µs de plus, et chaque transaction environ 57 µs,
même pour `SELECT 1` qui ne lit rien. Une fois cumulé sur les requêtes d'un endpoint,
cela donne les 2 à 3 ms du bench.

Ce coût vient de la bibliothèque C de squo (`crates/squo-c/src/operation.rs`). Chaque
appel (`BEGIN`, prepare, exécution, `COMMIT`) crée une tâche sur le runtime tokio
(`runtime().spawn`), et le thread Go attend sa fin sur une `Condvar`. Un appel fait
donc un aller-retour entre deux threads, avec deux réveils : celui d'un worker tokio,
puis celui du thread appelant. Le profil CPU va dans le même sens : 39 % du CPU d'ordos
est dans le code natif (`[ordosd]`, `libc`, `runtime.cgocall`) que pprof n'attribue
pas, et le CPU par requête passe de 5,9 à 8,4 ms.

### Expérience : exécuter d'abord sur le thread appelant

Modification temporaire de `Operation::start`, annulée depuis (diff dans
`tmp/inline-poll-experiment.diff`) : l'opération est d'abord exécutée une fois sur le
thread appelant, et n'est confiée au runtime que si elle doit attendre.

| Mesure | SQLite | squo | squo modifié |
|---|---:|---:|---:|
| `QueryContext` (`SELECT 1`) | 9 µs | 84 µs | 17 µs |
| transaction vide | 2 µs | 59 µs | 8 µs |
| `GetRun` | 303 µs | 724 µs | 358 µs |
| `Summary` | 45 µs | 607 µs | 100 µs |
| `ListRuns 25` | 4749 µs | 5794 µs | 4691 µs |
| HTTP detail, p50 | 6,81 ms | 9,72 ms | 7,14 ms |
| HTTP events, p50 | 5,88 ms | 7,61 ms | 5,79 ms |
| HTTP list, p50 | 10,74 ms | 12,91 ms | 10,95 ms |

Le surcoût disparaît presque entièrement : il reste un peu de coût par requête et sur
les gros champs texte. **Cette modification n'est pas correcte telle quelle** :

- l'annulation ne fonctionne plus. Une requête exécutée sur le thread appelant ne rend
  la main qu'une fois terminée, et `squo_operation_cancel` ne peut plus l'interrompre :
  `TestContextCancel` (Go) et `cancellation` (C) se bloquent ;
- `host_functions_and_collations` (C) se bloque aussi, probablement à cause des appels
  imbriqués depuis les callbacks ; je n'ai pas analysé ce cas ;
- `go_binding` et `go_fts5_callbacks_asan` échouent, sans doute pour la même raison
  (`TestContextCancel` fait partie des tests Go) ;
- les autres tests C passent.

### Pistes pour une correction

1. Exécuter sur le thread appelant tant que l'opération ne dépasse pas une durée
   limite, puis la passer au runtime, où elle redevient annulable. Il faut que
   l'exécution d'une requête puisse rendre la main en cours de route, et régler le cas
   des callbacks.
2. Réduire le nombre d'allers-retours sans changer le modèle : une seule opération C
   pour prepare et exécution, `BEGIN` regroupé avec la première requête.
3. Côté ordos, regrouper les lectures d'une requête HTTP (authentification comprise)
   dans moins de transactions. Cela aide les deux moteurs, mais ne règle pas le coût
   par requête SQL.

Remarque : le test `c_abi` de `squo-c` cherche `libsquo_c.a` à côté de son exécutable.
Avec cargo 1.100, ces fichiers sont dans des dossiers différents
(`target/debug/build/squo-c/<hash>/out/`) : le test échoue à l'édition de liens, avec
ou sans la modification.

## Fichiers bruts

- `measurements.jsonl` : une ligne par requête (`kind=request`), par workflow
  (`kind=workflow`) et par livraison relancée (`kind=delivery-repair`).
- `resources.jsonl` : `docker stats` et tailles des fichiers.
- `report.json`, `environment.json` : synthèse et versions des images.
