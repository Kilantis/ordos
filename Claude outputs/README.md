# dev_local — données de test pour une installation locale

À placer à côté des deux dépôts, hors de tout dépôt Git :

```text
kilantis/
├── ordos/
├── ordos-board/
└── dev_local/          ← ce dossier
    ├── README.md
    ├── ordos-seed.mjs
    └── board-seed.mjs
```

Il faut Node 22 ou plus récent, sans dépendance à installer.

## ordos : `ordos-seed.mjs`

Ce script est une variante de `ordos/ui/tools/seed.mjs` qui cible ton serveur au lieu d'en démarrer un jetable.

```sh
cd kilantis/dev_local
export ORDOS_URL=https://127.0.0.1:8444        # adresse de ton serveur
export ORDOS_ORIGIN=https://ordos.example.net  # ton api-url, si elle diffère de ORDOS_URL
export ORDOS_USER=admin
export ORDOS_PASSWORD='…'
export NODE_EXTRA_CA_CERTS=/chemin/vers/ton/installation-ordos/data/tls/ca.pem   # HTTPS par défaut
node ordos-seed.mjs
```

Le script crée les éléments suivants, tous préfixés `seed` :

| Type | Ce qui est créé |
| --- | --- |
| Workflows | `seed-review` (3 étapes, agent, consommation de tokens simulée), `seed-release` (son job `push` fait planter le worker, donc le run échoue exprès), `seed-ingest` (variables aux niveaux workflow, step et job) |
| Trigger | `seed-forge`, sur `/api/v1/hooks/seed-forge`, sans preuve d'authentification |
| Assets | `seed/house-rules/REVIEW.md` et `CHECKLIST.md` |
| Secret, compte de service | `seed-model-key` (faux), `seed-reporter` |
| Tarifs | `claude-opus-5` et `claude-haiku-4-5`, seulement s'ils n'existent pas déjà |
| Runs | 4 attendus jusqu'à leur fin, 1 en file sur `seed-ingest` mis en pause, 1 run en pause, plus 2 requêtes sur le hook (une qui démarre un run, une qui ne déclenche rien) |

Différences avec le script d'origine :
- Les workflows et le trigger sont **ajoutés aux définitions publiées**, pas mis à leur place. Le script ouvre son propre brouillon depuis la version courante et publie une nouvelle version. Tes autres brouillons ne sont pas touchés, mais un brouillon déjà ouvert sera « dépassé » par cette publication.
- Il ne modifie pas les réglages du projet. Pour appliquer le retry technique du script d'origine (2 tentatives, 1 s), ajoute `ORDOS_SEED_SETTINGS=yes`.
- `ORDOS_SEED_WAIT=no` lance les runs sans attendre leur fin.

Prérequis côté serveur : l'image `busybox:latest` doit être accessible, et les conteneurs de jobs doivent joindre ton serveur, c'est-à-dire ton `api-url` ou ton `worker-api-url`. Sans ça, les runs échouent, mais le reste est bien créé.

Pour nettoyer : `node ordos-seed.mjs clean` arrête les runs `seed-*` en cours. Il retire aussi des définitions les workflows et le trigger, ainsi que les assets, le secret et le compte de service. Les runs et éléments déjà enregistrés restent dans l'historique, et les tarifs sont conservés.

## ordos-board : `board-seed.mjs`

Ce script lit `../ordos-board/docs/formats/intent.example.json` et `proof.example.json`. Un autre emplacement s'indique avec `BOARD_FORMATS`.

```sh
export BOARD_URL=https://127.0.0.1:8443
export BOARD_ORIGIN=https://board.example.net  # ton api-url, si elle diffère de BOARD_URL
export BOARD_USER=admin
export BOARD_PASSWORD='…'
export NODE_EXTRA_CA_CERTS=/chemin/vers/ton/installation-board/data/tls/ca.pem
node board-seed.mjs
```

Il crée 5 intents dont le titre commence par `[seed]`. Les états viennent de `GET /process`, donc le script s'adapte à ton processus :

1. L'exemple tel quel, avec la preuve d'exemple déposée et un commentaire. Il est placé dans le dernier état hors `outside`.
2. Une variante avec une question ouverte et un commentaire, dans le deuxième état.
3. Un intent avec un titre seulement, dans le premier état.
4. Un intent qui dépend du n° 1, dans le deuxième état.
5. Un intent fermé.

⚠️ Si des webhooks sont branchés sur les changements d'état (vers ordos, par exemple), les déplacements les déclenchent. `BOARD_SEED_MOVE=no` laisse tout dans le premier état.

Le script refuse de recréer les intents si des `[seed]` sont encore ouverts. Utilise `BOARD_SEED_FORCE=yes` pour passer outre. `node board-seed.mjs clean` ferme les intents `[seed]` ouverts, car l'API ne permet pas de supprimer un intent.

## Origine

Les scripts ont été écrits d'après `Kilantis/ordos` au commit `f998899` et `Kilantis/ordos-board` au commit `b467e7c` (8 décembre 2026). Ils n'ont pas encore été lancés contre un serveur réel.
