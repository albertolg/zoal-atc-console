# Controllers

Everything under `internal/atc`, plus the two packages that serve it:
`internal/llm` and `test/scenario`.

The design rationale is in
[`../architecture/controllers.md`](../architecture/controllers.md). This page
explains how the code is laid out and how one controller turn executes.

## The shape

```text
            contract.Input
                  │
        ┌─────────▼──────────┐
        │   atc/runtime      │   loads state, dedupes, commits, publishes
        │  Worker → Runner   │
        └─────────┬──────────┘
                  │ Module.Handle(Turn)            Module.Reduce(state, events)
        ┌─────────▼──────────┐
        │   atc/<role>       │   judge → policy → phraseology → Outcome
        └──┬──────┬──────┬───┘
           │      │      │
   LanguageModel  │   read-only and authority ports
   (model)        │   (Stations, Surfaces, Runways, Strips, ...)
        atc/readback, atc/answer, geo
```

## `internal/atc/contract`

The vocabulary a controller and the runtime share, the ports a controller reads
the world through, and the mechanics every seat does the same way. It holds no
role vocabulary and authorizes nothing. Its one internal import is `geo`, a
place and the arithmetic between two places; every other package may import
contract. Its package comment
([`doc.go`](../../internal/atc/contract/doc.go)) indexes the files by subject.

### The controller interface

[`controller.go`](../../internal/atc/contract/controller.go):

```go
type Module interface {
    Definition() Definition
    InitialState() json.RawMessage
    Handle(context.Context, Turn) (Outcome, error)
    Reduce(json.RawMessage, []DomainEvent) (json.RawMessage, error)
}
```

- `Definition` names the role, its state schema version and the input kinds it
  subscribes to.
- `Handle` receives a `Turn` (the input, the role's serialized private state
  and its version) and returns an `Outcome`. It must not mutate anything
  except through authority ports.
- `Reduce` folds the outcome's domain events into the next state. State is
  opaque JSON to everything but the owning role.

### Input

[`input.go`](../../internal/atc/contract/input.go). An `Input` has exactly one
kind-specific payload:

| Kind | Payload | Produced by |
| --- | --- | --- |
| `pilot_transcript` | `Transcript` (text, confidence, turn ID, ordinal) | `routing` |
| `world_changed` | `WorldEvent` (`position_report`, `runway_changed`, `session_ended`) | `activation` |
| `timer_fired` | `TimerEvent` (ID, kind, `ArmedAtTurn`) | `activation` |
| `coordination` | `CoordinationEvent` (kind, from, to, payload) | `activation` |
| `delivery_result` | `DeliveryResult` (transmission ID, delivered, reason) | `transmission` |
| `aircraft_reading` | `AircraftReading` (the datarefs a controller asked for) | `transmission` |
| `menu_wanted` | none; the runtime answers it from the role's menu | `routing` |

Every input also carries:

- `Flight` (`FlightView`, `flight.go`): ID, callsign, the frequency for this turn, and
  `TurnsCaptured`.
- `Station` (`StationView`, `station.go`): the resolved position, with ID, facility, name,
  role, frequency and `CombinedWith`.
- `World` (`WorldView`): ownship state (`AircraftState`, `aircraft.go`), nearby
  tracks and surveillance health.
- `OccurredAt` (when it happened) and `ReceivedAt` (when the decision is being
  taken, stamped by the runtime). Deadlines are measured from `Input.Since()`.

Helpers a role uses often: `OnFrequency()` (the addressability gate),
`PilotIsAnswering(workedThrough)` (has the aircraft transmitted since the turn
this role last worked), and `AircraftState.ReadoutFt` (pressure altitude at
flight levels).

### Outcome

[`outcome.go`](../../internal/atc/contract/outcome.go):

| Field | Meaning |
| --- | --- |
| `Events` | Role-namespaced `DomainEvent`s (`ground.taxi_issued`). The only way state changes. |
| `Transmission` | At most one radio transmission: ID, role, station, frequency, category, text, `RequiresReadback`. |
| `Timers` | `TimerChange`s to schedule or cancel. |
| `Coordination` | `CoordinationEffect`s addressed to another role. A handoff names the station the pilot was told to contact. |
| `NoActionReason` | Required when the outcome is otherwise empty. |

`Outcome.Validate(role)` rejects a foreign event prefix, a transmission for
another role, and an empty outcome with no stated reason.

### Ports

The remaining files define the facts and shared authority a role may be
handed. A role holds only the ports its `Dependencies` struct declares.

Read-only facts:

| Port | File | Answers |
| --- | --- | --- |
| `LanguageModel` | `model.go` | Runs one `ModelRequest`. Tasks: `judge`, `readback`, `answer`, `sector`, `generate`. |
| `Stations` | `stations.go` | The published channel of a role at a facility. |
| `Sectors` | `sectors.go` | Which of a field's several positions for a role works an aircraft where it is. |
| `Airspace`, `Jurisdictions`, `TerminalAreas` | `airspace.go` | Who owns the sky at a point; every position whose volume contains it; whether a point is in an airport's terminal area. |
| `Airports` | `airport.go` | Airport facts: position, elevation, transition altitude, runways, procedures. |
| `Surfaces` | `surface.go` | The taxi diagram a route is computed over. |
| `Fixes` | `fix.go` | A named point's position, nearest a reference. |
| `Declination` | `variation.go` | Magnetic variation at a point. |
| `Weather` | `weather.go` | The latest observation for a station. |
| `Configuration` | `configuration.go` | The runway in use and its departure frequency. |
| `ATIS` | `atis.go` | The current broadcast and letter. |
| `FlightPlans` | `flightplan.go` | What the pilot filed. |
| `WakeCategories`, `AircraftSizes` | `wake.go`, `aircraft_size.go` | Published type facts. |
| `Telephony` | `telephony.go` | An operator's radio name. |

Shared authority (questions about more than one aircraft, so they cannot live
in one flight's private state):

| Port | File | Guards |
| --- | --- | --- |
| `Runways` | `runway.go` | A hold on a whole runway pavement, taken before a clearance is spoken. |
| `Levels` | `level.go` | The level assigned to each aircraft, for separation in the air. |
| `LandingOrder` | `landing_order.go` | The arrivals cleared to each runway of a field, so no position turns one in beside another's. |
| `BeaconCodes` | `beacon.go` | The console-wide pool of transponder codes. |
| `SurfaceZones` | `zone.go` | Pavement already given to a taxi route. |
| `Stands` | `stand.go` | Gates held for arrivals. |
| `Strips` | `strip.go` | The public clearance record: one `Strip` per flight, written by the issuing role, read by later ones. |

All authority holds are leases with an expiry.

### The import rule

[`architecture_test.go`](../../internal/atc/contract/architecture_test.go)
lists by name the internal packages a role may import: `atc/contract`,
`atc/readback`, `atc/answer` and `geo`. Adding another is a deliberate
decision, not a refactor.

### The mechanics every seat shares

The same shape covers the mechanics every seat repeated word for word, and
they live in `atc/contract` beside the vocabulary they are about. How a
written fact is said where every seat says it the same way (`RadioCallsign`,
`SpokenDigits`, `FrequencyHz.Spoken`, how long the voice takes to say a
sentence), the `Recorder` a role embeds to assemble one activation's outcome,
`HandoffDesk` for what an offer's record holds and which answer is stale,
`LandingFields` for which airport an aircraft in an emergency named or the
nearest that can take it, `ReadActs` for reading a judgement into the acts of
one transmission by the role's own `ActRules` (its intents, their ranking, its
gate, the intents a broken reply must never lose), `Choose` for a menu item
that opens a list of values, and `Phrasebook`. So do the first aircraft a level
would come too close to (`OthersAirborne`, `Separation.FirstOf`), the field a
position works or why it cannot be looked up (`AirportOf`, `SurfaceOf`), a
position's published name as it is said (`StationView.SpokenName`), the first
point on a filed route (`FirstRouteFix`), asking the model again when its reply
cannot be read (`InvokeReadable`), and a role's private state written and read
back (`EncodeState`, `DecodeState`); the minimum, the horizon and what is done
about any of it are the role's. The place itself and the
arithmetic between two places are `internal/geo`, which every controller may
import. Each role
keeps a `phrasebook.txt` of the sentences it says that carry no instruction
("roger", "stand by", "say again", the "good day" after a frequency) with
other ways to say them, and with `VariedPhrasing` on, as the console runs, one
is chosen by the transmission's ID, never at random, so a reclaimed turn, a
replay and a test hear the same words. Only whole sentences match, what a
placeholder captured is carried across untouched, and an alternative holding a
number, in digits or in words, is refused when the book is read: no
alternative can change a value a pilot acts on. The words are written ahead of
time and reviewed, never generated on the radio. The test for putting
something there is the one the shared questions pass: it holds no role
vocabulary, it authorizes nothing, and it hands back a value or a verdict for
the role to act on. A level, a runway and a taxiway sound different by seat and
by country and stay in each role's phraseology; so does everything a pilot
hears. A shared object that has to call a role's policy on its own schedule is
the engine this rewrite refuses.

### Has the pilot spoken since?

A deadline about the pilot asks one shared question before it fires: has the
aircraft transmitted since this clock was set? `FlightView.TurnsCaptured`
counts the transmissions the console has taken in, advanced by the flight
projection when the transcript arrives rather than when a controller has
understood it, because the seconds between those two are what this exists for —
a pilot who read a taxi instruction back twelve seconds into a twenty-six second
window was reminded to read it back at fourteen, with their answer still inside
the model.
It is a count and not a clock: "they have spoken since I told them" stays true
forever once they have. The mark to compare it against is `ArmedAtTurn` on the
timer, and the runtime stamps that rather than the roles, because seven
controllers copying one number off one field is seven chances to forget. It
stamps the turns the role has worked through rather than the turns captured, so
a readback still inside the model when a reminder re-arms is still the pilot
answering. When the deadline fires the mark is raised to whatever the role
has worked through by then, so a turn that landed and was not the answer stops
counting at once. What a role does about a turn in flight is still its own, and every
one of them restarts the clock and says nothing rather than spending a reminder.
The window itself opens when the transmission has played in the cockpit, not
when the role decided it: every role restarts its readback clock on the
delivery result, and again when it answers a readback it could not verify with
"say again".

### What a role shows besides its replies

A pilot can also call by pressing a button the controller offered
(`docs/architecture/pilot-menu.md`). Each role implements `contract.Menus`: a
ranked projection of its state, published by the runtime on its own
`controller-menu` stream after every turn and on `InputMenuWanted`, never on the
outcome stream, and pushed to the cockpit as `gui_event` `pilot_menu`. A press
is the panel's `pilot_call`, entering as a typed turn does with `Source: menu`
and the key on `Transcript.Selection`. A role whose menu still offers the key
takes it as the act with no model, and the readback item's key is the
instruction's fingerprint, which `readback.Check` answers `correct` with no
model. There is no mode: speaking still works everywhere, and `-llm-url=none`
starts a console whose every model call answers `contract.ErrModelAbsent`.

A position can also say what it intends next (`contract.Planners`): a
`contract.Plan` of placed marks and lines read from its state after every turn,
the way a menu is. The runtime keeps only the newest per flight and position
(`redis.PlanStore`, `WorkerConfig.Plans`), never on the outcome stream, and an
empty plan removes the last. It decides nothing and goes nowhere near the
aircraft; the dashboard draws it beside the track. Center plans its top of
descent and the crossing or descend-via restriction it meets, Approach the
downwind end, base and join it is vectoring an arrival round, and Departure
where its vector ends and the fix it then sends the aircraft to. Each is the
same geometry the role acts on, placed by the role.

A taxi route the pilot has read back is lit in the cockpit, "follow the greens"
(`docs/architecture/taxi-guidance.md`, #1041). Ground implements
`contract.Guides`, a projection of its state the way a menu is: the route along
`Path` to the hold short, which carries the stop bar, and nothing while the
aircraft is Tower's, held behind traffic or done. The runtime publishes it on
`controller-guidance` after every turn, empty included, because that is how
lights go out, and `internal/guidance` sends it as a `taxi_route` frame only to
a client that declared `taxi_route_v1`, so the console's own AI cockpits get
nothing. The plugin decides how much to light and where the aircraft is on it;
the frame names the scenery the route was drawn from (`Surface.Scenery`) and the
pilot's setting decides whether other scenery still gets lights.

### Whose words: the standard and the callsign

A position works to its own state's air traffic order, never the FAA's by
default. `contract.StandardOf` reads the field's published country: `faa` for
the US, `canada`, `uk` for CAP 413, `icao` for every other named country, and
unknown for a blank one, which keeps the wording a role has always used. What
each role says under a standard stays in the role. A frequency is "decimal"
under ICAO and the UK, a level is "climb to flight level one two zero" or
"descend to four thousand feet" (and in the UK "climb flight level eight zero"),
identification is "identified", and wind carries its degrees and knots. A centre
has no airport record, so the station carries its state: navdata gives each
facility the country most of the airports under its boundary publish, never one
read off its identifier, the oceanic table names each area's, and routing copies
it onto `StationView.Country`, which is what Center and Oceanic say their words
under. `docs/national-standards.md` is the audit and what remains.

A callsign is said the way it is said on the radio, not the way it is written
(FAA JO 7110.65 2-4-20). `contract.Telephony` answers an operator's published
radio name from FAA JO 7340.2 Chapter 3, embedded in `internal/airline` and
regenerated by `scripts/fetch-7340-2.sh` because ICAO's own Doc 8585 is not
public. Every role says DAL141 as "Delta one forty-one" through
`contract.RadioCallsign` and spells anything that is not a designator — AC21 is
"Alfa Charlie two one" — while strips, coordination and events keep the written
callsign. Ground and Delivery accept "Delta 141" as DAL141 because the table
says so, and the runtime's check that every transmission names its aircraft
reads the spoken form back.

## `internal/atc/runtime`

Mechanics shared by all seven roles. No policy.

| File | Contents |
| --- | --- |
| [`registry.go`](../../internal/atc/runtime/registry.go) | `Registry`: the explicit roster of modules, assembled in `cmd/console`. No init-time registration. |
| [`host.go`](../../internal/atc/runtime/host.go) | `Host.Execute` selects the module by `input.Station.Role`. It never infers a role. |
| [`state.go`](../../internal/atc/runtime/state.go) | `StateRef`, `Snapshot`, `CommitRequest`, `StateStore`, and `MemoryStateStore` for tests. |
| [`runner.go`](../../internal/atc/runtime/runner.go) | `Runner.Execute`: one turn from load to commit. |
| [`worker.go`](../../internal/atc/runtime/worker.go) | `Worker`: one consumer-group worker per role, and `Process`, one input from claim to acknowledgement; dead letters. |
| [`streams.go`](../../internal/atc/runtime/streams.go) | The names of a role's streams, and `InputStreamFor`, which picks between its two. |
| [`lanes.go`](../../internal/atc/runtime/lanes.go) | One flight's inputs in order, different flights' side by side. |
| [`order.go`](../../internal/atc/runtime/order.go) | The same order held across consoles. |
| [`outcome_event.go`](../../internal/atc/runtime/outcome_event.go) | The committed outcome as it goes on the outcome stream. |
| `menu.go`, `plan.go`, `guidance.go` | What a role shows besides its replies, published after every turn. |
| [`callsign.go`](../../internal/atc/runtime/callsign.go) | Recognising a spoken callsign in a transmission. |

### One turn in `Runner.Execute`

1. Validate the module definition and the input; check the role matches and
   subscribes to this kind.
2. Build the `StateRef`: flight, role, and (for a positional role) the
   station ID. Every role is positional in `cmd/console`, so Wuhan Center and
   Kunming Center keep separate memory of one flight.
3. `LoadTurn(eventID)`: if this input was already committed, return the stored
   outcome with `Duplicate: true`. Policy and the model do not run again.
4. `Load` the snapshot. Version 0 starts from `module.InitialState()`.
5. If a timer fired and the role has worked later turns since it was armed,
   raise the timer's `ArmedAtTurn` to the worked-through mark.
6. `module.Handle(turn)`.
7. `outcome.Validate(role)`, then `addressed`: a transmission must contain the
   aircraft's callsign, written or as spoken, or the turn fails.
8. `stampTurn`: record on each new timer how many pilot turns the role had
   worked through.
9. `module.Reduce(state, outcome.Events)`.
10. `Commit` with compare-and-set on the version. A turn with no events and
    identical state is recorded without consuming a version.

`CommitStatus` is `Applied`, `Duplicate` or `Conflict`. A conflict returns
`ErrStateConflict`.

### The worker

- Two per role, each with its own claim: one reads
  `controller-input-<role>-pilot` (flights real pilots fly), the other
  `controller-input-<role>` (aircraft the console flies). Both use group
  `controller-workers-<role>`. `InputStreamFor` picks the stream by flight.
- **Lanes.** Entries are grouped by flight. One flight's inputs run strictly
  in order; different flights run concurrently, up to `MaxInFlight` (64)
  claimed entries. A slow model call for one pilot does not block others.
- **Claim renewal.** While an entry is held, its claim is renewed every third
  of `ClaimIdle` (30 s), so a long model call is not reclaimed by another
  console.
- **Conflicts.** `decide` retries a conflicting turn up to `CommitAttempts`
  (3). If it still loses, the entry is left unacknowledged and returns by
  stale reclaim.
- **Publish then acknowledge.** The outcome goes to
  `controller-outcome-<role>` with ID `<input>:outcome`, then the input is
  acknowledged. Consumers deduplicate on that ID.
- **Session end** addressed to a role with no position is fanned out to every
  position holding a record of the flight (`everyPosition`).
- **Invalid input** is dead-lettered to `controller-dead-letter-<role>` and
  acknowledged.

### Two streams, lanes and order across consoles

Controllers implement the small interface in `internal/atc/contract`. The
runtime loads opaque private state, invokes an already-selected role, validates
role-owned events, reduces state and commits with compare-and-set and input
deduplication. State, processed input ID and the original outcome commit
atomically. Effects are exposed only after commit; reclaimed inputs republish
the same stable effect IDs without rerunning policy.
Each role has two input streams and two workers: `controller-input-<role>-pilot`
for flights real pilots fly, and `controller-input-<role>` for the console's own
aircraft (`docs/architecture/pilot-priority.md`). `runtime.InputStreamFor` picks
by flight and every producer asks it, so one flight's inputs are always on one
stream. On 6 December, with one stream, AI aircraft waiting on a provider that
was timing out held Tower's whole claim, and a real pilot's button press at
Bristol was decided 588 seconds later. The model keeps the same rule: AI calls
never take a console's last slot, and a real pilot waiting goes next
(`llm/capacity.go`). Whose call it is travels in the context, marked by the
runtime (`contract.ForSimulated`), so no role says.
A role's worker decides one flight's inputs in order and different flights'
side by side, so the reasoning call one pilot is waiting on holds up nobody
else on that position. A run of position reports waiting in one flight's lane is
decided as its newest, because each is a snapshot; nothing else is skipped or
reordered. Into Montreal Centre two AI aircraft's reports, piled behind a slow
decision, held 60 of the 64 inputs a console may claim and left a pilot's
check-in six minutes deep.
The order holds across consoles too. A consumer group hands a flight's
consecutive inputs to whichever console reads next, so before deciding one a
console asks the group's pending list whether another console still holds an
earlier input of the same flight, and waits while it does (`runtime/order.go`).
A console that stops hands what it had not finished back to the group at once
rather than sitting on it for the claim window, and a console waiting behind an
input its holder has stopped renewing takes that input itself, past its own
full claim: on 2 December two consoles held 64 inputs each behind two a
rolled-over console had released, and Approach and Center answered nobody for
ten minutes.

## `internal/llm`

Provider and reliability mechanics for language-model calls. No prompts live
here.

- [`provider.go`](../../internal/llm/provider.go) — the `Provider`,
  `Conversant` and `Cache` ports.
- [`backend.go`](../../internal/llm/backend.go) — `Open` starts the configured
  provider and waits until it has answered once.
- [`ollama.go`](../../internal/llm/ollama.go) — the Ollama HTTP adapter.
  `Ready` verifies and warms the model at startup. Decoding is deterministic
  and JSON-bounded; hidden reasoning is disabled for every task except
  `answer` and `lookup`.
- [`cli.go`](../../internal/llm/cli.go) — the same port over a coding agent's
  command line, with [`codex.go`](../../internal/llm/codex.go) and
  [`copilot.go`](../../internal/llm/copilot.go) for what differs between them.
- [`service.go`](../../internal/llm/service.go) — `Service` implements
  `contract.LanguageModel`.

`Service.Invoke` does the following:

1. Fingerprints the request: role, task, prompt version, prompt and
   transcript.
2. Returns the cached completion from Redis if one exists. A replayed input on
   another console therefore does not call the provider again, while a changed
   prompt does.
3. Waits for one of `-llm-concurrency` slots, bounded by the same deadline as
   the call. A real pilot's call goes before any for an aircraft the console
   flies, and those never take the last slot (`capacity.go`).
4. Calls the provider with a deadline: 55 s for `judge`, `readback` and
   `sector`; the long timeout for `answer` only.
5. Stores the canonical result before returning.
6. Publishes a bounded `model.completed` or `model.failed` event to
   `model-calls`. Prompts and raw replies go only to the DEBUG log.

### Codex and Copilot

`-llm-provider codex` or `copilot` asks a CLI installed and logged in on this
machine instead of Ollama. Everything above the provider is the same: prompts,
parsers, gates, deadlines, slots, cache and events. `-llm-model` is the CLI's
own name for a model, and without one it uses its default.

```sh
make run LLM_PROVIDER=codex
make run LLM_PROVIDER=copilot LLM_MODEL=gpt-6-luna
make compare-models MODELS=codex/gpt-6-luna,copilot,qwen4:35b-a3b-q4_K_M
make test-model LLM_PROVIDER=codex
```

Each call is one process: the prompt goes in on stdin, and the reply is read
from the JSON events it prints. What differs from Ollama:

- **The prompts leave the machine**, to OpenAI or GitHub, on the account that
  is logged in, and count against its limits.
- **Its tools are taken away.** Both programs are agents with a shell, and the
  prompt holds whatever a pilot said. Codex in its read-only sandbox read a
  file outside its directory because a prompt asked it to. `codexTools` and
  `--available-tools=` remove them, and a reply whose events show a tool was
  used is refused whatever it says. A Codex release that renames one of those
  features fails at startup and names it.
- **The person's own setup is left out**: `config.toml`, plugins, MCP servers,
  instructions and saved sessions. One thing cannot be: Codex reads a global
  `~/.codex/AGENTS.md` from beside the login. The model is told it is about
  other work.
- **There is no temperature, seed or token budget.** The same prompt may be
  answered differently twice, and only the deadline bounds a call. Reasoning
  is an effort: low for a judgement, medium for `answer` and `lookup`. A model
  that takes no effort setting is asked without one.
- **A conversation with tools is written out** as one prompt, a JSON object a
  turn, and a tool call comes back as an object
  ([`conversation.go`](../../internal/llm/conversation.go)).
- **Nothing is kept loaded**, so the warmer does not run.

It runs where the login is, so `make dev` refuses it: a container has neither
program nor account. A console on the host that shares Redis with containers
still running shares their turns too, and those go to the model the containers
were given, so stop their consoles first. Copilot's login is in the system
keychain; where there is none, set `COPILOT_GITHUB_TOKEN`.

Measured on 12 December 2026, one run each: the twenty recorded prompts of
`make compare-models`, and the sixteen questions of the open tier
(`TestTheOpenTierAgainstTheRealModel`), where the model has to call the
console's tools and not answer from memory.

| Model | Prompts read right | p50 / max | Open tier | Mean |
| --- | --- | --- | --- | --- |
| `codex`, its default | 18 of 20 | 2.9 / 4.7 s | 15 of 16 | 6.5 s |
| `codex/gpt-6-luna` | 19 of 20 | 3.4 / 9.5 s | not run | |
| `copilot`, its default (`claude-haiku-4.5`) | 18 of 20 | 6.1 / 17.6 s | 15 of 16 | 13.6 s |
| `copilot/mai-code-2-flash` | 19 of 20 | 3.3 / 5.6 s | 9 of 16 | 4.4 s |

`mai-code-2-flash` answers without looking things up, and once named a centre
it had not asked about (#1411). Such an answer is refused now, so with a model
like it most open questions are answered "unable". The
roles' own corpora (`make test-model`) have not been put to either CLI.

### What the model is for, and what it is not

The LLM is operational, not a future placeholder. `internal/llm` provides the
Ollama transport, deadlines, Redis-backed canonical completion recovery,
diagnostic events and logs. Controller packages reach it only through
`contract.LanguageModel`.

Model judgement extracts meaning and slots. Deterministic controller code is
the only authority for the exact phraseology, clearance, instruction,
coordination or shared-resource reservation. Invalid, low-confidence, failed or
timed-out model output must become a role-owned safe outcome such as “say
again,” never an inferred clearance.

Every controller owns its own prompt, examples, JSON output schema, the
intents it accepts and how it ranks them, its confidence gate and its safe
failure behavior for deciding what a pilot meant. The reading itself is
`contract.ReadActs`, which applies the role's `ActRules` and decides nothing:
it was the same code in all seven, and had begun to drift. Do
not create a global NLU prompt, intent registry, keyword fallback or shared
response generator. Ground's implementation is in
`internal/atc/ground/judge.go`.

Controller-host startup requires and warms the configured model. Requests are
timeout bounded and fingerprinted by input, role, task, prompt version, prompt
and transcript. Redis stores the canonical result before policy continues, so
HA recovery does not call the provider again for the same judgement; a changed
prompt/state does. The dashboard receives bounded completion/failure metadata.
Prompts, transcript text and raw provider replies belong only in the rotating
DEBUG log.

`internal/llm` calls Ollama, with deterministic bounded JSON decoding, or a
logged-in Codex or Copilot CLI (`cli.go`), caches canonical completions in Redis
across instances, and emits bounded `model.completed`/`model.failed` diagnostic
events. `llm.Warmer` keeps the model loaded while a real pilot is connected: a
pilot calling by button asks it nothing, and after half an hour the next call, a
mayday, waited ten seconds for it to load (#1388).

### Why no prompt says the words are a transcript

No prompt tells the model the pilot's words are a speech-to-text transcript,
and that is measured rather than overlooked. `contract.Transcript.Provenance`
writes the note (and `Transcript.Typed`, from the panel, says a turn was
typed), but put above the words in every role judge, the readback check and
the answer desk it made the corpora worse: told the recogniser drops words,
the readback check accepted a taxi readback with no hold short. Three
wordings were run and none beat the prompts without it, which already read
whisper-damaged transcripts because the corpora are full of them. A note goes
back into a prompt only with several runs per case against the whole corpus;
`docs/design.md` has the numbers.

## `internal/atc/readback`

One shared question: did the pilot say back what they were told?

- [`readback.go`](../../internal/atc/readback/readback.go) — `Check(ctx,
  Request)` returns a `Verdict` whose `Result` is `Correct`, `Incorrect` or
  `Unverified`. `Required(category)` says whether a transmission category
  needs a readback.
- [`prompt.go`](../../internal/atc/readback/prompt.go) — the one shared
  prompt, and [`parse.go`](../../internal/atc/readback/parse.go) its reply.
- [`numbers.go`](../../internal/atc/readback/numbers.go) — the numbers in what
  was said, as numerals.
- `level.go`, `squawk.go`, `procedure.go`, `hold_short.go` — the places the
  check second-guesses the model.
- [`names.go`](../../internal/atc/readback/names.go) — tolerance for a spoken
  procedure name that the transcriber bent.

A failed, timed-out or low-confidence model call is `Unverified`, never
`Incorrect`. Use `Verdict.Correct()`; do not test for "not incorrect". What
happens after the verdict (the correction, the reissue, the timer, the event)
is in each role's own `readback.go`. Nothing the check returns is spoken.

## `internal/atc/answer`

The second shared question: of the facts this position holds, which did the
pilot ask for?

- [`answer.go`](../../internal/atc/answer/answer.go) — `Ask(ctx, Request)`
  takes a list of `Fact`s (a key plus detail) and the transmission, and
  returns the keys that were asked about, or `Unanswered`.
- `prompt.go`, `parse.go` — the prompt and the reply parser.
- `questions.go` — `Questions`, the question buttons a role offers from its
  sheet and its own `Askable` list, and `Holds`.

It returns only keys the role offered. The role looks the value up by key and
phrases it, so no model-written value reaches a radio. This is the one task
allowed to reason and it takes tens of seconds, so a role says "stand by" and
answers on a later activation.

## The seven role packages

`delivery`, `ground`, `tower`, `departure`, `approach`, `center`, `oceanic`.
Each is self-contained and follows the same file conventions. Not every role
has every file, and `docs/style.md` lists the ones all seven have.

| File | Holds |
| --- | --- |
| `module.go` | `Dependencies` (the ports it takes), `New`, `Definition`, `Handle`, `Reduce`, timer and coordination kind constants, and the dispatch on `Input.Kind`. |
| `judge.go` | The role's intent list and ranking, its LLM prompt and examples, and the `actRules` its reply is read by. |
| `pilot.go` | Policy for a pilot transcript, after the intent is known. |
| `observe.go` | Reaction to `world_changed`: the aircraft moved, or the session ended. |
| `readback.go` | What the role does with a readback verdict, and its readback timer. |
| `coordination.go` | Coordination it sends and how it handles coordination it receives. |
| `menu.go` | The calls a pilot can make by button. |
| `answer.go`, `explain.go`, `questions.go` | The role's fact sheet for `atc/answer`, how each fact is said, the next steps it can name, and the questions held for a later activation. |
| `phraseology.go` | The exact words. Only deterministic code builds a transmission. |
| `messages.go`, `phrasebook.go` | The role's sentences in each language (`messages/`), and other ways to say the ones that instruct nothing. |
| `state.go` | The private `State` struct, every domain-event payload, and `apply`, the reducer. |
| `use_cases.go` | Delivery and Ground only. `UseCases()`: the role's use cases with status and the findings they trace to, which its tests check against its document. |
| `emergency.go` | Emergency handling. |
| `handoff.go` | Departure, Approach and Center: giving the aircraft to the next position. |

Role-specific files carry that role's domain, one subject to a file:

- Delivery's `clearance.go`, `destination.go`, `beacon.go` and `strip.go`;
- Ground's `taxi.go`, `route.go` and `authority.go` (taxi routing and surface
  zones), `standoff.go` (two aircraft nose to nose), `hold_heard.go` (a hold
  behind traffic, and whether it was heard), `way_clear.go` (when a held aircraft
  may go on) and `tower_handoff.go`;
- Tower's `departure.go`, `arrival.go` and `crossing.go` (what each is
  cleared to do), `runway.go` (which runway a turn is about),
  `runway_hold.go` (who it has been given to) and `runway_traffic.go` (what is
  on it);
- the radar roles' `radar.go` and `separation.go`, Departure's `climb.go` and
  `vector.go`, Approach's `vectors.go`, `turn_on.go`, `visual.go`,
  `instrument.go` and `speed.go`, and Center's `descent.go`, `descend_via.go`
  and `airspace.go`.

Approach and Center have the most files, so each has an index by subject in its
`doc.go`.

### What each role does

| Role | Summary |
| --- | --- |
| `delivery` | Contact, IFR clearance and VFR departure, readback validation, bounded reminders, transponder code from the shared pool, the clearance strip, handoff to Ground. |
| `ground` | Contact, taxi out and in over the airport diagram, hold short, readback correction, runway crossing handed to Tower, progressive taxi, gate assignment, runway-boundary monitoring. |
| `tower` | Takeoff and landing clearances with the field's wind, line up and wait, hold short, go-around, wake spacing, the runway hold taken and given back, crossings, handoff to Departure or Ground. |
| `departure` | Radar identification on check-in, climbs bounded by published airspace, vectors toward the filed route, traffic advisories, separation, handoff to the centre. |
| `approach` | Identification, visual approach against the field's weather, vectors to final above the minimum sector altitude, speed control, traffic advisories, separation, handoff to Tower. |
| `center` | Identification, levels bounded by the boundary and direction of flight, planned descent for an arrival, direct routings, separation and safety alerts, handoff onward. |
| `oceanic` | Position reports, reported level checked against actual, levels bounded by the area, handoff at the edge. No radar contact and no traffic advisories. |

### The flow inside `Handle`

Using Ground as the example
([`ground/module.go`](../../internal/atc/ground/module.go)):

1. Decode private state.
2. Dispatch on input kind: `handlePilot`, `observe`, `handleTimer`,
   `handleCoordination`, `handleDelivery`.
3. For a pilot transcript: check the addressability gate, call the judge to
   get an intent and slots, apply the confidence gate, then run deterministic
   policy for that intent. Policy may consult ports (the diagram, the runway
   in use, surface zones).
4. Return an `Outcome` with events describing what was decided, a
   transmission built by `phraseology.go`, and timers such as
   `ground.readback_overdue`.
5. `Reduce` applies the events to state.

Rules a role must keep:

- The model extracts meaning and slots. It authorizes nothing.
- Invalid, low-confidence, failed or timed-out model output becomes a safe
  outcome such as "say again".
- A confident `off_procedure` or `unknown` leads to "stand by" and an answer
  through `atc/answer`, not "say again".
- A readback window starts on the delivery result, when the pilot has heard
  the instruction.
- Before a reminder fires, check `PilotIsAnswering`. If a turn is in flight,
  restart the clock and say nothing.
- Shared resources are taken through authority ports before the clearance is
  spoken.

### Tests in a role package

- Most tests drive the module through `test/scenario` with a stubbed
  judgement. They prove policy after an intent is chosen.
- `corpus_test.go` holds what pilots actually say. In the normal build it
  checks the corpus is consistent with the use cases and the intent list.
- `acceptance_test.go` carries the `model` build tag. `make test-model` runs
  the corpus through the real prompt, parser and confidence gate against the
  configured model. Delivery and Ground have one today, as do
  `atc/readback`, `atc/answer` and `routing` (for the sector reading).
- `traceability_test.go`, where present, ties the use cases to the findings in
  the role's document under `docs/`.

### What each role does, in full

All seven controllers are implemented. Delivery: contact, IFR clearance and VFR
departure, the departure procedure a pilot asks for by name or "no SID" (granted
off the runway in use and onto the filed route, otherwise "unable" with the
reason), readback validation, bounded reminders, the assigned code checked
against the transponder, and handoff to Ground. Ground: contact, pushback
approved off a stand and held for traffic, taxi out and in, routes over the
airport diagram, hold short, readback validation and correction, runway crossing
coordinated with Tower, progressive taxi and runway-boundary monitoring. Tower:
contact, takeoff and landing clearances with the field's own wind, a mayday or
pan-pan acknowledged and, on final, cleared to land at once, the runway made for
an aircraft in distress by taking a departure off it (T54), hold short and
continue when the runway is not available, the go-around for an arrival on short
final to a runway that is not clear or without the room to land after another
(T74), the runway given back on departure or vacation, the crossing Ground asks for, and handoff to Departure or Ground.
Departure: radar identification on check-in, climbs bounded by the published
airspace, traffic advisories from the fused picture, and the handoff to the
centre when the aircraft leaves the terminal area. Approach: identification by
correlating the pilot's position report with the target, the visual approach
cleared against the field's own weather when the pilot has the field or the
arrival ahead, called as the traffic to follow, in sight (A63), vectors to final
never below the field's published minimum sector altitude or, in mountains, the
ground's own minimum (A96), speed control for a turbojet behind an arrival on
the same final, traffic advisories, and the handoff to Tower. Center:
identification from the published boundary, levels bounded by that boundary and
by the direction of flight, the descent planned for an arrival, traffic
advisories, and the handoff to whoever owns the sky next. Oceanic: position
reports, the reported level checked against the level the aircraft is actually
at, levels bounded by the area, and the handoff at the edge of it — with no
radar contact and no traffic advisories, because there is no radar.

## `test/scenario`

[`harness.go`](../../test/scenario/harness.go). `Harness` drives one
module through the production `Runner` with an in-memory state store and a
controllable clock.

```go
h, _ := scenario.New(module)
h.Flight(flight).Station(station).Tune(frequency)
result, _ := h.Pilot(ctx, "ground, air canada twenty one, request taxi")
result, _ = h.Delivery(ctx, contract.DeliveryResult{...})
h.Advance(30 * time.Second)
result, _ = h.Timer(ctx, "ground.readback_overdue")
```

Methods map one-to-one to input kinds: `Pilot`, `WorldChanged`, `Timer`,
`TimerID`, `Fire`, `Coordination`, `Delivery`, and `Execute` for an exact
input (to test idempotency). `Captured` sets `TurnsCaptured` to simulate a
turn still in flight; `Heard` sets transcript confidence. `State` and
`DecodeState` read the committed state back.

[`runways.go`](../../test/scenario/runways.go). `Runways` is the in-memory
runway authority these tests share, and `RequireCrossing` is Tower clearing a
crossing on it.
