# Forgejo + K3s quickstart

Run a first Forgejo workflow in an isolated Pod, then watch SpawnPod remove
the Pod. Start with a Linux/amd64 K3s test cluster (Kubernetes 1.34 or later)
with enforcing NetworkPolicy and ValidatingAdmissionPolicy. Use dedicated
`infra` and `ci` namespaces. The example changes admission at cluster scope
and denies traffic for **every Pod in `ci`**. Check your kubectl context first.

Follow [package verification](INSTALL.md#verify-the-downloaded-package) and
[image preparation](INSTALL.md#prepare-runtime-and-runner-images). Run the
commands below in the extracted package directory with `RUNTIME_IMAGE` and
`RUNNER_IMAGE` set to the verified digest references.

## 1. Prepare configuration and images

```sh
kubectl config current-context
install -m 600 deploy/config.example.yaml operator.yaml
${EDITOR:-vi} operator.yaml
```

| Field in `operator.yaml` | Value for this run |
| --- | --- |
| `agentImage` | The entire `RUNTIME_IMAGE` reference, identical to `--controller-image` |
| `profiles.default.image` | Approved job image with `/bin/sh`, `id`, `uname` and `cat`, usable as UID/GID 10001 with a read-only root filesystem |
| `profiles.default.network` | `isolated` |
| `controller.enableServices` | `false` |
| `kubernetes.kubeconfig` | Absolute path to the local admin kubeconfig for the same cluster as kubectl |

Paste full image references with 64 lowercase hexadecimal digest characters.
The YAML loader does not expand environment variables. The renderer removes
the local kubeconfig path and configures in-cluster credentials.

Each completed job retains one ConfigMap for retries. At one job per minute,
the default `24h` retention would need 1,440 records, exceeding the example
`maxConfigMaps: 1024` quota even if all Pods were removed on time. Size the
quota for active jobs, completed jobs within the retention window, other
ConfigMaps and cleanup delays. Alternatively, shorten
`controller.tombstoneRetention` (allowed range `1m` to `24h`). At that same
rate, `1h` retains about 60 completed records and limits retry history to an hour.

```sh
./spawnpod validate --config operator.yaml
./spawnpod render-admission --config operator.yaml > admission.yaml
./spawnpod render-deployment --config operator.yaml \
  --controller-image "$RUNTIME_IMAGE" --runner-image "$RUNNER_IMAGE" \
  > installation.yaml
```

Validation prints `configuration valid`. The examples pass syntax checks
even with placeholder digests. Rendered YAML includes resource totals as comments.
Review it before applying. Namespace/RBAC and the default-deny manifest are
maintained in `deploy/`; admission and installation YAML are generated.

## 2. Install the security baseline

```sh
kubectl apply -f deploy/security.yaml
kubectl apply -f deploy/network-default-deny.yaml
kubectl apply -f admission.yaml
kubectl -n ci get resourcequota,limitrange,networkpolicy
```

Look for the `spawnpod-namespace-budget` quota, `spawnpod-container-ceilings`
LimitRange and `spawnpod-default-deny` policy.
The default-deny policy selects every Pod in `ci` and denies both directions.
The original `spawnpod.dev/managed: "true"` selector is also accepted at
controller startup. Extra selector requirements or allow rules are rejected.
Policies are additive: this check cannot establish that another policy has
not granted access. Verify packet isolation separately using the existing
[acceptance suite](https://github.com/dmedovich/SpawnPod/tree/main/tests/integration).

Do not remove admission or namespace security labels to bypass a failed
preflight. Regenerate admission after changing images, profiles or budgets.
For rollback restore the matching previous config, admission and installation
manifests together. Keep the namespaces and durable records until jobs drain.

## 3. Register Runner and create its Secret

For a first test, [register the Runner](https://forgejo.org/docs/v15.0/admin/actions/registration/)
in the test repository under **Settings → Actions → Runners**. Keep the
generated UUID and shared secret private. Copy
`deploy/release/runner.example.yaml` to a private location outside the repo,
with file mode 0600, and fill `server.connections.forgejo.url`, `uuid`, and
`token`. The image after `spawnpod:spawnpod://` must exactly match
`profiles.default.image`. Keep `runner.timeout` at or below
`profiles.default.maxLifetime`, or SpawnPod will reject the job.

For example, prepare a private temporary file with no credentials in shell
arguments or history:

```sh
umask 077
SPAWNPOD_RUNNER_DIR=$(mktemp -d)
install -m 600 deploy/release/runner.example.yaml "$SPAWNPOD_RUNNER_DIR/runner.yaml"
${EDITOR:-vi} "$SPAWNPOD_RUNNER_DIR/runner.yaml"
kubectl -n infra create secret generic spawnpod-runner \
  --from-file=runner.yaml="$SPAWNPOD_RUNNER_DIR/runner.yaml"
```

Contract: Secret **`infra/spawnpod-runner`**, nonempty key **`runner.yaml`**,
mounted only in Runner at **`/etc/runner/runner.yaml`**. A `token` key alone is
insufficient. Kubernetes now refuses the volume mount when `runner.yaml` is
missing. Do not print the Secret or commit the private file. Remove the
temporary private directory after the Secret is created, according to your
credential handling policy; editors may also create backup files.

To rotate, quiesce Runner scheduling, replace the Secret from the new private
file, then restart the Deployment. Revoke the old Runner registration in
Forgejo. Remove disposable test Runner registrations when finished.

## 4. Check resources before rollout

The reference Deployment uses two containers. Each requests `100m` CPU and
`128Mi` RAM and limits `1` CPU and `512Mi` RAM. The Pod totals are `200m`,
`256Mi` requests and `2`, `1Gi` limits. It uses `Recreate`, without a surge
replica. ResourceQuota includes existing namespace usage; CPU **limits** of
`2100m` plus `2000m` require at least `4100m`, even if actual CPU usage is low.
Requests affect placement; limits cap usage; quota is a namespace admission
budget. None of these proves that a node currently has free capacity.

Apply only the generated ConfigMap first (first YAML document), so doctor can
compare the mounted configuration without starting the Deployment:

```sh
kubectl apply --dry-run=client -f installation.yaml
sed '/^---$/,$d' installation.yaml | kubectl apply -f -
```

Run both checks with an admin kubeconfig that permits impersonating the
controller ServiceAccount.

```sh
./spawnpod doctor --config operator.yaml --as-controller --strict
./spawnpod doctor --config operator.yaml --installation --strict
```

Doctor reports `OK`, `WARN`, `FAIL` and a summary. Exit 0 means no failures;
exit 1 means a failed check, invalid invocation/config, or, with `--strict`,
any warning. Installation checks need operator permissions for infra
Secret/ConfigMap/quota reads; the controller's Role intentionally lacks Secret
access. These two commands use different identities. `--installation` verifies
the required nonempty Secret key, never prints its data, and checks the
normalized `config.yaml`. It does not validate Runner credentials with Forgejo.

Quota warnings compare a **new complete environment** and a **new installation
Pod** against currently available quota. Already running objects are included
in usage: a pre-upgrade warning can clear after the old Pod is drained and
deleted. Scoped quotas need manual evaluation. Doctor does not reserve quota,
check physical node capacity, or prove image availability. An unobserved usage
value produces a warning; wait for the quota controller before repeating.

## 5. Start and verify

```sh
kubectl apply -f installation.yaml
kubectl -n infra rollout status deployment/spawnpod --timeout=180s
kubectl -n infra logs deployment/spawnpod -c controller --tail=100
kubectl -n infra logs deployment/spawnpod -c runner --tail=100
kubectl -n infra exec deployment/spawnpod -c controller -- \
  /spawnpod doctor --config /etc/spawnpod/config.yaml
```

Expected: Deployment `1/1`, controller acquires Lease and serves the plugin
socket, Runner appears online in Forgejo. A missing `runner.yaml` produces a
volume mount error: recreate the Secret with the required key. Admission drift
requires regenerating matching policy. A quota failure requires waiting for
cleanup or reviewing the budget, not disabling security checks.

## 6. Run a real workflow and check cleanup

Copy [the smoke workflow](../deploy/release/workflow-smoke.yml) to
`.forgejo/workflows/spawnpod-smoke.yml` in a test repository with Actions
enabled. Commit it to the default branch. It needs no checkout, Node or
external network access. Start these watchers in separate terminals before
dispatching it in Forgejo, since the Pod can disappear quickly.

```sh
kubectl -n ci get pods -l spawnpod.dev/managed=true --watch
kubectl -n infra logs deployment/spawnpod -c controller --follow
```

Check three results independently:

1. Forgejo reports **success** and prints `SpawnPod smoke test passed`.
2. A CI Pod was created and lifecycle logs include `environment.created`,
   `environment.ready`, `execution.started`, `execution.finished` with
   `exit_code=0`, and `environment.cleanup.completed`, correlated by `environment_id`.
3. The Pod is removed, its record becomes `cleaned`, and the ConfigMap expires
   after `cleaned_at + tombstoneRetention` on a successful reconciliation sweep.

```sh
./spawnpod environments list --config operator.yaml
./spawnpod environments inspect --config operator.yaml ENVIRONMENT_ID
./spawnpod environments cleanup --config operator.yaml --dry-run
kubectl -n ci get configmaps -l spawnpod.dev/managed=true
```

Inspect includes Pod presence, identity match, cleanup decision, and retention
deadline. Preview never mutates objects and cannot see active controller
operations or terminal service loss. Record expiration is safe to retry; API
outages delay it. Do not delete records while their resources may still exist.
Repeat the smoke several times, then exercise a failing step and cancellation.
Confirm no old cleaned records remain beyond retention once the API is healthy.

## Image locality and pull troubleshooting

Job and service builders explicitly use `IfNotPresent`; digest-pinned
installation containers also use the Kubernetes default `IfNotPresent`.
For a single-node offline test, import and tag each exact image reference in
K3s containerd as described in [INSTALL](INSTALL.md). A Podman image on the
host is not automatically a containerd image. `localhost/...@sha256:...`
only works where that reference was imported; another node may try its own
loopback registry. Doctor warns on these references. For multiple nodes,
publish approved images to a reachable registry and use its manifest digest,
or import the exact reference on every eligible node. These checks also apply
to the runtime image used by the agent init container.

For `ImagePullBackOff`, inspect Pod events with `kubectl -n ci describe pod NAME`
and check registry reachability, trust/authentication, exact imported reference
and architecture. SpawnPod job admission forbids `imagePullSecrets`; registry
authentication must be provided through operator-managed node/runtime setup.
Changing generated manifests by hand can violate admission; change the
generator/configuration and rerender when introducing a new supported behavior.
