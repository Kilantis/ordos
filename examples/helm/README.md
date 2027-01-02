# ordos on Kubernetes

This chart installs one ordos server with a persistent volume. Jobs run as pods in
another namespace. The server uses its service account to manage those pods, without a
kubeconfig. It requires Helm 3 or 4, a cluster with a volume
provisioner and an existing S3-compatible bucket, dedicated to this installation.

Run these commands from an extracted Linux distribution. Build and push the image
to a registry reachable by the cluster:

```sh
docker build -f examples/docker/Dockerfile -t registry.example.com/ordos:VERSION .
docker push registry.example.com/ordos:VERSION
kubectl create namespace ordos
kubectl create namespace ordos-runners
```

Create a private `secrets.yaml` containing `master-key` (32 random bytes encoded in
base64), `initial-password` (12–72 bytes) and the bucket's credentials under
`store.s3`, as in `examples/secrets.yaml`. Keep
this file out of source control. Back up the master key separately from the data.

```sh
kubectl -n ordos create secret generic ordos-secrets --from-file=secrets.yaml
```

Create `ordos-values.yaml`:

```yaml
image:
  repository: registry.example.com/ordos
  tag: VERSION
apiURL: https://ordos.example.com
projectID: ordos
store:
  endpoint: https://s3.example.com
  bucket: ordos
  region: eu-west-3
runners:
  namespace: ordos-runners
```

Install using that values file:

```sh
helm upgrade --install ordos ./examples/helm --namespace ordos -f ordos-values.yaml
```

The initial administrator is `admin`. Its password comes from the Secret at first
startup; changing that Secret does not reset an existing account. The application
generates and persists its TLS certificate and CA by default. `tlsSecret` can name
an existing `kubernetes.io/tls` Secret instead. With a custom certificate, runner
images must trust its issuer, and its subject alternative names must cover both
the public host and the worker service host
(`ordos.ordos.svc.cluster.local` with the release and namespace above). Generated certificates are trusted automatically by
ordos workers.

## Job pod settings

`runners.pod` adds Kubernetes `spec` and `container` fields to every job pod.
`runners.tags.<name>.pod` adds fields when a job selects that name in `runnerTags`.
These settings configure jobs; `extraEnv`, `extraVolumes` and `podAnnotations`
configure the server pod.

For a namespace enforcing the restricted Pod Security profile, use the security
context in [testdata/runners.yaml](testdata/runners.yaml) as a starting point.
That file also demonstrates a tag that mounts a writable volume at `/work`.
Jobs using that tag can declare `workdir: /work`; jobs without it need another
writable directory, such as `/tmp`. Adapt these settings to your images and
namespace policies.

ordos applies defaults first, then tags in the job's declared order.
Runner-owned fields such as `image`, `command` and `resources` cannot be
replaced. See the **Kubernetes pod settings** section of `docs/configuration.md` in
the source checkout for the complete field rules.

## Ingress

For TLS termination at the Ingress controller, add:

```yaml
https: false
ingress:
  enabled: true
  className: traefik
  tls:
    - secretName: ordos-ingress-tls
      hosts: [ordos.example.com]
```

Create the TLS Secret separately, or use your cluster's certificate controller.
`apiURL` remains the public HTTPS origin. With this configuration, traffic from
the controller and workers to ordos uses HTTP inside the cluster.

To keep HTTPS inside the cluster, retain `https: true` and configure the Ingress
controller to verify the backend certificate. For Traefik, use a ServersTransport
with `rootCAs: [{secret: CA_SECRET}]` and a matching `serverName`, plus the Service annotations
`traefik.ingress.kubernetes.io/service.serversscheme: https` and
`traefik.ingress.kubernetes.io/service.serverstransport: ordos-NAME@kubernetescrd`.
The transport and its CA Secret belong in the application namespace. A controller
requires its own configuration for HTTPS backends; a standard Ingress alone does
not select or trust that connection.

## Customization and updates

Pass your own files with `-f`; later files override earlier ones. `values.yaml`
lists the image, storage, resources, scheduling and Ingress options. Set
`imagePullSecrets` for a private server image registry. Job image credentials are
configured through ordos's registry settings.

Use `extraEnv`, `extraVolumes` and `extraVolumeMounts` for additional container
settings. `podAnnotations` supports monitoring and other integrations.
`extraObjects` accepts additional Kubernetes manifests, including Helm expressions
such as `{{ .Release.Name }}`. This can supply a ServersTransport, NetworkPolicy or
certificate resource without editing the chart. Only load trusted values files.

The runner namespace must exist and differ from the application namespace. The
chart grants pod creation, observation and deletion there. It also grants creation
of registry Secrets and access to `ordos-registry-PROJECTID`; disable
`runners.manageRegistryCredentials` if jobs do not need private registry credentials.
Reserve that namespace for these jobs. These permissions are not a sandbox for
untrusted workloads; apply the cluster's workload and network policies separately.

The server has one replica because its database is SQLite. The generated data PVC
survives `helm uninstall`; back up the volume and the bucket together before
application upgrades. Use
`persistence.existingClaim` for a prepared volume. Choose storage class and initial
size before installation: changing StatefulSet volume templates is not an online
resize operation. Configuration changes restart the pod. After replacing a Secret,
run `kubectl -n ordos rollout restart statefulset/ordos`.

To replace the master key, back up the project and keep the old key separately.
Update `ordos-secrets` with the old key in `previous-master-key` and a new key in
`master-key`. Restart the StatefulSet as above. When the server logs
`master-key encrypts every stored credential`, remove `previous-master-key`
from the Secret.

For a local installation without an Ingress, set `apiURL: https://localhost:8444`
before installing so the generated certificate covers that address. Keep the
port forward running in one terminal.

```sh
kubectl -n ordos port-forward service/ordos 8444:8444
```

In another terminal, sign in and verify the CA fingerprint before accepting it.

```sh
ordos login -p local --server https://localhost:8444
```

Runner images
need a shell and `curl` or `wget`; `ordos project selftest --help` describes the check
that exercises the worker and job lifecycle.

The container runs as UID/GID 10001. An existing volume must allow that user to
write, or support Kubernetes volume ownership changes through `fsGroup`.

## Chart checks

From a repository checkout with Helm and Go installed:

```sh
helm lint examples/helm
go test -tags integration ./internal/runner/internal/kubernetes -run '^TestHelmRunnerConfiguration$'
```

The integration test renders the chart, extracts `config.yaml`, and reads it
through the server configuration parser and the runner. It checks default
values, pod and tag settings, and rejection of reserved fields. No cluster is
needed. Helm lint alone does not validate the embedded configuration string.
