# Hardening Clearance Delivery

What is wrong with the Clearance Delivery controller, what the evidence for it
is, and the order it gets fixed in. Written from a live CYYZ session on
2026-08-31 running two console replicas behind HAProxy under `docker compose`,
with `qwen4:35b-a3b-q4_K_M` judging language and whisper transcribing.

Findings D1–D9 come from that session. D10–D17 come from cross-checking the
controller against the v1 state machine at `~/Documents/ATC`, which is where the
IFR cancellation that started this belongs. D18–D37 come from a second audit of
the current Delivery package, its 56 tests and use-case catalog against the
current public procedure available on 2026-08-31: FAA JO 7110.65BB and the
Transport Canada AIM 2026-1 RAC section. The FAA order is useful for the shape
of the job; the Canadian material decides where CYYZ behavior differs.

This is an inventory, not a claim that every item belongs in the first release.
Some are facility or jurisdiction profiles, some require facts this package
does not receive, and some are intentionally deferred. The important result of
the audit is that each has an explicit safe outcome and a model-backed scenario
instead of falling into `unknown` and "say again."

The rule this document works under is in `CLAUDE.md`: a finding whose fix lives
outside `internal/atc/delivery` stops and asks. Several findings below are that
kind and are marked so.

Progress is tracked in two places on purpose. This document holds the findings,
the procedure each cites and the argument for doing the work;
`internal/atc/delivery/use_cases.go` holds what a pilot does and does not get
today. Every use case there names the findings it answers and the milestone that
closes it, and a test fails if either side names something the other does not
have — because the two did drift, which is D19.

## Audit conclusion

Yes: the existing plan covered the visible happy path and several v1
regressions, but not the full real-world boundary of a Delivery position. This
audit adds 20 findings (D18–D37). The highest-risk omissions are not extra
phraseology: they are policy-profile selection, real-model acceptance testing,
compound/emergency speech, transcript and callsign grounding, full clearance
and readback integrity, operational altitude/SID selection, failed-transmission
compensation, shared code allocation, downstream strip continuity, release and
delay states, flight eligibility, and end-of-flight fencing.

"All use cases" is bounded deliberately by profile. The first acceptance target
is a controlled Canadian CYYZ departure over direct radio. Canadian
non-towered/FSS behavior follows as a second profile. FAA procedure,
non-airport/through clearances and alternate delivery media remain visible but
explicitly deferred, so passing the first profile cannot be misreported as
universal coverage.

## What the pilot actually got

One turn, copied out of the flight's conversation record in Redis:

```
pilot  Toronto delivery AC21 requests IFR to CYUL ready to copy.
atc    N050SB, cleared to Montreal Trudeau Intl as filed, climb and maintain
       flight level two niner zero, squawk zero two six zero.
atc    N050SB, verify clearance readback. cleared to Montreal Trudeau Intl as
       filed, climb and maintain flight level two niner zero, squawk zero two
       six zero.
pilot  Clear to Montreal Trudeau International as well. Climb and maintain
       flight level 2900, squat 0260. What is the departure frequency and
       initial climb attitude?
atc    N050SB, verify clearance readback. cleared to Montreal Trudeau Intl as
       filed, climb and maintain flight level two niner zero, squawk zero two
       six zero.
```

The pilot had to ask for two of the five elements of a clearance, and their
readback was never answered — the controller kept reading the clearance back at
them until they gave up. Both of those are findings below, and they have
different causes.

The original live findings cite FAA JO 7110.65BB where it states the relevant
rule clearly. CYYZ is a NAV CANADA field, however, so the second audit uses the
current public Transport Canada AIM RAC material for Canadian pilot/controller
behavior and treats FAA-only procedure as a separate profile. D18 lists the
primary sources and the first policy decision this distinction requires.

## Findings

### D1 — a clearance turn can never commit while the aircraft is moving

**Outside delivery. Decided and fixed in #582.**

This is the loop. It is not the destination/altitude loop; it is worse.

`internal/activation` publishes a world change per flight every
`WorldInterval`, which defaults to two seconds
(`internal/activation/worker.go:68`). Delivery subscribes to
`InputWorldChanged` and almost always decides nothing: `observe` returns
`contract.Outcome{NoActionReason: ...}` with no domain events at all until a
clearance is in force. But `runtime.Runner.Execute` commits regardless — it
reduces zero events into an unchanged state and calls
`store.Commit(ref, snapshot.Version, ...)`, which writes version+1
(`internal/atc/runtime/runner.go`). So an outcome that changed nothing still
bumps the controller's state version, once every two seconds, forever.

A transcript turn takes about three seconds, nearly all of it the LLM judgement
(`latency_ms=2789..3098` across ten calls in the session). It reads state at
version V, spends three seconds in the model, and tries to commit against V.
Between one and two world changes have committed by then, so the compare-and-set
always loses. `Runner.Execute` returns `ErrStateConflict`,
`runtime.Worker.Process` returns it up through `processAll` to `Run`, and the
supervisor logs `component failed, restarting` and backs off. The input is never
acknowledged, so it is redelivered and the whole thing runs again.

The state version in the model request IDs shows it directly — the same
transcript, ten times, against a version that climbs about fifteen per thirty
seconds, which is exactly one every two seconds:

```
16c130fded67-1-1-7:transcript:delivery:judge:32    14:14:42
16c130fded67-1-1-7:transcript:delivery:judge:50    14:15:12
16c130fded67-1-1-7:transcript:delivery:judge:66    14:15:43
16c130fded67-1-1-7:transcript:delivery:judge:81    14:16:13
...                                                (through 14:19:15)
```

Every one of those is a paid model call for a turn that can never land. The
pilot's readback was in that loop, which is why they were asked to verify it
forever.

Three separate things are wrong and they are all outside this package:

1. A no-op outcome takes a state version. A turn that reduces to identical
   state should not invalidate everybody else's read.
2. `ErrStateConflict` kills the component instead of retrying the input. A
   contended commit is the expected case in an HA design, not a component
   failure.
3. Retrying re-runs the model, because the judgement is fingerprinted on the
   state version it was made against (`input.EventID + ":delivery:judge:" +
   stateVersion` in `delivery/judge.go`), so the Redis completion cache misses
   every time. That fingerprint is Delivery's, but it is only expensive because
   of 1 and 2.

Two consoles make it no worse and no better: they publish the same world-change
event ID for the same window, and the runtime deduplicates the second, so the
version still moves once per window rather than twice.

**Decided.** Options 1 and 2 below, in #582. See "Cross-package decisions".

### D2 — Delivery forgets a half-collected request

**Inside delivery. Fixed in #584.** This is the destination/altitude loop
reported without SimBrief.

`clear()` builds a clearance from exactly two sources: the current turn's
judgement, and the filed plan. Nothing carries a value from one turn to the
next. `State` has a `Clearance` field, which is only ever set when a *complete*
clearance is issued; there is no record of a request in progress.

So with no filed plan:

```
pilot  request IFR
atc    say destination airport identifier.        (destination not_given)
pilot  CYUL
atc    say requested altitude.                    (altitude not given)
pilot  flight level two three zero
atc    say destination airport identifier.        (destination not_given again)
```

and around. Each answer satisfies the question that was just asked and discards
the answer to the previous one. With SimBrief the loop does not appear only
because `filed` supplies whichever element the pilot did not say this turn.

The judge prompt makes it worse: it has no intent for *answering the
controller's question*. A bare "flight level two three zero" has to be
classified `clearance_request` for its slot to survive at all, and a bare "CYUL"
likewise.

### D3 — the departure frequency is silently dropped at a multi-position field

**Resolved in #594, and not the way the earlier decision assumed.** The approved
answer was to pick the departure position serving the runway in use. That cannot
be done at the acceptance facility: CYYZ publishes both positions under the name
`Departures`, `StationView` carries no sector or runway association, and the SID
records carry no frequency either. There is nothing in the data to choose with.

The book gets there another way. 3-9-3 a.1 requires the departure control
frequency "except that it may be omitted if a SID has been or will be assigned
and the departure control frequency is published on the SID" — which is how a
real Toronto clearance avoids naming one of two sectors, because the frequency
is on the chart the pilot already has. So the frequency is omitted once a
procedure is assigned, and named as before at a field publishing exactly one.

A field that publishes several and has no procedure to assign still gets
nothing, and now records why.



**Inside delivery.**

`positionsFor` returns a channel only when the field publishes exactly one
station for the role, and `channelFor` discards the count. CYYZ publishes two:

```
1056 128800 Departures
1056 127575 Departures
```

so `Clearance.DepartureFrequencyHz` is zero and `clearanceWords` omits the
element with no trace that it did. The pilot asked for it out loud.

The rule that produced this is a good one — Toronto works three Ground positions
and picking one at random is worse than naming none — but it was applied to an
element the book requires:

- 4-2-1 j lists "Frequency and beacon code information" as a clearance item.
- 3-9-3 a.1: "Issue the appropriate departure control frequency and beacon code.
  The departure control frequency may be omitted if a SID has been or will be
  assigned and the departure control frequency is published on the SID."

**Decided.** Delivery picks the departure position that serves the runway in
use. `contract.Configuration` already answers the field's flow from its own
authored flows and its own reported weather, and Ground and Tower read the same
answer, so the frequency a pilot is sent to agrees with the runway they will be
taxied to. A field that publishes no flows falls back to the first published
position rather than to silence — which is what v1 did unconditionally, and is
still better than dropping a required element.

The one exemption is a SID, which we do not assign (D4). The Ground handoff has
the same shape — CYYZ publishes three `1053` rows, so the pilot gets "Contact
Ground" with no number — but that one is defensible: 2-1-17's exemptions
explicitly allow "Contact Ground" when the pilot knows the frequency in use.
Departure has no such exemption.

### D38 — the prompt can outgrow the model, and the first casualty was a mayday

**Inside delivery. Found and fixed in #594.**

Adding intents through M-D3 and M-D4 grew the judge prompt to twenty-two worked
examples. At that length `qwen4:35b-a3b-q4_K_M` stopped answering some inputs and
returned a run of `<pad>` tokens instead — exactly `num_predict` of them, so a
degenerate generation rather than a refusal or a formatting slip. The console
did the right thing with it: an unreadable judgement is a safe outcome, and the
pilot got "say again". The input it happened to fall on was
`mayday mayday mayday, Air Canada twenty one, smoke in the cockpit`.

Which is D13 arriving through a door nobody was watching. The intent existed,
the phraseology existed, the deterministic tests passed, and a mayday still got
"say again" — because the model had stopped producing JSON.

Two things came out of it. A judgement that cannot be *read* is now asked once
more under an id of its own, since the shared completion cache would otherwise
hand back the same unreadable text; that helps a transient failure and,
deliberately, not this one, because the same prompt at temperature zero fails
the same way twice. And six examples were removed from the prompt. Every case
they taught is covered by an utterance in the acceptance corpus, and every one
of those still passes without them: they were costing more than they bought.

The ceiling was then deliberately relaxed rather than designed around: M-D9
needed two more intents, and shaping a controller to fit a model's failure mode
is the wrong way round. What that costs is now measured rather than feared, and
it is recorded here because it is a fact about the deployment rather than about
the code.

The obvious response — run a different model — was measured and refused. On the
same corpus `gemma3:12b` misclassifies eight utterances where `qwen4:35b-a3b-q4_K_M`
misclassifies three, and one of the eight is the emergency behind a readback,
which is the single utterance in the corpus that matters most. It is also two
and a half times slower. The pad-token defect is real and the model with it is
still the better one; what would actually relax the ceiling is a model larger
than anything currently on the host.

One thing did come back into the code from it. A model asked to reason about a
hard case will sometimes think out loud — prose, a candidate answer, a
correction, a second candidate — and reading everything from the first brace to
the last then spans several objects and some English, which parses as nothing.
The judgement is now read as the first *complete* JSON object, which is stricter
than that span rather than looser: it is the one object the schema asked for.
Nothing repairs anything; an object that is not valid JSON still fails.

### D4 — no departure procedure, no initial climb, no "expect"

**Fixed in #594, reopened by a live CYYZ flight, and corrected.**

`Procedure.ClimbToFt` is not the altitude a controller issues. At Toronto it is
a thousand feet on a hundred and five of the published departures, because that
is where the first leg ends and the turn begins; "climb and maintain one
thousand" is not what anybody says.

What decides the altitude element is what kind of SID it is. 4-3-2 e.4 issues
"climb via SID" for a procedure with published crossing restrictions; e.5 issues
"maintain (altitude)" for one with a radar vector segment. They are not
interchangeable — note 2 under e.5 records that "maintain (altitude)" alone
cancels a SID's published altitude restrictions unless they are restated — so
saying the wrong one throws away the restrictions the procedure exists for.

The first fix applied the FAA altitude sentences at Toronto. That was the
remaining defect: the controller already selects a Canadian profile, and under
Canadian procedure assigning the SID incorporates the runway-specific initial
climb and published altitude unless ATC explicitly amends it. Saying "climb and
maintain (requested cruise)" made a filed flight level look like the SID's
initial assignment.

The live case also crossed two parser/selector gaps. CIFP writes Toronto's
parallel runway departures as `RW15B`; collapsing that to `15` meant they served
neither the selected `15L` nor `15R`. And DEDKI5 and BOMET8 both publish MIGLO,
so matching only the transition made the filed `DEDKI5 MIGLO` ambiguous. `B` is
now expanded to both runway ends and an explicit filed SID identifier wins
before transition matching.

`contract.Procedure` now carries whether a procedure is radar-vectored, from the
leg types `internal/navdata` was already reading, and Delivery assigns only that
kind. A climb-via procedure is left unassigned with a record of why, rather than
cleared with a sentence that would cancel its restrictions.

At a Canadian field the clearance now names the SID and transition and leaves
its published climb intact. The requested cruise remains a flight-plan fact for
downstream control; it is not published as the altitude the aircraft may climb
to from the runway.

The original finding follows.

The altitude element is the pilot's requested cruise, issued whole at the gate:
"climb and maintain flight level two niner zero". The code says why — Delivery
holds no traffic picture and no procedure, so the only altitude it will issue is
the one the pilot asked for. That reasoning has aged out: CIFP procedures are
decoded now, and `contract.Airspace` answers who owns the sky at a point.

The book's altitude element is 4-3-2 e:

> 1. Assign the altitude requested by the pilot.
> 2. Assign an altitude, as near as possible to the altitude requested by the
>    pilot, and (a) Inform the pilot when to expect clearance to the requested
>    altitude unless instructions are contained in the specified SID […]

with the phraseology

> CLIMB AND MAINTAIN (the altitude as near as possible to the pilot's requested
> altitude). EXPECT (the requested altitude or an altitude different from the
> requested altitude) AT (time or fix)

and the example "Climb and maintain five thousand. Expect niner thousand one
zero minutes after departure."

And 4-3-2 c.4(a) says to assign a SID including transition, or the filed route
when no SID is established for the route to be flown.

Issuing the cruise directly is *permitted* by 4-3-2 e.2 — it is the first
preference — so this is a realism gap rather than a violation. It is the one the
pilot noticed: they asked for the "initial climb altitude" because a real
clearance out of CYYZ has one.

### D40 — the initial climb, and the ceiling that decides it

**Inside delivery, with the airspace port added by approval. Found flying it,
2026-09-16.** Closes the original D4 finding above.

A clearance's altitude element is authority to climb, and a facility may only
give away sky it holds. Ottawa Terminal tops out at 12,500 feet, so "cleared to
Hamilton, climb and maintain flight level three four zero" handed an aircraft
twenty-one thousand feet of Montreal Centre's airspace before it left the gate.

4-3-2 e is written for this and in this order — e.2 assigns the level the pilot
asked for, e.3 assigns one as near as possible and says when to expect the rest.
e.2 is first because it is right whenever the requested level is available,
which is what this now asks rather than assumes. The old code assumed it always
was, and said so: "Delivery assigns no altitude of its own. Which level is
available is a traffic and procedure decision, and the console holds neither."
Half of that aged out — Delivery still holds no traffic picture and picks no
level to separate anybody, but which sky this facility owns is published.

So `contract.Airspace` reaches Delivery, the walk finds the highest whole
thousand this facility owns over its own field, and the clearance carries
"climb and maintain one two thousand, expect flight level three four zero one
zero minutes after departure". Only where the clearance carries an altitude of
its own: under climb-via the chart assigns the levels and under a published
climb the SID does, and holding an aircraft down against either would amend a
procedure this position never read.

The strip splits to match. `AltitudeFt` is what the aircraft may climb to now
and `CruiseAltitudeFt` is where it is going — two facts, because every position
after this one reads the first and some want the second. Added rather than
repurposed, so a strip written by an older console still reads correctly.

**The ceiling is the terminal area, not the control zone.** One TRACON serves
several fields and the boundary file has to file its volume under one of them:
Ottawa's is published under CYND, the executive airport across the river.
Requiring the identifier to match stopped the walk at the top of the tower's own
zone and would have cleared a jet filed for the flight levels to three thousand
feet. Departure had the same defect on the same field and it is decided the same
way in both — by role. It is written up as P9 in `docs/departure.md`.

Verified against the live dataset: `Delivery initial climb (walk from 1000,
cleared FL340): 12000`.

### D41 — the ATIS, and where a letter may honestly come from

**Inside delivery, with `internal/atis` and one new outbound call by approval.**
Closes D6 and D17.

An ATIS is two things and only one of them was missing. The conditions are the
field's own real observation — X-Plane downloads per-airport METARs in
real-weather mode, the plugin sends the whole file, and this console has stored
them since `internal/weather` — and the runway is `contract.Configuration`.
What nothing could answer was the letter.

The first plan was to derive one, which is what v1 does and what its package
says it had to: *"X-Plane does not expose an ATIS text or letter to plugins, so
the console produces its own"* — verified in v1's `docs/data-sources.md` against
the SDK weather-sources doc and the community dataref list, and the shipped
plugin reads nothing of the kind either.

The better answer was asked for from the cockpit: **read one where somebody is
really broadcasting it.** `data.vatsim.net` publishes an `atis_code` and the
broadcast text for every field with an ATIS connected, and that is a real
information letter — a person chose it, it advances when they amend the
broadcast, and every pilot at that field is reporting it. Nothing derived can be
as good, because a letter is a fact about a facility rather than a function of
the weather.

So: the network first, the field's own observation second.

Three things about the network decide how far it is trusted.

**It is usually absent.** Ninety fields worldwide had an ATIS connected when
this was written and none of them were Canadian. For flights out of CYOW the
fallback *is* the path; the network is the exception, not the rule.

**It describes VATSIM's world.** The network runs real weather and so does
X-Plane in real-weather mode, so the two usually agree — but a pilot flying
historical or hand-set weather is not in the network's sky. So what is taken
from it is the letter and the words, and never the runway: the runway on the
broadcast is always this console's own answer, because whatever the ATIS says,
the runway on it has to be the one Ground taxies to and Tower clears onto. A
network ATIS naming a different runway is a facility running a different day,
and repeating it would have a pilot read back one runway and be taxied to
another.

**It is somebody else's API.** The feed is 1.7 MB and updates every fifteen
seconds; an ATIS changes hourly. One console fetches for the fleet under a Redis
lease every two minutes, everybody else serves the stored picture, and the
network being unreachable keeps the last one rather than becoming an error a
controller sees. It was the second and last outbound call this console made.

The feed was removed from `cmd/console` on 12 November 2026, with its
`-vatsim-atis` flag: every field's letter is now this console's own.
The reader itself was deleted on 7 December 2026 (#1383).

D17's four states are four answers and they are kept apart, because the one that
matters is the easiest to get wrong: **a console that cannot see an ATIS has not
learned that the field has none.** "Ottawa has no ATIS" is a statement about a
facility, and this controller may only make it when the field's own published
data says so. The other three — current, stale, and broadcasting-but-unreadable
— each have their own behaviour and none of them claims anything about the
facility.

Verified against the live network and live Redis:

```
CYOW  nobody broadcasting -> falls back to the field's own observation
EDDF  information E on 118730000  (6 lines, updated 16:21:55Z)
KLAX  nobody broadcasting -> falls back to the field's own observation
EGLL  information L on 128080000  (6 lines, updated 16:22:05Z)
cached stations: 71
```

The feed's own bytes are the test fixture, so the parser is checked against what
the network actually publishes rather than against a description of it.

### D42 — the correction told the pilot to climb to a level this facility does not own

**Inside delivery, plus the shared readback check. Found flying it,
2026-09-16.** The first flight with D40's initial climb on it.

```
DELIVERY  AC21, cleared to ... climb and maintain one two thousand, expect flight
          level three four zero one zero minutes after departure, ... squawk 1374.
PILOT     Clear to CYHM ... Climb and maintain 12000. Expect flight level 34010
          minutes after departure. ... Squawk 1374. I have information alpha AC21.
DELIVERY  AC21, negative, climb and maintain flight level three four zero.
```

The readback was right. The answer was wrong twice over — it rejected a correct
readback, and the correction it gave named FL340, which is the level D40 exists
to stop this facility handing out.

Three separate defects, and they compounded.

**The correction quoted the cruise.** `correctionFor` and `expectedValue` both
read `clearance.AltitudeFt`, which is now the level the flight is working toward
rather than the one it was cleared to. `Clearance.assigned()` existed already —
the strip was using it — and these two were not. They are the whole of what a
correction says, so the one place that had to change was the one place that had
not.

Alongside it: the initial was always spoken in feet, hardcoded. That is right at
Ottawa and wrong at a field whose transition altitude is below twelve thousand,
so the clearance now decides it the same way it decides the cruise's, against
the field's own transition altitude, and the correction says it the way the
clearance said it.

**The transcriber ran two numbers together.** "Expect flight level three four
zero one zero minutes after departure" came back as "flight level 34010" — no
pause between the level and the time. A comma fixes it, and the comma is real
phraseology rather than a workaround: the time is a separate element.

**And the model read our own phraseology as a different altitude.** Its verdict
was `expected: "one two thousand (12000)", heard: "12000"` — the same altitude
quoted on both sides while insisting they differed — and its prose said why:
*"The prompt says 'climb and maintain one two thousand' which is 1,200 feet."*

"One two thousand" is correct and is not being changed. ICAO Annex 10 Vol II
5.2.1.4.3 sends whole thousands "by pronouncing each digit in the number of
thousands followed by the word THOUSAND", with 10 000 → "ONE ZERO THOUSAND" as
its own example; FAA 7110.65 2-4-17 is the same. The prompt already carried the
rule and the model ignored it, so two things changed instead:

- The shared check now compares quoted values **by number as well as by
  spelling**. A verdict naming one altitude as both the expected value and the
  heard one has named no difference, whatever it thought the words meant, and
  becomes `unverified` — "say again" — rather than a confident wrong correction.
  It can only ever turn an "incorrect" into "say again" and never into
  "correct", which is the safe direction for a guess about what a model meant.
- The prompt gained an explicit rule that the digits in front of "thousand" are
  the thousands, and the live exchange above as a worked example. Models follow
  examples better than rules, which is why the rule alone was not enough.

The prompt also now says that a level the controller told the pilot to *expect*
is passed-along information rather than a clearance: garbling it is not getting
an altitude wrong. `PromptVersion` is `readback-v2`.

### D5 — the altimeter is dropped whenever the simulator's METAR is stale

**Inside delivery.**

`pressure()` has two different errors around `staleObservation` (90 minutes).
From 60 through 90 minutes it reads the setting as though it were current; after
90 minutes it returns nothing. The CYYZ observation in Redis at the time of the
clearance:

```
"observed_at":"2026-08-30T18:00:00Z"   "altimeter_inhg":30.09
"raw":"CYYZ 301800Z 20008KT 190V250 15SM FEW030 BKN068 BKN260 21/17 A3009 ..."
```

The clearance went out at 2026-08-31T14:13Z — the setting was twenty hours old,
so it was dropped, and the clearance carried no altimeter at all. The
simulator's real-weather file is what it is; the console reports what the pilot
is flying in, and that part is correct.

Silence is the one answer the book does not offer:

- 2-7-2 c.2: "Issue the altimeter setting: […] TERMINAL. To all departures."
- 2-7-2 a/b give phraseology for exactly this case: "(If the altimeter is more
  than one hour old), THE (facility name) ALTIMETER (setting) MORE THAN ONE HOUR
  OLD."

So an old setting is said, with the words that say it is old. The tests need the
actual boundaries: 59:59, 60:00, 60:01, 89:59 and 90:01, plus a report whose
timestamp is in the future. They also need the simulator-clock decision made
explicit: comparing historical or manually-set simulator weather with the host
wall clock otherwise labels the pilot's present weather stale for the wrong
reason.

### D6 — there is no ATIS projection, and nothing takes its place

**Inside delivery, partly.**

The console generates and stores no ATIS. That does not mean the real facility
broadcasts none: CYYZ does, and a missing console feed must not be turned into
the false radio statement "this field has no ATIS." FAA 2-9-2 c.2 covers a
pilot unable to receive the service: issue the current weather, runway in use,
approach/departure information, pertinent NOTAMs and airport conditions. The
departure-information list in 3-9-1 includes runway in use, surface wind and
altimeter.

The console holds all three — `contract.Weather` for wind and pressure,
`contract.Configuration` for the runway in use — but Delivery only receives the
first port. Most of 3-9-1 is Ground's and Tower's responsibility; Delivery's
share today is the altimeter in D5. What it must not do is claim or verify an
information letter without an authoritative ATIS edition behind it.

Recorded here so the next controller's hardening picks up the rest rather than
each one inventing its own answer.

### D7 — the clearance limit omits the word "airport"

**Inside delivery. Fixed in #598.** Said after the field's published name and
after a spelled identifier alike, because the limit is an airport either way.

We say "cleared to Montreal Trudeau Intl as filed". 4-2-1 b.1 and 4-3-2 b.1(a):
"When the clearance limit is an airport, the word 'airport' must follow the
airport name. PHRASEOLOGY— CLEARED TO (destination) AIRPORT."

The word is not decoration: it is what distinguishes an airport clearance limit
from a NAVAID or a waypoint with the same name.

### D8 — a transcription slip reissues the whole clearance

**Inside delivery.**

Whisper rendered the pilot's readback of FL290 as "flight level 2900".
`requestedAltitude` accepts 2900 — it is in the 1000..60000 band and a whole
hundred — so `readback` compares 2900 against 29000, calls it a mismatch, and
answers "negative" with the entire clearance again. The same happens when the
model does not fill the `squawk` slot at all: `spokenCode("")` is `""`, which is
never equal to the assigned code, so a readback that was fine gets rejected.

The check itself is right — 2-4-3 requires the items read back to be correct —
but "the transcriber dropped a digit" and "the pilot read back the wrong level"
are being answered identically, and the second answer is the expensive one.

### D9 — "as filed" when nothing was filed

**Inside delivery. Fixed in #598.** Said only when a route was actually read.
4-3-3 allows the abbreviated form when the filed route is unchanged and the
facilities concerned have it; with nothing filed neither condition holds, and
the words were deferring to a route nobody had seen.

A clearance with no route element is not a complete one — 4-3-2 d wants a route
and this controller cannot invent one — so it records that it has none rather
than covering the gap with phraseology.

`Clearance.FromFiledPlan` records whether *some element* came from a plan, and
`clearanceWords` says "as filed" either way. It does not establish that a route
was filed: a plan with only a destination or cruise level makes the flag true,
the route string is never checked, and the route is not copied into `Clearance`.
The plan's origin is also ignored, even though `contract.FlightPlan.Origin`
exists specifically so a plan for a different departure can be rejected.

FAA 4-3-3 permits an abbreviated departure clearance only when the filed route
is unchanged and the facilities concerned have the route information. With no
valid filed route the real choices are to collect/process an airfile, direct the
pilot to the facility that can, or refuse/stand by; "as filed" is not a fourth
choice. D23 expands the same problem to route integrity and plan revisions.

### Not merely a Delivery phraseology finding

The aircraft is addressed as `N050SB` while the pilot calls themselves `AC21`.
The authoritative callsign comes through `internal/flight`; Delivery must not
guess a replacement from prose. But `runtime.addressed` only checks the value it
was given, and only when that value is non-empty. Delivery also does not compare
the pilot's announced identity with that fact. The upstream source mismatch and
Delivery's safe handling are separated in D34 rather than dismissed as wording.

## Cross-check against v1

The v1 console at `~/Documents/ATC` modelled all of this as one 12-dimension
state vector over a 27-event pilot catalog
(`console/internal/atc/core/event.go`, `core/session.go`,
`docs/STATE_MACHINE.md`). This rewrite deliberately does not have that: one
shared engine and one shared event catalog across seven seats is the thing the
controller rule exists to prevent. But the *list of things a pilot says on a
delivery frequency* is not architecture, it is the job, and v1 got further down
it. Everything below is a hole this rewrite has and v1 did not.

Delivery accepts six intents: `radio_check`, `contact`, `clearance_request`,
`vfr_request`, `readback`, `squawk_report`. Everything else is `unknown`, and
`unknown` is "say again". That is the shape of most of what follows.

### D10 — a pilot cancelling IFR is answered with "say again"

**Inside delivery. Fixed in #597.** Reported live, and the first thing anybody
noticed about this controller.

Answered with 7110.65BB 4-2-10 b and nothing else — "(call sign) IFR
cancellation received" — because 2-1-4's note makes cancelling solely the
pilot's prerogative. There is nothing here to approve, refuse or argue with;
only to hear, to say so, and to stop believing.

Everything the console believed because of the clearance goes with it. The
readback timer stops chasing them, the transponder check stops measuring them
against a code they handed back, and Ground stops expecting them. Cancelling
something nobody holds is answered plainly rather than as "say again", because
those words arrived perfectly well.

v1 had `cancel_service_or_clearance` as a first-class event, `ClearanceCancelled`
and `ClearanceCancelRequested` in its clearance dimension, and a handler whose
comment records the live finding that produced it:

> "Cancel IFR" / cancel service actually cancels: the clearance is marked
> cancelled and the controlling service ends, so the session degrades to
> monitor-only rather than silently keeping an active clearance (2026-07-19 live
> finding).

It records a second one too — the closeout phraseology has to be scoped to the
turn that cancelled, because rendering it off session state made a "loud and
clear" sixteen minutes later answer with an IFR cancellation (2026-08-17).

We have neither the intent nor the state. `State.Clearance` can only stop being
in force through `clearanceWithdrawn`, which fires when the *aircraft never
received* the transmission — not when the pilot gives it back. So a pilot who
cancels stays cleared: the readback timer keeps chasing them, `observe` keeps
checking their transponder against a code they have abandoned, and the handoff
to Ground still stands.

### D11 — a pilot asking a question is answered with "say again"

**Inside delivery. Fixed in #593.** Answered from what was issued and from
nothing else: the departure frequency, the assigned level, the code or the
limit, or the whole clearance again in the words it went out in. An element this
controller does not hold is said to be missing rather than invented — which is
the answer the pilot in the live transcript should have had. A question about a
clearance nobody has been given is told there is none, which is not the same as
say again.

The live transcript ends with "What is the departure frequency and initial climb
attitude?" — a question, which is not one of the six intents, so the best
possible outcome was "say again". v1 had two events here:
`request_information` and `query_or_clarification`.

This one compounds with D3 and D4: the elements were missing, the pilot asked
for them, and the controller could not hear the question. Fixing D3 and D4
removes the reason to ask; this removes the cliff when they ask anyway.

### D12 — no "unable", no amendment, no change of destination

**Inside delivery. Fixed in #597.**

"Unable" is now its own act, and it changes nothing. The clearance stands: this
controller does not withdraw one because somebody said they cannot take part of
it, and it does not invent a different one either — the only altitude it will
issue is one the pilot asked for, so it asks. A refusal that does not say which
part is asked which part rather than guessed at.

An amendment turned out to be half-built already. A request for a different
destination or level while holding a clearance replaced it, kept the same code,
and said it as though it were the first clearance of the day. It is now said as
an amendment (4-2-5), because a pilot who has written the first one down needs
to know before the words start that this replaces it. Asking again for what they
already hold is still the same clearance said again.

v1 never finished this: its own gap list named pre-departure amendment as the
one unimplemented item it had.

The original finding follows.

v1 carried `unable`, `request_change` and `divert_or_destination_change` as
events and `ClearanceAmending` as a state. A pilot who answers a clearance with
"unable flight level two niner zero" or "we need to change destination to CYOW"
gets "say again" here.

Worth being accurate about the precedent: v1 never finished this either. Its own
gap list names PC-05, pre-departure clearance amendment, as the one unimplemented
item — "`clearance_amendment` kind not yet defined". So "unable" is a regression
from v1 and amendment is a shared gap.

### D13 — an emergency on the delivery frequency is answered with "say again"

**Inside delivery. Fixed in #591.** Distress and urgency are separate intents,
kept apart because the book does (10-1-1 b) and because only distress has the
right of way over all other air traffic (2-1-4 a). Neither needs the word:
10-1-1 c says that when "mayday" is not used and you believe an emergency
exists, you handle it as one, so smoke in the cockpit is distress on its own.
The answer acknowledges and asks intentions — the one item of 10-2-1 a's minimum
this controller does not already have — and a clearance nobody has accepted is
withdrawn rather than chased for a readback. It does not coordinate or alert
anybody: that is 10-1-3's maximum assistance and needs a facility this console
does not model.

v1 resolved `distress_mayday`, `urgency_pan_pan`, `minimum_fuel`,
`equipment_failure`, `medical_or_injury` and
`security_or_unlawful_interference` through a universal rule that ran *before*
the per-phase handler, so no seat could fail to hear one.

This rewrite put the equivalent in the contract and never wired it up:
`contract.CategoryEmergencyAssistance` exists, and
`internal/transmission/transmission.go` already lets that category interrupt
speech already in progress — but no controller has ever produced one. An
aircraft declaring at the gate gets "say again."

### D14 — v1 had turn memory by name

**Inside delivery. Fixed in #584.** This is D2 seen from the other side, and it
settled the shape of the fix.

v1's state vector carried `pendingEvent` and `pendingSlots` as first-class
flags, described as "turn memory", precisely so that a controller's question and
the pilot's answer were one negotiation rather than two unrelated turns. D2 is
not a new problem to design around; it is a v1 mechanism this rewrite dropped.

### D15 — "roger" gets "say again"

**Inside delivery. Fixed in #593.** Answered with nothing, which is what a
finished exchange sounds like: a controller who says something back to "roger"
has started another one, and on a shared frequency that is a transmission
somebody else was waiting to make. A position report on a delivery frequency is
still `unknown` — this is about a pilot wanting nothing, not about them
reporting something.

v1 had `acknowledgement`, `report_state`, `position_report` and
`non_pertinent_or_social` (with a whole `conduct` dimension for the last).
Delivery has none of them, so a bare "roger", a position report, or a pilot
saying good morning all produce "say again" — which invites another
transmission, which produces another "say again."

### D16 — clearance void time is not modelled

**Inside delivery. Fixed in #609.**

Which fields need one is a published fact rather than a guess: a field that
publishes a Tower position releases its own departures, and a field that
publishes none has nobody to. The clearance at the second kind carries its own
limit, in both halves — when it stops being a clearance, and by when to say what
you are doing if you are still on the ground.

The expiry is the part the finding is really about, and it is right: **the
clearance is marked, not deleted.** A void time that passes cancels neither the
flight plan nor the route. What it withdraws is authority to depart, until a new
release, so the route, the level and the code all still stand and the strip
still carries them — with `Void` set, so a position reading it sees an aircraft
that is not departing on it. Asking again is a request for a release rather than
a repeat of the same words with a passed time in them.

Two cases that are easy to get backwards, and are tested: an aircraft seen
airborne before the time has done what the time was for and is left alone; an
aircraft nobody can currently see has not demonstrably gone, and the void time
applies.

The ten minutes is a controller judgement stated as one. Real void times are
tied to a release window from the controlling agency and this console has no
release to tie one to.

Original finding follows.

v1 had `voidTimeActive` and a `SysVoidTimeExpired` timer. A towered field does
not normally give a clearance void time to the pilot; a field without an
operating tower does, as part of its release procedure. A void-time expiry does
not cancel the IFR flight plan or the route clearance — it withdraws authority
to depart IFR until a new release is acknowledged. The state therefore cannot
model it by deleting `Clearance`.

Recorded because Delivery can be reached at such a field today.
D27 expands this into the rest of the release and delay lifecycle.

### D17 — "with information Bravo" means nothing here

**Inside delivery.** Ties to D6.

v1 set a `CheckATISCurrency` flag on initial contact and check-in, and had an
`InformationCurrency` state and a `SysAtisCurrencyPrompt` initiative. The pilot
in the v1 fixture opens with "ready to copy with information Bravo".

The v1 behavior is not enough to copy. This console has no ATIS projection (D6),
but that does not prove the field has no ATIS. Delivery needs to distinguish:
the field publishes no ATIS; it publishes one and the reported letter is
current; the reported letter is stale or unknown; and the ATIS source is
unavailable. Only the first permits saying that no ATIS service exists.

## Findings added by the second audit

### D18 — "real-world Delivery" needs a jurisdiction and facility profile

**Cross-package policy decision before phraseology work. Decided and fixed in
#587.** The profile is chosen from the country the dataset already publishes for
the field — apt.dat's `1302 country CAN Canada`, parsed by `internal/navdata`
and previously dropped at the contract boundary — rather than from the field's
identifier. `contract.Airport` gained `Country` and `cmd/console` now carries
it; that was the approved change outside this package. Canada/controlled is the
default and every flight records which profile it was worked under and whether
the field named a jurisdiction this controller knows.

The controller currently mixes globally useful data-driven behavior with one
hard-coded procedure set. Transition altitude and pressure units correctly come
from the airport and observation, but readback requirements, VFR code practice,
SID wording, clearance delivery scope, and release procedures differ by
jurisdiction and sometimes by facility directive.

The conflict is concrete. FAA 2-4-3 requires every clearance or instruction to
be acknowledged and every item actually read back to be correct. Transport
Canada AIM 2026-1 RAC 6.1 says a ground departure clearance containing a SID
may normally be acknowledged with callsign and assigned code, plus a SID
altitude only when ATC amended it; a full readback remains available or may be
requested. The current code has one global `requiresReadback` boolean and one
validator for every airport, so it cannot model both.

The first supported profile should be stated explicitly. Recommendation:
**Canada/controlled aerodrome, with CYYZ as the acceptance facility**, followed
by Canada/non-towered/FSS and then FAA towered/non-towered profiles. A profile
selects procedure and phraseology; it must never turn model output into policy.

Primary public references used for this audit:

- [Transport Canada AIM 2026-1, RAC](https://tc.canada.ca/sites/default/files/2026-03/aim-2026-1_rac_en.pdf), especially 4.2.2, 4.2.5, 6.1 and 7.3–7.6.
- [FAA JO 7110.65BB, Chapter 4](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap_4.html), especially 4-2-1 through 4-3-8.
- [FAA 2-4-3, pilot acknowledgement/readback](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap2_section_4.html).

### D19 — none of Delivery's tests call the real language model

**Test gap. Closed in #586 and #590.** `make test-model` runs fifteen
utterances — plain, abbreviated, and damaged the way this console's own
transcriber damaged them — through the production prompt, schema, parser and
confidence gate against the configured Ollama, and asserts the intent the
controller committed and what it said back. First run, `qwen4:35b-a3b-q4_K_M`: 34
calls, none misheard, 1.17s each. The same words twice reach the same decision.

`go test ./internal/atc/delivery` passes 56 tests, but every pilot-language path
uses `judging` or `speaking`, both of which return prewritten JSON. The tests
prove the policy after an intent has been selected. They do not prove that the
production prompt and configured Ollama model can recognize the words a pilot
actually uses, including the live transcript that started this document.

This is especially important because several proposed milestones add intents.
A fixed stub can make `cancel_ifr` look implemented even when the real model
classifies every cancellation as `unknown`. Every pilot-initiated use case below
therefore needs at least one end-to-end scenario using the production prompt,
parser, confidence gate and a real configured model. Mock airports, plans,
weather, timers, coordination and delivery results remain desirable: the
language boundary is what must not be mocked in that acceptance layer.

The catalog was not a reliable completeness gate either. It omitted most of
D10–D37, marked the old-weather behavior implemented despite D5, and its
`DEL-AMEND-001` note still said Tower and Departure did not exist. Half of that
is now mechanical: a `UseCase` names the findings it answers and the milestone
that closes it, and `traceability_test.go` fails when a finding here has no use
case, when a use case names a finding or milestone this document does not have,
or when unimplemented work is neither scheduled nor deferred. The catalog now
carries every finding except D1, which was the runtime's.

The third leg landed with the acceptance layer in #590. A use case a pilot
starts by talking is marked `Spoken`, the corpus names the use cases each
utterance exercises, and a test in the ordinary build fails when a spoken use
case has no words to prove it with. `make test-model` then puts those words to
the configured model through the production prompt, parser and confidence gate.

Two limits, stated rather than left to be discovered. The corpus proves the
intents a pilot can produce today, so it grows with every milestone that adds
one — an intent added to the prompt and never spoken to a real model is exactly
the gap this finding was about. And the provider's seed is pinned inside
`internal/llm`, so the suite repeats the corpus at one seed rather than across
a declared set; varying it is the stronger test and needs a knob outside this
package.

### D20 — the readback contract is incomplete and its timer is not tied to the clearance

**Inside delivery, with the policy profile from D18.**

The current validator requires a squawk, optionally checks altitude, and ignores
the clearance limit, route, SID/transition, departure frequency, restrictions
and callsign. It accepts a readback that omits the altitude entirely and accepts
any wrong element the prompt has no slot for. Conversely, it rejects a Canadian
SID acknowledgement unless the model supplies the exact code slot, without a
profile saying why that abbreviated acknowledgement is sufficient.

There are two lifecycle errors behind the words:

1. After two unanswered reminders the code leaves the clearance in force and
   stops asking. That is not an accepted clearance, and it must not be allowed
   to look like one in handoff or downstream state.
2. `handleTimer` switches only on `input.Timer.Kind`, not its ID. A correction
   or replacement schedules a new readback timer without cancelling the old
   one, so the superseded timer can remind against the current clearance early.

The required readback elements must be derived from exactly what was issued and
from the active policy profile. Tests need correct, incomplete, wrong, omitted,
extra and stale readbacks; a wrong-aircraft/callsign acknowledgement; a SID with
and without amended altitude; a full readback requested by the controller; and
old timer events arriving after correction, amendment, cancellation and handoff.

### D21 — one transmission can contain only one act

**Inside delivery. Fixed in #591.** The judge returns the act to answer plus an
ordered list of everything else the pilot said, and deterministic code decides
which is which — an aircraft in distress has the right of way over all other air
traffic, and that is not a judgement about language. One act is answered and the
rest are recorded, because a controller that hears two things and writes down
one cannot answer the second later. Two requests that would each decide which
rules the flight leaves under are refused rather than ranked.

Getting there cost two schema revisions and the acceptance suite caught both,
which is the clearest argument for that suite this document has. An `acts[]`
list made the model measurably worse at classifying single-act turns and made it
emit malformed JSON; the flat primary-plus-`also` shape the finding also allowed
restored it. Then `also` entries with an empty `slots` object produced
`"slots:{}` — a key missing its closing quote — often enough to lose whole
transmissions, so the prompt now asks for the key to be omitted when there is
nothing to put in it. Neither would have been visible against a stub.

The judge schema returns exactly one intent. Real turns are compound:

```
cleared as filed, squawk 4231; what was the departure frequency?
unable the SID, request vectors
cancel IFR, we will depart VFR to the north
mayday, smoke in the cockpit, shutting down at the gate
```

Whichever act the model selects makes the others disappear. D11's question can
be lost behind a readback; D12's alternative can be lost behind `unable`; D13's
emergency can be lost behind a request. The prompt needs a bounded ordered act
set or an equivalent explicit primary/secondary schema, with deterministic
priority: emergency first, then rejection/readback, then cancellation or
amendment, then information. Incompatible acts must produce clarification, not
a model-chosen clearance.

### D22 — transcript uncertainty is ignored, and every radio check is "five"

**Partly fixed in #592.** The gate and the honest radio check are done; the
evidence-span half is not.

A transmission the transcriber could barely read can no longer issue a clearance
or accept one back. The floor is measured rather than assumed, and measuring it
was the finding: the only two transmissions this console has had from real radio
scored **0.823** and **0.817**, so a gate anywhere near 0.8 — which is where
taste would have put it — would have refused both, including the one that
worked. It is a floor against unusable audio and not a filter against
mishearing. Six thousandths separated the clean transmission from the one that
came back saying "squat" for squawk, so whisper's confidence does not see that
class of damage at all; catching it is D8's job in M-D8.

An emergency and a radio check are never gated. Refusing to hear a mayday
because the audio was poor is the worst trade available, and a pilot whose audio
is poor is exactly who is asking for a radio check.

The radio check no longer says five. The scale runs one to five and this console
has no instrument for any of them; what it has is the transcriber's own
confidence, which supports a binary — there were words it could read, or there
were not — so it says which.

Still open: authority-bearing slots carry no transcript-grounded evidence, so
policy still cannot prove that `23000`, `CYYZ` or `4231` came from what the
pilot said rather than from the model. That is `DEL-LANG-003`.

`contract.Transcript.Confidence` is included in the model's context but never
checked by deterministic policy. If STT returns plausible words at very low
confidence and the language model is confident about those words, Delivery can
issue a clearance from unreliable evidence. D8 is one visible artifact of the
larger problem.

The normalized slots have no evidence spans either. The prompt tells the model
not to invent a value, but policy cannot prove that `23000`, `CYYZ` or `4231`
actually came from the transcript before acting on it. Authority-bearing slots
need transcript-grounded evidence that deterministic code can validate (while
still letting the LLM decide meaning); a confident hallucinated number must be
treated as unheard, not resolved into a real clearance.

The other side is `radioCheckWords`, which always reports readability five. A
successful LLM classification proves only that the transcript looked like a
radio-check request; it does not prove the audio was perfectly readable. Until
the controller receives a defensible capture/readability fact, it should use a
truthful bounded response rather than invent a five.

Model-backed tests need clipped and partial transcripts, `[inaudible]` spans,
low STT confidence with high model confidence, high STT confidence with an
ambiguous request, phonetic identifiers, digit homophones, and the live
"flight level 2900"/"squat" artifacts. No uncertain input may create or amend
authority.

### D23 — a flight plan is consumed without proving route integrity or currency

**Partly inside delivery; route validation needs facts not currently exposed.
Mostly fixed in #598.** The plan's origin is checked, so a plan filed from
another field — somebody else's, or an earlier leg — is not read as this
departure's. The cleared route is stored on the clearance rather than deferred
to, so "what route was cleared?" survives the plan being refetched or amended.
And provenance is per element: the limit and the level each say whether they
were spoken or read off the strip, where one boolean used to answer for both.

Still open: continuity of the route itself, equipment compatibility, and
re-checking at readback that the plan has not moved since the clearance was
composed. That last is covered bluntly from the other side — a changed plan
retires the session (D37) — rather than precisely.

Delivery reads destination and cruise altitude but ignores origin, aircraft
equipment and route. It does not snapshot the filed route in `Clearance`, so
there is no durable answer to "what route was cleared?" `FromFiledPlan` is one
boolean for several elements rather than provenance per element. A plan refresh
or amendment after issuance produces no Delivery input and the old clearance is
silently repeated.

Before saying "as filed," policy must establish at least:

- the plan belongs to this departure and current flight;
- a non-empty route was actually filed and has not changed since the clearance
  was composed;
- the route is continuous enough for every concerned facility to work, or the
  controller issues a full/amended route or a safe refusal;
- the selected SID/transition and aircraft navigation capability are compatible;
- the exact cleared route and per-element sources are retained for correction,
  amendment and downstream coordination.

Mock cases: correct origin, wrong origin, missing origin, empty route, route
changed before issue, route changed after issue, plan lookup failure, duplicate
or older plan, unsupported equipment, and a route whose first usable fix
matches zero, one or several SID transitions.

### D24 — Delivery's clearance does not become the downstream flight strip

**Outside delivery. Fixed in #600, with the user's decision on the shape.**

Presented as three options — a public strip fact, a fuller set of role-to-role
coordination effects, or deferral — and the public fact was chosen. It is the
only one of the three where an amendment or a cancellation replaces one record
atomically rather than sending a second message somebody may already have
missed.

`contract.Strip` is the record and `contract.Strips` the port; `internal/redis`
implements it the way it implements the runway authority, one key per flight
with a Lua fence. Delivery posts when the aircraft has the clearance — the radio
confirmed it, or the pilot read it back — and never when it was merely spoken,
because a clearance nobody received was never issued. An amendment replaces it;
a cancellation, an emergency, a failed delivery and a flight session that ended
all take it down.

Departure is the consumer that makes it worth publishing, and it closes
`DEP-IDENT-002` in that package's own catalog. A target displaying the discrete
code the clearance assigned is identified by it (7110.65 5-3-1 b), which is a
whole identification method rather than a corroboration of the geometric one: it
is what identifies the aircraft that checks in late and far out, where "we have
watched this target since the gate" has run out. And the level the aircraft is
climbing to now comes off the strip rather than from what the pilot reported,
which was hearsay about a clearance that is itself a fact.

**Tower reads nothing yet, deliberately.** Its use of a strip would be refusing
to release an IFR departure that has no clearance on file, which is a control
decision with its own findings and its own phraseology, and Tower has not had a
hardening pass. Giving it the port with nothing to do with it would be a knob
nothing consults.

Original finding follows.

`Clearance` is private to Delivery. Its handoff to Ground carries callsign,
destination and squawk only. The cleared route, assigned SID, initial altitude,
expected cruise, departure frequency and restrictions do not reach Tower or
Departure. This is already visible downstream: Departure cannot use Delivery's
assigned code as radar-identification evidence and begins with whatever altitude
the pilot reports.

A real clearance is not only a radio sentence; it is the control record the
next positions work from. The architecture correctly forbids importing
Delivery's private state, so the fix is an explicit public clearance/strip fact
or a complete sequence of role-to-role coordination effects, not another
controller decoding Delivery JSON. Cross-role tests must prove that an amended
or cancelled clearance replaces the same public fact and that failed radio
delivery never publishes it as accepted.

### D25 — a SID cannot be selected safely from the facts in the current plan

**Inside delivery after several fact/authority decisions. Expands D4.**

Decoded `contract.Procedure` records are necessary but not sufficient. A real
selection needs the runway/configuration in use, the filed or assigned route,
the SID termination/transition, aircraft navigation capability, any `NO SID`
or pilot refusal, and a deterministic answer when several procedures match.
Delivery currently has no `Configuration` dependency and the plan exposes no
equipment capability beyond aircraft type. The decoded procedure also omits
the leg constraints needed to validate a route, by design.

The safe scenario matrix is therefore more important than the happy path: no
SID published; one compatible SID; several compatible SIDs; runway changes
before and after issue; no matching transition; SID with no climb altitude;
vector SID versus pilot-navigation SID; pilot says unable/no RNAV/no SID; an
amended SID altitude; and nav-cycle mismatch. Zero or several defensible
answers must not be resolved by array order or by the LLM.

### D26 — beacon codes are not a facility-wide allocation

**Outside one flight's Delivery state. Fixed in #606.**

`contract.BeaconCodes` is the pool and `internal/redis` implements it, following
the runway authority exactly: two leased keys per assignment, one answering
whether a code is free and one answering what an aircraft already holds. The
second is what makes asking twice safe — a reissued clearance, a corrected
readback and a recovered turn all ask again, and all three must get the code the
pilot already wrote down rather than a second one.

**The pool is console-wide rather than per facility**, which is deliberately
wider than this finding asked for. A code has to be unique among the aircraft
one radar can see, and that is a wider picture than one field: two aircraft at
adjacent airports appear on the same departure controller's screen. Real
allocation hands each facility a block, nothing published says which block
belongs to which facility, and the wider guarantee is the one that can actually
be kept.

Codes come back where a clearance stops standing — cancelled, never received,
withdrawn by an emergency, or belonging to a flight session that ended. An
amendment is not one of those and the aircraft keeps its code: an amendment
changes the level, not the aircraft's identity to radar. The lease is the
backstop for the console that died holding one.

Two failure modes, both stated rather than hidden. A pool that cannot be reached
falls back to the derivation and records that the code went out unreserved —
which is what this controller did on every clearance until now, so it is a known
quantity and not a new risk. A pool with nothing left to assign stands the pilot
by, because a clearance is issued to a code and there is no element to leave out.

Two things it still does not do, in `DEL-SQUAWK-004`: jurisdiction blocks, and a
lease that outlives Delivery's interest in the flight.

Original finding follows.

`beaconCode` hashes a flight ID into 4,096 possibilities and avoids a short
reserved-code table. It is stable but not unique: two active aircraft can hold
the same discrete code, and the function has no concept of facility, code
blocks, jurisdiction, release or reuse. `DEL-SQUAWK-002` already admits this in
the catalog, but the delivery plan did not schedule it.

This needs a shared, fenced allocation with policy-profile code ranges and a
release lifecycle. Tests must allocate simultaneously from two console replicas,
force a collision, replay a request, amend IFR/VFR status, cancel a clearance,
disconnect/reconnect, expire an abandoned allocation and ensure emergency or
conspicuity codes are never issued as ordinary discrete codes.

### D27 — no clearance-pending, readiness, release or traffic-management lifecycle

**Delivery-owned states driven by coordination/facts outside the package. One
member built in #609; the rest deferred, each with the fact it is waiting on.**

The void time is the one member of this family the console has a fact for, and
it is D16. What is left divides into three, and the division is the point:

**Nothing carries the answer.** Hold for release, release time, call for
release, ground stop, departure slot, EDCT. Every one is an answer to "may this
aircraft go" that comes from outside the console, and inventing any of them
would be inventing authority — the one thing a clearance must never contain.
D27 already says this about EDCT and ground stops; it is true of all of them.
`DEL-RELEASE-002`.

**The state would be a lie.** "Clearance on request" is what a controller says
while waiting for somebody else to produce a clearance. This console composes
its own and waits on nobody, so saying it would describe a delay that is not
happening. `DEL-RELEASE-003`.

**Real, and waiting on the prompt.** Readiness — "stand by", "not ready to
copy", "ready now" — is a genuine pilot act this controller does not hear. It is
one intent away, and adding one has cost an existing corpus case twice (D42,
D29). Worth measuring in the folded form D29 found, and worth doing once
something is actually waiting on the pilot's readiness rather than before.
`DEL-RELEASE-003`.

And one that is neither: pre-taxi clearance validation at a staffed FSS site
needs to know which fields have an FSS. The position list distinguishes a field
with a Tower from one without, which is what the void time needs; it does not
distinguish an FSS site from an aerodrome with nobody at all.
`DEL-RELEASE-004`.

Original finding follows.

Real Delivery frequently cannot answer with either a final clearance or "say
again": the pilot may be not ready to copy, the clearance may be on request,
or departure may be subject to a hold for release, release time, call for
release, ground stop or departure slot. Canada also has pre-taxi clearance
validation at staffed FSS sites; a void time at a non-towered field is only one
member of this family (D16). The current state has only no clearance or a fully
issued clearance.

Required pilot and proactive events include "stand by/not ready," "ready to
copy," "ready to start now/at time," clearance on request, clearance now
available, delay update, release/validation received, release denied, void time
expired, and intentions after expiry. A stale release event must not authorize
departure against a newer hold or ground stop. EDCT/CFR/ground-stop behavior is
FAA-specific and should remain out of the Canadian profile until an
authoritative traffic-management fact exists.

### D28 — delivery failure only compensates the first clearance transmission

**Inside delivery; some compensation publishes coordination. Fixed in #607.**

Five transmissions change something and one of them was undone. Each now records
what it meant when it goes out, which is the part that was missing: a delivery
result carries a transmission ID and nothing else, and two transmissions with
the same words can mean different things — a clearance and the correction of one
are the same sentence.

| Transmission | What its failure now does |
|---|---|
| First clearance | withdrawn — they were never cleared |
| Correction, amendment | restores what the aircraft already held |
| Handoff to Ground | the aircraft stays on this frequency |
| Squawk query | gives the prompt back |
| Readback reminder | gives the reminder back |

The correction is the one that was actively harmful: a pilot who read one digit
back wrongly and then did not hear the correction ended up with no clearance at
all, because the reissued transmission carried the current clearance ID and its
failure withdrew everything.

The undo runs in the reducer rather than the handler, which is what makes it
replayable. A result that arrives twice compensates once. A failure arriving
after the pilot has read the clearance back compensates not at all — the readback
is proof they received it and outranks a radio report that says otherwise. And a
flight session that ends forgets what it was waiting on, so a late result cannot
edit the next flight's state.

Still deferred: the coordination half. A failed handoff no longer transfers the
aircraft, but Ground was already told to expect it, because coordination is an
outcome effect emitted at commit rather than at delivery. Telling Ground about
an aircraft that has not called yet is harmless — Ground acts when the pilot
calls — so the fix is deferring the effect rather than compensating it, and that
is a change to when effects are published rather than to this controller.

Original finding follows.

`handleDelivery` compensates a failure only when the failed transmission ID is
the current `Clearance.ID`. Other state-changing speech commits optimistically:

- the Ground handoff marks `HandedToGround` and sends coordination even if the
  pilot never receives the frequency change;
- a failed squawk query consumes the one allowed prompt;
- a failed readback reminder consumes one of two reminders;
- failure of a correction's reissued transmission withdraws the whole current
  clearance instead of retaining the previously heard clearance with a
  correction pending.

Every stateful transmission needs a requested/delivered/failed lifecycle, with
compensation specific to what that transmission meant. The test matrix must
fail each transmission before delivery, after delivery, after retune, and after
a newer transmission supersedes it; then replay each delivery result out of
order. No failed handoff may transfer the aircraft, and no failed prompt may
consume its retry budget.

### D29 — all VFR and mixed-rules departures collapse into one code request

**Inside delivery, with coordination for authority Delivery does not own. Fixed
in #608 for the cases the console has facts for.**

Three of them, and the rest recorded rather than invented.

**Local against departing.** The kind is recorded and it is what decides whether
a later request is a repeat, along with where a departing flight said it was
going. Every VFR request used to be a repeat, so a pilot who had been flying
circuits and now wanted to leave to the north was told they already had what
they were asking for. It changes one thing in what is said — an aircraft staying
in the circuit is not sent to Departure, because it is not going there — and
everything for the positions that read the strip, which now carries it. A pilot
who did not say which gets the ordinary answer rather than a question, because
the frequency is useful to them and withholding it from everybody who did not
answer an unasked question is worse.

**Special VFR is refused.** It is authority to operate in a control zone below
the visual minima and the control zone is Tower's. This position has no view of
the zone and nothing to weigh the request against; what it does have is a squawk
code, and answering with one would look to the pilot exactly like being given
what they asked for. A field with no published Tower gets the refusal without a
channel.

**Conversion is not an amendment.** A pilot giving up an IFR clearance to go VFR
had it absorbed into an "amended clearance" that said nothing about the clearance
they had just given back. It is a cancellation and the next thing they are told,
and it is said in that order — 4-2-10 b has a cancellation acknowledged rather
than folded into the following sentence. The reverse is not an amendment either:
a VFR flight that decides to go IFR was never holding a clearance to amend, and
it keeps the code that was already reserved for it.

**And a third measurement of the prompt budget, with a different answer.** The
`vfr` slot was added three ways and measured each time, because D38 and D42 both
ended in a refusal and this one did not have to.

| | misheard / calls |
|---|---|
| Own slot bullet, two lines (v5) | 1 / 93 — a core clearance request degenerated |
| Own slot bullet, one short line (v6) | 2 / 94 — `unable` stopped being heard |
| Folded into the `vfr_request` intent line (v7) | **0 / 93** |

The same words in the same prompt cost nothing when they hang off a line that
was already there and cost an existing case when they are a bullet of their own.
That is worth writing down: the budget is not only length. Where a thing is said
changes what it costs, and the corpus is the only instrument that can tell.

Deferred in `DEL-VFR-004`, each waiting on something that does not exist:
controlled VFR needs the airspace class at the aircraft, which nothing
publishes; a composite VFR/IFR plan needs a filed plan that can express one; and
a VFR release during a delay is part of the release lifecycle, which is M-D12's.

Original finding follows.

For `RulesVFR`, `repeats` returns true for every later VFR request and the
clearance stores no destination, direction, local/pattern intent or service
requested. Yet the current Canadian AIM explicitly has pilots with no plan tell
Clearance Delivery whether the flight is local VFR or proceeding VFR to a
destination. A pilot changing from local circuits to a northbound departure is
not repeating the same request.

Separate cases are: ordinary VFR code request; local versus departing VFR;
controlled VFR where applicable; Special VFR, which Delivery may receive but
cannot authorize without the position owning the control zone; IFR departure
with a requested VFR restriction; VFR release of an IFR aircraft during delay;
and composite VFR→IFR or IFR→VFR plans. Cancellation or conversion must not
silently overwrite one clearance with another. Tests need both accepted and
unable/coordinate paths for each policy profile.

### D30 — valid calls to the wrong function are answered as unintelligible

**Inside delivery for classification and redirect; the requested action remains
with its owning role. Fixed in #593.** Understanding a request and saying who
can grant it is a different thing from not understanding it. It approves
nothing: pushback, taxi and the runway are not Delivery's under any
circumstances, and naming Ground is not a clearance to move. A field working
several Ground positions is named the one that works the aircraft, for the same
reason the handoff is (D50); a field with none is told this is Delivery only.

Pilots call Delivery for taxi, push/start, runway or weather information,
clearance status, and sometimes because Ground is combined or unavailable.
Those are understandable transmissions even when Delivery cannot grant the
request. Today all become "say again," inviting the pilot to repeat a request
the controller understood.

Policy needs explicit `redirect`, `standby/status`, and `unable_here` outcomes:
name Ground when a separate position exists; remain on the combined frequency
when the same station works both roles; report a pending clearance's status;
and never authorize pushback, taxi or runway movement. Tests cover zero, one and
several candidate positions and prevent a role redirect loop.

### D31 — the clearance limit can only be an airport

**Inside delivery after the route/strip model can represent it.**

`Clearance` has `DestinationICAO` and `Destination`, and the prompt can extract
only an airport identifier. Real clearances can use a NAVAID, intersection or
waypoint as a short-range limit, and mixed IFR/VFR operations can end the IFR
portion at a fix. A through clearance is another lower-priority variant in FAA
procedure. The words and lost-comms meaning depend on the type of limit, so a
free string is not enough.

Tests need airport, NAVAID and waypoint limits; ambiguous names; a short-range
clearance with later-clearance frequency; IFR-to-VFR at a fix; and an unknown or
unresolvable limit that authorizes nothing. This is deferred until routes/fixes
are exposed as controller facts.

### D32 — an unambiguous airport name still cannot be a destination

**Inside delivery. Lower priority than not clearing to the wrong place.**

`DEL-DEST-002` is unscheduled: "Ottawa," "Pearson," or "Montreal Trudeau" is
always answered with a request for an identifier. Ambiguity is a reason to ask,
not a reason to reject every name. Resolution should return zero, one or many
candidate airports from the current dataset, accept exactly one, and ask for an
identifier or disambiguating city only when several remain. The LLM extracts
the spoken name; deterministic data resolves it.

### D33 — voice is the only modeled clearance-delivery medium

**Deferred product scope; mostly outside the controller package.**

Real clearance delivery can be direct voice, relay through FSS/another facility,
telephone, Canadian pre-taxi clearance, FAA PDC, or CPDLC-DCL. They are not the
same transport wrapped around the same acknowledgement rule: relays require
verbatim/prefixed wording, PDC cannot carry amended flight plans and needs no
voice readback, CPDLC requires a crew response, and Canadian pre-taxi clearance
requires later departure validation.

The simulator may deliberately support voice only. If so, record the other
media as out of product scope rather than silently treating them as handled.
If the typed panel is promoted into PDC/CPDLC-like delivery, it needs a named
protocol and acknowledgement state; a chat transcript is not itself a data-link
clearance.

### D34 — an absent, changed or contradictory callsign does not fence authority

**Delivery's half fixed in #592; the runtime's half stays open.**

The model reports the name the pilot used and deterministic policy compares it
to the flight fact, refusing to issue or accept a clearance while the two
disagree. It refuses in one direction only: a mismatch stops authority, it never
reassigns it. Absent is not mismatched, because pilots drop their callsign on
everything after the first transmission of a conversation. Telephony against
designator — "Air Canada twenty one" against ACA21 — is not resolved and reads
as a mismatch, which is the safe direction to be wrong in until there is an
airline table.

The acceptance suite earned this one too. The fence passed every deterministic
test and then failed against the real model on a readback, because the prompt's
only readback example ended with a callsign and did not put it in the slot —
teaching the model not to extract exactly where somebody else reading back your
clearance is the case that matters. A second example without a callsign was
needed alongside it, or a readback that named nobody stopped being a readback.

`runtime.addressed` still skips its check when a flight has no callsign fact, so
such a flight is still broadcast an unaddressed clearance. That half belongs to
whatever finally makes a callsign mandatory at the door.

`runtime.addressed` proves that a transmission contains `FlightView.Callsign`,
but deliberately skips the check when that fact is empty. Delivery will then
broadcast an unaddressed clearance. The judge has no callsign slot, so the live
case where the pilot announced `AC21` while the flight fact said `N050SB` was
not noticed. `delivery.contact_established` carries a callsign in its event but
the reducer retains only a boolean.

Callsign is mutable by architectural design. That exposes another edge: the
issued clearance stores a complete sentence containing the old callsign, while
corrections, reminders and handoffs take the current callsign. A callsign change
can therefore produce two identities in one correction or make the accepted
clearance and downstream coordination refer to different names.

The model may extract a *claimed spoken identity*; it must never decide which
aircraft the speaker is or overwrite the authoritative fact. Deterministic
policy must distinguish a missing identity fact, omitted but safely correlated
speech, abbreviated callsign, clear mismatch, ambiguous/similar callsigns and a
legitimate callsign change. Until identity is reconciled, no clearance or
readback may create authority. Tests need airline telephony versus designator,
tail number versus filed callsign, partial and damaged callsigns, two similar
aircraft, the wrong aircraft reading back, and a callsign change before issue,
after issue and after acceptance.

### D35 — Delivery never checks whether this flight is eligible for a departure clearance here

**Delivery owns the response; authoritative phase/location may need a shared
fact decision. Fixed in #599, from facts already on the turn.**

The cross-package half turned out not to be needed. `FlightView.Phase` is
declared on the contract and nothing in this console writes it, so a gate built
on it would have been a gate that never fired; the facts that do arrive are the
ownship report the flight projector already puts on every input and the field's
own published reference point. Delivery reads those and nothing else.

Airborne is a redirect rather than a refusal, because somebody does issue that
clearance: an airborne IFR pickup is the radar controller's, and the field
publishes which one. On the ground somewhere else there is nobody to name — the
console can say the aircraft is not at this airport but not which one it is at —
so the pilot is told what is seen and asked.

The gate refuses only what the console is sure of. No report, a report older
than two minutes, and a field with no coordinates all clear the aircraft: a real
controller sees less than this and takes the pilot's word for it, and refusing a
departure because telemetry has not arrived would refuse the ordinary case. What
was actually wrong is narrower than "unverified" — it is that every element of
the clearance is composed from this field, so issued to an aircraft somewhere
else none of it is about them.

Still open, and outside this package: the remote outlet. A procedural facility
delivering through an RCO clears aircraft departing fields it is not at, and
nothing published says which fields those are or which one an aircraft is on.
Such a facility would be refused by this gate, correctly for the clearance this
controller composes and wrongly for the clearance it should.

Original finding follows.

An on-frequency transcript reaches `clear()` without checking `FlightView.Phase`
or the ownship `OnGround` fact. Tuning a Delivery frequency is treated as enough
evidence that this is a departing aircraft at that facility. An airborne pilot
requesting an IFR pickup, an arrival still on the frequency, an aircraft on the
ground at a different airport, or a flight whose phase/location fact is stale
can therefore receive a normal departure clearance from the wrong function.

The safe gate is not simply "parked": a legitimate amendment may occur during
push or taxi, and a procedural facility may deliver through a remote frequency.
The facility profile must define eligible phase/location states and the role to
which an ineligible request is redirected or coordinated. Mock cases include
parked, pushing, taxiing, holding short, airborne, after arrival, remote outlet,
wrong departure airport, unknown/stale position and out-of-order phase changes.
Unknown eligibility cannot be converted into authority by the LLM.

### D36 — the requested cruise level is syntax-checked, not operationally cleared

**Delivery owns the safe outcome; availability needs route, procedure,
equipment and coordination facts.**

`requestedAltitude` accepts any whole hundred from 1,000 through 60,000 feet.
Once an airport resolves, that value can be issued as the climb-and-maintain
clearance. The code does not know whether it is usable for the route, above the
applicable minimum, compatible with the aircraft's navigation/RVSM capability,
available from the controlling unit, or meant as an expected cruise level
rather than the initial altitude.

D4/D25 supply the procedure's initial altitude; this finding is about the
requested/expected level beyond it. Policy needs a deterministic result of
available, unavailable-with-alternative, or not-authoritatively-known. It must
not use general cruising-level rules as proof that ATC assigned a level, since
controllers can issue non-standard levels for traffic. Tests cover a normal
requested level, below-route-minimum, incompatible equipment/RVSM, above known
aircraft or airspace capability, no availability fact, controller alternative,
pilot unable, block/step request when supported, and an altitude restriction or
level amendment arriving before and after readback.

### D37 — a later flight can inherit the previous flight's Delivery state

**Decided, and answered inside delivery in #588.** The console-wide flight
session identity is still the right long-term fix and is still outside this
package — but Delivery does not need anybody's permission to notice that the
aircraft in front of it is a different flight. It retires its own memory on
three signals it can already see: the pilot is called something else, they have
filed a different plan, or nobody has spoken for four hours. A plan that merely
goes *missing* is deliberately not one of them, because a slow web service must
not cost a pilot a clearance they already copied.

That is sufficient today because Delivery's state is the only state there is to
retire, and it stops being sufficient the moment a code is reserved
facility-wide (D26) or a public strip is published for other roles (D24). Both
say so in their own entries.

A fourth signal followed in #589, and it is the only one that is not an
inference: the pilot saying so. The plugin's v0.6.0 puts the control on the
panel's Flight tile; the panel publishes one fact about the flight, and
`internal/activation` carries it to every role as a world change of its own
kind (every role since D62, rather than those its expiring record named). A role that does not care ignores the kind, the
way it ignores a position report it has nothing to say about. What it must not
do is treat an ended session as an aircraft that moved.

The original finding follows.

The gateway currently derives `FlightID` from the plugin installation ID as
migration scaffolding. A disconnect releases the ownership lease but does not
end the controller aggregate. When the same installation reconnects for a new
journey it receives the same `FlightID`; Delivery can therefore load the old
clearance, readback, squawk prompt and handoff flags. A request may be treated
as a repeat of yesterday's clearance, while delayed timers and delivery results
from that flight still name the same aggregate.

Clearing state on every disconnect would break legitimate reconnect and HA
takeover, so this needs the explicit resumable flight-session identity already
called for in `docs/design.md`, plus an authoritative end/replace lifecycle.
The lifecycle must release shared squawk reservations and pending releases,
cancel timers, retire the public strip and fence every old input from the new
session. Tests need short reconnect of the same session, simulator crash and
resume, an intentional new flight from the same installation, changed
callsign/aircraft/airport/plan, two concurrent connections, and late old-session
transcript/timer/delivery/coordination events. Only the short resume may retain
the old Delivery state.

### What not to take from v1

v1's answers to two findings above are worth having as precedent rather than as
design:

- **D3**: `FrequencyOfType` returns the *first* published row of a type, so v1
  read out one of Toronto's two departure frequencies without noticing there was
  a choice. That is a decision this package should make deliberately, not
  inherit.
- **D4**: `InitialClimbFt` takes the SID's published minimum, and failing that a
  flat `defaultInitialClimbFt = 5000` capped to the filed cruise, described in
  its own comment as "controller boilerplate". The SID half is right. The
  5000-foot default is exactly the kind of invented altitude this rewrite's
  Delivery refuses to issue, and adopting it would need saying so out loud.

### D39 — most real SIDs are silently unassignable, so the clearance has no procedure

**Inside delivery. Found flying it, 2026-09-01.**

Reported from the cockpit: the clearance gives no SID, no runway, no initial
climb and no departure frequency. Three of those four have one cause.

`departure()` skips every procedure whose `RadarVectored` is false, and
`internal/navdata/internal/cifp/cifp.go` sets that flag only when a SID has a leg the file
terminates manually — a vector segment. That was a deliberate refusal and it is
recorded in the code: 4-3-2 e.5 note 2 says "maintain (altitude)" over a
procedure with published crossing restrictions cancels them unless they are
restated, so assigning one without saying "climb via SID" would issue a
clearance that quietly deletes the restrictions on the chart.

The refusal was right and the consequence was never measured. It has been now,
against the shipped CIFP in `~/X-Plane 12/Resources/default data/CIFP`:

| | |
|---|---|
| Airports publishing SIDs | 2,831 |
| …with **no** assignable SID at all | **2,165 (76.5%)** |
| SID procedures published | 34,839 |
| …with a vector segment, so assignable | 1,930 (5.5%) |
| …climb-via, so silently skipped | **32,909 (94.5%)** |

The filter rejects almost every departure procedure in the world, and at three
fields in four it rejects all of them. Toronto has 28 SIDs and every one is
vectored; so are Ottawa's, Montreal's and Vancouver's. The acceptance field and
every field near it are the unrepresentative case, which is exactly why no test
caught this. Heathrow publishes 24 SIDs and not one is assignable; San Francisco
10 of 12 unassignable, Boston 9 of 10.

Two things follow from the missing SID, which is why this is one finding and not
three:

- **The departure frequency disappears.** 3-9-3 a.1 requires it and permits
  omission only when a SID has been assigned and publishes it. `channelFor`
  answers only where the field publishes exactly one Departure position, so a
  field with two sectors and no assigned SID gives the pilot neither the
  procedure nor the channel, and nothing tells them who to call after takeoff.
- **There is no initial climb.** The clearance says "climb and maintain" the
  requested cruise level, from the ground. A departure clearance's altitude
  element is the initial one, with the requested level as what the pilot may
  expect; `Procedure.ClimbToFt` is already decoded and deliberately ignored,
  on the grounds that a CIFP leg altitude is a crossing restriction rather than
  a clearance. For a climb-via SID the top altitude is exactly the element that
  belongs here.

**Fixed in #605.** The fix was to say the sentence. "Climb via SID" is issued
for a procedure with published crossing restrictions and no vector segment, and
which of the two sentences a clearance carries is read off the procedure rather
than chosen. Measured against the same dataset:

| | before | after |
|---|---|---|
| Assignable SID procedures | 1,930 (5.5%) | 34,839 (100%) |
| Airports with none at all | 2,165 (76.5%) | 0 |

Under climb-via no altitude is assigned: the aircraft flies what the procedure
publishes, the level the pilot asked for becomes one to expect, and a readback
that names no altitude is complete because none was given. The public strip
carries which kind of level it holds, so a later position cannot read an
expectation as an assignment.

The departure frequency stopped being omitted automatically. It was dropped the
moment any procedure was assigned; now a field this console can name a single
position for gets it either way, because including it is never wrong and
omitting it is only right under the exemption. The exemption still covers the
field working several departure sectors, which is the case it exists for.

The runway is not Delivery's and should not appear in this clearance. It comes
with the taxi instruction from Ground, and the SID implies which end.

Still open: the ten minutes in the "expect" element is a convention rather than
a published fact, and is named as one in the phraseology. Nothing in the dataset
says what a facility uses.

### D40 — Ground is handed a clearance and throws it away

**Outside delivery. Ground's `handleCoordination` discards it.**

Reported from the cockpit: Ground does not know where the aircraft is going.
`delivery.handoff` carries callsign, destination and code, and
`internal/atc/ground/coordination.go` switches on the kind, matches neither
crossing case, and falls to `default: rec.silent("ground_coordination_recorded")`.
The message is recorded as having arrived and nothing is read out of it.

`contract.Strips` (D24, #600) is now the answer and is already in place: Ground
can read the clearance for itself rather than depending on a message it may have
missed. What it does with it — the departure runway implied by the SID, the
destination on the strip — is Ground's own policy and belongs to Ground's
hardening pass, not this one.

### D41 — one pilot is always assigned the same beacon code

**Outside one flight's Delivery state. Live evidence for D26, and fixed with it
in #606.**

The derivation survives as where the pool starts looking rather than as the
answer. That keeps what it was always good at — two consoles clearing two
aircraft at the same moment start their search in different places instead of
contending on one candidate, and a flight whose familiar code is free gets it
back after a restart — without pretending that being spread out is the same as
being unique.

Reported from the cockpit: the squawk never changes. `beaconCode` hashes the
flight ID, and `internal/gateway/server.go` derives the flight ID from the
plugin's installation ID — which names a configuration file and is the same on
every flight that installation ever makes. So the derivation is not merely
capable of colliding, as D26 records: for one pilot it returns one code for
ever, and for two pilots it either always collides or never does.

That is worse than the stated price. A code that never varies cannot identify a
flight over time, cannot be released, and makes the collision between any two
particular installations permanent rather than occasional. D26's facility-wide
allocation is the fix and M-D11 is where it lives; this is the evidence that it
is not a theoretical concern.

### D42 — the readback element that cost more than it bought, and a bare readback the model cannot hear

**Inside delivery. Measured and refused, 2026-09-01.**

D20 wants the required readback elements derived from what was issued. Four
elements can be: the code, the level, the limit and the departure procedure. The
first three are checked. The fourth is not, and the reason is measurement rather
than difficulty.

Checking a procedure needs a `departure` slot the judge does not extract. Adding
the slot and one example moved the corpus from 0 misheard in 80 calls to 2 in
88, and the case it broke was "charlie yankee november delta, one two thousand"
— a pilot answering both of the questions this controller had to ask, which is
the flow the whole hardening pass began with. Removing the example and keeping
the slot description restored 0 misheard, so the example was the expensive half;
but the slot alone then buys nothing, because `departure()` assigns a procedure
for 5.5% of the SIDs the dataset publishes (D39) and so the check would almost
never fire.

So it is dropped, with the prompt back at v3, and worth re-measuring once M-D13
makes procedures assignable at a real field. This is D38's rule applied a second
time: the prompt has a budget, an intent that costs an existing one is not free,
and the corpus is what says so.

**A second thing fell out of it, and the first reading of it was wrong.** Under
the longer prompt, both readback utterances written without a callsign came back
as `unknown` after twelve seconds against a corpus average of 1.5 — the
pad-token signature D38 describes. That looked like a model that cannot hear a
bare readback. It is not: with the prompt back at v3 the same words are heard
correctly in 2.4 seconds. The degeneration was the prompt length, not the
transmission.

Which makes it the same finding as D38 rather than a new one, and sharper: the
length at which this model degenerates is not a cliff the prompt is safely below
and then over. It depends on what is being asked as well as how much, and a
readback with nothing to anchor it is one of the inputs that finds the edge
first. The bounded retry cannot help either way — temperature is 0 and the seed
is fixed, so the second attempt reproduces the first exactly.

**That last sentence is wrong and D45 measures it.** The decode is asked to be
deterministic and this provider is not, so a second attempt can differ. It does
not change what D42 concluded — the prompt length was still the cause, and the
example was still not worth its budget — but the retry is a real option rather
than a no-op.

### D43 — a readback in the digits the transcriber writes fills no slots

**Inside delivery. Fixed, 2026-09-02.**

CYOW Delivery, flight `7a90cf648896d57d`, 14:10–14:15Z. The clearance went out
at 14:10:48 and the pilot read it back at 14:11:38:

> Clear to Hamilton International Airport CYOW4 departure as filed. Departure
> frequency 128.175, squawk 2270 AC21.

Every element is there and correct. The judge returned, at 0.98:

```json
{"intent":"readback","confidence":0.98,"slots":{"callsign":"AC21"}}
```

The intent was never in doubt. The `squawk` slot was empty, and `squawk` is the
one expectation `readbackContract` marks `required` whatever the profile, with
`said` set from `code != ""`. So a pilot who had just said the code was
indistinguishable from one who had not, and `askBack` asked them for it:
"AC21, read back squawk." The pilot read the whole clearance back again at
14:13:10, a sentence per element, and got the same answer. Only a bare
"Squat 2270." at 14:13:29 filled the slot — as `squawk_report`, which is
answered "roger" and does not complete a readback.

So the readback was never accepted. Committed state at the end of the session
has `asked: 2`, `squawkConfirmed: true` and no `readBack`, which means the
handoff in `readback()` was never reached: Delivery never sent the aircraft to
Ground. The pilot called Ground themselves at 14:15:06.

**The cause is the form the numbers arrive in.** Every readback example in the
prompt spelled its numbers out — "squawk four two three one" — and whisper
writes digits: "squawk 2270", "128.175", "3002". The model reads a digit code
perfectly well on its own, which is why the bare "Squat 2270." worked; inside a
full sentence of digits it stopped filling the slot.

The fix is two changes to the prompt, at `delivery-judge-v8`. The slot list now
says outright that these words were transcribed by a machine that writes numbers
as digits at least as often as words and mangles homophones, and that
"squawk four two three one", "squawk 4231" and "squat 4231" all mean 4231. One
of the two readback examples is now in digit form, replacing rather than joining
the spelled-out ones, because D38's prompt budget is real and the count had to
stay where it was.

Measured on four shapes of the words this pilot actually said, over eight runs:
v7 returned `readback` four times and `unknown` four times — a complete correct
readback answered "say again" half the time. v8 returned `readback` twelve times
out of twelve.

**Why the corpus did not catch it.** It already had a digit-form readback —
"Clear to Montreal Trudeau International as well. Climb and maintain flight
level 2900, squat 0260." — and it passed throughout, because it asserts `Want`
and nothing else. An intent is exactly the half of this that never broke. The
`Answer` field exists for this ("a slot that is never extracted is a fence that
never fires") and no readback case used it.

Worse, and only visible once slots were being extracted at all: the corpus's
readbacks did not agree with the clearances they were readbacks of. Every one
read back "zero two six zero" while the fixture's flight derives 4275, and all
four read back "Montreal Trudeau" against an opening that asks for
"charlie yankee yankee zulu". So no case had ever taken a readback as far as
"readback correct" — the accept path was unexercised — and the one case with an
`Answer`, "a readback with the code left out", only reached "read back squawk"
because the wrong destination it named was being dropped too. Under v8 it is
caught and answered first, which is correct behaviour against an incorrect
utterance. All four now read back what was actually issued. The two utterances this pilot spoke are now in the corpus.
They assert no `Answer` either, and D45 is why.

### D44 — the departure procedure's name is read as the destination

**Inside delivery. Found while fixing D43 and fixed with it, 2026-09-02.**

With v8 extracting slots from digits, three of the four shapes above stopped
saying "read back squawk" and started saying:

> TEST123, negative, cleared to Toronto Lester B Pearson Intl airport.

A destination correction, against a pilot who had named the destination
correctly. The shape that did not do it was the one with no procedure in it.
"CYOW4 departure" contains `CYOW`, and the model was filling `destination_icao`
from the name of the SID — the identifier of the field the aircraft is leaving.
`wrong()` outranks `missing()` in `readback()`, so this did not merely add an
error, it outranked D43's and replaced one wrong answer with another.

It was latent under v7 rather than introduced by v8: the old prompt extracted no
destination at all from those words, so there was nothing to be wrong. Any
change that made slot extraction work at all would have surfaced it.

The `destination_icao` description now says a departure procedure is named after
the field being left and never names the destination, with "CYOW4 departure",
"the CYOW four departure" and "TICAT1" as the examples, and says to leave the
slot empty rather than fill it from one. D42 declined to *check* the procedure
because the judge does not extract it; this is the mirror image, and it costs no
new slot.

### D45 — the same words do not produce the same decision on this provider

**Outside delivery. Measured and recorded, 2026-09-02. Not fixed here.**

D42 ends: "the bounded retry cannot help either way — temperature is 0 and the
seed is fixed, so the second attempt reproduces the first exactly." That is
measured false, and it matters more than the sentence it appears in.

`internal/llm` does ask for a deterministic decode — `ollama.go` sends
`temperature: 0`, `seed: 1234`, `top_p: 0.9`, `top_k: 40`. The provider does not
deliver one. Three consecutive runs of a single unchanged utterance, the live
14:11:38 readback, produced three different controller decisions:

| run | what Delivery said |
| --- | --- |
| 1 | readback correct. Contact Ground one two one point niner when ready to taxi. |
| 2 | read back squawk. |
| 3 | negative, cleared to Toronto Lester B Pearson Intl airport. |

Correct, D43's failure, and D44's failure, from identical input. Across twelve
runs the **intent** was `readback` twelve times; it is the **slots** that move.
That split is the useful part: what a pilot meant is reproducible on this
provider and what they said is not, and every deterministic thing this
controller does downstream keys off the slots.

Three consequences, and only the first is Delivery's.

No corpus case may assert an `Answer` that depends on an extracted slot. It
would be a coin toss, and a flaky acceptance suite is worse than a thin one
because it teaches people to re-run it. The two D43 utterances assert intent
alone and carry a comment saying why, so the next person to notice the gap does
not close it with a flake.

`TestTheModelAnswersTheSameWordsTheSameWay` exists to catch exactly this. It
passes today only because no case's transmission depends on a slot — it is
asserting reproducibility over the half that is reproducible.

And `judgeAttempts = 2` is not the no-op D42 took it for. A second attempt can
genuinely differ, which makes "ask again" a real option and also means a retry
can turn a good answer into a worse one. Whether to retry on a low-confidence or
empty-slot judgement is now a policy question with a real answer behind it.

**It also changes how a `make test-model` run is read.** The suite is a hundred
calls, and on a corpus where every case is individually stable a single
`misheard` is now an expected outcome rather than a regression. Two full runs of
this corpus differed by exactly one: "charlie yankee november delta, one two
thousand" came back `contact` instead of `clearance_detail` on one pass of one
run, and passes eight times out of eight when run on its own. That case is the
canary D38 and D42 both use for prompt length, so the distinction matters and
there is a way to tell them apart — degeneration has a latency signature, about
twelve seconds against a corpus average under two. This one answered in 2.5.
Read the time before concluding the prompt has outgrown its budget.

Where this belongs is not here. The model is `qwen4:35b-a3b-q4_K_M` through Ollama and
MLX's GPU kernels are the likely source; confirming that, pinning it, or varying
the seed deliberately so the corpus measures a distribution rather than one
sample is `internal/llm`'s knob, which `acceptance_test.go` already says is
outside this package. Recorded, not done.

### D46 — the readback reminder fires while the pilot is still reading back

**Outside delivery — activation timing. Recorded, 2026-09-02. Not fixed here.**

`readbackWindow` is 30 seconds from the moment the clearance is issued. On the
live flight the clearance went out at 14:10:48 and the pilot read it back at
14:11:38, so the reminder was already overdue before they finished. What the
pilot heard was:

```
14:11:38  AC21, read back squawk.
14:11:44  AC21, verify clearance readback. cleared to John C Munro Hamilton
          Intl airport, CYOW four departure as filed, departure frequency ...
```

A specific question and a full re-read of the clearance, six seconds apart,
asking for different things. `askBack` then re-arms the timer, so a second full
re-read followed at 14:12:31.

Neither transmission is wrong on its own and the ordering is not a race Delivery
can see. The timer is carried by `internal/activation`, and the decision that
would fix this — do not fire a readback reminder for a flight whose transcript
is already in the pipeline — needs to know that a turn is inbound, which is a
fact about routing and the activation carrier rather than about this clearance.
Delivery could only paper over it by lengthening the window, which trades one
pilot's annoyance for another's silence.

Recorded here so the next pass inherits it. It is the same shape as D20's
observation that the timer must be tied to the clearance: it is, and being tied
to the right clearance is not the same as firing at the right moment.

### D47 — a vector SID clears the aircraft to no altitude at all

**Inside Delivery. Fixed in this round.**

Found by flying, at CYOW. The clearance was:

> AC21, cleared to John C Munro Hamilton Intl airport, CYOW four departure as
> filed, departure frequency one two eight point one seven five, squawk six
> five one four, altimeter two niner niner zero.

No altitude. Not "climb via SID", not "climb and maintain" — nothing. The
aircraft departed cleared to a level nobody had said, flew the SID to its end,
checked in with Departure and was told only "radar contact". It sat there.

`SIDCarriesClimb` is the Canadian profile's rule that naming a SID also assigns
the altitude published on it, and the rule is right for a procedure that
publishes one. CYOW4 does not. Its legs, from the file, are a `VA` to 780 feet
and then a `VM` — a leg the file terminates manually, which is ARINC's way of
saying "and then ATC will tell you". A procedure that ends by handing the
aircraft to a controller has no top altitude to inherit.

The flag was set from the profile alone:

```go
clearance.PublishedClimb = clearance.Departure != "" && profile.SIDCarriesClimb
```

while the line immediately below it already consulted the procedure, for the
same distinction and citing the same paragraph:

```go
clearance.ClimbVia = clearance.Departure != "" &&
    !clearance.PublishedClimb && !procedure.RadarVectored
```

FAA JO 7110.65BB 4-3-2 e.5 issues a SID with a radar vector segment using
"maintain (altitude)"; e.4 issues one with published crossing restrictions and
no vector segment with "climb via SID". Both orders agree a pilot does not
depart cleared to nothing. `PublishedClimb` now asks the procedure the same
question `ClimbVia` does, and the clearance falls through to the altitude
sentence it already had.

This was not one airport. DEL-IFR-002 already measures the vector-segment
filter against the shipped CIFP: 94.5% of the 34,839 published SIDs carry one,
and Toronto's, Ottawa's, Montreal's and Vancouver's are all vectored. So under
the Canadian profile this was every SID clearance this console issued.

The cost is downstream and it is the point: `contract.Strip.PublishedClimb` is
what made every position after Delivery decline to give a level, because
`departure.clearedAltitude` reads a published climb as "no assignment on the
board". One clearance that said nothing became a whole flight nobody would
give an altitude to.

Two tests asserted the old behavior and both are updated rather than deleted:
they were written against `vectored()` fixtures, so what they actually covered
was the vector SID and not the pilot-navigated one they described. The real
CIFP confirms it — DEDKI5's RW15B legs and ANCOL5's both carry a `VM`.

### D48 — no SID in this dataset publishes a climb the console can assign

**Inside Delivery. Not fixed; found while fixing D47.**

D47 narrows `SIDCarriesClimb` to procedures without a vector segment. What it
does not answer is whether any procedure left is one the flag is true of.

`contract.Procedure` carries `ClimbToFt` and no top altitude at all, and
`ClimbToFt` is the *lowest* published "+" altitude, which its own doc comment
says is not what a controller issues: "At Toronto it is a thousand feet on most
departures, because that is where the first leg ends and the turn begins."
Reading the Canadian CIFP files directly, the published "+" altitudes are 780
at CYOW, 520 at CYUL, and 970/1000/1100/2100/3000/FL240/FL260 at CYYZ — so a
real top altitude exists in the data at Toronto and is never the one decoded.

So `SIDCarriesClimb` may be asserting a fact this console cannot hold: it
suppresses the altitude on the strength of a published climb that nothing
carries. Establishing it needs a top-altitude field decoded from the procedure
and a decision about what a SID with several published altitudes assigns, which
is its own round and its own evidence rather than a live-flight fix.

### D49 — a transmission this controller understood perfectly is answered "say again"

**The answer is every role's, not Delivery's. The shared question and the model
task reach outside this package and are recorded in the cross-package decisions
below. Not fixed.**

D11 and D15 and D30 each took one class of transmission out of "say again" by
giving it an intent: a question about the clearance, an acknowledgement, a
request that is somebody else's. What is left over is the residue, and it is the
one case where "say again" is not merely unhelpful but false. A confident
`unknown` is the model saying *the words arrived and what they asked is not on
my list*. The pilot is told the opposite — that the words did not arrive — so
they say it again, louder, and get it again.

Three different things reach `default:` in `handlePilot` and only one of them is
this:

| reaching `intentUnknown` | what it means | right answer |
| --- | --- | --- |
| `judgeErr != nil` | the provider failed, timed out, or answered unreadably | say again — nothing was heard |
| `Confidence < minimumConfidence` | the model read something and is not sure | say again — the words are in doubt |
| `intent:"unknown"`, above the gate | heard fine, not on this seat's list | **not** say again |

Collapsing the three is the defect. The first two are a console that did not
work and a transmission in doubt, and more work spent on either produces
confident fiction; the third is a pilot who was perfectly clear. Separating
them is the same distinction `internal/atc/readback` already makes between
`unverified` and `incorrect`, for the same reason.

This is not Delivery's finding, though it was found here. Every role has the
same residue and answers it the same wrong way, and a pilot asking something
valid but off-procedure — which is most of what is said on a real frequency
between the procedural parts — hits it at whichever seat they are talking to.

**What the fix is, measured rather than assumed.** Against the configured
provider, `qwen4:35b-a3b-q4_K_M`, off-procedure transmissions were put to a short
second prompt carrying an enumerated fact sheet, each one twice: once with
hidden reasoning disabled the way every call in this console is today, and once
with it enabled and a budget large enough to finish.

| transmission | `think:false` | `think:true` |
| --- | --- | --- |
| how high before the handoff, and confirm altimeter | 3.3s, **`transition_altitude` — wrong** | 17.0s, `cleared_altitude` + `altimeter` — right |
| we copied the code but did not catch who we talk to after you | 2.9s, **refused** | 112.8s, `ground_frequency` — right |
| lost comms after departure, what altitude | 1.6s, right | 59.1s, right |
| is the level above or below the transition | 3.7s, right | 24.4s, right |
| confirm we are cleared to taxi | 1.4s, correctly refused | 30.0s, correctly refused |

**Reasoning earns its place, and the first reading of this said it did not.**
The first measurement ran with the judge's own `num_predict` of 256 and then
1024, and at those budgets the two interesting cases spent every token on
reasoning and returned an empty `response` — which looked like D38's pad-token
signature and was recorded as reasoning being the wrong mechanism. It was the
budget. Given room, reasoning answers the two cases the one-shot gets wrong:
"how high can we expect before the handoff" is the assigned level and not the
transition altitude, and "who do we talk to after you" is Ground, which takes
knowing what this position hands off to rather than matching a word in the
sheet. The one-shot also returns dirtier keys — `"transition_altitude_ft:
18000"`, the value glued to the key it was asked for — where reasoning returns
the bare key every time.

**It is far too slow to answer inline, which is what the second transmission is
for.** Seventeen to a hundred and thirteen seconds against a judge call that
averages 1.5 to 2.4s (D42). A pilot cannot hold a frequency for that, and a
controller activation produces at most one transmission, so the answer is two:
the stand-by now, and the answer when there is one. The mechanism already
exists and needs nothing new — commit the stand-by with a timer whose deadline
has already passed, carry the question in private state, and answer on the timer
activation, which `internal/activation` fires within its one-second tick.

A pilot who has transmitted since is the case that has to be got right, and the
console already has the fact for it: `Input.PilotIsAnswering` against the
ordinal the question was asked at. A newer turn is the one to answer, so the
pending answer is dropped and nothing is said — the same discipline every role's
reminders already use.

**The cost is bounded by refusing a truncated answer rather than by hoping.**
`num_predict` at 2048 caps the longest case at 75.1s and returns
`done_reason: "length"` with an empty `response`, so the bound is enforced by
the provider and the overrun is a refusal rather than a wait. That refusal is
the third answer, not a wrong one.

**What the model chooses is which question was asked, and nothing else.** It is
handed an enumeration of facts and returns the keys; the values are looked up
here, by key, from the sheet this package built. A parser that read the value out
of `"transition_altitude_ft: 18000"` would be reading a number the model wrote.
Every answer is `CategoryAdvisory` with no readback, which is what D11's answers
already are, and a fact this position does not hold is the honest sentence rather
than an invented one.

**The residue has a floor and the floor is worth having on its own.** A provider
that failed, an answer below the gate, a truncated one, or one naming no fact
all mean the same thing — the console does not know what they wanted — and the
pilot is told the words arrived and asked to state their request rather than to
repeat themselves. It needs no model call, and it is what every other branch
falls back to.

**Built, and the gate on it turned out to be the narrow part.** The mechanism is
in: a confident `unknown` stands the pilot by, the answering activation reports
the facts, and `DEL-LANG-009` is implemented. What building it measured is that
this seat's judge almost never says `unknown` about real off-procedure talk.
Three candidate utterances were put to the production prompt, twice each:

| what the pilot said | heard as | what the pilot gets today |
| --- | --- | --- |
| "is it always this busy on a Tuesday morning" | `unknown` | stood by, then answered |
| "sorry about that, we had the wrong headset plugged in" | `contact` | "go ahead" |
| "just so you know we may need a few extra minutes at the gate" | `contact` | "go ahead" |
| "any word on whether this weather is supposed to lift" | `other_role` | "contact Ground on 121.9" |

By this prompt's own definitions all three are defensible. `contact` is "an
opening call that reports who and where they are without asking for anything
yet", which is what the middle two are shaped like, and `other_role` lists the
weather by name. So the answer to a pilot asking about the weather is not "say
again" at all — it is being sent to Ground, who has no more of an answer, and
the answer to a pilot volunteering something is "go ahead", which invites a
transmission they have already made.

Those are different wrong answers from the one this finding started with and
arguably worse: "say again" wastes a transmission, and a redirect sends somebody
to the wrong position.

**So the gate was widened, and the round it needed is below.** `off_procedure`
is an act for a transmission that is clear and has no procedural answer at this
seat, `contact` is narrowed to an opening call that says nothing but who and
where, and asking about conditions is no longer an example of a request another
controller grants. Prompt v10. All four cases in the table now place correctly
and reach the stand-by.

**What it cost is the part D42 says to measure, and the answer is nothing.**
The whole corpus, twice: 115 calls, three misheard. Two are `both answers in one
breath`, which failed the same way before this change. The third was
`cancelling in the words a pilot actually uses` coming back `unknown` on one
pass of two — which looked like D38's length cliff and is not: four further runs
of that case alone were clean, so it is D45, the provider not reproducing its
own answer at temperature zero. The prompt grew by an act and a tightened
description and nothing else moved.

**One existing case moved and it moved correctly.** "Morning, lovely day for
it" was `unknown` and is now `off_procedure`, because you can tell exactly what
that pilot said. The cost is that a pleasantry now buys a stand-by and then "no
information on that" — two transmissions for something a controller would
answer with none. It is accepted rather than fixed: the fix is routing
pleasantries to `acknowledgement` and silence, and the way that goes wrong is a
real question answered with nothing, which is worse than a wasted transmission.
A live frequency should settle it.

**Two things the build corrected, both worth the record.** Refusing a truncated
completion on `done_reason` alone was wrong: the judge has always run to a
256-token bound, so a reply that fills it with a complete object in front of the
truncation has always parsed, and refusing it turned readable judgements into
"say again" against the real model. Only an empty completion is refused now, and
the reason is named. And the low-confidence mark has to be taken after act
promotion, not before: a mumbled request with a confident mayday behind it is a
mayday, and marking the turn doubted when the model's first act was unsure would
have answered that "say again".

**One pre-existing corpus failure was observed and is not this finding's.**
`both answers in one breath` — "charlie yankee november delta, one two thousand"
— comes back `contact` rather than `clearance_detail` on both passes, so an
identifier and a level supplied together are answered "go ahead". It is the same
shape as the table above: this prompt reaches for `contact` whenever a
transmission names the aircraft and asks for nothing in words. 108 calls, two
misheard, both of them that case.

### D50 — a position published twice reads as two positions

**Inside delivery. Half fixed; the other half is a decision, below.**

From the cockpit at CYYZ. The clearance the pilot actually got, read out of
Redis:

> AC21, cleared to Montreal Trudeau Intl airport, DEDKI five departure, MIGLO
> transition as filed, climb and maintain one two thousand, expect flight level
> three three zero, one zero minutes after departure, squawk zero seven one six,
> altimeter three zero three six, advise you have information Alpha.

No departure frequency, and the handoff that followed was "Contact Ground" with
no number. The pilot reported both.

**What it is not.** It looked at first like a regression: #608 moved
`DepartureFrequencyHz` out of the shared `Clearance` literal into a branch
about whether a VFR circuit flight is going to Departure at all. It is not —
`VFRKind`'s zero value is not `VFRLocal`, so `leavingTheArea()` is true on the
IFR path and the element is still assigned. The silence is D3's rule working
exactly as written, at a field that has three Ground frequencies and two
Departure frequencies.

**What is fixed.** `positionsFor` counted *positions* where the question is
about *channels*. A field routinely publishes a role more than once with every
entry naming the same number — a tower listed per runway end, a ground position
listed per terminal — and counting the entries made one answer look like
several. A pilot was then sent to a named role with no number to protect them
from an ambiguity that did not exist. Ground found this at CYOW, where every
tower entry says 118.8, and fixed it by counting distinct frequencies; this is
the same fix in the position that issues the clearance, and it covers the
departure frequency and the Ground handoff together.

It changes nothing at CYYZ. Toronto's numbers genuinely differ:

```
1053 121900 Ground South     1056 128800 Departures
1053 121650 Ground North     1056 127575 Departures
1053 119100 Ground Center
```

**What is left, and it is a decision rather than a defect.** D3 decided that a
field publishing several genuinely different frequencies for one role gets the
role and no number, on the grounds that naming the wrong one is worse than
naming none, and CLAUDE.md states it as architecture. The argument for
revisiting it is that the premise is not true of this console:

- Routing assigns a transcript by the frequency the pilot keyed up on, and
  `Directory.Resolve` resolves a role's station against the frequency the
  aircraft is tuned to. One Ground module answers on 121.900, 121.650 and
  119.100 alike. **There is no wrong one to be sent to** — a pilot given any of
  the three is worked normally, and a pilot given none is the only one who has
  to go and find it.
- Tower already names the first published and says so outright. Ground already
  falls back to whoever owns the sky. Delivery is the only role still choosing
  silence, so the rule is not uniform in the code either way.

The argument against is fidelity, and it is not weak: at a real Toronto the
three Ground positions are three controllers with three pieces of the field,
picking one is a facility's decision, and 3-9-3 a.1 lets the departure frequency
be omitted precisely because it is printed on the SID the pilot was assigned —
which this clearance did assign. A real pilot flying DEDKI5 has the number on
the chart. A simulator pilot without the chart does not, which is what this one
ran into.

**Decided by the user, and then decided better by them.** The first answer was
to name the first published position, on the argument above. The second was the
one that makes it right rather than merely non-silent: a field that splits a
role publishes the split in the names it gives the positions, and reading those
is a job for the model this console already runs.

So `contract.Sectors` exists, `routing.Directory` implements it, and a
controller naming somebody else's channel at Toronto asks which of Ground
South, Ground North and Ground Center works an aeroplane where this one is. It
is a facility fact in the shape `Airspace` and `Configuration` already have, so
the question is asked once in routing rather than seven times in seven roles.

Three things keep it off the critical path and out of the safety argument. The
question is only asked where a field publishes several genuinely different
frequencies for the role, so an ordinary airport never reaches a provider at
all. The aircraft's position arrives as one of sixteen compass points and one of
three distance bands, and the model layer fingerprints a request by its id — so
the id is built from the question rather than from the aeroplane, and every
later aircraft in the same corner of the same field is answered from the Redis
completion cache. And it authorizes nothing: the worst a wrong answer produces
is a real frequency of the right role at the right field, which this console
answers on anyway.

Failure is a third answer rather than a guess, exactly as it is for the readback
check. A provider that is down, a reply that names a frequency the field does
not publish, a confidence below the gate, a field whose names carry no
geography — Toronto publishes both of its departure sectors as "Departures" —
all answer nothing, and the caller names the first published position. Which is
where the decision above landed, and is now the floor rather than the ceiling.

**Measured against the model that will answer it**, because the whole design
rests on one claim a stub cannot test. `internal/routing`'s live suite puts
Toronto's real published names to `qwen4:35b-a3b-q4_K_M`:

| the aircraft | chose | took |
| --- | --- | --- |
| on the ground, out towards the edge of the field, south | Ground South, 121.900 | 2.7s |
| on the ground, out towards the edge of the field, north | Ground North, 121.650 | 2.2s |
| on the ground, in the middle of the field | Ground Center, 119.100 | 2.2s |
| airborne, Departure, two sectors both published as "Departures" | nothing | 2.5s |

Two things were wrong on the first run and both are worth writing down. The
parser wanted the frequency quoted, because the schema line asks for a string;
the model answers with a bare JSON number. That made a prompt the model was
getting **completely right** look like one that had never worked, which is the
argument for this suite existing in one sentence. And the middle of the field
came back as Ground North, because the question handed the model a compass
bearing at 300 metres from the reference point — where a bearing describes which
side of a terminal building an aeroplane is parked on. The close band now says
where the aircraft is and stops.

It is decoded as its own `ModelTaskSector`: no reasoning, a 128-token budget,
JSON. The answer task's 17-to-75 seconds is right for a question a pilot asked
and wrong for one asked while a controller is composing a transmission.

### D51 — "ready to copy" was heard as a call that asks for nothing

**Inside delivery. Flown at CYYZ, 2026-09-24. Fixed in the prompt; measured.**

```
20:48:15 PILOT     Toronto delivery good afternoon AC21 with IFR service to CYUL ready to copy.
20:48:15 DELIVERY  AC21, Delivery, go ahead.
20:48:42 PILOT     IFR2CUIUL ready to copy. AC21.
20:48:42 DELIVERY  AC21, Delivery, go ahead.
20:49:11 PILOT     IFR to CYUL ready to copy AC21.
20:49:11 DELIVERY  AC21, cleared to Montreal Trudeau Intl airport, ...
```

The judge called the first two `contact`. "Ready to copy" is the request, and
the prompt now says so, with that call among its examples (`delivery-judge-v11`).
Both transmissions are corpus cases. Against the real model the whole corpus
came back 117 of 120 right; the three misses were different cases on each run,
mostly a reply that was not JSON after eleven seconds, while the live consoles
were sharing the same server. An example carrying a `callsign` slot and the
garbled identifier made two unrelated cases worse and was taken out again.
### D52 — a clearance repeated without the callsign it was issued before

**Inside delivery. Found replaying CYYZ, 2026-09-24. Fixed.**

A clearance asked for in the first seconds of a session can go out before the
simulator has reported a callsign; it is stored as it was said, "Cleared to
Montreal Trudeau Intl airport, ...". When the pilot asked again with AC21 known,
Delivery repeated the stored text verbatim. The runtime refuses a transmission
that does not name the aircraft, the worker failed on that turn, and failed
again on it every time it was restarted. A repeated clearance is now addressed
to the callsign known when it is repeated.

The runtime half is recorded rather than changed: a role whose transmission is
refused takes its worker down with it, on the same input, forever. Whether that
input should be dead-lettered instead is the runtime's question.

### D53 — the code said back after a squawk correction was answered "roger"

**Inside delivery. Flown at CYYZ, 2026-09-25. Fixed.**

```
14:25:56 DELIVERY  AC21, negative, squawk one three four six.
14:26:39 PILOT     Squawk 1346 AC21.
14:26:39 DELIVERY  AC21, roger.
```

The code is the answer to a squawk correction, and it completes the readback.
The judge called it a squawk report, which confirmed the code and said "roger":
the clearance was never read back, the strip never went up as read back, and
the pilot was never sent to Ground. A clearance re-said to correct one element
now remembers which, and the code said back after a squawk correction goes the
way a correct readback does.

## The readback comparison moved out of this package

Done deliberately and outside a hardening pass, at the user's direction, because
the same class of bug had been found and fixed separately in several roles.

What moved is the comparison and only the comparison. `internal/atc/readback` is
handed the words this controller transmitted and the words the pilot said back,
and returns correct, incorrect or unverified. What stayed is everything this
document is about: a wrong element is corrected by saying that
element and not the whole clearance, a missing one is asked for and bounded by
`maxReadbackAsks`, the code is always required back, the level is required or
not according to the field's order (7110.65BB 2-4-3 against TC AIM RAC 6.1) and
never under climb-via, and an accepted readback hands off to Ground. Those rules
are now tested directly in `readback_internal_test.go` instead of through a
scenario that would be asserting its own stub.

Findings in this document were closed by per-role string handling that no
longer exists — a slot the model did not fill being read as an element the pilot
did not say, and the transcript searches written to work around it. Those
searches are gone. The rules they enforced are not: each is a case in
`internal/atc/readback/corpus_test.go`, put to the real model by
`make test-model` rather than to a stub by `make gate`. That is weaker evidence
on any single run and stronger evidence about the thing that actually decides,
and it is the trade the move makes.

The third verdict is new and is the safety-relevant part. `unverified` is a
provider that failed, timed out or answered below the confidence gate, and it is
not `incorrect`. Treating a slow model as a wrong readback reissues clearances
at pilots who already have them; treating it as a right one confirms a clearance
nobody checked. It becomes "say again", with the readback timer left running so
the bound still applies.


## Cross-package decisions

Per `CLAUDE.md`, work stops here and asks.

**D1** needed changes in `internal/atc/runtime`. The candidates were, cheapest
first:

1. **Do not consume a version for a no-op.** In `Runner.Execute`, when the
   reducer returns state byte-identical to what was loaded and the outcome has
   no events, record the input in the inbox without incrementing the version.
   Kills the interference at its source and helps every controller.
2. **Retry a conflict instead of failing the component.** `Worker.Process`
   re-decides the input on `ErrStateConflict`, bounded. Correct on its own but
   re-runs the model each time unless 3 lands too.
3. **Fingerprint the judgement on what it depends on rather than the version.**
   Delivery's own change, but only worth making with 1 or 2.
4. **Raise `WorldInterval`.** Cheapest, and wrong: it widens the window rather
   than closing it, and a slower model reopens it.

**Decided: 1 and 2, shipped in #582.** A turn that decided nothing no longer
takes a version, and a contended commit re-decides rather than failing the role;
an input that loses three times is left for stale reclaim rather than
dead-lettered. 3 is no longer needed for cost — with 1 in place a transcript
turn is not routinely contended — and is not scheduled.

**D6**'s non-altimeter half (runway in use, surface wind) is Ground's and
Tower's, not Delivery's. Nothing to do here; it is written down for those.

The second audit adds decisions that must be made before the affected milestone
can begin:

- **D3/D25:** D3's frequency decision is now the departure position serving the
  configured runway flow, with first-published fallback only when the facility
  publishes no flows. Implementing it still requires wiring `Configuration` to
  Delivery. D25 separately needs a deterministic runway/route-to-SID and
  transition decision; picking the first procedure is not acceptable.
- **D18:** decide where the operational profile lives. It should be explicit
  facility configuration or published metadata, not guessed solely from an
  ICAO prefix; a facility directive can differ inside one country.
- **D22:** either expose a bounded audio/readability fact or narrow radio-check
  phraseology to what transcript evidence can truthfully support.
- **D23/D31/D32:** expose route/fix lookup and airport-name search as read-only
  controller facts if route integrity, non-airport clearance limits and
  deterministic name resolution are in scope.
- **D24:** choose the public cleared-flight fact and its ownership. It must be
  consumable by later roles without exposing Delivery's private state.
- **D26:** ~~choose a facility-wide transponder-code reservation and lifecycle.
  Per-flight private state cannot guarantee uniqueness.~~ **Settled in #606:**
  `contract.BeaconCodes`, implemented in `internal/redis` the way the runway
  authority is, and console-wide rather than per facility because a code must be
  unique among the aircraft one radar can see.
- **D27:** choose which release/flow facts the product can authoritatively
  ingest. Without such a source, those branches must remain explicit `unable`
  or out of scope rather than simulated from the LLM.
- **D33:** decide whether this product is direct voice/typed-radio only. PDC,
  CPDLC, telephone and relay support each widen contracts outside Delivery.
- **D34:** decide whether transcript-to-flight correlation is authoritative
  enough to tolerate an omitted spoken callsign, and which component publishes
  a radio-ready spoken address when the filed designator is `ACA123` but the
  phraseology is "Air Canada one two three." Delivery still owns mismatch and
  missing-identity behavior.
- **D35:** ~~expose a current, fenced facility/phase/location fact or explicitly
  declare which existing flight fact Delivery may trust when deciding whether a
  departure clearance is appropriate.~~ **Settled in #599 without a shared-fact
  change:** Delivery trusts `Input.World.Ownship` and `Input.World.ObservedAt`,
  which routing already puts on every turn, and the field's published reference
  point. `FlightView.Phase` is trusted by nothing, because nothing writes it.
- **D36:** choose the authoritative source and ownership of route/level
  availability. Published minima and aircraft capability can reject an unsafe
  request, but only the controlling unit or its automation can say a level is
  available for traffic.
- **D37:** add explicit resumable flight-session identity and an end/replace
  event. Disconnect alone cannot distinguish a brief reconnect from tomorrow's
  new flight and must not be used as the reset signal.

- **D49:** ~~decide whether the answering pass gets a `ModelTask` of its own.~~
  **Decided by the user: name it.** `contract.ModelTaskAnswer`, because the
  dashboard is the reason `contract.ModelTask` distinguishes tasks at all —
  `model.completed` carries it, and one turn showing two `judge` calls hides the
  second behind the first. Naming it is also what lets the transport decode this
  task differently: `internal/llm/ollama.go` sends `think:false` and a
  256-token budget to every call, and this is the one task that needs neither.
  It reads only `response`, so Ollama's separate `thinking` field cannot reach a
  parser and is already captured in `Raw` for the rotating DEBUG log; what it
  needs adding is `done_reason`, so a completion that ran out of tokens
  reasoning is refused by that name rather than reported as an empty one.

  **The shared question is the larger decision and is the same argument
  `internal/atc/readback` won.** Seven roles asking "which of these facts did
  the pilot ask for" is seven prompts, seven parsers and seven confidence gates
  for a question that has no role vocabulary in it: the package is handed an
  enumeration and a transcript and returns which keys were named, and it never
  knows what a key means. It authorizes nothing, because it returns keys and
  never values and never words. What stays in each role is everything that is
  role-shaped — what goes on the sheet, what each fact sounds like, and the
  branch that decides to ask at all. So `internal/atc/answer` goes on
  `allowedByControllers` as the third entry, with the argument written into the
  test beside the other two, which is what that list being by name is for.

  The operational cost is real and is not hidden: the answer task holds a
  provider slot for 17 to 75 seconds and `-llm-concurrency` defaults to 2, so
  one pilot's off-procedure question can be half the facility's model capacity
  for a minute. The task takes its own deadline rather than the full
  `-llm-timeout`, and the default concurrency wants raising.

## Test contract for the hardening pass

The current test suite is a good deterministic-policy suite and a missing
language-acceptance suite. Hardening keeps both:

1. **Deterministic policy tests.** Production `Module` and runtime harness,
   injected judgements where a precise branch or model failure must be forced,
   and mock facts/events. These remain the fast ordinary `go test` gate.
2. **Real-model acceptance tests.** Production prompt, schema, parser and
   confidence gate calling the configured Ollama model. Airports, stations,
   plans, procedures, weather, world state, clocks, coordination and delivery
   events stay mocked. Every pilot-initiated use case has this path; there is no
   keyword fallback. Provider timeout/malformed-response injection remains in
   layer 1 because a real provider cannot be asked to fail reproducibly.

The real-model suite should be an explicit required hardening command, separate
from hermetic `make gate`, with model name/digest, prompt version/hash, decoding
options, corpus version and latency recorded in its result. Pin a seed where the
provider supports one and repeat the safety-critical/ambiguous corpus across a
small declared seed set; one lucky classification is not acceptance evidence.
Assert parsed acts, committed state, authorized effects and safety invariants;
do not make a changing confidence decimal or raw provider prose the golden
result. Exact radio text remains a deterministic phraseology assertion after
the model has selected meaning.

### D54 — the correction read back was checked against the whole clearance

Out of Ottawa, the full readback came back with "Climb and maintain 1/2000",
the model read the slash as a fraction — fifteen hundred — and Delivery said
"negative, climb and maintain one two thousand". The pilot answered "initial
climb 12000 AC21", which is the readback a correction is owed, and it was
checked against the whole clearance: no squawk in it, so "read back squawk",
then "verify callsign" to a code read back under a misheard callsign.

D53 made the code said back after a squawk correction complete the readback;
every other correction still checked the next transmission against the whole
clearance. A clearance re-issued to correct one element now has its next
readback checked against that correction alone — its words and that element as
the one required — and a correct one completes the readback. The rest of the
clearance was read back already; the correction is what was said since.

The slash is the shared readback check's to learn, and it now has: the prompt
says a slash or a dash between the thousands digits and the zeros is a spelled
thousand, and only that separator. Measured three times each against gemma4:12b
before and after: the Ottawa readback went from rejected 3/3 to accepted 3/3,
no other case changed, and "flight level 2900" for flight level 290 is still
rejected.

### D55 — every clearance's initial climb is twelve thousand

Every IFR clearance out of Ottawa and Toronto said "climb and maintain one two
thousand". Both fields' departures are vector SIDs, so the clearance carries an
altitude of its own, and the only fact Delivery read for it was the airspace:
both terminal areas are Class C to 12,500 feet, and twelve thousand is the
highest whole thousand under that. Real clearances off these fields say what
the SID chart's "maintain" line says — commonly five to seven thousand.

That line is not in the data. The simulator's CIFP is Navigraph's (Jeppesen
source, cycle 2406) in ARINC 424, which codes restrictions at fixes and not the
text printed on a chart, and no separate Navigraph FMS database is installed.
What the legs do publish is used now: an "at", an "at or below" or the top of a
"between" restriction on the SID, off the runway in use and onto the filed
transition, is a limit the aircraft cannot be cleared above, and the highest
such limit is where the procedure stops — unless a later floor climbs past it,
which makes it one fix's limit rather than the departure's. A leg that ends on
reaching an altitude (a VA to 1,000 feet) is a climb through it, not a limit.
The lower of the procedure's limit and the airspace's wins.

What this changes is small and the finding stays open. Ottawa's CYOW4 publishes
nothing but a climb on runway heading and vectors, so Ottawa still says twelve
thousand. At Toronto, KEPTA3 and MAVAN3 publish "at or below 9,000" at WOZEE and
now clear to nine thousand on that transition; ANCOL5's FL220 at GGUCE is above
the terminal area and changes nothing. The realistic number needs a source that
carries the chart's stop altitude.

### D56 — a clearance amended to an airport nobody named

Replaying AC21 and DAL114 together, DAL114 held a clearance to Los Angeles Intl
and called again, as the recorded pilot had: "pick up IFR to Los Angeles
KALYM Alpha X-ray". The model filled the destination with KLAS. A different
destination is not a repeat, so Delivery read it as a request for a new limit
and said "amended clearance, cleared to Harry Reid Intl airport". The pilot
never mentioned Las Vegas. An amendment is a change somebody asked for
(7110.65 4-2-5), and the words named the airport already on the strip.

The model's identifier is now checked against the destination the flight
already has, from the clearance or else the filed plan. If the transmission
names that airport, by any part of its published name or by its city, and does
not name the model's airport, the held destination stands. That makes the call
a repeat and the same clearance is said again. A pilot who names a different
airport still gets it. So does one who names neither, because then the model
read an identifier this check cannot read.

The same replay read back squawk 4334 against an issued 5157 three times. That
is the replay and not the controller: the recorded pilot was reading back the
code the live console gave them.

### D57 — a clearance retired at cruise because Delivery had not heard from it

Flown live on 7 October, CYYZ to KLAX, AC21 was cleared at 14:25Z and handed to
Ground two minutes later, and Delivery heard nothing more from it, as it should
not. At about 18:27Z, at FL400 over Nevada, a position update reached Delivery
more than four hours after its last decision, and the gone-quiet rule retired
the session. The strip went with it, taking the destination, the route and the
code off the board. At 18:58Z Los Angeles Center had no arrival to plan: "when
are we going to get descend clearance?" was answered "unable, Center has no
information on that", and "request lower" with "say requested altitude".

A flight plan stays active until the aircraft lands or the pilot ends the
flight. Silence is no longer evidence while the aircraft is airborne holding a
clearance, by the same fresh-position test the void time uses. On the ground
it counts again. A pilot who reconnects tomorrow is still retired, and so is
one who ends the flight, files a new plan or changes callsign.

The strip also expires on its own after six hours in `internal/redis`, which a
long-haul flight outlives. That is a separate fix.

### D58 — no departure assigned where none was named in the route

Flown live on 24 October, DAL1616 out of KLGA for KDCA, filed "DCT BIGGY Q75 MXE
CLIPR3". The clearance carried no departure procedure. LaGuardia publishes
five SIDs, none with a transition, so nothing in the route named one, and
three serve runway 13: GLDMN8, NTHNS6 and TNNIS6. With several and nothing to
choose between them Delivery assigned none (`no_departure_procedure_matches_the_route`).

A pilot who files no SID is assigned one (4-3-2 c), and the controller picks
the one that takes the aircraft toward its route. Where the route names no
procedure or transition, Delivery now measures each serving procedure's track
miles from the field through its fixes, and from its last fix to the route's
first fix, and assigns the shortest. Off 13 for BIGGY that is GLDMN8 (about 61
miles, against 63 for NTHNS6; TNNIS6 turns northeast). A facility's real
assignment is in its letters of agreement, which nothing here has. Without fix
positions, or with a route that cannot be placed, nothing is guessed.

The same clearance also named no departure frequency, because KLGA's data
publishes none: 128.8 and 120.4 are both "NEW YORK APP". That is the routing
and navdata question of which position works a departure where a field only
publishes approach, and it is recorded rather than fixed here.

### D59 — a stood-by question answered after the pilot had moved on

DAL1616 out of KLGA on 24 October. "Transitions." was stood by at 23:29:31 and
the answering call ran its full five minutes. Delivery takes its inputs one at a
time, so three clearance requests (23:30, 23:32, 23:34) queued behind it, and at
23:34:48 the stale question was answered "say your request".

The answer is now worked out on one activation and said on the next, by
re-firing the answer timer at once. Anything the pilot said while the model was
thinking is queued ahead of that timer, so it is heard first and retires the
question; the held answer is then never said, and when nothing came it goes out
with no second model call. Every role answers this way. How long one call may
hold a position is a separate question for the runtime.

### D60 — a fragment stood by for the reasoning question

The same "Transitions." was one word: it named nobody and asked nothing, and it
was stood by and put to the reasoning question. A transmission under three words
that judgement cannot place is a transmission in doubt, and the answer is "say
again". Acknowledgements and pleasantries are judged as such before this.

### D61 — "verify squawk" two seconds after "readback correct"

At 23:40:24 the readback was correct, and at 23:40:26, at the gate with the
transponder still on 2000, Delivery asked "verify squawk six seven two five". A
pilot sets the code after the clearance and before pushing or taxiing (AIM
4-1-20). The readback now records when it came, and the code is not asked about
for two minutes after it.

### D62 — every readback reminder silenced as "already answering"

From 23:36 to 23:40 the readback timer fired nine times and was silenced every
time as the pilot "already answering". The Redis timer store kept a timer's kind
and deadline and dropped the turn it was armed at, so every timer came back
armed at zero and "has the pilot spoken since?" was true of any pilot who had
ever spoken. Fixed in `internal/redis` with the user's decision; the in-memory
fake the activation tests use had kept the field, which is why nothing caught
it. It affected every role's deadlines about the pilot, not only Delivery's.

### D63 — the answer to "read back altitude" checked against the whole clearance

Out of Montreal on 25 October, the first readback was complete and correct —
limit, level, expected level, departure frequency, code, ATIS — and the shared
check came back "incorrect: altitude, expected 3053, missing": it had read the
altimeter, three zero five three, as a level. Delivery asked "read back
altitude". The pilot answered "initial climb 12,000", which was checked against
the whole clearance and failed for the squawk they had read back a minute
before, so Delivery asked "read back squawk". "Squawk 1426" was judged a report
of the code and answered "roger", the readback stayed open, and the overdue
timer read the whole clearance to the pilot again. The identical readback four
minutes later was accepted.

D54 narrowed the check after a correction and not after an ask. Four changes in
Delivery:

- An ask records the element (`Clearance.AskedFor`), and the next readback is
  held against that element alone, as a correction's is.
- The code said after "read back squawk" completes the readback, as it already
  did after "negative, squawk …".
- A verdict that an element is missing fails the readback only when the element
  is on this facility's must-come-back list. Under the Canadian order that is
  the code alone unless the level was amended, so the Montreal readback is
  accepted outright; under the FAA order the level is on the list, and the same
  model mistake costs one "read back altitude" and its answer rather than a
  loop.
- A reminder while an element is owed asks for that element, not the whole
  clearance.

The altimeter misread itself is the shared check's to learn, and it is not
fixed here: `internal/atc/readback` is outside this role.

### D64 — a variable wind chose no runway, so no departure was assigned

Out of Montreal on 25 October, CYUL reported VRB02KT. Montreal publishes four
flows, 06 first for winds from 330 to 150 up to fifteen knots, and the runway
selection skipped every one of them for a wind with no direction; the calm-wind
fallback was for calm only, and a variable wind is not "known". So no runway
was in use, Delivery cleared AC21 "as filed" with `departureNone:
no_runway_in_use` instead of CYUL5, and Departure — which turns an aircraft
unasked only onto a radar-vectored SID on its strip — said "radar contact,
climb and maintain one two thousand" and nothing else.

Fixed in `internal/weather` with the user's decision: a calm or variable wind
takes the field's first published flow whose speed limit admits it, the
author's preferred configuration (Montreal: 06), and one past every flow or at
a field with none takes the existing stable calm-wind choice. It affects every
role that reads the runway in use, not only Delivery.

### D65 — the clearance named one departure frequency and Tower another

Out of Montreal on 25 October the clearance said "departure frequency one two
zero point four two five" and Tower, after takeoff from 06L, said "contact
Departure one two four point six five". Montreal publishes two departure
positions, and both controllers asked which of them works an aircraft where it
is: Delivery with the aircraft at the gate, Tower with it airborne off the end
of 06L. The field had already answered the question a different way — its
apt.dat runway uses name the departure frequency per runway, 124.65 in the 06
flow and 120.425 in the 24 flow — and the parser dropped it.

Fixed with the user's decision: `internal/navdata` keeps each runway use's
frequency (`navdata-parser-v12`), the runway in use carries the flow's
departure frequency, and Delivery clears with it when it is one of the field's
published departure positions, falling back to the sector answer otherwise.
Tower hands a departure to the frequency on its strip (T18).

### D65 — the clearance and Tower named two different departure frequencies

Out of Montreal on 25 October the clearance said "departure frequency one two
zero point four two five" and Tower, after takeoff from 06L, said "contact
Departure one two four point six five". Montreal publishes two departure
positions, and both controllers asked `contract.Sectors` which works an
aircraft where it is: Delivery with the aircraft at its gate, Tower with it off
the end of 06L, and the two answers differed. The field had already said which:
apt.dat writes a departure frequency on every runway use, and Montreal's 06
flow departs on 124.65 and its 24 flow on 120.425. The parser read those rows
and dropped the frequency.

Fixed with the user's decision, in three places: `internal/navdata` keeps each
runway use's frequency (`navdata-parser-v12`), `contract.RunwayInUse` carries
the departure frequency of the flow in use, and Delivery clears with it where it
is one of the field's published departure positions, falling back to the
sector answer otherwise. Tower hands a departure to the frequency on its strip
(T18), so the two can no longer disagree.

### Mock fact sets

- **CYYZ/Canada controlled:** several Ground and Departure positions, real-style
  SID choices, current/stale ATIS letters and a runway configuration.
- **CYOW/simple controlled:** exactly one downstream position and one compatible
  procedure, useful for the unambiguous happy path.
- **Canadian non-towered/FSS:** pre-taxi validation, release and void-time
  events, with no Tower position.
- **FAA profiles, when enabled:** one towered and one non-towered field, so FAA
  readback and EDCT/release behavior never leaks into CYYZ by accident.
- **Damaged/ambiguous facts:** no airport, duplicate airport names, zero/several
  SID matches, route discontinuity, unavailable weather/ATIS, code exhaustion,
  and stale or out-of-order events.

### Scenario families

Every row that begins with pilot speech uses the real model at least once, with
clean, colloquial/abbreviated, and plausible STT-damaged wording. Compound acts
get their own examples rather than being inferred from single-intent coverage.

| Family | Required cases |
|---|---|
| Contact/comms | initial call, radio check, absent/abbreviated/mismatched/changed callsign, similar callsigns, wrong-aircraft reply, unreadable/low-confidence, blocked/partial, social/roger, wrong-role request and redirect |
| Language boundary | prompt-injection-like speech, quoted ATC words versus pilot intent, JSON/code-like speech, foreign or mixed language, long/noisy transmission, model timeout/malformed output and a valid act just below/above each confidence gate |
| IFR request collection | filed complete, filed invalid/stale/wrong origin, no plan/airfile path, destination then altitude across turns, name ambiguity, repeat request |
| Clearance composition | limit, SID/transition or no SID, route/provenance, operationally available/unavailable/unknown initial and expected altitude, departure frequency, code, conditions and special restrictions |
| Acceptance/readback | profile-specific abbreviated and full readbacks; correct, wrong, missing, extra and uncertain elements; correction; timeout; stale timer |
| Change/end | pilot unable plus alternative, question, repeat, controller/pilot amendment, destination/route/level change, cancel before/after acceptance, nothing to cancel |
| VFR/mixed rules | local/departing VFR, code request, CVFR/SVFR receive-and-coordinate, VFR release of IFR, composite-plan boundary, IFR↔VFR conversion |
| Delay/release | standby/not ready, clearance on request/available, start time, validation, hold/release, release time, void/expiry/intentions, profile-specific flow restrictions |
| Abnormal/emergency | Mayday, Pan-Pan, minimum fuel, medical, smoke/fire, equipment/RNAV/transponder failure, security; each alone and combined with another act |
| Effects/failure | fail and replay every stateful transmission; duplicate/CAS retry; out-of-order delivery, timer, plan, weather, ATIS, coordination, release and old-session events |
| Eligibility/facility | parked/push/taxi/holding short, airborne IFR pickup, arrival, remote outlet, wrong airport, unknown/stale location, phase change before/after issue |
| Fleet/shared state | concurrent code allocation, two console replicas, similar callsigns/cross-readbacks, multi-position resolution, reconnect versus new flight, public-strip replacement on amendment/cancellation, downstream handoff |

Core invariants apply across the matrix:

- The LLM extracts meaning; it never selects a route, SID, altitude, frequency,
  code, policy profile or authority.
- Every authority-bearing value is grounded in a validated transcript span or
  an identified deterministic fact; a normalized model slot alone is not
  evidence that the pilot said it.
- Zero or several deterministic matches produce clarification/standby/unable,
  never array-order selection.
- Uncertain language, stale facts and failed delivery cannot create or advance
  authority.
- A superseded input, timer, plan, release or delivery result cannot mutate the
  current clearance.
- An input from a retired flight session cannot mutate its successor, even when
  both came from the same plugin installation.
- Exactly what the pilot accepted is exactly what downstream roles receive.

## Milestones

Each milestone closes its deterministic scenarios, its applicable real-model
utterance corpus, `make gate`, and the explicit real-model hardening command.
In-sim confirmation remains separate evidence.

- **M-D0 — the turn commits.** D1. **Done, #582.** Everything else on this list
  was waiting on it: until a transcript turn could commit at all, none of the
  rest could be verified against a live aircraft.

- **M-D1 — Delivery remembers what it was told.** D2, D14. **Done, #584.**
  `State.Requested` is the strip a controller writes on while they talk: filled
  from whichever slots each turn supplies, cleared when the clearance is issued,
  and stale after five minutes because an identifier from before the pilot went
  away is not an answer to a question asked now. The judge gained a
  `clearance_detail` intent, so a bare identifier or a bare level is heard as
  the answer it is rather than forced through `clearance_request`. What the
  pilot says now still beats what they said a moment ago, which beats what they
  filed — and a value read off the strip is deliberately not written into the
  request, so the clearance still records which elements were filed rather than
  spoken.

- **M-D2 — define the controller, executable coverage and flight lifecycle.**
  D18, D19, D37. **Done.** D18 in #587: Canada/controlled is the first profile,
  selected from the field's own published country and recorded on every flight.
  D19 across #586 and #590: the catalog names the findings and milestone for
  every use case, the corpus names the use cases for every utterance, and
  `make test-model` puts those utterances to the configured model through the
  production prompt. D37 in #588 and #589: three signals Delivery can see on its
  own — a new callsign, a new filed plan, a time-to-live — plus the pilot saying
  so from the panel, which is the only one that is not an inference.

  Two things this milestone deliberately did not do, both recorded in their
  findings: a console-wide flight-session identity, and seed variation in the
  acceptance suite.

- **M-D3 — uncertain identity or urgent language cannot fall behind ordinary
  intent.** D13, D21, D22, D34. **Done except one recorded gap.** D13 and D21 in
  #591: multi-act judgement with deterministic priority, and the emergency
  categories. D22's gate and honest radio check, and D34's identity fence, in
  #592. Two things this milestone deliberately did not do, both recorded in
  their findings: transcript-grounded evidence for authority-bearing slots
  (`DEL-LANG-003`), and the runtime's unaddressed-clearance hole. Add multi-act judgement and deterministic
  priority, emergency categories, the transcript-confidence gate, honest
  radio-check behavior and an identity fence. Close with each emergency alone
  and combined with a readback/request, plus damaged transcript, similar
  callsign and wrong-aircraft cases that authorize nothing.

- **M-D4 — Delivery can hold a conversation.** D11, D15, D30, D32, D49, building
  on completed D2/D14. **Mostly done in #593:** questions, acknowledgements and
  wrong-role redirects all have explicit outcomes, and none of them is "say
  again" any more. Two remain. D32 is resolving one unambiguous airport name.
  D49 is the residue of the other three: a transmission this controller heard
  perfectly and still cannot classify falls to "say again", which is the one
  answer that is false rather than merely unhelpful. D38, found while doing the departure work, is fixed in #594. Questions, acknowledgements, standby, inability and
  wrong-role requests have explicit outcomes; one unambiguous airport name
  resolves while several cause clarification. Close with a no-plan request
  collected over several turns using the real model.

- **M-D5 — the clearance is an honest, durable strip.** D7, D9, D23, D24, D35.
  **Done.** D7, D9 and most of D23 in #598; D35 in #599; D24 in #600. What
  remains of D23 — continuity of the route itself, and equipment compatibility —
  needs facts nothing publishes, and is recorded there rather than scheduled.

  Original scope follows.
  Store the exact route/limit/altitudes/procedure/restrictions and provenance,
  reject a plan for the wrong origin or without a usable route, say "as filed"
  only when its conditions hold, reject or redirect an aircraft ineligible for
  a departure clearance here, and publish the accepted public clearance for
  later roles. The airport limit includes the required word "airport."

- **M-D6 — the whole CYYZ departure clearance.** D3, D4, D25, D36. **Mostly
  done in #594.** The procedure is assigned from the runway in use and the filed
  route, and only where it has a radar vector segment; the frequency follows
  3-9-3 a.1 from there; the altitude element turned out to be correct already at
  this facility, for a reason the data had to be read to find. What remains is a
  field where e.5 does not apply — "climb via SID", and the "expect" element for
  a level that is not the one the pilot asked for (D36). Resolve the
  runway/route to one compatible SID and departure position; issue its initial
  altitude and an operationally supported expected/requested cruise element;
  handle unavailable/unknown levels, zero/several matches and pilot inability
  safely. This milestone does not invent a 5,000-foot default, claim traffic
  availability from published minima, or choose the first published
  procedure/frequency.

- **M-D7 — the field's conditions are truthful.** D5, D6, D17. Distinguish
  current, more-than-one-hour-old, missing and clock-domain-invalid weather;
  distinguish no ATIS service from missing/stale ATIS data; verify or correct a
  reported edition only from an authoritative projection. Ground/Tower retain
  responsibility for their departure-information elements.

- **M-D13 — the clearance a real field can actually issue.** D39, D40, D41.
  **D39 in #605.** Found flying it on 2026-09-01, and taken ahead of the rest of
  this list because every one of them is something a pilot is missing right now.
  D40 is Ground's and D41 is M-D11's, both recorded rather than done. Say "climb via
  SID" (4-3-2 e.4) and the top altitude that goes with it, so the procedures a
  modern field publishes stop being unassignable; give the departure frequency
  wherever no SID excuses it; and give an initial climb rather than clearing an
  aircraft to its cruise level off the ground. D40 is Ground's to read the strip
  and D41 is M-D11's allocation, both recorded here rather than done here.

- **M-D8 — acceptance and delivery are exact.** D8, D20, D28. **Done.** D8 and
  D20 in #604, D28 in #607. Build the
  profile-specific required-element set from the issued clearance, survive STT
  omissions without accepting wrong data, fence timers to their clearance, and
  compensate every failed stateful transmission. Close with failure and stale
  event injection for issue, correction, reminder, squawk query and handoff.

- **M-D9 — a clearance can change or end.** D10, D12. **Done in #597** for the
  pre-departure cases this controller owns: cancellation, refusal and
  amendment. Conversion between IFR and VFR is M-D10's, and the public strip an
  amendment would have to replace atomically does not exist yet (D24).

  Original scope follows. Refusal, pilot-requested
  alternatives, controller amendments, destination/route/altitude changes,
  IFR cancellation and conversion all preserve what remains in force and
  replace the public strip atomically. Cancellation phraseology is scoped to
  its turn and cannot replay later.

- **M-D10 — VFR is more than a code.** D29. **Done in #608** for the outcomes
  this console has facts for: local against departing, special VFR refused to
  the position that owns the control zone, and conversion between rules said as
  a cancellation rather than absorbed into an amendment. CVFR, composite plans
  and VFR release during a delay are deferred in `DEL-VFR-004` with the fact
  each is waiting on.

  Original scope follows. Record local/destination/direction
  intent, distinguish a repeat from a changed VFR request, and implement only
  the VFR/CVFR/SVFR/mixed-rules outcomes the Canadian controlled profile can
  authorize or explicitly coordinate.

- **M-D11 — codes are unique while in use.** D26, D41. **Done in #606**, taken
  ahead of the rest of the list because a pilot hit it. The shared fenced
  allocation, the release lifecycle and the HA scenarios are there — 64 flights
  allocating at once, every one of them preferring the same code, all distinct.
  Jurisdiction ranges are not, and are recorded in `DEL-SQUAWK-004` as a
  fidelity gap rather than a safety one: the console-wide pool is a stronger
  guarantee than per-facility blocks would be.

- **M-D12 — clearance pending and release states.** D16, D27. **Done in #609,
  for the one member of this family the console has a fact for.** D16's void
  time is built: which fields need one is the published position list, the
  expiry marks the clearance rather than deleting it, and asking again is a
  request for a release. The rest of D27 is deferred in `DEL-RELEASE-002`
  through `-004`, each naming the fact it waits on — a release nothing
  publishes, a state that would be a lie, an intent the prompt has twice
  refused, and an FSS the position list cannot see.

  Original scope follows. After the
  Canadian controlled path is solid, add the Canadian non-towered/FSS profile:
  clearance on request, pre-taxi validation, hold/release, release time and
  void-time expiry without confusing a void release with a cancelled plan.
  FAA EDCT/CFR/ground-stop behavior is a later profile with a real fact source.

Deferred by explicit scope decision: D31 non-airport/through/short-range limits
until route/fix facts exist; D33 alternate delivery media if the product remains
direct radio; FAA-specific profiles after CYYZ; and D6's runway/surface-wind
speech in Ground and Tower.

Recorded and left for whoever owns the machinery, not for a Delivery pass: D45's
non-reproducible slot extraction, which is `internal/llm`'s decode and the
provider's, and D46's readback reminder arriving on top of the readback, which
is `internal/activation`'s timing. Both were measured during the D43 fix and
neither can be answered from inside one controller.


## D60 — Tokyo: a clearance with no altitude and nothing to expect

Out of RJTT the clearance was "cleared to Seoul Incheon INTL airport, BEKL4B
departure as filed, departure frequency one two zero point eight, squawk seven
seven five three" — no level at all, and no "expect". Delivery had two national
profiles, Canadian and FAA, and a country in neither fell to the Canadian, whose
SID carries its own climb so that no level is spoken. That is right at a NAV
CANADA field and wrong almost everywhere else.

A country the dataset names and this controller has no national order for is
now worked to ICAO PANS-ATM, which is what most of them are built on. A
departure clearance under ICAO always carries a cleared level and the level is
read back (Doc 4444 6.3.2, 12.3.3). A SID with published restrictions is "climb
via SID to (level)", where the level is the highest altitude the SID publishes —
BEKL4B ends at or above FL170 at BEKLA, and no cleared level may be below it —
and the level filed is "expect (level), one zero minutes after departure". A
vector SID is "climb and maintain", as elsewhere. Canada and the US keep their
own.

## D61 — Incheon south flow: SEL1S for an aircraft bound west

Out of Incheon on 30 October for Chengdu, filed "DCT NOPIK Y697 AGAVO A591 …",
with 15L in use. The clearance was "SEL1S departure as filed". SEL1S turns east
to the Seoul VORTAC, and Chengdu is west-southwest.

NOPIK's own departures, NOPI2A and NOPI2Y, are published only off 33L/R and
34L/R. In the south flow the way west is BINI3C off 15L/R (BINI3H off 16L/R),
which ends at BINIL, the next point on Y697 after NOPIK. The route string
names the ends of the airways and not what lies along them, so nothing in it
named a 15L departure or a transition one publishes. The fallback, the
departure whose end is the shortest way to the route's first fix, measured
SEL1S's hop east to SEL as shorter than BINI3C's path to BINIL.

Fixed: before measuring, the departure that ends on the planner's navlog wins.
That is a transition, or the last fix of its path off the runway in use, that is
a point the route passes. Where several do, the one that joins the route
soonest wins; two joining at the same point is no answer. The navlog is
`contract.FlightPlan.Fixes`, added for Departure in P43.

Recorded, not fixed: before the clearance the pilot asked "request IFR with
BINI3H SID", and earlier "using runway 16L, request new SID" got "unable,
contact Ground". A pilot's request for a particular departure is not
understood at all: it is neither honoured where it serves the runway in use and
joins the route, nor refused with a reason where it does not (BINI3H is a 16L/R
departure with 15L in use).

## D62 — a clearance readback after "new flight" answered by nothing

At Incheon on 2 November, the pilot pressed "new flight" at 00:07:45 and asked
for an IFR clearance at 00:08:03. Delivery read out the previous evening's
clearance, word for word: the same squawk, BINI3C, FL180. At 00:09:03 the
pilot read it back and heard nothing at all. The committed outcome was
`delivery_handoff_read_back`.

Two faults, in this order.

**The session end reached no controller.** `internal/activation` delivered it
only to the roles its interest record named. That record expires two hours
after a role last committed for the flight, and the previous flight's last
outcome was about 21:18. Controller state has no expiry, so Delivery still held
the 20:55 clearance, read back and handed to Ground. Asked again, it repeated
that clearance. The session end now goes to every role. A role with nothing to
forget costs one empty commit.

**Any other frequency counted as the pilot leaving for Ground.** With
`HandedToGround` set, a transmission naming any channel but Delivery's own was
treated as the "contact Ground" readback and not answered. A clearance readback
names the departure frequency, 125.15. Delivery now keeps the channel it sent
the aircraft to (`GroundHz`), and only that channel said back counts. A record
from before the field existed falls back to any channel except Delivery's own
and the clearance's departure frequency.

## D63 — "contact Ground" on a frequency that is the tower's

At Hanoi Noi Bai (2026-11-02, AC21), Delivery confirmed the readback with
"readback correct. Contact Ground one one eight point four when ready to
taxi." The field publishes no Ground position, so routing binds Ground to the
tower's 118.4 (T38). The number was right, but there is no "Hanoi Ground"
for the pilot to call: whoever answers on 118.4 is Noi Bai Tower, doing
ground control itself (FAA JO 7210.3 combined positions).

**Fixed.** Delivery names the position that works ground control at the
field. That is "Tower" where the published Ground binding is
`CombinedWith: tower`, and "Ground" everywhere else. This covers both the
handoff after the readback and the redirect of a taxi request ("unable,
contact Tower one one eight point four"). The pilot's call on 118.4 still
reaches the Ground role, through the handoff's custody.

## D64 — "Air New Zealand" asked to verify its callsign

At Queenstown (2026-11-10, ANZ1551), the pilot called Delivery as "Air New
Zealand fifteen fifty-one" and was answered "verify callsign". ANZ's
telephony in FAA JO 7340.2 is NEW ZEALAND. The name was matched, but the
leading "Air" stayed in the reading, so ANZ1551 was read as AIRANZ1551, which
is somebody else. Air New Zealand is the company the designator is assigned
to, and a pilot naming the company they fly for has identified themselves.

**Fixed.**

- The embedded table now carries each designator's company from the same
  page. `scripts/fetch-7340-2.sh` writes it as a third column; every
  telephony value is unchanged.
- `contract.Companies` is optional on `contract.Telephony`, and
  `airline.Designators` implements it.
- A callsign is now matched in either of two forms:
  - the telephony with any words of the company's name on either side, as in
    "Air New Zealand", "Delta Air Lines";
  - the first two or more words of the company's name, as in "British
    Airways" for SPEEDBIRD.
- Corporate forms (LTD, INC, ...) are dropped, and no company word can absorb
  a word of the flight number.
- One company word alone is not a name: "Air 1551" is still asked.
- The reply still uses the telephony, "New Zealand fifteen fifty-one" (FAA JO
  7110.65 2-4-20).
- Ground's identity check has its own copy of the reading and gets the same
  change.

## D65 — a departure that goes the wrong way, assigned over the one that goes any way

Thunder Bay, 14 November 2026: ACA4418, filed "DCT GABOV DCT GOVIT NORAK6"
west to Winnipeg, was cleared on the LESIS four departure. LESIS is 29 miles
south-east of the field and the procedure continues to BOTIT; GABOV is 198
miles west-north-west. Departure then vectored the aircraft toward LESIS,
behind it.

CYQT publishes three departures: CYQT1 off every runway, which publishes no
fix at all (a radar-vector departure), and LESIS4 and NUBOM3, both eastbound.
With no SID in the route, Delivery assigns the one whose path reaches the
route soonest (D61). It skipped any procedure publishing no fix, because there
is nothing to measure, so CYQT1 could never be chosen.

**Fixed.** A departure whose first fix lies more than 90 degrees from the
bearing to the filed route goes the wrong way. Where a radar-vector departure
serves the runway, every one that goes the wrong way is passed over, and if
none is left the radar-vector departure is assigned: "CYQT one departure".
Departure then vectors toward the route's first fix. A field with no
radar-vector departure is unchanged.

### D66 — a pilot asking for a different departure was sent to Ground

San Francisco, 16 November 2026 (`~/atc-flights/2026-11-16-190322-05eed4`).
ACL1, B732 to South Lake Tahoe, filed `SFO5 OAK V6 SWR DCT` at 17,000.

```text
pilot  request IFR clearance
atc    Admire one, cleared to South Lake Tahoe airport, SAHEY four departure as
       filed, climb via SID, expect one seven thousand one zero minutes after
       departure, departure frequency one two zero point niner, squawk zero zero
       three two, altimeter three zero one one, advise you have information Alpha.
       (twice more as "verify clearance readback")
pilot  request SFO5 departure
atc    Admire one, unable, contact Ground one two one point eight.
```

Delivery's own record of the second turn is `intent: other_role` and
`delivery.redirected {to: ground}`. Three things are wrong, and only the first
is the one the pilot noticed.

**1. Asking for a SID is not something Delivery can hear.** The intent list has
no act for "I would like this departure procedure", so the model put it under
`other_role` (whose description names "a runway") and the pilot was sent to a
controller who cannot issue a SID either — with an unread clearance still in
force. v1 never modelled it (`STATE_MACHINE.md` has no SID request), so this is
new ground rather than something lost in the rewrite.

What the order says (JO 7110.65BB Chg 3, read from a mirror of the current
text because faa.gov refused the fetch):

- 4-3-2 c: "Assign a SID (including transition if necessary)", or "the route
  filed by the pilot, when a SID is not established or the pilot has indicated
  that he/she does not wish to use a SID." Note: "If a pilot does not wish to
  use a SID issued in an ATC clearance, or any other SID published for that
  location, he/she is expected to advise ATC." Declining a SID, and naming
  another, are both the pilot's to do.
- 4-3-2, the note under DP vectors: "Assigning a different departure procedure
  without the pilot being able to re-brief may result in the pilot rejecting
  the new procedure." The pilot who asks for one has briefed it.
- 2-1-18: a request is answered "(requested operation) APPROVED", or "UNABLE
  (requested operation)" and, time permitting, "(reason and/or additional
  instructions)", or "STAND BY". "Unable, contact Ground" is none of them.
- 4-2-5: a changed clearance is an amendment and restates the altitude, which
  the existing "amended clearance, ..." reissue already does.

**2. The filed SID was replaced and the clearance still said "as filed".**
SFO5 is published off 01L/R and 28L/R only; SAHEY4 off 10L/R and 19L/R. The
runway in use was a 10/19 one, so `departure()` correctly passed over SFO5 —
and said "SAHEY four departure as filed", which reads as if SAHEY4 were what
was filed. 4-3-3 has the words for this: "Cleared to (destination) airport,
(SID name and number) departure, (transition) transition; then, as filed", and
Note 1, "SIDs are excluded from 'cleared as filed' procedures". The SID is
stated on its own and "then, as filed" defers only the route after it.

**3. Recorded for others, not fixed here.**

- Ground then taxied ACL1 to 01L on request, a runway the SAHEY four is not
  published off. Which runway a departure gets is Ground's and Tower's, and
  neither checks the SID on the strip against it. Ground's finding.
- SAHEY4's transitions (KAYEX, KTINA, NTELL, SUSEY) do not include OAK, so
  "then, as filed" leaves a gap between the end of the SID and the first fix of
  the route. That is D61/D65's selection problem — a SID swapped for the
  filed one should join the route, or the clearance needs 4-3-3's "except
  change route to read" — and it is left for a pass on SID selection.

#### Milestones for D66

- **M-D14 — "then, as filed" under the FAA order.** A clearance that names a
  departure procedure says "(SID) departure, (transition) transition, then as
  filed" at a US field. Other standards keep their wording until somebody
  checks theirs: ICAO's "flight planned route" and Canada's form are not this
  sentence.
- **M-D15 — the pilot may ask for a departure by name.** A new
  `departure_request` act with a `departure` slot (and an optional
  `transition`), also accepted as a slot on `clearance_request`. Nothing the
  model wrote reaches the radio: the slot is resolved against the field's own
  published SIDs, and only a published identifier is ever said. Then, in order:
  - not published here → "unable, that departure is not published here";
  - not published off the runway in use → "unable (SID) departure, departures
    are using runway (runway)";
  - a named transition the SID does not publish → "unable (transition)
    transition";
  - neither vectored nor joining the filed route (by a transition, its last
    fix, or its own name in the route) → "unable (SID) departure, it does not
    join your filed route";
  - the one already issued → the clearance in force, read again;
  - otherwise the pilot's choice is recorded and the clearance is reissued as
    an amendment with it, or issued with it if none is in force. The choice
    holds for later reissues of the same flight until it stops being
    publishable, and "new flight" or a new plan forgets it.
  A refusal leaves the clearance in force exactly as it was, with its readback
  still owed. A refusal riding on a clearance request is said in front of the
  clearance the pilot gets instead, because they asked for a clearance too.
- **M-D16 — "no SID".** 4-3-2 c: a pilot who says they do not want a SID is
  cleared on the filed route with an altitude to maintain (4-3-3 6.1), and
  later reissues keep it. "Unable" naming the departure asks which departure
  they want, or "no SID", rather than which part of the clearance they mean.

### D67 — a departure procedure off a runway the field stopped using

29 November 2026 (#1230, following #1225). The runway in use is the field's,
decided from its flows and its weather, and a new METAR, now read every five
minutes (#1226), can turn the field round after a clearance is issued. The SID
in a clearance serves the runway it was assigned for, and Delivery left the
aircraft holding one off a runway nobody was departing.

**Fixed.** On each report while the pilot is still on the frequency, Delivery
checks whether the procedure the clearance names still serves the runway in
use. When it does not, the clearance is amended (4-2-5) onto the departure for
the new runway, or onto none where nothing serves it. The amendment is built
from what the aircraft already holds, so a pilot who did not call is asked
nothing, and it keeps the code and owes a readback. A pilot asking again after
the change gets the amendment rather than the old clearance read back. The
filed plan is read for it on that report only.

**Not covered.** An aircraft already with Ground is no longer on this
frequency and is not amended. Telling it would be another seat relaying
Delivery's clearance, which no seat does. Its strip still names the old SID.

Tests: `runway_change_test.go`.

#### Milestones for D67

- **M-D17 — the SID follows the runway.** A clearance whose departure
  procedure does not serve the runway in use is amended onto the one for the
  new runway, or onto none, while the pilot is on the frequency, keeping the
  code and owing a readback.

## D66 — Billy Bishop's clearance offered to an aircraft at LaGuardia

**What was wrong.** On 1 December, console-flown JZA536 (filed CYTZ→KLGA)
was on the ground at LaGuardia, tuned to 121.7, which is LaGuardia Ground
and also Billy Bishop's combined Ground and Delivery (CYTZ_GND_DEL). At
22:25:52 its menu was CYTZ_GND_DEL's, with `clearance_ifr` as the call
expected, and it asked Billy Bishop for an IFR clearance to LaGuardia
(#1295). The clearance itself would have been refused: `placed` reads the
aircraft as on the ground somewhere else and says "I do not show you at …".
The menu never asked that question.

**What changed.** The menu asks it. An aircraft this console sees
airborne, or on the ground more than five miles from the field, is not
offered the IFR clearance, the VFR departure or the procedure choice, and
nothing is marked as the call expected. A position that has already issued
a clearance still offers its readback. An unknown position still gets the
clearance, as the gate already allows.

Test: `TestAnAircraftElsewhereIsOfferedNoDepartureFromHere`
(`eligibility_test.go`), which fails with the change taken out.

**Open, not Delivery's.** A position 300 NM from the aircraft was still
asked for its menu, because the channel is one it works and it has worked
the flight before. Whether custody should need the aircraft within that
position's reach on a field's surface channel is a question for
`routing.Directory.Calling` and activation, and is left on #1295.

## D68 — "verify clearance readback" said after the readback

**What was wrong.** In two simulated O'Hare flights on 25 December 2026 Delivery said 11 reminders, 10 of them after the
pilot had read back. All were after minute 72, when the channels were jammed. A reminder is the whole clearance, 22 seconds
of the channel. It waited in line like any other call, and nothing looked again when it was reached.

**What changed** (`reminder.go`). What Departure does since P63, without its marker. A reminder may be said for ten seconds
after it was decided. One reached later is dropped, and Delivery looks again at once: a pilot who has read back hears nothing,
and one who has not is reminded from the first reminder's place in line. One that was dropped does not count toward the two.

**When things happen.** On a free channel nothing changes: a reminder 30 seconds after the pilot heard the clearance, and
another 30 seconds after the first has been said. Where calls wait 60 seconds, the first is decided at 30 seconds and said from
90, as before, if it is still owed. Delivery already waited for one to be said before it decided the next.

**Left as it is.**
- "Read back squawk", the reminder for one element, may still be said late. It is an advisory, and to an aircraft the console
  flies one with a lifetime goes behind everything else in line (`transmission.DutySimulatedAdvisory`). It is two seconds long,
  and was not said once in either flight.
- A readback made within the ten seconds can still be followed by the reminder.

Tests: `reminder_test.go`. Not verified in the simulator.

## D69 — waiting for ever for word of a clearance

**What was wrong.** With no delivery result for a clearance, the readback clock set itself again every 30 seconds and did
nothing else (#1602). It has not been seen here: in the clean O'Hare flight of 26 December 2026 (kord/22) all 501 things
Delivery said had a result, the slowest after nine seconds.

**What changed** (`result_missing.go`). What Departure does since P63. After 90 seconds without a result a marker goes in line:
a reminder already out of date, which is never said. Word that it was dropped means the line has got past the clearance. If
there is still no result one window and the length of the clearance later, the clearance is said again as "verify clearance
readback", with its elements, from the marker's place in line. With no word of the marker for ten minutes it is said again
without it.

**Why it is safe.**
- The clearance counts as heard only when one of them has played. A late "not played" for the first does not withdraw it while
  the second is on its way.
- Two at most, four minutes apart where nothing is heard of them either, then it is left, neither heard nor withdrawn.
- Nothing is said about a void clearance or to an aircraft in the air. One off the channel is told when it is back.
- A pilot who had heard it hears the same clearance again.

**Left as it is.** "Contact Ground" with no result is not said again.

Tests: `result_missing_test.go`. Not verified in the simulator.

## D80 — "climb via SID" on a SID that names no altitude

**What was wrong** (#1700). Delivery said "climb via SID" for every FAA departure procedure with no radar vector, also for one
that publishes no altitude at all. In the simulated Denver flight of 28 December 2026 (kden/3) 53 of 98 departures were cleared
that way, on PIKES3, PLAIN2, ROCKI7 and YELLO5. They had nothing to climb to, and flew level between 6,900 and 9,100 ft.

**The rule.** "When a SID does not contain published crossing restrictions ... instruct aircraft to MAINTAIN (altitude)"
(FAA JO 7110.65 4-3-2 e.5).

**What changed** (`clear.go`, `namesNoAltitude`). Such a SID is cleared "climb and maintain" with the level this facility may
assign, and the rest to expect, as one with a vector segment is. The level is on the strip, so Departure works from it and
P69's climb at check-in is not needed. The level must be read back.

- The altitude a first climb ends at (VA, CA) is not a restriction and does not count.
- Where the dataset has no legs for the procedure off that runway, nobody can say, and it stays "climb via SID". P69 does not
  climb that one either.
- Canada and ICAO are as they were: a Canadian SID carries its climb on the chart, and ICAO's climb-via names a level.

**Left as it is.** A top altitude printed only on the chart is not in the dataset, so the level can differ from it. And one with
crossing restrictions but no top altitude should be "climb via SID except maintain (altitude)" (e.4 b), which is not said.

Tests: `climb_via_without_altitudes_test.go`. Not verified in the simulator.
