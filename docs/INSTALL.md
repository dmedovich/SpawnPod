# Install and operate SpawnPod

Use this guide to verify the release and choose your images. Continue with
the [K3s quickstart](QUICKSTART-K3S.md) for a first deployment and a real
Forgejo workflow. For an existing installation, use the [drained upgrade
procedure](UPGRADES.md).

Start with a Linux/amd64 test cluster and one active controller. Review the
[security model](SECURITY.md) and [validation results](VALIDATION.md).

## Prerequisites

- Kubernetes 1.34 or later with ValidatingAdmissionPolicy, Restricted Pod Security,
  an enforcing NetworkPolicy implementation, and sufficient ephemeral storage.
  The tested baseline is K3s v1.34.12+k3s1.
- An existing Forgejo instance and an official Runner v13.1.0 registration.
  The quickstart creates the Runner container alongside the controller.
  See [official Runner installation](https://forgejo.org/docs/latest/admin/actions/installation/docker/)
  and [registration](https://forgejo.org/docs/v15.0/admin/actions/registration/).
- Administrator access for the one-time namespace/RBAC/admission installation.
  Runner never receives this credential.
- Approved job images containing the workflow's tools, runnable with a numeric
  non-root UID and a read-only root filesystem. Node actions need Node in the
  job image. The release's scratch image is the controller/agent runtime, not
  a general job image.
- A separately operated source proxy if using `network: source`. Its fixed
  endpoint must be reachable from Pods and its approved destination routes
  must be maintained. The isolated default profile needs no source proxy.

## Verify the downloaded package

The RC7 examples below refer to the October release. That build predates
the [Go 1.27.5 security fixes](https://go.dev/doc/devel/release#go1.27.5).
For a test with the updated toolchain, [build a local package](RELEASE.md#build-the-artifacts)
from current sources. Local previews have no release attestations. Keep
them separate from published artifacts.

Download all assets from the [same GitHub release](https://github.com/dmedovich/SpawnPod/releases)
into an empty directory. The following example uses GitHub CLI on Linux/amd64.
If you downloaded the assets in a browser, skip the `gh release download` line.

```sh
release_version=v0.1.0-rc.7
package="spawnpod_${release_version}_linux_amd64"
gh release download "$release_version" --repo dmedovich/SpawnPod
gh attestation verify SHA256SUMS --repo dmedovich/SpawnPod
sha256sum -c SHA256SUMS
gh attestation verify "$package.tar.gz" --repo dmedovich/SpawnPod
tar -xzf "$package.tar.gz"
cd "$package"
sha256sum -c BINARY_SHA256SUMS
./spawnpod version
./spawnpod-agent version
./spawnpod-source-proxy version
```

All three versions should match `$release_version`. Check the revision and
`dirty: false` in `release.json`. The checksums detect corruption. The
attestations identify the build source. Stop if verification fails.

## Prepare runtime and Runner images

For the published multi-platform image, use the full reference from
`../GHCR_DIGEST`. Verify its [Cosign signature](RELEASE.md#publish) from the
download directory. Return to the extracted package directory and set
`RUNTIME_IMAGE=$(cat ../GHCR_DIGEST)`. The same image supplies the controller,
agent and optional source proxy.

Alternatively, build the runtime from the extracted package and push to your
own registry.

```sh
release_version=$(cat VERSION)
podman build --build-arg VERSION="$release_version" \
  -f deploy/release/runtime.Dockerfile -t "registry.example.com/spawnpod:$release_version" .
podman push "registry.example.com/spawnpod:$release_version"
```

Set `RUNTIME_IMAGE` to the immutable `registry.example.com/spawnpod@sha256:...`
reference reported by the registry. A registry may change a local digest.

For a single-node offline K3s test, use the local image archive and the
corresponding `IMAGE_DIGEST` from the same release.

```sh
release_version=$(cat VERSION)
RUNTIME_IMAGE=$(cat ../IMAGE_DIGEST)
sudo k3s ctr -n k8s.io images import --digests "../spawnpod_${release_version}_linux_amd64.oci.tar"
sudo k3s ctr -n k8s.io images tag "localhost/spawnpod:$release_version" "$RUNTIME_IMAGE"
sudo k3s ctr -n k8s.io images list
```

Import/tag on every eligible node, or use a reachable registry. Obtain the
[official Runner image](https://forgejo.org/docs/latest/admin/actions/installation/docker/)
for version 13.1.0, verify `/bin/forgejo-runner --version`, record its digest
and make it available to the cluster. SpawnPod does not redistribute the
Runner binary in its package.

Set `RUNNER_IMAGE` to the complete verified Runner image reference including
its digest. Also choose a digest-pinned **job image** for the approved profile.
For the smoke test it needs `/bin/sh`, `id`, `uname` and `cat`. For checkout or
Node-based actions, include Git, CA certificates and a compatible Node runtime.

## First installation

Continue with [step 1 of the K3s quickstart](QUICKSTART-K3S.md#1-prepare-configuration-and-images)
from the extracted directory. It uses two dedicated namespaces, `infra` for
Runner and the controller and `ci` for workloads. The supplied static RBAC and
network files assume these names and the example Lease name. To generate a
complete set of manifests for custom namespaces, see [installation bundles](UPGRADES.md).

Only the controller mounts a projected rotating ServiceAccount token. Runner
mounts its own registration Secret and waits for the private socket. Both
containers use UID/GID 10001 and a read-only root filesystem. With private PKI,
configure trusted CAs for Runner and the job image separately.

Leave the default profile isolated for the first run. For HTTPS checkout,
follow the [source proxy runbook](SOURCE-PROXY.md). The operator deploys and
maintains the proxy separately. Source jobs require a matching egress policy
and verified routes.

## Verify the installation

```sh
kubectl -n infra logs deployment/spawnpod -c controller
kubectl -n infra logs deployment/spawnpod -c runner
kubectl -n infra exec deployment/spawnpod -c controller -- \
  /spawnpod doctor --config /etc/spawnpod/config.yaml
kubectl -n infra exec deployment/spawnpod -c controller -- \
  /spawnpod smoke --config /etc/spawnpod/config.yaml
kubectl -n infra port-forward service/spawnpod-monitor 9090:9090
# In another terminal:
curl --fail http://127.0.0.1:9090/healthz
curl --fail http://127.0.0.1:9090/readyz
curl --fail http://127.0.0.1:9090/metrics
```

Then dispatch a real Forgejo workflow with sequential steps, file transfer
and cancellation. If enabled, test service isolation and source checkout.
The source repository includes
`tests/integration/check-cluster-policy.py` and an opt-in K3s acceptance suite.
See its [test instructions](https://github.com/dmedovich/SpawnPod/tree/main/tests/integration). `doctor`
and a healthy Pod alone do not establish isolation.

Do not expose monitoring to the public internet. Restrict management access
using your cluster networking controls. Scrape RPC latency sum/count and
reconciliation failures; investigate increasing failures or stale successful
reconciliation timestamps. Production capacity and SLOs must be measured on
the target node before raising job concurrency.

## Upgrade, rollback and credentials

Follow [the full upgrade and recovery procedure](UPGRADES.md). Pause
submissions, drain all jobs, stop the old controller and wait for its Pod
to disappear before changing admission. Preserve the previous bundle, the
Runner Secret and environment records. Rollback restores the matching policy,
network, RBAC, config and images together.

Record schemas 1 and 2 are readable. Unknown versions block startup. Do not
delete records to force a downgrade. Controllers through rc.4 require the
original `spawnpod.dev/managed: "true"` default-deny selector. Omit
`tombstoneRetention` from configs for versions that reject it. The historical
rc.1/rc.2 controller test used the current agent image. Avoid the vulnerable
rc.1 agent.

Rotate Runner credentials by replacing the private Secret and restarting
the Deployment while quiesced. Kubernetes projected tokens rotate
automatically. Review source route pins and CA expiry independently.

For diagnosis use `environments list`, `environments inspect ID` and
`environments cleanup --dry-run` with the configured identity. The last
command is a preview; this candidate has no destructive manual cleanup CLI.
The controller retries owned cleanup. Restore API access or restart the
controller to reconcile interrupted environments; never remove unverified
foreign resources. Uninstall only after jobs are drained and resources
cleaned, and preserve state until recovery is no longer needed.

Cleaned ConfigMaps are durable retry tombstones. They retain only management
metadata and expire after `controller.tombstoneRetention` (default `24h`,
configurable from `1m` to `24h`) on a successful reconcile sweep. For small
ConfigMap quotas choose a shorter retention or a budget sized for the number
of jobs completed during that period. `inspect` reports `retained_until`, Pod
presence and the record-level cleanup decision. `doctor --strict` fails on
quota headroom or local-image warnings; `doctor --installation` additionally
checks the Runner Secret key, mounted config and infra quota with operator
credentials. See the quickstart for identity and quota limitations.
