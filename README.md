# SpawnPod

**Run each Forgejo Actions job in its own Kubernetes Pod without a Docker daemon.**

Keep the official Forgejo Runner and your workflow files. A `runs-on` label
selects a profile you control. SpawnPod checks the image and time limit, creates
a Pod, and shares its workspace across steps. If the controller stops mid-command,
its replacement uses the saved record to clean up without replaying the command.

[Release candidate v0.1.0-rc.7](https://github.com/dmedovich/SpawnPod/releases/tag/v0.1.0-rc.7)
· [K3s quickstart](docs/QUICKSTART-K3S.md)
· [Security model](docs/SECURITY.md)
· [Test results](docs/VALIDATION.md)

The source tree includes [Go security updates](https://go.dev/doc/devel/release#go1.27.5)
that postdate the RC7 binaries. Use the source checkout for the demo.

## Try it without a cluster

On Linux with Go and Make, run the demo from a source checkout.

```sh
git clone https://github.com/dmedovich/SpawnPod.git
cd SpawnPod
make demo
```

The demo sends two simulated Runner requests through the Forgejo adapter and
uses an in-memory Kubernetes API. Watch an unapproved image get rejected before
any API call, then see an approved Pod created and removed after a simulated
controller restart. It reads the example configs, requires no credentials and
runs no containers. Go may download the toolchain and dependencies on first use.

To inspect the policies the controller expects, run
`go run ./cmd/spawnpod render-admission --config deploy/config.example.yaml`.
The example digests are placeholders. Replace them before installation.

## Run a workflow

After [installing SpawnPod and registering Runner](docs/QUICKSTART-K3S.md),
save this as `.forgejo/workflows/spawnpod.yml` and dispatch it from Forgejo.
The default profile works without checkout, Node.js or external network access.

```yaml
name: SpawnPod smoke test
on: workflow_dispatch
jobs:
  smoke:
    runs-on: spawnpod
    steps:
      - shell: sh
        run: echo "hello from step one" > message.txt
      - shell: sh
        run: cat message.txt
```

Both steps run in the same Pod. The second prints `hello from step one`.
The [full smoke workflow](deploy/release/workflow-smoke.yml) also checks the
user ID and the absence of the standard Kubernetes API token file.

## What the operator controls

```text
        Forgejo
           ▲
           │
infra   Official Runner ── Unix socket ──► SpawnPod controller
                                               │ Kubernetes API
ci                                             ├─ Job Pod with /workspace
                                               ├─ Optional service Pods
                                               └─ ConfigMap for recovery
```

- **Images and resources.** Each [profile](deploy/config.example.yaml) pins an
  image by digest and sets the UID, CPU, memory, storage and lifetime. The
  installation bundle includes admission policies, RBAC, quotas and network policies.
- **Credentials.** Only Runner mounts its registration Secret. Only the
  controller receives a Kubernetes API token. Job Pods run as non-root with
  a read-only root filesystem.
- **Network access.** Start with default-deny networking. For HTTPS checkout,
  add a [separate source profile and proxy](docs/SOURCE-PROXY.md) with approved
  destinations. Workflows in the Runner's [registration scope](docs/SECURITY.md#trust-and-isolation)
  can request either label. Runner downloads action code over its own network path.
- **Recovery.** The controller tracks resource identities in ConfigMaps and
  retries cleanup after interruptions. Inspect records with `spawnpod environments`
  and check an installation with `spawnpod doctor`.

## Compatibility and limits

Tested with **Forgejo Runner v13.1.0** and K3s v1.34.12+k3s1 on Linux/amd64.
The [Runner plugin protocol](https://forgejo.org/2026-09-runner-release-v131/)
is experimental. Other Runner versions and execution on ARM64 remain unverified.
The cluster needs Kubernetes 1.34 or later, admission policy support and a
network plugin that enforces NetworkPolicy.

Use one active controller. Job Pods share the node kernel. Mutually hostile
tenants need a separate isolation boundary. Privileged Docker-in-Docker,
arbitrary Pod specs, SSH checkout and cross-job caches are unsupported.

## Documentation and feedback

- [Verify a release and prepare images](docs/INSTALL.md) · [Upgrade and roll back](docs/UPGRADES.md)
- [Architecture and lifecycle](docs/ARCHITECTURE.md) · [Protocol and limits](docs/SPEC.md)
- [RC7 release notes](docs/releases/v0.1.0-rc.7.md) · [Build a release](docs/RELEASE.md)
- [Contribute or report a problem](CONTRIBUTING.md) · [Report a security issue](docs/SECURITY.md#reporting-a-security-issue)

Feedback from other clusters is especially useful. Include the Runner and
Kubernetes versions, network plugin and which step succeeded or failed.
Remove credentials and private URLs before sharing logs.

Licensed under [Apache-2.0](LICENSE). The vendored Forgejo plugin schema
retains its upstream MIT notice.
