# Lookups: facts a position can find out

Status:
1. **Built:** tier 1 lookups from local ports. These are `answer.Lookup`,
   `answer.Call` and the `answer-v4-lookups` prompt, plus Center's
   `field_weather`, `field_atis`, `facility_frequency`, `distance_to` and
   `field_elevation`.
2. **Built:** the landline, for Center asking the destination's approach
   position about `runway_in_use` and `expected_approach`
   (`contract.CoordinationInquiry`, `answer.Desk.Inquire` and `Replied`).
3. **Built:** the Mode S readings. They are streamed in telemetry, not asked
   for (`selected_altitude_ft`, `baro_setting_inhg` and `selected_heading_deg`,
   x-z7a/zoal-atc#30), because a value wanted whenever a question is asked is
   cheaper on every tick. Center reads them through `aircraft_reading:<item>`.
   The `telemetry_query` round trip, which the client already answers for any
   scalar dataref, is left for tier 2's open `read_dataref`.
4. **Built, for Center (4a):**
   - tier 2 with tools that read data the console already has (`answer.Open`,
     `answer.Grounded`, `ModelTaskLookup`);
   - the `look_it_up` option in the explain step;
   - the switch (`-open-lookups`, `ZOAL_ATC_OPEN_LOOKUPS`);
   - the `center.question_looked_up` event.

   **Built (4c):** the `make catalog-candidates` report, over outcomes the
   recordings now keep. Not built: tools that wait on the client or another
   position (4b).

   **Built (4b):** both tools that wait: `ask_position` and `read_dataref`.

## The problem

A seat answers a pilot only from its sheet, the facts it holds right now. A
real controller holds very little of what they are asked. They look at another
display, read the field's observation, pull up a chart, or pick up the landline
and ask the next unit. On 17 November, Toronto Center was asked for Ottawa's
weather and said "unable, no information": the observation was in the console,
but it was not on Center's sheet. C79 fixed that one question by adding one
fact. The same gap is there for every other question nobody listed: the
distance to a fix, a field's elevation, another facility's frequency, whether
Ottawa has delays, what approach they are running.

Listing every answer as a pre-filled fact does not scale. Most of them take an
argument, such as which airport, which fix or which service, so the list would
have to hold every value of that argument. Looking them all up on every
question would also cost work nobody asked for.

## The shape: a lookup is a fact that takes an argument

A role declares its **lookups** next to its facts. Each one has:
- a key;
- a description the model reads;
- typed arguments, each from a closed domain: an enumeration (`tower`,
  `approach`), an ICAO identifier, a fix name, or one of the positions this
  seat coordinates with.

The model answers the same question it always has: which of these was the
pilot asking about? It answers with the argument filled in:

```json
{"facts":["field_weather:CYUL"],"unable":"","confidence":0.9}
```

The shared `answer` package parses `key:arg[:arg]` and checks each argument
against the domain the role declared, then drops anything that does not fit,
the same way it drops an invented key today. The role then looks the value up
through its own ports and says it in its own words. The model never sees the
value it asked for, because it does not need to: the role is the one that
speaks. So the rule still holds that nothing the model wrote reaches a radio,
and the change passes the test the `answer` package already passes. It holds
no role vocabulary and authorizes nothing, and everything after the answer is
the role's.

### What is fixed and what is open

**The kinds of lookup are fixed. What each one is asked about is open.**
- **Fixed:** a role declares a short list of lookup *kinds*: `field_weather`,
  `facility_frequency`, `distance_to`, `aircraft_reading`, `ask_position`.
  Each kind needs code behind it: a port to read and a way to say the result.
  The model cannot invent a kind, because there would be nothing to run.
- **Open:** the arguments. `field_weather` takes any ICAO identifier the
  dataset knows, so one entry answers the weather at about 40,000 airports.
  `distance_to` takes any fix or airport. `facility_frequency` takes any
  field and any service. In the wide test, twelve unrelated questions were
  answered by seven entries.

So the catalogue is a list of *capabilities*, not of answers, and it grows
along two different axes:
1. **A new argument value costs nothing.** A new airport, fix or published
   frequency is just data the dataset already has.
2. **A new kind can be a row, not code, when it is uniform.** Readings are the
   clearest example: a table of `item → dataref, unit, label`. One generic
   resolver reads it, and one generic sentence says it ("I show your <label>
   <value>"). Adding "flap setting" is one row in the table, which both the
   console and the client read. The same applies to navdata attributes, such
   as `field_facts:<icao>:<attribute>` with attributes taken from the
   dataset's own schema.
3. **A kind that needs judgement stays code.** A weather report, a traffic
   advisory or a frequency handoff is said differently by seat and by country
   (`docs/national-standards.md`). Those keep their own resolver and their own
   phrasing in the role.

**Why not fully open**, for example letting the model ask for any dataref or
query any table:
- **Accuracy:** the raw dataref test is the measurement. Given open names, the
  model wrote plausible-looking paths it remembered, not the ones offered
  (6/10 against 9/10 with names).
- **Safety:** an open query means the model decides what the console reads.
  An allow-list keeps that decision in code.
- **Phrasing:** a value nobody wrote a sentence for has no correct way to be
  said on the radio.

**What limits the catalogue's size is the prompt, not the code.** Every kind
is described in every prompt, and the mean went from 22 s to 31 s with three
kinds and 37 s with seven. A catalogue of fifty kinds would need a cheap
first call that shortlists the few that apply before the reasoning call.
That is untested, and it is the next experiment if the list grows past about
ten.

A lookup is read-only by construction. A role can only declare lookups that
read, and a request to do something is still "unable" plus the explain step.
In the experiment the model never made a lookup for "direct Ottawa" or
"FL410".

## Two tiers: the catalogue first, the open path when it misses

The goal is to handle the wider conversation a pilot actually has, not only
the questions somebody listed. The catalogue is faster and more accurate
(below), but on day one it cannot cover everything. So there are two tiers:

1. **Tier 1, the catalogue.** The sheet plus the role's declared lookups, in
   the one reasoning call that exists today. Most questions end here.
2. **Tier 2, the open path.** This runs only when tier 1 found nothing *and*
   the question is one this seat could find the answer to. The provider's own
   tool calling, with open, read-only tools, lets the model look around
   the way a controller with a spare minute would.

Every question that reaches tier 2 is one the catalogue should have covered,
so it is recorded as a **catalogue candidate**. Over time the catalogue
absorbs them, and tier 2 is reached less often.

### The flow

```
pilot asks → "stand by"
  tier 1 (answer, reasoning)      ── a fact or lookup ──▶ role says it
       │ nothing held
  explain (judgement, ~1 s)       ── a next step ───────▶ role says it
       │ "look_it_up"
  tier 2 (tool loop, reasoning)   ── an answer ─────────▶ said (see below)
       │ nothing found, or deadline
  "unable" + the explain sentence, as today
```

**Gate.** The gate is the explain call that already follows "unable". It
gets one more option: `look_it_up`, for an information question this seat
could find out with its tools. That costs about a second, uses the existing
machinery, and keeps tier 2 away from requests to do something. "Direct
Ottawa" still gets "say the fix you are requesting direct", and restaurants
still get "nobody has it".

**Tools in tier 2 are sources of data, not questions.** The first cut drew
eight tools around questions: weather, ATIS, a frequency, a distance, field
facts. Asked "how long is the longest runway at Boston?", none of them could
see a runway, although the airport diagrams that hold runways are in the
console, and the pilot heard Miami's ATIS. So each tool is one source of data.
It returns the whole record, decoded, with every field labelled, and the model
finds the answer in it and works out the rest (the longest of the runways, the
time to a fix):

| Tool | Reads |
|---|---|
| `airport(icao)` | Airports, Surfaces, Configuration, Stations, Sectors, ATIS: identity, elevation, transition altitude, runways longest first with length and width, runway in use, every frequency, ATIS, localizers, minimum sector altitudes |
| `procedures(icao, kind, ident)` | the procedure list of one kind, or one procedure's runways, transitions, fixes and altitudes |
| `weather(icao)` | the decoded observation, and how old it is |
| `place(ident)` | Fixes, Airports, Declination: distance, bearing true and magnetic, side, time at present speed |
| `airspace()` | Airspace, Jurisdictions, TerminalAreas: who owns the sky here and ten minutes ahead, what overlaps, whether it is terminal |
| `terrain()` | Terrain: the highest ground under the aircraft and over the next three minutes of its track, and the lowest altitude a controller may assign over each |
| `aircraft()` | the aircraft's state and cockpit readings, **the wind and temperature where it is flying**, its type's wake category and wingspan |
| `traffic()` | every target within 40 NM: callsign, type, wake, distance, direction, level, speed, track |
| `flight()` | FlightPlans, Strips, Levels: the filed plan, the clearance on record, the assigned level |
| `position_record()` | this seat's own record: identified, assigned, direct, arrival, handoff |
| `conversation(count)` | Exchanges, further back than three |
| `operator(designator)` | Telephony |

**Coverage is checked, not remembered.** `center.OpenReads` names the port
each tool reads, and `TestTheOpenTierReachesEveryPortThatHoldsData` fails the
gate when a port in `roles.Dependencies` is neither read by a tool nor declared as
holding no data a pilot can ask about. Those are the model, the switches, and
the ports that only write: runway holds, transponder codes, surface zones and
stands.

The wind and temperature at the aircraft were in every telemetry frame the
client sent and were dropped in the flight projector. They now travel in
`AircraftState.Cockpit`, as Mode S meteorological downlink would report them.

**Tools that wait (4b).** Some answers come on a later activation: another
position's, or the aircraft's. A tool marked `Async` stops the conversation.
`answer.Open` returns it as an `OpenState` with the call pending: the messages,
the grounds, the round, and the model time spent, all plain data. The role
then:
1. keeps the state with the question (`Desk.Wait`, a `<role>.question_waiting`
   event);
2. sends the call;
3. carries the conversation on with `Desk.ResumeOpen` when the reply arrives
   (`Desk.OpenReplied` matches it by the call's ID), or with "no answer" after
   45 seconds (`OpenNoReply`).

The 90-second deadline counts model time across activations, and only one
waiting call runs at a time.

- **`ask_position(position, question)`, built:** Center phones the
  destination's approach position with a question in words
  (`contract.InquiryQuestion`). Approach answers through its own answer desk
  over its own sheet, and returns the facts it chose **as values**
  (`landing_runway: expect 25, the runway in use`), never a sentence, so
  Center's sentence is still checked against numbers that came from somewhere.
  Approach writes nothing, and its reasoning call is bounded to 40 seconds,
  inside Center's wait.
- **`read_dataref(path)`, built:** a role puts the query in its outcome
  (`Outcome.Queries`). The transmission worker sends it as the client's own
  `telemetry_query` and remembers who asked. The gateway publishes the
  `telemetry_query_result`, and the worker returns it to the asking position as
  an `InputAircraftReading`. The tool names known-good X-Plane paths, because
  the model's memory of them is unreliable; any path is still accepted, and a
  wrong one reads nothing.

**Bounds:**
- the model reasons until done, with no output budget, as the answer call
  already does;
- at most three rounds;
- a repeated identical call gets its first result back, marked as a repeat;
- the final round is offered no tools, which forces an answer;
- one deadline for the whole tier, 90 s (see Deadlines below).

The pilot has already been stood by. If the deadline passes, they get the
same "unable" as today, never silence.

### What is said

Tier 1 keeps the hard rule: the model picks a key, and the role speaks values
it looked up itself. Tier 2 cannot keep the rule as it stands, because the
answer is a value no role wrote a sentence for. There were two options:

- **A. Template speech (keeps the rule).** The model returns which tool
  result answers the question, and a short label from the tool's own
  metadata. The role speaks a generic sentence: "I show your <label>, <value>".
  The value comes from the tool, never from the model. The wording is stiff
  but correct, and every number on the radio came from the console.
- **B. Grounded sentence (relaxes the rule for information only).** The model
  writes the sentence. It is spoken only if a deterministic check passes:
  - every number in it appears in a tool result;
  - it contains no instruction or clearance words ("climb", "descend",
    "turn", "cleared", "contact", "squawk", "maintain", "proceed", "hold");
  - it is filed as an advisory.

  It sounds more natural, but it is the first place in this console where the
  model's words reach a radio.

**Decided: B.** The point of tier 2 is the wider conversation, and template
speech would make every answer it gives sound like a lookup table. The check
is what makes B safe enough to try. All of it is deterministic, and it runs
before anything reaches the transmission path:
- **Grounding:** every number in the sentence, read as digits or as spoken
  words, appears in a tool result from this tier. A frequency, a level or a
  heading the tools did not return is refused, not said.
- **No authority:** no instruction or clearance words ("climb", "descend",
  "turn", "heading", "cleared", "contact", "squawk", "maintain", "proceed",
  "hold", "line up", "taxi", "expect"). Saying "expect" would be a promise.
- **No callsign:** the role puts the callsign at the front; the model's
  sentence never names an aircraft.
- **Short:** at most about 25 words. The voice takes time to speak a
  sentence, and a long one is the model talking rather than answering.
- **Filed as an advisory**, and recorded with the tool results it was grounded
  on, so every sentence tier 2 says can be traced to what the console read.

A sentence that fails the check is not repaired. The pilot gets the "unable"
they would have heard anyway, and the failure is a catalogue candidate like
any other. When this is built, the controller rule in `CLAUDE.md` gains one
paragraph: the model's words reach a radio in exactly this tier, under exactly
this check.

### Deadlines

| Step | Bound | Measured |
|---|---|---|
| tier 1 answer (`answer.deadline`) | 60 s | 18–23 s |
| explain, which gates tier 2 (`explainDeadline`) | 20 s | 0.5–4 s |
| **tier 2, the whole loop** | **90 s** | 13–58 s |

Tier 2 gets one bound for the whole loop, not one per round, because what the
pilot experiences is the total. A typical answer arrives about 55 s after
"stand by", and the worst case is about 170 s before "unable". That is long,
but it is never silence: the pilot was told to stand by, and the `Desk` keeps
the promise either way.

### Turning tier 2 off

Tier 2 is the one place where the model's words reach a radio, so an operator
must be able to switch it off and get exactly the console without it.

- **Where the switch lives:** in the console's configuration (`-open-lookups`,
  `ZOAL_ATC_OPEN_LOOKUPS`), set by the deployment. Changing it is a rolling
  restart, and the deployment's history records which mode a flight was flown
  in. It was once a Redis key an operator could flip at runtime; nobody flipped
  it, and the flag already set its value.
- **How a controller reads it:** through a small contract port
  (`contract.Settings`, wired in `internal/atc/roles` like every other port),
  because a controller may not read process configuration. The console wires
  `contract.FixedSettings`; a test can still turn it per role.
- **Off means today, byte for byte:**
  - The `look_it_up` option is **not offered**, rather than offered and
    ignored. So the explain prompt is the same one this console sends today,
    under the same prompt version, and every cached explanation stays valid.
  - Tier 1, the explain call and every sentence a pilot hears are unchanged.
- **A test proves it:** with the switch off, the explain prompt and every
  outcome are byte-identical to a console without tier 2 built.

### The learning loop

Each time tier 2 runs, the role records a `<role>.question_looked_up` event
in its outcome. It carries:
- the transmission;
- the tools called and their arguments;
- whether it produced an answer;
- what was said, or why nothing was.

**Built (4c).** Flight recordings keep every controller outcome
(`outcomes.<instance>.jsonl`), so the questions outlive the capped streams they
arrived on. The replay reads its own files by name and never puts these back.
`make catalog-candidates [RECORDINGS=<dir>]` reads them (`recording.Candidates`)
and prints them grouped by the tools that answered them, most asked first,
each with what was said and what each tool was called with. That is the work
list for the catalogue: something asked five times through the same tool with
the same argument shape is a fact or a lookup waiting to be added. Prompts and
tool results stay in the DEBUG log, as every model call's do.

## Where an answer comes from

The mechanism is generic. What differs is where the value lives, and there are
three places. They differ in how long the answer takes, not in how it is asked
or said.

### 1. A port the role already has (same activation)

Weather, ATIS, the published frequencies of any facility (`Stations`), navdata
(fixes, procedures, runways, field elevation), the strip board, assigned
levels and the fused traffic picture. These are read-only, local and
deterministic. The value is looked up while the answer is prepared and said on
the next activation, exactly as facts are today. Most real questions land
here, and it needs no new infrastructure beyond letting a role declare
lookups.

### 2. Another position: the landline

"Are you showing delays into Ottawa?" is Ottawa Arrival's to know. A
controller cannot import another (see the controller rule in `CLAUDE.md`).
The way a real one finds out is the way this console already carries work
between positions: **coordination through `internal/activation`**.

1. Center records the question as outstanding on its `answer.Desk` and emits a
   coordination asking Approach one closed question: `topic = arrival_delay`.
   The topic is from Approach's published enumeration, so the asker never
   phrases anything.
2. Approach answers on its own activation, from its own state, with a
   coordination reply. The reply is a value, not prose.
3. Center's next activation sees the reply and says it in its own words: "Ottawa
   reports no delays, expect about five minutes of vectors." If no reply comes
   within a bound (one timer), Center gives the same "unable" as today, plus
   the explain step.

The pilot has already been stood by, so the extra hop costs nothing they can
hear. A real controller says "stand by, I'll check with Ottawa" and calls
back. Each position publishes what it can be asked, the way each publishes
what it accepts from pilots, and that enumeration is the role's own.

### 3. The cockpit: zoal-atc

Some answers live only in the simulator, so the console has to ask the client.
This path has to follow the rules for the shipped client:
- **Negotiated.** The client declares a capability in its hello (for example
  `queries_1`). A client that did not declare it is never asked.
- **Additive.** A new outbound frame `query {type, id, flight, what, args…}`,
  flat, leading with `type`, built with `gateway.NewEgressEnvelope` and published to
  the flight's egress stream. Nothing writes to a socket directly.
- **Answered through Redis.** The client replies `query_result {type, id, ok,
  value…}`. The gateway publishes it on ingress, and it reaches the asking role
  as a new input kind (`InputAircraftReading`) on its stream, correlated by id. It
  is the same path as a delivery result, with the same fencing and dedup.
- **Bounded.** The same timer as the landline, with the same fallback.
- **Tested** with `make test-plugin` against the plugin's own parser, and in
  `~/git/zoal-atc` for the handler.

#### Reading a dataref

The client can read any dataref, and that is the concrete use case: **extra
telemetry, read when a position needs it**. It is also how real radar works.
Mode S Enhanced Surveillance downlinks the aircraft's selected altitude,
barometric setting, indicated airspeed, Mach, magnetic heading and vertical
rate to the controller's display (ICAO Doc 9871). Controllers use it:
"check selected altitude" is said when the downlinked level is not the
cleared one.

The lookup is `aircraft_reading:<item>`. The item comes from a **named list
the role declares**: `selected_altitude`, `baro_setting`, `transponder_mode`,
`com1_frequency`, `indicated_airspeed` and so on. The console maps each item
to its dataref and unit. The model never writes a dataref path.
- **Allow-listed twice.** The console sends only paths from its own map. The
  client reads only paths on its own allow-list, so a console bug cannot turn
  into reading arbitrary simulator state.
- **Read-only.** The frame pair can only read. No frame ever writes a dataref,
  and "set our transponder to standby" stays a request the pilot carries out.
- **Two callers, one path.** A pilot's question reaches it through the answer,
  as above. Deterministic controller policy can use the same read without any
  model. Examples: Center comparing the selected altitude with the level it
  assigned, or Approach checking the baro setting below the transition. Those
  are the Mode S uses, and they do not need a model at all.
- **Stream or ask?** A value wanted on every tick belongs in telemetry. A
  value wanted when a question is asked belongs here.

Measured with mocked datarefs before it was built, by an experiment since
removed. See the results below.

The same 7 lookups as the wide catalog plus one cockpit lookup, against 10
transmissions:

| Offered as | Right | Mean |
|---|---|---|
| **named items** (`aircraft_reading:baro_setting`) | **9/10** | 33.9 s |
| raw dataref paths, allow-listed in the prompt | 6/10 | 36.5 s |

| Pilot asked | Named | Raw path |
|---|---|---|
| check what altimeter we have set | `baro_setting` ✓ | `…/gauges/indicators/barometer_setting…` ✗ |
| transponder fault light, still getting us? | `radar_identified` ✗* | `radar_identified` ✗* |
| what altitude is selected in our window | `selected_altitude` ✓ | `…/autopilot/altitude_dial_ft` ✓ |
| are we on your frequency on box one | `com1_frequency` ✓ | nothing ✗ |
| what's our indicated speed, pitot heat failing | `indicated_airspeed` ✓ | `…/airspeed_kts_pilot` ✓ |
| Ottawa's altimeter, and what are we set to | `field_weather:CYOW` + `baro_setting` ✓ | weather + the misspelled path ✗ |
| confirm you have us at FL390 | `assigned_level_ft` ✓ | ✓ |
| set our transponder to standby for us | nothing ✓ | ✓ |
| we're declaring minimum fuel | nothing ✓ | ✓ |
| what's our cabin pressure showing | nothing ✓ | ✓ |

*The miss is arguable. "Are you still getting our transponder?" was answered
with the fact the position already holds, radar contact, and a real
controller says much the same ("radar contact, I'm receiving your
transponder"). The case asked for a transponder read, so it is counted
wrong.

**Raw paths lose because the model "knows" X-Plane.** Twice it wrote
`gauges/indicators/barometer_setting_in_hg_pilot` when the allow-list said
`gauges/actuators/…`. That is a plausible path from its training, and it is
not the one offered. The allow-list would have refused it, so nothing unsafe
reached the cockpit, but the pilot would have heard "unable" for a question
that had an answer. Named items give the model a word it can match, and leave
the path to code that cannot misspell it. **So items are named, and the
dataref map is the console's.**

Every action ("set our transponder"), declaration ("minimum fuel") and
unlisted reading ("cabin pressure") came back as no lookup in both shapes.
Asked for its own level, the model used the fact it held, not a cockpit read.
In the mocked flow, `baro_setting` resolves through the console's map to
`sim/cockpit2/gauges/actuators/barometer_setting_in_hg_pilot` and comes back
as 29.92. The role would say "I show your altimeter set to two niner niner
two", against Ottawa's reported A2992.

## Native tool calling: the second tier, not the first

The obvious design is the provider's own tool calling: give the model tools,
run what it calls, feed the results back, and let it answer. Ollama supports
it for qwen3.6, and it was measured before the tiers were built: the same 10
transmissions, Center's real sheet without the weather fact, and three fake
tools.

| Shape | Right | Mean |
|---|---|---|
| tool round trip, no reasoning | 5/10 | 2.1 s |
| tool round trip, reasoning | 8/10 | 29.9 s |
| lookup as a fact with an argument, one reasoning call | **20/20** (2 runs) | 30.9 s |

- **Round trip without reasoning:** the model rarely called a tool. It answered
  "unable" for Montreal's weather, and for "Ottawa METAR" it invented the key
  `observed_weather_at_ottawa`.
- **Round trip with reasoning:** it chose well, but twice it repeated the same
  call and then ran out of output budget with an empty reply. Every extra
  round is another reasoning pass.
- **Lookup as a fact with an argument:**
  - It needs one call, fits the existing completion cache and HA recovery
    unchanged, and keeps the model away from the value.
  - It costs about eight seconds more than today's answer call (22 s), from the
    longer prompt.
  - It refused every lookup for a request to do something or for something no
    lookup provides.

**The empty replies were the loop forgetting, not the budget.** The round
trip with reasoning was run again three ways:

| Round trip, reasoning | Right | Empty replies | Mean |
|---|---|---|---|
| 2048-token output budget | 8/10 | 2 | 29.9 s |
| no budget (`num_predict: -1`) | 8/10 | 2 | 29.9 s |
| **no budget, and the model's reasoning sent back each round** | **9/10** | **0** | 31.4 s |

Ollama returns the model's reasoning in a separate `thinking` field. A loop
that keeps only `content` and `tool_calls` starts every round with the
reasoning that chose the tool gone. So the model looked again (six identical
calls once) or stopped with nothing to say. Carrying the reasoning forward
fixed both. The one miss got the right final answer, Montreal's weather, but
also phoned Montreal Center about delays along the way. That is one run of
each, so it is suggestive, not proven. **The tier 2 loop must send back each
assistant message whole, with its thinking.** That goes with the bounds above.

So the native round trip is good enough for tier 2, where accuracy matters
less than reach because it only runs after the catalogue has missed. It is
not good enough to replace tier 1: it costs a reasoning pass per round, and
the one-call catalogue scored 20/20.

A tool round trip earns its cost in tier 1 only when the result changes the
model's decision, for example "is our level above Ottawa's transition?" with a
looked-up value. That is rare, and it can be a second, narrow question built
on this one if a case ever needs it.

### A wide catalog

To check that this is generic and not tuned to weather, the same prompt was
given seven unrelated lookups and twelve unrelated questions. See the results
below.

**12/12**, averaging 37.2 s per answer.

| Pilot asked | Model answered |
|---|---|
| how far out of Ottawa are we | `distance_to:CYOW` |
| field elevation at Ottawa | `field_facts:CYOW` |
| Ottawa tower's frequency for later | `facility_frequency:CYOW:tower` |
| anybody at our level ahead | `traffic_near:ahead` |
| how long until Echo Papa Hotel | `distance_to:EPH` |
| Montreal weather | `field_weather:CYUL` |
| longest runway at Ottawa, we're heavy | `field_facts:CYOW` |
| what approach are they running into Ottawa | `ask_position:ottawa_arrival:expected_approach` |
| any chance of FL410 | nothing (a request, not a fact) |
| any NOTAMs for Ottawa | nothing (no lookup provides it) |
| winds at FL390 ahead | nothing (no lookup provides it) |
| who was that calling us | nothing (no lookup provides it) |

It spelled "Echo Papa Hotel" as the fix EPH, turned city names into ICAO
identifiers, and filled the two-part arguments correctly. It invented nothing
for the three questions no lookup covers.

**The cost to watch is time.** The mean went from 22 s (today's answer call)
to 31 s with three lookups and to 37 s with seven. A role should declare the
lookups a pilot actually asks that seat for, not every port it holds. If the
catalogue grows, the next thing to measure is a cheap first call, a judgement
with no reasoning, that shortlists which lookups apply. That idea is untested.

## What changes, if built

- **`answer`:**
  - `Lookup{Key, Detail, Args []Arg}` and `Arg{Name, Domain}` beside `Fact`.
  - The prompt gains `lookups_this_position_can_make` and one rule for writing
    `key:arg`.
  - The parser validates arguments against their domains.
  - `Answer` gains `Lookups []Call`.
  - New prompt version and corpus. No role vocabulary.
- **Each role:**
  - which lookups it declares;
  - what each domain admits: an ICAO identifier that navdata knows, a fix
    within reach;
  - how it resolves each one, and how it says the answer.
- **Landline:**
  - a coordination topic enumeration per role;
  - a reply input;
  - a `Desk` step for "waiting on another position", which is one more
    activation and one timer.
- **Cockpit:**
  - the negotiated `query` / `query_result` frame pair, in both repositories;
  - a contract port the roles reach it through (`contract.Cockpit`, which
    answers a named item asynchronously);
  - the named item → dataref map, in one place both the console and the
    client read;
  - the same `Desk` waiting step as the landline.

Suggested order:
1. Lookups from local ports, starting with Center (distance, frequency,
   field facts, weather and ATIS for any field).
2. The landline, starting with Center asking Approach: delays, approach in
   use, runway.
3. Dataref reads: the frame pair and a short list of items, starting with
   the Mode S ones (selected altitude, baro setting, IAS, heading). This step
   needs a change in `~/git/zoal-atc` as well.
