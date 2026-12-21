# La factory rapporte ses runs à ordos-board

État : à faire, travail mis de côté. Rédigé le 2026-12-18.

## Objectif

L'écran **Runs** d'ordos-board a deux listes :

- **Running in ordos** : lue en direct dans ordos (`GET /api/v1/elements`).
  Elle ne montre que les runs `queued`, `running` et `paused`.
- **Reported runs** : les runs qu'on a rapportés au board via
  `POST /api/v1/runs` puis `PUT /api/v1/runs/{run}`. Le board garde le dernier
  rapport de chaque run, terminé ou non, et l'affiche aussi sur l'intent.

Aujourd'hui, **personne n'alimente la seconde liste**. Le cœur d'ordos n'appelle
jamais le board, et le script de la factory
(`examples/factory/definitions/assets/scripts/board.py`) n'a pas de commande
pour rapporter un run. Seul le script de démo `Claude outputs/ordos-seed.mjs`
fait un `POST /runs`.

Le but est que les workflows de la factory rapportent leurs runs. Ainsi,
« Reported runs » et la fiche de chaque intent montreront l'historique des
runs, leur branche, leur merge request et leur issue.

## Ce qui existe déjà

### Le contrat côté board (`ordos-board/docs/api.md`, section Runs)

`POST /runs` crée le run (201, ou 409 si l'`id` existe déjà).
`PUT /runs/{run}` **remplace tout** ce que le board sait du run : un champ
absent est effacé. Les deux routes prennent le même corps, de 256 Kio au plus :

```json
{
  "id": "run-1",
  "intent": "ROOMS-12",
  "workflow": "develop",
  "url": "https://ordos.example.net/runs/run-1",
  "branch": "intent/rooms-12",
  "request": "#7",
  "progress": {"step": "develop", "stepIndex": 1, "stepCount": 1, "summary": "..."},
  "steps": [{"name": "develop", "status": "now", "jobs": 1}]
}
```

- Valeurs possibles de `status` pour une étape : `done`, `now`, `not reached`.
  **Il n'y a pas d'état « échoué »**, voir plus bas.
- `request` ne contient pas `draft` : le board enregistre l'événement
  `run.mergeRequest.ready`. Celui-ci met l'intent en « pending » pour ses
  lecteurs et peut déclencher un webhook.
- Les permissions requises sont `runs.create` et `runs.update`.

### Ce que les jobs de la factory ont déjà

- **Authentification au board.** `board.py` présente un jeton
  `ordosw identity-token --audience $BOARD_URL`. Le board fait confiance à
  ordos par fédération : `setup.py`, dans `setup_board`, lie
  `fed:ordos:issuer:{ORDOS}` au rôle `ordos-jobs`.
- **Permissions.** `JOB_PERMISSIONS` dans `setup.py` contient déjà `runs.list`,
  `runs.get`, `runs.create` et `runs.update`. Rien à ajouter côté droits.
- **Variables de job.** `ORDOS_RUN_ID`, `ORDOS_WORKFLOW`, `ORDOS_STEP`,
  `ORDOS_JOB`, `ORDOS_ATTEMPT`, `ORDOS_ELEMENT_ID` (voir `docs/formats.md`).
  `env.sh` en dérive `INTENT` (en majuscules, `ROOMS-12`) et `BRANCH`
  (`intent/rooms-12`).
- **Merge request.** Après `open_pull_request`, `/work/result/pr.json` contient
  `number` et `url`.
- **Forme des workflows.** Chaque workflow de la factory a **une seule étape
  avec un seul job**. Un rapport n'a donc qu'une entrée dans `steps`.

### Ce qui manque

- **L'adresse publique d'ordos dans les jobs**, pour remplir `url` avec
  `{ordos}/runs/{ORDOS_RUN_ID}`. Aucune variable ne la fournit aujourd'hui :
  les workflows ont `board-url`, `app-url`, `forge-url`, mais pas `ordos-url`.

## Travail proposé

### 1. Variable `ordos-url`

- Dans `setup.py`, ajouter `"ordos-url": ORDOS` aux variables déployées
  (à côté de `"board-url": BOARD`).
- Dans chaque workflow concerné, ajouter `ORDOS_URL: {variable: ordos-url}`
  sous `env`.

### 2. Commande `board.py run`

Ajouter une commande qui construit le rapport complet et l'envoie :

```
run STATUS [SUMMARY]   rapporte le run courant au board (STATUS : now ou done)
```

Comportement :

- Le corps est **reconstruit en entier** à chaque appel, parce que `PUT`
  remplace tout :
  - `id`, `workflow` et `intent` viennent de `ORDOS_RUN_ID`, `ORDOS_WORKFLOW`
    et `INTENT`.
  - `url` vaut `$ORDOS_URL/runs/$ORDOS_RUN_ID`.
  - `branch` vaut `$BRANCH`, seulement pour les workflows qui ont une branche.
  - `request` vaut `#<number>` si `/work/result/pr.json` existe.
  - `progress` vaut `{step: $ORDOS_STEP, stepIndex: 1, stepCount: 1}`, plus
    `summary` si un résumé est donné.
  - `steps` vaut `[{name: $ORDOS_STEP, status: STATUS, jobs: 1}]`.
- On tente d'abord `POST /runs`. Sur 409, le run existe déjà (nouvelle
  tentative, ou rapport suivant du même job) et on fait `PUT /runs/{id}`.
  `call(..., allow=(409,))` permet déjà ce repli.
- Le rapport n'est **jamais bloquant** : en cas d'échec, on l'écrit sur stderr
  et le job continue. Il faut donc une variante de `call` qui ne fait pas
  `sys.exit`, ou un `try` autour de l'appel.

Dans `steps.sh`, ajouter une fonction d'enveloppe sur le modèle de `track` :

```sh
# report STATUS [SUMMARY]: report the run to the board. Never fatal.
report() {
    board.py run "$@" || echo "run report not sent" >&2
}
```

### 3. Appels dans les workflows

Workflows qui portent sur un intent : `develop`, `deliver`, `refine`,
`intent-comments`, `review-comments`. On exclut `brainstorming` et `dreaming`,
qui portent sur des topics, et `knowledge`, qui n'a pas d'intent.

Dans chacun de ces workflows :

- **Au début** (juste après `load_intent` / `show_intent`) : `report now`.
- **À la fin, quand tout a réussi** : `report done "<résumé>"`. Le résumé
  reprend ce que le job dit déjà dans son commentaire de fin, par exemple
  `jq -r '.summary // empty' /work/result/result.json`.
- **Après `open_pull_request`** dans `develop` : un `report now` fait remonter
  `request` tout de suite.

### 4. Corriger la doc d'ordos-board

`ordos-board/docs/ordos.md`, section « 4. How ordos reports runs », dit
« When ordos starts a run for an intent, it calls `POST /api/v1/runs` ». C'est
faux : ce sont les **workflows** qui rapportent. Il faut réécrire la section
pour dire que le rapport vient des jobs, avec les permissions nécessaires et un
exemple, et renvoyer vers la factory.

## Points d'attention

### Un run en échec reste à « now »

Une commande qui échoue arrête le job. ordos n'a pas d'étape « en cas
d'échec » (`docs/formats.md` : *Failed steps do not follow transitions*). Un run
qui échoue ne peut donc pas envoyer de rapport final, et le board continue
d'afficher `now`.

Pistes, à choisir :

1. **Rapport d'échec explicite** aux endroits où les scripts font déjà
   `exit 1` avec un message, par exemple « Development stopped: nothing was
   changed ». On ajoute un `report done "Failed: ..."` juste avant. Cela ne
   couvre pas les plantages imprévus ni les timeouts.
2. **Ajouter un état `failed` aux étapes côté board.** Le contrat n'a que
   `done`, `now` et `not reached` ; il faudrait l'étendre (API, UI, tests).
   Utile avec la piste 1.
3. **Recouper avec « Running in ordos ».** Un run rapporté `now` mais absent
   de la liste live est en réalité terminé. Le board pourrait l'indiquer, ou
   aller lire l'état final dans ordos avec `GET /api/v1/runs/{run}` (il lit
   déjà ordos pour la liste live). C'est la solution la plus fiable, mais elle
   déplace du travail côté board.

### Tentatives et reprises

`ORDOS_ATTEMPT` passe à 2 quand ordos relance un job. Le `POST` répond alors
409 et le repli sur `PUT` réécrit le rapport : c'est le comportement voulu.

### Événement `run.mergeRequest.ready`

Dès que `request` est envoyé sans `draft`, le board émet
`run.mergeRequest.ready`. Avant d'activer le rapport, il faut vérifier
l'effet de cet événement : notifications « pending » pour les lecteurs de
l'intent, et éventuel webhook qui le déclenche dans la configuration du board.
Si la PR est ouverte en brouillon, envoyer `#7 draft`.

### Identité de l'auteur

Les rapports arrivent avec l'identité fédérée des jobs ordos. Rien à faire,
mais c'est cette identité qu'on verra dans les journaux du board.

## Vérification

1. Relancer `setup.py` sur une factory existante : la variable `ordos-url`
   doit être créée et les définitions redéployées.
2. Déplacer un intent dans **Develop**. Pendant le run, il doit apparaître dans
   « Running in ordos » **et** dans « Reported runs » avec l'étape `now`.
3. Après l'ouverture de la PR, « Reported runs » doit montrer la merge request
   et l'intent doit passer en « pending ».
4. À la fin, le run est `done` avec son résumé, n'est plus dans
   « Running in ordos » et reste dans « Reported runs ».
5. Faire échouer un run volontairement (par exemple aucun changement) et
   vérifier le comportement choisi plus haut.
6. Dans `ordos/tests/smoke.sh` ou un test de la factory, si l'un couvre déjà
   les workflows : vérifier `GET {board}/api/v1/runs?intent=...` après un run.

## Fichiers concernés

- `ordos/examples/factory/setup/setup.py` : variable `ordos-url`.
- `ordos/examples/factory/definitions/assets/scripts/board.py` : commande `run`.
- `ordos/examples/factory/definitions/assets/scripts/steps.sh` : fonction
  `report`.
- `ordos/examples/factory/definitions/workflows/{develop,deliver,refine,intent-comments,review-comments}/workflow.yaml` :
  `ORDOS_URL` et appels à `report`.
- `ordos-board/docs/ordos.md` : section 4.
- Si la piste 2 est retenue : `ordos-board/internal/api/runs.go`, l'UI des runs
  et leurs tests.
