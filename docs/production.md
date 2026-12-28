# Production checklist

Use this list before running ordos for real work. Each item links to the
reference page that describes the behavior.

## Runtime access

- **The Docker socket is root-equivalent.** Anyone who can use it, including
  ordosd, controls the Docker host. Run ordos on a host or VM dedicated to it,
  restrict the socket to trusted users, and do not mount it into job
  containers. See [security](security.md#deployment-boundary).
- **On Kubernetes, give jobs their own namespace.** The server's service
  account needs pod and, for registry credentials, secret permissions there.
  These permissions are not a sandbox; apply your workload and network policies.
  See [configuration](configuration.md#driver) and the
  [Helm chart](../examples/helm/README.md).
- **Treat jobs as trusted project code.** They receive their declared secrets
  directly. Runtime inspection can reveal job credentials. See
  [security](security.md).

## Secrets and keys

- **Back up the master key.** `master-key` in `secrets.yaml` encrypts named
  secrets, registry credentials and signing keys in the database. Without it,
  they are unreadable. Store it apart from database backups and restrict the
  file to mode 0600. See [named secrets](security.md#named-secrets).
- **Remove `initial-password`** after the first startup, and supply it again
  only for `ordosd recover-admin`. See
  [configuration](configuration.md#master-key-initial-password-and-s3-credentials).
- **Rotate signing keys** with `ordos signing-keys rotate` when needed. See
  [expiry](security.md#expiry).

## TLS and certificates

- Choose one mode: the generated CA, your own certificate, or `https: false`
  behind a TLS-terminating proxy. See
  [network and identity](configuration.md#network-and-identity).
- With the generated CA, distribute `data-directory/tls/ca.pem` to browsers and
  CLI users, and verify its fingerprint. See
  [trusting the generated CA](security.md#trusting-the-generated-ca).
- Generated server certificates last up to one year, bounded by the CA's
  expiration, and renew only at startup when fewer than 30 days remain.
  Restart within that window.
- With your own certificate, configure trust in job images yourself.

## Roles and accounts

- Give people the least role they need: `viewer`, `user` or `operator`. Keep
  at least two administrators. See [roles and IAM](security.md#roles-and-iam).
- Use service accounts for automation, and incoming federations for CI or
  other services that issue their own tokens. See
  [users and service accounts](security.md#users-and-service-accounts).
- Give webhook senders a proof: `token`, `hmac` or `identity`. Use `none` only
  on networks you control. See [webhook senders](security.md#webhook-senders).

## Network exposure

- Publish only the addresses you need in `listen` or in the Compose `ports`.
  The examples bind to `127.0.0.1`.
- Containers must reach `api-url`, or `worker-api-url` when set.
- Public routes are `/api/v1/health`, worker downloads, `/api/v1/ca`, the
  JWKS and discovery documents, and the hook endpoints. Worker downloads allow
  16 concurrent responses per source address; add bandwidth limits when they
  are exposed to untrusted networks. See
  [routes with separate access rules](security.md#routes-with-separate-access-rules).

## Backup and restore

Back up these items together:

| Item | Location with the example paths | Notes |
|---|---|---|
| SQLite database | `data/ordos.db` | Definitions, runs, identities, settings, encrypted secrets, and knowledge and memories with their search index. Back it up with ordosd stopped, or with SQLite's online backup. |
| Object store | `data/store/` for disk, or the S3 bucket | Files, the definitions' assets, archived logs and archived conversations. |
| Master key | `secrets.yaml` | Required to read encrypted values. |
| Configuration | `config.yaml` | Restore with the same `project-id`. |
| Generated CA | `data/tls/` | Keeps clients' trust after a restore. |

The model cache is reconstructible. To restore, stop ordosd, restore the
database and the object store, then start ordosd. Do not restore a database
under a running ordosd. See [knowledge and memory](operations.md#knowledge-and-memory)
and [local embedding files](configuration.md#local-embedding-files).

## Monitoring and logs

- `GET /api/v1/health` is public. It answers HTTP 200 with `up` and one entry
  per component; check `up`, not the status code. `up` is also false while
  the search index is loading or rebuilding.
- `ordos project selftest` checks container execution, resource transfers and
  logs. Run it after installation and upgrades. See
  [check the installation](operations.md#check-the-installation).
- ordosd writes text logs to standard error. With Compose, read them with
  `docker compose logs`; with Kubernetes, with `kubectl logs`.
- By default, ordos keeps runs and their logs. Watch disk or bucket usage, and
  add [lifecycle rules](configuration.md#lifecycle) to delete the old ones.

## Upgrades and rollback

- Back up before each upgrade. Replace the distribution, keep the
  configuration and data, and restart. Startup applies pending migrations.
  See [update](distribution.md#update).
- Migrations only move forward. To roll back, stop ordosd, restore the backup
  taken before the upgrade, and start the previous distribution.
- Run one ordosd per database and disk store. The startup lock prevents
  concurrent preparation, not several servers sharing the data.
