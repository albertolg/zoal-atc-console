# Data flow

Every component boundary in the console is a Redis Stream. This page lists the
streams, then follows the main paths through them.

## The envelope

Everything on a stream is an `event.Envelope`
([`internal/event/envelope.go`](../../internal/event/envelope.go)):

| Field | Purpose |
| --- | --- |
| `ID` | Stable identity of the message. Deduplication relies on it, so producers derive it from their cause (`<turn>:transcript`, `<input>:outcome`). |
| `Type` | One of the `event.Type` constants. It selects the payload schema. |
| `SchemaVersion` | Always 1 today. Adding a field keeps the version; removing or repurposing one means a new stream. |
| `OccurredAt` | When the thing happened, not when it was processed. |
| `FlightID`, `StationID` | Addressing metadata, also used for per-flight ordering. |
| `CorrelationID` | The pilot turn that started the chain. `Envelope.Trace(parent)` copies it down every hop. |
| `CausationID` | The immediate parent message. |
| `Payload` | JSON owned by the producing package. |

Consumers use the `event.Stream` port: `EnsureGroup`, `Publish`, `ReadNew`,
`ClaimStale`, `Ack`. The delivery guarantee is at-least-once, so every consumer
is written to tolerate a repeat.

Every worker loop has the same shape:

1. `ClaimStale` — take over entries another consumer claimed and never
   acknowledged (default idle time 30 s). This is crash recovery.
2. `ReadNew` — read new entries for this consumer.
3. Process each entry, then `Ack` it.
4. On a transient failure, return without acknowledging so the entry is
   retried. On a message that can never be processed, publish a dead letter
   and acknowledge.

## Stream catalogue

Stream names are logical; `internal/redis` prefixes them with the configured
key prefix (`atc` by default).

| Stream | Event type | Written by | Read by (consumer group) |
| --- | --- | --- | --- |
| `plugin-presence` | `plugin.connected`, `plugin.disconnected` | `gateway` | `flight` projector (`flight-projection`), `recording` (`flight-recorders`) |
| `plugin-telemetry` | `plugin.telemetry` | `gateway` | `flight` projector, `surveillance` (`surveillance-workers`), `activation` (`activation-observers`), `panel` tiles (`panel-projectors`), `traffic` (`traffic-publishers`), `recording` |
| `plugin-weather` | `weather.reported` | `gateway` | `weather` (`weather-workers`), `recording` |
| `plugin-panel` | `plugin.panel_request` | `gateway` | `panel` (`panel-workers`) |
| `stt-completed` | `stt.completed` | `gateway` (spoken turn), `panel` (typed turn) | `routing` (`routing-workers`), `flight` projector, `conversation` (`conversation-writers`), `recording` |
| `stt-dead-letter` | `system.dead_letter` | `gateway` (audio-only turn refused) | `routing` (releases the ordinal) |
| `controller-input-<role>-pilot`, `controller-input-<role>` | `controller.input`, about a flight a real pilot flies, and about one the console flies | `routing`, `activation`, `transmission` (acknowledgements) | `atc/runtime`, one worker for each (`controller-workers-<role>`) |
| `controller-outcome-<role>` | `controller.outcome` | `atc/runtime` | `transmission` (`transmission-workers`), `activation` (`activation-workers`), `recording`; `dashboard` tails it without a group |
| `transmission-aired` | `controller.outcome` | `transmission`, as each transmission goes on the air | `conversation` (`conversation-writers`) |
| `controller-dead-letter-<role>` | `system.dead_letter` | `atc/runtime` | operator endpoints |
| `plugin-egress-<flight>` | `plugin.egress` | `transmission`, `panel`, `conversation`, `gateway` (greeting), `cmd/console` (STT context) | the `gateway` connection holding that flight's socket (`plugin-egress-owner`) |
| `delivery-result` | `delivery.result` | `gateway` (from `speak_ack`) | `transmission` (`transmission-acknowledgements`), `recording` |
| `flight-session-ended` | `flight.session_ended` | `panel` | `activation` (`flight-session-readers`), `conversation`, `recording` |
| `world-track-changed` | `world.track_changed` | `surveillance` | nothing consumes it today; it is a change notice and appears in `/metrics` |
| `model-calls` | `model.completed`, `model.failed` | `model` | diagnostics only |
| `routing-dead-letter`, `transmission-dead-letter`, `weather-dead-letter` | `system.dead_letter` | the named component | operator endpoints |
| `event-flow` | any | `redis.Streams.Publish` (best-effort copy of every publish) | `dashboard`, `/v1/trace`; never a work queue |

Independent consumer groups on one stream each receive every entry. That is
how `conversation` and `recording` observe transcripts without taking work from
`routing`.

## Path 1: a pilot speaks and hears a reply

```mermaid
sequenceDiagram
    participant P as Plugin
    participant G as gateway
    participant R as routing
    participant C as atc/runtime + role
    participant T as transmission
    P->>G: audio_start (PTT down)
    Note over G: turn.OpenTurns freezes the radio
    Note over P: whisper.cpp transcribes in the cockpit
    P->>G: transcript (the words, no audio)
    Note over G: turn gets its per-flight ordinal
    G->>R: stt-completed (the aircraft's transcript, relayed)
    Note over R: sequencer releases turns in ordinal order<br/>Directory.Calling picks the position
    R->>C: controller-input-<role>
    Note over C: load state, Handle, Reduce, commit (CAS + dedupe)
    C->>T: controller-outcome-<role>
    Note over T: airtime queue, addressability check, voice
    T->>G: plugin-egress-<flight> (atc_reply)
    G->>P: atc_reply over the socket
    P->>G: speak_ack (after the audio played)
    G->>T: delivery-result
    T->>C: controller-input-<role> (delivery result)
```

The console transcribes nothing. Speech-to-text runs in the plugin, and the
gateway only relays the words. The stream is still called `stt-completed` and
the frame that opens a turn is still called `audio_start`; both names date
from when the console did the transcription.

Step by step, with the code that does it:

1. **Push-to-talk down.** The plugin sends `audio_start`. The gateway
   connection calls `turn.OpenTurns.Begin`, which records the radio the pilot
   keyed (`turn.RadioCapture`). The frequency is frozen now because
   transcription takes time and the pilot may retune before the words arrive.
   ([`gateway/connection_turns.go`](../../internal/gateway/connection_turns.go) `beginTurn`)

2. **Transcript arrives.** The plugin transcribes locally and sends a
   `transcript` frame. `OpenTurns.Claim` closes the turn and assigns the next
   per-flight ordinal from Redis. The gateway publishes one `turn.Completed`
   on `stt-completed` with `Source: aircraft`. A turn that arrives as audio
   instead is refused: a dead letter goes to `stt-dead-letter` and no ordinal
   is taken. (`transcribedTurn`, `refuseAudio`)

3. **Projection.** The `flight` projector reads the same completion and
   advances `TurnsCaptured` on the flight record, so a controller can later
   tell that the pilot has spoken even before the turn is understood.

4. **Ordering.** The routing worker offers the completion to the sequencer
   (`routing.Sequencer`, Redis-backed). The sequencer releases turns strictly
   in ordinal order. A gap waits up to `DefaultGapTolerance` (30 s) unless a
   dead letter says the missing turn will never arrive.
   ([`routing/worker.go`](../../internal/routing/worker.go) `Process`)

5. **Assignment.** For each released turn, routing reads the flight record and
   asks `Directory.Calling` which position the pilot was calling on the
   captured frequency. The answer uses custody first (the position a handoff
   named, then a position already working the flight) and geography last. If
   nobody staffs the channel, the turn is dropped with a debug log; this is
   normal. Routing never looks at what the pilot said.
   ([`routing/custody.go`](../../internal/routing/custody.go))

6. **Controller input.** Routing builds a `contract.Input` of kind
   `pilot_transcript`: the flight view, the station view, the traffic picture
   around the aircraft (`surveillance.Around`) and the transcript. It publishes it to
   `controller-input-<role>` with event ID `<turn>:transcript`.

7. **Decision.** The role's runtime worker picks the input up. Inputs for one
   flight are processed in order; different flights run side by side.
   `Runner.Execute` then:
   - checks whether this event ID was already committed (and if so returns the
     stored outcome without running policy again);
   - loads the role's private state for this flight and position;
   - calls the role's `Handle`, which usually asks the language model what the
     pilot meant, then applies deterministic policy;
   - validates the outcome, including that any transmission names the
     aircraft's callsign;
   - calls `Reduce` to fold the outcome's events into new state;
   - commits state, the processed-input record and the outcome in one atomic
     compare-and-set.

   On a version conflict (another console committed for this flight
   meanwhile) the worker decides again, up to three times.
   ([`atc/runtime/runner.go`](../../internal/atc/runtime/runner.go),
   [`worker.go`](../../internal/atc/runtime/worker.go))

8. **Outcome published.** After the commit, the worker publishes an
   `OutcomeEvent` to `controller-outcome-<role>` with ID `<input>:outcome`,
   then acknowledges the input. If the console dies between commit and
   publish, the reclaimed input finds the committed turn and republishes the
   same outcome.

9. **Onto the radio.** The transmission worker reads the outcome. If it
   carries a `Transmission`:
   - it joins the station's airtime queue (`transmission.Airtime`), so one
     position says one thing at a time, safety alerts first;
   - when its turn comes, the worker checks `flight.Record.Addressable`: the
     aircraft must be connected and recently observed on the station's
     frequency (10 s freshness). This is the second frequency gate, taken from
     the current radio rather than the captured one;
   - it allocates a generation number, picks the station's voice, records the
     transmission in the ledger, and publishes an `atc_reply` frame to
     `plugin-egress-<flight>` built with `gateway.NewEgressEnvelope`.
   ([`transmission/worker.go`](../../internal/transmission/worker.go) `send`)

10. **Onto the socket.** The gateway connection holding the flight reads its
    egress stream, discards entries whose epoch is not its own, and writes the
    frame. ([`gateway/egress.go`](../../internal/gateway/egress.go))

11. **Acknowledgement.** The plugin sends `speak_ack` once the audio has
    played (or `ok:false` if the pilot did not hear it). The gateway publishes
    it on `delivery-result`. The transmission worker looks the generation up
    in the ledger and publishes a `delivery_result` input to the role that
    spoke. Roles start readback timers and post strips on this input, not on
    having decided to speak.
    ([`transmission/acknowledge.go`](../../internal/transmission/acknowledge.go))

In parallel, the `conversation` worker reads `stt-completed` and
`transmission-aired`, appends both sides to the flight's record, and pushes the new lines to
the panel (and to other aircraft tuned to the same frequency, marked as
overheard).

## Path 2: things a controller decided that are not speech

An outcome may also carry `Timers` and `Coordination`. The `activation` worker
reads every outcome stream through its own group and turns those into future
controller inputs ([`activation/worker.go`](../../internal/activation/worker.go)):

- **Timers.** A `TimerChange` is stored in Redis (`activation.Timers`) or
  cancelled. A one-second ticker calls `FireDue`; each due timer becomes a
  `timer_fired` input on the role's input stream. The timer is cleared only
  after that input is published.
- **Coordination.** A `CoordinationEffect` addressed to another role becomes a
  `coordination` input for that role, with event ID
  `<input>:coordination:<n>`. A handoff also records custody: which role and
  position the pilot was sent to and on which channel. Routing reads that
  record in step 5 above.
- **Interest.** Every outcome is noted as "this role is working this flight
  from this position". That record decides who hears about the aircraft
  moving.

## Path 3: the aircraft moves

The gateway publishes at most one telemetry report per connection every
500 ms on `plugin-telemetry`. Five consumers read it independently, each with
different flights handled side by side:

- `flight` updates the flight record (position, tuned frequency, airport).
- `surveillance` files the reporter's own position into the picture of each
  nearby cell. What its TCAS saw is not read.
- `activation` emits a `world_changed` input (kind `position_report`) to each
  role with interest in the flight, at most once per two-second window. The
  window is part of the event ID, so two consoles produce one input.
- `panel` pushes the tile values the in-sim panel shows, to pilots only.
- `traffic` relays a pilot's report to the cockpits near it that draw traffic,
  and sends that pilot the AI aircraft near them.

Most `world_changed` inputs are declined by the role in microseconds. The
runtime records such a turn without bumping the state version, so a slow model
call for the same flight can still commit.

## Path 3a: a controller speaks without being asked

A controller is not only woken by a pilot's voice. Any input kind can produce a
transmission, and a `world_changed` input is how a controller notices something
on its own and says so. No model call is involved: the role compares the
aircraft's reported state and the traffic picture against what it instructed.

Example: Ground stops a taxiing aircraft because another one is close ahead.

```mermaid
sequenceDiagram
    participant P as Plugin (AC24)
    participant G as gateway
    participant S as surveillance
    participant A as activation
    participant C as atc/runtime + ground
    participant T as transmission
    P->>G: telemetry (position, speed)
    G->>S: plugin-telemetry
    Note over S: fused picture now holds AC24 and the aircraft ahead
    G->>A: plugin-telemetry
    Note over A: Ground has interest in AC24<br/>builds world_changed with the picture around it
    A->>C: controller-input-ground
    Note over C: observe → watchSpacing<br/>moving, traffic within 120 m ahead
    C->>T: controller-outcome-ground
    T->>G: plugin-egress-<flight> (atc_reply)
    G->>P: "hold position, traffic ahead"
```

1. **The aircraft reports.** Every aircraft reports its own position, a real
   pilot's from the plugin and an AI aircraft's from its trajectory. The other
   aircraft does not need to be on frequency: it only has to be in the picture.
2. **Activation builds the input.** Ground has committed an outcome for this
   flight before (the taxi clearance), so it is in the interest record.
   `Worker.Reported` builds a `world_changed` input for Ground. `Input.World`
   carries the ownship state and the tracks around it from `surveillance.Around`, with
   the aircraft's own track removed.
3. **The role looks.** `ground.Module.observe`
   ([`ground/observe.go`](../../internal/atc/ground/observe.go)) runs its
   watches in order: hold-short lines, spacing, arrival at the destination.
   `watchSpacing` finds the nearest aircraft on the ground within 45° of the
   heading. If the aircraft is moving and that traffic is closer than 120 m,
   the role returns an outcome with:
   - an event, `ground.taxi_spacing_held`, so its state remembers the hold;
   - a transmission of category `instruction`: "hold position, traffic ahead"
     (or the aircraft type, when the track carries one).
4. **The usual way out.** From the committed outcome onward this is path 1 from
   step 8: the outcome stream, the airtime queue, the addressability check, the
   egress stream, the socket, the acknowledgement.
5. **And back again.** On a later position report, with `SpacingHeld` set and
   the gap wider than 250 m, the same watch emits `ground.taxi_spacing_resumed` and
   says "continue taxi". The two distances differ so an aircraft creeping
   behind a slow one is not stopped and started on every report.

The same mechanism, a `world_changed` input compared against private state,
drives every other unprompted transmission:

| Role | Notices | Says |
| --- | --- | --- |
| Ground | An aircraft crossing a hold-short line it was not cleared past | A runway incursion alert |
| Tower | An arrival on short final to a runway that is not clear, or inside six miles without the room to land after another | A go-around |
| Departure, Approach, Center | Traffic near the aircraft in the fused picture | A traffic advisory |
| Departure, Approach, Center | A loss of separation predicted inside two minutes | A turn or level that prevents it, or one traffic call; a safety alert only for unsafe proximity (A86, #1423) |
| Approach | An arrival that has landed and slowed to a taxi | Nothing said; its vectors and clearance end, and it is passed to Ground where Ground is on the same channel (A93) |
| Departure, Approach, Center, Oceanic | The aircraft leaving the role's airspace | The handoff to the next position |

Two other inputs also make a controller speak first:

- **A timer** (path 2). A readback that never came produces a reminder; an
  answer promised with "stand by" is delivered on a later activation.
- **Coordination** (path 2). Tower receiving Ground's handoff at the hold line
  may clear the crossing or the takeoff without the pilot calling again.

Three things bound all of this:

- A role only hears about a flight it has already worked, so a controller
  never addresses an aircraft that has not called it or been handed to it.
- `Input.OnFrequency()` gates the transmission, not the observation. An
  aircraft tuned elsewhere is still watched and still counts as traffic for
  others, but it is not spoken to.
- Safety alerts and emergency assistance take the station's microphone ahead
  of routine transmissions already queued (`transmission.DutyOf`). An ordinary
  instruction for separation is ahead of them too, and waits for a clear
  channel (`transmission.DutySeparation`).

## Path 4: the in-sim panel

The plugin sends `gui_request` and `gui_subscribe` frames. The gateway
publishes each as a `PanelRequest` on `plugin-panel`, attributed to the socket
it arrived on. The `panel` worker answers with a `gui_response` frame on the
flight's egress stream. Among the actions served (`panel.Answered`):

- `submit_text`: a typed transmission. The worker takes an ordinal from the
  same `turn.Order` and publishes a `turn.Completed` with
  `Source: typed`, so a typed turn enters exactly where a spoken one does.
- the comm log: read from the conversation store.
- the flight plan: read from the plan store, fetched from SimBrief when asked.

Ending the flight session publishes `flight.session_ended`. Activation forwards
that to every role so each forgets the previous journey, conversation clears
the record, and recording starts a new directory.

## Path 5: weather

A live console reads the newest METAR file from X-Plane's weather service every
fifteen minutes (`weather.ServiceReader`). The plugin also sends the simulator's
whole real-weather METAR file on airport change and every ten minutes, which the
gateway publishes on `plugin-weather`. Whichever observation is newer stands.
The `weather` worker parses every report and stores the newest observation per
station. Controllers read it through `contract.Weather`; the runway in use
(`contract.Configuration`) is computed on demand from that observation, the
airport's authored flows and, for a runway an aircraft has stopped on, the
traffic picture.

## Following one turn in production

- `GET /v1/trace?id=<turn id>` replays every journalled envelope carrying that
  correlation ID, across all streams.
- `GET /v1/dead-letters` lists what was refused and why.
- `GET /metrics` reports stream depth, pending entries and consumer lag, read
  from Redis at request time.
- The rotating JSONL log holds DEBUG detail, including prompts and raw model
  replies, which never go to the event journal.
