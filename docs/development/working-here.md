# Working in the repository

Practical notes: how to build, run and test, and where a given change belongs.
[`../../CLAUDE.md`](../../CLAUDE.md) holds the working rules, and a package with
rules of its own has a `CLAUDE.md` beside its code.

## Prerequisites

| Need | For |
| --- | --- |
| Go (version in `go.mod`) | Everything. |
| Docker | `make redis`, `make dev`. |
| Redis on `127.0.0.1:6380` | The test suite, apart from the console's Redis on 6379. `make redis-test` starts it, and `make test`, `make race` and `make gate` start it for you. |
| An X-Plane 12 installation | Running a console; `make test-xplane`. |
| Ollama with the configured model, or the `codex` or `copilot` CLI logged in | Running a console; `make test-model`; `make replay`. |
| The plugin repository at `~/git/zoal-atc` | `make test-plugin` only. |
| Node | Rebuilding the dashboard bundle only. |

## Commands

| Command | What it does |
| --- | --- |
| `make redis` | Start Redis through Docker Compose. |
| `make build` | Build `bin/console`. |
| `make test` | Run all tests. Needs Redis. |
| `make gate` | `gofmt` check, `go vet`, and all tests under the race detector. This must pass before a change is called done. |
| `make standalone` | Zip a console for Mac, Windows and Linux without Docker or Redis into `dist/`: the programs and a start file for each, `config.yaml`, the flight schedule, and the guide as Markdown and PDF (`deploy/standalone`). Needs Node and Google Chrome for the PDF. |
| `make run` | One console, every component, in one process. |
| `make run-pair` | Two consoles on ports 8801 and 8802 sharing one Redis. |
| `make dev` | Redis, two consoles and an HAProxy load balancer on `localhost:8765` through Docker Compose. Use this with an aircraft connected. |
| `make test-plugin` | Check `wire.Encode` output against the plugin's own JSON parser. Run after touching `internal/wire`. |
| `make test-xplane` | Check navdata against a real installation. |
| `make test-model` | Run each corpus through the real model. Takes minutes; not part of the gate. |
| `make test-load` | A bank of aircraft on one frequency, timing each answer. |
| `make replay FLIGHT=<dir>` | Replay a recorded flight through a whole console. |
| `make dashboard` | Rebuild the embedded dashboard assets. |
| `make fmt` | Format. |

Overridable Makefile variables include `XPLANE`, `LLM_PROVIDER`, `LLM_URL`,
`LLM_MODEL`, `REDIS`, `PREFIX`, `RECORDINGS` and `DASHBOARD_TOKEN`. The defaults for
`LLM_URL` and `XPLANE` suit one developer's machine.
[makefile.md](makefile.md) is the full reference: every target, every
variable, and the workflows they fit into.

Do not bind anything else to port 8765 on a machine that serves the tunnel to
a live console.

`make dev` is the target to use with an aircraft connected. Either way the
aircraft must transcribe: a plugin without its model installed sends audio,
which this console refuses with a reason in `/v1/dead-letters` and a warning in
the log, rather than looking healthy and answering nothing.

## Tests

### Layers

| Layer | Where | What it proves |
| --- | --- | --- |
| Pure unit tests | every package | Parsers, surveillance, encoding, phraseology. |
| Scenario tests | `internal/atc/<role>` using `test/scenario` | Controller policy, through the production `Runner`, with a stubbed model judgement and an in-memory state store. |
| Real-Redis tests | `internal/redis`, the worker packages | Compare-and-set, consumer groups, acknowledgement, reclaim and outbox recovery. These are the behaviour under test, so they are not mocked. |
| End-to-end tests | `internal/gateway`, `internal/transmission` and others | A client reproducing the shipped handshake keys up and hears a reply, every hop crossing a consumer group. |
| Architecture test | `internal/atc/contract/architecture_test.go` | Role packages import only the allowed packages. |

### Build tags

Tests that need something outside the repository are behind tags and are not
part of `make gate`:

| Tag | Target | Needs |
| --- | --- | --- |
| `plugin` | `make test-plugin` | The plugin source and a C++ compiler. |
| `xplane` | `make test-xplane` | An X-Plane installation. |
| `model` | `make test-model` | The configured model. |
| `load` | `make test-load` | Redis. |
| `flight` | `make replay` | A recording, Redis, X-Plane data and the model. |
| `explore` | `make explore`, `make explore-whole` | A few minutes, or hours and a disk with room. |
| `catalog` | `make catalog-candidates` | Recorded flights. |
| `compare` | `make compare-models` | The models named in `MODELS`. |

`make gate` runs none of them, but `make lint` vets them all, so one that no
longer compiles fails the gate.

### Conventions

- Tests against Redis call `redistest.Prefix(t)` for an isolated key
  namespace. They never flush the database.
- Tests use `testify` (`require` and `assert`).
- Test names are sentences describing behaviour, for example
  `TestAnOlderConsoleReadsANewerConsolesMessage`.
- A stubbed judgement proves policy only. Whether the production prompt can
  choose an intent is proven by the role's corpus under `make test-model`.
- X-Plane cannot be launched in CI. Report compile and test evidence
  separately from in-sim verification.

### What the model corpora prove

`make test-model` is a hardening command rather than a build check, which is why
it is not in the gate. A controller's deterministic tests hand it a prewritten
judgement and prove the policy after an intent was chosen; they prove nothing
about whether the production prompt can choose it, and a stub can make a whole
intent look implemented while the real model calls every instance of it unknown.
So each role keeps a corpus of what pilots actually say — plain, abbreviated,
and damaged the way whisper damages it — and this runs it
through the real prompt, parser and confidence gate. It asserts the intent the
controller committed and what it said back, never a confidence decimal or the
provider's prose. Every role has one.

### Exploring every state

`make explore` is the console with no model treated as the state machine it
is (`docs/architecture/exploration.md`). `exploration.Run` runs the
production modules over every press a menu offers, every deadline, delivery
result, position report and tune, until no new state appears, and reports
each state the flight can no longer finish from with the shortest path there.
A departure and an arrival through Ottawa are explored leg by leg, an oceanic
crossing whole; Delivery's exploration is small enough to run in the gate.
`make explore-whole` runs each flight as one search with no leg boundaries;
it takes hours and spills its states to `EXPLORE_DIR`, which belongs on a
disk with room (`docs/architecture/exploration.md`, "Running it"). A
dead end it finds is fixed in the role, with a scenario test, where a
published rule says what the controller does; where none does, it is written
down and asked about.

### Redis, the plugin and the simulator

Redis is required for tests because CAS, consumer groups, ACK/reclaim and
outbox recovery are the behavior under test. Tests isolate themselves by key
prefix and never flush another test's data. They run against their own Redis
(`make redis-test`, 127.0.0.1:6380: no persistence and its own memory
ceiling), never the console's on 6379, because a test run against the store
pilots are flying on adds its load to it.

`make gate` needs no C++ toolchain, because nothing here is C++. Changes to how
the plugin transcribes are tested in `~/git/zoal-atc`. Changes touching `internal/wire` need
`make test-plugin`, which compiles the aircraft plugin's own JSON parser from
`~/git/zoal-atc` (or `ZOAL_ATC_PLUGIN`) and checks what the encoder produces
against what actually reads it, rather than against this file's description of
it.

X-Plane cannot be launched here. Report compile/test evidence separately from
in-sim verification. The endpoint can still be driven with a client that
reproduces the shipped handshake byte for byte, which is what the gateway tests
do; that is evidence about the console, not about the plugin.

Failure is tested by causing it: a controller killed mid-turn against real
Redis, and `make test-load` for a bank of aircraft keying up at once.

## Where does my change go?

| I want to… | Change |
| --- | --- |
| Change what a controller says or decides | That role's package only: `judge.go` for understanding, `pilot.go`/`observe.go` for policy, `phraseology.go` for words, `state.go` for memory. |
| Teach a role a new pilot intent | The role's `judge.go` (intent, prompt, examples), its policy, its corpus, and in Delivery and Ground `use_cases.go`. |
| Give a role a fact it does not have | Define or extend a port in `atc/contract`, implement it in the owning data package or `internal/redis`, add a field to `roles.Dependencies` in `internal/atc/roles` and to what `controllerDependencies` builds in `cmd/console/controllers.go`. |
| Add state shared between consoles | Declare an interface in the package that needs it, implement a store in `internal/redis`, wire it in `cmd/console`. |
| Add a field to an event payload | Add it as optional. Keep `SchemaVersionV1`. Never require it in a consumer. |
| Remove or repurpose an event field | Use a new stream. Do not bump the version. |
| Send a new kind of frame to the plugin | A struct in `wire/outbound.go` with `type` first and free text last; publish it with `gateway.NewEgressEnvelope`; run `make test-plugin`. Wire changes must be additive and negotiated with the plugin. |
| Handle a new frame from the plugin | A struct and a case in `wire.DecodeFromAircraft`, then a case in `gateway`'s `connection.handle` that publishes an event. Put the behaviour in a worker, not the gateway. |
| Add a new background component | A package with a `Worker` and `Run(ctx)`, its own consumer group, run under `c.workers.run` — from `internal/pipeline` when a turn crosses it, otherwise from `cmd/console` — and listed in `components` in `announce.go`. |
| Read more from X-Plane's files | A parser in `internal/navdata`, a chunk in the build, and a bump of the parser version so the dataset ID changes. |
| Change who a call is routed to | `internal/routing` (`custody.go`, `directory.go`). Routing may read frequency, custody and position. It must not read phase of flight or the transcript. |
| Show something on the dashboard | The read in `internal/web/dashboard`, the route in `internal/web/router.go`, the handler in `internal/web/controller`. Read with `Streams.Tail` or a store; never join a work consumer group. |
| Add an HTTP endpoint | `internal/web`: the answer in a model (`internal/web/model` or the capability's own package), how it is written in `web/view`, the handler in `web/controller`, the route in `router.go`. |

## Rules that are easy to break

- **A role imports only `atc/contract`, `atc/readback`, `atc/answer` and `geo`.** No
  Redis, no events, no gateway, no other role. Do not add `atc/common` or
  `atc/shared`.
- **Only the gateway writes to a socket,** and only from the egress stream.
  Never call `json.Marshal` on a frame; use `wire.Encode`.
- **The model authorizes nothing.** Words on the radio come from
  deterministic code. Model failure becomes a safe outcome.
- **No distributed lock across model or network work.** Order results
  afterwards.
- **Frequency gates addressability, not visibility.** Off-frequency aircraft
  stay in the traffic picture.
- **Route a transcript by the frequency captured at push-to-talk;** check a
  reply against the freshest observed frequency. They are two different
  facts.
- **Event IDs are derived from their cause** so a redelivery deduplicates.
- **Effects follow the commit.** Nothing is published before state is
  committed.
- **Packages are named for the capability they own.** No `handlers`, `utils`,
  `common`, `brain` or `bus`.
- **While hardening one controller, do not edit shared machinery**
  (`atc/runtime`, `activation`, `routing`, `navdata`, `weather`). Write the
  finding down in the role's document and ask.

## Debugging a turn

1. Find the turn ID in the log or the dashboard transcript.
2. `GET /v1/trace?id=<turn id>` shows every hop it crossed, in order.
3. If it stops early, check `GET /v1/dead-letters` for a refusal and
   `GET /metrics` for a stream with pending entries or lag.
4. For why a controller decided what it did, read the JSONL log at DEBUG. It
   holds the prompt, the raw model reply and the role's reason for any
   no-action outcome.
5. To reproduce it, replay the recorded session with `make replay`.

Common outcomes that are not bugs:

- No controller input was produced: nobody staffs the channel the pilot keyed.
- A transmission was decided and not delivered: the aircraft was no longer on
  that frequency, or its connection had changed.
- A turn was answered late: an earlier ordinal for the same flight was still
  outstanding.

## Workflow

Work happens in a git worktree and lands as one pull request per piece of
work. Do not commit feature work straight to `main`.
