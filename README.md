# alwayson

A small Kubernetes agent that watches **events.k8s.io/v1** Events, logs them, and (when connected to x-ray over MCP) turns Warning events into remembered notes and issues.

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
| `--gemini` | `false` | Construct a Gemini client at startup. Required for the EventAnalyzer decision loop |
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
| `--xray-server` | `xray` | Name of the `--mcp-server` that exposes x-ray tools. Must match a `--mcp-server` name for the ingest pipeline to run |
| `--xray-map` | (empty) | x-ray graph map passed as `search_graph.map` (and `search_graph_docs.map`) when set, e.g. `trial-triage-services`. Empty omits `map`. `get_graph_node` is not given `map`; the `qn` already starts with the map name. Use this for service details (blast radius, links) |
| `--xray-memory-map` | `session` | x-ray map used to look up saved history before `remember` (`search_graph.map`). `recall` does not send `map` (it always reads session). Service searches still use `--xray-map` |
| `--workspace` | (kube context) | Workspace name stamped on remembered events and issues, and sent to the decision model. Not an x-ray search filter |
| `--threshold-warning` | `0.2` | Blast-radius lower bound for a warning issue (`0.2` inclusive, up to the critical threshold) |
| `--threshold-critical` | `0.5` | Blast-radius lower bound for a critical issue (`0.5` inclusive) |
| `--decisions-severity` | `true` | Run `gemini-decision-1` on new issues (`decisions.severity`). If off, Gemini is disabled, the call fails, or it exceeds `--decision-timeout`, the starting severity stays |
| `--decision-timeout` | `20s` | Timeout for a decision-model call |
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

## Event pipeline

When a `--mcp-server` is configured whose name matches `--xray-server` (default `xray`) and that server actually connects, the agent starts the EventAnalyzer pipeline. Without x-ray, behaviour is unchanged: Events are only logged. Startup always prints an `event pipeline` line with the resolved flags (`pipeline`, `xrayConfigured`, `xrayConnected`, `xrayServer`, `xrayMap`, `xrayMemoryMap`, `workspace`, `decisions.severity`, thresholds).

The pipeline runs **asynchronously** on a bounded queue and never blocks the informer.

### Ingest

On each **new Warning event** (the first occurrence of a dedup key) and on each **dedup summary**, not on suppressed repeats or deletes:

1. Derive a service name from the involved object (`ServiceResolver`; the default is name heuristics: strip a Pod's ReplicaSet+pod hash, a StatefulSet ordinal, a Job suffix, plus the involved namespace). Labels via a cheap GET are left for a later resolver.
2. `search_graph` for that service, with `kind` `service`. If `--xray-map` is set (for example `trial-triage-services`), the call also sends `map` and hits whose `qn` does not start with `<map>//` are ignored. The resolved name is matched against `title` first (exact, case-insensitive), then the `qn` suffix after the last `::` (so `trial-triage-services//trial-triage-services.catalog.json::postgres` matches `postgres`). `get_graph_node` is then called with that `qn` only (no `map`). **blast_radius**, **dependents**, **tier**, **team**, **domain**, and graph **severity** come primarily from `get_graph_node` `attrs` (string or numeric values; for example `blast_radius: "0.156"`). If the node call fails, or the attrs lack `blast_radius`, the agent falls back to `key:value` tokens in the search `preview` (as in `frontend blast_radius:0.156 severity:info tier:1 dependents:5 team:edge domain:edge Service …`). The description is the node `content` when present, otherwise the preview text after those tokens. If blast is still unknown, the agent warns once per service, treats it as 0, and only remembers the event. `get_graph_impact` is used only for edges (upstream = `called_by`, downstream = `calls`), never for blast.
3. **Service not found** → noise, drop (debug log). An x-ray error is a warning, not a noise drop.
4. **Found and blast &lt; `--threshold-warning`** (default 0.2) → `remember` the event only.
5. **Blast ≥ warning** → `remember` the event **and** open an issue. Starting severity is `warning` for `[0.2, 0.5)` and `critical` for `≥ 0.5` (the `--threshold-critical` default).

Issues are keyed by **service + reason + involved object**. A later event with the same key is appended to the open issue; it is not a new issue and does not re-enter the decision loop. The in-memory store is also persisted to x-ray with `remember` (`type=issue` / `type=event` / `type=announcement` in `attrs`) so other agents can see it.

Before each `remember`, the agent looks up existing notes in `--xray-memory-map` (default `session`) with `search_graph` (`kind=Memory`, `attr` `issue_id=<id>` or `event_name=<name>`). Hits are then filtered client-side for an exact `issue_id`/`event_name` plus `workspace` and `type`, in case an ID is reused.

A note is considered **unchanged** when this canonical subset matches the last save: `severity`, `starting_severity`, `count`, `message`, `status`, `reason`, `model`, `change`, and `verdict`. Timestamps (`last_seen`, `first_seen`, `at`), graph metadata (`team`, `domain`, `tier`, `dependents`), and the surrounding note prose are ignored for this comparison (search previews are often truncated or prefixed with tokens; the content lives in `message`). The same issue with the same severity and message is therefore not saved again later. An in-process fingerprint cache skips even the lookup when the agent just wrote the same key.

- Unchanged: do not save; log debug `memory unchanged`.
- Changed: `remember` the new note first; only after that succeeds, `forget` each older matching note by `qn` (including duplicates). A failed `forget` is a warning and does not fail the save.
- If the lookup itself fails, the agent still saves (a duplicate is better than lost data) and logs a warning.

`update_code_graph` is never called. `forget` is used only on this replacement path.

Remembered attrs always include `type` (`issue` / `event` / `announcement`), `about=<service>`, `workspace`, and `issue_id` or `event_name`, plus the canonical change fields above when they are known.

### Decision loop (EventAnalyzer)

New issues only go to `gemini-decision-1` via `internal/gemini.Decide`, when `--decisions-severity` (default on) and `--gemini` are set:

- The model scores `info`, `warning`, or `critical` from impact on users and the business.
- It is **not** given the starting severity, the blast radius, or the graph severity (all would encode the graph's starting score). It sees the change (events), the service's place in the graph (description, upstream/downstream edges, tier, dependents, team, and domain), current state, recent errors and issue history (store + `recall`, with this issue's own notes filtered out), known patterns (`list_skills` / occasional `get_skill`, plus `search_graph_docs`), and announcements from the last day (`recall`).
- The verdict is **clamped** to at most one step from the starting severity (`info` + model `critical` becomes `warning`).
- If decisions are off, Gemini is disabled, the call fails, or it exceeds `--decision-timeout` (default 20s), the starting severity stays.
- A severity change is recorded on the issue and remembered to x-ray.
- **Critical** issues are announced immediately (error log with `announce=true`, plus an announcement note in x-ray). Other issues go to a reflection queue (a stub that holds and logs them; the main-LLM reflection loop comes later).

```bash
./bin/alwayson \
  --mcp-server=xray=http://127.0.0.1:8084/mcp \
  --xray-map=trial-triage-services \
  --gemini \
  --workspace=panda
```

`--xray-server` must match the `--mcp-server` name if you used something other than `xray`.

### Logging

Every x-ray MCP call is logged at debug (`component=xray`) with `tool`, `server`, key args (`query`, `qn`, `title`, `name`, `map` when set, `kind`, `attr`, seed count), `latency_ms`, `hits`, and `result_bytes`. `search_graph` and `get_graph_node` also log parsed `blast_radius`, `tier`, and `dependents` when they are known. An unchanged history note logs debug `memory unchanged`. Replacing a note logs info with the forgotten `old_qn` values. Failures use warn and include the error. Secrets and full remember `text` are never logged.

Every decision is logged at info (`component=decision`) with `issue.id`, `service`, `starting_severity`, `verdict`, `probability`, `severity` (after clamp), `changed`, `fallback` (when decisions are off, the call fails or times out, or the queue is full), `latency_ms`, and `model`. The line is warn when severity is raised or the issue is critical (announced). The decision prompt is only logged at trace, truncated.

## Layout

```
cmd/alwayson/          entrypoint, flags, signal handling
internal/config/       flag definitions
internal/kube/         kubeconfig + client construction
internal/logger/       zerolog setup
internal/controller/   SharedInformerFactory + Event handlers
internal/analyzer/     EventAnalyzer ingest + decision loop
internal/issue/        in-memory issue store and severity clamp
internal/xray/         x-ray MCP tool client (search, remember, recall)
internal/gemini/       optional Gemini client (decision model)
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

Optional. Enable with `--gemini`. This constructs a client from [google.golang.org/genai](https://pkg.go.dev/google.golang.org/genai). When the x-ray pipeline is also on, the EventAnalyzer decision loop calls `Decide` on `gemini-decision-1` for new issues.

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

alwayson can both **call** MCP servers and **serve** one of its own. It uses the official Go SDK [`github.com/modelcontextprotocol/go-sdk`](https://pkg.go.dev/github.com/modelcontextprotocol/go-sdk). Configure the x-ray server with `--mcp-server=xray=...` (or another name plus `--xray-server`) to turn on the Event pipeline described above.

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

Tool argument names for x-ray were taken from [`triageagent-dev/x-ray`](https://github.com/triageagent-dev/x-ray) (`search_graph.query` / `map` / `kind` / `order` / `limit`, `get_graph_node.qn`, `get_graph_impact.seeds`, `remember.text/title/attrs/ttl`, `recall.query/limit`, …). At startup the client also reads each tool's `inputSchema` from `ListTools` and drops unknown keys. Parsing of replies is tolerant of extra fields and wrappers. Service catalog metadata is read first from `get_graph_node` `attrs` (`blast_radius`, `dependents`, `tier`, `team`, `domain`, `severity`), and from `search_graph` preview `key:value` tokens only when the node call fails or those attrs lack `blast_radius`. Dedicated search-hit fields (`blast` / `blast_radius` and the same under hit `attrs`) are also accepted as a preview-level fallback. The agent never estimates blast from `get_graph_impact` counts.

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
