# Foundations

The packages every other package stands on: the event envelope, the Redis
adapters, logging, and the composition root that wires it all together.

## `internal/event`

The message ([`envelope.go`](../../internal/event/envelope.go)), the port
workers use ([`stream.go`](../../internal/event/stream.go)) and the loop that
reads it ([`subscription.go`](../../internal/event/subscription.go)). It imports nothing
internal.

| Symbol | What it is |
| --- | --- |
| `Envelope` | The message every stream carries. See [Data flow](data-flow.md#the-envelope). |
| `Type` and `KnownTypes()` | The complete event vocabulary. |
| `New(id, type, occurredAt, payload)` | Marshals a payload into a version-one envelope and validates it. |
| `Envelope.Trace(parent)` | Sets causation to the parent and copies the correlation ID down the chain. Call it whenever one message causes another. |
| `Stream` | The port workers use: `EnsureGroup`, `Publish`, `ReadNew`, `ClaimStale`, `Ack`. |
| `Delivery` | One stream entry: the Redis entry ID plus the envelope. |
| `Subscription` | The loop a worker reads its stream with: stale work first, then new, at the `Pace` its config embeds. |
| `Subscription.FollowByFlight` | The same loop with different flights handled side by side ([`by_flight.go`](../../internal/event/by_flight.go)). |
| `FlowSource`, `FlowRecord` | Read-only access to the diagnostic journal for the dashboard. |
| `SchemaAhead`, `UnsupportedSchema` | How a worker refuses a version it does not know, with a reason an operator can act on. |

Schema rule, stated in the file and tested in `schema_test.go`: a change that
adds a field keeps `SchemaVersionV1`, because decoders ignore unknown fields
and a fleet is upgraded one console at a time. A change that removes or
repurposes a field is a new stream, never a version bump.

### The worker loop

A worker reads its stream through `event.Subscription`: stale work first, then
new, until its context ends, at the `event.Pace` its config embeds. The loop is
written once; what a worker does with an entry, and when it acknowledges, stays
the worker's. The controller runtime and the gateway's egress pump keep loops of
their own — one dispatches into per-flight lanes, the other writes to a socket
and must not stop for a failed read.

`Follow` handles one entry after another. `FollowByFlight` handles a bounded
number of flights at once, for a stream with an entry per aircraft every couple
of seconds. A handler is given everything waiting for one flight, in order, and
is never called twice at once for the same flight. What one console has read and
not finished is bounded too, and stopping waits for every call to return.

`event.Late` is how a worker says it is behind: it counts what waited more than
five seconds on its stream, or was passed over, and logs the count and the
oldest at most every ten seconds. Streams keep a bounded number of entries, so
one far enough behind loses some: with `Subscription.Log` set, `Follow` logs an
error when the stream dropped entries its group had not read.

## `internal/redis`

The only package that talks to Redis. It holds one file per store, and each
store implements an interface declared by the package that uses it. Nothing
outside this package and `cmd/console` sees a raw client.

### Connection and namespacing

- [`client.go`](../../internal/redis/client.go) — `Open(ctx, Config{Addr, Prefix})`
  connects and pings. `Client.Key(parts...)` builds `prefix:part:part`, so
  several deployments or tests can share one server.
  An address that is a path, or starts `unix://`, is a Unix socket; anything
  else is `host:port`. The consoles `make dev` runs reach Redis over a socket on
  a volume the two share (`docker-compose.yml`), because Redis has one thread and
  spent much of it delivering packets across Docker's bridge. Measured on one
  machine: a round trip cost that thread about 12 µs over the bridge and 5.5 µs
  over the socket, and with 296 AI aircraft at six fields and two consoles it was
  43% busy over the bridge and 36% over the socket, for the same commands.
  Redis's I/O threads did not help: the main thread stayed at 44% with four.
- [`memory.go`](../../internal/redis/memory.go) — with an empty address, `Open`
  starts a miniredis server inside the process and connects to it. The same
  store code runs against it. Nothing survives a restart and no second console
  can share it; the console logs a warning at startup when it runs this way.

### Streams

[`streams.go`](../../internal/redis/streams.go) implements `event.Stream` on
Redis Streams (`XADD`, `XREADGROUP`, `XAUTOCLAIM`/`XCLAIM`, `XACK`).

- `EnsureGroup` creates the group at the start of the stream, so work produced
  while no console was running is not skipped.
- `Publish` appends the envelope, at the cap `StreamCap` gives that stream by
  what its entries weigh, and then appends a best-effort copy to the
  `event-flow` journal (cap 20,000). A journal failure never fails the publish.
- `Hold` renews a consumer's claim on entries it is still working on. The
  controller runtime uses it so a slow model call is not mistaken for a dead
  console.
- `Tail` reads the newest entries without a consumer group. The dashboard and
  `/v1/dead-letters` use it.
- `Stats` reports length, pending count and lag per stream and group for
  `/metrics`.
- `TraceFlow`, `RecentFlow`, `ReadFlow` read the journal.
- `ExpireStream` ages out a per-flight egress stream nobody will read again.

### Stores

Each store is in the file named for it: `runway_decision.go` holds
`RunwayDecisionStore`. The package comment in
[`doc.go`](../../internal/redis/doc.go) is the index of them by subject, and it
is the one list to keep current. The ones to read first:

| File | Store | Holds |
| --- | --- | --- |
| [`controller_state.go`](../../internal/redis/controller_state.go) | `ControllerStateStore` | A controller's private state per flight, role and position, with its version, processed input IDs and committed outcomes. One Lua script does deduplication and compare-and-set together. |
| [`custody.go`](../../internal/redis/custody.go) | `CustodyStore` | Which roles and positions have worked a flight, the last handoff, and which role awaits a readback. |
| [`controller_timer.go`](../../internal/redis/controller_timer.go) | `ControllerTimerStore` | The deadlines controllers set, until one fires them. |
| [`ownership.go`](../../internal/redis/ownership.go) | `OwnershipStore` | The lease naming which console holds a flight's socket, with a TTL and an epoch. |
| [`runway.go`](../../internal/redis/runway.go) | `RunwayStore` | The runways given away. Levels, transponder codes, surface zones and stands follow the same shape: a lease, so a dead console does not keep one. |

The flight record holds no connectedness: that is read from the lease. It does
not expire while a gateway holds the flight's socket, because a paused simulator
sends no telemetry and says what it can do only when it connects. Once the
socket closes it lasts another 30 minutes.

When you need new shared state, declare the interface in the package that
needs it, implement it here, and pass the store in from `cmd/console`.

### What each stream keeps

**A stream's cap is set by what its entries weigh, not by a count everyone
shares.** `redis.StreamCap` keeps 50 weather files (481 KB each), 3,000 inputs
per controller for the console's own aircraft and 2,000 for real pilots (up to
17 KB at a busy field, because a world change carries the traffic picture), 500
egress frames for an aircraft the console flies, and 20,000 of everything else.
`TestStreamCapsFitTheMemoryBudget` holds every stream at its cap under 1 GB,
from sizes measured on the live Redis. The `event-flow` journal keeps an
envelope over 64 KB by its identity and size only. The old cap was 100,000
entries for every stream: on 17 November 2026 it filled the 4 GB Redis with 1.3
GB of weather and 1.9 GB of controller inputs, and the live console's every
write was refused. On 27 November a load run at Toronto filled the 1 GB test
Redis the same way, with controller inputs of 16 KB each (#1124).

## `test/redistest`

[`redistest.go`](../../test/redistest/redistest.go) supports tests that
need real Redis semantics (consumer groups, Lua, expiry).

- `Addr()` returns `REDIS_ADDR` or `127.0.0.1:6380`, the tests' own Redis
  (`make redis-test`), never the console's on 6379.
- `Prefix(t)` returns a unique key prefix and deletes every key under it when
  the test ends. Tests never flush the database, so they can run in parallel
  and against a Redis that is also serving a console.

## `internal/logging`

- [`logging.go`](../../internal/logging/logging.go) — `Open` returns a `Sink`
  whose `*slog.Logger` writes INFO and above to stdout in readable form and
  DEBUG and above as JSONL to a file.
- [`rotate.go`](../../internal/logging/rotate.go) — `RotatingWriter` rotates
  that file by size and keeps a bounded number of backups.

Components receive a `*slog.Logger` and know nothing about files. The file is
where local decisions are explained: prompts, raw model replies, and the
reason a worker declined something. The event journal traces shared flow; it
does not replace the file.

Every console process logs INFO-and-above to stdout and DEBUG-and-above as JSONL
to its bounded rotating local file. The Redis event journal and dashboard do not
replace the file: the journal traces shared flow, while the file explains local
worker decisions and failures. Colocated instances use distinct file paths.

## `cmd/console`

The only service and the only place adapters meet the components that use
them. The components a turn crosses — surveillance, routing, activation,
transmission, conversation and one runtime worker per role — are started by
`internal/pipeline`, which the replay of a recorded flight starts too; what
remains here is what only a live console has. Files are split by purpose:

| File | Responsibility |
| --- | --- |
| `main.go` | `main`, the `console` struct, and `run`, which composes everything in the order a pilot's words travel. |
| `config.go` | The settings: a flag, then its `ZOAL_ATC_*` environment variable, then the configuration file, then a default. |
| `config_file.go` | Finds and reads that file, `config.yaml`. |
| `dataset.go` | Builds the navdata dataset if this cycle is new, opens the active one, and creates the `routing.Directory` over it. |
| `controllers.go` | Builds the `roles.Dependencies` the seven role modules are handed, each port over a dataset, the directory or a store. |
| `language_model.go` | `languageModel` connects to the model's provider, and `startModelWarmer` keeps it loaded while a real pilot is connected. |
| `flights.go` | `flights` — the flight projection and the ownership store. |
| `gateway.go` | `startGateway`: the aircraft leg, its sockets and streams. |
| `transcription.go` | `startTranscriptionContext`: keeps every cockpit supplied with the prompt its transcript is heard with. |
| `weather.go` | `startWeatherService`: fetches METAR from the simulator's own manifest. |
| `recording.go` | `startRecording`: every flight session on disk as it is flown. |
| `panel.go` | `startPanelService`: the in-sim panel's answers. |
| `dashboard.go` | `serveDashboard`: the board's read model over the stores and the runtime host. |
| `operator.go` | Builds the `web.Router` from the dashboard, the operator model and the gateway, and runs the HTTP listener on `web.New`. |
| `supervise.go` | `supervisor.run` restarts a failed worker with backoff from 1 s to 30 s. Only a listener failure stops the process. `/healthz` reports failing components. |
| `fleet.go` | Starts `internal/fleet`, the aircraft this console flies itself, and hands its operator door to the web surface. |
| `areas.go`, `chart.go`, `tuned.go`, `places.go` | Small adapters from the dataset and directory to the dashboard's and transmission's ports. |
| `announce.go` | The startup banner and the component list. |

### Startup order

`run` in [`main.go`](../../cmd/console/main.go):

1. Open logging and Redis.
2. `openDataset` — build or reuse the navdata dataset, open it, create the
   station directory.
3. `languageModel` — connect to the model's provider. Startup fails if the
   model is not available.
4. `flights` — the read side of the flight picture, and the ownership store.
5. `startGateway` — the aircraft leg.
6. `startTranscriptionContext`, `startModelWarmer`, `startWeatherService`,
   `startRecording`, `startPanelService` — the live console's own services.
7. `pipeline.Start` — surveillance, weather ingestion, routing, activation,
   transmission, conversation and one runtime worker per role, over the ports
   `controllers.go` built.
8. `serveDashboard` and `serveOperator`; listen.

### The ports table

`controllerDependencies` in
[`controllers.go`](../../cmd/console/controllers.go) is the best single place
to see what facts a controller can be given and which adapter supplies each.
`roles.Modules` turns those dependencies into the seven modules. When a role
needs a new fact, this is where it is wired.

### Configuration worth knowing

A setting is the first of these that gives it: the flag, the environment
variable, the configuration file, the default in `config.go`. The file is the
one named by `-config` (`ZOAL_ATC_CONFIG`), or a `config.yaml` in the working
directory or beside the program. Its keys are the variables' names without
`ZOAL_ATC_`, in lower case, so `-token` is `plugin_token`.

A blank variable gives nothing, because compose passes every variable. A blank
value in the file is a choice, so `timetable: ""` flies no traffic. Paths in
the file start at the file, or at home with `~/`. A key the console does not
know, or a value it cannot read, stops it.

[`deploy/standalone/config.yaml`](../../deploy/standalone/config.yaml) is the
file a person is given by `make standalone`. A new setting goes in it too, and
`TestTheStandaloneSettings` holds the ones it shows switched off to their
defaults.

| Flag | Meaning |
| --- | --- |
| `-addr` | Listen address for aircraft and the operator UI. Default `:8765`. |
| `-redis` | Shared Redis address. Empty runs Redis in process. |
| `-prefix` | Redis key prefix. Default `atc`. |
| `-xplane` | X-Plane installation the dataset is built from. Required. |
| `-scenery` | Global scenery the ground's height is read from. Empty is the one in `-xplane`; with none, radar positions use navdata's grid minimum. |
| `-terrain-cache` | Where the heights read from it are kept. |
| `-llm-provider` | `ollama` (default), or the `codex` or `copilot` CLI logged in on this machine ([controllers](controllers.md#codex-and-copilot)). |
| `-llm-url`, `-llm-model` | Ollama endpoint, and the model. A CLI needs neither. |
| `-llm-judge-timeout` | Bound on an intent judgement, readback check or sector reading. Default 55 s. |
| `-llm-timeout` | Bound on model warm-up and on the one reasoning call (the answer task). |
| `-llm-concurrency` | Model calls allowed at once. Default 2. |
| `-instance` | Unique consumer name for this console. Defaults to host and PID. |
| `-token` | Bearer token required on the aircraft WebSocket upgrade. |
| `-dashboard-token` | Credential for the dashboard and operator endpoints. |
| `-recordings`, `-recordings-keep` | Flight recording directory and how many sessions to keep. |
| `-log-file`, `-log-max-mb`, `-log-backups` | The rotating log. `{instance}` in the path is replaced. |
| `-flight-plans` | Whether to fetch plans from SimBrief. |

The defaults for `-xplane` and `-llm-url` in `config.go` are one developer's
machine; set your own.

### One binary, every component

`cmd/console` is the only service and composition root. Every process hosts
every component — navdata, gateway, flights, surveillance, weather, routing,
controllers, activation, transmission, conversation, panel, recording and
dashboard — and scaling out is running more of them against one Redis. Scaling
in is stopping one: what it was deciding is handed back to the group as it
stops, and every console prunes the consumer names of consoles that have gone
(nothing pending, no read for an hour) so the groups list the consoles running
rather than every one that ever ran. The part a pilot's turn crosses, from
flight projection to the conversation record, is started by `internal/pipeline`,
which the replay of a recorded flight starts too, on its own clock;
`cmd/console` adds what only a live console has. `-xplane` names the X-Plane
installation the navdata dataset is built from. `-llm-provider`, `-llm-url`,
`-llm-model`, `-llm-timeout`, `-llm-judge-timeout` and `-llm-concurrency`
configure controller judgement; the judge timeout (55s) bounds every call a
pilot is waiting on, so one hung request costs a "say again" rather than
freezing a position, and only the reasoning answer gets the long one.

Redis owns recoverable shared state and durable inter-component work. A live
WebSocket and the turns open on it between push-to-talk and transcript are
unavoidable process-local I/O. The gateway holding a socket is the only process that may write to that
connection; all outbound work must still cross a Redis delivery boundary.

### A console with no Docker and no Redis

`make standalone` zips a console a person runs on their own Mac, Windows or
Linux computer with no Docker and no Redis, asking their Codex
(`deploy/standalone`), one zip for all three. It is configured by a
`config.yaml`, which any console reads: a flag wins over the environment, the
environment over the file, and the file over the default in `config.go`. The
developer's defaults stay in Go; what another person's machine needs goes in
that file. Its Redis is miniredis in the same process, so a Redis command or
argument new to this console is tested against both (`Addr: ""`): on 12
December every ordering check failed there over one range syntax.
