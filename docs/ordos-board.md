# Connecting ordos-board

[ordos-board](https://github.com/Kilantis/ordos-board) tracks intents and topics
with process states. It is a separate application with its own installation.
ordos and the board connect only through their public APIs:

- the board sends webhooks to an ordos hook endpoint, which starts workflows for
  the intent;
- jobs call the board's API to read intents and report results.

Follow this page once to connect them. It uses the example
[`examples/first-workflows/ordos-board/`](../examples/first-workflows/ordos-board/),
which reads each new intent and asks what is missing from it. The board's
documentation has the details of its
[webhooks](https://github.com/Kilantis/ordos-board/blob/main/docs/configuration.md#webhooks)
and of its [federation](https://github.com/Kilantis/ordos-board/blob/main/docs/security.md#outgoing-federation).

These examples use `https://ordos.example.net:8444` as the ordos `api-url`
and `https://ordos-board.example.net` as the board's `api-url`.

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

## Jobs calling the board

Each job signs in to the board with a token issued by ordos. You don't need
to store a key. Create the parameters below before publishing the workflow.
ordos checks that they exist at publication time.

1. In the board, under **IAM → Identity federations**, add a federation:

   | Field | Value |
   |---|---|
   | Identifier | `ordos` |
   | Issuer | `https://ordos.example.net:8444` |
   | Audiences | `https://ordos-board.example.net` |
   | Identity template | `{{workflow}}` |
   | Attribute | name `issuer`, value `{{iss}}` |
   | CA bundle | ordos's root CA (`GET /api/v1/ca`), if it uses its generated certificate |

   With this identity template, the board shows the workflow's name as the author
   of its comments.

2. Under **IAM → Role assignments**, add an assignment of kind **Federation**: the
   federation `ordos`, the attribute `issuer`, the value
   `https://ordos.example.net:8444` and the role **Integration**. This role reads
   and writes intents and comments, and files proofs with their screenshots.

3. In ordos, store the board's address, and its CA if it uses its generated
   certificate:

   ```sh
   curl -k https://ordos-board.example.net/api/v1/ca >ordos-board-ca.pem
   printf '%s' https://ordos-board.example.net | ordos parameters put ordos-board-url --file -
   ordos parameters put ordos-board-ca --file ordos-board-ca.pem
   ```

The job asks for its token, then calls the board. The audience must be one of the
federation's audiences:

```yaml
workflow:
  env:
    BOARD_URL: {parameter: ordos-board-url}
    CURL_CA_BUNDLE: /work/board-ca.pem
  files:
    /work/board-ca.pem: {parameter: ordos-board-ca}
jobs:
  ask:
    commands:
      - run: |
          curl -fsS -H "Authorization: Bearer $(ordosw identity-token --audience "$BOARD_URL")" \
              "$BOARD_URL/api/v1/intents/ORD-42"
```

The parameter names are conventions; ordos gives them no special meaning. See
[Outgoing job identity](security.md#outgoing-job-identity),
[Parameters](formats.md#parameters) and
[Environment and files](formats.md#environment-and-files).

A tool that signs in with a key file can use a
[service account of the board](https://github.com/Kilantis/ordos-board/blob/main/docs/ordos.md#1-create-a-service-account-for-ordos)
instead. Store its file as a secret, and give it to the job with `files`.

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
   generated certificate, pass its root CA with `--ca-bundle`.

   ```sh
   ordos federation create ordos-board \
     --issuer https://ordos-board.example.net \
     --audience https://ordos.example.net:8444 \
     --ca-bundle ordos-board-ca.pem
   ```

   ordos fetches the board's discovery document and keys from the issuer, so
   the board's `api-url` must be reachable from ordos.

3. Grant the role to the account the board signs with, `ordos-board` by default.
   The board shows it under **Configuration → Signing key**.

   ```sh
   ordos iam-binding create --principal 'fed:ordos-board:subject:ordos-board' --role ordos-board-hook
   ```

4. Declare a hook endpoint with an `identity` proof and publish it with your
   workflows, for example with `ordos apply examples/first-workflows/ordos-board`.
   This is the endpoint of the example:

   ```yaml
   type: trigger
   id: ordos-board
   definition:
     name: ordos-board
     path: /api/v1/hooks/ordos-board
     proof: {type: identity, roles: [ordos-board-hook]}
     triggers:
       intent-created:
         when: body.event == 'intent-created'
         identifier: "'intent/' + body.intent"
         dedupKey: headers['idempotency-key']
   ```

5. Once the endpoint is published, add the webhook in the board, under
   **Process → Webhooks**:

   | Field | Value |
   |---|---|
   | Trigger | `intent.created` |
   | Method | `POST` |
   | Endpoint | `https://ordos.example.net:8444/api/v1/hooks/ordos-board` |
   | Authentication | Federated token |
   | API audience | `https://ordos.example.net:8444` |
   | JSON body | `{"event": "intent-created", "intent": "{{intent.id}}"}` |

   The trigger can also be a state of your process, such as `develop`, which
   fires when an intent enters it, or another event such as `intent.comment`.
   Name each `event` as you like: the body and `when` only have to agree.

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

## Troubleshooting

| Symptom | Check |
|---|---|
| An event starts nothing | Check **Process → Deliveries** on the board. If no delivery appears, check that the webhook is enabled and listens for this event. |
| A delivery ends with HTTP 401 or 403 | The webhook uses **Federated token**, its audience matches the federation in ordos, and the role is assigned to the board's signing account. |
| A delivery succeeds but no run starts | **Received calls** in ordos: the body matches no trigger. |
| A job gets HTTP 401 from the board | The issuer, the audience and the CA bundle of the federation `ordos` on the board. |
| A job gets HTTP 403 from the board | The role assignment of the federation, and its role. |
