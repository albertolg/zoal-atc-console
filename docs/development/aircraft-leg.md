# The aircraft leg

These packages sit between the plugin's WebSocket and the internal streams.
None of them decides anything about air traffic control.

```text
plugin  <-- WebSocket -->  gateway  -->  plugin-presence, plugin-telemetry,
                              ^          plugin-weather, plugin-panel,
                              |          stt-completed, delivery-result
                              |
                      plugin-egress-<flight>  <--  transmission, panel,
                                                   conversation, STT context
```

## `internal/wire`

The frame contract with the shipped plugin. Pure: structs, `Encode`, two
decoders, no I/O. It imports nothing internal.

| File | Contents |
| --- | --- |
| [`codec.go`](../../internal/wire/codec.go) | `Encode`, the frame type constants, and the package comment that explains the client's parser. |
| [`inbound.go`](../../internal/wire/inbound.go) | Frames the aircraft sends: `Hello`, `GUIRequest`, `GUISubscribe`, `SpeakAck`, `WeatherMETAR`, `TelemetryQueryResult`, `Unknown`, and `DecodeFromAircraft`. |
| [`telemetry.go`](../../internal/wire/telemetry.go) | `Telemetry`, `TelemetrySnapshot` (ownship state and radios), `TrafficTarget` (one TCAS return). |
| [`audio.go`](../../internal/wire/audio.go) | The push-to-talk frames: `AudioStart`, `AudioChunk`, `AudioEnd`, `AudioCancel`, `Transcript`. |
| [`outbound.go`](../../internal/wire/outbound.go) | Frames the console sends: `ATCReply`, `GUIResponse`, `GUIEvent`, `STTContext`, `RadioTune`, `TelemetryControl`, `TelemetryQuery`, and `DecodeToAircraft` for test clients. |

The plugin's JSON parser is hand-written, and three of its behaviours are
rules for anyone touching this package:

- **Use `wire.Encode` for anything bound for an aircraft.** Go's default
  `json.Marshal` escapes `<`, `>` and `&` as `\uXXXX`, which the client decodes
  as `?`. `Encode` disables that.
- **Outbound frames are flat and lead with `type`.** The client finds a field
  by searching for a bare `"key"` from the start of the document and ignores
  nesting. Struct field order in `outbound.go` is the wire order. Free text
  goes last.
- **Only `gui_*` frames may nest.** The client routes those to a reader that
  walks top-level keys properly.

`make test-plugin` compiles the plugin's own parser and checks the encoder
against it. Run it after any change here.

A client declares optional abilities in its hello: `local_stt` (it transcribes
in the cockpit) and `voice_catalogue_2` (it has the extended voice list, to 72) and
`voice_catalogue_3` (to 77).

### The client's parser, in full

The plugin JSON parser is hand-written. `\uXXXX` decodes to a literal `?` and any
other unrecognised escape drops the whole field, so everything outbound goes
through `wire.Encode`, which disables Go's default HTML escaping. Field lookup is
a substring search for a bare `"key"` and a colon, from the start of the
document, and it ignores nesting: an outbound frame must be flat and lead with
`type`, or something inside it answers for the envelope. Free text cannot shadow
a key — its quotes are escaped and the search wants bare ones — but it goes last
anyway, because one ordering rule is easier to keep than two. The struct layouts
in `wire/outbound.go` are the wire order, and `make test-plugin` checks all of
this against the plugin's own parser rather than against this description.

Nothing may be written before the aircraft sends its first frame: the client
reads its handshake response 512 bytes at a time and discards whatever followed
the blank line, so a frame sharing that segment is silently eaten.

## `internal/gateway`

Terminates `GET /plugin`, owns the socket, and translates in both directions.

| File | Contents |
| --- | --- |
| [`gateway.go`](../../internal/gateway/gateway.go) | Stream names, `Lease`, `Ownership`, `Identity`, and the event payloads: `Connected`, `Disconnected`, `TelemetryReport`, `PanelRequest`, `DeliveryResult`, `WeatherReport`. |
| [`server.go`](../../internal/gateway/server.go) | `Server`: serving a socket, the lease heartbeat and shutdown. |
| [`claim.go`](../../internal/gateway/claim.go) | Who holds a flight: claiming it, and taking it over from a silent holder. |
| [`connection.go`](../../internal/gateway/connection.go) | One aircraft's socket: the hello, the greeting and every frame after it. |
| [`connection_turns.go`](../../internal/gateway/connection_turns.go) | Its push-to-talk turns, from `audio_start` to the transcript. |
| [`cadence.go`](../../internal/gateway/cadence.go) | How often a cockpit on the ground is asked to report. |
| [`session.go`](../../internal/gateway/session.go) | One socket's write queue and write loop. |
| [`egress.go`](../../internal/gateway/egress.go) | `Egress`, `NewEgressEnvelope` and the pump that reads a flight's egress stream and writes it to the socket. |

### Connection lifecycle

1. **Upgrade.** `ServeHTTP` checks the bearer token (if one is configured) and
   accepts the WebSocket. Nothing is written yet: the client discards anything
   that shares a TCP segment with the handshake response.
2. **First frame.** `connection.open` runs on the aircraft's first frame. A
   `hello` supplies the installation ID, capabilities and SimBrief ID; a
   client with no configured ID sends none and gets an anonymous flight.
3. **Claim.** `Server.claim` takes the ownership lease for the flight. The
   lease is a compare-and-set key with a TTL, and each claim increments its
   epoch.
   - If the flight is already held by a connection that has been silent for a
     few seconds, the arrival takes it over (`reclaim`, `takeOver`). The
     client redials immediately when its socket fails, and the old socket can
     stay half-open behind a load balancer.
   - If the holder is still being heard, the two are different simulators
     sharing an installation ID, and the arrival becomes `<id>#2`.
4. **Presence.** A `plugin.connected` event is published, then one greeting
   `gui_event` is queued. The panel treats the console as absent until it
   receives a frame, so this greeting is required.
5. **Serving.** Inbound frames are handled in `connection.handle`; the egress
   pump runs alongside.
6. **Renewal.** `Server.Run` renews every held lease together on a timer and
   records when each aircraft was last heard. A console that loses a lease
   closes that socket.
7. **Close.** The egress pump stops before the lease is released, then
   `plugin.disconnected` is published.

The client never sends or answers a WebSocket ping. Liveness is judged from
the telemetry cadence.

### How often a cockpit reports

Left to itself the client reports five times a second on the ground, twice below
5,000 ft and once above. Nothing in the console looks that often: a controller is
shown an aircraft every 2 s (`activation.WorkerConfig.WorldInterval`), the pictures and
the panel's tiles are made once a second, and another cockpit is sent at most one
report each 0.45 s. But five consumer groups read every report there is.

- **The gateway asks for fewer on the ground** (`cadence.go`), with the
  `telemetry_control` frame every released client obeys: two a second while the
  aircraft moves, and one once it has stood still for 10 s. At take-off it gives the
  client its own rate back, because a commanded rate is flat and would hold in
  cruise. It asks only when the answer changes, and again after a reconnect, since
  the client forgets with its socket.
- **It publishes at most one report each 450 ms** (`DefaultTelemetryInterval`), for a
  client that does not obey, or has not been asked yet. Under half a second, or a
  client reporting twice a second would lose each report that came a little early.
  This limit was written in August 2026 and never applied: the default was taken for
  a negative interval only, and the console leaves it at zero. Until 1 January 2027
  every report of a pilot on the ground went to every reader, and a load run put
  a pilot on the ground at two to three times an AI aircraft's cost to Redis.

Every frame is still read by the gateway itself, published or not: the radio a turn
is heard on and the simulator's clock come from the newest. One report a second is as
slow as it may go, because a holder that misses three is taken for a dead socket.
What it costs is that a parked pilot's new frequency is known up to a second later.
A turn is not affected, since each carries the channel it was keyed on.

### Inbound frame to event

| Frame | Result |
| --- | --- |
| `telemetry` | `TelemetryReport` on `plugin-telemetry`, at most one per 450 ms per connection. |
| `audio_start` | Opens a turn in `turn.OpenTurns`, freezing the radio. Nothing is published. |
| `transcript` | Closes the turn, takes its ordinal, publishes `turn.Completed` on `stt-completed`. |
| `audio_end` | An audio-only turn: refused with a dead letter on `stt-dead-letter`. |
| `audio_cancel` | Drops the open turn. |
| `speak_ack` | `DeliveryResult` on `delivery-result`. |
| `gui_request`, `gui_subscribe` | `PanelRequest` on `plugin-panel`. |
| `weather_metar` | `WeatherReport` on `plugin-weather`. |
| anything else | Logged at DEBUG and ignored. |

### Egress

`NewEgressEnvelope(id, at, flightID, epoch, frame)` is the only supported way
to send a frame to a pilot. It encodes the frame with `wire.Encode` and
addresses it to the flight's egress stream. The pump validates each entry
against the connection (`usable`): wrong flight or wrong epoch is discarded.
An entry is acknowledged when it is on the socket's write queue; whether the
pilot actually heard it is answered later by `speak_ack`.

### Liveness, takeover and fencing

The client never sends a ping and never answers one, so ping-based liveness times
out a healthy aircraft; use the telemetry cadence. The console still pings a
socket it has written nothing to for thirty seconds (`Config.Keepalive`), and
waits on no pong: it is traffic, not liveness, because a simulator sending no
telemetry left a socket quiet both ways and something between the pilot and
the console dropped it every 126 seconds (5 December). It redials the moment its
socket fails, and behind the load balancer the old one can stay half-open for
minutes, so a connection arriving for an installation whose holder then reads
nothing for three seconds takes that flight over rather than becoming `#2`: on
8 November that `#2` carried an older session's callsign and answered every
readback of a landing clearance with "say again". The old connection's egress
pump stops before its lease is released, so it cannot take the new one's frames.
Silence is how long the holder has actually been quiet, not whether it spoke
after the arrival. Into Sydney on 10 November the client dialled twice; the
first redial took the flight, flushed its queue and was left, and the second,
the real socket, became `#2` with no callsign. Of several silent holders the
one heard from last is taken, because that is the socket the client just lost. It caps what it will read at
1MiB and can send a single 1.3MB frame after a full thirty-second transmission.

Connection ownership carries a fencing epoch so work from an old connection
cannot reach a newly connected pilot. A console that loses its lease closes the
socket rather than keeping it. A console that is stopped closes every socket
it holds and gives its flights up before it exits, because an upgraded socket
is not the HTTP server's to close. A console killed outright gives nothing up,
so every holder writes down in Redis, at each renewal, when it last heard its
aircraft, and a reconnect finding its flight held on another console by a
socket quiet for longer than one renewal and the quiet window supersedes the
lease rather than becoming `#2`. On 2 December a rollout made ACA252 `#2`;
Delivery cleared `#2`, and when that socket dropped the flight came back
without its clearance and Departure would not vector it.

## `internal/turn`

One pilot turn, from button-down to its words. No audio data is held, and
nothing in this package runs a model.

- [`radio.go`](../../internal/turn/radio.go) — `RadioCapture` (which radio
  and frequency the pilot keyed, and how old that fact was) and `Order`
  (assigns a stable contiguous ordinal per flight; asking twice for the same
  turn returns the same ordinal).
- [`open.go`](../../internal/turn/open.go) — `OpenTurns` with `Begin`,
  `Cancel` and `Claim`. It is process-local state, which is acceptable because
  the open turn belongs to a live socket in this process.
- [`turn.go`](../../internal/turn/turn.go) — `Transcript` (text, confidence,
  words, `NoSpeech`), `Completed` (turn ID, source, flight, ordinal, the
  captured radio, the transcript), `DeadLetter`, and the stream names.
  `Completed.Source` is `aircraft`, `typed`, `menu`, or `voice` for older
  recordings.

### Where the words come from

`internal/turn` owns what a pilot said: one turn, from the button going down to
the words of it on a stream. `turn.OpenTurns`, which the gateway holds, freezes
the radio at PTT start and, when the transcript closes the turn, assigns it a
stable per-flight ordinal. It holds no audio: the recording never reaches the
console.

Transcription happens in the cockpit, not here. The zoal-atc plugin builds
whisper.cpp in and transcribes each push-to-talk turn on the pilot's own
machine — about a fifth of a second with Metal, where the console's container
took three and a half on a CPU — so the recording never leaves the aircraft and
the console needs no C++ toolchain, no model and no GPU. `internal/turn` keeps
what the words arrive as (`Completed`, `Transcript`, `Word`, the streams they
travel on, `DeadLetter`) and `internal/transcription` the prompt they are heard
with; nothing here transcribes. The streams are still called `stt-completed` and
`stt-dead-letter`, and the event `stt.completed`, because recorded flights and
consoles mid-rollout read them by those names.

Whisper narrates audio it finds no words in — a silent turn comes back as the
literal text `[BLANK_AUDIO]`. That is the model describing the recording, not
the pilot speaking, and the plugin strips it before anything is sent.

A client transcribes in the cockpit when it declares `local_stt` in its hello:
it keys up with `audio_start` as before, and closes the turn with a
`transcript` frame in place of the audio. The gateway orders it with every
other turn and publishes it as one `stt.completed` with `Source: aircraft`, so
routing and every controller are unchanged; the recording never leaves the
aircraft, and the turn's evidence is the client's own recogniser, as a typed
turn's is the pilot's. The console still owns the prompt: `stt_context` sends
such a client the prompt this console would have transcribed with, again
whenever it changes, from a pusher hosted with routing. It also sends the
language to transcribe in (an additive `language`, ISO 639-1), chosen by
`transcription.Language`: English on every channel today, and the one place a console
working a station in another language would decide it. A client that does not
read the field transcribes in English. A turn that still
arrives as audio — a client with no model installed, or a turn its recogniser
gave up on — is refused at once on `stt-dead-letter` with the reason and takes
no ordinal, so routing never waits behind it and an operator can see why it
went unanswered. The current plugin never sends audio: a turn it cannot
transcribe it cancels. `TurnsCaptured` counts every completed turn, spoken or
typed.

### Order and the captured frequency

Do not hold a distributed lock across STT, LLM or other network/model work.
Different turns may finish concurrently; routing must release transcripts to a
controller by their per-flight ordinal. A released turn is kept until routing
has published it (`Sequencer.Assigned`), and nobody is handed a flight's next
run while another console is still publishing the last, so a console that
fails between the two loses the pilot nothing and two consoles cannot publish
one pilot's turns out of order.

The shipped `audio_start` does not carry frequency, and the gateway stamps the
freshest radio fact at ingress with its age and uncertainty. The additive
revision now exists: a client may send `transmit_com` and `frequency_hz` on
`audio_start`, read when the button went down, and that capture is certain.
Never route delayed STT from the frequency that happens to be current later.

### What the pilot hears back

Every reply is spoken by the plugin with Kokoro, in the station's voice, on the
COM radio tuned to the channel it was said on; nothing else in the cockpit
speaks. A `speak_ack` is `ok` only once the audio has played, and `ok:false`
whenever the pilot did not hear it — no voices, failed or late synthesis, or a
radio that would not play it — so a controller never believes a pilot heard
what they did not.

## `internal/transcription`

The prompt the plugin transcribes with, kept up to date in every cockpit.

- [`prompt.go`](../../internal/transcription/prompt.go) — `Situation` is what
  the console knows about the flight keying up (callsign and telephony, the
  station on the tuned channel, positions, runways, the filed route).
  `Prompt(situation)` writes it as whisper's initial prompt, most important
  last, because whisper.cpp truncates from the front.
- [`situations.go`](../../internal/transcription/situations.go) — `Situations`
  gathers that from the flight, the plan, navdata and routing.
- [`pusher.go`](../../internal/transcription/pusher.go) — `Pusher` sends it as
  `stt_context` whenever it changes.

The prompt is a hint. Routing and controllers never treat it as evidence.

### Why a turn is heard in the context of its flight

A turn is transcribed in the context of its flight. `transcription.Situation` carries
what the console already holds — the callsign and its telephony, the station on
the channel the aircraft is tuned to, the field's positions, runways and places,
the filed route — and `transcription.Prompt` writes it as whisper's initial prompt, which
`stt_context` sends to the aircraft whenever it changes. With the generic prompt
one recorded flight heard AC21 as "C21", Montreal Centre as "Montreux Center"
and the filed HABBS7 as "HA BBS7"; each was a fact the console had. It is a hint and never
evidence: whisper conditions on it and is constrained by nothing, so noise
stays silence and a callsign not in it is still heard as said. whisper.cpp
keeps the end of a long prompt and drops the front, so the callsign is what the
prompt ends on.

## `internal/flight`

A projection that answers "who is flying and what are they tuned to".

- [`flight.go`](../../internal/flight/flight.go) — `Record` (callsign, type,
  position, tuned frequency, nearest airport, `TurnsCaptured`, capabilities)
  and `Flights`, the read side. `Flights.Get` joins the stored record with the
  live lease, so `Connected`, `Console` and `Epoch` are never stale.
  `Record.Addressable(channel, freshness, now)` is the check transmission uses
  before speaking. Also defines `SessionEnded` and its stream.
- [`projector.go`](../../internal/flight/projector.go) — `Projector` reads
  `plugin-presence`, `plugin-telemetry` and `stt-completed` and writes the
  record through `flight.Store`. The store must ignore an observation older
  than the one it holds, because the streams are not ordered against each
  other. Position reports are taken in for different flights side by side, and
  the reports waiting for one flight as one, the newest.

`FlightsConfig.Filed` lets a filed plan's callsign override the simulator's,
since the strip is what the controller and pilot both use.

## `internal/frequency`

[`channel.go`](../../internal/frequency/channel.go): `FromMHz`, `MHz`,
`Matches`. Inside the console a frequency is always `contract.FrequencyHz`, an
integer. Floating-point MHz exists only at the wire boundary.

## `internal/panel`

The console's side of the in-sim panel protocol.

- [`panel.go`](../../internal/panel/panel.go) — the action names, `Answered()`
  (the actions this console serves) and `Ports` (conversation log, plan store,
  flights, optional plan fetcher).
- [`worker.go`](../../internal/panel/worker.go) — `Worker` reads
  `plugin-panel` and answers each request with exactly one `gui_response` on
  the flight's egress stream. Unserved actions are refused by name rather than
  ignored, because a silent panel looks like a console that is not running.
- [`projector.go`](../../internal/panel/projector.go) — `Projector` reads
  telemetry through its own group and pushes `gui_event` tiles (altitude,
  radio, facility). The panel is fed by push only.

Served actions: submit typed text, the comm log, the flight plan, refresh the
flight plan, and end the flight session. A typed transmission becomes an
`turn.Completed` with `Source: typed` and an ordinal from the same
`turn.Order`, so it takes the same route as a spoken one.
Settings are the plugin's own and are not stored here.

### The rules the client imposes

`internal/panel` answers the in-sim panel. A pilot who types enters where a
transcript enters — one `stt.completed` with `Source: typed`, the same
per-flight ordinal, the radio fact the gateway stamped at ingress — and never as
a second door into a controller. Answers go back over the egress stream like
everything else bound for a pilot.

The shipped plugin has a second half and this console now terminates part of it.
Alongside telemetry and audio the same socket carries `gui_request`/
`gui_response` for the in-sim panel: actions correlated by request id,
attributed to the socket rather than to a flight ID in the frame. Seven are
answered (`panel.Answered`): a pilot typing rather than speaking, the chat
window, the SimBrief plan and its refresh, the end of the flight session, a
pressed call and the menu it is pressed from. The rest are refused by name, because a blank tab looks
exactly like a console that is not running.

Two rules the client imposes and neither is optional. It learns a console exists
only by being spoken to, so every connection opens with one pushed frame after
the aircraft's first; without it a pilot cannot use the panel until they have
spoken, which is a deadlock for the pilot typing is for. And a `gui_subscribe`
takes exactly one answer: its topics are subscription names, not actions, and a
panel that is connected but not subscribed has every control deadened.

`settings` and `save_settings` are the plugin's, not this console's. A pilot's
SimBrief ID and notification preference belong to the person in the cockpit, the
plugin config already holds the ID and sends it on the hello, and a copy here
would drift the first time that pilot flew somewhere else.

These frames are the only ones the console may nest. The client routes anything
whose type begins `gui_` to a reader that walks top-level keys properly, unlike
the substring search every other frame is subject to, so a payload full of prose
and braces cannot answer for the envelope. `make test-plugin` links the plugin's
own `gui_frames.cpp` and checks the shadowing cases rather than trusting this
paragraph. The escape rule still applies to the envelope's own strings.
