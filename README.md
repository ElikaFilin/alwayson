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
| `--skip-info` | `true` | Skip events that would be logged at info (Normal adds). Warning events and lifecycle logs still print; Normal update/delete stay at debug and follow `--log-level` |
| `--dedup` | `true` | Collapse repeated Events that share type, reason, involved object, note, and reporting controller |
| `--dedup-window` | `5m` | Window for that collapse; a summary is logged when it expires |
| `--dedup-max-keys` | `10000` | Maximum tracked Event keys; idle keys older than twice the window are dropped |
| `--gemini` | `false` | Construct a Gemini client at startup (event handling is unchanged until an analyzer is wired) |
| `--gemini-auth` | `auto` | `auto` (GEMINI_API_KEY if set, otherwise ADC), `apikey`, or `adc` |
| `--gemini-project` | (ADC) | Vertex project; falls back to `$GOOGLE_CLOUD_PROJECT`, then the current gcloud project |
| `--gemini-location` | `global` | Vertex location for ADC; use `us-central1` if a model needs a regional endpoint |
| `--gemini-decision-model` | `gemini-decision-1` | Model for Decide |
| `--gemini-fast-model` | `gemini-3.5-flash-lite` | Model for Summarize/Classify |
| `--gemini-live-model` | `gemini-3.8-live` | Model for Live sessions |
| `--gemini-timeout` | `30s` | Timeout per Gemini request |
| `--mcp-server` | (none) | Repeatable upstream MCP server: `name=url` (Streamable HTTP) or `name=cmd:command args` (stdio). An HTTP URL with an empty path gets `/mcp` appended |
| `--mcp-header` | (none) | Repeatable HTTP header for an upstream server: `name:Key=Value`. A bearer token can also come from `MCP_<NAME>_TOKEN` |
| `--mcp-listen` | (disabled) | Listen address for alwayson's MCP server (Streamable HTTP at `/mcp`), e.g. `:8090` |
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
internal/gemini/       optional Gemini client
internal/mcp/client/   upstream MCP client manager
internal/mcp/server/   alwayson MCP server (get_version)
internal/version/      build version, set via -ldflags
```

## Docker

```bash
docker build -t alwayson .
docker run --rm -v "$HOME/.kube/config":/kube/config:ro alwayson \
  --kubeconfig=/kube/config --context=my-context --log-format=json
```

In-cluster, omit `--kubeconfig` and give the controller a Role that can `get`, `list`, and `watch` `events` in `events.k8s.io`.

## Gemini

Optional. Enable with `--gemini`. This constructs a client from [google.golang.org/genai](https://pkg.go.dev/google.golang.org/genai) and stores it on the controller; Event handlers do not call it yet.

There are exactly two auth options, selected by `--gemini-auth` (default `auto`):

- **apikey** — Gemini Developer API, credentials from `GEMINI_API_KEY` only.
- **adc** — Vertex AI, using Application Default Credentials from the current account (`gcloud auth application-default login`). Project comes from `--gemini-project`, then `$GOOGLE_CLOUD_PROJECT`, then `gcloud config get-value project`. Location comes from `--gemini-location` (default `global`; some models may need `us-central1`).

`auto` uses the API key if `GEMINI_API_KEY` is set, otherwise ADC. Startup logs the chosen auth mode, never the key.

The client is always created with API version `v1beta`, because the Live API and the Decisions API are served only on v1beta in the Developer API.

Default model IDs (all valid, not substituted):

| Flag | Default | Role |
| --- | --- | --- |
| `--gemini-decision-model` | `gemini-decision-1` | Decisions API: calibrated yes/no, choice, and score answers over shared input. Available on the Gemini Developer API (`v1beta`) only, not Vertex AI. `Decide` also offers GenerateContent with JSON structured output on this model ID. |
| `--gemini-fast-model` | `gemini-3.5-flash-lite` | Cheap, high-throughput `GenerateContent` for Summarize/Classify. |
| `--gemini-live-model` | `gemini-3.8-live` | Default Live API model for low-latency bidirectional sessions (`client.Live.Connect`). Closest sibling: `gemini-3.8-live-extended-thinking`. |

```bash
export GEMINI_API_KEY=...   # never commit this
./bin/alwayson --gemini --gemini-auth=apikey

# or, current gcloud account via ADC / Vertex
gcloud auth application-default login
./bin/alwayson --gemini --gemini-auth=adc --gemini-project=my-project
```

## MCP

alwayson can both **call** MCP servers and **serve** one of its own. It uses the official Go SDK [`github.com/modelcontextprotocol/go-sdk`](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk). Neither path is wired into Event handling yet: the client manager is stored on the controller, same as the Gemini client.

### Call MCP servers

`--mcp-server` is repeatable. Streamable HTTP is the usual transport; stdio is also supported:

```bash
./bin/alwayson \
  --mcp-server=local=http://127.0.0.1:8090/mcp \
  --mcp-server=github=https://api.githubcopilot.com/mcp/ \
  --mcp-header=github:Authorization=Bearer "$GITHUB_PAT" \
  --mcp-server=time=cmd:uvx mcp-server-time
```

A URL whose path is empty or `/` gets `/mcp` appended, so `--mcp-server=local=http://127.0.0.1:8090` is the same as `...:8090/mcp`.

Instead of `--mcp-header`, a bearer token can come from the environment: `MCP_<NAME>_TOKEN`, with the server name uppercased and non-alphanumeric characters turned into `_`. For `--mcp-server=github=...`, that is `MCP_GITHUB_TOKEN`. An explicit `Authorization` header wins over the env var.

On startup, alwayson connects, initializes, and lists tools on each server. It logs the remote server name, version, and tool names at info. A failed connection is logged at warn and does not stop the controller. Sessions are closed on shutdown.

### Provide an MCP server

`--mcp-listen` (empty by default, meaning off) serves Streamable HTTP at `/mcp` with a single tool, `get_version`. The tool returns build metadata (`version`, `commit`, `buildDate`, `goVersion`) plus the kube context and API server URL when they are known. `make build` injects version, commit, and build date via `-ldflags`; a plain `go build` leaves them as `dev` / `unknown`.

The HTTP server shuts down when the controller context is cancelled (SIGINT/SIGTERM).

```bash
# still needs a kubeconfig to start the controller
./bin/alwayson --mcp-listen=:8090 --skip-info
```

Inspect it with the MCP inspector, or a JSON-RPC initialize POST (the server is stateless, so a bare `tools/call` also works after initialize):

```bash
npx @modelcontextprotocol/inspector http://127.0.0.1:8090/mcp

curl -sS -X POST http://127.0.0.1:8090/mcp \
  -H 'Content-Type: application/json' \
  -H 'Accept: application/json, text/event-stream' \
  -d '{"jsonrpc":"2.0","id":1,"method":"initialize","params":{"protocolVersion":"2025-11-25","capabilities":{},"clientInfo":{"name":"curl","version":"0"}}}'
```
