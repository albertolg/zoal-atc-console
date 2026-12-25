# Operator and replay tools

Packages that observe the system without taking part in its decisions.

## `internal/web`

The console's HTTP surface, on [gin](https://gin-gonic.com), with the
aircraft's socket on [coder/websocket](https://github.com/coder/websocket). It
is laid out model, view, controller, and
[`router.go`](../../internal/web/router.go) is the whole route table: nothing
outside it registers a route. `cmd/console` fills `web.Router` as each
component starts and serves what `web.New` returns; a part left out of the
router has no routes, which is how the gateway's tests mount the socket alone.

| Package | Contents |
| --- | --- |
| [`internal/web/dashboard`](../../internal/web/dashboard) | The board's read model: `Snapshot`, `ReadFlow`, `Positions`, `Route`, `Chart`. No `net/http`. |
| [`web/model`](../../internal/web/model) | The operator's read models (`Operator`: `Metrics`, `DeadLetters`, `Trace`, `Health`, `Controllers`) and the `Fleet` port the AI fleet implements in `cmd/console`. |
| [`web/view`](../../internal/web/view) | How an answer is written: JSON, server-sent event streams (`Watch` pushes a model's answer only when it changed), the Prometheus text format, the poisoned writer, and the board's embedded page. `static/` is the built bundle and `frontend/` its React and TypeScript sources; `make dashboard` rebuilds it. |
| [`web/controller`](../../internal/web/controller) | Reads a request, asks a model, hands the answer to a view. `Aircraft` accepts the socket and hands it to `gateway.Server.Serve`. These are web controllers, not air traffic controllers. |
| [`web/middleware`](../../internal/web/middleware) | `Credential` (the operator's token, basic or bearer), `Aircraft` (the plugin's bearer), and `Watched`, which feeds a crawler false data (#1183). |

Routes:

| Route | Returns | Credential |
| --- | --- | --- |
| `GET /plugin` | The aircraft's WebSocket. | `-token` bearer |
| `GET /dashboard`, `GET /dashboard/assets/*` | The page and its files. | `-dashboard-token` |
| `GET /v1/dashboard/positions` | The strip board as JSON. | `-dashboard-token` |
| `GET /v1/dashboard/positions/stream` | Server-sent events. The server reads the board every two seconds and sends it only when it changed. | `-dashboard-token` |
| `GET /v1/dashboard/flights/:flight/route` and `/stream` | One flight's route, as JSON or as a stream. | `-dashboard-token` |
| `GET /v1/dashboard/chart` | Airports in the requested view box. | `-dashboard-token` |
| `GET /v1/dashboard/snapshot`, `GET /v1/dashboard/events` | The event-flow journal, for scripts. | `-dashboard-token` |
| `GET /metrics`, `GET /v1/dead-letters`, `GET /v1/trace?id=` | Queue depth, refusals, and one turn's every hop, read from Redis when asked. | `-dashboard-token` |
| `GET`, `POST /v1/traffic/ai/aircraft`, `DELETE /v1/traffic/ai/aircraft/:id` | The AI fleet's door. | `-dashboard-token` |
| `GET /healthz`, `GET /v1/controllers` | Whether the console is whole, for a load balancer. | none |
| `GET /docs`, `GET /docs/:slug` | A redirect to the published pilot's guide. | none |

How the board is built:

- A position is on line while it has spoken to a connected pilot in the last
  twenty minutes. That is read from the controller outcome streams with
  `Streams.Tail`, not through a consumer group.
- Each position shows its frequency, the pilots it works with their squawk,
  the traffic in a role-sized range around them, and the transcript of its
  frequency from the conversation store.
- The ports it needs (`Tails`, `Flights`, `Conversations`, `Areas`, `Charts`,
  `Handoffs`, `Tuned`) are small interfaces filled in `cmd/console/operator.go`.

Credential: `-dashboard-token`, presented as an HTTP basic password or a
bearer token. With none set the board and the operator endpoints are open and
the console logs a warning when it listens on a network address.

### The strip board, and what it must not do

The read-only dashboard is mounted at `/dashboard`, and it is a strip board
of controller positions. A position is on line while it has spoken to a
connected pilot in the last twenty minutes, read from the controller
outcome streams with `Streams.Tail` and never through a consumer group.
Positions working a connected pilot come first, then the most recently
active. Each shows:
- its frequency;
- the pilots it works, with their squawk;
- every aircraft in a role-sized range around them, with participants and
  other traffic in different inks;
- the transcript of its own frequency.

Conversation lines record their station and frequency for this. The page
does not poll: `/v1/dashboard/positions/stream` is an event stream that
reads the board every two seconds on the server and sends it only when it
changed, and the plain GET remains for scripts. The old event-flow page is
gone; `/v1/dashboard/snapshot` and its SSE stream remain for scripts.
The pilot's guide is not here: it is Markdown in the plugin repository
(`~/git/zoal-atc` `guide/`), built by MkDocs and published to GitHub Pages
(https://x-z7a.github.io/zoal-atc/) on every push to its main, with
screenshots the plugin's own UI code draws from this console's HUD scenes
(`make guide-scenes guide-images` there). `/docs` and its old
`/docs/{page}` addresses redirect to it, publicly, and it names no
navigation data provider (#1198). A change to what a pilot does or hears
updates that guide in a PR on the plugin repository.
Left open (no `-dashboard-token`), the board's reads are counted per
client address and per `zoal_instance` cookie in Redis, which every
console shares. A client reading faster than a person can (240 a minute,
or sixty flights' routes in ten minutes) is logged once and then fed the
same shapes with every waypoint, position, name and number wrong, the same
way each time, rather than refused (#1183, `redis/dashboard_throttle.go`).
The cookie is `Secure`, so a browser reading the board over plain HTTP from
another machine drops it and is counted by its address alone.

The dashboard is an operational debugging surface. It must remain read-only and
must never consume authoritative work through a consumer group. It takes a
credential — `-dashboard-token`, presented as an HTTP basic password by a
browser or a bearer token by a script. Left unset, there is no basic auth at
all and the console logs a warning when it serves a network: the dashboard
shows every transcript, position and clearance the facility can see, so
leaving it open is the operator's call. The aircraft leg takes its own token,
`-token`, which the shipped client already sends as `Authorization: Bearer` on
the upgrade.

### Credentials, health and tracing

Both legs take a credential: the aircraft's is the bearer token the shipped
plugin already sends, the dashboard's is one a browser can carry, and without
one the dashboard is open, with a warning in the log. The console serves
plaintext; TLS is terminated in front of it.

`/metrics` answers the operational question a console cannot answer about
itself: whether work is piling up and whether anything was refused. It counts
nothing — every number is read from Redis when it is asked for, because every
hop is a stream with a consumer group and the depth, the unacknowledged work and
the lag are facts already written down there.

A failing component is restarted with a capped backoff rather than taking the
process down; only the listener is fatal. `/metrics` counts nothing — queue
depth, pending work and consumer lag are read from Redis when asked for —
`/v1/dead-letters` says what was refused, and `/v1/trace?id=` replays one
pilot's turn across every stream it crossed.

Every hop carries the turn the pilot spoke as its correlation ID, stamped at the
audio turn and copied by `Envelope.Trace`. A schema change that adds a field
keeps the version; one that removes or repurposes a field is a new stream, never
a version bump, so a rollout never dead-letters a facility.

## `internal/recording`

Writes every flight to disk as it is flown, so it can be replayed.

One file, [`recording.go`](../../internal/recording/recording.go). `Worker`
reads these streams through the consumer group `flight-recorders`:

| Stream | File prefix |
| --- | --- |
| `plugin-presence` | `presence` |
| `plugin-telemetry` | `telemetry` |
| `plugin-weather` | `weather` |
| `stt-completed` | `transcripts` |
| `delivery-result` | `delivery-results` |
| `flight-session-ended` | `session-ended` |
| `controller-outcome-<role>` | `outcomes` (never replayed) |

Layout under the `-recordings` directory:

```text
<recordings>/
  2026-11-11-153245-7a90cf/          one flight session (Name(began, flightID))
    presence.<instance>.jsonl
    telemetry.<instance>.jsonl
    transcripts.<instance>.jsonl
    weather.<instance>.jsonl
    delivery-results.<instance>.jsonl
    flight-plan.json
```

- A session is bounded by the pilot pressing "new flight" in the panel.
  `recording.Sessions` (Redis) says which session an event belongs to.
- Each console writes its own files, because a consumer group splits a
  stream's entries between instances. The replay reads them together and
  sorts by time.
- Events are written as they arrive, so clearing Redis afterwards loses
  nothing already recorded.
- Only the newest `-recordings-keep` sessions are kept (default 5; 0 keeps
  all). Anything in the directory that is not a session is left alone.
- A failed write leaves the entry unacknowledged so it is retried.

With no `-recordings` directory the worker is not started.

### What is kept, and for how long

`internal/recording` keeps every flight on disk as it is flown, one directory
per flight session under `-recordings`, bounded by the pilot pressing "new
flight". An aircraft the console flies is not recorded: it is the timetable
flown again (#1064). It keeps the controllers' outcomes beside what was heard
(`outcomes.*.jsonl`, never replayed). `make catalog-candidates` reads them for
what the open tier had to look up, grouped by tool. It writes as events arrive,
so clearing Redis afterwards loses nothing already recorded, and each console
writes its own files because a consumer group splits a stream between instances.
Only the last five sessions are kept (`-recordings-keep`, 0 keeps all): when one
begins, the oldest beyond that are removed, and nothing in the directory that is
not a session's is touched. `make dev` records into `~/atc-flights`;
`test/flightreplay` reads a recording directly (`ZOAL_ATC_REPLAY_FLIGHT=<dir>`)
and thins its telemetry to what a controller reacts to.

## `test/flightreplay`

Flies a recorded flight through a whole console again and reports what the
controllers say today. It is test tooling: the entry points are tests behind
the `flight` build tag, run by `make replay`.

| File | Contents |
| --- | --- |
| [`flight.go`](../../test/flightreplay/flight.go) | `Load(dir)` reads a recording of one flight into a `Flight`, and `LoadAll(dir)` one of several, each with its own plan and its own telemetry. |
| [`console.go`](../../test/flightreplay/console.go) | `Start(ctx, Options)` assembles every component `cmd/console` does except the gateway, against real Redis, the real dataset and the real model. |
| [`play.go`](../../test/flightreplay/play.go) | `Console.Play` and `PlayAll` publish the recorded envelopes in time order and collect a `Report`. `Settle` controls how long to wait for a turn to finish. |
| [`clock.go`](../../test/flightreplay/clock.go), [`timeshift.go`](../../test/flightreplay/timeshift.go) | A replay clock that follows recorded time, so timers and leases behave as they did. |
| [`aircraft.go`](../../test/flightreplay/aircraft.go), [`radio.go`](../../test/flightreplay/radio.go) | A stand-in for the plugin: it acknowledges transmissions and follows frequency changes. |
| [`pause.go`](../../test/flightreplay/pause.go) | `WithoutPauses` removes stretches where the simulator was paused. |
| [`copy.go`](../../test/flightreplay/copy.go) | `Flight.Copy` and `Until` make a second aircraft out of a recording, for convoy tests. |
| [`separation.go`](../../test/flightreplay/separation.go) | `Measure` reports closest approach and losses of separation between replayed flights. |
| [`weather.go`](../../test/flightreplay/weather.go), [`dependencies.go`](../../test/flightreplay/dependencies.go) | Replay-side adapters, and `weather.txt` below. |

Key facts:

- The replay drives transcripts, not audio. Recorded `stt.completed`
  envelopes are published as they were, so everything downstream of the
  gateway runs for real: routing, seven controllers, activation, transmission
  and the conversation record.
- Telemetry is thinned to what a controller reacts to, so a long cruise does
  not take hours.
- An aircraft the console flew itself was recorded without weather, and without
  any the controllers choose other runways and altimeter settings than they did.
  A `weather.txt` put in the recording by hand supplies it, as X-Plane writes a
  METAR file: a line with the time, then the report, and a blank line between
  two. The Iowa State archive has the reports of the day.
- The aircraft flies what it flew and not what it is now told. A replay shows
  changed words and never a changed path; for that, `make test-xplane` flies
  whole arrivals that do as they are told.
- The output is what a pilot would hear today. The recording's own record of
  the day is kept as evidence, not as an expectation to match.

Running it:

```bash
make replay FLIGHT=~/atc-flights/2026-11-11-153245-7a90cf
```

Environment variables read by the tests: `ZOAL_ATC_REPLAY_FLIGHT` (one
recording), `ZOAL_ATC_REPLAY_FLIGHTS` (several, comma separated, flown
together), `ZOAL_ATC_REPLAY_UNTIL` (stop at an RFC 3339 time),
`ZOAL_ATC_REPLAY_PREFIX` (Redis key prefix) and
`ZOAL_ATC_REPLAY_POSITIONAL` (the roles that keep memory per position).
