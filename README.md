# alwayson

A small Kubernetes controller that watches **events.k8s.io/v1** Events and logs them.

It connects with a local kubeconfig context to a remote cluster (the same way `kubectl` does). Configuration is flags-only; logs go through [zerolog](https://github.com/rs/zerolog).

The informer is registered only for `events.k8s.io/v1` Events — not for `core/v1` Events, and not for any other resource. The v1 Events API has been GA since Kubernetes 1.19 and is the non-deprecated Event type. `Event.Regarding` is the involved object; `Event.Note` is the message; `Event.Series.Count` is preferred over the deprecated compatibility count field.

## Requirements

- Go 1.27 or later (client-go v0.37 also requires at least Go 1.26)
- A kubeconfig with a context that can reach the target cluster, or an in-cluster ServiceAccount

## Build

```bash
make tidy
make build          # writes bin/alwayson
make test
make vet
```

## Usage

Watch Events in every namespace, using the current kubeconfig context:

```bash
make run
# or
./bin/alwayson --log-format=console --log-level=info
```

Point at a specific kubeconfig context (for example a remote GKE cluster):

```bash
./bin/alwayson --kubeconfig="$HOME/.kube/config" --context=gke_my-project_europe-west3-a_trial
```

Watch a single namespace, JSON logs, and a 10-minute resync:

```bash
./bin/alwayson --namespace=default --log-format=json --log-level=debug --resync=10m
```

Skip Normal event adds (info-level event lines) while still logging Warnings and controller startup/shutdown:

```bash
./bin/alwayson --skip-info --log-level=debug
```

Deduplicate repeated Events (on by default) over a 5-minute window, or disable it:

```bash
./bin/alwayson --skip-info --dedup-window=5m
./bin/alwayson --dedup=false
```

`--kubeconfig` defaults to `$KUBECONFIG` if set, otherwise `~/.kube/config`. If no kubeconfig file is found, alwayson falls back to in-cluster config. A `--kubeconfig` path you pass explicitly must exist.

SIGINT and SIGTERM stop the informer cleanly after the cache has synced.

## Flags

| Flag | Default | Description |
| --- | --- | --- |
| `--kubeconfig` | `$KUBECONFIG` or `~/.kube/config` | Path to a kubeconfig file |
| `--context` | current-context | Kubeconfig context to use |
| `--master` | (from context) | Optional API server URL override |
| `--namespace` | (all) | Namespace to watch; empty watches all |
| `--resync` | `0` (disabled) | Informer resync period |
| `--log-level` | `info` | `trace`, `debug`, `info`, `warn`, or `error` |
| `--log-format` | `console` | `json` or `console` |
| `--skip-info` | `false` | Skip events that would be logged at info (Normal adds). Warning events and lifecycle logs still print; Normal update/delete stay at debug and follow `--log-level` |
| `--dedup` | `true` | Collapse repeated Events that share type, reason, involved object, note, and reporting controller |
| `--dedup-window` | `5m` | Window for that collapse; a summary is logged when it expires |
| `--dedup-max-keys` | `10000` | Maximum tracked Event keys; idle keys older than twice the window are dropped |
| `--qps` | `50` | API server QPS |
| `--burst` | `100` | API server burst |

## Event log levels

- **Warning** events are logged at `warn`, for add, update, and delete.
- **Normal** events are logged at `info` on add, and at `debug` on update or delete (updates are usually just series/count bumps).
- `--skip-info` drops only those Normal add (info) event lines. It does not hide Warning events, controller startup/shutdown logs, or Normal update/delete lines (those still follow `--log-level`).

Each line includes `reason`, `type`, involved object `kind` / `namespace` / `name`, `note` (the Event message), and `count`.

## Deduplication

By default, repeated Events that share **type**, **reason**, **involved object** (kind/namespace/name), **note**, and **reporting controller** are collapsed over `--dedup-window` (default 5m). This covers both count/series bumps on the same Event object and distinct Event objects that describe the same thing (for example kubelet `ErrImagePull` / `Failed` lines).

- The first occurrence is logged immediately, as before.
- Later add/update notifications for that key inside the window are suppressed. The latest `count` and the number of suppressed notifications are kept.
- When the window expires (periodic sweep), or the key is seen again after it, one summary line is logged at the same level with `count` (latest), `repeats` (how many were held back), `first_seen`, and `last_seen`.
- Pending summaries are flushed on shutdown.
- `--skip-info` is applied first: skipped events are not tracked.
- Deletes are logged immediately; a pending summary for that key is flushed first.
- `--dedup-max-keys` (default 10000) bounds memory. Keys idle for more than twice the window are dropped, and if the cap is hit the least recently updated keys are evicted (flushing a summary when they had repeats).

Disable with `--dedup=false`.

## Layout

```
cmd/alwayson/          entrypoint, flags, signal handling
internal/config/       flag definitions
internal/kube/         kubeconfig + client construction
internal/logger/       zerolog setup
internal/controller/   SharedInformerFactory + Event handlers
```

## Docker

```bash
docker build -t alwayson .
docker run --rm -v "$HOME/.kube/config":/kube/config:ro alwayson \
  --kubeconfig=/kube/config --context=my-context --log-format=json
```

In-cluster, omit `--kubeconfig` and give the controller a Role that can `get`, `list`, and `watch` `events` in `events.k8s.io`.
