# Developer guide

This folder is for somebody opening the repository for the first time. It says
what each Go package under `internal/` does, how the packages fit together, and
how one pilot transmission travels through them.

It describes the code as it is. The reasons behind the design live elsewhere
and are worth reading afterwards:

- [`../design.md`](../design.md) — goals, the design rationale and the
  implementation history.
- [`../architecture/controllers.md`](../architecture/controllers.md) — why each
  controller is an independent vertical slice.
- [`../architecture/positions.md`](../architecture/positions.md) — why
  controller memory is kept per position.
- [`../../CLAUDE.md`](../../CLAUDE.md) — the working rules for the repository.
  Packages with rules of their own keep them in a `CLAUDE.md` beside the code.
- `../delivery.md`, `../ground.md`, `../tower.md`, `../departure.md`,
  `../approach.md`, `../center.md` and `../oceanic.md` — one hardening log per
  controller role.

## Reading order

1. This page: the mental model, the package map and a glossary.
2. [Data flow](data-flow.md): every stream, who writes it and who reads it,
   and one pilot turn followed end to end.
3. The package guides, in the order the data travels:
   - [Foundations](foundations.md): `event`, `redis`, `redistest`, `logging`
     and the composition root `cmd/console`.
   - [The aircraft leg](aircraft-leg.md): `wire`, `gateway`, `turn`,
     `transcription`, `flight`, `frequency`, `panel`.
   - [Published facts and the world picture](world-facts.md): `navdata`,
     `surveillance`, `weather`, `runwayinuse`, `atis`, `flightplan`, `aircraft`,
     `airline`.
   - [Where published facts come from](navdata.md): which file `navdata`
     believes for what, and the flights that taught it.
   - [Routing and delivery](routing-and-delivery.md): `routing`, `activation`,
     `transmission`, `conversation`.
   - [Controllers](controllers.md): `atc/contract`, `atc/runtime`, `model`,
     `atc/readback`, `atc/answer`, the seven role packages, `scenario`
     and `exploration`.
   - [The shared questions](shared-questions.md): the readback check, the
     answer desk, lookups and the open tier.
   - [Facts more than one aircraft shares](shared-authority.md): runways,
     levels, codes, strips, stations and airspace.
   - [Operator and replay tools](operator-and-replay.md): `dashboard`,
     `recording`, `flightreplay`.
4. [Working in the repository](working-here.md): build and test commands, test
   conventions, and where a given kind of change belongs.
   [makefile.md](makefile.md) is the full Makefile reference: every target,
   every variable, and the workflows they fit into.

## What the system is

The console is the server half of a multi-pilot ATC system for X-Plane. The
other half is a native plugin in each pilot's simulator (a separate
repository, `zoal-atc`). The plugin:

- sends the aircraft's own telemetry;
- transcribes each push-to-talk turn in the cockpit and sends the words;
- speaks every controller reply through text-to-speech;
- draws an in-sim panel (chat window, flight plan, status tiles).

The console does everything else: it tracks who is flying and what they are
tuned to, fuses the traffic picture, decides which controller a pilot was
calling, runs that controller, and gets the reply back to the right cockpit.

## The mental model in five rules

**1. One binary, many workers.** `cmd/console` is the only one that serves
(`cmd/timetable` makes a file for it, offline). It
starts every component as a goroutine. Running more consoles against the same
Redis is how the system scales out and survives a crash.

**2. Components talk only through Redis.** Each hop between components is a
Redis Stream read through a consumer group, even inside one process. Shared
state (controller memory, leases, timers, runway holds) is in Redis keys. The
single exception is a live WebSocket, which exists in exactly one process.

**3. The gateway holds sockets and decides nothing.** Only the console holding
an aircraft's socket may write to it. Everything bound for a pilot is published
to that flight's egress stream and read back by the socket holder, including
when the same process produced it.

**4. A controller is a pure function of an input plus its private state.**
Seven role packages (`delivery`, `ground`, `tower`, `departure`, `approach`,
`center`, `oceanic`) each implement `contract.Module`. The runtime loads the
role's state, calls `Handle`, reduces the returned events into new state and
commits it atomically with input deduplication. A role imports no Redis, no
gateway and no other role.

**5. The language model reads; code decides.** The LLM classifies what a pilot
meant and checks readbacks. Deterministic controller code alone produces the
clearance, the phraseology and any shared-resource reservation. A failed,
slow or low-confidence model call becomes "say again", never a guess.

## Package map

```text
cmd/console            composition root: flags, wiring, HTTP listener, supervisor

internal/event         envelope and the Stream port every component uses
internal/redis         Redis Streams adapter and every shared-state store
internal/logging       stdout plus rotating JSONL file

internal/wire          frames exchanged with the plugin; encode and decode only
internal/gateway       WebSocket endpoint, ownership lease, ingress and egress
internal/turn          one pilot turn: radio capture, ordinal, transcript
internal/transcription the prompt a cockpit transcribes with
internal/flight        projection: who is flying, what they are tuned to
internal/frequency     MHz to Hz conversion and channel matching
internal/geo           a place, and the arithmetic between two: distance, bearing, a point along a path
internal/panel         answers for the in-sim panel
internal/guidance      the cleared taxi route, sent to a cockpit that lights it
internal/traffic       the other aircraft, sent to a cockpit that draws them

internal/navdata       X-Plane data files built into a versioned dataset
internal/surveillance  the traffic picture per area, and a controller's view of it
internal/terrain       the ground, and the lowest altitude a radar position may assign over it
internal/weather       METAR parsing and the observation store worker
internal/runwayinuse   which runway a field is using, and which an aircraft gets
internal/atis          terminal information and its letter
internal/flightplan    the SimBrief plan a pilot filed
internal/aircraft      wake categories, wingspans and lengths by type designator
internal/airline       radio telephony names by operator designator

internal/routing       which position a pilot is calling; per-flight turn order
internal/activation    timers, coordination and world changes as controller inputs
internal/transmission  a committed transmission onto the right radio, and its ack
internal/pipeline      starts the components a turn crosses, live and in replay

internal/fleet         the aircraft the console flies itself: which, where, when, and on which console
internal/aipilot       the pilot and cockpit of one of them
internal/timetable     the recorded day of airline flights they are taken from
internal/timetable/build  makes it from adsb.lol, against the navdata (cmd/timetable)

internal/atc/contract  controller interface, input/outcome types, read-only ports
internal/atc/runtime   state load, execute, commit, publish; one worker per role
internal/atc/readback  shared question: did the pilot read it back
internal/atc/answer    shared question: which held fact did the pilot ask for
internal/atc/roles     which ports each role is handed
internal/atc/<role>    seven independent controllers
internal/llm           Ollama, Codex and Copilot clients, deadlines, shared completion cache

internal/web           the HTTP surface: gin router, model, view, controller, middleware
internal/recording     writes each flight session to disk
```

## Dependency direction

`atc/contract` and `event` import nothing internal. Everything else points
toward them.

```mermaid
flowchart TD
    cmd[cmd/console] --> comps[gateway, flight, surveillance, weather,<br/>routing, activation, transmission,<br/>conversation, panel, recording, dashboard]
    cmd --> roles[atc/delivery ... atc/oceanic]
    cmd --> runtime[atc/runtime]
    cmd --> redis[redis]
    cmd --> navdata[navdata]
    cmd --> model[model]
    comps --> event[event]
    comps --> contract[atc/contract]
    runtime --> event
    runtime --> contract
    roles --> contract
    roles --> shared[atc/readback, atc/answer]
    shared --> contract
    model --> contract
    navdata --> contract
    redis --> comps
```

Two points in that picture matter in practice:

- `internal/redis` imports the component packages, not the other way round.
  A component declares a small interface for the state it needs (for example
  `activation.Timers`), and `redis` implements it. Only `cmd/console` joins
  the two.
- A role package may import exactly `atc/contract`, `atc/readback`,
  `atc/answer` and `geo`. `internal/atc/contract/architecture_test.go` enforces the
  list by name.

## Glossary

| Term | Meaning |
| --- | --- |
| Flight ID | Identifies one plugin installation's aircraft. It persists across journeys until the pilot presses "new flight". |
| Turn | One push-to-talk transmission. Its ID is the correlation ID for everything it causes. |
| Ordinal | The per-flight sequence number of a completed turn. Routing releases turns in ordinal order. |
| Role | One of the seven controller policies. |
| Station / position | A staffed role at a facility on a frequency, for example `CYOW_GND`. `contract.StationView` describes it. |
| Facility | The airport or centre a station belongs to. |
| Combined station | A role the field does not publish, worked by another position on its channel (`CombinedWith`). |
| Input | One activation of a controller: a transcript, world change, timer, coordination or delivery result. |
| Outcome | Everything a controller decided for one input: events, at most one transmission, timer changes, coordination. |
| Domain event | A role-owned state change, namespaced by role (`ground.taxi_issued`). State is rebuilt by reducing these. |
| Lease / epoch | Exclusive ownership of a flight's socket by one console. The epoch increments per claim so stale work is discarded. |
| Egress | The per-flight stream of frames waiting to be written to a socket. |
| Picture | The traffic in and around one two-degree cell of the earth. |
| Participant | One aircraft's report of itself: a real pilot's telemetry, or an AI aircraft's trajectory. Every track is one. |
| Strip | The public record of a clearance (`contract.Strip`), written by the issuing role and read by later ones. |
| Custody | Which position has been working a flight, recorded by activation and used by routing. |
| Dataset | One immutable, content-addressed build of the simulator's navigation data. |
| Dead letter | A message a worker refused permanently, published to a `*-dead-letter` stream with the reason. |
