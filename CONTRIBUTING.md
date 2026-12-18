# Contributing to SpawnPod

The most useful reports describe the first workflow you tried, the profile
you selected and what happened. Reports of successful runs on other Kubernetes
distributions, network plugins and architectures are welcome too.

## Share a result

[Open an issue](https://github.com/dmedovich/SpawnPod/issues/new) with a small
reproducer and the expected and observed behavior. Include what you know of
the following details.

- SpawnPod version or commit, Forgejo and Runner versions
- Kubernetes distribution and version, architecture and network plugin
- Selected profile, job image tools and whether services or source access were enabled
- Failing command or workflow step, redacted error and whether cleanup completed

Keep Runner configuration, tokens, kubeconfigs, private hostnames and raw
diagnostic archives out of issues and pull requests. Workflow output can
contain secrets. Follow the [private reporting guidance](docs/SECURITY.md#reporting-a-security-issue)
for suspected vulnerabilities.

## Work on the code

Use Linux and Go 1.26 or newer. The preferred toolchain is set in `go.mod`.
Go can [download it automatically](https://go.dev/doc/toolchain). The normal
tests need local TCP and Unix sockets. No cluster or Runner registration is
required.

```sh
make demo
make test-short
make check
go test -race -short ./...
```

`make check` runs the full suite, vet, module verification and whitespace
checks. A keepalive test takes about 100 seconds. For a quick iteration, run
`go test ./internal/engine` or the package you changed. Use `gofmt` on changed
Go files and add a regression test for behavior changes.

| Area | Start here |
| --- | --- |
| Runner requests and profile selection | `internal/adapter/forgejo`, `internal/config` |
| Recovery, cancellation and ownership | `internal/engine`, `internal/provider/kubernetes` |
| Commands and file transfer | `internal/supervisor`, `internal/workspace` |
| Installation and diagnostics | `internal/installation`, `internal/controller`, `cmd/spawnpod` |
| Network policy and source access | `internal/provider/kubernetes`, `internal/sourceproxy` |

For changes to admission, networking or the Runner protocol, describe any
live checks you ran and what remains untested. The opt-in
[K3s suite](https://github.com/dmedovich/SpawnPod/tree/main/tests/integration)
changes cluster-wide admission. Use a disposable cluster. Never upload the
private evidence directory.

Keep pull requests focused. Explain the problem, how to reproduce it and how
you verified the change. Update examples and operator documentation alongside
changes to the CLI or configuration.
