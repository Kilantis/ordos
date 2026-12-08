# Connecting ordos-board

[ordos-board](https://github.com/Kilantis/ordos-board) tracks intents and topics
with process states. It is a separate application with its own installation.
ordos and the board connect only through their public APIs:

- the board sends webhooks to an ordos hook endpoint, which starts workflows for
  the intent;
- jobs call the board's API to read intents and report results.

This page covers the ordos side. The board's [webhook](https://github.com/Kilantis/ordos-board/blob/main/docs/configuration.md#webhooks)
and [outgoing federation](https://github.com/Kilantis/ordos-board/blob/main/docs/security.md#outgoing-federation)
documentation covers the board side.

## Shared network

With Docker Compose, both projects join the external Docker network `ordos`.
Create it once:

```sh
docker network inspect ordos >/dev/null 2>&1 || docker network create ordos
```

On that network, the board reaches ordos at `https://ordos:8444`, and jobs reach
the board at `https://ordos-board:8443`. The Compose examples use these service
names and ports. Keep the network name and `driver.docker.network` in ordos's
`config.yaml` consistent. See [Installation and updates](distribution.md).

## Board webhooks into ordos

The board authenticates its webhooks with a token it signs itself
(`authentication: federation`). ordos verifies that token through an incoming
federation and accepts it on hook endpoints whose proof is `identity`.

1. Create a role for the board's calls. It needs no API permissions: the hook
   declaration grants access to that hook only.

   ```sh
   ordos role create ordos-board-hook
   ```

2. Register the board as a federation. The issuer is the board's `api-url`.
   The audience is the ordos origin the board calls. If the board uses its
   generated certificate, pass its root CA, available from the board at
   `GET /api/v1/ca`.

   ```sh
   ordos federation create ordos-board \
     --issuer https://ordos-board.example.net \
     --audience https://ordos.example.net:8444 \
     --ca-bundle ordos-board-ca.pem
   ```

   ordos fetches the board's discovery document and keys from the issuer, so
   the board's `api-url` must be reachable from ordos.

3. Grant the role to the board's signing account, the `sub` claim of its
   tokens:

   ```sh
   ordos iam-binding create --principal 'fed:ordos-board:subject:ACCOUNT' --role ordos-board-hook
   ```

4. Declare a hook endpoint with an `identity` proof and publish it with your
   workflows:

   ```yaml
   type: trigger
   id: ordos-board
   definition:
     name: ordos-board
     path: /api/v1/hooks/ordos-board
     proof:
       type: identity
       roles: [ordos-board-hook]
     triggers:
       intent-ready:
         when: "body.intent != ''"
         identifier: "'intent/' + body.intent"
         dedupKey: "headers['idempotency-key']"
   ```

5. In the board, create a webhook with the endpoint
   `https://ordos.example.net:8444/api/v1/hooks/ordos-board`, the same audience,
   `authentication: federation` and a body such as `{"intent": "{{intent.id}}"}`.

The board delivers webhooks with the system trust store of its host or
container. With ordos's generated certificate, add ordos's root CA
(`GET /api/v1/ca`) to that store, or give ordos a certificate from a trusted
authority. See [Trusting the generated CA](security.md#trusting-the-generated-ca).

The board sends an `Idempotency-Key` header and retries failed deliveries.
Using it as `dedupKey` makes a retried delivery reuse its first admission.
See [Triggers](formats.md#triggers) and
[Identity-authenticated hooks](security.md#identity-authenticated-hooks).

## Elements

Runs started by the board use the element type `intent`. Element IDs are
normalized to lowercase slugs, so intent `ORD-42` becomes `intent/ord-42`.
Declare the counters, sections and entries the element page shows under
`elements.intent` in the project definitions. See
[Element declarations](formats.md#element-declarations).

## Jobs calling the board

Jobs use a board service account. In the board, create a service account with
the `integration` role and generate its key file with
`ordos-board service-account key generate`. In ordos, store the key file as a
secret and the board's address and CA as project variables:

```sh
ordos secrets put ordos-board-credentials --file board-key.json
printf '%s' https://ordos-board:8443 | ordos variables put ordos-board-url --file -
ordos variables put ordos-board-ca --file ordos-board-ca.pem
```

Reference them in the workflow. The credentials path is your choice; point
your job tools at it:

```yaml
workflow:
  env:
    ORDOS_BOARD_URL: {variable: ordos-board-url}
    ORDOS_BOARD_CA_PEM: {variable: ordos-board-ca}
  files:
    ~/.ordos-board/credentials.json: {secret: ordos-board-credentials}
```

The variable and secret names are conventions; ordos gives them no special
meaning. See [Project variables](formats.md#project-variables) and
[Environment and files](formats.md#environment-and-files).
