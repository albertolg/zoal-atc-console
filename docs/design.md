# ZOAL ATC console v2 design and implementation plan

Status: active migration. M1 through M10 are closed and the CIFP procedures M8
deferred are decoded. All seven controllers are implemented, what they decide
reaches the aircraft and each other, and the console can be authenticated,
measured, traced, upgraded across a fleet and killed mid-turn without losing the
pilot it was working. A pilot can now type instead of speaking, read back what
was said on a chat window, and have the plan they filed on SimBrief become the
limit and the level in their IFR clearance. What remains is listed under
"Not yet implemented".

This is the durable design brief for future implementation sessions. It records
the decisions behind the new console, the boundary between implemented and
planned behavior, and the order in which to build the remaining system.

The controller package rules are specified more narrowly in
[`architecture/controllers.md`](architecture/controllers.md). The shipped
aircraft wire constraints are recorded in
[`development/aircraft-leg.md`](development/aircraft-leg.md) and remain
authoritative until an explicitly negotiated protocol revision exists.

> This is software architecture, not approved ATC procedure. Operational policy
> and phraseology still require their own validated specifications and tests.

## Goals

1. Run one native plugin in each participating pilot's X-Plane instance.
2. Send each participant's ownship telemetry to the console fleet.
3. Transcribe each push-to-talk turn in the cockpit and send the words to the
   console fleet. The recording never leaves the aircraft.
4. Accept xPilot, PlanePals and X-Plane TCAS observations of other aircraft.
5. Distinguish connected participants from observed non-participants without
   showing the same aircraft twice.
6. Deduplicate the same third-party aircraft reported by several pilots.
7. Keep console instances stateless with respect to recoverable authority and
   world state. Live WebSockets and in-progress I/O buffers are the unavoidable
   process-local exception.
8. Use Redis for communication, ownership, transient state and coordination
   between console components.
9. Make Delivery, Ground, Tower, Departure, Approach, Center and Oceanic
   independently implemented and independently testable.
10. Preserve a deterministic whole-controller and whole-flight scenario
    harness.
11. Ship one Go codebase/binary whose components and controller roles can also
    be started and scaled separately.
12. Load and parse navigation data in the console, then share versioned parsed
    data so a new instance does not parse the source again.
13. Provide a read-only real-time dashboard for tracing component events and
    inspecting connected participants plus observed non-participant traffic.
14. Use an LLM for role-owned language judgement while keeping every clearance,
    instruction and shared-resource decision under deterministic controller
    policy.

## Architectural shape

The target is an event-driven modular monolith. Every console process runs
every component, and the components still reach each other only through Redis,
so scaling out is running more whole consoles against one Redis: each consumer
group splits its stream between them. (Component selection, `-components` and
`-controllers`, was removed on 12 November 2026.)

The command hosts `navdata`, `gateway`, `flights`, `surveillance`, `weather`,
`routing`, `controllers`, `activation`, `transmission` and `dashboard` today.
It hosts no transcription: the plugin runs whisper.cpp in the cockpit and sends
the words, and a turn that arrives as audio is refused with a reason. There is
no `whisper` build tag and no C++ toolchain in this repository any more.

```text
X-Plane plugins
      |
      v
gateway -- transcripts/telemetry --> Redis Streams
                                    |
                  +-----------------+-------------------+
                  |                 |                   |
            turn ordering    surveillance fusion      presence
                  |                 |                   |
                  +------------> routing <-------------+
                                      |
                     explicit station + role assignment
                                      |
               Delivery / Ground / Tower / Departure / ...
                                      |
                      role-owned prompt + model judgement
                                      |
                     Redis completion cache <-> Ollama
                                      |
                         deterministic role policy
                                      |
                       committed effects / outbox
                                      |
                         station-frequency arbiter
                                      |
                             aircraft downlink
```

The dashboard reads a bounded best-effort diagnostic journal mirrored from
published events and the latest canonical surveillance pictures. It never joins
an authoritative consumer group, changes controller state or participates in
delivery. Diagnostic mirroring occurs only after authoritative publication and
cannot fail or retry ATC work.

The dashboard is not the process log. Every console also writes operational
records to stdout and a bounded size-rotated JSONL file. The file includes DEBUG
records needed to explain local worker decisions that may never become shared
events. Processes sharing a filesystem use distinct log paths; rotation is
process-local and never stored in Redis.

Production must not introduce an in-process shortcut when several components
run in one binary. They should still use the same Redis-backed contracts used by
split deployments. Tests may substitute in-memory ports for deterministic
controller scenarios.

## Controller independence

The controller is the complete policy vertical slice. It owns:

- Accepted pilot transmissions and role-specific interpretation.
- Model prompt/examples and deterministic parsing rules.
- Slot validation and bounded STT-repair policy.
- Pilot-initiated deterministic decisions.
- Telemetry/world observation and initiative candidates.
- Timer and delivery-result handling.
- Phraseology and the values actually spoken.
- What a readback must contain, and what to do about one that does not.
- Handoff and coordination policy.
- Controller-private typed state.
- Its use-case catalog, unit tests and scenarios.

The controller runtime owns only mechanics:

- Loading opaque role-private state.
- Deduplicating at-least-once inputs.
- Compare-and-set state commits.
- Applying role-owned events through the role reducer.
- Publishing effects after commit.
- Selecting the module for an already explicit role assignment.

There is no shared ATC engine, global renderer, global readback switch, generic
Radar controller, `atc/common`, `atc/shared`, or role-to-role import. Combined
positions bind several independent roles to one Station; they do not merge or
delegate controller policy.

`internal/atc/readback` and `internal/atc/answer` are the two shared things
under `atc/` besides the contract, and neither is an exception to that list.
Neither is a switch and neither decides anything. Given the instruction a
controller transmitted and the transmission that came back, the first answers
correct, incorrect or unverified. Given an enumeration of facts a position holds
and a transmission it could not place, the second answers which of those facts
were asked about. The role owns everything after each answer.

It is shared because the question genuinely has no role in it. Intent
classification cannot be shared — Tower's "going around" means nothing to
Delivery, and each role hears a different list — but "does this text repeat that
text" has no vocabulary, no state and no authority. Seven packages each grew
their own version and each grew its own way of being wrong: a spoken-digit table
in five of them, a four-digit run matcher, a callsign reducer, a route parser,
and in every case the same live finding rediscovered separately — a slot the
model did not fill being read as an element the pilot did not say, so a pilot who
had just read a clearance back correctly was told to say it again.

The boundary is kept by what the package may not do. It holds no role
vocabulary, no phraseology, no state and no policy; nothing it returns is ever
spoken, because a role corrects a pilot with its own instruction and never with
the model's account of one. The architecture test names the two allowed imports
individually rather than allowing a prefix, so the next shared package is a
decision somebody makes rather than one that happens.

## Identity model

Keep these identities separate:

| Identity | Lifetime | Meaning |
|---|---|---|
| installation ID | persistent | one plugin installation/configuration |
| connection ID | one WebSocket | one socket ownership/lease epoch |
| flight ID | one resumable flight | the aggregate ATC works |
| callsign | mutable operational fact | what is spoken on frequency |
| Mode S | airframe/surveillance fact | useful correlation evidence, not always present |

The current fixed protocol identifies installations and the HA edge allocates
an aircraft ID. The target must add or derive an explicit flight-session
identity without assuming an installation is one eternal flight. Any wire
change must be additive and negotiated because existing native clients are
already shipped.

Near-term development may gate gateway access with one shared configured token,
following early v1 patterns if needed. This is temporary admission control
only; it must stay separate from installation ID, connection ID and flight ID.
Proper enrollment, revocation and per-connection credentials remain
operational-hardening work.

## Frequency, station and role

These are different facts:

- Role: Ground, Tower, Approach, and so on; owns policy.
- Station: the staffed operating position/facility.
- Frequency: the channel on which the station can address the aircraft.
- Control regime: visual, surveillance or procedural capability.

The initial source for published station, sector and frequency facts should
reuse the console-accessible X-Plane inputs already proven in v1, including
`apt.dat` frequency rows and related navdata artifacts. Those files answer
static facility data. Live staffing, combined-position selection and coverage
windows remain an explicit console-owned projection layered on top rather than
something inferred from navdata alone.

Routing must resolve an explicit role and station. It must not infer a role from
flight phase inside the controller runtime.

Frequency gates addressability, not visibility:

- A pilot transcript is routed using the radio/frequency captured for that
  audio turn.
- A controller must not direct a transmission to a flight that is not
  positively on its frequency.
- Off-frequency participants and non-participants remain in the facility world
  picture and continue to affect occupancy and conflict decisions.
- A station resolved for a role is the position the aircraft is tuned to, where
  the field publishes several for that role. The frequency is a fact about the
  pilot's radio and it decides who can talk to them, so resolving a station
  without it produces a controller that decides correctly and then cannot
  speak — which is not a visible failure, because the decision commits and only
  the transmission is missing.

  Toronto is where that was found, on a live flight. CYYZ publishes Ground
  South on 121.900, Ground North on 121.650 and Ground Center on 119.100, in
  that order, and the aircraft was on 119.100. Its transcripts were routed by
  the frequency it keyed up on and answered normally, so the frequency looked
  right; every activation that resolved its own station — coordination, a
  timer, a world change — got 121.900 instead. Tower approved a runway
  crossing, Ground built the clearance, found the aircraft unaddressable and
  said nothing, and the aeroplane sat at the hold line while 429 outcomes
  committed `aircraft_not_addressable_on_delivery_frequency`'s Ground
  equivalent. A frequency the role does not publish still falls back to the
  first published position, because a role that cannot address a pilot says so
  for itself and that is recoverable, where never being told anything is not.

- The same frequency decides which *facility* the station comes from, and it is
  asked before anything else. A non-transcript activation has three ways to
  find a station — the field the aircraft is at, the owner of the sky it is in,
  and the facility this role has been working it from — and all three answer
  with a place. Where the radio can tell two of those places apart, it does.

  A second live flight is why. An aircraft twenty-five miles east of Toronto at
  twenty-six thousand feet has Oshawa as its nearest airport, and Oshawa
  publishes a Departure position — on 133.400, which nobody was on. The field
  was asked first, so Toronto Departure's own aircraft was stationed at a field
  it was merely overflying: `OnFrequency` was false on every activation, the
  role could say nothing at all, and the handoff to Toronto Centre it was owed
  was never spoken. The aeroplane stayed on Departure's frequency for the rest
  of the flight, and the airspace lookup that would have handed it on was
  correct the whole time — it was never reached.

  Only two facilities are considered, and never a search: a frequency
  identifies a channel within a facility, so 121.9 is Ground at a few thousand
  of them, and asking the world who publishes a number would answer with
  somebody else's airport. An aircraft that has reported no frequency is left
  to the three questions, because there is nothing for the radio to decide.

The originally shipped `audio_start` did not carry frequency, so the gateway
stamps the freshest radio telemetry available at ingress, with its age and
uncertainty. The additive revision now exists: a client may send `transmit_com`
and `frequency_hz` on `audio_start`, read when the button went down, and that
capture is certain. Do not route a transcript using whatever frequency happens
to be latest when it arrives.

## Audio and STT

Transcription happens in the cockpit. The plugin owns PTT capture, runs
whisper.cpp on the pilot's own machine and sends the words. The console never
receives the recording, stores no PCM and runs no transcriber. This replaced the
original design, in which the gateway stored audio by reference and a console
STT worker transcribed it; that path is described under M3 below as history and
no longer exists in the code.

What a turn carries inside the console:

```text
turn_id
flight_id
source sequence
captured transmit COM/frequency, with its age when the client did not say
per-flight ordinal
transcript: text, confidence, word timing, no-speech flag
source: aircraft or typed
```

`internal/turn` holds a turn between the button going down and its transcript
arriving. `OpenTurns.Begin` freezes the radio on `audio_start`; `OpenTurns.Claim`
closes the turn when the `transcript` frame arrives and assigns a stable
per-flight ordinal. It holds metadata only. The ordinal is distinct from the
native source sequence so cancellation gaps or reconnect resets cannot silently
change order.

It also defines what the words arrive as (`Completed`, `Transcript`, `Word`,
`DeadLetter` and the streams they travel on); `internal/transcription` writes the
prompt the aircraft transcribes with. The gateway publishes each transcribed turn as one
`stt.completed`. The name is historical: the console completes no speech-to-text.
A transcript carries words and evidence only; it never selects an intent or
authorizes an ATC action. The assigned controller owns interpretation.

`transcription.Situation` is what the console knows about the flight keying up, and
`transcription.Prompt` writes it as whisper's initial prompt. `stt_context` sends that
prompt to the aircraft whenever it changes. It is a hint and never evidence.

A turn that arrives as audio, from a plugin that predates cockpit
transcription, is refused at once on `stt-dead-letter` with the reason and takes
no ordinal, so routing never waits behind it. Turns may still reach routing out
of order, and the routing sequencer uses the ordinal to release them to a
controller in order without holding a distributed lock.

## LLM judgement and controller authority

The LLM is a critical part of the controller path, but it is not an ATC
authority. Each role owns its model prompt, examples, output schema, parser,
confidence threshold and repair/failure behavior inside
`internal/atc/<role>`. `internal/llm` owns provider mechanics only: Ollama
HTTP or a logged-in Codex or Copilot CLI, deadlines, shared completion recovery, diagnostic events and logging. A
controller package sees only the provider-neutral `LanguageModel` contract and
never imports Ollama, Redis or event delivery.

The operational sequence is:

```text
captured transcript + role state/world facts
    -> role-owned prompt and JSON schema
    -> timeout-bounded model judgement
    -> role-owned parse/validation/confidence gate
    -> deterministic role policy
    -> authorized outcome or explicit safe response
```

Model output can classify meaning and extract bounded slots. It cannot grant a
taxi route, runway crossing, takeoff/landing clearance, altitude/heading
instruction, separation action, handoff or station reservation. Those require
controller code to validate current facts and authorize the exact effect.

Controller-host processes require the configured provider and model to
be installed and successfully warmed at startup. Calls to Ollama use JSON mode,
deterministic bounded decoding and a keep-alive suitable for the hot path.
Decoding is per task rather than global, and a task absent from that table is
sent exactly as it always was. A timeout, provider failure, invalid JSON,
unknown enum or low-confidence judgement becomes role-owned safe behavior; it
never falls back to keywords or to a generic shared controller.

Hidden reasoning is disabled everywhere but one task, and the exception is
measured rather than allowed. A bounded judge response consumed by reasoning
leaves no JSON, which is how a mayday stopped being answered once; the answering
task is the one question worth the cost, because asked which fact "how high can
we expect before the handoff" wants, the same model answers the assigned level
with reasoning and the transition altitude without it. Ollama returns `thinking`
in a field of its own, so it cannot reach a parser and is kept in the raw body
for the rotating DEBUG log. The price is latency — 17 to 75 seconds against a
judge's 1.5 to 2.4 — and it is paid where a pilot is not waiting on an open
frequency: a role stands them by and answers on a later activation. Two
operational consequences follow. The task takes its own deadline rather than the
full `-llm-timeout`, and `-llm-concurrency` at 2 means one pilot's off-procedure
question can hold half a facility's model capacity for a minute, so a facility
running this wants it raised.

Every request fingerprint covers event ID, role, task, prompt version, prompt
hash and transcript. The canonical completion is saved in Redis before the
controller proceeds, so a reclaimed delivery or another console instance can
reuse exactly the same judgement. A changed state-derived prompt receives a new
fingerprint and must be judged again. No distributed lock is held during model
work.

### Telling the model the words are a transcript

#998 put a note above the pilot's words in every role judge, the readback
check and the answer desk, saying they are a whisper transcript and what
whisper misspells, so the model would read through recognition errors. It was
measured afterwards on `qwen4:35b-a3b-q4_K_M` with `make test-model`. Sixteen
cases failed with the note, and the same sixteen were run with the prompts from
before it and with two rewordings:

| Note | Of the 16 passing |
|---|---|
| none (the prompts before #998) | 9 |
| #998: "read through misspelled or dropped words" | 0 |
| last rewording: one correction allowed, "what is missing is missing, not misheard" | 6 |

The first wording was taken as licence. "Dropped words" let the readback check
accept a taxi readback with no hold short, call a different procedure the same
one, and let Delivery read a conversation about lunch as a call. Each
rewording fixed some of those and broke others: the last one passed a
different procedure and a readback without the callsign that the old prompts
failed, and failed the runway-to-expect lookup, the lunch conversation and
Ground's damaged "ready for taxi" that they passed. Several of these cases also
flip between runs of the same prompt, so one run per wording cannot show a gain.
The note was taken back out of every prompt. `Provenance` keeps the last
wording and the history, and it is not said to any model until a wording beats
none over several runs of the whole corpus. The transcription language half of
#998 (`transcription.Language`, `stt_context`'s `language`) was not affected and stays.

### What the readback check gets wrong without any note

The prompts before #998 fail cases on this model that the corpus was written
to hold, and these are findings about the check rather than about the note.
Measured afterwards over three runs of the readback and Ground corpora, the
failures are stable rather than noise:

| Case | Want | Fails, of 3 | Why it matters |
|---|---|---|---|
| the hold short is dropped | incorrect, hold short missing | 3, **0 with the hold short rule** | the hold short is what keeps an aircraft off a runway (FAA JO 7110.65 3-7-2) |
| a follow read back without the hold short | incorrect, hold short missing | 3, **0 with the hold short rule** | a follow confers no runway authority and does not replace the hold short |
| a code hiding inside a frequency is not a readback of it | incorrect, squawk | 3, **0 with the code rule** | "128.4776" is not the code 4776 said back |
| a different procedure is a wrong readback | incorrect, procedure | 2, **0 with the procedure rule** | another procedure's name is not a bent spelling of this one |
| the hold short alone, when the route is required | incorrect, taxi route missing | 0 to 3, varying by run | Ground requires the route back |
| a level that lost a digit | incorrect | 2 to 3 | |
| the same readback, worse transcribed | correct | 3 | the climb, level, heading and vectors are all there |
| the whole route, with a taxiway name the transcriber bent | correct | 3 | "Vector" is Victor |

The first two were the dangerous direction: a readback that leaves out a hold
short, accepted, is a runway incursion the console confirmed. They are closed
by the hold short rule (`readback/hold_short.go`): a "correct" for an
instruction that said "hold short of runway" is incorrect, hold short missing,
when the pilot's words hold neither "hold" nor "short". It only ever turns
"correct" into "incorrect", so it cannot accept anything.

The code inside a frequency and the different procedure were the dangerous
direction too, and are closed the same way, from the words. The code rule
(`readback/squawk.go`): a "correct" for an instruction that said "squawk" and
a code is incorrect, squawk missing, when the pilot's words hold no form of
"squawk", "code" or "transponder" and the four digits appear nowhere outside a
frequency. The procedure rule (`readback/procedure.go`): a "correct" is
incorrect when the pilot names an arrival or departure as a name, a number and
the kind, the controller's name is nowhere in the words, and the named one is
not the controller's under the names allowance. A name being spelled in
phonetics, one with no number, and a short identifier one letter off are left
to the model. A code with a digit wrong and the controller's procedure with a
different number stay the model's to judge, as the wrong hold short does.
With both rules, over three runs, the two cases pass every time and the three
live DEANS readbacks the names rule exists for still pass. The model's own
element for a procedure is "procedure_name", so both rules and the corpus call
it "procedure".

The hold short alone, with the route required and left out, is the one
dangerous row still open. None of the rules touches it, since the hold short
is there, and the model calls it correct anywhere from none to all of three
runs. A route left out is decidable from the words too, but a route is several
names the transcriber bends, so it needs its own pass. The two rows after it
only make a pilot say it again.

Ground's corpus fails `brief_inbound_taxi`, `words_without_grounded_meaning`
and `damaged_resumed_taxi_readback_without_the_hold_short` every run and
`brief_resumed_taxi_readback` in two or three. The last of these is not the
model: it says "incorrect, hold short missing", and Ground answers "read back
hold short instructions" by its own rule (3-7-2 b), where the case still
expects the "negative" correction. They are Ground's next hardening pass.

The dashboard sees bounded `model.completed` and `model.failed` flow events
without prompt or response bodies. Redis retains the canonical response text
needed for recovery, but not the raw provider HTTP body. Full prompts,
transcripts and raw provider responses are DEBUG records in the rotating
process log; normal stdout carries only completion/failure metadata.

## Surveillance fusion

A plugin publishes observations, never final participant classification.
Its ownship report also carries callsign, ICAO aircraft type and Mode S when
X-Plane supplies them. Those participant facts remain authoritative and are
never filled from another pilot's TCAS return.

Current canonical classes:

```text
participant        linked to a fresh connected ownship report
stale_participant  linked participant whose telemetry/presence expired
non_participant    fresh observed track with no participant association
unknown            association is ambiguous or insufficient
```

Fusion order is conservative:

1. Exact valid Mode S match.
2. Stable source/network identity when available.
3. Compatible normalized callsign/type.
4. Tight spatiotemporal and altitude association.
5. Ambiguous match: do not merge; retain an `unknown` track.

Non-finite, out-of-range and null-island positions are rejected at both the
plugin extraction boundary and the console ingestion boundary. Strong identity
conflicts cannot be overridden by proximity. A matching observation may add
provenance to a participant, but participant callsign/type/Mode S always comes
from that participant's own telemetry.

Participant ownship geometry wins over another pilot's TCAS copy. Two pilots'
reports of the same third-party aircraft merge into one canonical track whose
provenance names both reporters. A failed/ambiguous merge may cost awareness or
show an extra unknown return; it must not merge two real close aircraft.

The fusion rules are pure and live in `internal/surveillance/fusion.go`. The
worker that feeds them from plugin telemetry, the Redis-backed reporter state,
canonical track aliases, participant freshness and coasting, and partitioning by
field are in the same package and its Redis adapter.

The picture is partitioned by area: a report is filed into the two-degree cell
the reporter is in and every other cell within 40 NM of it
(`surveillance/area.go`), and a controller reads the cell its aircraft is in.
It used to be the reporter's nearest airport, which put an aircraft at cruise
in no picture and gave an arrival over a small field only that field's traffic
(`docs/nearest-airport-audit.md`).

## Redis contracts

Use Redis Streams for authoritative inter-component messages. Pub/Sub may be
used only for disposable UI refreshes.

Logical streams/events will include:

```text
plugin.telemetry
stt.completed
model.completed
model.failed
world.track_changed
controller.input
controller.outcome
station.transmission
plugin.egress
delivery.result
system.dead_letter
```

Physical stream partitioning is still to be selected. Requirements:

- One consumer group per job type; instances in a group share work.
- Stable event, correlation and causation IDs.
- Schema version on every durable message.
- At-least-once delivery, therefore idempotent handlers.
- Pending-entry recovery and a dead-letter policy.
- Per-flight and per-station ordering where authority depends on it.
- One Redis (a single server, or a primary with replicas), not Redis Cluster. A
  Cluster refuses a script whose keys are in different slots. The controller state
  and ownership scripts keep their keys in one slot with a hash tag; several
  others do not (airtime, zones, timers, custody, flights, beacon codes; #1659).
  Tagging those renames their keys, so consoles of the old and new version could
  not run side by side during that rollout.

The controller state adapter atomically combines state CAS, the processed-input
inbox and the original committed outcome, and uses one Redis Cluster hash tag.

## State and authority

State has four important scopes:

| Scope | Examples |
|---|---|
| flight | identity, flight plan, current assignment, public restrictions |
| controller-private | Ground taxi scratch, Tower sequence scratch, Approach vectoring scratch |
| station | runway releases, landing/takeoff sequence, transmission arbiter |
| world | tracks, weather, navdata projections, facility configuration |

Track and presence state is implemented; weather and navdata projections are
not.

Two aircraft must agree on station state such as runway authority. A controller
must request a station-owned reservation rather than update flight and station
keys in an unsafe cross-slot transaction. If a later flight update fails,
retaining the reservation is the safe failure; reconciliation can release it.

No lock or aggregate lease may be held across STT/LLM/network work. Model work
is performed first, then the relevant state revision is reloaded and the
deterministic decision is revalidated before commit.

Controller transmissions follow an explicit delivery lifecycle:

```text
requested -> queued -> delivered
                    \-> failed / expired
```

The semantic state that assumes the pilot heard a transmission commits only on
delivery success, or uses an explicit pending-delivery state and compensation.
Do not restore arbitrary whole-session snapshots after unrelated later changes.

## Navdata

The target removes parsing/source-file transport from the plugin's operational
responsibility. A navdata component loads console-accessible sources and builds
an immutable content-addressed dataset:

```text
dataset_id = SHA-256(source manifest + nav cycle + parser version + schema version)
```

Planned loader lifecycle:

1. Acquire a build lease for the dataset ID.
2. Parse source data once.
3. Store stable-schema compressed chunks by airport/airspace/airway region.
4. Validate every chunk and manifest hash.
5. Atomically switch the active manifest only after the dataset is complete.
6. Keep the previous dataset for a rollback/grace window.
7. Let new instances read parsed chunks directly and populate disposable local
   caches without re-parsing.

Use a stable schema such as protobuf or MessagePack plus zstd, not Go `gob`.
Navdata distribution remains Redis-backed. Redis stores the active manifest and
dataset-scoped hot chunks, while each process builds disposable in-process
query caches after load. Query-time geometry and routing work should run
against local parsed chunks rather than treating Redis as the primary query
engine.

The first v2 navdata implementation should reuse the same X-Plane source set
already proven in v1 rather than inventing a new upstream feed. At minimum that
includes `apt.dat` plus the related navdata artifacts needed for frequencies,
airspace and procedures. The new console still owns central parsing, dataset
versioning and publication; the v1 repository is a source reference, not a
compatibility execution path.

An unresolved product decision is whether one centrally selected nav cycle is
authoritative or each pilot's custom X-Plane scenery/navdata must be reflected.
Until it is resolved the console takes nothing over the wire. If the answer ever
turns out to be the simulator, it arrives as a negotiated protocol revision, not
by reviving the shipped client's file transport.

## Testing strategy

1. Role unit tests: pure interpretation, decision, phraseology, readback and
   reducer tests inside `internal/atc/<role>`.
2. Controller scenarios: production Module + production runtime Runner with
   fake clock/world/provider and in-memory state.
3. Redis integration: real Redis for CAS, idempotency, consumer recovery,
   ordering, TTL and cross-instance behavior.
4. Cross-language wire golden tests: fixed native-client JSON behavior.
5. Whole-flight scenarios: multiple controller modules, transfers, timers,
   delivery success/failure and several simultaneous pilots.
6. HA/chaos: kill a gateway and a controller worker during active
   turns; verify no duplicate authority or transmission.

`make gate` is the required pre-done check: formatting, vet and all tests under
the race detector. X-Plane itself cannot be launched here; report build/test
evidence separately from in-sim verification.

## Current implementation checkpoint

Implemented on the foundation branch:

- `internal/atc/contract`: small policy/runtime boundary.
- `internal/atc/runtime`: explicit registry/host, opaque state, CAS,
  idempotency, durable committed outcomes, memory and Redis stores.
- `internal/event`: versioned transport-neutral internal envelopes.
- `internal/turn`: one pilot turn from push-to-talk to its words, the
  captured-radio evidence, per-flight turn order and the typed `stt.completed`
  evidence. It holds no audio and owns no intent logic.
- `internal/redis`: Redis Streams publication, consumer groups, acknowledgement
  and stale pending-message recovery, and turn ordinals.
- `internal/transcription`: the prompt the aircraft transcribes with; it
  transcribes nothing.
- `internal/llm`: timeout-bounded Ollama mechanics, canonical Redis-backed
  completion recovery, model flow events and debug evidence.
- `internal/web/dashboard`: the read-only board's read model: snapshot, event flow,
  positions and routes. `internal/web` serves it, with its embedded UI, on gin.
- `internal/logging`: INFO stdout plus DEBUG structured file output with bounded
  size rotation and retained backups.
- Seven explicit role modules with no role-to-role imports.
- Architecture tests enforcing controller import boundaries.
- Ground-owned prompt/examples/schema/parser, pilot policy, observation,
  phraseology, readback, coordination, state and catalog.
- Safe model-judged Ground scenarios with positive frequency gating,
  malformed/low-confidence failure behavior and no keyword fallback.
- The Ground operational vertical: contact, taxi out, taxi in, routes computed
  over the airport diagram, hold short, readback validation and correction,
  runway crossing coordinated with Tower, progressive taxi, runway-boundary
  monitoring, bounded reminders and withdrawal of an instruction the aircraft
  never received.
- The Delivery operational vertical: contact, IFR clearance and VFR departure,
  destination resolved from the identifier, the requested altitude said against
  the field's published transition altitude, departure frequency and altimeter
  taken from published data and the field's own report, a derived beacon code,
  readback validation on the code and the altitude, bounded reminders,
  withdrawal of a clearance the aircraft never received, the assigned code
  checked against the transponder, and handoff to Ground on the published
  channel.
- `internal/activation`: the timers controllers set for themselves, the
  coordination they address to each other, and the world changes they watch,
  all carried as ordinary controller inputs. Deadlines wait in Redis; who hears
  about an aircraft moving is derived from which roles have committed an
  outcome for it.
- The Center operational vertical: identification from the published boundary,
  levels bounded by that boundary and by the direction of flight, traffic
  advisories, and the handoff to whoever owns the sky next.
- The Oceanic operational vertical: position reports acknowledged, the reported
  level checked against the level the aircraft is actually at, levels bounded by
  the area, and the handoff at the edge of it. No radar contact and no traffic
  advisories, because there is no radar.
- The Approach operational vertical: radar identification by correlating the
  pilot's position report with the target, the visual approach cleared against
  the field's own weather, traffic advisories, and the handoff to Tower once the
  aircraft is cleared and inside ten miles.
- The Departure operational vertical: radar identification on check-in with the
  position it is based on, climbs bounded by the published airspace, traffic
  advisories from the fused picture, and the handoff to the centre when the
  aircraft leaves the terminal area.
- `contract.Airspace`: who owns the sky at a point, answered with the smallest
  volume containing it. `routing.Directory` implements it, so a controller and
  routing read one boundary.
- The Tower operational vertical: takeoff and landing clearances with the
  field's own wind, hold short and continue when the runway is not available,
  runway readback checked as pavement rather than as wording, a go-around for an
  arrival on short final to a runway that is not clear, the runway given back
  when the aircraft is airborne, has vacated or never heard the clearance, and
  Ground's crossing request answered.
- `contract.Runways`: the runway authority, held on the pavement rather than on
  the direction in use, taken before a clearance is spoken and given back when
  it is finished with. `internal/redis` implements it as compare-and-set with an
  expiry, so two consoles cannot clear two aircraft onto one runway and a
  console that dies holding one does not keep it.
- `contract.Airports` and `contract.Stations`: what a field is, and what another
  position at it transmits on. `routing.Directory` implements the second, so
  routing and a controller read one directory rather than two. Delivery, Ground
  and Tower all name another position's channel from it.
- A facility's own channel, where the enroute file lists many and names none.
  `atc.dat` publishes Toronto Centre as one block with one boundary and
  twenty-eight bare `FREQ` lines, so `Frequencies[0]` was the answer and it is
  arbitrary — for CZYZ it is 119.700, which `apt.dat` publishes at Hamilton,
  thirty-three miles inside that airspace, as "Toronto Terminal APP". The other
  file has the names, so `navdata.ClaimChannels` joins them at build time: a
  channel a field inside a facility's airspace publishes under a name
  identifying a different position is that position's, and `Facility.Channel`
  skips it. The name is read rather than the collision counted, because it cuts
  both ways — CYSB publishes 135.500 as "CTR Toronto" and that is the centre
  confirming itself. It is still one sector's frequency for a whole centre,
  because nothing published says where enroute sectors are; what it no longer
  does is name a channel that demonstrably belongs to somebody else.
- `contract.Sectors`: which of a role's positions works an aircraft where it is,
  at a field that publishes several. The split is in the names the field gave
  them — Toronto's Ground South, Ground North and Ground Center — so it is read
  rather than computed, by the same model the controllers use and from routing
  rather than from seven roles. It is asked only where a field publishes several
  genuinely different frequencies for a role, the aircraft's position reaches it
  as a compass point and a distance band so the answer caches per corner of a
  field, and every way it can fail answers nothing, which a role turns back into
  the first published position.
- The transponder code the simulator reports, carried through the flight
  projection to a controller. It was decoded and dropped until a controller
  assigned a code that could be checked against it.
- Airport surface diagrams behind `contract.Surfaces`, with
  runways, taxiway graph and holding positions validated at load.
- `test/scenario` reusable deterministic harness.
- `internal/frequency`, `routing`, `turn` foundation contracts.
- Pure participant promotion and third-party deduplication in surveillance.
- `cmd/console` explicit composition root with independently selectable
  controller roles, Redis-backed state and one consumer-group worker per role.
- Controller input workers validate typed messages, dead-letter poison events,
  invoke only the explicitly assigned role, publish committed outcomes and ACK
  only after publication.
- Controller state, processed input ID and original outcome commit atomically;
  a reclaimed delivery republishes the same stable outcome/effect IDs without
  rerunning policy.
- The turn path is tested against real Redis. The gateway drives the recorder,
  so a push-to-talk turn the aircraft transcribed becomes one `stt.completed`.
  The console's own transcriber, `audio.ready` and the PCM store were removed
  when transcription moved into the plugin.
- `internal/wire` carries the shipped aircraft frame contract as pure encoding
  and decoding, with the client's two parser defects handled once.
- `internal/gateway` terminates the client at `GET /plugin`, claims a fenced
  ownership lease per flight, and publishes `plugin.connected`,
  `plugin.disconnected`, `plugin.telemetry`, `stt.completed` and
  `delivery.result`. Outbound work reaches a pilot only through that flight's
  `plugin.egress` queue, on whichever instance holds the socket. A lease that
  moves on closes the socket rather than leaving two consoles able to
  transmit.
- `/dashboard` shows hosted roles, live Redis event flow—including model
  completion/failure—and Redis-backed
  surveillance pictures grouped by participant/non-participant state. The
  production fusion worker populates it from plugin telemetry and observations.

Not yet implemented:

- Separation by vectors and speed, and oceanic separation. Center, Departure
  and Approach separate the levels they assign against a shared record of
  everybody's (`contract.Levels`, 5-5-4 and 4-5-1) and alert on a predicted loss
  (2-1-6), but only vertically: vectors and speed control are not yet used as
  separation, and Oceanic's procedural separation (Chapter 8 — time and distance
  in trail, lateral by track) is not built.
- A second console instance sharing the world-change throttle. Each keeps its
  own window in memory and the window decides the event ID, so two consoles
  watching one aircraft produce one input rather than two — but two consoles
  whose clocks disagree by more than a window produce both, and the controller
  handles the second as an ordinary later observation.
- Surveillance quality as a controller fact. The fusion worker knows a broken
  traffic feed from an empty sky, and the canonical picture does not carry the
  difference, so a picture with nothing in it reads to Tower as a clear runway.
- The obstacle file. Discovered, hashed and versioned into the dataset; nothing
  decodes it. It is a different gap from the procedures: it is terrain, and what
  a radar controller actually needs to assign an altitude is a minimum vectoring
  altitude, which is in no file the simulator ships.
- Five of the panel's console actions: the flight snapshot, the traffic, the
  facility bay, the status and the debug tail, plus the pushed
  `gui_event` stream a subscribe could feed. They are refused by name rather
  than left silent. See "The GUI leg".
- Per-pilot credentials on the aircraft leg. One shared token admits everybody,
  so nothing can be issued to one pilot or revoked from one; it waits on the
  same protocol revision flight identity does.
- An accepted handoff from Tower, Ground or Delivery to a radar position, or in
  an emergency. Between the radar positions (Departure, Approach, Center,
  Oceanic) a handoff is offered, answered and only then spoken
  (docs/architecture/handoffs.md); these still tell the next role and the
  aircraft at the same moment.
- A crossing approval the pilot never heard, released back to Tower. Ground
  withdraws it on its own side and sends nothing, so the pavement stays held
  until the hold expires. The carrier exists; the coordination effect does not.

## The GUI leg

The shipped plugin has two halves and this console terminates one of them.

Alongside telemetry and audio, the same socket carries a request/response
protocol for the in-sim panel: `gui_request` with a numbered `request_id`, an
action name and an opaque payload, answered by `gui_response` with the same id,
plus `gui_subscribe` for the initial snapshots and `gui_event` for pushes nobody
asked for by id. No GUI frame carries a flight ID — a request is attributed to
the socket it arrived on, which is what makes "the browser may request my
session, not name another flight and get it" true by construction. The panel
sends twelve actions: eight reads (`flight_snapshot`, `comm_log`, `traffic`,
`flight_plan`, `facility_snapshot`, `status`, `settings`, `debug_tail`) and four
writes (`tune_radio`, `submit_text`, `refresh_flight_plan`, `save_settings`).

Until now this console answered none of them: `gui_request` was not in
`internal/wire`'s type switch, so it decoded to `Unknown`, was logged as a frame
not routed at DEBUG, and the panel waited for a response nothing would ever
write. The rewrite took the aircraft as a radio and left the aircraft as a
client, and no checkpoint said so.

Three of the twelve are now answered, and the other nine are refused by name.

### What the client's other reader allows

The GUI frames may nest, and the reason is in the client rather than in a
judgement made here. Every other outbound frame is read by a substring search
that ignores nesting, which is why they are flat and lead with `type`. A frame
whose type begins `gui_` is routed to a different reader first, and that one
walks the object's top-level keys properly and steps over a nested value whole.
So a comm log — an array of objects, prose in every one of them — is safe where
it would be unparseable anywhere else, and a payload containing
`{"error":"nope"}` cannot answer for the envelope's own error field.

That is checked against the plugin's own parser rather than described: the probe
behind `make test-plugin` links `gui_frames.cpp` now, and the shadowing cases
are tests. What still applies is the escape handling, which both readers share —
a `\uXXXX` escape becomes a literal `?` and any other unrecognised escape drops
the field — and it reaches the envelope's own strings and not the payload, which
the client forwards to the page verbatim and never parses.

### A pilot typing instead of speaking

`submit_text` is how somebody with no microphone, no quiet room or no confidence
in their phraseology uses the console at all. It is the same words by another
road, and it enters where a transcript enters and nowhere else: one
`stt.completed`, whose source says it was typed and whose provider is the pilot.

Three things travel with it, because they are what make it the same road. The
ordinal comes from the same per-flight counter a spoken turn's does, so a pilot
who types one transmission and speaks the next is answered in the order they
produced them. The radio fact is stamped by the gateway when the request
arrives, exactly as it is at push-to-talk, so a typed call is gated on the
frequency they were on when they pressed send. And the correlation is the turn,
so what they typed and the answer to it are one exchange in a trace.

The alternative — a second entrance into a controller — would mean two pilots on
one frequency, one typing and one speaking, were two systems sharing a radio,
and the console would answer them out of order. So `Completion` grew a `Source`
rather than a sibling event, and the audio checksum it required became
conditional: typed words are their own evidence and there is no recording to
checksum, so requiring one would mean inventing one.

Confidence is 1, and honestly so. Nothing transcribed these characters, so there
is no transcription to doubt — which is not the same as the controller being
sure what they meant, and the model still judges that.

### The flight plan

`refresh_flight_plan` fetches the pilot's OFP from SimBrief's public fetcher.
`internal/flightplan` owns it: the parsed subset a controller says out loud —
origin, destination, cruise altitude, aircraft type, route and its real fixes —
stored canonically per flight and fenced on filing time, so a slow instance
cannot put back a plan the pilot has replaced.

This and the weather service (#1226), which is sent only a timestamp, are what
the console fetches from the public internet, and it is worth saying why that is acceptable here when transcription deliberately is not.
A transcript is the pilot's voice and there is a local model that can do the
work. A filed flight plan is a document the pilot uploaded to a third party
themselves, and no amount of local computation produces it. What is sent is the
pilot's own SimBrief ID and nothing else — no callsign, no position, no
transcript — and `-flight-plans=false` turns it off, after which a refresh is
refused with that as the reason rather than answered emptily.

The synthetic navlog rows are dropped at parse. SimBrief writes top-of-climb,
top-of-descent and step-climb points into the route as `ltlg` entries; they are
arithmetic on a fuel burn rather than places, and clearing an aircraft direct to
one would send it somewhere that exists in nobody's database, the pilot's own
FMS included.

`contract.FlightPlans` carries it to a controller, and deliberately carries less
than the store holds: the destination, the origin, the cruise, the type and the
route string, and not the fixes' coordinates. A controller that could see them
would be a controller that could be tempted to vector along them, and vectoring
needs a minimum vectoring altitude this console still does not have.

What Delivery does with it is the point. An IFR clearance begins "cleared to" a
place, and in real ATC that place comes off the strip rather than from asking
the pilot where they are going — they already wrote it down. So a pilot who
filed is no longer asked for a destination or a cruise altitude, and the
clearance records that those elements came off a strip. That last part matters
for one word: "as filed" is real phraseology, honest when a plan was read and a
deferral to a route nobody has seen when none was, and the same words covering
two situations should not be allowed to imply the stronger one.

What the pilot says on the radio still beats what they filed. A plan is the
intention they had earlier; the radio is the one they have now.

### The chat window

A radio has no scrollback. A pilot who missed a taxi route has to ask for it
again, and asking is what a written record makes unnecessary.

`internal/panel/conversation` is that record. It is a projection and decides nothing:
every line in it was published by somebody with the authority to say it — a
transcript by whatever heard the pilot, a transmission by the controller that
committed it — and it is written from those two streams through consumer groups
of its own, so it takes no work away from routing or transmission. It is
deliberately per flight rather than per frequency: what a pilot is entitled to
see is what was said to them, and a party-line copy of somebody else's clearance
is a different feature needing a different justification.

Appending is idempotent on the entry's own ID. Every stream here delivers at
least once, and a pilot reading their clearance twice has no way to tell a
duplicate from a repetition.

### Two things that had to be discovered by running it

Both of them made the panel look like a console that was not there, and both
were mine.

**The client learns a console exists by being spoken to, and by nothing else.**
Its bridge marks itself connected when a frame arrives and refuses everything
the panel does locally until then — without asking, because refusing now beats
letting the pilot wait out a timeout to learn what the status line already says.
A console that speaks only when spoken to therefore leaves a pilot unable to
type until they have first spoken, which is a deadlock for exactly the pilot the
typing is for. So a connection now opens with one pushed frame, after the
aircraft's first, because the handshake rule forbids writing before that.

**A subscribe is one request and takes one answer.** The topics it carries are
subscription names — `flight`, `facility` — not actions, and the client settles
the subscribe on the first response bearing its id. Fanning the topics out as
actions therefore refused the subscribe, and a panel that is connected but not
subscribed is `console-unreachable`: every control on it deadened by a
stylesheet, including the save button under the SimBrief field. One bug, two
symptoms that looked unrelated.

### The pilot's own preferences are not this console's to keep

`settings` and `save_settings` were on the list of actions this console answers,
and are not any more. A SimBrief pilot ID and how somebody wants to be told ATC
spoke belong to the person in the cockpit, not to whichever facility they happen
to be talking to today — and the plugin's config file already holds the ID and
already sends it on the hello, so a console-side copy was a second answer to a
question that has one. The two would have drifted the first time that pilot flew
somewhere else.

The plugin answers both locally now, alongside the connection settings it
already answered that way, and the panel's SimBrief row is marked `local` like
the token row above it. That has a second effect worth more than the tidiness:
these keep working while the console is unreachable, which is precisely when a
pilot is fiddling with settings. Notifications never needed a round trip at all
— the plugin raises the toast — so they are applied where they are set.

What the console kept is the one thing that is genuinely its own: `hello` still
carries the ID, and the panel names it explicitly on an import, so changing it
works immediately instead of waiting for a reconnection.

### The pilot's own radio is not this console's to tune

`tune_radio` went the same way. The panel's Tune button now has the plugin
write the COM frequency dataref itself, on the simulator's main thread, and
answer at once, so tuning is the simulator doing what the pilot asked rather
than a request a console could refuse — and it works while the console is
unreachable. An out-of-band frequency or a radio other than COM1 or COM2 is
refused by the plugin, in its own words. The console never answered it, so
nothing here served it to remove; `TestTheRadioIsTheCockpitsToTune` keeps it off
`panel.Answered()`. The console's own `radio_tune` frame in `internal/wire`
stays: the plugin still honours it through the same dataref write, should a
controller ever need to set a radio.

### The ones that are refused

The flight snapshot, the traffic, the facility bay, the status and the debug
tail are projections of state this console already holds, and they
are not built. They are refused **by name**,
with the list of what this console does answer, because a blank tab looks
exactly like a console that is not running and the two need different things
done about them.

Every request is answered, including every refusal. A panel promise is settled
by a response carrying the request's own id and by nothing else, so an action
that produced silence would leave a pilot waiting forever.

## Implementation sequence

### M1 — controller foundation — complete

Land contracts, private state runtime, seven packages, Ground example, harness,
import-boundary tests, explicit composition root and design documentation.

### M2 — event fabric and controller worker — complete

- Define one versioned internal event envelope.
- Add Redis stream adapters and consumer lifecycle/recovery.
- Route typed controller inputs into `atc/runtime.Host`.
- Publish committed effects through a transactional/outbox boundary.
- Test duplicate, crash-before-ack, reclaim and poison-event handling.

### M3 — audio/STT vertical path — complete, then superseded

> This milestone is kept as history. Transcription has since moved into the
> plugin: the console receives a `transcript` frame, and the recorder's PCM
> store, the `audio.ready` event, `internal/stt.Transcriber` and the `whisper`
> build tag described below have all been removed. See "Audio and STT" above for
> what the code does now.

- Wire the new bounded recorder into the migrated gateway so completed turns
  become `audio.ready` events. (Complete.)
- Configure a production implementation behind `internal/stt.Transcriber`.
  (Complete. Local whisper.cpp behind the `whisper` build tag, as in v1: the
  audio never leaves the console, there is no per-turn cost or rate limit, and a
  facility with no internet still hears its pilots. The price is a C++
  toolchain, so a build without it hosts every other component and says it
  cannot transcribe rather than pretending to.)
- Preserve turn ordering per flight and captured frequency metadata. (The
  contiguous ordinal and immutable radio capture exist; routing release is M4.)
- Publish `stt.completed`; do not perform NLU in the STT component. (Complete.)
- Connect completed transcripts to ordered routing; there is no canned reply
  fallback. (Complete. `internal/routing` releases turns by per-flight ordinal
  and gives up on a turn that never transcribes rather than muting the pilot
  behind it.)

### M4 — assignment and frequency routing — complete

- Define staffed station/sector configuration and coverage windows. This landed
  as a JSON file of staffed positions and was deleted again in M8: the published
  data says what a position transmits on, and a facility exists where a pilot
  is, so nothing needs declaring. What survived is the validation the file
  forced: for every channel a pilot might call, exactly one role answers.
- Project fresh active-radio membership per flight. `internal/flight`, with
  connectedness read from the ownership lease rather than stored.
- Route one transcript to exactly one explicit controller role.
- Keep off-frequency aircraft in world/surveillance projections.
- Add combined Ground/Tower tests. A combined position names the role that takes
  an uncoordinated call; both roles stay independently addressable.

The outbound half landed with it, because routing that nobody can answer is not
worth having. `internal/transmission` carries a committed transmission to the
aircraft, refuses to send to a flight that has retuned, fences the frame to the
connection it was decided for, and returns the aircraft's acknowledgement to the
controller as a delivery result.

### M5 — Redis-backed surveillance/world — complete for airport-keyed facilities

- Persist participant presence and latest authoritative ownship telemetry.
  (`internal/flight`, landed with M4.)
- Add canonical track aliases, provenance, TTL/coasting and stability logs. A
  target keeps one identity as the pilots who can see it change; a participant
  that stops reporting goes stale and is then dropped rather than shown forever.
  Observation freshness is independent of reporter presence, so a live pilot
  with an unavailable traffic feed cannot keep an old target alive forever.
- Partition by facility and expose immutable `WorldView` snapshots. Routing
  hands a controller the fused picture with the aircraft's own track removed:
  it is already the ownship, and a controller scanning traffic for a conflict
  must not find the aircraft it is talking to.
- Fence reporter timestamps and picture revisions in Redis. Late work from one
  HA instance cannot replace newer telemetry or a newer facility projection.
- Two-pilot, same-third-party, networked-sim ghost and stale-participant
  scenarios, plus the broken-versus-empty traffic feed.

Pictures are partitioned by area rather than by nearest airport, so an enroute
aircraft is in the picture of the sky it is in.

### The question a role asks when it cannot place a pilot

`internal/atc/answer` is the second shared controller question and the third
entry on `allowedByControllers`. It was admitted on the argument
`internal/atc/readback` won, tested against the same criterion: it is handed an
enumeration of facts by the role and returns which keys the pilot named, so it
holds no role vocabulary — it never learns what a key means — and it authorizes
nothing, because a key is all it can return. Which facts go on the sheet, what
each one sounds like, and whether to ask at all stay in the role.

It exists because a confident `unknown` is the model reporting that the words
arrived and the request is not on that seat's list, and every role answered it
with "say again" — which says the opposite, so the pilot repeats themselves and
hears it again. Most of what is said on a real frequency between the procedural
exchanges is this.

Answering costs two transmissions and that is structural rather than a choice:
reasoning takes tens of seconds and one activation produces at most one
transmission. A role commits the stand-by with a timer whose deadline has
already passed, keeps the question in its own state, and answers on the
activation that timer produces. A pilot who has transmitted since is answered
about the newer thing instead, which `Input.PilotIsAnswering` already says.

Every answer is an advisory and never a readback, and the value is looked up by
the role rather than taken from the model: asked for a key it returns
"assigned_squawk: 7777", the value glued on, and a parser reading the number out
of that is reading a number the model wrote.

All seven roles have it, and each one's sheet is its own. Delivery reports the
clearance it issued and the field's altimeter; Ground the runway the field is
using and the route it gave; Tower the runway, the current wind and the
clearance; Departure and Center the level they assigned and the altitude the
console sees; Approach the approach it cleared and what the field is reporting;
Oceanic the level it assigned and the level the pilot last told it — and nothing
observed, because there is no radar, so an aircraft that has not reported yet is
one Oceanic can say nothing about.

Gating on a confident `unknown` alone turned out to gate on almost nothing,
which `docs/delivery.md` D49 measures: a seat's judge routes real off-procedure
talk to its `contact` or wrong-role intents instead, so those pilots got "go
ahead" or a redirect to a position with no more of an answer. Every role now
carries an `off_procedure` act and a narrowed opening call, and at Ground the
narrowing had to be said next to the worked contact example rather than only in
the intent list before it took.

#### What to do instead of "unable"

When the answer places a request on nothing the seat holds, the pilot used to
hear one fixed sentence — "unable, Ground has no information on that" — which
is true and leaves them where they were. A real controller saying unable says
who has it or what to ask for instead.

So the same activation asks a second question of the same shape
(`answer.Explain`, `ModelTaskExplain`). The role offers an enumeration of next
steps, each a key with a description: the positions that handle what the pilot
wanted (Tower for a takeoff, Ground for a push, Delivery for a clearance), the
request this seat would accept instead (taxi, a level, an approach, a position
report), and "nobody has it". The model returns one key, and the role says its
own sentence for it, with the published frequency it looks up itself — so the
rule holds that nothing the model wrote reaches a radio. A position on this
seat's own channel is the same person, and is not offered.

This one is shown the whole flight around the request: the aircraft's
telemetry (rounded, so one tick is not a new prompt), its filed
plan, and the last three exchanges before the one being explained, across every
position the flight has talked to, because how a pilot got here is usually on a
frequency they have left. `contract.Exchanges` carries the conversation record
to a controller as text, which the pilot also heard; `internal/pipeline` backs
it with the same record the chat window reads, so a replay sees what a live
console does. It is decoded as a judgement — no reasoning, small budget, a
twenty-second bound — because the pilot has already waited out one reasoning
call. Every way of not explaining, and the "nobody has it" key, is the
sentence the seat always said.

#### What the first answer is shown

The first question is shown the same three exchanges and nothing else
(`answer-v3-context`). A pilot on a real frequency refers back far more than
they name things — "what was their frequency", "confirm the last two digits",
"we only got the approach, confirm the rest" — and each points at an exchange
the answer had never seen. Which context to give it was measured rather than
argued (`TestMeasureAnswerContext`, `ZOAL_ATC_MEASURE_CONTEXT=1`): nine cases
written around what pilots refer back to, including traps where the context
could pull the answer the wrong way, and the eleven existing cases asked again
over the history they would have in a real flight. Against qwen4:35b-a3b-q4_K_M:

| Beside the question | Right | Mean per answer |
|---|---|---|
| nothing (`answer-v2`) | 16/20 | 23.7 s |
| the last three exchanges | 60/60 over three runs | 22.5 s |
| exchanges, telemetry and plan | 57/60 over three runs | 20.8 s |

Without context it took "confirm the last two digits" after a corrected squawk
for the altimeter and "say that frequency again" after "contact ground" for
Departure's. With telemetry and the plan it called "after alpha where do we
go", asked at the gate just after the taxi instruction, nobody's fact all three
times, and helped no case. So the situation is gathered once when the answer is
prepared, the answer reads only its exchanges, and the explanation after
"unable" reads all of it, where gate or hold line is what decides the next step.
None of the traps — the topic just before, a filed level that differs from the
assigned one, "are we good to go" at the line — was fallen into, and the
context cost no time.

### M5.5 — role-owned LLM judgement — complete

- Add a provider-neutral model contract without allowing controller packages to
  import provider or infrastructure code.
- Add the `internal/llm` Ollama adapter with startup model readiness/warm-up,
  timeout-bounded calls, JSON judgement mode, deterministic decoding,
  `think:false` and model keep-alive.
- Cache canonical completions in Redis before policy continues. The fingerprint
  includes the input, role, task, prompt version, prompt and transcript so HA
  retries reuse valid work without accepting a stale judgement after state or
  prompt changes.
- Keep prompt, examples, schema, parser, confidence gate and safe failure
  phraseology in Ground. The model reads a transmission and fills bounded slots;
  deterministic code alone resolves those slots against the field and produces
  the reply. M6 widened the accepted language without widening that authority.
- Emit bounded model completion/failure events into the shared dashboard flow
  and full DEBUG evidence into the rotating process log.
- Cover provider readiness/payloads, timeout, cache recovery, prompt fencing,
  cross-instance Redis arbitration, frequency-before-model gating, malformed
  output, low confidence and the no-model-authority rule.

### M6 — Ground operational vertical — complete

- Load airport/runway/surface facts through a world port. `contract.Surfaces`
  is the port, `internal/world` the file-backed implementation, and the diagram
  is a graph of parking, taxiway and holding-position nodes joined by named
  taxiway segments. The file is a stand-in: a real diagram is in the
  simulator's `apt.dat`, and M8 replaces where it comes from rather than what it
  has to satisfy. A field with no diagram is not an empty field, so Ground
  tells those pilots to stand by rather than inventing a route.
- Implement contact, taxi request, route, hold-short, runway crossing,
  progressive taxi, taxi-in, readback/correction and Tower coordination.
  Routes are the shortest walk in segments, collapsed to the taxiways a pilot
  is told to follow. The instruction stops at the first runway the route meets,
  because that pavement is not Ground's to give away.
- Add delivery failure/timeout behavior and whole-Ground scenarios. An
  instruction the aircraft never received is withdrawn rather than believed;
  a crossing clearance that did not arrive puts the hold short back.
  Readback and coordination reminders are bounded, and a bounded reminder that
  runs out leaves the aircraft where it is.
- Ground is complete only when every declared behavior has local policy or an
  explicit safe outcome. `ground.Catalog` is the inventory, and every entry it
  does not implement says why.

Two things Ground decides but nothing yet carries. It schedules its own timers
and nothing fires them, and it addresses Tower and nothing delivers it. Both
are runtime mechanics rather than controller policy: the scheduler is M9 and
Tower is M7. Until they exist, an unanswered readback leaves the hold short
standing and an unanswered crossing leaves the aircraft short of the runway,
which is the outcome those paths are designed to fail into.

Ground assigns no runway. Which runway is in use is station state belonging to
whoever owns the pavement, so a pilot who names no destination is asked for
one instead of being sent somewhere this controller guessed.

### M7 — controllers one vertical slice at a time — complete

Order: Delivery, Tower, Departure, Approach, Center, Oceanic, each finished —
interpretation, pilot policy, observations, phraseology, readback, coordination,
private state, catalog and scenarios — before the next was started. All seven
controllers now exist as complete vertical slices, and the chain from a gate to
an approach clearance runs through every one of them.

**Delivery is done.** It answers a radio check and an opening call, issues an
IFR clearance and a VFR departure, validates the readback, asks again on a
bounded timer, withdraws a clearance the aircraft never received, and hands the
pilot to Ground on the channel the field publishes. Its language is judged by
its own prompt and parser, and the model authorizes nothing: every element is
resolved against the dataset or against what Delivery itself already said.

A clearance is only as good as the facts behind each element, so this milestone
was mostly about which elements the console can honestly issue.

- The clearance limit is the destination, resolved from the identifier the
  pilot gave. Not from the name: three fields are called Toronto, and a
  clearance limit is the one element a pilot flies towards, so Delivery asks
  for the identifier rather than choosing between them.
- The route is "as filed". Nothing files a flight plan with this console and
  the CIFP procedures are undecoded, so the clearance defers to the route the
  pilot filed rather than naming one nobody has read.
- The altitude is the one the pilot asked for, bounded and checked. Which level
  is actually available is a traffic and procedure decision the console cannot
  make, so Delivery assigns none of its own; what it does own is how the number
  is said, and altitude against flight level comes from the field's published
  transition altitude rather than from the eighteen thousand that is only true
  in one part of the world.
- The departure frequency and the Ground channel are read off the published
  directory. One position published means it can be named; three Ground
  positions, as at Toronto, means the role is named and the number is not,
  because sending a pilot to the wrong one of them is worse than sending them
  to the chart.
- The altimeter setting is the field's own observation, read in the convention
  the station published it in and omitted when the report is missing, old, or
  carried no pressure. This is the first of the three things M8.5 left for the
  roles that speak them.
- The beacon code is derived from the flight rather than drawn from a pool. A
  derived code is the same on every console, survives a restart, and is not
  handed out twice to one aircraft by a recovered turn. It also means two
  aircraft can in principle derive the same code: a pool with no duplicates in
  it is a facility-wide reservation, and controller state is private to one
  flight. That is `DEL-SQUAWK-002` in the catalog rather than a footnote.

The transponder closes a loop nothing else in this console could. The simulator
has been reporting the code the aircraft is squawking on every telemetry tick,
and it was decoded and dropped exactly as the weather was; it now reaches a
controller, so the code Delivery assigned can be checked against the code the
aircraft is actually showing, and asked about once when they differ.

Delivery approves no VFR departure. It gives a code, a channel and the
altimeter, and nothing in that sentence says a pilot may leave the ground,
because the runway belongs to Tower.

Two new ports carry the facts a clearance needs: `contract.Airports` for what a
field is and what it publishes as its transition altitude, and
`contract.Stations` for what another position transmits on. The second is the
station directory the checkpoint above used to list as missing; the same
`routing.Directory` answers both routing's question and a controller's, so
there is no second answer to keep in step. Ground holds it too now, so its
handoff says "contact Tower one one eight point eight" where the field
publishes one Tower position. Where it publishes three, `contract.Sectors`
reads the names the field published them under and names the one that works the
aircraft; a field whose names carry no split gets the first published, because a
pilot given no number is the only one who cannot act on the answer.

**Tower is done.** It answers a radio check and an opening call, clears
departures for takeoff and arrivals to land, holds aircraft short and tells
arrivals to continue when it cannot, validates the readback, gives the runway
back when the aircraft is airborne or has vacated, sends departures to Departure
and arrivals to Ground, and answers the crossing request Ground has been asking
since M6. That request now has both halves: Ground asks because it owns no
pavement, and Tower answers because it does.

The runway is the whole of this milestone, and it is the first thing in this
console that one aircraft's controller can give away from under another's.

Two different questions decide every runway decision, and the mistake is to ask
only the first. Surveillance says what is on the pavement. The runway authority
says whether it has already been given to somebody. A runway can be visibly
clear and still belong to an aircraft cleared onto it four seconds ago that has
not started rolling — the console's own clearance never appears in its own
traffic picture. FAA JO 7110.65 3-9-6 and 3-10-3 separate aircraft on one runway
by what the controller issued, not by what the radar returns, and v1 learned the
same thing twice: once by recording the release at delivery commit instead of at
issue, and once by conflating the two questions in a single occupancy flag.

So `contract.Runways` is a port and not a field in anybody's private state.
Controller state is per flight, and "has somebody else got it" is not a question
a per-flight record can answer. `internal/redis` implements it as compare-and-set
on the pavement, keyed on the whole runway rather than the direction in use,
because an aircraft departing 07 and an aircraft landing 25 are on the same
concrete. The holder may re-take its own runway, so a reissued clearance and a
reclaimed turn extend one hold rather than competing with it, and every hold
carries an expiry, because a console killed holding a runway never gives it
back.

The authority is taken before the words are spoken. That is deliberate and it
has a cost worth stating: the hold is taken inside policy, before the state
commits, so a turn that takes a runway and then fails to commit leaves it held
until the hold expires. That stops a second clearance rather than allowing one,
which is the direction to be wrong in.

What Tower does not do is as considered as what it does.

- Line up and wait is not implemented. 3-9-4 requires traffic information on the
  closest arrival within six flying miles and forbids it while another aircraft
  is cleared to land on the same runway. This console has no arrival sequence to
  form either judgement from, so a departure that cannot be cleared holds short,
  which needs neither.
- Anticipated separation is not implemented. 3-9-5 allows a clearance against
  traffic that will be gone, on a judgement about a known preceding aircraft the
  controller is watching. This console forms no such expectation and waits for
  the runway to actually be clear.
- An aircraft over the runway reads as an aircraft on it. A fused track carries
  an altitude above sea level and a controller's facts carry no field elevation
  to compare it against. It holds an aircraft short, which is the safe way to be
  wrong.
- A picture with nothing in it reads as a clear runway. The fusion worker knows
  the difference between a broken traffic feed and an empty sky; the canonical
  picture does not carry it to a controller yet.

A correct readback is answered with silence, which is what a tower frequency
sounds like: the acknowledgement is the clearance not being repeated. A
go-around is the exception at the other end — an aircraft on short final to a
runway that is not clear, issued once, deliberately narrow, because a spurious
go-around is worse than a late one.

**Departure is done.** It answers a radio check, identifies a departing
aircraft on check-in and says where it sees them, climbs them when the altitude
is its to give, calls the traffic near them, and hands them to the centre when
they leave the terminal area. It is the console's first radar controller, and
what makes it one is that both of its decisions come from the surveillance
picture and the published airspace rather than from anything a pilot said.

Radar identification is the load-bearing part. FAA JO 7110.65 5-3-1 identifies a
departure by watching its target leave the runway, and that is the one method
this console can honestly satisfy: it has tracked the aircraft since the gate,
and Tower handed it over off a runway at this field. Past thirty miles that
story is not what is happening any more, so the aircraft is asked its position
instead of being told it is identified. The other 5-3-1 methods need a beacon
code this controller can match against what Delivery assigned, or a handoff from
a controller who already had the aircraft identified; neither fact travels
between roles yet, and both are catalogued rather than approximated.

A climb is refused by the boundary rather than by a number. The same question is
asked of the published airspace at the altitude requested as at the altitude
flown, and a different owner means the climb belongs to somebody this console
cannot coordinate with: "unable higher, expect higher from Montreal Center". The
handoff runs on the same fact, which is why it needs no rule about distance or
phase of flight — the smallest volume containing the aircraft is the controller
working it, and when that stops being this position the aircraft belongs to
whoever it now is. `contract.Airspace` is the port and `routing.Directory`
implements it, so the boundary a controller reads and the boundary routing
resolves a channel against are the same boundary.

Traffic advisories are the first thing in this console to use the fused picture
for something other than occupancy. Clock position, distance and altitude, as
2-1-21 words it, bounded to five miles and fifteen hundred feet, each target
called once and at most three times per aircraft, because a frequency full of
advisories buries the one that matters. What it cannot say is which way the
traffic is going: a fused track carries where an aircraft is and not where it is
heading, so the advisory stops where the data does.

What Departure does not do is the shape of the next milestone's work. It issues
no vector, because a vector is only safe if the controller knows where it is
sending the aircraft and what is in the way. It assigns no initial climb and
cannot say "climb via the SID", because the CIFP procedures are still undecoded
— and Departure is exactly the consumer M8 was waiting for before writing that
parser. The fields it would use are now known: the procedure a runway publishes,
its top altitude, and the legs between them.

**Approach is done**, and it is the slice where what the console cannot do
decided most of what it does.

An arrival cannot be identified the way a departure can: it did not just leave a
runway here. What it can be identified by is 5-3-1's other method a console can
actually satisfy — a position report that matches an observed target. So the
pilot's own words are checked against the radar picture, and the check is the
behavior: a pilot reporting fifteen miles northeast while the console sees them
four miles south has identified nothing, and answering "radar contact" would be
identifying the wrong aircraft. Only a report that matches, or no report at all,
gets one.

The approach clearance is the visual, and it is the only one this console can
issue. FAA JO 7110.65 7-4-3 asks two things: that the pilot has the airport in
sight, and that the controller has ensured the weather there is VFR — or has
told the pilot that weather is not available. Every one of those facts is
already here: the pilot's report comes over the radio, and the field's own
observation arrived from the simulator. So the clearance is issued when the
field reports a thousand-foot ceiling and three miles, issued with "weather not
available" when the console has no fresh report, and refused with the weather
that refused it when the field is below VFR. Instrument approaches are not
issued at all: every one of them names a published procedure, and the CIFP files
are still undecoded.

Descent is where this position stops, and it stops on purpose. Assigning one
means knowing the lowest altitude that is safe where the aircraft is, and
nothing in this console holds one: the simulator's data contains no minimum
vectoring altitude and the obstacle file M8 deferred would not produce one
either. So Approach assigns no altitudes and gets the pilot to the approach
clearance instead, which is what authorizes them to come down. Vectors are the
same answer for the same reason.

Sequencing is the one Tower deferred here, and Approach has to defer it too —
but the reason has changed, which is worth recording. It is not that the
position does not own the sequence; it is that a fused track says where an
aircraft is and not that it is arriving, so the console cannot tell an arrival
from an overflight. Traffic advisories work, because proximity is a fact the
picture does carry.

**Center and Oceanic finish the chain**, and between them they say something
about where this console's line is.

Center is its airspace. Identification asks whether the aircraft is inside the
boundary this position works, and an aircraft that called the wrong centre is
told who owns the sky it is actually in rather than being told it is identified
here. Levels are decided by two rules from outside the package: the published
boundary, asked at the level requested as well as the level flown, and FAA JO
7110.65 4-5-2, which puts odd thousands eastbound and even westbound. The
direction rule is applied narrowly and the narrowing is the interesting part —
above three thousand feet, below flight level four one zero, and only where true
and magnetic course could not disagree about which half of the compass the
aircraft is in, because the rule is written on magnetic and this console knows
only true. A rule applied where its inputs are ambiguous refuses levels that
are correct.

Oceanic is the position with no radar, and the code says so: nothing in it
transmits "radar contact" and there are no traffic advisories, because
separation without radar is procedural and this console does not do procedural
separation. What it does is take position reports, which is the whole of what a
procedural controller knows between one and the next — and then do the one
thing a real oceanic controller cannot: check the level the pilot just read out
against the level the simulator says the aircraft is at, and ask about it once
when they disagree.

What neither does is separate anybody. That is stated in both catalogs in the
same words, because it is the same missing thing: separation is a decision about
two aircraft at once, controller state is private to one flight, and what it
would need is the shared reservation the runway authority already is — in four
dimensions rather than on one strip of concrete.

The exchange itself is tested where neither package can reach: `test/scenario`
runs both production modules and carries the effects between them by hand, which
is what the coordination carrier will do in M9. Ground taxis an aircraft towards
25, stops it at 14 because that pavement is not Ground's, asks; Tower answers
from the runway authority and says nothing to the pilot; and Ground, which
asked, is the one that says "cross runway one four, hold short of runway two
five". With the runway already given to a departure, the same exchange ends with
the aircraft holding short. The same test file follows an aircraft the other
way: Tower clears it for takeoff, gives the runway back when it is airborne,
sends it to Departure, and Departure reads the runway out of Tower's message
without either package knowing anything about the other. A third follows one
flight through every implemented role — cleared at the gate, identified leaving
the field, climbed, handed to the centre, handed back down to the terminal
controller, cleared for the visual and returned to Tower — which is not a test
of any one controller's policy, each of which tests its own, but of whether the
vocabulary seven independent packages speak to each other in actually joins up.

### M8 — navdata dataset service — complete except procedures and obstacles

Done before M7 deliberately. Every airport diagram and station frequency the
console had was hand-typed, and the invented Ottawa in `airports.json` had two
runways where the real field has three and a threshold 800 m from the real one.
Building controllers on data like that tests the controller against the
invention rather than against the world.

The console is given the simulator's own folder with `-xplane` and reads it
directly. Nothing arrives over the aircraft socket: the shipped client still
offers navdata bodies by hash and the console still declines by silence, so
decision 1 is settled in favour of a console-accessible source an operator
controls, not a pilot's scenery folder.

`internal/navdata` implements the lifecycle the design asked for. Sources are
discovered with custom scenery ahead of Global Airports and an installed
navigation cycle ahead of shipped data, every file is hashed, and
`dataset_id = SHA-256(schema + parser + cycle + source hashes)` is computed
before anything is parsed, so two consoles agree on what they are looking at
and the second does not repeat the work. A build takes a lease, writes
immutable per-airport chunks as JSON under zstd, stores the manifest only once
every chunk it names is stored, and switches one pointer to activate. The
dataset it replaced is left in place to roll back to, and a chunk whose bytes
are not the ones the manifest describes is refused rather than decoded.

Read against a real installation: 38,890 airports, 8,104 with taxi diagrams,
25.6 MB stored, built in 4.6 seconds, reopened in 400 ms.

What apt.dat gives, and what had to be derived from it:

- Runways, taxi graph, parking, published frequencies and wind-keyed runway
  configuration flows.
- A runway's number, where the cycle has changed it. The scenery keeps the one
  it was drawn with, and the cycle's procedures and localizers are found by the
  new one, so the runway takes the cycle's and keeps the old one as
  `RunwayEnd.Former` (`docs/navigraph.md`).
- Holding positions, which the file does not contain. It says which taxi
  segments lie inside a runway's protected zone, and the hold line is painted
  where that zone begins, so a node joining a segment inside to one outside is
  a holding position. Ottawa yields seventeen, across all six runway ends.
- Controller roles, which the row code does not reliably give. X-Plane types
  tower, arrival and departure alike as 1054, and types advisory services the
  same way; v1 sent a pilot to "Winnipeg Tower 119.500" because of it. The
  published name decides and the code is only the fallback, so Ottawa's
  `1052 123150 Quebec Radio` is an advisory service and not a delivery
  controller.

Two things real data broke that the invented file had hidden. Shortest-by-
segment routed aircraft down the active runway, because runway pavement is a
legal taxi edge; Ground now looks for a way round first. And a hold-short
readback was compared by wording, so a pilot reading back "runway three two"
against an instruction worded "runway one four" was corrected for reading it
back correctly; it is now compared by pavement.

`atc.dat` turned out to be the important one. apt.dat publishes frequencies at
an airport and says nothing about the sky between airports; `atc.dat` names
every tower, terminal and centre controller, gives their frequencies, and draws
the polygons of the airspace each one owns. That is what lets a console decide
who an aircraft nowhere near an airport is talking to, and it closes most of the
airspace-partitioning gap as a side effect: a facility is no longer only the
nearest airport.

Oceanic control is in none of it. There is no airport and no radar, so no rows
exist. There are a handful of these areas, they change rarely, and they are
written into the console as a table fingerprinted by its own version, so editing
it produces a different dataset exactly as editing a file would.

Still to parse: CIFP procedures and the obstacle file. Both are discovered,
hashed and versioned into the dataset already, and land behind machinery that
does not change. `airspace.txt` is not parsed either and probably never needs to
be, because `atc.dat` already carries the boundaries with a controller attached
to each.

There is no staffing file. An earlier version of this milestone kept one, on the
argument that published data says what a position transmits on and only an
operator knows who is on duty. That was wrong for this system. A facility exists
where a pilot is: the console staffs the positions the simulator publishes for
the airport an aircraft is actually at, and for the airspace it is actually in,
and nothing has to be declared or kept in step with the charts. Routing resolves
a channel by airport first and by airspace second, so a pilot on the ground at a
field reaches that field even though a centre's airspace covers it too.

A field publishing one frequency for two roles is a combined position, one
controller working both. With nobody to declare which half answers, the earlier
link in the control chain does: somebody calling a combined ground and tower
channel wants to taxi.

A towered field that publishes no Ground position at all is a combined
position too: its tower does ground control itself (FAA JO 7210.3), and a field
with no Delivery has clearances issued by Ground, or by Tower if there is no
Ground. Routing binds the missing role to that position's channel and marks it
`CombinedWith`. Because the field never published it, it never takes a call
nobody handed; it takes the calls of pilots who were sent to it. A controller
handing an aircraft to a position on its own channel says "remain this
frequency" (7110.65 2-1-17), not "contact Ground" with nothing to tune (T38).

### M8.5 — weather — complete

The premise this milestone was written on was wrong, and finding that out was
most of the work. It assumed weather would have to be fetched from an online
service, and named the disagreement between the real world's weather and the
simulator's as the decision to make.

There is nothing to fetch and no decision to make. The shipped client already
sends the simulator's entire real-weather file, every station it knows, on
airport change and then every ten minutes; and it already sends the conditions
at the aircraft on every telemetry tick. Both were being decoded by
`internal/wire` and dropped by the gateway as frames with no consumer. The
weather a pilot is flying in was arriving over the socket the whole time.

That also settles the source question in the only way that matters on a radio.
A pilot with weather set by hand, or flying a historical date, is not in the
real world's weather, and a controller reporting conditions the pilot cannot
see is worse than one reporting none.

- The gateway publishes `weather.reported` rather than dropping the frame.
- `internal/weather` parses METAR: wind with gusts and variability, visibility
  in both metric and statute conventions, cloud layers and ceiling, vertical
  visibility, temperature, dewpoint, and the altimeter in both hectopascals and
  inches. 5,322 stations parse out of a current file, and what a station did
  not report is left unset rather than guessed: an automated station reporting
  no altimeter is a controller with no altimeter to read, and a made-up one is
  a pilot setting the wrong pressure.
- Observations are stored per station and fenced on observation time. Every
  connected aircraft sends the whole world, so the same observation arrives
  many times and older files arrive after newer ones; a late older file cannot
  undo a current one.
- Calm and variable are distinct from a direction of zero, because they are
  different facts. Every runway is into a calm wind; a variable wind names no
  direction to choose from at all.

The runway in use follows, which is what weather was needed for. The airport's
own authored flows decide first, because they encode what the facility actually
does and why, including the local reasons that have nothing to do with wind.
Only when no flow matches does the console fall back to arithmetic on the wind.
At five knots and above that is the runway most into the wind. Below five
knots, or in a calm or variable wind, the wind does not choose the runway: the
facility's calm wind runway is used (FAA JO 7110.65 3-5-1). For a field that
authors no flow, that is its longest runway, measured between its published
thresholds, at the end more into whatever wind there is. Every aircraft that
can land at the field can land on it, and it is the runway the field's
instrument approaches are built for. Before this, it was the alphabetically
first end. At Moose Jaw that was 03, a kilometre with no instrument approach,
beside 11L/29R at 2.6 km with an ILS at each end. A field that reports nothing
still has no runway in use: a calm wind runway is chosen in a calm, not in a
silence.
With no observation and no matching flow it chooses nothing, because a runway
chosen from no information is worse than none: the pilot reads it back and acts
on it.

What is still not built on top of it: an ATIS. Of the three things this
milestone left for the roles that speak them, altimeter settings in clearances
arrived with Delivery in M7 and the runway in use arrived after M9.

### M9 — component convergence — complete

The aircraft leg was pulled forward out of order, because until it existed no
pilot could reach the console at all. `internal/wire` and `internal/gateway`
implement the fixed native-client contract, connection ownership with a fencing
epoch, and outbound delivery through a per-flight egress queue, on the event
fabric rather than by restoring the removed console tree. `cmd/console` hosts
gateway, controllers and dashboard.

**The activation component is done**, and with it the largest gap between what
this console decided and what a pilot experienced.

Seven controllers scheduled timers, addressed each other and asked to watch the
world. Nothing carried any of it. A crossing Ground asked Tower for reached
nobody and the aircraft held short forever; a runway Tower gave an aircraft was
never given back, because nothing told Tower it was airborne, so a single-runway
field blocked itself for the length of a hold; and a readback nobody made was
never asked about again. Every one of those behaviors was tested and none of
them ran.

`internal/activation` is the mechanics for all three, and they live in one
package because they are one capability with one hard part. Firing a timer,
delivering a coordination effect and reporting a world change all need what a
transcript needs — which flight, which station, and what that controller can see
— and assembling it from the flight projection, the position directory and the
fused picture is most of the work in each.

- Coordination is carried by following the same committed-outcome streams the
  transmission worker reads, with its own consumer group. What it takes from
  them is not what goes to a pilot but what the controller asked to happen next.
  Nothing reads the payload: it belongs to the two roles that agreed on its
  shape.
- Timers wait in Redis, because the console that set one is not necessarily the
  one running when it comes due. Rescheduling replaces rather than adds, since
  a controller resetting its readback timer means "this one, later". A due timer
  is left in place until the input it produced is published, so a console that
  dies in between fires it again — with the same event ID, which the controller
  runtime already deduplicates.
- World changes are position reports, throttled. Every telemetry frame would be
  five controller turns a second for a picture that has barely changed, so one
  window is one input, and the window is also the event ID: two consoles
  watching one aircraft produce the same input rather than two.

Who hears about an aircraft moving is derived rather than declared. A role that
has committed an outcome for this flight is a role with state about it; a role
that never has has nothing to observe. The record comes from the outcomes the
carrier is already reading.

**The cross-language golden tests are done**, and they earned their keep on the
first run.

Everything this repository believed about the aircraft's hand-written JSON
parser was secondhand: read once, written down in `internal/wire`, and asserted
about the shape of the documents the encoder produces. `make test-plugin`
compiles the plugin's own source — `json_util.cpp` for the parsing,
`telemetry_frame.cpp` and `notification.cpp` for the frames the console sends —
behind a small probe, feeds it what `wire.Encode` produced, and asks what it
made of it. It is behind a build tag for the same reason the transcriber is: it
needs a C++ toolchain and a source tree that is not this one, and `make gate`
stays the untagged build.

The tests pin the encoder's reason for existing: a taxi instruction with an
ampersand and angle brackets in it comes back word for word, and the same reply
through `encoding/json`'s default marshaller comes back as "taxi via A ? B
?hold short? runway 07". Three characters of a clearance, gone, demonstrated
rather than described.

And one thing this repository had wrong. The rule was "field order is
load-bearing, because the search ignores nesting *and string boundaries*". The
first half is right: a nested object's key does answer for the envelope's, which
is why every outbound frame is flat. The second half is not. The search wants a
bare `"key"`, and JSON puts a backslash before every quote inside a value, so a
clearance that quotes a key back at a pilot cannot shadow anything — the parser
says so, and now a test says so. Free text still goes last, because one ordering
rule is easier to keep than two, but the reason recorded for it is now the true
one.

With that, M9 is complete.

Two navdata parsers are also outstanding from M8, deferred rather than
forgotten. Both are already discovered, hashed and versioned into the dataset,
so they are additional chunk kinds behind machinery that does not change.

- CIFP procedures, one file per airport in ARINC 424 style: SIDs, STARs and
  approaches with their legs, altitude and speed constraints. There are 16,802
  of these files in a current installation. Nothing can consume a procedure
  until Departure and Approach exist, and writing the parser against no consumer
  is how a parser ends up decoding the fields somebody guessed would matter.
  It belongs with the first of those roles in M7.
- The obstacle file, a fixed-width digital obstacle file of about 80 MB. It
  matters for terrain and obstacle clearance when a controller starts issuing
  vectors and altitudes, which is Approach, so it belongs with the same work.

`airspace.txt` is deliberately not on this list. `atc.dat` already carries the
same boundaries with a controller attached to each, and a second answer to a
question already answered is a second answer to keep in step.

### CIFP procedures — complete

M8 deferred this parser deliberately: "writing the parser against no consumer is
how a parser ends up decoding the fields somebody guessed would matter". With
Departure and Approach built, the consumer existed and the question had an
answer, so what is decoded is what a controller says and nothing else — the
procedure's identity, the runways it serves, the transitions on and off it, and
for a departure the altitude it publishes to climb to. Every leg, path
termination, navaid reference, arc radius and vertical angle stays in the file.

Read against a current installation: 16,799 procedure files, 111 MB, parsed in
about a second into 90,621 procedures across 6,812 airports. Nine and a half
thousand of those files contain no procedure at all — a runway record and
nothing else — which is why the count of airports with procedures is a sixth of
the file count rather than all of it.

Three things the real data settled that reading the format description would
not have:

- The type of an approach is in its own column, not in its name. A circling
  VOR/DME approach is identified `VDMA` and typed `D`, and the console had been
  about to read the `V`. Everywhere else the two agree, which is exactly how a
  wrong assumption survives a spot check.
- A procedure variant is written both ways in one installation: Ottawa publishes
  `R07-Y` and New York publishes `R04LY`. Both have to parse, or half the RNAV
  approaches at a major field lose their runway.
- `ALL` in the runway column means every runway the field has, which is how most
  European arrivals are published. Read as a fix name it produces a transition
  called ALL and an arrival that serves nothing.

The payoff is `APP-IAP-001`: Approach clears an instrument approach the field
actually publishes, and refuses one it does not by naming what it has. Nothing
about that is a judgement — the ILS to 07 exists or it does not, read out of the
same data the pilot's charts came from — which is why it is issuable where a
descent still is not.

`ParserVersion` moves to v2 and the chunk schema to 2, so a console holding the
old dataset rebuilds rather than serving airports that have no procedures in
them.

### The runway in use — complete

The last of the three things M8.5 left for the roles that speak them, and the
one a pilot met on every single flight: Ground asked a departure to say a
destination it could have known, and Tower asked which runway at any field with
more than one.

`internal/weather` had chosen the runway since M8.5 — the airport's own authored
flows first, because they encode what the facility actually does, and arithmetic
on the wind only when no flow matches. Nothing read it. `contract.Configuration`
is the port that carries it to a controller, and it is computed where it is
asked for rather than stored: both halves already are, the flows in the dataset
and the observation in the weather store, so two consoles reading the same pair
choose the same runway.

It is a facility fact and deliberately not any one controller's. The field is
using 25 whether the aircraft asking is taxiing, departing or arriving, and
Ground reading it is not Ground choosing it — which is the whole of why
`GND-TAXI-005` could close. That entry used to say the runway in use "is station
state that belongs to whoever owns the runway, and this controller will not
invent it". Both halves still hold; what changed is that the field now publishes
an answer, so nothing has to be invented.

Three things it does not do. What the pilot says still wins, because the
configuration answers a question nobody asked rather than one they did. An
arrival is not taxied to the departure runway, because an aircraft asking for a
stand is not asking for one. And a field whose flows and weather say nothing
still gets the question, because there is nothing published to send anybody to.

### M10 — operational hardening — complete

WSS/authentication, dashboard authorization, Redis HA failure policy, metrics,
tracing, dead letters, schema rollout, load tests, model capacity/priority and
chaos recovery.

**Authorization is done, on both legs.** The aircraft's is a bearer token the
shipped plugin already sends on the upgrade, so requiring it changed nothing
about the protocol. The dashboard's is new: it shows every transcript, position
and clearance the facility can see and had none at all, and both documents
describing it said to bind it somewhere trusted — which is advice a console can
follow itself. It now takes a credential a browser can carry for a page, its
assets and its event stream, which means an HTTP basic password, and the console
refuses to serve the dashboard on anything but loopback without one.

**A failing component no longer takes the console down.** Every worker here
reads or writes shared state, and shared state goes away: Redis restarts, a
network blips, a consumer group is trimmed under a reader. Until now the first
such error stopped the process, including the gateway — whose sockets are the
one thing in this system that cannot be recovered by starting again somewhere
else. Dropping every pilot in a facility because a projection could not reach
Redis for a second is the wrong trade. Components are supervised and restarted
with a capped backoff, a run that lasts a minute resets it, and what is failing
right now is reported on `/healthz` with how many times in a row it has failed.

What is deliberately still fatal is the listener. A port already in use is a
mistake to fix rather than a condition to retry through, and a console nobody
can reach is not serving anybody.

**Metrics are done, and they count nothing.** What an operator needs to know
about a console is not how many things it has ever done; it is whether work is
piling up somewhere and whether anything has been refused outright. Both are
already written down. Every hop in this system is a Redis stream with a consumer
group on it, so queue depth, unacknowledged work and how far a reader has fallen
behind are facts Redis holds — no counter has to be threaded through a worker to
find them out, and none can drift from what actually happened.

`/metrics` renders them in the Prometheus text format, by hand, because the
alternative is a dependency for four metric families. It reports every stream in
the system rather than the ones this instance reads: a queue nobody on this
console is taking work from is exactly where a fleet's work goes missing. Dead
letters are reported even at zero, because an empty stream and an unwatched one
look identical from a missing metric, and that is the number to alert on. Where
the dashboard has a credential, this takes the same one: the stream names alone
say which facilities a fleet is working.

**Dead letters can be read.** The metric says how many messages the console
refused, which is the number to alert on and useless for doing anything about
it; `/v1/dead-letters` is the other half. The payload is passed through whole
rather than summarised, because the shape of a dead letter belongs to whichever
worker refused the message and this endpoint has no business knowing them all.
It found seven on the machine it was written on, all of them "audio: blob not
found" — turns recorded by a console that was not hosting transcription, whose
PCM aged out before anything read it. That is the console explaining itself,
which is what the whole surface is for.

**One pilot's turn has one identifier.** Keying up produces an audio turn, a
transcript, an assignment, a judgement, a decision, a transmission and an
acknowledgement: seven events on six streams and, in a split deployment, six
processes. Each hop already recorded the message that caused it, which answers
"what produced this" and not "what happened to the call at 14:32" — the only
question anybody actually asks.

The turn is that identifier. It is stamped where the audio turn is published,
because that is where a pilot's exchange begins, and every hop below copies it
rather than starting one of its own; `Envelope.Trace` is the whole mechanism and
the eight places that used to assemble the two IDs by hand now call it. Work
that no message caused — a timer firing, an aircraft moving — becomes the start
of its own chain instead of joining nothing.

Two hops needed more than copying. Routing holds a transcript back until the
pilot's earlier turns have been released, so it has the turn rather than the
envelope it arrived in; the turn is the correlation, so the chain survives the
wait. And the aircraft acknowledges a transmission by generation and knows
nothing else, so the transmission ledger — the one thing that already remembers
what generation N was — carries the turn across, and the pilot's readback
rejoins its own exchange.

`/v1/trace?id=` reads it back out of the diagnostic journal, oldest first, with
the elapsed time on each hop because where the seconds went is the usual
complaint. It reads the journal rather than the authoritative streams and takes
no consumer group: following a turn must never take work away from a worker
trying to finish it.

**A schema change is not rolled out, it is constrained.** Consoles upgrade one
at a time, so two versions read the same streams for the length of every
deployment. A version negotiation would not help — the entries are already in
the stream. What makes it safe is a rule about what a change may be. Adding a
field keeps the version, because every payload decodes into a struct that
ignores what it does not know and no consumer may require a field its
predecessor did not send. Removing or repurposing one is not a version bump
either: it is a new stream, so the old and new consumers do not compete for
entries half of them cannot read, and the old stream drains after the rollout
rather than during it.

That leaves the version doing one job, which is catching the mistake. A message
from a version this build does not know is refused rather than guessed at, and
the refusal now says which of two things happened, because "an instance here is
older than the fleet" and "this message is corrupt" call for opposite responses.
The two places that used to drop such a message in silence — a position report
and a delivery acknowledgement — now say so: an aircraft quietly missing from a
controller's traffic is the worst possible way to learn a fleet is running two
versions.

**The model has a bound, and real pilots go first.** Ollama serves one machine's GPU, and
a bank of aircraft keying up together is exactly when a controller most needs an
answer. Calls are bounded by `-llm-concurrency`, and a turn that waits is
covered by the same deadline as the call it is waiting for, so a queue that is
too long degrades to the controller's own "say again" rather than to a pilot
holding a radio in silence. There was no priority while every model call was
a pilot waiting to be answered. Now the console flies aircraft of its own, their
calls never take the last slot and wait behind any real pilot's
(`architecture/pilot-priority.md`).

**TLS is supported here and also belongs in front.** Both are true, and the
earlier draft of this section only had room for the second. A fleet behind a
load balancer terminates TLS there and these processes speak plaintext on a
private network, which is the deployment the components were shaped for. A
single console on a machine somebody else can reach has nothing in front of it,
and telling that operator to install a reverse proxy before their pilots can
connect safely is advice rather than a console — `-tls-cert`/`-tls-key` is the
same fifteen lines either way. Half a pair is refused rather than quietly
serving plaintext, the banner names the scheme that will actually connect, and
an aircraft credential served without TLS off loopback gets one line of doubt at
startup rather than a refusal, because behind a proxy it is exactly right and
the console cannot see what is in front of it. (`-tls-cert`/`-tls-key` were
removed on 12 November 2026: the console now always serves plaintext, and TLS
is terminated in front of it.)

**Failure is tested by causing it.** Nothing in production fails cleanly: a
console is killed by a deploy or a machine, in the middle of somebody waiting
for an answer on the radio. So the controller working a pilot is killed between
reading their transcript and acknowledging it, and the replacement — joining the
group afterwards with nothing handed over, finding only a pending entry in Redis
— still answers them, once. A second aircraft drops mid-transmission and the
facility does not notice. Both run against real Redis in the ordinary gate,
because they are correctness rather than performance.

Load is the one measurement that is not: `make test-load` puts twenty aircraft
on one frequency, has them all key up at once, and reports how long each waited.
It is behind a build tag because it is bounded by whatever machine runs it, and
it deliberately fixes transcription and the language model — what it measures is
the fabric between them. The assertion is not a latency budget, which would be a
claim about the machine; it is that nobody was left unanswered, which is the
failure this whole path exists to avoid and the one that only appears under
load. A hundred flights answered in 256ms on the machine it was written on.

One thing this milestone named and did not finish. The aircraft leg takes one
shared configured token, which is what the section on flight identity above
calls "temporary admission control": every pilot at a facility presents the same
string, so a credential cannot be issued to one of them or taken back from one
of them, and rotating it disconnects everybody. Proper enrollment, revocation
and per-connection credentials were listed there as operational-hardening work
and remain undone. They wait on the same additive protocol revision that flight
identity does — a console cannot issue a per-pilot credential to a client that
has no identity to issue it against — which is why this is recorded here rather
than built now.

Otherwise M10 is closed.

## Definition of done for one controller

A controller is complete only when:

- All behavior and private state live under its own role package.
- It imports no other controller or infrastructure adapter.
- Every declared input has deterministic behavior or an explicit safe outcome.
- Its accepted language, validation and repair bounds are local.
- Pilot, world, timer, coordination and delivery paths are covered.
- Phraseology and readback values are local and tested.
- Unsupported/off-map cases are catalogued and safe.
- Delivery failure cannot advance state as though the pilot heard the reply.
- Replaying a duplicate input produces no duplicate effect.
- Scenarios run through the production Module and runtime Runner.
- No compatibility fallback reaches a shared ATC engine.

## Decisions still required

1. Settled in M8. The console reads an installation an operator points it at
   with `-xplane`, and takes nothing over the wire. Whether one central cycle is
   authoritative for a fleet, or each console may be pointed at a different
   installation, is now an operational choice rather than an architectural one:
   the dataset ID makes a disagreement visible instead of silent.
2. Exact additive native protocol revision for flight identity and PTT radio
   metadata.
3. Retention requirements for audit/replay evidence. The deployment target is
   settled: one Redis, not Redis Cluster (see the stream requirements above).
4. Proposed 2 November 2026: controller memory per position rather than per
   role, so Wuhan Center and Kunming Center are two people who have never
   shared a notepad. See `docs/architecture/positions.md`. Workers stay per
   role; a position's record for a flight is retired by facts about that
   flight, never by where any other pilot is flying.
