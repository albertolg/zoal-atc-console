# Self-contained controller architecture

`cmd/console` is the only service and the composition root: every process
hosts every component, and scaling out is running more consoles against one
Redis. Even in one process the components communicate through the same
Redis-backed event contracts a split deployment uses. Its aircraft-facing
policy is seven independent controller modules:

```text
Delivery -> Ground -> Tower -> Departure -> Center -> Approach -> Tower -> Ground
                                      \-> Oceanic -> Center -/
```

This document defines code ownership, not operating procedure.

## The controller is the vertical slice

A controller owns all policy needed to process one of its turns:

```text
transcript / world fact / timer / coordination / delivery result
    -> controller-owned prompt/schema and model judgement
    -> controller-owned validation/confidence gate
    -> controller deterministic decision
    -> controller phraseology and readback contract
    -> controller domain events and effects
```

The runtime loads opaque controller-private state, invokes the module, reduces
its events, commits with compare-and-set and idempotency, and only then publishes
effects. It never chooses an ATC response.

Each role lives under `internal/atc/<role>`. A normal Ground change is confined
to `internal/atc/ground`, including its tests. A role may import
`internal/atc/contract`, `internal/atc/readback`, `internal/atc/answer` and
`internal/geo`, and nothing else from this repository: not another controller, not Redis, not a
WebSocket package and not the shipped wire protocol. The architecture test lists
those four imports by name rather than by prefix, so admitting a fifth is a
decision rather than an accident.

`internal/atc/readback` compares the instruction a controller transmitted
against the transmission that came back and returns correct, incorrect or
unverified. Every role keeps its own `readback.go`, which is where the policy
stayed: what to say, what to reissue, which timer to set, which event to record,
and what a facility requires back regardless of the words. Delivery's is the
largest — a wrong element is corrected by saying that element, a missing one is
asked for and bounded — and it is still Delivery's.

`internal/atc/answer` is the third of the shared packages, admitted
on the same argument. Given an enumeration of the facts a seat holds and a
transmission, it answers which of those keys the pilot asked about, or honestly
none — it never learns what a key means, and a key is all it can return, so
the question authorizes nothing. When the pilot's request is on no intent list,
which is most of what a real frequency carries, the role looks the value up by
key and says it in its own words. `answer.Explain` asks the same question of
the seat's next steps when nothing was asked about and returns a key the role
says its own sentence for; `answer.Desk` keeps the stand-by bookkeeping every
seat repeated word for word: the question held, the timer that brings it back,
the one wait for a newer transmission, and the answer held back one activation.
Everything after the answer stays in the role's own files.

The open tier is the one exception, and it is not a key. When a question lands
on nothing in the catalogue and the explanation chose `answer.LookItUp`,
`answer.Open` runs a tool-calling conversation over the role's own read-only
tools and the model writes one sentence — the one place a shared package's
words can reach a radio. It is spoken only if `answer.Grounded` passes it:
a tool found something in that conversation, every number in it came back from
one, no number is
written in words, there is no instruction or clearance word in it, it names no
aircraft, and it is at most 25 words. A sentence that fails is not repaired;
the pilot hears the "unable" they would have heard without the tier. The tier
is gated by `-open-lookups` (`ZOAL_ATC_OPEN_LOOKUPS`), and only a role that
supplies tools can reach it — Center is the first.
`docs/architecture/lookups.md` is its design.

## Package tree

Every package below is implemented.

```text
cmd/console/               the only service and composition root; every
                           process hosts every component

internal/
  activation/              timers, coordination and world changes as controller
                           inputs
  aipilot/                 the pilot and cockpit of an aircraft the console
                           flies itself, and how it moves (motion/)
  aircraft/                published aircraft-type facts: wake categories,
                           wingspans
  airline/                 published operator facts: telephony designators and
                           their countries
  atc/
    contract/              controller vocabulary and interface, and the
                           mechanics every seat shares
    readback/              did the pilot say back what they were told
    answer/                which fact the pilot asked for, and the stand-by desk
    runtime/               state, idempotency, registry and role workers
    roles/                 which ports each role is handed
    delivery/ ground/ tower/ departure/ approach/ center/ oceanic/
  atis/                    the terminal information a field broadcasts, and its
                           letter
  event/                   versioned envelopes, the stream port and the worker
                           loop
  fleet/                   the aircraft this console flies: the day's timetable
  flight/                  who is flying, and what channel they are tuned to
  flightplan/              the route a pilot filed, as a fact about the flight
  frequency/               canonical channels only
  gateway/                 the aircraft leg: sockets, ownership, ingress, egress
  geo/                     a place, and the arithmetic between two
  guidance/                the taxi route a position cleared, carried to a
                           cockpit that lights it
  llm/                     Ollama and the coding-agent CLIs; recoverable
                           model-call mechanics, never policy
  logging/                 stdout and rotating structured process logs
  navdata/                 the simulator's data as a versioned dataset
  panel/                   the in-sim panel's answers: typed turns, the log, the
                           plan, and the record of what was said (conversation/)
  pipeline/                starts the components a turn crosses
  recording/               every flight session on disk as it was flown
  redis/                   shared-state and Redis Streams adapters
  routing/                 explicit station/role/frequency resolution
  runwayinuse/             which runway a field is using, decided once
  surveillance/            the canonical world picture, per area
  terrain/                 the ground, and the lowest altitude over it
  timetable/               the recorded day of airline flights the fleet flies
  traffic/                 what a cockpit that draws traffic is sent
  transcription/           the prompt a cockpit transcribes with
  transmission/            an authorized transmission onto the right radio
  turn/                    one pilot turn, from the button going down to its
                           words
  weather/                 the observations the simulator reports
  web/                     the HTTP surface on gin: route table, model, view,
                           controller, and the board's read model (dashboard/)
  wire/                    the shipped aircraft frame contract, pure

test/
  exploration/             every state a flight can reach by button, and the
                           dead ends among them
  flightreplay/            a recorded flight flown through a whole console again
  redistest/               isolated real-Redis test namespaces
  scenario/                reusable controller harness
```

There is no `shared`, `common`, `utils`, generic Radar controller or shared ATC
engine. Five of the seven work radar or procedural traffic and four of them
compute a clock position from an ownship heading; each has its own copy, because
the alternative is one package every controller depends on and the first change
to it is a change to all of them. Combined stations bind several roles to one station; they do not merge
role implementations.

## State ownership

Shared flight state is deliberately small: identity, flight plan, current
assignment and public coordination restrictions. Each controller stores typed
private state under its own schema and Redis key. Another controller cannot
decode it.

Controllers coordinate through explicit events. A receiving controller never
reads the outgoing controller's scratch state.

## Frequency and surveillance

Frequency is an addressability gate. A controller may transmit to a flight only
when the captured transmission or fresh radio state matches its staffed station.

It is not a surveillance gate. An off-frequency participant remains in the
world picture and may continue to occupy a runway or conflict with an aircraft
the controller can address.

## Activation

A controller is woken by a pilot's voice, and by three things that are not one:
a timer it set for itself, a coordination effect another role addressed to it,
and a change in the world it watches. `internal/activation` carries all three,
and each becomes exactly what a transcript becomes — one `contract.Input` on
that role's stream.

Nothing there decides anything. It reads committed outcomes for the timers and
coordination in them, fires deadlines when they pass, throttles position reports
into world changes, and assembles the flight, station and picture each input
carries. The payload of a coordination effect is never read: it belongs to the
two roles that agreed on its shape.

## Runtime guarantees

- Inputs have stable event IDs and are processed at least once.
- Controller state commits atomically with the processed-input inbox.
- Duplicate delivery never reruns policy; recovery may republish the same
  stable effect ID for downstream idempotency.
- State revisions use compare-and-set; stale decisions do not commit.
- Effects are publishable only after state commits.
- Timers, coordination and world changes are delivered at least once, with
  event IDs stable enough that a repeat is deduplicated by the same inbox that
  deduplicates a replayed transcript.
- Role assignment is explicit. Runtime code never infers a role from flight
  phase or a generic radar category.
- Model output may interpret a pilot transmission but never authorizes a
  clearance or shared-resource reservation.

## Ports

A controller holds read-only ports for facts it speaks or reasons from, never an
adapter:

- `contract.Surfaces` — one airport's movement area as a graph.
- `contract.Airports` — what a field is called, where it is, and the transition
  altitude it publishes.
- `contract.Runways` — who has the pavement. It is a port rather than anybody's
  private state because private state is per flight and this is the one question
  a per-flight record cannot answer: whether somebody else already has it. The
  hold is taken before a clearance is spoken, keyed on the whole pavement so 07
  and 25 are one runway — and parallels are never one, each end keeping its
  letter — extendable only by its holder, and expiring on its own so a console
  that dies holding a runway does not keep it. The place a departure lines up
  and waits in is held the same way, under its own key:
  `contract.LineUpSpot`.
- `contract.Stations` — the positions a facility publishes, so a role can name
  another role's channel. `routing.Directory` implements it, so routing's answer
  and a controller's are the same answer. It is not how a call is assigned:
  that assignment is routing's and it is explicit. `contract.Sectors` is the
  companion question for a field publishing several positions for one role:
  which of them works an aircraft where it is.
- `contract.Weather` — a station's own observation, absent rather than fair when
  nothing has reported.
- `contract.Airspace` — who owns the sky at a point, answered with the smallest
  volume containing it. It is how a radar controller knows whether a climb is
  its to give and when an aircraft has left its airspace, without reading phase
  of flight or distance from the field. `contract.Jurisdictions` is the
  companion for the overlapping files the published data contains: every
  position whose volume holds a point, so a position hands an aircraft on only
  once none of them is its own.
- `contract.Configuration` — the runway in use and the departure frequency the
  field publishes for it, a facility fact decided once and recorded, so Ground
  and Tower read the same answer instead of each deciding.
- `contract.Levels` — the level every aircraft has been assigned, recorded by
  whoever assigned it: separation is a decision about two aircraft at once and
  every controller decides for one.
- `contract.BeaconCodes` — the transponder code pool, console-wide because a
  code must be unique among the aircraft one radar sees, and leased so a dead
  console does not keep one.
- `contract.Strips` — the clearance record per flight: what the aircraft is
  cleared to do, written by the role that issues clearances and read by
  anybody, carrying nothing about how the conversation went.
- `contract.FlightPlans` — the route a pilot filed, as a fact about the flight.
- `contract.ATIS` — the terminal information a field broadcasts, and its letter.
- `contract.Exchanges` — the last exchanges of one flight, across every
  position it has talked to, which the answer and explanation questions are
  shown.
- `contract.LanguageModel` — judgement, never authority.

The full list is the interfaces in `internal/atc/contract`; `internal/atc/roles`
is the one wiring production and replay share, naming which of them each role is
handed.

## Harness

`test/scenario` invokes the production controller module and runtime runner
against an in-memory store and fake clock. Controller scenarios live with the
controller. Redis integration tests separately prove cross-instance state,
deduplication and revision conflicts against real Redis.

An exchange between two controllers belongs to neither package, so it is tested
in `test/scenario` itself: both production modules, with the coordination
effects carried between them by hand, mirroring what `internal/activation`
delivers in production. `test/exploration` walks every state a flight can
reach by button, until no new state appears (`docs/architecture/exploration.md`).

All seven are implemented vertical slices. What each one does is not restated
here, because restatement is what goes stale. Delivery's and
Ground's `use_cases.go` record their use cases, with the finding that named
each one not implemented and the milestone that closes it or `deferred`, and
their tests hold the two together; the other five record it in their hardening
logs. Either way nothing falls through to a shared canned controller.
The checkpoint in `docs/design.md` and the per-role hardening logs —
`docs/delivery.md` and siblings, `docs/oceanic.md` among them — carry the same
record as it is flown.

Each owns its prompt, examples, output schema and the rules its reply is read
by (`contract.ActRules`); the runtime supplies
provider-neutral ports and nothing else. Invalid or low-confidence output
receives that role's own safe phraseology, and model output never authorizes an
ATC effect: every slot is resolved against published data or against what the
controller itself already said before anything is transmitted.

A runway is the clearest case, and the exchange now has both halves. Ground has
no authority over pavement, so the only path from a hold short to a crossing
leaves the package as a coordination effect addressed to Tower, and an approval
Ground did not ask for cannot move an aircraft. Tower answers it from the runway
authority and the traffic picture, and never transmits to that pilot: they are on
Ground's frequency, and Ground does the talking. Delivery is the same shape from
the third side — it approves no VFR departure, because leaving the ground needs
a runway that is not its to give.

Neither package knows anything about the other's implementation. What they share
is the shape of the message and the name of the pavement, both of which belong to
the exchange rather than to either controller.
