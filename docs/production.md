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

Keep the database and object store at the **same recovery point**. The
database lists the files to keep. Restoring an older database against a newer
store can cause cleanup to delete files that the restored database does not
reference. An online SQLite backup alone cannot protect those files.

### Take a backup

1. Stop incoming work. Run `ordos standby` and let active jobs finish. Stop
   ordosd and prevent automatic restarts. Standby alone still allows writes.
2. While the server is stopped, copy the items below. Check the configured
   paths, including any outside the data directory. Record the ordos version,
   project ID, backup time and the object store snapshot or bucket version set.
3. Verify that the copy completed before restarting ordosd. Run `ordos resume`
   if the project was running before the backup. Keep a separate copy that
   the server cannot modify.

| Item | What to keep |
|---|---|
| SQLite | `data/ordos.db` and any accompanying journal or WAL files. The database includes definitions, runs, identities, settings, encrypted secrets, memory, knowledge and the search index. |
| Disk store | The entire `data/store/` directory, including `listing.db` and `files/`. Preserve empty directories. |
| S3 store | If using S3, a recoverable copy of all project objects at the same point in time. Keep the bucket dedicated to one project. |
| Configuration | `config.yaml`, the configured secrets file and any external TLS material. Protect the master key separately from the database backup. |
| Generated certificates | The complete `data/tls/` directory, including private keys. Restrict access to the backup. |

### Test a restore

1. Keep the original backup intact. Restore a copy into an isolated environment
   with the same ordos version and project ID. Use a separate database, object
   store and runtime. Check that the restored configuration cannot reach
   production services or receive live webhooks.
2. Before starting ordosd, verify the paths and compare the restored files
   with the backup. A new database is refused if the store already contains
   resource blobs. This check cannot identify two unrelated initialized
   projects or snapshots taken at different times.
3. Start ordosd. Check `ordos health`, sign in, inspect a known run and read
   its archived logs. Download representative files and compare their contents
   with known good copies. A healthy status alone does not verify each object.
4. For a production rollback, stop ordosd first. Preserve the current state
   separately and restore the complete, tested set before restarting.

The [model cache](configuration.md#local-embedding-files) can be rebuilt.
An [export](operations.md#apply-a-project-folder) of definitions and configuration omits run history
and secret values and cannot restore a project by itself.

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

## Check an S3 endpoint

Use a dedicated test bucket and credentials with list, read, write and delete
access. Supply `ORDOS_PROBE_S3_ENDPOINT` (an HTTPS URL for remote services),
`ORDOS_PROBE_S3_REGION`, `ORDOS_PROBE_S3_BUCKET`, `ORDOS_PROBE_S3_KEY` and
`ORDOS_PROBE_S3_SECRET` through the test environment. From the repository root run

```sh
go test -tags 'integration ordosprobe' -count=1 -v -run '^TestS3Provider$' ./internal/blobstore
```

Look for PASS on `TestS3Provider`. Without an endpoint the test skips.
It uploads synthetic data in several parts, moves it, lists the prefix,
checks the bytes and replaces the object. Cleanup deletes the two test keys
under a random `ordos-probe/` prefix. Versioned buckets can retain old versions.
