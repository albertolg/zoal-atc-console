# Hardening Departure

What is wrong with the radar Departure controller, what the evidence for it is,
and what was done about it.

Findings P1–P6 come from one live CYOW session on 2026-09-15: AC21, an A319
departing Ottawa runway 14 for CYHM, cleared CYOW4 as filed to FL340, squawk
6477. Two console replicas behind HAProxy under `docker compose`, `qwen4:35b-a3b-q4_K_M`
judging language, whisper transcribing. The evidence is the rotating DEBUG log
in each container, the Redis conversation record for flight `7a90cf648896d57d`,
and that flight's controller input streams.

The rule this document works under is in `CLAUDE.md`: a finding whose fix lives
outside `internal/atc/departure` stops and asks. **P6b is that kind. It was put to the user,
who chose the fix, and it is done.** P1 is the shared readback comparison rather
than this role, and is marked so.

## What the pilot actually heard

The whole Departure leg of the session, from the Redis conversation record:

```
13:45:26 PILOT      Ottawa Departure AC21 with you.
13:45:26 DEPARTURE  AC21, radar contact, one miles southeast of Ottawa MacDonald-Cartier Intl.
13:46:07 PILOT      Coassurve the vector for departure.
13:46:07 DEPARTURE  AC21, fly heading two four niner.
13:46:20 PILOT      Fly heading 250 AC21.
13:46:20 DEPARTURE  AC21, say again.
13:48:22 PILOT      request direct to TUKIR ac21
13:48:22 DEPARTURE  AC21, fly heading two five zero.
13:48:34 PILOT      I heading 250 AC21.
13:48:34 DEPARTURE  AC21, say again.
13:48:49 PILOT      dct TUKIR, ac21
13:48:49 DEPARTURE  AC21, resume own navigation.
13:49:08 PILOT      Resume over navigation AC21.
13:49:08 DEPARTURE  AC21, roger.
```

No initial climb, an unassignable heading, two correct readbacks refused, and
no handoff to the centre — the aircraft was still on 128.175 talking to nobody
twenty minutes later.

---

## P1 — a self-correcting model answer lost every clearance readback

**Shared: `internal/atc/readback`, not this role.**

Delivery's readback of the CYOW4 clearance was correct and was answered "say
again" twice, then a third time by the reminder timer. The model's raw answer
at 13:37:04:

```json
{"verdict":"incorrect","confidence":1.0,"element":"squawk","expected":"6477","heard":"6477","missing":false}
```

followed by prose noticing that 6477 and 6477 are the same value, followed by a
second object saying `"verdict":"correct"`. The model got there in the end.

`parse` sliced from the first `{` to the last `}`, which spans both objects and
the argument between them, so `json.Unmarshal` failed and the verdict became
`Unverified` — which every role turns into "say again". The same shape recurred
on the reissue at 13:37:19 and on the reminder at 13:37:47.

**Fixed.** `parse` now scans for brace-balanced objects and takes the last one
that decodes and states a verdict, which is the answer the model finished on. A
second guard: an `"incorrect"` that quotes the same value as expected and as
heard is self-contradictory and becomes `Unverified` rather than `Incorrect`,
because a role acting on it reissues a clearance at a pilot who already read it
back correctly.

The two live answers are regression cases in `live_flight_test.go`, verbatim.
They fail against the old parser and pass against the new one.

**Separately, and not fixed:** `make test-model` on the readback corpus fails
four cases against `qwen4:35b-a3b-q4_K_M`, and they fail identically with the old
parser, so they are not this. They are the model misreading its own inputs:

```
said:     TEST123, taxi to runway 25 via Charlie, Alpha, Bravo, hold short of runway 14.
heard:    charlie alpha bravo, hold short one four, test one two three
provider: {"verdict":"incorrect","element":"taxi_route","expected":"Charlie, Alpha, Bravo","heard":"charlie alpha bravo"}

said:     TEST123, squawk 4776.
heard:    squawk four seven seven six, test one two three
provider: {"verdict":"incorrect","element":"squawk","expected":"4776","heard":"4775"}
```

The first calls two identical routes different; the second invents a digit the
pilot did not say. Which four cases fail varies run to run — "courtesy words are
not errors" passed two runs in three — so it is model fidelity on the shared
prompt rather than a rule the prompt is missing. That prompt is shared by all
seven roles and none of this appeared in the live session, so it is recorded
here rather than changed: it wants its own pass, with a decision about whether
the answer is prompt work or a better model for this task.

## P2 — the same parser bug in Departure's own judge

`parseJudgement` had the identical first-brace-to-last-brace slice. At 13:48:39
the model answered the heading readback with an object, a `*Correction*` in
prose, and a second object; the parse failed and the turn became "say again".

**Fixed.** Last decodable object wins, falling back to an earlier one that
validates rather than losing the turn.

## P3 — a heading readback was not a readback

At 13:46:22 the pilot said "Fly heading 250 AC21" — a clean readback of a
heading — and the judge returned `{"intent":"unknown"}`.

Two causes, both in the prompt. The JSON schema line enumerated
`radio_check|check_in|altitude_request|traffic_in_sight|readback|unknown`,
omitting `vector_request` and `resume_own_navigation` even though the Intents
list below it documents both. And there was no heading slot and no heading
example anywhere: every readback example was an altitude, so a transmission
containing only a heading and a callsign matched nothing.

**Fixed.** The schema line names all eight intents; a `heading_deg` slot exists;
examples cover a heading readback, the transcriber-damaged form the flight
actually produced ("I heading 250"), both vector requests and both resume
forms. `judgePromptVersion` is `departure-judge-v2`, so cached v1 completions
are not served against the new question.

## P4 — the vector's readback had nowhere to land

Even judged correctly, the readback would have been refused. `m.readback`
checked the transcript against `state.Climb` and nothing else, so a vector
readback found no climb outstanding and fell to "say again" — every time, for as
long as the aircraft was vectored. `handleTimer` had the same blind spot: a
vector's readback timer came due, found no climb, and reported the readback
already complete.

**Fixed.** `outstanding` returns whichever instruction is waiting to be read
back — climb or vector, most recently issued where both are — and `awaiting`
resolves a fired timer by its own ID, which is how Delivery already does it.
`Climb` and `Vector` each carry an `Issued` stamp so "most recent" is a fact
rather than an ordering the code assumes. The reducer marks confirmed and
overdue against whichever instruction the ID names.

## P5 — heading two four niner

The great-circle course to Hamilton really was 249 degrees. No controller
assigns 249. Vectors are given and flown in five-degree steps, and saying the
computed course to the degree is the console reading out its own arithmetic:
the crew winds an odd number into the heading bug, and a pilot who reads back
the 250 they expected to hear has their readback called wrong over one degree —
which, with P3 and P4 fixed, is exactly what would have happened next.

**Fixed.** `assignableHeading` rounds to the nearest five, with north said as
three six zero. Rounding lives in this package rather than in
`contract.SpokenHeadingDegrees`, which is shared and whose other callers were
not audited here.

Also fixed alongside it: "one miles southeast of Ottawa". `spokenMiles` says one
mile.

## P6 — no initial climb, and the reason it also killed the handoff

Two defects, and the second is only visible because of the first.

### The climb this position would not give

`identifiedAndClimbing` reads the level off the strip, asks the published
airspace whether that level is this position's to give, and where it is not,
said nothing at all. The strip carried FL340 — the cruise the flight plan filed,
which Delivery issues whole — and Ottawa's terminal area is Class C to 12,500.
So a radar-identified aircraft talking to one controller got "radar contact" and
was left holding a level nobody on frequency had confirmed.

The refusal was right and the silence was not. A terminal controller climbs a
departure as high as its own airspace goes and lets the next position give the
rest.

**Fixed.** Where the strip's level is beyond this airspace, `assignableCeiling`
walks the published boundary a thousand feet at a time from just above the
aircraft and returns the highest level this position still works — 12,000 at
Ottawa — and that is what the aircraft is climbed to. The walk is bounded three
ways: it starts above the aircraft so the answer is a climb, it stops at the
level the clearance already assigned, and it stops after 30 steps.

It asks a deliberately different question from `beyondMyAirspace`. That one
grants a climb where the dataset has no boundary at all, because a console that
cannot see one has no basis to refuse what a pilot asked for. The ceiling walk
is "how high may this controller send somebody of its own accord", and an
unpublished level is not an answer to it.

`DEP-ALT-003` remains open for a climb-via SID, which still needs the procedure
decoded.

### P6b — Departure goes deaf exactly when the aircraft is leaving

**Fixed in `internal/activation` with the user's approval, per the hardening
rule. The finding below is what was asked about and why.**

Departure never handed off to the centre. The immediate reason is that it was
never invoked to notice: the last world change to reach it was at **13:47:32**,
at 5,634 feet, and the flight was still airborne and still on 128.175 twenty
minutes later.

`internal/activation/resolve.go`, `facts.resolve`, decides which station an
activation is for:

1. `f.station.Resolve(ctx, record.AirportID, role)` — the position the field
   publishes for that role;
2. failing that, `f.station.Controller(lat, lon, alt)` — whoever owns the sky,
   accepted only if `station.Role == role`.

A facility is the aircraft's nearest airport. As AC21 flew southwest its nearest
airport stopped being CYOW (the flight record shows `airportId: XC0004`, and the
last world change Departure received already carried `surveillance.facility:
CYOW` with the next one past it). `XC0004` publishes no departure position, so
(1) found nothing. The aircraft was in a centre's airspace, so (2) returned
`center != departure` and `resolve` reported not-found. **No input is published
for Departure at all.**

So the one condition that would make Departure hand an aircraft over — leaving
its airspace — is the same condition that stops Departure being told anything.
The handoff cannot fire by construction. It is not specific to this role: any
controller whose aircraft flies off its field's plate stops receiving world
changes while still legitimately holding the aircraft and the frequency.

The climb fix reduces how often it bites — an aircraft held at 12,000 inside the
terminal area gets its boundary crossing while the field is still nearest — but
it does not close it. An aircraft that leaves laterally still disappears.

Three options were put; the first was chosen.

- **Keep the role that has state.** `activation.Interest` already records that
  Departure worked this flight. Where a role is in the interest set, resolve its
  station from the facility it last worked rather than dropping the input. Most
  faithful to "a role that has committed an outcome for that flight is a role
  with state about it".
- Fall back to the station the aircraft is tuned to. Cheap, and conflates
  addressability with airspace, which this architecture deliberately separates.
- Drive the handoff from the airspace rather than the station. The handoff
  condition stated directly; the largest change.

### What was done

`facts.resolve` gains a third question, asked only when the first two have said
this role is nobody:

```
1. station.Resolve(record.AirportID, role)   the field's published position
2. station.Controller(lat, lon, alt)          whoever owns the sky
3. station.Resolve(interest.Facility(flight, role), role)
                                              the field this role has been
                                              working the aircraft from
```

The interest record carries the facility now as well as the role.
`OutcomeEvent` gained a `Facility` field — additive, so the version stands —
taken from `input.Station.Facility`, which is the position the runtime actually
invoked the role for rather than anything inferred. The Redis store keeps it in
a **separate key** (`controller-facility:<flight>`, a hash of role to facility)
rather than converting the existing interest set to a hash: that set is a set in
every running console, and repurposing it would answer `WRONGTYPE` for every
flight already in the air during a rolling deploy.

Two things it deliberately does not do. An empty facility records the interest
and leaves the last known one alone, so a role that acted with no station behind
it does not lose the aircraft. And a role that has never committed an outcome
for this flight still gets nothing, however far the aircraft flies — the
fallback is for roles with state, not for every seat.

`TestARoleKeepsHearingAboutAnAircraftThatHasFlownOffItsField` is the live case
with its own numbers: nearest airport `XC0004`, 11,267 feet, the centre owning
the sky. It fails without the third question and passes with it.

---

## P7 — the v2 judge prompt lost the pilot entirely

Introduced by P3's fix, found on the next flight, 2026-09-16. Departure answered
"say again" to three of four turns and the aircraft was never identified, so
nothing downstream of identification ran at all: no climb, no vector, no
handoff. Every one of those looked like a separate bug and was this one.

```
14:05:56 PILOT      Ottawa Departure AC21 with you.
14:05:56 DEPARTURE AC21, say again.
14:06:17 PILOT      Ottawa departure AC21 departing runway 25.
14:06:17 DEPARTURE AC21, say again.
14:06:47 PILOT      Ottawa departure AC21. Request direct to Tango uniform Kilo India Romeo.
14:06:47 DEPARTURE AC21, radar contact not established, say position.
```

The model was not misclassifying. It was not answering:

> "Please provide the pilot's words to be processed. You have provided the
> system instructions and the current controller state, but the actual input
> transcript from the pilot is missing."

The transcript was in the prompt the whole time, nested under `"transcript"`
inside the controller facts, among the state and the flight and the station. The
v1 prompt had the same structure and got away with it; v2 added five intents to
the schema line, a slot, a paragraph about the speech recogniser and six
examples, and the briefing grew long enough that the model read the whole thing
as setup and waited for the input to arrive.

It is not deterministic. The identical prompt — verified byte-for-byte against
the one the live console built — came back as prose three times, as an unparsed
answer once, and as a correct `check_in` once. That is worse than a prompt that
never works, because it passes a spot check.

Three changes, all in this package:

- **The transmission is said last, plainly**, in the same `Pilot: "…"` form as
  every example in the prompt, with `-> ` inviting the object. It stays in the
  facts as well, which is what the completion cache fingerprints. JSON-encoded
  rather than quoted, because a transcript is speech and speech has quotation
  marks in it.
- **The speech-recogniser paragraph is gone.** The model echoed its own wording
  back — "the pilot's words" — and what it was for now sits inside the
  `readback` intent description, where it cannot read as a promise of a second
  input.
- **An unreadable answer is asked again once**, under an ID of its own so the
  shared completion cache does not return the same prose. Delivery has had this
  since it met the same failure and its comment already says why; Departure had
  no retry at all. A provider *error* is still not retried — that is a timeout,
  and `internal/llm` bounds it.

`prompt_internal_test.go` holds the shape as a regression: the transmission is
the last line, quotes in it do not break that line, an unreadable answer is
asked again under a fresh ID, and two unreadable answers give up.

### P7b — a check-in does not have to report anything

Once the prompt answered at all, `"Ottawa departure AC21 departing runway 25"`
and `"climbing 5000 via 3000"` came back as `readback` — and with nothing
outstanding to read back, that is a "say again" too. The description said a
check-in is "the pilot's first call after takeoff, usually reporting the
altitude they are passing and the altitude they were cleared to", and the model
took the altitude as the thing that makes it one.

It does not. "With you", "checking in", "departing runway two five" and a
callsign alone are all check-ins, and an opening call to a position that has not
identified this aircraft yet is a check-in whatever else is in it. The
description says so now and there are three more examples.

Two of the three transmissions came back `check_in` after that. The third —
`"climbing five thousand via three thousand"` — still reads as a readback to the
model, and that is a fair reading of those words in isolation. So the last of it
is not prompt work at all:

**A first call from an aircraft this position has never spoken to is a check-in,
whatever the model made of the words.** There is nothing outstanding for the
pilot to be repeating, because this controller has not said anything to them
yet, and that is a fact this package holds rather than one the model has to get
right. `readback` with nothing outstanding and `Identified` false now goes to
`identify` instead of to "say again".

It is deliberately narrow. Once the aircraft is identified, a readback of
nothing is still a readback of nothing and still gets "say again" — the fallback
is for the opening call, not a way to re-identify an aircraft every time a turn
is misread. Both halves are tests.

This is the shape the rest of this document keeps arriving at: where the
situation decides the answer, the situation should decide it, and the model
should only be asked what the words were.

## P8 — CYOW4 is a vector SID and nothing vectors it

**Fixed, with the user's approval for the part outside this package.**

The pilot's expectation is correct and the dataset agrees with them:

```json
{"kind":"sid","ident":"CYOW4","runways":["04","07","14","22","25","32"],
 "climb_to_ft":780,"radar_vectored":true}
```

`radar_vectored` is the file saying the procedure contains a leg it terminates
manually — "and then ATC will tell you". That is the whole of what CYOW4 is:
there are no transitions published on it, so the aircraft flies the initial
climb and then waits to be turned toward the first fix on its own route, which
on this flight was TUKIR out of `DCT TUKIR Q806 ILUSI TICAT1`.

Departure vectors only when asked, and when asked it computes a heading to the
**destination airport** rather than to the next fix. For this flight those are
roughly the same direction, which is luck rather than design.

The missing piece is not policy, it is data. `contract.FlightPlans` carries the
route as a string and says so deliberately — "carried whole and deliberately not
read out" — and there is no port anywhere in `contract` that resolves a fix
identifier to a position. `internal/navdata` parses `earth_fix.dat` and
`earth_nav.dat` already; nothing exposes them to a controller.

### What was built

**`contract.Fixes`**, and `navdata.Dataset.Fix` behind it. A name and a
reference position in, a point out. The reference position is not a
convenience: five-letter waypoints are very nearly unique and the two- and
three-letter navaid idents in the same files repeat all over the world, so
"where is TUKIR" has no answer on its own and the one a controller means is the
nearest. Waypoints are preferred over navaids rather than merged, and localisers
and glideslopes are excluded — those carry a runway's ident and are not points
anybody flies to.

**`firstFix`**, which picks the first place out of a route string. The three
kinds of token in `DCT TUKIR Q806 ILUSI TICAT1` are told apart by shape, which
is all a route string offers and is enough: a fix is letters and nothing else,
an airway carries digits after its letters (Q806, V314, UL607), and a procedure
is a name with a revision number stuck to it (CYOW4, TICAT1). Four letters is an
airport and is excluded by length. A token it cannot confidently call a fix is
skipped rather than guessed at.

**The vector goes to that fix.** `onCourse` prefers the route's first point and
falls back to the destination airport. It also moved the magnetic variation from
the *destination* field to the *departure* field, which is a correction the old
code got away with because the destination was the only thing it could aim at: a
heading is flown on the aeroplane's compass where the aeroplane is.

**And it is issued without being asked**, on a procedure published
`radar_vectored`, in the same transmission as the identification and the climb —
"radar contact, four miles northeast of Ottawa, climb and maintain one two
thousand, fly heading two seven five, vectors to TUKIR". That is one exchange
and splitting it would key the microphone twice at a crew hand-flying a climb,
so the climb and the vector share one ID and one text and one readback answers
both.

`DEP-VECTOR-001` still refuses everything it refused before. This is not the
console deciding to turn somebody: the procedure says a turn is owed, the
clearance says where to, and both were published before the aeroplane left the
ground. The distinction is enforced rather than argued — an *unasked* turn
requires a fix off the cleared route, while a pilot who *asks* to be turned on
course is still answered with a heading toward the destination when the route
names nothing findable.

Also: a fix is said the way a controller says it. TUKIR is a word; YOW is
"Yankee Oscar Whiskey".

### Evidence

Against the live dataset, from CYOW:

```
CYOW variation -13.65 known=true
TUKIR     45.25194  -76.23901  true 260.2  mag 274  assigned 275
ILUSI     44.14639  -78.93222  true 244.3  mag 258  assigned 260
YOW       45.44174  -75.89686  true 306.8  mag 320  assigned 320
NOTAFIX  NOT FOUND
```

275 to TUKIR against the 250 the old code gave toward Hamilton — twenty-five
degrees, which is the difference between joining the route and not.

---

## P9 — the terminal area is filed under the airport next door

Found flying it, 2026-09-16, and it is the cause of everything the flight
reported: no initial climb, and no handoff to the centre.

The published boundary over Ottawa, read out of the live dataset:

```
=== CYOW field ===
   1000  CYOW_TWR   tower      OTTAWA             118800000
   3000  CYOW_TWR   tower      OTTAWA             118800000
   4000  CYND_APP   approach   Ottawa/Gatineau    127700000
  12400  CYND_APP   approach   Ottawa/Gatineau    127700000
  13000  CZUL_CTR   center     MONTREAL           118400000
```

Ottawa's terminal area is published under **CYND** — Gatineau, the executive
airport across the river — because one TRACON works both fields and the
boundary file has to file the volume under one of them.

`worksTheTerminalArea` required the volume to carry this position's own airport
identifier. `CYND != CYOW`, so every level over the field from four thousand
feet up was somebody else's sky to Ottawa Departure. The ceiling walk found
nothing it could give, so the aircraft got "radar contact" and no climb at all —
and then climbed out of the zone on the clearance the gate had read to it.

The comment on that function claimed "the handoff a few lines below already
reasons exactly this way about the same two roles". It does not. The handoff
asks only about the role:

```go
	switch next.Role {
	case contract.RoleDeparture, contract.RoleApproach:
		// Still inside the terminal area this position works.
```

So the two halves of one controller disagreed about the same piece of sky: the
handoff called it the terminal area and the climb called it somebody else's.

**Fixed.** The identifier requirement is gone and the role decides, which is
what the handoff always did. Which airport a published volume is filed under is
a fact about the file — a TRACON serving several fields has to be filed under
one of them, and the aircraft in it is in it whichever name was chosen. The two
answers that matter are unchanged and both are decided by role: the tower below
and the centre above.

The same mistake was in Delivery's new ceiling walk and is fixed there too. It
was worse there: the walk stopped at the top of the tower's control zone, so a
jet filed for the flight levels would have been cleared to three thousand feet.

Verified against the live dataset:

```
Delivery initial climb (walk from 1000, cleared FL340): 12000
Departure ceiling      (walk from 1000, cleared FL340): 12000
at 13000 ft owner=CZUL_CTR role=center freq=118400000 terminal=false
```

### What the flight actually did

The rest follows from having no climb. The pilot was identified at 15:45,
vectored to TUKIR at 15:45:45 — which worked, heading 275, read back — and then
left the frequency at **15:46:05 at 3,667 feet**, tuning 118.475 and calling
"control center, AC21 with you" at 15:49:52.

Departure could not hand them off after that and was right not to try:
`observe` refuses an aircraft that is not addressable on its frequency, because
transmitting to somebody who is not listening is worse than silence. The
boundary was crossed at about 12,500 feet, four minutes after the pilot had
gone.

Montreal Centre publishes **118.400** there. The pilot guessed 118.475, seventy-
five kilohertz off, and nothing answered — `controller-input-center` has never
carried a single input. With the climb and the handoff working they would have
been told the frequency instead of guessing it.

Nothing is being changed about the frequency gate. It is right, and the fix for
a pilot who leaves early is to give them the handoff before they feel they have
to.

---

## P10 — the ceiling and the handoff were a trap between them

**Inside departure. Found flying it, 2026-09-18, and caused by P6's own fix.**

Reported from the cockpit: levelled at FL120 over Ottawa, never handed to
Montreal, unable to get the FL320 on the strip.

The state at the time:

```
climb        12000  "radar contact, one mile west ... climb and maintain one two
                     thousand ... fly heading two seven five, vectors to TUKIR"
handedTo     (none)
strip        altitude_ft 12000   cruise_altitude_ft 32000
aircraft     12,153 ft, still on 128.175
```

Everything in that transmission is a fix from an earlier finding working. The
aircraft was identified, climbed, and vectored to its route fix in one breath.
And then it stopped, because the two halves of this controller are each right
and together are a trap.

`assignableCeiling` gives the highest level **inside** this position's airspace
— twelve thousand, because Ottawa's terminal area tops out at 12,500. `handoff`
fires when the aircraft has **left** that airspace. So an aircraft that flies
exactly what it was told to can never trigger its own handoff: at 12,153 feet
the published boundary still says `CYND_APP`, which is the terminal area, which
is "still inside the airspace this position works".

```
 12153 ft -> CYND_APP   approach  Ottawa/Gatineau  127700000
 13000 ft -> CZUL_CTR   center    MONTREAL         118400000
```

The aircraft is a thousand feet below a controller who could take it the rest of
the way, talking to one who has nothing left to give.

**Fixed.** Where the boundary says the aircraft is still in this terminal area,
the question is asked once more about the level it still needs rather than only
the one it is at. Three things have to be true and each is a fact rather than a
guess: the strip says the flight is going higher than this position assigned,
the aircraft has actually reached what it was assigned, and the level a step
above is somebody else's.

It is still the published boundary deciding and still not a reading of phase of
flight. An aeroplane at the top of this airspace with a cruise above it belongs
to whoever owns the sky it has to climb into, and holding it is this position
keeping an aircraft it cannot serve.

Bounded the way the rest of it is. An aircraft still climbing to its level is
left alone, because whoever takes it next should take it at the top rather than
halfway up. An aircraft whose assigned level *is* its cruise is left alone too —
there is nothing outstanding, and leaving this airspace laterally is what hands
it on. And if the level above is this same terminal area, the ceiling walk would
have given it, so there is nothing to hand on for.

The regression test fails against the old behaviour, which was checked rather
than assumed.

---

## P11 — the handoff was never reached, because the station was somebody else's

**Outside Departure. Fixed in `internal/activation`.**

CYYZ, flight `7a90cf648896d57d`, 2026-09-21. AC21 departed 05, was radar
identified and given twelve thousand, and then flew east and stayed on
Departure's frequency for the rest of the flight. At 16,160 feet it was four
thousand above its clearance with FL330 on its strip and nobody had said
anything to it. Departure committed
`departure_nothing_worth_calling` 101 times and
`aircraft_not_addressable_on_departure_frequency` 93 times.

P10 is the trap this looks like and is not. Every gate P10 added works: the
strip carried FL330 against an assigned twelve thousand, the aircraft was above
what it was assigned, and the airspace answered. Asked directly, the dataset
names Toronto Centre over that position **at every altitude from three thousand
to thirty-three thousand** — `CZYZ_CTR`, role `center`, on 119.700 — and
`routing.Directory.Controller` returns it with a frequency. Reproduced against
the real dataset with the real module, the handoff fires and says "AC21, contact
Toronto Center one one niner point seven."

So the boundary was right the whole time and was never reached. The actual
input says why:

```
"station":{"id":"CYOO_DEP","facility":"CYOO","name":"DEP",
           "role":"departure","frequency_hz":133400000}
"flight":{"callsign":"AC21","active_frequency_hz":124025000}
```

The aircraft had flown far enough east that its nearest airport was Oshawa, and
Oshawa publishes a Departure position — `1056 133400 DEP`. `facts.resolve` asks
the field the aircraft is at first, so Toronto Departure's own aircraft was
stationed at a field it was overflying at twenty-six thousand feet, on a
frequency nobody was on. `Input.OnFrequency` was false, `observe` returned at
its first line, and the handoff below it never ran.

`working()` — the interest record, which knew perfectly well that Departure had
been working this aircraft from CYYZ — is consulted third, after the field and
the airspace owner. Its own comment describes this failure and assumes the
nearest airport publishes no such position. At Oshawa it does.

**The fix is a question asked before the other three:** of the two facilities
this role could legitimately be at — the field the aircraft is at, and the one
this role has been working it from — which publishes a position for this role
on the frequency the aircraft has actually tuned? Only two candidates and never
a search, because a frequency identifies a channel within a facility and
121.9 is Ground at thousands of them. An aircraft that has reported no
frequency is left to the three questions as before.

It is the same rule as the Ground Center failure one level up: there, the
frequency chose between three positions at one field; here it chooses between
two fields. Both are the same mistake — answering with a place when the radio
already said which one.

**What this does not explain, and is left open.** The aircraft was at 16,160
with a clearance to 12,000, and nothing in Departure remarks on an aircraft four
thousand feet above what it was assigned. Whether that is this console's to
notice is a real question and not one this finding answers: the pilot may have
climbed on their own, and a controller that says nothing about it is at best
incomplete. Recorded rather than fixed.

## P12 — nothing was said about an aircraft four thousand feet above its clearance

**Inside Departure. Fixed.**

The other half of P11, and the half that is this role's own. AC21 was cleared to
twelve thousand and was observed at 16,160. Both numbers were in front of the
console the whole time — `clearedAltitudeFt: 12000` in Departure's state, 16,160
in the ownship report on every world change — and no position said anything
about the difference. P11 explains why Departure could not speak at all; this is
what it should have been saying once it could.

**It asks.** "Verify assigned altitude eight thousand, showing one one thousand
two hundred." Both numbers, because the assignment is the half the
pilot may have lost: an aeroplane above its clearance is one where somebody has
the wrong number written down, and saying which number this position holds is
what resolves it. What is showing is said too, so the pilot can tell at once
whether the disagreement is about the altimeter or about the clearance.

**It never instructs,** and that is the whole restraint of it. This position
does not know why the aircraft is where it is. Somebody may have cleared it
higher on a frequency this console never heard — which is exactly what happened
here, where the pilot had tuned Toronto Centre. The readback may have been
misread. The aeroplane may have gone through its level. Those have different
answers and this controller cannot tell them apart, so it says what it holds and
what it sees and lets the pilot resolve it. "Descend and maintain" issued on a
guess would be an amendment to a clearance this position cannot see.

**Seven hundred feet, in one direction.** The console sees an altitude and never
a vertical rate, so one sample above the assignment could be a level-off
overshoot rather than a level nobody is holding; seven hundred is past where an
overshoot settles and well short of the four thousand this flight was at. It is
the same number Oceanic uses for the same reason. Below the assigned level is
what a departure looks like for most of the time this position is working it,
and asking about it would be asking every aircraft on every report of its climb.

**After the handoff, and the ordering is the whole of what makes it
answerable.** It was written the other way round first, on the argument that
transferring an aircraft above this position's own clearance without a word
leaves the next controller to discover it. The tests refused that, and they were
right: the level this position can assign is bounded by the top of its own
airspace, so **an aircraft that leaves that airspace by climbing is above its
assigned level by construction.** Every vertical departure would have asked the
question, and the answer to all of them is the handoff that has just happened.

Which narrows what this is for, honestly. AC21's own 16,160 was above the
terminal area as well as above its clearance, so with P11 fixed the handoff
answers it and this question is never asked — and that is the right outcome,
because an aircraft on its way out is the next controller's and the level it is
climbing to is theirs to give. What is left is an aircraft **still inside this
airspace** and above the level this position gave it, with nobody else to
notice. Both cases have a test.

One question per assigned level. A controller asking twice about the same
number is talking over a frequency somebody else is waiting for, and a new
assignment is a new question.

**Three fixtures were modelling a bust without meaning to.** The traffic and
boundary tests put the aircraft at eight and nine thousand against an
assignment of five, inside the airspace, which is exactly the case this
answers — so each now sits at the level it was assigned and tests the thing it
says it tests. The one that leaves the terminal area at fourteen thousand needed
no change once the handoff went first, which is its own small confirmation that
the ordering is right.

**Left open, and both for the same reason.** An aircraft that levels off *below*
its assigned altitude, and one that descends out of it, are still silent. Both
are genuinely ambiguous without a vertical rate — an aeroplane a thousand feet
low may be climbing, may have stopped climbing, or may be descending, and the
console cannot tell which — and a question asked on the wrong one of those is a
transmission spent for nothing. Recorded rather than guessed at.

## P13 — the vector is owed, and it names the wrong fix

**Closed.** The procedure carries its legs now (`contract.Procedure.Segments`,
decoded by `internal/navdata` from the CIFP rows), and the unasked turn is read
off the aircraft's own runway transition: the heading its vector leg publishes,
toward the first fix after it. DEDKI5 off 33L onto MIGLO is "fly heading three
four five, vectors to VIVET". A runway whose transition has no vector leg is not
turned; an aircraft whose runway this position was never told is not turned
unasked, because a vector read off another runway is a different instruction.
A procedure that is vectors and nothing after them, like CYOW4, still turns
toward the first point on the route. The whole sequence was chosen over the
narrow field because Approach will need the same legs for published approaches.

The original finding, as observed:

From the cockpit at CYYZ, on the DEDKI5 with the MIGLO transition:

```
AC21, radar contact, three miles northeast of Toronto Lester B Pearson Intl.
AC21, climb and maintain one two thousand.
AC21, fly heading zero eight zero, vectors to MIGLO.
```

The pilot asked whether that is right, given they were cleared on a SID. Half
of it is.

**The vector is owed.** The aircraft departed runway 05, and DEDKI5 off 05 is,
in the file's own words:

```
SID:010,4,DEDKI5,RW05, ... VA ... 0570 ... +01000 ... 18000
SID:020,4,DEDKI5,RW05, ... VM ... 0470
SID:030,4,DEDKI5,RW05,ALKUT ... DF
SID:040,4,DEDKI5,RW05,KODAL ... TF
SID:050,4,DEDKI5,RW05,DEDKI ... TF
```

A `VA` to a thousand feet on heading 057, then a `VM` on 047 — a leg the file
terminates manually, which is it saying "and then ATC will tell you". P8 is
exactly this case and identified it correctly: the procedure says a turn is
owed, so the turn is issued rather than waited for.

**And the heading is published too.** The `VM` leg carries `0470`. The console
said zero eight zero, which is its own great-circle arithmetic toward MIGLO — so
even the one number this turn could have read straight out of the file was
computed instead. It is the same defect as the fix, one column over: the
procedure says what to fly and where to rejoin, and neither was read.

**The fix it names is wrong.** The cleared lateral path is
`vectors → ALKUT → KODAL → DEDKI → SANIN → MIGLO`, the last two from the MIGLO
enroute transition:

```
SID:010,6,DEDKI5,MIGLO,DEDKI ... IF
SID:020,6,DEDKI5,MIGLO,SANIN ... TF
SID:030,6,DEDKI5,MIGLO,MIGLO ... TF
```

MIGLO is the **far end of a five-fix published path**. Heading 080 is the
great-circle course to it and cuts off ALKUT, KODAL, DEDKI and SANIN. A turn
that skips four published fixes is a wholesale route amendment, and it is not
what a vector off a SID is: the rejoin point is **ALKUT**, the first fix after
the vector segment. "Fly heading zero four seven, radar vectors ALKUT" is the
transmission, and every number in it is in the file.

The runway transition is the same shape at every end of this field — 05, 06B,
15B, 23, 24B, 33L all publish `VA`, `VM`, then a first fix — so this is the
procedure's design rather than one runway's quirk.

**Why it picked MIGLO.** P8 aims the turn at "the first point on the cleared
route", and the route is a string — `DEDKI5 MIGLO HABBS7`. Strip the procedure
name and the first point is MIGLO. That reading is right for an aircraft with no
procedure, where the route string is all there is, and wrong for an aircraft on
one, where the procedure publishes its own next fix and the route string only
says where the procedure ends.

**What it would take, and why it stops here.** The console has the legs —
`CYYZ.dat` is parsed and the rows above are in it — but `contract.Procedure`
carries `Transitions []string` and no leg sequence at all. Departure therefore
cannot name ALKUT; it has the procedure identifier, the cleared transition and
a route string, and none of those contain the answer.

So the fix is in `internal/navdata` and `contract.Procedure` before it is in
this role, and that is outside a hardening pass by the rule in CLAUDE.md. Two
shapes, and they cost differently:

- **The narrow one.** `Procedure` gains the first fix after the vector segment,
  per runway. It is one string per runway transition, it answers exactly this
  question, and it decodes nothing else. Approach will want more than this later
  and will have to widen it.
- **The whole sequence.** `Procedure` gains its legs — fix, path terminator,
  published altitude — per transition. It is what Approach needs for a published
  approach and what this role would need to say "resume the DEDKI five
  departure" and mean something checkable. It is a real decode and a real
  contract surface, and it is M8's remaining half rather than a patch.

Until one of them exists, the honest narrower behaviour is available inside this
role: `RadarVectored` is set by *any* vectored leg in a procedure, so a SID with
a vector off the runway and a published path afterwards is indistinguishable
here from CYOW4, which is vectors and nothing else. A role that declined to
issue the unasked turn where the cleared procedure has a transition would say
nothing instead of saying the wrong thing — which loses P8 at Toronto and keeps
it at Ottawa. Recorded as the fallback rather than done, because saying nothing
is also not what the file asks for.

## P14 — traffic on the ground was called to an aircraft climbing out

**Inside departure. Flown at CYYZ, 2026-09-25. Fixed.**

```
14:38:56 DEPARTURE  AC21, radar contact, one mile west of Toronto Lester B Pearson Intl.
14:38:58 DEPARTURE  AC21, traffic, three o'clock, one mile, on the ground, B737.
14:39:00 DEPARTURE  AC21, traffic, five o'clock, one mile, on the ground, GL5T.
14:39:02 DEPARTURE  AC21, traffic, six o'clock, one mile, on the ground, BCS3.
```

The aircraft was a few hundred feet up, so aircraft parked behind it were inside
the thousand-foot band the filter allows, and each was called in turn. Traffic on
the ground is not a factor for a departure; `nearest` now skips it.

## P15 — the altitude was queried after the aircraft had been handed on

**Inside departure. Replayed out of CYYZ, 2026-09-25. Fixed.**

```
14:43:32 DEPARTURE  AC21, contact Toronto Center one two four point zero two five.
14:44:27 DEPARTURE  AC21, verify assigned altitude one two thousand, showing one two thousand seven hundred.
```

The ordering note in `observe` assumed the handoff answered this in the same
activation. It does only once: after it, `handoff` no longer fires, and an
aircraft still on this frequency above the level this position gave it was
asked about a climb the centre was now giving. Once handed on, this position says
nothing more on its own.

## P16 — asked for a climb after the handoff, and argued about it

Out of Toronto, eighteen seconds after "contact Toronto Center one two four point
zero two five", the pilot asked this position for flight level three three zero
and was told "unable higher, expect higher from Toronto Center" — an answer that
kept them on the frequency they had been told to leave.

The handoff's instruction is kept with it. Handed on, a check-in, a request for
a level, a vector, own navigation or a radio check is answered with that
instruction again; readbacks and anything unplaceable stay silent as before.

## P17 — a check-in answered with the last flight's handoff

Out of Ottawa, climbing through 1,400 feet over the field, "Ottawa departure,
AC21 with you" was answered "contact Toronto Center one two four point zero two
five" — the handoff this position gave the same aircraft leaving Toronto an hour
earlier. A console knows a flight by its plugin installation, so "new flight"
brings the next journey in under the same flight ID; Departure never acted on
the session ending, and P16's repeat of the standing handoff replayed a handoff
from a different flight.

Departure, Tower, Approach, Center and Oceanic now wipe their state when a
session ends, as Delivery and Ground already did.

## P18 — the runway heading, toward a fix behind the aircraft

Out of Ottawa off 07 on CYOW4: "fly heading zero seven one, vectors to TUKIR".
TUKIR is southwest of the field. CYOW4 publishes vectors and nothing after them,
and the vector leg's heading is the runway's; #692 paired that heading with the
route's first fix, which is a turn toward nothing it names. A vectors-only
procedure is now turned toward the route's first fix on a computed heading, as
P8 did; the published heading is used only where the procedure names the fix
after it.

## P19 — one transmission, three callsigns

"AC21, radar contact, one mile east of Ottawa MacDonald-Cartier Intl. AC21,
climb and maintain one two thousand. AC21, fly heading zero seven one, vectors
to TUKIR." Each part was written to stand alone and opened with the callsign,
and joining them repeated it. The parts now run on as one sentence behind one
callsign: "AC21, radar contact, …, climb and maintain one two thousand, fly
heading …, vectors to TUKIR." Center's radar contact with a climb had the same
seam and is joined the same way.

## P20 — a vector that never ended

Out of Ottawa on CYOW4 the vector was right — "fly heading three two zero,
vectors to SELES" — and then nothing more. CYOW4 is a radar-vectored departure:
the clearance is the SID, the vector is how it is flown, and there is no further
"cleared for the SID" to come. What a controller owes is the end of the vector
(FAA JO 7110.65 5-6-2: tell the pilot what to do next), and it comes once the
aircraft is clear of the field rather than over the fix: "proceed direct SELES,
resume own navigation", after which the filed route is the pilot's.

A read-back vector is now ended on the radar once the aircraft is five miles out
and three thousand feet above the field: "proceed direct <fix>, resume own
navigation" toward the route's first fix, or, where the vector was to the fix a
published departure continues from (P13), "proceed direct VIVET, resume the
DEDKI five departure". It is an instruction read back like the vector it ends,
and it is said once.

## P21 — handed to the centre overhead, a minute from the next one

AC21 left Ottawa westbound on 2 October. At 18:11:30, 11,295 feet and inside the
Class C laterally, Departure handed it to the sky above the terminal area —
Montreal Centre's — because it was within a thousand feet of the twelve
thousand it had been given (P10). Montreal said "radar contact" and nothing
else, and sixty seconds later handed it to Toronto Centre: the Montreal/Toronto
boundary was three miles ahead along the track.

Both handoffs were the published boundary answering a question correctly; only
Departure's was the wrong question. A terminal controller hands an aircraft to
the sector it is entering (FAA JO 7110.65 5-4-5: communications are transferred
before the aircraft enters the receiving controller's airspace), and the
centres already look ahead along the track to ask it. Departure now asks the
same: where a handoff goes to a centre, the sky one and two minutes on along the
heading, at the level being handed over for, names the centre if both answers
agree on another one. Anything less certain stays with the centre overhead.

## P22 — a correct readback refused for the words after a value

A readback the pilot got right was refused because of the words after a value.
With DAL114 at CYYZ on 7 October, Departure said "climb and maintain one two
thousand, fly heading two four five, vectors to TILAM", and the pilot's
readbacks came back from the shared check as:

- "Climate maintain 1, 2000 by heading 245 vectors to Thailand, Delta Alpha
  Lima 114": "say again".
- "…maintain 12000 245 for Thailand, Delta Alpha Lima 114": incorrect, with
  expected `245` and heard `245 for Thailand`.

Ground's taxi readback was refused the same way: expected `23`, heard `23 Delta
Alpha Lima`, the hold short followed by the callsign. The check quoted the
value it wanted in what it heard, and still called it different.

The fix is in the shared check, `internal/atc/readback`, because the verdict
came from there. The prompt (`readback-v4`) now says that words after a value
are not part of it, with these two readbacks as examples. The existing guard
against a verdict that contradicts itself now also covers a heard value that
contains the expected one whole. That makes it "say again", never "correct",
because a value with something beside it can be a real difference, such as
"23 left" for 23. The live readbacks are cases in the readback corpus.

## P23 — two departures climbed into one level

With two pilots out of CYYZ on 7 October the departures went off one runway on
one route minutes apart, and nothing a radar position assigned took the other
into account: each controller decides for one flight, and the level the other
aircraft had been given was nowhere to read. Terminal radar separation is three
miles (FAA JO 7110.65 5-5-4) or a thousand feet (4-5-1).

Departure now separates the levels it assigns against the shared record every
radar position writes (`contract.Levels`): both aircraft are projected along
their tracks, each changing level toward its own assigned one, until the level
is reached and three minutes beyond. A level that would come inside both minima
is not given; the nearest separated one is, with "expect higher", and the rest
when the traffic is clear. The check-in climb goes through the same check. A loss
predicted inside two minutes is a safety alert (2-1-6) with a level that
resolves it, inside this position's airspace. In the terminal area a radar
controller assigns any thousand feet, so 4-5-2's direction-of-flight levels are
not applied here as they are by Center.

## P24 — the vector a SID owed was lost when traffic held the climb

Flown live at CYOW on 22 October, AC21 checked in off CYOW4, a radar-vectored
SID, with a B738 at 3,600 feet ahead holding the level it was cleared to. The
climb was owed rather than given, so the check-in was answered "radar contact"
alone. The climb went out a second later on its own once the level freed up,
and the turn never went out at all: the vector only rode on the check-in's
climb. The pilot asked for vectors two minutes later and was given "fly heading
two six zero, vectors to TUKIR".

The turn is about the route, not the traffic. A check-in answered without a
climb now still carries the vector the SID owes, as an instruction with its
readback. A vector the check-in could not give at all now goes out with the
owed climb when the traffic clears.

## P25 — Departure's record belonged to one airport and said nothing about which

Found with Tower's T16 (CYOW to CYYZ, 22 October). Departure's record of a flight out of Ottawa (its climb, its vector, the runway it left) would meet the same aircraft leaving Toronto on the next leg. No record said which airport it was about, and a flight keeps one ID for its whole journey. The record now says which field it belongs to. An input on this position's frequency at another field starts from nothing, the way "new flight" does. Off the frequency nothing changes, because position reports are filed under whichever airport is nearest and passing one is not working it. A record written before this change is stamped with the next field it hears from, and not cleared.

## P26 — Departure crashed restarting a vector's readback clock

Flown live out of CYYZ on 22 October, off 33L on DEDKI5. Since P24, a check-in
whose climb traffic is holding is answered with the vector alone. Its readback
timer came due while the pilot was transmitting, and Departure restarts the
clock rather than reminding anyone in that case. It restarted it out of
`state.Climb`, which did not exist, and the nil pointer crashed the controller.
The timer input was redelivered after every restart, so Departure stayed down.

The clock is now restarted for the instruction the timer is about: the climb
or the vector, whichever it was set for. Every other role checks for a nil
record before restarting its clock; Departure could not, because its pending
readback is one of two things.

## P27 — Montreal had no terminal area, so Departure climbed nobody

Out of CYUL for LOWW on 22 October, cleared to 3,000 feet with FL350 to expect,
the aircraft checked in at 1,076 feet and was told "radar contact, two miles
northeast" with no climb. Seventy seconds later, at 2,950 feet, it was sent to
Montreal Center, which climbed it to FL350.

Departure did what it is built to do with the dataset it was given: the live
dataset had no terminal facility over Montreal at all. Above the tower's zone
(the ground to 3,000 feet) every level belonged to CZUL, so there was no level
for Departure to climb into, and the handoff fired as the aircraft left the
tower's zone.

The published Class C, 1,500 to 12,500 feet, was over the field and stacked
correctly. It went to the wrong field. Where several towered fields share one
column it goes to the one nearest the middle of the column's lowest volume, and
that was CSZ8, Sacre-Coeur hospital's helipad, 6.7 NM from it against
Trudeau's 8.5. The helipad lists Montreal Tower's 119.9, so it read as towered,
and having no departure or approach position of its own there was nobody to
give the column to.

Fixed in `internal/navdata` with the user's decision (option A): only a field
that publishes a terminal position of its own can take a terminal column
(`navdata-parser-v10`, so the dataset rebuilds once). Run against the shipped
data, CYUL gains its departure and approach airspace, 57 other fields that lost
theirs the same way gain theirs (Paris Orly, Kastrup, Helsinki among them),
and none loses one.

## P28 — the next departure from the same field was answered from the last one

Flown 22 October: CYUL to LOWW, then CYUL to KMIA under the same flight. The
second departure checked in "Montreal Departure, Air Canada 21 with you" and
was told "contact Montreal Center one one eight point four seven five" with no
radar contact. That was the first departure's handoff: the record still said
the aircraft was identified and handed to the centre. P25 clears the record
for another airport, and this was the same airport.

Tower handing up an aircraft this position has already handed on is the next
departure, and the record starts from nothing apart from the field it is
about. An aircraft still being worked keeps its record, so a check-in that
reached this position before Tower's coordination is not undone.

The pilot had pressed "new flight" before each departure, and it reached no
controller. The panel numbers its requests from one again on every connection,
and the ended session's ID was the request's alone, so the presses at 16:32,
18:00 and 21:09 were all "session-ended:3": every role processed the first and
dropped the other two as duplicates. The ID now carries the connection's
epoch as well. P28's rule stays, for a pilot who does not press it.

The first two check-ins on that departure were on 124.625, which nobody
publishes, and were rightly not answered.

## P29 — LaGuardia published no Departure position

Flown 24 October, DAL1616 out of KLGA. The clearance named no departure
frequency, and after takeoff there would have been nobody for Tower to hand the
aircraft to. LaGuardia's apt.dat lists 128.8 and 120.4, both "NEW YORK APP", and
nothing as departure. New York TRACON works both: a radar approach control
provides departure service too, and a departing pilot calls it "New York
Departure".

Fixed outside this role, with the user's decision (option A):

- `internal/navdata`: a field publishing approach positions and no departure
  position gets a departure position on each approach channel, named for it
  ("NEW YORK DEP"), and the terminal airspace is the departure position's as
  well (`navdata-parser-v11`).
- `internal/activation`: carrying a handoff records the role the flight was
  handed to.
- `internal/routing`: a channel two roles share is answered by the role the
  pilot was last handed to. Tower's handoff sends a departure to Departure and
  a centre's sends an arrival to Approach. A call nobody handed stays with the
  earlier link in the chain, which is Departure.

Which of LaGuardia's two channels is the departure one is not in the data: both
carry the same name, so the clearance names the first published, 128.8.

## P30 — cleared with no departure procedure, and never turned

Flown 25 October, AC21 out of CYUL for Miami on "DCT FAWNS DCT BUGSY …". The
clearance carried no SID (Delivery D64: a variable wind chose no runway), so the
strip named no procedure. Departure turns an aircraft unasked only onto a
radar-vectored SID, so on contact it said "radar contact, four miles northeast
of Montreal Trudeau Intl, climb and maintain one two thousand" and nothing
else, while the aircraft flew the runway-06 heading away from FAWNS to the
southwest.

An IFR departure with no procedure to fly is on a runway heading with a route
that starts somewhere else, which is what a radar departure position turns
toward. A strip that names no procedure now gets the same turn a vector SID
does: on contact, in the same transmission as the identification and the climb,
toward the first fix on the cleared route, and ended with "proceed direct" once
the aircraft is clear of the field (P12). A strip that names a procedure this
field does not publish is still not turned.

Not built, and asked for by the user: vectoring for spacing behind traffic
ahead on the same route, and a vector chosen to stay inside the terminal
airspace rather than the straight course to the fix. Departure separates by
level (3 NM / 1,000 ft) and issues traffic advisories; it does not yet sequence
departures in trail with headings or speeds.

## P31 — four traffic calls in sixteen milliseconds

Flown 25 October, AC21 out of CYUL. The check-in took eight seconds to judge,
and the position reports that arrived meanwhile queued behind it. At 15:36:44
the check-in answer went out and four traffic advisories behind it within
sixteen milliseconds, each one a world change that had found a target. Two were
real: PD2466 a mile away at the same altitude (Tower's T20: no diverging
heading), and an A321. A pilot hears five transmissions talking over each other
and can act on none of them.

FAA JO 7110.65 2-1-1 puts separation and safety alerts first and everything
else after; a traffic advisory is the one transmission here that can wait. An
advisory now waits `trafficSpacing` (20 s) after the last advisory, climb or
vector this position gave the aircraft, measured from when the decision was
taken (`Input.Since`) so a queue drains as one call rather than five. The
target is not marked called, so the next position report calls it if it is
still there. A safety alert is not paced: it runs before this and outranks it.

## P32 — "resume own navigation" answered with itself

At 15:38:16 the vector ended with "proceed direct FAWNS, resume own
navigation". The pilot read it back, the judge called the readback
`resume_own_navigation`, and Departure answered with "resume own navigation"
again; the readback of that was answered "roger". A pilot saying back the direct
this position has outstanding is reading it back, whatever intent the words
look like, so it now goes to the readback check and a correct one is answered
with silence.

## P33 — overtaking in trail, fixed before it is an alert

The same flight: AC21 left three miles behind PD2466, a DH8D, on the same
course, and Departure's first look found it a mile behind at the same altitude.
The safety alert is two minutes out (2-1-6); an aircraft closing at seventy
knots is two minutes from losing three miles well before anybody alerts on it.

Departure now looks five minutes ahead for an aircraft ahead on this one's
course (within 45° and 2 NM of track, inside 10 NM), between this aircraft's
altitude and its assigned level or within the vertical minimum of it, that it
is closing on by 20 knots or more. One remedy per encounter, in the order a
departure controller uses:

1. A level that separates it: stopped below the leader ("maintain four
   thousand") or above it, whichever the separation logic finds clear (4-5-1).
2. A speed (5-7-2) that matches the leader, never below the departure minima
   of 5-7-3 — 230 knots for a turbojet, 150 for a turboprop or a piston, the
   class read from the FAA's published engine class — and only where it is a
   reduction. A leader slower than every assignable speed is not fixed by one.
3. A turn "vector for spacing" (5-6-2), thirty degrees away from the side the
   leader is on, magnetic, ended with "proceed direct" to the route once the
   leader is five miles ahead or no longer a factor.

A speed restriction is taken off with "resume normal speed" once the leader is
no longer a factor, read back like any instruction, and withdrawn if it was
never delivered. The groundspeed of the leader is converted to the indicated
airspeed this aircraft would fly at its altitude at about two per cent per
thousand feet; both fly in the same wind, so groundspeeds compare as true
airspeeds do.

Not built: the leader is not slowed or climbed, because it is not this
aircraft and each controller decides for one; a leader working Departure as
well gets its own remedies only through its own activation.

## P34 — after a safety alert, the aircraft left at the alert's level

A safety alert's resolution is for one encounter, and every role that alerts
made it the aircraft's level for good. The alert replaced the assigned level and
wrote down nothing about the one it replaced, and the step that gives a level
back once traffic is clear (`owedLevel`) was only ever fed by a request this
position had refused — never by an alert. So after any alert the aircraft sat at
the resolution until the pilot asked: into Miami at FL330 for four minutes, out
of Montreal below a climb it had been given. FAA JO 7110.65 2-1-6 resolves the
encounter; the clearance the aircraft had still stands once it is over, and the
controller gives it back unasked. The level a resolution replaces is now owed,
and given back the moment it is separated from everybody again.

The encounter itself was remembered for the rest of the flight: one alert per
track rather than one per encounter, so the same aircraft converging again an
hour later was never alerted on. An encounter now ends when the other aircraft
has left the picture or is no longer predicted to lose separation over twice
the alert horizon, and a later one is alerted like the first.

P33's altitude remedy for an aircraft overtaking another replaced the climb the
same way, and owes it the same way.

## P35 — six traffic calls in three minutes, and four thousand, five thousand, four thousand

Out of Miami on 26 October, 13:37–13:40Z: a traffic call and four seconds later
a traffic alert about the same B738, a call about an A319, then "climb and
maintain four thousand", ten seconds later "five thousand", twenty-two seconds
later "descend and maintain four thousand", and "verify assigned altitude four
thousand" to the aircraft climbing through 4,800 as it had been told.

- Advisories are for traffic whose proximity may diminish to less than the
  separation minima (FAA JO 7110.65 2-1-21), not for every target within five
  miles and 1,500 feet. Departure now calls traffic predicted inside 3 NM and
  1,000 ft within three minutes — a minute ahead of the safety alert — and
  never an aircraft it has already alerted on. Canada uses the same 3 NM until
  NAV CANADA's figure is confirmed.
- A safety alert resolves with a turn first. 2-1-6 offers "advise you turn
  left/right heading ... immediately" alongside a climb or descent, and 5-6-1
  vectors for separation: a departure turned away keeps its climb and the
  spacing opens whatever the other aircraft's altitude does. Thirty or
  forty-five degrees away from the side the traffic is on, right for traffic
  head-on, chosen by projecting both aircraft and taking the turn that resolves
  the loss or opens the closest approach by at least half a mile. Traffic
  behind gets no turn. The turn ends with "proceed direct" or "resume own
  navigation" once the encounter is over.
- A level is given only against a level that is known — one another position
  assigned the other aircraft. Both Miami departures were climbing with no
  level anybody had assigned, projected as if they had stopped where they were,
  and each new report moved the guess.
- One plan per encounter: an encounter now ends only when the traffic is gone
  or no longer predicted to conflict and at least 6 NM away, so it cannot end
  and start again a report later, and the owed level is not given back — the
  reversal — until it has.

## P36 — "verify readback" four seconds after the pilot heard it

Center, same flight: "climb and maintain flight level three seven zero" was
decided at 13:41:36, took until 13:41:52 to play in the cockpit, and was
reminded at 13:41:57, in the second the readback arrived; the readback took the
model twenty seconds, came back "say again", and a reminder followed it by a
third of a second. Delivery and Ground measured the readback window from
playback; Tower, Departure, Approach, Center and Oceanic now do too, restart the
clock when they answer an unverifiable readback with "say again", and the
runtime counts a turn still in the model as the pilot answering (see
`CLAUDE.md`).

## P37 — "verify readback" before the clearance had finished playing

Out of Ottawa, 26 October 17:03Z. AC21 checked in at 17:03:04.7. The model took
nine seconds, and "radar contact, one mile southwest of Ottawa MacDonald-Cartier
Intl, climb and maintain one two thousand, fly heading two seven five, vectors
to TUKIR" took eleven more to say. The cockpit reported it played at 17:03:26.4,
but the readback clock had been armed from the keyup and closed at 17:03:24.7.
So "verify readback" and the whole clearance again went out back to back. P36
restarts the clock on playback, but that comes too late when the first window
expires before playback is reported. Every readback deadline armed with a
transmission now allows for the time it takes to say: 150 words a minute,
which is what Ground has always allowed. The same applies to Tower, Approach,
Center and Oceanic.
## P38 — Departure lost the aircraft to a satellite field and never handed off

Out of Ottawa, 26 October 17:05Z. Climbing through 6,800 feet on 128.175, AC21's
nearest airport became Carp (CYRP), an untowered field that lists Ottawa
Terminal's 128.175 as a departure position of its own. Activation placed a
world change by asking the nearest airport first, then the facility the role had
been working. Carp matched the radio, so Departure was stationed at `CYRP_DEP`,
a facility where it had never identified the aircraft. From then on every look
said "has not identified this aircraft", the handoff to Montreal Center at the
top of the terminal area never came, and the pilot found Toronto Center on
their own at 12,000 feet. Activation now asks the facility the role has been
working first. Outside this role; changed with the user's approval.

## Not built

"Radar service terminated, squawk VFR, frequency change approved." The strip says
whether a flight is VFR and this position does not act on it: a VFR departure is
kept until it is handed on like any other.

## Not this role

- Delivery issues the filed cruise level as the clearance altitude. That is
  Delivery's design (`CLAUDE.md`: "the altitude is the one the pilot asked for
  said against the field's published transition altitude") and P6 makes
  Departure cope with it correctly. Whether a departure clearance should instead
  carry an initial climb and "expect FL340 ten minutes after departure" is
  Delivery's finding, not this one.
- At 13:34–13:36 Delivery issued a second clearance with a new transponder code
  (7522, then 6477) when the pilot said "ready to copy" again. Delivery's.
- At 13:48:22 "request direct to TUKIR" was judged `vector_request` and answered
  with a heading, and the same words at 13:48:49 were judged
  `resume_own_navigation`. Both are defensible under the vector design — this
  console holds no route for an airborne aircraft and `vector.go` says why —
  but the two readings of one phrase are not, and a direct-to-fix request has no
  intent of its own. Open; it needs a decision about whether this controller can
  clear direct to a fix at all, which is `DEP-VECTOR-001` territory.

## Evidence

- Container logs: `/var/log/zoal-atc/console.jsonl` in `atc-console-3` and
  `atc-console-4`, 2026-09-15 13:32–13:55Z.
- Conversation: `LRANGE atc:conversation:7a90cf648896d57d 0 -1`.
- Strip: `GET atc:clearance-strip:7a90cf648896d57d` — `altitude_ft: 34000`.
- Departure state: `HGETALL atc:controller:{departure:7a90cf648896d57d}:state` —
  `identified: true`, `clearedAltitudeFt: 34000`, no `climb`, no `handedTo`.
- Last world change to Departure: `XRANGE
  atc:stream:controller-input-departure - +`, event
  `7a90cf648896d57d:world:894740026`, 13:47:32Z.

P11, 2026-09-21:

- Departure state: `identified: true`, `clearedAltitudeFt: 12000`, no
  `handedTo`; `lastCoordination: tower.handoff`.
- Strip: `cruise_altitude_ft: 33000`, `altitude_ft: 12000`.
- Outcome tally: `HVALS atc:controller:{departure:7a90cf648896d57d}:outbox` —
  101 `departure_nothing_worth_calling`, 93
  `aircraft_not_addressable_on_departure_frequency`.
- The station in the input: `XREVRANGE
  atc:stream:controller-input-departure + - COUNT 1` — `CYOO_DEP` on
  133.400 against a flight on 124.025.
- Oshawa's published positions: `apt.dat` at CYOO — `1056 133400 DEP`.
- The airspace answer, asked directly of the live dataset: `CZYZ_CTR`,
  `center`, 119.700, at every altitude over that point.

P12, same flight:

- Departure state and ownship report together: `clearedAltitudeFt: 12000`
  against `altFt 16160.773` in `HGETALL atc:flight:7a90cf648896d57d`.
- No outcome in
  `HVALS atc:controller:{departure:7a90cf648896d57d}:outbox` mentions the
  altitude at all.


## P-E1 — an emergency stood by

Departure had no act for a mayday or a pan-pan: one would have been stood by
while the position reasoned about it, as Approach did into Chicago (A29). Now
distress and urgency are acts — "roger mayday, say nature of emergency and
intentions" (FAA JO 7110.65 10-2-1) — nothing said afterwards is stood by, and
7700 is asked about once (10-2-5e). An aircraft in an emergency asking to
return is handed to the field's Approach, or its Tower where there is no
Approach, with the emergency on the handoff so it is worked with priority from
its first call there. Departure now holds the field's published positions for
this.


## P41 — "fly heading zero four seven"

Off CYYZ 05 the AVSEP7 departure publishes a vector leg on heading 047 to
KEDSI, and Departure said it as published: "fly heading zero four seven,
vectors to KEDSI". Every heading this position worked out itself was already
assigned in five-degree steps (P5); the one read off the procedure was not. It
is now rounded the same way — 045 — because a vector is assigned in fives
whoever drew it first.


## P42 — handed on in the middle of a safety alert

Out of Toronto Departure said "traffic alert … turn left heading two seven zero
immediately" and, six seconds later, "contact Toronto Center": the aircraft
left the terminal area on the same tick, before the alert had been heard, let
alone read back. Its readback reminder then went out on a frequency the pilot
had already left. A safety alert's turn not yet read back now holds the
handoff, for up to a minute; a reminder is not sent once the aircraft has been
handed on; and a handoff made while a vector is still in force carries the
heading and the fix it was for, so the centre taking the aircraft owns turning
it back (C54).

Recorded, not fixed: "traffic in sight" transcribed as "traffic inside" was
stood by and answered "no information".

## P43 — a vector ended toward a fix the aircraft had already passed

Out of Haneda on 28 October, AC21 (route "BEKL4B BEKLA Y18 PIGAP …") was
turned left heading 250 for traffic at FL210. At 23:39:40 the alert ended with
"proceed direct BEKLA, resume own navigation". BEKLA was then 3.9 NM ahead along
the route and 4.9 NM to the right of the aircraft, so that call named a fix
still ahead. The aircraft stayed on heading 282 and passed BEKLA 3 NM abeam at
about 23:42. The console had no telemetry from it between 23:39:18 and 23:42:03.
On the pilot's display BEKLA was then behind and OLBER, the next point on Y18,
was 25 NM ahead.

What the flight exposed is that nothing here could have named OLBER. A vector
ends toward the fix it was turned for, whatever the aircraft has flown since.
The route string names BEKLA and PIGAP and nothing between them, because the
airway's points are the planner's expansion. So:

- `contract.FlightPlan.Fixes` carries the planner's navlog points in order.
  `internal/flightplan` already held them, and the console's adapter withheld
  them.
- Departure takes the plan, and a vector ends toward the fix it was turned for
  or, if the aircraft is beyond that fix along the leg to the next, the first
  point after it that it has not passed. A rejoin past the procedure's fix
  resumes own navigation rather than the departure.
- A plan filed from a different field is ignored, and with no plan the vector
  ends toward its own fix as before.

Not changed: whether a fix about a minute ahead and well off the nose is still
the one to name. Nothing published here says when a controller skips it, so
the rule is "not yet passed" and nothing more.

## P44 — another airport's approach airspace counted as this position's

Out of Haneda on 28 October, Tokyo Departure (RJTT, 120.8) kept AC21 from
3,000 feet to beyond 12,000 with no handoff in sight, and would have given
climbs to 24,000 feet. No terminal volume filed under RJTT covers the
departure. The sky over it is X-Plane's "TOKYO" TRACON filed under Narita
(RJAA_APP, 119.45), surface to 24,000 feet, and further west it is Yokota's
(RJTY_APP, 118.3). Departure counted both as its own because the check asked
only whether the owner was an approach or departure position, never whose.

That rule was written after Ottawa's terminal area turned up filed under CYND,
and it treated any terminal controller as this one. A different airport's
approach is a different controller with its own name and frequencies. Ottawa's
volume is filed under CYOW now.

Asking "is the owner from this airport" instead is not enough either. Toronto's
Class C is filed under Pearson and Billy Bishop alike, and Billy Bishop's copy
has fewer volumes, so it is the smallest owner over Pearson at 6,000 feet. So
Departure now asks a question about its own airport:
`contract.TerminalAreas.InTerminalArea(airport, point)`, answered by routing
from navdata as "is the point inside any approach or departure volume this
airport publishes". It is used for the handoff, for top of climb and for the
climb limit.

Checked against the live dataset:

| Where | Own terminal airspace? | Smallest owner |
|---|---|---|
| RJTT, 3,174 ft, 3 NM N | no | RJAA_APP |
| RJTT, 9,932 ft, 9 NM N | no | RJAA_APP |
| RJTT, 12,352 ft, 12 NM NW | no | RJTY_APP |
| CYYZ, 6,000 ft | yes | CYTZ_APP |
| CYYZ, 13,000 ft | no | CZYZ_CTR |
| CYOW, 9,000 ft | yes | CYOW_APP |
| KORD, 6,000 ft | yes | KORD_APP |

So a Haneda departure is now handed to Narita's "TOKYO" approach on 119.45 as
it climbs out of the tower's zone. That is what the published data says, and it
is the data's answer rather than a judgement that Tokyo works that way.

## P45 — Seoul Departure handed a climb to Seoul Approach, filed under Gimpo

Out of Incheon on 30 October, Seoul Departure (RKSI_DEP_3, 125.15) climbed
AC21 to 10,000 feet and, at about 14 NM, said "contact Seoul Approach one one
niner point zero five". That was RKSS_APP, Gimpo's listing. The volume over the
climb is filed under Gimpo, and P44 counts a terminal volume as this position's
only when it is filed under this position's own airport.

Incheon and Gimpo publish the same Seoul Approach and Seoul Departure channels,
125.15 among them: one terminal control unit works both fields. A controller is
its name and its frequency, not the airport a file puts its sky under. A volume
whose field publishes the very channel this position works is this position's
own sky.

Fixed: after asking whether its own airport's terminal airspace covers a point,
Departure also asks whether the owner's field publishes a departure or approach
position on its own channel (`contract.Stations`). Haneda's case (P44) is
unchanged: the RJAA volume's field does not publish 120.8.

Approach's side of it is A34.

## P46 — handed to Osan inside Seoul's own sky

Out of Incheon on 1 November, AC21 was climbing southwest on BINI3C to FL180.
At 9,650 feet, 26 NM west of Osan, Seoul Departure said "contact Osan Approach
one two seven point niner". The installed `atc.dat` draws Osan's terminal
volume from the ground to 14,500 feet, reaching west to 125.8°E over the Yellow
Sea. It also draws Seoul's, filed under Gimpo, which publishes this position's
125.15, from 1,000 to 18,500 feet over the same water.

Both contained the aircraft. Osan's was the smaller, and Departure handed to
the smallest owner. In the replay Osan then handed AC21 back to Seoul twenty
seconds later, once Seoul's volume had become the smaller of the two.

Real airspace does not overlap like that. Each piece is delegated to one
controller, and the transferring controller completes the handoff before the
aircraft enters the airspace delegated to the receiver (FAA JO 7110.65 2-1-14,
5-4-5; NAV CANADA's ATC MANOPS works the same way). Overlap in the files is not
a boundary.

`contract.Jurisdictions` now lists every position whose volume contains a
point, smallest first. Departure hands an aircraft on only when none of those
is its own. "Its own" means one of these:

- this position;
- a terminal position of its own airport;
- a terminal volume filed under a field that publishes this position's channel.

While the aircraft is still in its own sky, the only handoff left is the one at
the top of its climb. Without the port, the smallest volume decides, as before.

## P47 — a level the aircraft held was lowered for want of airspace

Hanoi Departure, 4 November 2026, 16:39Z. Delivery cleared AC21 "NAH3A
departure, climb via SID to FL160, expect FL380 ten minutes after
departure." FL160 is the top of the NAH3A. AC21 checked in passing 1,000
feet and heard "radar contact, one mile southeast of Noi Bai Intl, climb and
maintain flight level one five zero." There was no traffic: nothing airborne
was within 4,000 feet or near the departure path.

The strip carried `altitude_ft` 16000 and `cruise_altitude_ft` 38000. Under
ICAO phraseology "climb via SID to" a level is recorded as an assignment, not
`ClimbVia`, so Departure read 16000 as a level to confirm. The VVNB terminal
volume published in airspace.txt stops at 15,500 feet. `identifiedAndClimbing`
treats a level beyond this airspace as one to give "as high as this airspace
goes", and that rule assigned FL150. Two wrongs came out of it: an altitude
lower than one the aircraft already held, and "climb and maintain" over a
climb-via clearance, which cancels the SID's published restrictions (FAA JO
7110.65 4-3-2 e.5 note 2).

The cap was added for a different strip: one whose single level was the
whole flight (FL340 out of Ottawa, no cruise beside it), where the terminal
gave as much as it owned. That case is unchanged.

Fixed: a strip whose level sits below a separate cruise carries the initial
level Delivery cleared, and the aircraft holds it now. Departure no longer
lowers it for want of airspace. It identifies the aircraft, the clearance
stands, and the aircraft is handed on before it leaves the terminal area.

## P48 — one check-in, corrected in halves

Out of CYUL on 8 November 2026, AC127 checked in at 22:00:27Z and was
answered "radar contact, one mile south of Montreal Trudeau Intl, climb and
maintain one two thousand, fly heading two eight zero, vectors to BOBKI".
The climb and the vector went out as one transmission with one ID, as designed. The transcriber heard the pilot's "heading 280" as "FL280",
and the readback was rightly rejected. Then it came apart:

- `reissue` re-keyed only the instruction the readback had been checked
  against, the vector, to the correction's ID. The climb kept the
  check-in's ID and its own clock.
- At 22:01:09 the climb's clock fired while the correction was still being
  played. "Verify readback" was queued in the same second as "negative".
- At 22:01:42 both clocks fired together, and two identical "verify
  readback" transmissions went out back to back.
- The pilot's correct readback at 22:01:44 confirmed only the vector.
- At 22:02:16 the vector ended with "proceed direct BOBKI, resume own
  navigation". The climb, still unconfirmed, still carried "fly heading two
  eight zero" in its text. When the pilot read back the direct at 22:02:27,
  it was checked against the climb and answered "negative… fly heading two
  eight zero, vectors to BOBKI", contradicting the direct given eleven
  seconds earlier.
- Every correction and reminder opened with "radar contact, one mile south
  of Montreal Trudeau Intl", long after the aircraft had left that mile.

Fixed in Departure:

- A correction re-issues everything that went out in the corrected
  transmission under the new ID. One transmission stays one readback, with
  one clock, one reminder and one confirmation.
- The text kept for the readback is the instruction alone. Pilots don't read
  back "radar contact", so corrections and reminders no longer repeat the
  identification.
- A climb that went out with a vector keeps its own words. If the vector
  ends or is replaced before the climb is read back, the climb's readback
  and reminder become "climb and maintain…" alone. Ending the vector no
  longer cancels the clock the climb shares with it.

Not Departure's, and left here: at 22:02:18 a typed readback of the old
heading was judged a correct readback of "proceed direct BOBKI". That
verdict is the shared readback check's (`internal/atc/readback`), and it
belongs in that corpus.

## P49 — handed on silently with its own instruction unread

Thunder Bay, 14 November 2026: the Departure seat worked from Winnipeg
Center's channel said "proceed direct LESIS, resume the LESIS four departure"
and, on the next look at the aircraft, handed it to the centre on the same
channel without a word. The pilot read back to whoever had spoken, and the
readback reached Winnipeg Center, which had given no such instruction and
answered "say again" four times.

A handoff aloud carries its own instruction ("contact …"), and the pilot
reads that back. A silent one tells the pilot nothing, so what this position
just said is still the only thing the pilot is answering.

**Fixed.** A same-channel handoff waits while an instruction this position
gave in the last 45 seconds is unread, as a centre's handoff does. Handoffs
to another channel are unchanged.

## P50 — the same straight line as A51, and turns checked against nobody

This came from an evaluation after A51, not from a flight. At Toronto, Approach
descended AC122 into WS640, a non-participant B738 turning onto the 33L final.
Separation projected WS640 straight along its track, so the descent looked
safe. Departure's separation was the same code, and a departure climbs through
exactly the traffic that turns: arrivals on the downwind and base of the field
it left, at three to five thousand feet. Three gaps:

- **Straight-line projection of every other aircraft**, as A51 found.
- **The check-in climb was checked along the wrong heading.** "Radar contact,
  climb and maintain one two thousand, fly heading two five zero, vectors to
  TUKIR" is one transmission. The climb was decided before the turn, along the
  heading the aircraft had. Approach fixed the same thing in A46. The climb
  owed after traffic (`owedLevel`) carries the turn too, and had the same gap.
- **Turns were checked against nobody.** That covers the turn a pilot asks for
  ("request vectors", direct to a fix), the turn a radar-vectored SID owes,
  and the direct once clear of the field.

**Fixed.**

- A non-participant within ten miles is projected 45 and 90 degrees either
  side of its track as well as along it, and a level is separated only from
  all of those. A participant is projected along its track, by the user's
  decision: its pilot is flying what a position here told them.
- The check-in climb and the owed climb are checked along the heading of the
  turn that goes with them.
- A turn is not given if, at the level the aircraft is going to, it would lose
  separation that the present heading keeps. A turn the pilot asked for is
  answered "unable due traffic, maintain present heading". The SID's turn
  waits, and comes with the climb or when asked. The direct waits for the
  next tick. Where the present heading is no better, the turn is not what
  loses separation, and the safety alert is what answers that.

`unknown_intent_internal_test.go` covers the turning arrival, non-participant
against participant, the magnetic-to-true heading a turn is checked on, and a
turn refused into traffic that the present heading keeps clear of.

**Open.** Center projects traffic the same straight way. Its five-mile minimum
and its levels make turns less decisive, and it was not changed.

## P51 — "unable higher", and the pilot left the frequency

Live flight, 18 November 2026: DAL1500, MD88, KATL to KBOS on the PLMMR3. It
was cleared "climb via SID, expect flight level three five zero". The strip
therefore carried no level for Departure to confirm, and check-in on 125.7 was
"radar contact, two miles east" with no climb (correctly, since the SID is the
climb).

| time (UTC) | altitude | |
|---|---|---|
| 18:31:40 | 7,057 | "Request climb to flight level 350." Departure: **"Delta fifteen hundred, unable higher, expect higher from Atlanta Center."** |
| 18:31:48 – 18:32:24 | 7,400 – 9,300 | `departure_nothing_worth_calling` on every tick: still inside the terminal area, no handoff due |
| 18:32:25 | 9,278 | COM1 125.7 → 122.8, with no handoff |
| 18:32 – 18:50 | → FL324 | no further transmission from the pilot; every position `not_addressable` |

Two things were wrong, and both are this position's.

- **A refusal with nothing in it.** A request for a level above this airspace
  got no level at all. A terminal controller asked for the flight levels climbs
  the aircraft to the top of its own airspace and says who gives the rest:
  "climb and maintain one two thousand, expect higher from Atlanta Center".
  Check-in already did exactly that with a strip's cruise
  (`assignableCeiling`). The pilot's request went round it. "Expect higher from
  Atlanta Center" with no frequency is easy to hear as "go and call the
  centre", and the pilot did, with no number to call on.
- **No handoff at the top for a climb-via-SID strip.** `topOfClimb` hands an
  aircraft on once it levels at this position's ceiling with higher to go, and
  it read "higher to go" from `CruiseAltitudeFt` alone. A climb-via-SID strip
  carries the expected cruise in `AltitudeFt` and leaves `CruiseAltitudeFt` at
  zero, which the contract defines as "the same". So even given the ceiling,
  DAL1500 would have sat at twelve thousand inside the terminal area with
  nobody to hand it to (the trap `TestAnAircraftAtTheTopOfThisAirspaceIsHandedOn`
  exists for).

**Fixed.**

- A request for a level in somebody else's airspace is climbed to this
  position's ceiling with "expect higher from" whoever owns the sky above
  (`climbTowardOthers`). It uses the same ceiling walk as check-in, and the
  same separation check, with the rest of this position's own airspace owed
  when traffic stops it part way. It is read back like any climb.
- It still refuses with "unable higher" where there is nothing to give: no
  level of its own above the aircraft, or a level already held at or above the
  ceiling, which is not this position's to lower (P47).
- `topOfClimb` reads where the flight is going as the strip's cruise, or its
  level when the cruise is unset (`goingTo`).

Tests: `TestAClimbViaSIDDepartureAskingForTheFlightLevelsIsClimbedAndHandedOn`
is this flight end to end: check-in with no level, the request, the ceiling,
and "contact Montreal" at the top. Without the `goingTo` change it fails with
nobody handing the aircraft on. `TestALevelAboveTheTerminalAreaIsRefusedAtTheTopOfIt`
covers the refusal that remains. The two tests that asserted the bare refusal
now assert the ceiling climb.

A "climb and maintain" deletes a SID's published altitude restrictions (FAA JO
7110.65 4-3-2). That is the instruction a US terminal controller gives a
climb-via departure going above the SID's top, and it is only given here when
the pilot has asked for higher.

**Open.**

- **An aircraft off the frequency inside this airspace is unreachable.** This
  pilot left 125.7 at 9,278 feet without a handoff. Every reply to an aircraft
  is gated on it being tuned to the speaking position's frequency, so neither
  the handoff nor any transmission could reach it; this aircraft had 121.5 on
  COM2. Calling on guard is a change to `internal/transmission` and to the
  plugin's choice of radio, outside this role, and is left for a decision.
- **Without a strip, the top of the climb does not hand on.** A pilot's own
  request for FL350 says where they are going, but `topOfClimb` reads only the
  strip, so an aircraft with no Delivery clearance on the board is handed on
  only when it leaves the airspace laterally.
- **Other roles.** Approach and Center have their own "unable higher" refusals,
  and have not been checked for the same shape.

## P52 — handed on after the boundary, and only by a strip

Two of P51's open items, and both are about when Departure hands an aircraft on.

- **After the boundary, not before.** Departure handed on only once the
  aircraft was already outside its airspace, or level at the top of its climb.
  The order says otherwise. 2-1-17a: "Transfer radio communications before an
  aircraft enters the receiving controller's area of jurisdiction". 5-4-5a:
  "Complete a handoff prior to an aircraft entering the airspace delegated to
  the receiving controller" (JO 7110.65BB Chg 3, read from the
  pointsixtyfive.com mirror). An aircraft already over the line is the
  centre's on every observation that follows, so a late handoff easily becomes
  no handoff. Center already looks ahead (`center.ahead`, C78). Departure only
  looked ahead to choose *which* centre once the aircraft was leaving
  (`centreAhead`).
- **Only a strip said the flight was going higher.** `topOfClimb` read where
  the flight is going from the strip alone, so with no Delivery clearance on
  the board an aircraft levelled at the ceiling was kept there, whatever the
  pilot had asked for. That is not because the pilot decides. The controller
  assigns, and the pilot's request is the target: 4-3-2e is "assign the
  altitude requested by the pilot", or "an altitude as near as possible to
  the altitude requested" with what to expect, and 14 CFR 91.123 (quoted in
  4-5-7) keeps the pilot to the clearance. But the request is still the best
  record there is of where the flight is going.

**Fixed.**

- `leavingAhead`: an aircraft still in this position's sky is handed on when
  it will be in a centre's one and two minutes from now. Each point is
  projected along its heading at its groundspeed, at the level it will have
  reached climbing toward its assignment at the rate separation assumes.
  Both points must name the same centre, outside this position's own sky,
  exactly as Center asks the question of itself. Climbing out through the
  top and leaving sideways are the same test. An aircraft levelling at the
  ceiling is still `topOfClimb`'s. An aircraft above its assignment is
  projected level, never descending toward it.
- `goingTo` falls back, with no strip, to the higher of the level the pilot
  last asked for (`departure.altitude_requested`, kept as
  `RequestedAltitudeFt`) and the filed plan's cruise.

Tests (`handoff_ahead_test.go`): a minute from the lateral edge is handed on,
and fifteen miles out is not. A held sixteen thousand passing 11,500 is handed
on before the 12,500 top, and passing 9,000 is not. With no strip, the pilot's
request and the filed cruise each hand on at the top. Disabling the lookahead
fails the first pair; reading the strip alone fails the second.

**Open: the climb the aircraft has not been cleared for.** The vertical
lookahead projects toward the assigned level. An aircraft climbing through
it without a clearance, as DAL1500 did, is detected only once it is over:
`verifyAltitude` asks, and the handoff follows once it is outside. To project
the climb itself, the role needs the aircraft's vertical speed. Every
telemetry frame carries `vertical_speed_fpm`, but `contract.AircraftState`
does not, and adding it is a change outside this role. The selected altitude
(`Cockpit.SelectedAltitudeFt`, Mode S EHS) would serve where the client
reports it, but DAL1500's client did not.

**Not fixable by any handoff: a pilot who leaves first.** DAL1500 retuned at
9,278 feet, well inside the terminal area, and no lookahead reaches that. P51
gives that pilot a level and a sentence that no longer sounds like "go and
call the centre".

## P53 — handoffs within one terminal facility

Departure uses the published terminal area and hands aircraft on to the next
facility. The simulator and Navigraph sources provide no geometry tied to
individual departure positions inside that area. Delivery uses the runway
flow's published departure frequency for initial contact.

## P54 — a repeated readback answered "say again", round and round

Out of Ottawa, 20 November 2026 (`~/atc-flights/2026-11-20-025927-7a90cf`).
AC42 checked in with Ottawa Departure on 128.175.

| Time (Z) | AC42 | Departure |
|---|---|---|
| 03:19:23 | "Ottawa Departure, Air Canada 42" | radar contact, climb and maintain one three thousand, fly heading zero five five, vectors to TAKOL |
| 03:19:44 | "fly heading 055 vectors to TACO" | nothing: readback correct |
| 03:20:21 | the whole of it, climb included | "say again" |
| 03:20:41 | the whole of it again | "say again, please" |

The model called every one of AC42's turns a readback. After the first was
accepted, nothing was outstanding, and a readback with nothing outstanding
went to "Departure does not guess what the pilot is repeating", which is
"say again". "Say again" asks for the readback again, so the pilot read back
again and was asked again, with no way out.

A pilot who reads back what they already read back is asking whether it was
heard. The silence after a correct readback is normal on a radar frequency
(A correct readback is acknowledged by saying nothing), but a pilot who
was not sure it went through has no other way to ask.

Fixed: an identified aircraft reading back with nothing outstanding is
checked against the last thing this position said, read back or not
(`lastSaid`, `repeatedReadback`). The outcomes:
- **Correct:** "readback correct", an advisory that wants no readback, so
  the exchange ends.
- **Wrong:** a correction, as the first readback would have had, waiting for
  its own readback.
- **The check can't say:** silence. Asking a third time is not an answer.

Only an aircraft this position has given nothing to still gets "say again".

Tests (`repeated_readback_test.go`): a correct repeat, twice, answered
"readback correct"; a wrong repeat corrected and its correct readback
answered with silence.

Two things this finding recorded have since been closed:
- **The level left out of the first readback.** It was called correct, which
  is why AC42 kept reading back. The shared readback check now treats a level
  assigned and nowhere in the pilot's words as incorrect, altitude missing
  (#1009). The rule is ICAO's: Doc 4444 4.5.7.5.1 lists "level instructions"
  among what "shall always be read back". FAA JO 7110.65 2-4-3 says only to
  "ensure that items read back are correct".
- **The same loop elsewhere.** Approach, Center and Tower answer a repeated
  readback the same way (#1008; A56, C88, T45).

## P55 — a level asked about before it was heard, and one given at the aircraft

Checked after Center C89 (ACA252 into Punta Cana, 24 November 2026). Center
gave a descending arrival a level it had already gone through, and asked it to
verify that level before the instruction had played. Departure does not drop
the climb when it vectors off a SID, because a vector is a heading alone and
the assigned level stands. It did share both halves of the rest:

- **The check.** `verifyAltitude` asked about any assigned level the aircraft
  was 700 feet above, heard or not. A departure climbing at three thousand
  feet a minute is that far through a new level in fifteen seconds. A climb
  is now asked about only once it has been heard or read back.
- **The part-way level.** `clearLevel` gave the separated level nearest the
  one asked for, down to anything above the aircraft. Climbing through 6,500
  with traffic at eight, that was "climb and maintain seven thousand", which
  the aircraft is through before it hears it. A part-way level now has to be
  at least 1,000 feet beyond the aircraft (`partWayMarginFt`). Inside that, the
  whole level is owed: "unable eight thousand due traffic, expect higher".

The console has no vertical rate, so the margin is a fixed distance and not a
time to level off. An aircraft level 500 feet below a separated level is not
given it either. That is the cost: it waits for the whole level.

Tests: `TestALevelNotYetHeardIsNotAskedAbout` (`level_test.go`),
`TestAPartWayLevelTheAircraftIsAlmostAtIsNotGiven` (`separation_test.go`).

## P56 — held at the clearance's level, and handed to the next airport's approach

Live flight, 25 November 2026: ACA252, A339, MDPC to CYOW, FL380 filed. The
strip's level was 11,000.

| time (UTC) | altitude | |
|---|---|---|
| 14:55:25 | climbing | MDPC_DEP_3: "identified, one mile east of Punta Cana Intl, climb to one one thousand feet." Read back. |
| 14:56 – 15:01:57 | 11,550 MSL, level | Westbound at 378 knots inside Punta Cana's terminal area (2,000 to 15,500 feet). Nothing said. |
| 15:01:58 | 11,546 | At 18.5066 N 68.6380 W the aircraft crossed into Santo Domingo's terminal area, also 2,000 to 15,500, which abuts Punta Cana's. "Contact Las Americas Intl Approach one one niner decimal three." |

The handoff itself was P44 working as written: outside this airport's terminal
area, the aircraft belongs to whoever owns the sky it is in, and at eleven
thousand that is MDSD_APP. P52's lookahead hands on early only toward a centre,
and the sky ahead was a terminal area.

What was wrong was the six and a half minutes before it. Departure climbs an
aircraft at check-in and when the pilot asks; `topOfClimb` hands on at the top
of this airspace only when the level above is somebody else's. 12,000 feet over
ACA252 was still Punta Cana's, so an aircraft with FL380 to go and 4,500 feet of
this position's sky above it was held at the clearance's initial level until it
flew out of the side. P10's trap, a few thousand feet lower. A terminal
controller climbs a departure bound for the flight levels as high as its own
airspace goes, and hands it to the centre at the top.

**Fixed.** `climbOn` (`climb.go`): an aircraft within 1,000 feet of the level
it was assigned, that level read back (or the strip's, held), with a higher
level to go (`goingTo`) and more of this position's own airspace above it, is
climbed to the top of that airspace with who gives the rest — "climb and
maintain one five thousand, expect higher from Santo Domingo Center". The
ceiling is `assignableCeiling`'s walk and the level is `clearLevel`'s, owing
the rest where traffic stops it part way, as `climbTowardOthers` does. It waits
for an open safety alert, a level already owed, and any instruction not yet read
back. `topOfClimb` then hands the aircraft on at the top. At an ordinary climb
rate ACA252 would have been at 15,000 and with the centre long before Santo
Domingo's area.

What is left is deliberate: an aircraft really held below 15,500 that flies
across into Santo Domingo's terminal area is handed to Santo Domingo Approach,
because that sky is theirs at that level.

Tests (`climb_on_test.go`): reaching seven thousand under a 12,500 ceiling with
FL380 to go is climbed to twelve thousand with "expect higher from Montreal"
and handed on at the top; still climbing to it, with its level unread, or with
no higher level to go, it is not. Disabling `climbOn` fails the first.

## P57 — a check-in naming the altitude window, and a check-in offered to an arrival

Live flight, 30 November 2026, MML101 out of Seville (A75).

1. Departure's "Check in" button said "passing 3500 feet for flight level
   350". That was the altitude window's setting and the level to expect. The
   aircraft was cleared to FL240.
2. Where Departure is bound beside Approach on one channel, the cockpit gives a
   "Check in" label to only one role. Departure offered the button to every
   unidentified aircraft, so an arrival at this field could check in with
   Departure exactly as MML101 checked in with Approach.

**Fixed.**

- `menu.go`, `checkInLevel`: the call names the strip's level, then the level
  standing here, and only then the altitude window.
- `arrivals.go`: an aircraft landing at this field offers nothing here when an
  approach seat shares the channel, unless it departed here or Tower handed it
  here.

Tests: `shared_channel_test.go`.

## P58 — two things in one breath, and Departure heard one of them

Delivery and Ground read a transmission as up to three acts and answer the one
their own priority puts first. Departure read exactly one, so whichever act the
model happened to choose made the others disappear. Measured against
`qwen4:35b-a3b-q4_K_M` with `departure-corpus-v1` (`make test-model`), three passes:

| Prompt | Heard |
| --- | --- |
| `departure-judge-v5`, one act | 21 of 33 |
| `departure-judge-v6`, acts in `also` | 33 of 33 |

Every miss under the old prompt was a compound call:
- "passing two thousand for five thousand, request vectors on course" was heard as the check-in, and the request for vectors went unheard.
- "passing three thousand, pan pan, sick passenger on board" was answered as the pan-pan, and the check-in was lost.
- "request higher, and we have smoke in the cockpit" and "climb and maintain eight thousand … and we have an engine fire" were answered as the mayday, and the request or readback with it was lost.

No single-act call regressed.

What changed:
- **Several acts.** The judge may name up to two more acts under `also`, and
  a fourth act fails the reading.
- **Departure decides the order.** `intent.priority` ranks the acts. A mayday comes first, then a pan-pan, a readback, a return to land, and the check-in, because a climb, a vector or a return is given to an aircraft this position has identified. After those come altitude, vector and own-navigation requests, traffic in sight, the radio check, and off-procedure.
- **Doubt.** A mumbled first act with a confident emergency behind it is the
  emergency, never "say again"; `hearing.doubted` is decided after the acts
  are ordered.
- **A broken `also` tail** keeps the first act, unless the tail names an
  emergency.
- **Recorded, not dropped.** The acts not answered are on the turn's event and
  in `State.AlsoHeard`.

Tests: `hearing_test.go`, `hearing_internal_test.go`, `acceptance_test.go`
(`-tags model`).

## P59 — every emergency sent to this position's own field

Found in the code on 7 December while fixing Center C101 (#1389). A mayday
naming another airport was told "roger, contact Approach" for the field it had
just left, with no direction, and one already handed on was not answered at all
when its call was in doubt.

- The field named is the field: by identifier, spelled out, or by the name of
  one within 100 NM. One that cannot be placed is asked for, never replaced.
  With none named it is the field the aircraft has just left.
- The answer is "cleared direct Gatineau airport, eleven o'clock, niner miles,
  contact Gatineau Tower …". The controller is named within 50 NM of a field's
  Approach, or 20 NM of its Tower where it has none. Further out the aircraft is
  kept, and handed over when it is close enough.
- A mayday naming no field is offered the nearest that can take the aircraft,
  as Center offers it (C102).
- Once it is going to land it is not climbed, spaced, asked about its level or
  put back on its departure. Safety alerts still go out.
- A handoff to the centre carries the emergency and the field.

Oceanic is unchanged: it has no radar to give a direction from and no approach
to hand to. Approach is unchanged: it is already working the aircraft into its
own field.

Tests: `emergency_test.go`, `acceptance_test.go` (`-tags model`).

## P60 — every predicted loss was a safety alert (#1423)

**What was wrong.** Any loss of separation predicted inside two minutes was said
as "traffic alert … immediately", to both aircraft of the pair. FAA JO 7110.65
2-1-6 asks for that only for "unsafe proximity", in the controller's judgement.
The same rule gave Washington's Approach thirty alerts in 25 minutes
(Approach A86). It was also sent as an ordinary instruction or advisory, so a
real alert waited behind routine ones for the channel.

**What changed.**

- An alert is for `contract.TerminalProximity`: inside 1.5 NM and 500 feet
  and closing, within forty seconds. **The order gives no figures; these are this
  console's.** It is sent as a safety alert, ahead of everything waiting, and one
  that moves the aircraft is owed a readback.
- Any other loss inside two minutes is prevented: a turn first, as before, then a
  level, after the traffic it is for. With nothing to
  give, the traffic is called once and every report looks again. If the two
  still come into unsafe proximity, the alert follows, once.
- Where this position works both aircraft it moves one of them: the one behind,
  of two going the same way. An alert is still said to both.
- Traffic a mile away is "one mile", not "one miles", here and in Approach.

Tests: `TestADepartureIsTurnedAwayFromTrafficInGoodTime`,
`TestADepartureAboutToLoseSeparationIsAlerted`. Not verified in the simulator.

## P61 — headings and levels given without looking at the ground

Found on 15 December from ANZ115 into Queenstown (`docs/architecture/terrain.md`):
Departure checked every heading against traffic and none against the ground. On a
heading, or on a direct that takes it off its route, the controller keeps an IFR
aircraft clear of the ground (Doc 4444 8.6.5.2). The policy is
`departure/terrain.go`.

**The rule for a turn.** A departure starts below every minimum, and FAA JO
7110.65 5-6-3 lets a terminal position vector it there where its climb clears the
obstacles. Nothing here knows an obstacle, so **this is the console's reading of
5-6-3, not its words**: a turn is refused where the aircraft would be below the
minimum of a point on it, and that minimum is higher than the one where it is
now. The climb is taken at 200 feet a mile (AIM 5-2-9). Over flat ground nothing
is refused for being low. A level below the minimum of the whole way is refused
wherever it is.

**What is given instead**, in order: the turn as it is; the turn with the lowest
level that clears the ground, inside this sky, no higher than the flight is going
and separated; no turn. A turn a SID owes is then remembered, nothing is said
about it, and every position report looks again. A pilot who asked hears "unable
due terrain".

| Decision | Checked |
| --- | --- |
| The turn a vector SID owes, at check-in or with an owed climb | Yes |
| A turn or direct the pilot asks for | Yes |
| The direct that ends a vector, or a turn for traffic | To the fix, or 40 miles of it |
| A turn for spacing or away from traffic | Yes; the other angle, then a level |
| The level given with a new heading or direct | Never below the minimum ahead |
| A descent, or a level under the assigned one, on a heading being flown | Never below the minimum ahead |
| A climb above the level it has, on a heading being flown | No: refusing it leaves the aircraft lower |
| A climb on the aircraft's own route or SID | No: the published altitudes are the minimum |
| A descent on its own route, traffic included | Yes, three minutes straight ahead |
| "Cleared direct" to a field in an emergency | Yes: told where the field is, without the clearance |
| "Confirm assigned heading" | A heading kept back is not read out |
| "Resume own navigation", a correction, a level asked for again | No: nothing new is given |

Traffic is resolved upward where only the ground rules out the level below.

**Not done.**

- 5-6-1 keeps an aircraft on an obstacle departure procedure until it is at the
  minimum. Nothing here knows which procedures those are.
- A heading is looked at when it is given, for three minutes, and not again while
  it stands. The terrain alert (P62) is what watches it.
- An aircraft handed on with its turn still kept back takes no word of that to the
  next position.

Tests: `terrain_test.go`. Not verified in the simulator.

## P62 — nothing watched the ground under an aircraft

Step 4 of `docs/architecture/terrain.md`, 15 December, after Tower's T57. P61 looks
at the ground when this position gives a heading or a level. An aircraft that then
went down toward the ground, on a heading of ours or on its own, heard nothing.

**Standard.** FAA JO 7110.65 2-1-6, a first priority (2-1-2). ICAO Doc 4444 15.7.4.2
says who is told what: an aircraft being vectored is told to climb to a safe level,
and any other is told of the warning and to check its altitude.

**Closed by** `departure/terrain_alert.go`, on `contract.TerrainWatch`, which holds
the figures and why.

| Field's state | On this position's heading or direct | On its own navigation |
| --- | --- | --- |
| United States, or not known | low altitude alert, check your altitude immediately, climb and maintain (level), the minimum vectoring altitude in your area is (altitude) | low altitude alert, check your altitude immediately |
| Canada | terrain warning, immediate safe altitude (level) | low altitude alert, verify your altitude immediately, (city) altimeter (setting), the minimum IFR altitude is (altitude) |
| ICAO | terrain alert, climb to (level), QNH (setting) | low altitude warning, check your altitude immediately, QNH is (setting) |
| United Kingdom | terrain alert, climb to (level), QNH (setting) | terrain alert, check your altitude, QNH (setting) |

- It is looked for first on every position report, and said alone: traffic, the
  handoff and a 7700 squawk are worked on the next one.
- The climb is the lowest whole thousand at the minimum ahead, or the assigned level
  where that is higher. It is read back, and it is the assigned level from then on.
  Neither traffic nor the top of this airspace holds it down. The turn toward the
  aircraft's route goes with it where the climb clears the ground on that and not on
  the present heading.
- It is said once until the aircraft is clear, and once more if it never played.
- What the pilot says within a minute is the answer and gets silence, unless it reads
  back an instruction still owed. A handoff waits for it, a minute at most.
- The setting comes from the field's report, and is left out where that is over
  ninety minutes old or the level is a flight level.
- A departure is not warned within a mile of the runway it left, nor on a descent
  that stops at its level. One diverting is watched as landing within 15 miles of its
  field.
- An aircraft handed on is warned until it leaves the frequency, and not climbed.
  Back on the frequency, or handed on without changing it, it is another position's.

**Flight levels.** P61's checks compared a level with the ground as if both were
measured from the sea. A flight level is nearer the ground than it reads on a day of
low pressure, so every one of them now uses `AircraftState.AboveSeaFt`.

**Not done.**

- Nothing is said to an aircraft this position has not identified: on a channel shared
  with Approach it would be warned twice.
- A published turn is not known, so an aircraft level toward ground its procedure turns
  away from is warned.
- An aircraft that has left the frequency after a handoff and comes back without
  calling is not warned by this position.
- The Spanish, French and Italian words are translations. No state's own phraseology was
  read for them.

Tests: `terrain_alert_test.go`. Not verified in the simulator.

## P63 — "verify readback" for a call the pilot had not heard

Simulated flight kord/19 out of O'Hare, 25 December 2026. 127.4 was jammed: half of
Departure's calls waited 49 seconds or more for the channel, and one in twenty over
six minutes. Departure said 135 reminders, 15.6 of its 64.8 minutes of speech.

| Of the 135 | |
| --- | --- |
| Decided before the pilot had heard the call | 78, and 75 of them before it was on the air |
| Said after this position had confirmed the readback | 49 |
| Said after the aircraft was handed on, or the instruction replaced | 65 |

Lindbergh 4538 checked in at minute 31.9 and was answered at once. The answer was
said at 34.1. "Verify readback" was decided at 33.5 and 33.9, and both were said
after it.

**Cause.** A call with no delivery result after 90 seconds was taken for a lost one
(13 November: an aircraft that reconnects can get no result). The 90 seconds also ran
while the call waited in line. No result was lost in this flight. The reminder then
waited in the same line, and nothing looked again when it was reached.

**Closed by** `departure/reminder.go`. A position is not told when a call goes on the
air, and can take nothing out of the line. It is told when something out of date was
dropped (`DeliveryStale`), and that is enough:

- After 90 seconds with no result, the reminder is put in line already out of date. It
  is never said. The line is in order, so word that it was dropped means the call has
  had its turn. If the call's result has still not come a readback window later, plus
  the time the call takes to say, the call is lost and is said again, from that
  reminder's place in line.
- With no word of either for ten minutes, it is said again anyway.
- A reminder to be said stands for ten seconds. Reached later, it is dropped and does
  not count toward the two. Departure looks again at once: silence if the readback
  is in, the instruction was replaced or the aircraft was handed on; otherwise the
  reminder again from the first one's place in line.
- One reminder about an instruction is in line at a time. The next window opens when
  it has played.

Worked over the recording, about 27 of the 135 are still owed, 3.1 minutes of speech.
In a model of the channel that replays the same calls, the wait for Departure's other
calls goes from 163 to 43 seconds at the median and from 554 to 218 at the 95th
percentile. The model waits longer than the flight did, so only the direction and
rough size are to be relied on.

**Left out.**

- A shorter limit in place of the marker: no limit tells a line of nine minutes from a
  lost call.
- Waiting for the result without a limit, as Ground and Tower do: a call really lost
  is then never said again.

**Not done.**

- A readback made in the ten seconds a reminder stands, or not yet transcribed when it
  is reached, can still be followed by it.
- A lost call on a quiet channel is said again after about two and a half minutes,
  where it was a minute and a half.
- Departure's headings and levels have no lifetime as Approach's do
  (`approach/stale_decisions.go`): Blue Streak 5580's turn for traffic was said a
  minute and a half after it was decided.

Tests: `reminder_test.go`. Not verified in the simulator.

## P64 — a turn for traffic said minutes after it was decided

Simulated flight kord/19 out of O'Hare, 25 December 2026. Departure gave 62 ordinary
turns and levels for traffic, 46 of them turns. All were said, half of them more than
91 seconds after they were decided, one in twenty more than 297 seconds, the last after
447. Blue Streak 5580's turn was decided at minute 30.7 and said at 32.2, after a newer
safety alert.

**Cause.** They waited in line with every routine call, and nothing said how long they
were right for.

**Closed by**

- They go ahead of routine calls and wait for a clear channel
  (`transmission.DutySeparation`, `docs/approach.md` A115).
- A turn is right for 60 seconds and a level for 90, as Approach's are. One still
  waiting then is not said.
- What it replaced goes back on the record: the climb, the vector, the level owed. Its
  traffic counts as not worked, so the next report decides again from where the
  aircraft is, in the first one's place in line (`departure/separation_unheard.go`).

Worked over the moments the channel was free in the recording, 44 of the 62 are said, half
within 24 seconds and none later than 60. The other 18 go out of date and are decided
again, which the count does not follow. Turns and levels said after a newer alert to the
same aircraft go from 8 to 4. Other calls wait longer: handoffs 422 seconds for 394 at the
95th percentile.

**Not done.**

- An alert does not take back a turn still in line. The alert may give no instruction of
  its own, and the turn is then the only one.
- Overtaking in trail (`spacing.go`) keeps its place with routine calls. It acts up to
  five minutes ahead.
- Center's levels for traffic go ahead too, and have no lifetime. In kord/19 the latest
  of 21 was said after 54 seconds.

Tests: `TestATurnForTrafficNeverSaidIsWorkedOutAgain`. Not verified in the simulator.

## P66 — levelled at the top of Departure's airspace, waiting for Center

Simulated flights kord/20 and kord/21 out of O'Hare, 25 December 2026, minutes 0 to 45,
before calls reached the cockpit late. Departure gives 10,000 feet at most there. In
kord/21, 24 of 28 departures levelled at it.

**Cause.** `topOfClimb` handed an aircraft on 1,000 feet below its level: 26 seconds at
the 2,200 feet a minute they climb at. What has to happen before Center's climb is
heard, at the median:

| | kord/21 | kord/20 | Los Angeles (klax/9) |
| --- | --- | --- | --- |
| Offer to answer | 0 s | 0 s | 0 s |
| "Contact" waits for the channel | 34 s | 36 s | 1 s |
| It is said | 5 s | 5 s | 6 s |
| Frequency changed, check-in, Center decides | 13 s | 14 s | 10 s |
| Center's climb is said | 6 s | 6 s | 6 s |

On a free channel that is what 1,000 feet allows for: at Los Angeles Center's climb was
heard about ten seconds before the aircraft levelled. At O'Hare the wait for the channel
was left out. `handoffLead`, the look ahead for a centre's sky, plays no part: an
aircraft levelling at 10,000 never leaves Departure's.

**Closed by** `departure/handoff_lead.go`

- Departure notes how long its last instruction took to reach the pilot. That and 20
  seconds for the rest, 90 at most, is how long before the top the aircraft is offered,
  at the rate it is climbing. The 1,000 feet stays as the least.
- Sooner than the 1,000 feet, only an aircraft Departure has finished with: its level
  and heading read back, nothing given for traffic or the ground in force or owed, and
  no loss of separation predicted on the way to its level or for three minutes along it.
  And only to a centre, which does not refuse an aircraft still in Departure's sky.
- An aircraft handed on keeps its level in the shared record, no longer as this
  position's. Two aircraft of one position are kept apart by moving one of them, chosen
  by flight ID or by which is behind. Departure moves nobody it has handed on, but still
  counted that aircraft as its own, so where it was the one chosen neither was moved
  short of unsafe proximity, until Center gave it a level. The one Departure still has is
  now moved. This was so before, for as long as "contact" waited.

Worked over the recordings, with every call waiting as long as it did, time spent level
at the top goes from 14.2 to 7.8 minutes over 28 aircraft in kord/21, and from 33.5 to
25.8 over 38 in kord/20. Half are offered 16 and 7 seconds sooner, one in ten 50 and 61.
One aircraft in each flight is kept for traffic. Los Angeles does not change.

No words change. "Contact" comes a little lower in the climb.

**Left out.** A fixed minute more: Los Angeles does not need it.

**Not done.**

- The last call's wait is a guess at the next one's. Where the channel fills up in
  between, the aircraft still levels, which is most of what is left.
- An aircraft given no level or heading by Departure has no call to measure, and is
  handed on at 1,000 feet as before.
- Within the 1,000 feet an aircraft is handed on whatever is near it, as before.
- Once Center has one of a pair and Departure the other, each works its own and both may
  move: Center keeps five miles and Departure's turn gives three. That was so for any
  such pair, except that one chosen by Departure's rule was left to Center until Center
  gave it a level. That exception is gone. One rule for a pair of two positions would
  belong in `atc/contract`.
- Center's climb comes with its answer to the check-in, a second after it is decided.
  Nothing there can come sooner.
- "Radar contact" is 37% of what Departure says in kord/21 and 46% in kord/20, about ten
  seconds each. FAA JO 7110.65 5-3-6 asks for the position after identifying turns or the
  methods of 5-3-3 (ident, a change of code, standby), and not for a departure identified
  within a mile of the runway end. Leaving it out where it is not asked for would save
  about three seconds a call. The purpose of a vector has to stay (5-6-2).

Tests: `handoff_lead_test.go`, `test/scenario/handed_pair_test.go`. Not verified in the simulator.

## P67 — "radar contact" gave the position when nothing asked for it

Issue #1605. Simulated flight kord/22 out of O'Hare, 26 December 2026: 163 "radar
contact" calls, every one with a position such as "two miles south of Chicago O Hare
Intl". They were about 43% of the words Departure said there.

**What the order says.** FAA JO 7110.65CC, read on faa.gov on 27 December 2026.

- 5-3-1: "Before you provide radar service, establish and maintain radar identification
  of the aircraft involved".
- 5-3-2, the first method: "Observing a departing aircraft target within 1 mile of the
  takeoff runway end at airports with an operating control tower, provided one of the
  following methods of coordination is accomplished. A verbal rolling/boundary
  notification is issued for each departure, or a nonverbal rolling/boundary notification
  is used for each departure aircraft." Its note: "Nonverbal notification can be
  accomplished via the use of a manual or electronic 'drop tube' or automation."
- 5-3-2, the second: a target that "corresponds with a direct position report received
  from an aircraft".
- 5-3-3, beacon: ident, a change of code, standby, and, "EN ROUTE", a full data block
  automatically associated with an assigned discrete code.
- 5-3-4, "TERMINAL": an auto-acquired aircraft is identified when its data block shows and
  "the radar or beacon identification procedures have been used to confirm the identity",
  or it is being handed off by automation.
- 5-3-5: "Use more than one method of identification when [...] circumstances cause doubt".
- 5-3-6: "Inform an aircraft of its position whenever radar identification is established
  by means of identifying turns or by any of the beacon identification methods outlined in
  paragraph 5-3-3 [...]. Position information need not be given when identification is
  established by position correlation or when a departing aircraft is identified within 1
  mile of the takeoff runway end."
- 5-3-7: "RADAR CONTACT (position if required)."

**How this console identifies a departure.** Tower's handoff reaches Departure as the
aircraft lifts off, with its runway: the notice for each departure that 5-3-2 asks for.
Position reports follow every two seconds or so, before the pilot calls. That is the first
method, and 5-3-6 names it. It speaks of where the aircraft is identified, not of where it
is when it calls. Departure did not record having seen it there, only what it said later.

**Closed by** `departure/seen_departing.go`

- Departure records the first report of an aircraft Tower handed up that is in the air
  within a nautical mile (1-2-1) of the end of its takeoff runway.
- "Radar contact" to that aircraft then goes without the position, where the field is
  American or British. The climb, the heading and "vectors to" are unchanged (5-6-2).
- Everything else keeps the position: no handoff from Tower, a runway not on the diagram,
  an aircraft never seen within the mile, or one identified only by its code.
- Tower's next handoff starts again. What it said is kept when the flight's record moves
  from its last airport to this one.

Britain: CAP 493 (31 October 2025), Section 1 Chapter 6, identifies a departing aircraft
"within one mile of the end of the runway" (3B.1), and Table 3 answers "Pass Position" with
"No" for that method, inside controlled airspace and outside.

Worked over kord/22, all 163 calls lose the position: 8.4 words each, 3.4 seconds at 150
words a minute, 9 minutes in all and 14% of the words Departure said. The calls came 104
seconds after Tower's handoff at the median, and only 39 of the 163 within a mile of the
runway end, so a rule about where the aircraft calls would have shortened those 39 alone.
What a shorter channel does to the calls that wait on it was not modelled.

**Left out.**

- "Position correlation" for the assigned code. The order does not define it, its nearest
  method is a pilot's position report, and code methods are the ones 5-3-6 asks for a
  position after.
- Canada: NAV CANADA's MANOPS is not public and nothing published was found. ICAO states:
  Doc 4444 is not public and was not read. Both keep their words, as does a field that
  names no country.

**Not done.**

- CAP 493's Table 3 asks for no position after identification by code either, and inside
  controlled airspace does not ask for the pilot to be told they are identified at all.

Tests: `seen_departing_test.go`. Not verified in the simulator.

## P68: the direction of a turn was said and not sent

"Turn left heading zero four zero" was sent to an aircraft the console flies as heading 040
with no direction, so it turned the shorter way (found with Approach's A127, ABX583 at Miami
on 27 December).

**What changed.** A vector keeps the way it turns (`Vector.Turn`). The words of a turn for
traffic or for spacing, the traffic alert's "advise you turn", and the element are all made
from it. The alert read it back out of its own English before. "Fly heading" still sends no
direction. The words are the same.

**On the recordings.** 49 turns in kord/22 and 3 in kmia/1 went without a direction. None was
flown the other way: a turn for traffic or spacing is of 45 degrees or less. The 10 messages of kord/22 that say a turn and send no heading are all "verify readback" for
one already sent, as are the 33 that say "fly heading".

Tests: every scenario (`test/scenario/elements.go`). Not verified in the simulator.

## P69: a climb via a SID that names no altitude was nobody's

Simulated flight kden/3 out of Denver, 28 December 2026. UAL2381 and UAL2637, both on
Departure's channel, flew level at 8,434 feet and passed 0.24 miles apart; FFT3294 and
UAL596, at 8,000 and 8,434, 0.26. Departure gave none of the four a climb.

**Cause.** Delivery cleared 53 of the 98 departures that took off "climb via SID", on
PIKES3, PLAIN2, ROCKI7 and YELLO5. These begin at the DEN VOR and are filed as fixes with
no altitude (AIRAC 2612; one transition of YELLO5 has one). So the pilot had nothing to
climb to: a simulated one stops 3,000 feet above the runway. Departure takes a climb-via
to be the SID's own climb, gives no level at check-in and owes none, and Center gave the
climb after the handoff. The median of the 53 was level between 6,900 and 9,100 feet for
15 minutes. The 45 cleared "climb and maintain one two thousand" did not level there.
Arrivals wait and join their finals at 9,000: 38 of the 111 close pairs have one of
the 53.

**Closed by** `climbNotPublished` (`climb.go`). Where the SID names no altitude off the
aircraft's runway and onto its transition, a climb via it is answered at check-in as any
strip with a level above this airspace is: "radar contact, climb and maintain one two
thousand", or as much of it as is separated from everybody, with the rest owed. Where the
SID names one nothing changes, because "climb and maintain" would cancel its restrictions
(FAA JO 7110.65 4-3-2 e.5). Nor does it where the runway or the procedure is not known.

Worked over kden/3, heights changed and the way over the ground kept as flown: 41 of the
53 get 12,000 at check-in and the others within 1.3 minutes; 34 of the 38 pairs go and 2
new ones come (111 to 79). This is a model: the turns would differ.

**Left open, in Delivery.** It says "climb via SID" for every SID without a radar vector,
not only for one with published altitudes. Until the check-in the pilot still has no level.
With "climb and maintain" in the clearance this would seldom be needed.

Tests: `climb_not_published_test.go`. Not verified in the simulator.

## P70: a heading nobody heard stayed on record as given

**What was found.** 28 December 2026. Departure took a climb, a speed or a turn for traffic back when the call was never said, and not
any other heading. An alert now sends the older calls in line back (A143). Where the alert changed only the level, the heading sent back
stayed on Departure's record. Departure believed the aircraft was on it, checked the ground and the traffic along it, and did not give
it again. The same was so of "proceed direct", of a vector for spacing and of "resume own navigation".

**What changed** (`heading_unheard.go`). `State.Headings` keeps, for each heading with no word of it yet, the one it replaced. One that was
never said is taken back, as Approach does it (A143): what it replaced stands again, unless something newer has replaced it, whichever of
two is reported first. No readback of it is waited for. Then what it was for is decided again on a later report:

- the turn a departure is waiting for, as one the ground had kept back (`heldVector`);
- a direct or "resume own navigation", because the vector it was to end stands again;
- a vector for spacing, because the aircraft ahead no longer counts as dealt with.

**Left as it is.** A turn a pilot asked for, off a procedure that gives none by itself, is not given again: the pilot asks again. "Radar
contact" that was sent back with its climb is not said again either (Center's C113 does).

**What pilots hear.** The heading, a little later, where they heard nothing.

**Tests.** `heading_unheard_test.go`, `heading_unheard_internal_test.go`. Not verified in the simulator.

## A level is taken until the aircraft at it is seen leaving it (#1740)

The check this position makes before it gives a level now counts an aircraft at the level it is still flying, as well as at the
one it was given, until it is seen on its way (FAA JO 7110.65 5-5-5). The reasons and the numbers are in A148 (`docs/approach.md`).

## P71: a climb through the level of traffic it met was given

**What was found.** Center's C122, at a simulated Denver, is a hole in the check Departure makes too. A moment inside both minima was let
pass where the two were moving apart vertically, which an aircraft climbing through another's level is as soon as it is above it. At
Chicago, 30 December 2026, AAL1682 was climbed to ten thousand feet through SKW5241, level at 4,000 feet across its way. They passed at
1.2 miles.

**What changed.** `climbedThrough` also looks for an aircraft whose level the climb or descent goes through and that comes inside three
miles and a thousand feet on the way (FAA JO 7110.65 5-5-4, 4-5-1). The aircraft is climbed as far as is clear beneath it, and the rest is
owed.

**What pilots hear.** "Climb and maintain three thousand, expect higher", and the rest a minute or two later.

**What it costs.** The recorded pictures of six simulated runs were asked again: 511 climbs, 8 of them newly held or stopped lower. Of
those 8, 7 came inside three miles and a thousand feet.

**Tests.** `climbed_through_test.go`, from the recorded positions. Not verified in the simulator.

## P72: an aircraft told only "radar contact" was watched as if it had stopped climbing

**What was found.** Denver, simulated, 30 December 2026. ATN3358 called Departure at 6,500 feet, climbing to the 12,000 Delivery had
cleared. SKW3876 was a mile away and going to the same level, so no level was clear. Departure said "radar contact", owed it the level, and
the aircraft climbed on, as cleared. UAL2167 was level at 10,000 feet, coming across. Departure said nothing for 80 seconds, then
"descend and maintain niner thousand" at 1.5 miles. They passed at 0.27 miles and 488 feet.

The watch for traffic on every report aims at the level Departure gave. It had given none, so it took the aircraft to stay at the height it
was passing. Every arrival above it was then out of its way until the last seconds. This happens exactly where the check at the first call
found traffic: with no traffic a level is given. In two runs 54 departures were told only "radar contact" that way. 53 came inside three
miles and a thousand feet of another aircraft before they were given a level or handed on, and the watch saw 3 of those coming.

**What changed.** The watch, and the search for traffic to call, aim at the initial level on the strip until Departure gives another
(`climbingTo`). A climb via a SID carries no such level and is watched as before. The level a pilot reports is not used.

**What pilots hear.** Within seconds of "radar contact", an ordinary turn or level: "traffic, one o'clock, seven miles, one zero
thousand, B739, turn left heading ...", or "climb and maintain one one thousand". ATN3358 hears it 60 seconds earlier.

**What it costs.** About one departure in five at a busy Denver gets one more instruction. The climb waits until the traffic is by, as for any
other.

**Tests.** `initial_level_test.go`, from the recorded positions. Not verified in the simulator.

## P73: the initial level was in nobody's record

**What was found.** The same meeting. Approach worked UAL2167 and asks the shared record of levels where every other aircraft is going. Only
a level a radar position gave is in it. ATN3358 had been given none, so Approach took it to stop at the height it was passing, and
called it at three miles and alerted at half a mile.

**What changed.** Departure records the initial level when it identifies the aircraft, where no level is on record for it
(`recordInitialLevel`). A level for traffic that was never said puts the initial level back there, where it is what the aircraft is left with.

**What pilots hear.** Nothing from Departure. An arrival may be kept higher, or turned, for a departure climbing under it, as it already is for
a departure given its level.

**Tests.** `TestTheInitialLevelIsRecordedForTheOtherPositions`. Putting it back after a level that was never said has no test of its own. Not
verified in the simulator.

## P80: a terrain alert that did not play twice was not given again

**What was found.** Read in the code beside Approach's A136, 30 December 2026. No terrain alert has failed to play in a recorded flight that was looked at. One that did
not play was sent once more, and then nothing until the aircraft was clear of the ground, however long it flew on towards it.

**What changed** (`terrainAlert`), as Approach does it. After the two tries it is given again every 30 seconds while the ground is still ahead (`alertedAgainAfter`).
Those are said in turn and not ahead of everybody, because a cockpit that cannot speak would otherwise go first each time. One still waiting for the channel when the next is due is not said (`StaleAt`). One that played is said once, as before.

**What it costs.** Each one holds the handoff for up to a minute (`alertHandoffWait`), so while nothing plays and the ground is ahead the aircraft is not told to
contact the next position. It would not hear that either.

**What pilots hear.** The terrain alert again, once their radio works.

**Tests.** `TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead`. Not verified in the simulator.

## P81: an aircraft cleared to climb via its SID was never climbed off the top of it

**What was found.** In `kmia/2`, a simulated Miami of 1 January 2027, AAL1868 left 08R "climb via SID, expect flight level three six zero" on GLADZ4. The one altitude
that SID names is GAYTR at or above 5,000 feet, and the aircraft stopped there. Departure said "radar contact" and nothing else. It flew level at 5,000 for a minute
and a half, and was handed to Miami Oceanic at 13:27:35, twelve miles out, among the arrivals.

`clearedAltitude` has no level for such a clearance, `climbNotPublished` leaves a SID with an altitude to the SID, and `climbOn` climbed only from a level
somebody had assigned. So Departure never looked whether it could give the rest. The handoff itself was right: a minute before the edge of the published terminal area.

41 of the 48 departures Departure handed on in that run were never given a level, 45 of the 48 were level for more than half a minute, and five were then taken down by the
next position. (First written here as 59 of 68. Twenty of those had landed and taken off again: P82.) In `kden/14` (138) and `kord/30` (46) there were none: those clearances carry a level. Run again over the recorded traffic, Departure's own check would have
given 39 of the 41 that reached 4,000 feet a climb at once, 37 of them to 7,000, the top of its airspace.

Four more in the same run (ROU1651, DAL1211, AAL1497, AAL1254) were stopped for traffic at 2,000 to 4,000 feet and left there, although the traffic had gone. What they were
owed was the cruise the pilot had reported, which is not Departure's to give, and a level owed holds `climbOn` back.

**What changed.** `climbOn` takes the highest altitude the SID names (`topOfSID`) as the level such an aircraft is going to, and within a thousand feet of it gives the top of this
airspace, or as much as is separated. It waits while a fix ahead is to be crossed at, at or below, or between altitudes, because "climb and maintain" cancels that (FAA JO
7110.65 4-3-2 e.5). A level that is another position's is no longer owed by a resolution (`replacedLevel`).

**No dead end.** A climb traffic holds back is looked for again on every position report. The handoff at the boundary comes before it and waits for none of it: not the traffic, a readback that
never comes, or a climb that did not play, which is withdrawn and decided again. No timer and no state were added.

**What it costs.** One more call for nearly every departure at a field like Miami. They reach the centre sooner, and about 3,500 feet higher at the median in a
calculation from the recorded tracks. In it two of the 41 passed inside three miles of an arrival that came down through them, with nobody reacting.

**What is left.** A clearance outside the United States with a published climb (`PublishedClimb`) has the same gap. A top altitude that is only on the chart is not in the data.

**What pilots hear.** "Climb and maintain seven thousand, expect higher from Miami Oceanic", as they near the top of the SID.

**Tests.** `TestAnAircraftAtTheTopOfItsSIDIsClimbedToTheTopOfThisAirspace`, `TestTheClimbOffTheTopOfASIDWaitsForTrafficAndTheHandoffDoesNot`,
`TestAClimbDoesNotCancelACrossingStillAheadOnTheSID`, `TestAClimbViaSIDStoppedForTrafficIsClimbedAgain`. Not verified in the simulator.

**Flown in `kmia/3`**, the same day and field, up to 15:04, without the aircraft that had landed and taken off again:

| | `kmia/2` | `kmia/3` |
| --- | --- | --- |
| departures handed on | 46 | 43 |
| given a level by Departure | 7 | 43, all 7,000 feet |
| level flight before the handoff, median | 104 s | 0 s |
| level for more than 30 seconds | 42 | 0 |
| height at the handoff, median | 5,000 ft | 6,036 ft |
| takeoff to 10,000 feet, median | 430 s | 298 s |

None was climbed before it was within a thousand feet of its level, and none came within three miles and 950 feet of anybody in the fifteen minutes after passing 1,000. The two pairs in the
calculation above did not meet again, so it is not tested. No SID at Miami has a fix to be crossed at or below an altitude, so that wait is not tested either; three at Los Angeles do. AAL3105
and AAL2074 were given 6,000, and 7,000 six to eight seconds later.

## P82: an aircraft whose level nobody knew was handed on at 500 feet

**What was found.** In `kmia/3`, a simulated Miami of 1 January 2027, FFT2676 was told "radar contact" at 14:26:20 and "contact Miami Oceanic" four seconds later, at about 500 feet and two and a half miles from
the field. It was there by a fault of Ground's: it had landed, and was cleared for takeoff where it was to cross a runway. What Departure did with it is its own fault, and was done below 1,000 feet to 15 of the 20
aircraft in `kmia/2` that had taken off again the same way.

`leavingAhead` looks one and two minutes ahead, at the height the aircraft will have reached climbing toward its level. FFT2676 had no clearance and named no level, so it was held at 507 feet. Two minutes
on, the floor of Miami's terminal area is at 1,500 feet, and the sky under it is the map's Oceanic.

A real pilot would have met the same: one without a plan, and one cleared to climb via a SID, who names no altitude on the first call. This is read from the code.

**What changed** (`leavingAhead`). Where no level is known, the aircraft has to be leaving both held at its height and climbing. Under a rising floor it is not.

**Why not its own rate of climb.** That was the first idea. A rate can be zero for the first seconds or not reported at all, and the aircraft would again be handed on at 500 feet.

**No dead end.** It only keeps an aircraft that is still inside. Outside, under the floor, over the top or past the edge, it is handed on by where it is (`nextPosition`), which asks neither for a level nor a rate. At
the edge both heights are outside and it goes a minute before, as it did.

**What it costs.** An aircraft that does stay low, and told nobody, is handed on as it passes under the floor and not a minute before (FAA JO 7110.65 5-4-5 asks for before).

**What pilots hear.** No "contact" in the first minute after takeoff, when they have not said what they are climbing to.

**Tests.** `TestAnAircraftJustOffTheRunwayWithNoKnownLevelIsKept`, `TestAnAircraftWithNoKnownLevelIsHandedOnWhereverItLeaves`. Not flown, and not verified in the simulator.

## P83: an aircraft that levelled on its SID was not climbed where the transition names a higher altitude

**What was found.** In `klax/10`, a simulated Los Angeles of 1 January 2027 and the first there with P81, AAL2 left 25R on OSHNN1 with the BEALE transition, "climb via SID". The SID is to be crossed
at or below 3,000 and 5,000 feet at its first two fixes, and the aircraft levelled at 5,000. It flew there for three and a half minutes with 10,000 free above it, and was handed to Los Angeles
Center at 5,000.

P81 climbs an aircraft near the highest altitude the SID names. The transition names two, CAHIL at or above 15,000 and ZOOMM at or above 16,000, far beyond this airspace. So Departure waited for
15,000 feet, which the aircraft had no reason to climb to. All seven that flew OSHNN1 with a transition were left so (SWA1970, AAL118, FFT3156, AAL2, DAL8839, UAL1731, AAL814), level for 194
to 326 seconds. The four without one (SWA4175, AAL583, AAL307, SKW5008) were given 10,000 as they passed 4,000, and were not level at all but for one, for 12 seconds.

**What P81 did there.** 88 of the 99 departures were cleared to climb via. Those four got their level from it, and six more that had been stopped for traffic were climbed again. None of the
88 crossed a fix above an altitude it was to be at or below. Nobody flew ZILLI5 or KYLOW1. Eight of the nine on LADYJ4 stayed at 8,000, as published, until they were handed on, for 18 to 44 seconds.

**What changed** (`levelledAt`). An aircraft cleared to climb via its SID that is holding an altitude the SID names, with no fix ahead that limits it, has stopped there, and gets the top of this airspace.
One that is climbing through is left to its SID.

**No dead end.** It is looked at on every report, and the handoff at the boundary still waits for none of it.

**What it costs.** One more call for those aircraft. The level is given when the aircraft has levelled, so it holds 5,000 for some seconds.

**What is left.** An aircraft stopped for traffic is then climbed straight to 10,000, also with a fix ahead to be crossed at or below 5,000: five of the six, 12 to 30 seconds before the fix, which all
passed under 2,700 feet. The sixth, UAL1850, crossed LADYJ, published at 8,000, at 9,109, just after it was handed on. The level given for the traffic had already cancelled the SID (FAA JO 7110.65 4-3-2 e.5).

**What pilots hear.** "Climb and maintain one zero thousand, expect higher from Los Angeles Center", soon after levelling.

**Tests.** `TestAnAircraftLevelledOnItsSIDUnderTheTopOfItIsClimbed`, `TestAnAircraftLevelledBeforeACrossingIsNotClimbedOverIt`. Not flown, and not verified in the simulator.
