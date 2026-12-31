# kubectl podclue

[![Test](https://github.com/moitrasayan007/kubectl-podclue/actions/workflows/test.yml/badge.svg)](https://github.com/moitrasayan007/kubectl-podclue/actions/workflows/test.yml)

**Did the Pod recover, or did Kubernetes replace it?** Save a small baseline before a fix, then compare readiness and restart counts afterward. Podclue checks the Pod UID so a replacement with the same name won't look like a restart counter reset.

![Podclue shows exit 42, three restarts and the command to inspect previous logs](docs/terminal.svg)

## Compare a Pod before and after a fix

```console
$ kubectl podclue checkout --save before.snapshot.json
[PENDING]  default/checkout
Phase Pending  |  Ready false  |  Restarts 0

Evidence
  - PodScheduled=False Unschedulable No nodes match node affinity/selector.

Next steps
  - Compare nodeSelector and required node affinity with node labels.

Try
  kubectl -n default describe pod checkout

$ kubectl podclue checkout --since before.snapshot.json
[READY]  default/checkout
Phase Running  |  Ready true  |  Restarts 0

Changes
  - Pod UID changed. Different Pod; restart counts are not comparable.
  - Pending (ready=false) -> Running (ready=true)
```

## Try the terminal demo

After installing the plugin, run `sh demo.sh` from this repository on Linux or macOS.
The [demo](demo.sh) uses synthetic Pod data and a temporary kubectl stub.
It runs the installed plugin without accessing your cluster.

## Install

### Krew

With [Krew installed](https://krew.sigs.k8s.io/docs/user-guide/setup/install/),
add this repository as a custom index once, then install Podclue.
The index is maintained here, separately from Krew's default index.

```sh
kubectl krew index add sayan https://github.com/moitrasayan007/kubectl-podclue.git
kubectl krew install sayan/podclue
kubectl podclue --help
```

For an existing installation from the `sayan` index, run

```sh
kubectl krew update
kubectl krew upgrade podclue
kubectl podclue --version
```

The [plugin manifest](plugins/podclue.yaml) lists the release archives and
SHA-256 checksums for each supported platform.

### Prebuilt binaries

Download the [release archive and checksums](https://github.com/moitrasayan007/kubectl-podclue/releases/tag/v0.2.0)
for Linux or macOS (amd64 or arm64) or Windows (amd64).
Compare the archive's SHA-256 with its entry in `checksums.txt`, extract it,
and put the executable on PATH alongside kubectl. Run `kubectl podclue --help` to verify.

### Go

Requires Go 1.24+ and a configured kubectl. Install the executable into a directory on your PATH.

```sh
go install github.com/moitrasayan007/kubectl-podclue@latest
export PATH="$(go env GOPATH)/bin:$PATH"  # if using the default GOBIN
kubectl podclue --help
```

## Inspect a Pod

```sh
kubectl podclue api-0 -n shop --context staging
kubectl podclue api-0 -n shop --json
kubectl podclue api-0 -n shop --save before.snapshot.json
# After a change, use the same cluster, namespace and Pod name
kubectl podclue api-0 -n shop --since before.snapshot.json
```

Put flags together before or after the Pod name. The current kubectl context and namespace are the defaults. A successful inspection exits 0 even when the Pod is unhealthy. Use the JSON fields `Current`, `Evidence`, `Changes` and `Next` in scripts.

The terminal view shows a status badge and the total restart count across app and init containers. **Try** suggests commands you can review and run yourself. Podclue never executes them. Context names with shell metacharacters or spaces suppress command suggestions.

- `--color=auto` (default) uses color on interactive terminals. Redirected output, `TERM=dumb` and a nonempty `NO_COLOR` disable automatic color.
- Use `--color=always` or `--color=never` to override automatic detection. `--json` always emits plain JSON.
- Existing v0.1.0 snapshots still work with `--since`.

| Signal | What to look for |
| --- | --- |
| CrashLoopBackOff or repeated failed exits | Container exit reason and a previous-log command for the affected app or init container |
| OOMKilled | Reported termination reason and configured memory limit when present. Exit 137 alone does not establish an OOM kill. |
| Registry failures | The detailed pull error can survive a later generic ImagePullBackOff warning. |
| FailedMount | Guidance for ConfigMap names and keys, Secrets, PVC binding or CSI events |
| Pending | Scheduling conditions, mount failures and node selector mismatches |
| Karpenter | Warning events attributed to Karpenter on an unscheduled Pod |

## Scope and privacy

- Runs `kubectl get pod` and `kubectl get events` only. Requires `get` on Pods. If `list` on Events is denied, status diagnostics still work and a warning goes to stderr.
- Filters warning events by Pod UID. Events can expire or describe past conditions. Karpenter hints come from Pod events only, without reading NodePools or cloud APIs.
- Snapshots contain namespace, name, UID, phase, readiness and per-container restart counts. Files are created exclusively with mode 0600 on Unix. A snapshot cannot be compared across different Pod names or namespaces. Always select the same cluster.
- No log collection or telemetry. Review terminal and JSON output before sharing since Kubernetes event text can include private registry names or other operational details.

## Development

```sh
go vet ./...
go test -race -cover ./...
go build -o kubectl-podclue .
```

The tests use synthetic Kubernetes objects and a local kubectl stub. No cluster is required. Live kind checks on Kubernetes v1.37.0 covered scheduling, failed pulls, app and init container crashes, missing ConfigMaps and mounts, OOM detection, event permissions, recovery and same-name replacement. Karpenter events were tested with fixtures.

[MIT license](LICENSE)
