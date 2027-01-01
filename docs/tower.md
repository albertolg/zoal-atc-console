# Hardening Tower

What is wrong with the Tower controller, what the evidence for it is, and what
was done about it.

The rule this document works under is in `CLAUDE.md`: a finding whose fix lives
outside `internal/atc/tower` stops and asks.

## T1 — "roger", and the pilot went and found Ground themselves

**Inside tower. Found flying it, 2026-09-18.** Landed at Toronto, reported clear
of the runway, and was answered with one word.

```
16:07:07 TOWER  AC21, runway three three left, wind zero one zero at one one, cleared to land.
16:07:54 PILOT  Clear to land runway 33L, AC21.
16:09:18        tower.runway_released          (no transmission, no handoff)
16:10:02 PILOT  Tower runway exit AC21.
16:10:02 TOWER  AC21, roger.
16:10:46        transcript assigned to CYYZ_GND   <- the pilot found Ground on their own
```

Two defects, and the second only bites because of the first.

### The release is silent, and it took the handoff with it

Giving a runway back is not a transmission — deliberately, because an aircraft
that has landed and switched to Ground must not leave the pavement held. So
`observe` watched the rollout, saw the aeroplane clear of the runway, and gave
the pavement back. But the aircraft was on 119.300 at the time, and this field's
Tower is 118.350:

```
16:08:50 world_changed | flight freq 119300000 | station CYYZ_TWR 118350000
```

So `released` took its silent branch — `!input.OnFrequency()` — and the handoff
to Ground that goes with a release never happened. Fine on its own: you cannot
talk to somebody who is not listening.

What is not fine is that the release **consumed the state the handoff needed**.
`HoldsPavement` was cleared, and `vacated` opened with:

```go
if state.HoldsPavement == "" {
	return rec.speak(input, contract.CategoryAdvisory, rogerWords(callsign))
}
```

So when the pilot came back on frequency and said the one thing that should have
produced a handoff, the controller had already forgotten it owed one.

**Fixed.** The pavement and the pilot are two different questions. The runway is
given back where this position still holds it, and the handoff happens because
the pilot said they are clear of the runway — which is the fact that makes them
Ground's. `workedThisArrival` is the guard: this position either still holds the
pavement or has a landing clearance standing, so a stranger reporting clear on a
frequency Tower never cleared them on is still just acknowledged.

### A field with three Ground positions got nothing at all

Toronto publishes three:

```
ground  Ground South   121.900
ground  Ground North   121.650
ground  Ground Center  119.100
```

`channelFor` returns nothing when a field publishes more than one position for a
role, and both handoff paths then fell back to silence. So even with the first
defect fixed, every arrival at a large airport would have been answered "roger"
— the rule that protects pilots at ambiguous fields was making the busiest
fields worse than the simple ones.

Naming the wrong Ground is worse than naming none. Saying nothing at all is
worse than both: a pilot told "contact Ground" looks the number up on the chart
or the ATIS, and a pilot told "roger" does not know they have been released.

First fixed as "the name alone where the field publishes several", which was
still wrong and the next flight said so: Approach handed the aircraft to Tower
with no frequency, the pilot picked one of Toronto's two, and picked the one
nothing was listening on.

**Fixed properly.** The frequency is the one **this console will answer on**.
`routing.Directory.Resolve` takes the first position published for a role, so
the console staffs exactly one frequency per role per field and every other one
the field publishes is silence. Naming none was never the safe answer it looked
like — it was asking the pilot to guess between a frequency that works and one
that does not.

The same rule now holds in Tower, Approach and Center, and it is checked against
the real dataset rather than argued:

```
=== CYYZ ===
  tower     published=2  routing answers 118350000  handoff says 118350000  agree=true
  ground    published=3  routing answers 121900000  handoff says 121900000  agree=true
  approach  published=1  routing answers 132800000  handoff says 132800000  agree=true
```

Approach also took the *last* matching position where routing takes the first,
so the two could have disagreed even about which one.

Both regression tests were checked against the old behaviour rather than
assumed.

## T2 — a crossing handoff became the runway this position departs them from

**Inside tower. Found flying it at CYYZ, 2026-09-23. Fixed.**

`ExpectedRunway` is the runway this position will launch an aircraft from. It
is what resolves a transmission that names no runway — "ready for departure" —
and what the pilot is told when they ask which runway they are expecting.

`groundHandoff` recorded it from the coordination's runway, one line before it
read the coordination's purpose:

```go
if !samePavement(state.ExpectedRunway, on.spoken) {
    rec.add(eventExpectedRunway, expectedRunway{Runway: on.spoken})
}
// Why the aircraft is coming, which decides everything this position does
// with it afterwards. A departure stays; a crossing is put over the
// pavement and given back.
if purpose, destination := coordinatedPurpose(event); purpose == handoffForCrossing {
```

A crossing handoff's runway is **a runway in the way of somewhere else**. Ground
offered a crossing of 15L with `destination: 05`, and this position wrote down
that it expected to depart the aircraft from 15L — the runway it was about to
put the aeroplane over and hand straight back.

What it cost, on one field, across three positions:

- the pilot who later called for departure was worked on the runway they had
  just been crossed over;
- Departure took `departureRunway` from the handoff that followed and had 15L
  for an aircraft that departed 05;
- so P8's unasked turn read the 15 runway transition of the SID, and P13's
  evidence was filed against the wrong rows until the pilot said so.

The destination was in the payload the whole time. The fix is to read the
purpose first and let a departure handoff be the only one that names a
departure runway.

**Nothing needs it during a crossing.** `saidRunway` already prefers
`Crossing.Runway`, which is the end Ground asked about and is expecting back,
and `Crossing.Destination` carries where the taxi was going. A crossing that
arrives while a departure runway is already recorded leaves it alone, which is
the same rule from the other direction: a crossing never names one, so it never
overwrites one either.

It also does not *clear* a stale value, and that is deliberate. An aircraft
crossing on its way to a runway this position has already been told about is
still expecting that runway, and a crossing is not evidence against it.

**Why it survived to be found.** Ground never sent the departure handoff for 05
that would have corrected it: G40 stranded the aircraft at the threshold, the
pilot called this position directly, and this position answered from the value
the crossing had left. Two findings deep, and the ordering here is the one that
put a wrong runway in three places.

## T3 — a runway being crossed was cleared for takeoff

**Inside tower. Found by replaying the CYYZ flight. Fixed.**

```
TOWER  AC21, cross runway one five left.
PILOT  Hold short of runway 15L traffic on the runway AC21.
TOWER  AC21, runway one five left, wind zero eight zero at one two gusting
       one niner, cleared for takeoff.
```

The aircraft was departing 05. The judge read a runway and a hold short as a
departure request, and `departure()` never asked whether that runway was the
one the aircraft was only here to cross. Model judgement extracts meaning; it
must not be able to turn a crossing into a takeoff.

The pavement now decides. A departure request naming the pavement of a standing
crossing is the crossing: before it is issued it goes through `cross()`, and
after, the clearance the pilot already holds is repeated. It is keyed on the
pavement rather than on a crossing merely existing, so "ready for departure 05"
after crossing 15L is untouched.

## T4 — a crossing read back was answered "stand by", then "unable"

**Inside tower. Flown at CYYZ, 2026-09-24. Fixed.**

```
20:57:54 TOWER  AC21, cross runway one five left.
20:58:36 PILOT  Toronto Tower AC21 requests crossing runway 15L.
20:58:36 TOWER  AC21, stand by.
20:58:45 PILOT  Cross runway 15L, AC21.
20:58:45 TOWER  AC21, stand by.
   ...
21:22:56 TOWER  AC21, cross runway one five right.
21:23:39 PILOT  Cross Runway 15R AC21.
21:23:39 TOWER  AC21, stand by.
21:24:19 TOWER  AC21, unable, Tower has no information on that.
```

The only readback Tower knew was a takeoff or landing clearance, and its judge
had no intent for asking to cross. Both readbacks and the repeated request were
judged `off_procedure` and went to the answer pass, which stands the pilot by
and then finds nothing on the sheet about a runway crossing.

A crossing is a clearance onto this position's pavement and is now read back
like one. Until it has been, a turn the judge calls `readback` or
`off_procedure` is checked against the crossing's own words first: correct is
silence, wrong is the crossing again, and a check that could not decide is
"say again". The judge gains `crossing_request`, and a crossing readback among
its examples; asking again once the crossing has gone out is answered with the
crossing, not a stand-by.

## T5 — a crossing of 15R was watched on 15L

**Inside tower for the watch; the shared key is open. Found replaying CYYZ,
2026-09-24. Fixed here.**

The pilot crossed 15R four metres from its centreline and Tower answered
`tower_crossing_not_started` throughout, so it never gave the aircraft back to
Ground. `contract.PavementName` keeps a pair of ends as digits only, so both
Toronto parallels, 15L/33R and 15R/33L, are the pavement "15/33"; resolving that
to a runway found the first match, 15L. The crossing is now watched on the end
this position cleared ("15R"), which names one runway.

**The key itself is now fixed, in `atc/contract`.** It was the runway
authority's too: a hold on 15L and a hold on 15R were one hold, so a crossing of
one blocked the other and a takeoff from one blocked a landing on the other.
`NormalizeRunway` now keeps each end's letter in a paired name, so the
parallels are "15L/33R" and "15R/33L" — two pavements, two holds. Watching the
crossing by the cleared end stays, because it is the right question either way.

## T6 — ready for 33L after crossing 33R was told to cross 33R, four times

**Inside tower. Flown at CYYZ, 2026-09-25. Fixed.**

```
13:27:05 TOWER  AC21, cross runway three three right.
13:28:34 TOWER  AC21, contact Ground one two one point niner.
13:29:16 PILOT  Toronto Tower AC21 hold short of runway 33L, ready for departure.
13:29:16 TOWER  AC21, cross runway three three right.
13:30:30 PILOT  Toronto tower AC21 holds shorter runway 33L, ready for departure.
13:30:30 TOWER  AC21, cross runway three three right.
   ... again at 13:30:58 and 13:37:30; the pilot never got their runway.
```

Two things together. The crossing was released and the aircraft handed back to
Ground, but `state.Crossing` was kept. And T3's guard — a departure request for
the runway being crossed is answered with the crossing — compared pavement
keys, which for Toronto's parallels are both "15/33" (see T5). So a request for
33L matched the finished crossing of 33R.

A crossing is now over when its runway is given back as crossed, and the guard
compares the physical runway ("15L/33R" against "15R/33L") rather than the
pavement key.

## T7 — an arrival checking in on the ILS was told "go ahead"

Flying into CYUL, "Montreal Tower, AC21, ILS 06L with you" at three thousand
feet on the localizer was judged an opening call and answered "Tower, go ahead".
The pilot had to call again on short final to be cleared to land.

An aircraft that is airborne when it calls this position is an arrival, and an
opening call from one goes to the landing clearance — the same decision an
inbound report gets, including every refusal when the runway is not available.
On the ground an opening call is still "go ahead". The judge prompt also names
an arrival checking in on the approach as an inbound report.

## T8 — cleared across 32, and never handed back to Ground

Out of Ottawa, "cross runway three two" was never followed by "contact Ground":
the crossing ended, the runway was given back, and nothing was said. Tower hands
an aircraft back only while it has not handed it anywhere, and `HandedTo` still
held the previous flight's arrival going to Ground at Montreal — Tower, like
Departure, Approach, Center and Oceanic, never forgot a flight when the pilot
pressed "new flight", because only Delivery and Ground acted on the session
ending. The same field would silence the second of two crossings in one flight,
since only a takeoff or landing clearance ever cleared it.

Every role now wipes its state when a session ends, as Ground did after G39, and
a crossing clearance means this position is working the aircraft again.

## T9 — cleared for takeoff with an aircraft on a one-mile final

At Ottawa, "Ottawa Tower AC21 hold short of runway 14 ready for departure" was
answered "runway one four, wind one eight zero at three, cleared for takeoff".
PD2238, a DH8D, was 1.1 miles from the threshold of 14 at that moment: on the
centreline to within a few metres, tracking 126 against the runway's 126,
descending through 700 feet at 142 knots, and it landed about forty seconds
later. The console saw it the whole time.

The two questions a runway clearance asked were what is on the pavement and
whether the authority has already given it away. An arrival Tower has not
cleared answers neither: it is not on the runway yet, and nobody here reserved
it. FAA JO 7110.65 3-9-6 separates a departure from an arrival by the arrival
not crossing the landing threshold until the departure is airborne and past the
end, so an aircraft on short final has the runway already.

A takeoff clearance and a runway crossing are now refused while an airborne
aircraft is inside three miles of either threshold, within 450 metres of the
extended centreline and tracking within thirty degrees of the landing direction
— "hold short of runway one four, traffic one mile final". Three miles is about
the time a departure needs to line up, roll and lift off at the approach speeds
this traffic flies. An aircraft climbing away from the runway, or crossing the
approach, is not on final.

## T10 — a departure calling back was cleared to land

Out of Ottawa, Tower cleared AC21 for takeoff on 14 and handed it to Departure
on 128.175. The pilot swapped to the tower's second channel, 118.8, instead,
and called "Ottawa departure, AC21 with you" climbing through a thousand feet.
T7 reads an airborne check-in on this frequency as an arrival, so the aircraft
that had just left 14 was cleared to land on it, sent around ten seconds later
for traffic on the runway, and then told to continue.

An airborne aircraft this position handed to Departure is a departure on the
wrong frequency. Whatever it calls with, it hears the handoff again — "contact
Departure one two eight point one seven five" — and nothing is cleared. The
repeat is Departure's only: an aircraft handed back to Ground after a crossing
comes back to ask for its departure, and that is still answered as one.
## T11 — no line up and wait

Tower had two answers to a departure that was ready: cleared for takeoff, or
hold short. A departure behind another one that had the runway — cleared and not
yet rolling, or on its roll — was held at the line and had to call again, which
is not how a busy tower runs a runway.

Line up and wait (FAA JO 7110.65 3-9-4) is now the third answer. A departure
whose runway is held by a preceding departure, or has an aircraft rolling along
it, hears "runway one four, line up and wait" — an instruction read back like a
clearance, which reserves nothing. While it waits, this position watches the
runway, and the moment nothing is on it, nothing is on final to it and the
authority lets this aircraft have it, the takeoff clearance goes out unasked.

It is never used in front of an arrival: traffic on final is still "hold short,
traffic one mile final", and something stopped on the runway is still "hold
short, traffic on the runway". Lining up behind an arrival that has just
landed is T12; informing a lined-up aircraft of traffic landing behind it is
still left for the next pass.

## T12 — held short for an arrival, then never called back

At Ottawa: "hold short of runway three two, traffic two mile final". The DH8D
landed and turned off, and nothing more was said until the pilot asked again
four minutes later, when the answer was an immediate takeoff clearance. Line up
and wait (T11) only answered a pilot who asked while a departure was ahead of
them; nobody worked the departure that was told to wait.

A departure this position holds short — traffic on final, something on the
runway, the runway given to somebody else — is now owed a departure and worked
on every position report while it waits at the line on this frequency: still
traffic on final, it waits; the arrival on the runway rolling out, "runway three
two, line up and wait" (FAA JO 7110.65 3-9-4); the runway free and the
authority giving it to this aircraft, "cleared for takeoff". An aircraft that
taxies away from the line is not cleared, and the debt goes with any clearance,
handoff or new session.

## T13 — a heavy cleared off right behind a heavy

Found by the four-aircraft convoy replay out of Ottawa (5 October), the first
time this console sequenced several controllable departures on one runway. Line
up and wait worked: AC22 was told "runway two five, line up and wait" while AC21
departed and cleared for takeoff once AC21 was airborne. What did not exist is
any wake turbulence interval. AC23 was cleared for takeoff about thirty seconds
after AC24 lifted off — both A330s, both wake category Heavy, and AC24 perhaps a
mile and a half ahead.

What applies. The two-minute departure interval behind a heavy (FAA JO 7110.65
3-9-6; ICAO PANS-ATM 5.8.3 in Canada) is for a lighter aircraft behind it. A
heavy behind a heavy is governed by the radar wake minimum instead — four miles
directly behind (5-5-4) — which thirty seconds does not give either.

The categories come from ICAO Doc 8643 (chosen over the filed plan's item 9,
which only participants that filed through SimBrief carry): `internal/aircraft`
embeds each designator's category with the publication's source, fetch date and
checksum, regenerated by `scripts/fetch-doc8643.sh`, and reaches Tower through
`contract.WakeCategories`. The aircraft's own type now travels on
`contract.AircraftState`, where the flight projection had been dropping it.

Before any takeoff clearance — the pilot's call, an aircraft lined up and
waiting, a held departure worked as the runway clears — Tower looks for an
airborne aircraft ahead on the runway's departure path (within two miles of the
extended centreline, ten miles out). Behind a heavy a heavy needs four miles, a
medium five and a light six; behind a super, six, seven and eight. Inside it
the departure is lined up and waits, and is cleared once the leader has the
distance. Behind a medium or a light only runway separation applies. A leader
whose type ICAO does not publish imposes nothing; a follower whose type is not
published is taken as medium.

## T14 — a departure climbing out was cleared to land

Found by the convoy rerun with T13 in place. AC23 was lined up and waiting
behind AC24's wake and — being a replayed copy that cannot obey — took off
without its takeoff clearance. Climbing through 642 feet it said "128.175 AC23",
the model read a call, and Tower answered "AC23, runway two five, wind two six
zero at one one, cleared to land", taking the runway for an arrival as it did.

Two rules were missing. Tower read anything airborne on its frequency as an
arrival (T7's fix), which is right for an aircraft it has never worked and
wrong for one it is departing. And an aircraft lined up and waiting was watched
for the runway to clear and nothing else, so one already in the air was told
"cleared for takeoff" by the next look at it.

An aircraft this position has as a departure — held short, lined up, cleared
off or holding the runway to leave — is now handed to Departure once it is
airborne (FAA JO 7110.65 3-9-9), from a call or from the next look at it,
whichever comes first. The runway goes back if it held one. The pilot hears
"contact Departure", never a landing clearance.

This is the replay's doing more than a pilot's: a live departure that leaves
without a takeoff clearance is a pilot deviation, and Tower does not yet say so.

## T15 — a heavy cleared off behind a medium with nothing between them

Flown live at CYOW on 22 October. AC21, an A339, was cleared for takeoff on 32
behind an E195 that had just departed the same runway. T13's wake intervals
apply only behind a heavy or a super, and behind a medium Tower gave nothing
but runway separation. Departure's first call after radar contact was the E195
at one o'clock, one mile, 2,200 feet, and its second a traffic alert.

Successive departures off one runway are separated by radar once airborne: one
mile where the leader's course diverges by fifteen degrees or more immediately
after takeoff, otherwise the terminal minimum of three miles (FAA JO 7110.65
5-8-3, 5-5-4). Tower now applies that before every takeoff clearance, alongside
the wake minimum and taking the larger, through the same check T13 built, so
the pilot's call, the line-up release and a held departure all wait the same
way: lined up, cleared once the leader has the distance. It applies behind any
type, published or not. A leader counts while it is on the departure path,
pointing within 45 degrees of the runway and below 5,000 feet above the
aircraft waiting. A crossing aircraft or one well above is the radar
controller's to separate, not a reason to hold a departure.

Tower does not assign a diverging heading to use the one-mile minimum. A
departure heading is a facility procedure this console holds nothing about, so
it waits for three miles rather than inventing one.

## T16 — the arrival told to contact the departure controller it left two hours before

Flown live CYOW to CYYZ on 22 October. On final for 05 at Toronto, cleared for
the ILS, the pilot called Toronto Tower and was told "contact Departure one two
eight point one seven five". That was Ottawa Tower's handoff off 32 two hours
earlier. A flight keeps one ID for its whole journey, so the tower it left and
the tower it lands at share one record. The record still said "handed to
Departure", and the rule that sends a departure still calling Tower back to
Departure (T10) fired at the wrong airport.

Tower's record now says which airport it is about. The first input from a field
records it, and an input from another field's tower clears everything else
first, the way "new flight" does. A record written before this change has no
field, is stamped with the next one it hears from, and is not cleared.

Only on the frequency. Every role keeps hearing position reports for a flight it
has worked, filed under whichever airport is nearest, and a reset on those wiped
Tower's record each time the aircraft passed a field. An input clears the record
only when the aircraft is on this position's frequency at the other field.

Not this role, and recorded for theirs: no role's record says which airport it
belongs to. Ground at CYYZ still held Ottawa's taxi to 32 and "handed to
Tower" when this aircraft landed.

## T17 — a takeoff readback answered with a crossing already finished

Flown live at CYYZ on 22 October. The aircraft was crossed over 33R, reported
"crossed, runway 33R", and was sent back to Ground. It taxied to 33L, was
cleared for takeoff, and its readback "cleared for takeoff, runway 33L" was
answered "negative, cross runway three three right".

A crossing was taken off the record only when Tower saw the aircraft clear the
pavement (T6). This one ended with the pilot's report and the hand-back
instead, so it stayed on record, issued and never read back. A readback is
checked against an open crossing before anything else, so the takeoff
readback was compared with the crossing.

Handing the aircraft on, to Ground or anyone, now ends the crossing, and so
does issuing a takeoff or landing clearance, which is what the aircraft is
doing on the runway from then on.

## T18 — handed to a departure frequency the clearance had not named

The other half of Delivery's D65: Montreal Tower sent AC21 to 124.65 after its
clearance had said 120.425, because Tower chose among the field's two
departure positions by where the aircraft was. A pilot cleared with a
departure frequency has it written down and set on the second radio. Tower now
reads the strip and hands a departure to the frequency it was cleared with,
while that is still one of this field's departure positions; a strip from
another field, or a frequency nobody here publishes a departure position on,
falls back to the channel it always chose.

## T18 — a departure handed to a frequency its clearance never named

Out of Montreal on 25 October, AC21 was cleared with departure frequency
120.425 and Tower, with the aircraft off the end of 06L, said "contact
Departure one two four point six five": Tower asked which of Montreal's two
departure positions works an aircraft where it is, and got a different answer
from the one Delivery got at the gate. The pilot has the cleared frequency
written down and set on the second radio. Tower now hands a departure to the
frequency on its strip, while that frequency is one of this field's departure
positions, and asks the sector question only when the strip names none. Delivery
now clears with the runway's published departure frequency (D65), so the
strip's is the right one as well as the one the pilot has.

## T19 — "hold short, traffic on the runway", then "line up and wait"

Flown live out of CYUL on 25 October. AC21 called ready at the 24L hold line
behind PD2466, a DH8D that had just started its takeoff: 2 knots on 222°, the
direction of 24L, when the pilot keyed up, and 29 knots three seconds later.
Tower answered the call with "hold short of runway two four left, traffic on the
runway" — the DH8D was on the runway and below the 40 knots that counts as
rolling — and its next look at the world, four milliseconds later, found it
rolling and said "line up and wait". A departure starting its takeoff from this
end of the runway (within 600 m of the threshold, moving down it within 30° of
its direction) is now one to line up behind, as a rolling one already was.
Traffic moving toward this end is still traffic on the runway.

## T20 — no initial heading for diverging departures

The same flight: AC21 took off 1.2 minutes behind the DH8D off the same runway,
three miles behind it on a common course, which is the interval Tower already
held for (5-8-3, 5-5-4). Neither aircraft had a procedure to fly, so both flew
the runway heading, the faster aircraft closed on the turboprop, and Departure's
first look found it a mile behind at the same altitude. Three miles at takeoff
is not three miles a minute later behind a slower aircraft.

FAA JO 7110.65 5-8-3 separates successive departures off one runway by course:
one mile where the courses diverge by 15° or more immediately after takeoff,
given as an initial heading with the takeoff clearance (5-8-2). NAV CANADA's
radar departure rule (ATC MANOPS 541.2, as quoted by the TSB) asks for radar
identification within a mile of the runway end and radar separation from there,
and a diverging course is how a tower provides it.

Tower now gives a departure with no procedure to fly, and an airborne departure
ahead of it on a common course (within 15° of the runway heading), a heading 20°
off the runway heading toward the first fix on its cleared route — further, in
5° steps, if that is not 15° off the leader's course: "runway two four left,
wind ..., turn right heading two six five, cleared for takeoff." The interval it
holds for is then measured against that heading, so the minimum is one mile
rather than three; wake turbulence minima still apply as before. A departure
cleared on a published procedure is not turned off it, because that would amend
a clearance Tower did not issue, and waits for the three miles instead. With no
first fix to turn toward, or one straight ahead, no side is the right one and
the interval decides as before.

## T21 — the heading is the runway's published fan, and magnetic

T20 as first built turned the aircraft twenty degrees off the runway's heading
measured from the runway's own coordinates — a true course, said as a heading.
At Montreal, about fourteen degrees west, that is a turn fourteen degrees wrong.
Every heading is now magnetic, converted with the field's published variation,
and a field whose variation is not known gets no heading and waits for the
interval instead.

Which heading is the field's own where the field publishes one. A tower's
initial headings come from its letter of agreement with the radar facility, and
no file carries one; but the departure procedures published for the same runway
are written from the same agreement, and their opening legs — the first
published heading or course that is not the runway's, or the course to the
first fix where the procedure turns straight to one — are the directions
departures off that runway fan out in. Tower now chooses from that fan: the
published heading that diverges by 15° from the leader and lies nearest the
first fix on the cleared route, said exactly as published. Only a runway with no
departure procedure at all falls back to twenty degrees toward the first fix.

## T22 — a jet behind a slower aircraft on the same course waits longer

Three miles at takeoff is not three miles two minutes later behind a slower
aircraft. 5-8-3 tells the controller to consider known aircraft performance,
and a tower does it by holding a jet for longer: the follower's published engine
class (the FAA Aircraft Characteristics Database) says it is a jet, it is taken
to climb at the 250 knots 14 CFR 91.117 limits it to below 10,000 feet, and the
radar minimum on a common course grows by what that closes on the leader's
observed groundspeed in two minutes — two and a third miles behind a turboprop
at 180 knots. A turboprop or a piston behind something slower is not modelled:
their climb speeds overlap too much to reason about from a class. Departure
catches what this misses (P33).

## T23 — the landing clearance said four times

Into Miami, 25 October: "Air Canada twenty-one, runway zero niner, wind zero
four zero at one one gusting two three, cleared to land", read back as "CLNC,
runway 09, Air Canada 21" — whisper's rendering of "cleared to land". The judge
called it an opening call, and Tower answered an opening call from an aircraft
holding a landing clearance by saying the clearance again; three times, and
then a readback reminder. An airborne arrival saying the runway back, or no
runway, while its landing clearance waits for a readback is reading it back, and
now goes to the readback check rather than being answered as a new call. A
takeoff clearance is left alone: "confirm cleared for takeoff?" is a question,
and an airborne departure's call is its handoff.

## T24 — no handoff to Ground after landing

Same landing: AC21 rolled out, turned off and stopped 73 metres from the 09
centreline. Tower counts an arrival clear at 150 metres, so it watched an
aircraft "still on the runway" for a minute and a half; the pilot asked
"requests frequency change to Miami Ground", which Tower had no act for and
stood by, and then went to Ground on their own. An arrival stopped off the
pavement — beyond the 50 metres that is on the runway, below three knots — has
turned off and is waiting to be told where to go, and is now handed to Ground
like one 150 metres away. A `frequency_change_request` from a landed arrival
this position worked is answered with Ground as well.

## T25 — an arrival on final told to line up and wait

Into Ottawa, 26 October: Approach handed AC21 to Tower on the RNAV 25 at 1,350
feet and 125 knots, and the pilot called "Ottawa Tower, Air Canada 21, ANF for
runway 25" — whisper's rendering of "on final". The judge read a runway and an
opening as a departure request at 0.95, and Tower answered "runway two five,
line up and wait"; seconds later it saw the aircraft airborne, took that for a
departure that had rolled, and sent it to Departure on 128.175. An airborne
aircraft is never asking for a takeoff, so a departure request from one with a
reported position off the ground now goes where an airborne check-in already
went: the arrival, which still sends this position's own departure on.

Approach's handoff also reached Tower as station `KRDU_TWR_2` rather than
`CYOW_TWR`. Approach named no station on its handoff, as Departure, Center and
Oceanic do, and activation placed a coordination by where the aircraft was — the
nearest airport was CPK7, which publishes no Tower, and the airspace lookup over
the aircraft answered a Raleigh tower position — so Tower never held the arrival
it was handed. Approach now names the position it sent the pilot to, and
activation delivers a handoff to the position it names when the handing
controller's field or the aircraft's publishes it.

## T26 — "hold short, traffic on the runway", then "cleared for takeoff"

Out of Ottawa, 26 October 17:00Z: AC21 called ready at the 25 hold line while
AC889, an A330 that had landed on 25, was turning off at 7 knots about two
kilometres down the runway. Tower answered "hold short of runway two five,
traffic on the runway". The call had spent 16 seconds with the model, so the
world change behind it had already seen the A330 leave the pavement, and
"runway two five, cleared for takeoff" went out four milliseconds later. Line up
and wait is what a departure is given "when takeoff clearances cannot be issued
because of traffic", and traffic information may be omitted for "another
aircraft which has landed on or is taking off the runway" (FAA JO 7110.65
3-9-4). Traffic on the ground more than 600 metres down the runway from this
end, moving and not coming back toward it, is now traffic to line up behind, as
a departure starting its roll already was (T19). The takeoff clearance follows
when the runway is free. Traffic that is stopped, or coming back toward this end,
is still traffic on the runway.

## T27 — cleared for the wrong runway, and Ground asked for twice

Into Cincinnati, 26 October 17:57Z. Approach cleared AC21 for the ILS 18L and
handed it over with the runway on the handoff. Tower handled only Ground's
handoff, so Approach's was recorded and nothing more. "Cincinnati Tower, Air
Canada 21, with you on final" was cleared to land on runway two seven, the
field's runway in use, and the pilot had to say 18L to get the right
clearance. Approach's handoff now sets the runway the arrival is expected on,
and an arrival that names none lands on that one.

After landing, Tower decided "contact Ground one two one point seven" at
18:00:24. Thirty seconds later the pilot asked for Ground and was told "stand
by". A frequency-change request from an aircraft already sent to Ground is now
answered with the handoff again.

Recorded and left: neither the handoff nor the "stand by" after it reached the
aircraft. The last delivery from that console was at 18:00:23. Both
transmissions were still waiting when a new console started at 18:02:28, by
which time the pilot had retuned. The old console's log went with its
container, so why its transmission worker stopped is not known. The worker is
outside this role.

## T28 — "continue, traffic on the runway", and the landing clearance never came

Into Toronto, 27 October 01:33Z. AC21 checked in on a four-mile final for 33L,
and Tower answered "runway three three left, continue, traffic on the runway".
The traffic turned off. Nothing here was waiting for that: Tower kept no record
that it owed an arrival a clearance, so every look after the call said "holds
no runway for this aircraft", and AC21 was never cleared to land. The pilot's
acknowledgement, "runway 33L, continue approach, traffic on runway", was judged
a remark and stood by.

"Continue" is a promise that the landing clearance is coming (FAA JO 7110.65
3-10-5).

What changed:
- **Tower remembers it.** An arrival told to continue is now recorded as owed
  its clearance, the way a departure held short is owed its takeoff.
- **The clearance comes when the runway does.** It is issued the moment the
  runway is free and the runway authority gives it.
- **Short final with the runway occupied is a go-around.** If the aircraft
  reaches short final with the runway still occupied, it is sent around.
- **The acknowledgement is not a call.** The pilot acknowledging the continue
  is answered with silence.

## T29 — the takeoff readback answered "go ahead"

Replay of KCVG–CYYZ, 27 October 00:44Z. "Runway two seven, cleared for takeoff"
came back as "Air 4T, runway 27, Air Canada 21": whisper's "cleared for
takeoff". The judge called it an opening call, and Tower answered "Tower, go
ahead", as if the pilot holding a takeoff clearance had only just called. The
same thing happened live. T23 fixed this for a landing clearance and left the
takeoff alone, because an airborne departure's call is its handoff. On the
ground the reasoning does not apply. An aircraft on the ground holding a
takeoff or line-up clearance not yet read back, calling Tower with that runway
or none, is reading it back, and the readback check decides whether it was a
good one.

## Not this role

- The aircraft was on 119.300 throughout, which is not a published CYYZ
  frequency at all — not a tower, ground, delivery, departure, approach or ATIS
  channel of that field. Why a pilot ends up there, and whether anything should
  notice, is a question about the frequency the plugin reports and about
  `internal/routing`, not about Tower. Recorded here so the next pass has it.


## T30 — Chicago, 27 October: a go-around answered "roger"

A pilot going around was answered "roger" and nothing else: no instruction, and
no word about who to talk to next, while Approach still believed the aircraft
was Tower's. Now an airborne go-around is told what to fly and handed back —
"roger, fly the published missed approach, contact Approach (frequency)" for an
arrival Approach cleared for an instrument approach, whose clearance already
authorises it (FAA JO 7110.65 4-8-9), and "fly runway heading" for one on a
visual approach, which has none. The handoff tells Approach the arrival did not
land, and Approach sequences it again (A28). A field with no Approach keeps the
aircraft here.

## T31 — Haneda, 28 October: lined up and waiting behind a stream that never closed

AC21, an A319, was told to line up and wait on 34R at 23:26:52 and was still
waiting three and a half minutes later. Every look ended
`tower_line_up_wake_turbulence`. Nothing was on the runway or on final. The
simulator's departures off 05 turn onto the 34R departure path and cross it
level at 1,900 feet and 160 knots, about a minute and a half apart. JL45, JL91
and NH641 were each three to five miles ahead in turn, and each was
accelerating to 250 knots and climbing by seven miles.

The minimum was three miles for successive departures plus the overtake 5-8-3
asks a tower to allow for, worked out as a jet climbing at 250 knots against
the leader's observed 160 for two minutes: three more miles, six in all. The
gaps in that stream are never six miles. The overtake was written for a DH8D
ahead of a jet out of Montreal. That is a difference between two types'
performance, and a jet flying slowly for a moment is not one. Now a jet ahead
is taken to climb at a jet's speed, so a jet behind it gets the three miles.
A turboprop, a piston or an unpublished type ahead is still taken at its
observed speed. Against the recording, AC21 would have been cleared at about
23:27:30, with NH641 3.1 miles ahead.

## T32 — Incheon, 30 October: crossed 33L and sent back to Ground at 33R

AC21 was taxied to 33R, which meant crossing 33L, and was handed to Tower at
the 33L hold line. Tower said "cross runway three three left". Once the
aircraft was across, Tower said "contact Ground one two one point seven". The
aircraft was then at the 33R hold line, a few hundred metres on, at its
departure runway. Ground had nothing left to do and said "contact Tower one one
eight point two". That was two frequency changes for nothing, and confused
exchanges on both frequencies in between.

When the crossing is between parallels and the departure runway is the next
one, a tower clears the aircraft across and stops it at the departure runway:
"cross runway three three left, hold short of runway three three right" (FAA JO
7110.65 3-7-2). It keeps the aircraft, because the next thing it does is
depart.

Fixed:

- **The clearance.** Where Ground lent the aircraft to cross a runway on its
  way to another, and that other runway is parallel (within 30°) with its
  departure threshold within 800 m of the aircraft at the crossing, the
  crossing clearance names it as the hold short. It is measured to the
  threshold, where the takeoff roll starts, and not to the nearest pavement:
  crossing 33L at midfield puts 33R 400 m away and its departure end 2 km
  down a taxiway, and that taxi is Ground's. At Incheon the crossing was 540 m
  from 33R's threshold.
- **After the crossing.** Once the aircraft is across, the crossed runway is
  given back, the aircraft stays here, expected for the departure runway, and
  nothing is said.
- **Ground.** Tower sends `tower.taxi_complete`. Ground records the aircraft
  as transferred for departure, drops the loan and says nothing.

Not changed:

- **Distant parallels, and a crossing far from the departure end.** Toronto's
  33L and 33R are about a kilometre apart, and a crossing at midfield anywhere
  leaves a long taxi. Both still go back to Ground, as before.
- **Intersecting runways.** A crossing of a runway that intersects the
  departure runway also still goes back to Ground.

## T33 — "hold short of runway 33R" from the 33L hold line

Out of Incheon on 30 October, AC21, lent by Ground to cross 33L for 33R,
called "Tower, Air Canada 21, hold short of runway 33R" while holding short of
33L. Tower answered "cross runway three three left, hold short of runway three
three right". The clearance was right, because it came from Ground's record,
but nothing was said about the runway the pilot had named. A pilot who believes
they are at a different runway is how runway incursions start, and a
controller who can see the aircraft corrects it.

The departure path was worse. A departure request resolves its runway from what
the pilot says, so "holding short 33R, ready" from the 33L hold line would have
been answered with a line-up or takeoff clearance on 33R.

Fixed: Tower places an aircraft on the ground at the runway it is holding short
of, the nearest within 300 m, and compares that with the runway the pilot named.
Where they differ and the named runway is not within 300 m either:

- **Crossing.** The crossing it was lent for is given with the correction in
  front: "negative, you are holding short of runway three three left, cross
  runway three three left, hold short of runway three three right".
- **Departure request.** It is corrected and nothing is cleared: "negative, you
  are holding short of runway three three left, not runway three three right".

An aircraft within 300 m of both runways, as between very close parallels, is
not corrected, because its position cannot tell which one it means.

## T34 — four transmissions in twelve seconds around the takeoff clearance

Out of Incheon on 30 October:

| Time | Who | Said |
|---|---|---|
| 14:55:36 | Tower | "runway three three right, line up and wait" |
| 14:55:48 | Pilot | "Line up and wait, Air Canada 21" (no runway) |
| 14:55:48 | Tower | "negative. runway three three right, line up and wait" |
| 14:56:04.1 | Tower | "runway three three right … cleared for takeoff" |
| 14:56:04.8 | Tower | "verify readback. … cleared for takeoff" |
| 14:56:08 | Pilot | "runway 33R, line up and …" (the line-up readback) |
| 14:56:08 | Tower | "negative. … cleared for takeoff" |
| 14:56:12 | Tower | "verify readback. … cleared for takeoff" |

Two defects:

- **Reminders for replaced clearances.** A readback timer belongs to one
  clearance, but the reminder spoke whichever clearance was standing when it
  fired. The first line-up's timer, never cancelled when the line-up was
  reissued, fired 0.6 s after the takeoff clearance and asked the pilot to
  verify it. The reissued line-up's timer fired 4 s after the takeoff
  clearance was said again.
- **A clearance on top of an unanswered one.** The aircraft lined up and the
  runway came free while the reissued line-up was still unanswered, so the
  takeoff clearance went out. The pilot's line-up readback, already being
  spoken, then arrived after it, was checked against the takeoff clearance, and
  was answered "negative".

Fixed:

- **Reminders.** A readback reminder speaks only if its timer belongs to the
  clearance standing. A replaced clearance's deadline is silent.
- **Takeoff after line-up.** The takeoff clearance for an aircraft lined up and
  waiting waits for the line-up to be read back. Once both reminders have
  gone unanswered it is given anyway, so a silent aircraft is not held on the
  runway forever.

Unchanged: a line-up readback without the runway is still answered "negative"
and the line-up said again. The runway in a line-up or takeoff readback is the
one this position requires.

## T35 — cleared to land behind an arrival still on final, then sent around

Into Chengdu on 30 October, AC21 called Tower nine miles out on the 20R final
and was cleared to land at 16:13:03. 3U8768 was then on a 2.2 NM final to the
same runway at 2,140 feet. The runway was clear, and nothing held it in the
authority, because 3U8768 was simulator traffic and not one of this console's
aircraft. It landed, rolled out at walking pace about a mile down the runway,
and at 16:15:40, with AC21 1.9 NM out, Tower said "go around, traffic on the
runway".

Under ICAO procedure, which Chengdu works to, a landing clearance is not issued
to the following aircraft until the preceding landing aircraft has landed and
vacated (Doc 4444 7.10). The aircraft behind is told to continue and is
cleared when the runway is free. The FAA's anticipated separation (7110.65
3-10-6) is the exception, and it comes with traffic information.

Fixed: when an aircraft calls for landing and another is airborne on the same
final ahead of it (aligned, within 450 m of the centreline, nearer the
threshold, up to 20 NM), Tower says "runway (runway), continue, traffic (n)
mile final" and owes the clearance. The continue watcher waits until the
aircraft ahead has landed and the runway is clear, and then clears the aircraft
without being asked. The go-around for an aircraft still on the runway at short
final is unchanged.

## T36 — an intersection departure cleared as if it were full length

With G65 a pilot can ask Ground for an intersection departure. Ground routes
them to "runway one five left at Kilo". Tower's takeoff clearance still said
"runway one five left, cleared for takeoff", to an aircraft 675 m down the
runway.

FAA JO 7110.65 3-9-10 requires the controller to state the intersection when
clearing an aircraft for takeoff from one: "RUNWAY (number) AT (taxiway
designator) CLEARED FOR TAKEOFF". Line up and wait follows the same rule
(3-9-4): "RUNWAY (number) AT (taxiway designator), LINE UP AND WAIT". These
were checked against the current published text. A full-length departure is
the runway alone. "Full length" is said only when another aircraft is waiting
at an intersection of the same runway, which this position does not yet
model.

Ground's handoff now carries the intersection, as an additive field. Tower
records it with the runway it expects the aircraft on, from a departure
handoff or from a crossing that ends at the departure runway. Tower names it in
the takeoff clearance and in line up and wait only when the aircraft is
cleared on that runway. Tower never decides an intersection itself. Only a
pilot asking Ground for one puts it there, and a handoff without one leaves
the expected intersection empty.

## T37 — landed after the go-around, and never sent to Ground

Into Chengdu (2026-11-02, AC21), Tower cleared the aircraft to land on 20L at
03:28:44. At 03:29:34 it sent the aircraft around, because MU6643 was on the
runway. The pilot landed anyway. The go-around had taken the clearance and
given the runway back, so from then on observe answered
`tower_holds_no_runway_for_this_aircraft` and never noticed the roll-out.
"Runway vacated" at 03:31:40 was answered "roger". "Request frequency change to
ground" at 03:31:58 was stood by, because neither answer counted this position
as the one that had worked the arrival.

The pilot should have flown the go-around, but that was their decision. Once
the aircraft is on the runway, Tower's job is still to get it off and over to
Ground (7110.65 3-10-9 on runway exiting, 2-1-17 on transfer of
communications).

**Fixed.**
- The go-around now records the runway the aircraft was sent around from
  (`WentAroundFrom`).
- Observe now works an arrival that was sent around and is on the ground with
  no handoff. It stays silent while the aircraft is on the runway, and hands it
  to Ground once clear, the way a normal arrival is handed over.
- `workedThisArrival` counts a go-around this position issued, so "clear of the
  runway" and "request Ground" both get "contact Ground".

## T38 — "contact Ground." at a field that publishes no Ground

Into Hanoi Noi Bai (2026-11-02, AC21), the pilot reported clear of the runway
at 16:42:15 and heard "Air Canada twenty-one, contact Ground." with no
frequency. The simulator's data for VVNB lists Delivery, Tower (118.4 and
118.9), Approach and ATIS, and no Ground. The real field has one; the data
does not. So no Ground position existed. Tower handed the aircraft to it
anyway and named no number, because there was none.

A facility may combine positions on one controller and one frequency
(FAA JO 7210.3). A tower with no ground controller does ground control itself.
7110.65 2-1-17 gives the words for keeping a pilot who expects a frequency
change on this one: "REMAIN THIS FREQUENCY". "Contact Ground" without a number
is allowed only when the pilot knows which frequency is in use, and here
there was none to know.

**Fixed.**
- **Routing:** at a towered field that publishes no Ground, `routing.Directory.At`
  binds the Ground role to each Tower position, on that position's channel,
  marked `CombinedWith: tower`. A field with no Delivery binds Delivery the
  same way, to Ground or to Tower. Each role is still its own controller; only
  the position and channel are shared, which is what a combined position
  already means here. An untowered field gets nothing.
- **Routing:** a call nobody handed on a combined channel goes to the
  published position, so an aircraft on final calling the tower is not
  answered by Ground. A call from a pilot who was sent to the combined role
  goes to that role, on the custody path too.
- **Tower, Ground and Delivery:** when the next position is on this position's
  own frequency, they say "remain this frequency" instead of "contact …".
  Ground sends a clearance request on a combined channel to Delivery with a
  handoff, so the next call is Delivery's.

## T39 — an aircraft waiting at a crossing was "traffic on the runway"

Hanoi, 3 November 2026, 17:43Z. AC21 was at the 11R hold line and called
ready. Tower answered "hold short of runway one one right, traffic on the
runway." The traffic was VJ156, an A321 stopped 2.2 km down 11R and 54 m from
the centreline of a 45 m runway. That is 31 m beyond the pavement edge,
waiting at the hold line of a mid-field crossing. Tower counts anything within
75 m of the centreline as on the runway (`occupiedMeters`). The downfield
exception from T26 only covers traffic that is moving, so a stopped aircraft
at a holding point blocked the departure.

AC21 read the hold back word for word: "hold short of runway 11R, traffic on
runway, Air Canada 21." Tower answered "say again." A hold short is an
instruction that requires a readback (FAA JO 7110.65 3-7-2), but Tower keeps
it as `HeldShort` rather than as a clearance. Its readback handler looked only
for a clearance, found none, and asked for the transmission again.

Fixed:

- **A stopped aircraft clear of the pavement is holding short.** It must be
  more than 20 m beyond the runway edge, from the published width (45 m where
  none is published). Such an aircraft is no longer an occupant, for
  departures, landings and the go-around check alike. A moving one inside
  75 m still counts, because it may be entering.
- **A hold short read back is checked against the hold.** The reason given
  with it is advice and does not have to come back. A correct readback is
  silence, a wrong one hears the hold again, and an unverified one is "say
  again".

What happened next is not this console's to fix. Twenty-four seconds later
VJ156, a non-participant AI aircraft that hears nobody, crossed the runway on
its own. Tower then saw it moving across downfield and would have lined AC21
up behind it under T26.

## T40 — "go ahead" to a pilot already waiting

Queenstown, 10 November 2026; the Ground half is G69. On a field whose Ground
is bound to the tower's channel, the pilot's call at the hold line goes to
Ground, and Ground hands the aircraft over. Tower then greeted the pilot as a
new contact. It said "go ahead" to somebody who had already called, which is
the second call FAA JO 7110.65 3-9-1 does not ask a pilot to make. Takeoff is
cleared on the call the pilot made. It is never cleared before the pilot says
they are ready.

Fixed: a hand-over with `sameFrequency` counts as contact established. With
`ready` as well, Tower answers the call Ground received. It clears the
departure through the ordinary departure path, with the runway checks, holds
and wind, or it clears the crossing. In both cases it accepts the aircraft in
the same outcome. A shared hand-over without `ready` waits for the pilot's
own call, as before, without a greeting.

## T41 — the arrival handed to a Ground on the other side of the Tasman

Sydney, 10 November 2026, 18:42Z. ANZ1551 vacated 34L and Tower said
"contact Ground one two one point seven". The coordination behind it named no
position. Activation therefore resolved Ground by custody: the position Ground
had last worked the flight from, which was Queenstown's combined
`NZQN_TWR_GND` four hours earlier. Sydney Ground, which the pilot called a
minute later, never received the handoff. Every position report Ground was
sent for the rest of the flight went to Queenstown and was "not addressable".

**Fixed.**

- **Tower:** a handoff now names the position on the channel Tower told the
  pilot to call (`stationOn`). This applies to Ground after landing, and to
  Departure or Approach when Tower hands an aircraft on.
- **Activation:** a role's custody, and its last facility, count only while
  the aircraft is within that position's reach. This is the same rule routing
  applies to a call (`routing.Directory.Reaches`). The change is outside this
  role and was asked for explicitly.

## T41 — the arrival handed to a Ground on the other side of the Tasman

Sydney, 10 November 2026, 18:42Z. ANZ1551 vacated 34L and Tower said
"contact Ground one two one point seven". The coordination behind it named no
position. Activation therefore resolved Ground by custody: the position Ground
had last worked the flight from, which was Queenstown's combined
`NZQN_TWR_GND` four hours earlier. Sydney Ground, which the pilot called a
minute later, never received the handoff. Every position report Ground was
sent for the rest of the flight went to Queenstown and was "not addressable".

**Fixed.**

- **Tower:** a handoff now names the position on the channel Tower told the
  pilot to call (`stationOn`). This applies to Ground after landing, and to
  Departure or Approach when Tower hands an aircraft on.
- **Activation:** a role's custody, and its last facility, count only while
  the aircraft is within that position's reach. This is the same rule routing
  applies to a call (`routing.Directory.Reaches`). The change is outside this
  role and was asked for explicitly.

## T42 — "contact Departure" at a field that has none

Thunder Bay, 14 November 2026: Tower cleared AC4418 for takeoff on 25 and, when
it was airborne, said "contact Departure" with no frequency. CYQT publishes no
Departure. The pilot guessed Winnipeg Center and was sent back to Tower (C76).

At a field with only a tower, departures go to the radar position over it
(FAA JO 7110.65 3-9-9): its Approach if it has one, otherwise the centre.

**Fixed.** Tower is given the jurisdiction port. With no Departure published,
it hands the departure to the field's Approach, or else to the centre whose
sky the aircraft is in, by name and frequency, and tells that centre the
aircraft is its own.

## T43 — no departure release at a field the centre works

Thunder Bay, 14 November 2026: Tower cleared AC4418 for takeoff with nobody
above knowing it was coming. An IFR departure is the radar controller's once
airborne, so the tower lets one go only on that controller's release (FAA JO
7110.65 4-3-4).

**Fixed.** Where the field's Departure is worked from a centre's channel, an IFR
departure ready at the line is told "hold short of runway two five, hold for
release", and Tower asks that seat by coordination. The seat answers
"released", and the takeoff clearance follows. Asked again meanwhile, the pilot
is still holding for release, and no second request is made. An answer that
does not come in 15 seconds releases the aircraft anyway: silence is not a
refusal, as in the handoff protocol. Departure always releases; holding a
departure for traffic already airborne is a decision about two aircraft and is
not modelled. Fields with their own Departure keep no release.

## T44 — sent around for a departure already climbing away

Springfield, 14 November 2026: AAL4393 was told "continue, traffic three mile
final", then at two miles "go around, traffic on the runway". The traffic,
OZT282, was 1,254 metres down runway 14, 250 feet up and climbing at 67
knots. It was past the far end of the 2,443-metre runway before AAL4393 was a
mile out, and over a kilometre beyond it when AAL4393 would have crossed the
threshold.

Tower asked two wrong questions. It counted anything over the pavement as on
it, because "height is deliberately not part of this" — although the field's
published elevation was available all along. And it asked whether the runway
was clear at two miles, where FAA JO 7110.65 3-10-3 asks whether separation
will exist when the arrival crosses the threshold. That means the preceding
departure has crossed the runway end or, airborne, is 6,000 feet down the
runway where either aircraft is Category III. 3-10-6 lets the landing
clearance be issued in anticipation of exactly that.

**Fixed.** For an arrival, an airborne aircraft (100 feet above the field and
not reported on the ground) going away down the runway is not traffic on it
if it will be 6,000 feet down it, or past its end, when the arrival crosses
the threshold. Anything else on the runway, such as a landed aircraft rolling
out or one lined up, is still traffic, and the arrival continues. It is sent
around only inside one mile, about 300 feet on a three-degree path and above
a Category I decision height, and not at two. 7110.65 sets no point for that.

Deliberately not changed:

- **Distance minima for a landed aircraft.** 3-10-3 a allows 3,000 or 4,500
  feet behind a landed aircraft by day, but only for Category I and II
  arrivals. An airliner still needs the landed aircraft clear of the runway.
- **Daylight.** 3-10-3's distance minima are a daylight provision, and the
  departure rule here is applied at any hour.
- **Visual approaches.** They are not the lever for this. Approach already
  clears them when the field reports visual conditions, but a visual approach
  changes spacing in the air (7-2-1, 7-4-3), not the runway rule at the
  threshold.


## T45 — a repeated readback of the clearance

Out of Ottawa on 20 November 2026 Departure went round a loop with AC42 over
a readback it had already accepted (Departure P54). Tower checked a repeat of
a clearance already read back as though it were the first readback. A correct
one got silence, which leaves the pilot asking. One the check could not judge
got "say again", which asks for the readback again, for as long as the model
stayed unsure.

A repeat of a clearance already read back is now answered
(`repeatedReadback`).

The rule, the same as Departure's (P54 in `docs/departure.md`):
- **Correct:** "readback correct", an advisory that wants no readback, so
  the exchange ends.
- **A different value:** a correction, waiting for its own readback.
- **Only something left out:** silence. The whole of it already came back.
- **The check can't say:** silence. Asking a third time is not an answer.

A runway read back wrong is still corrected: a takeoff or landing clearance
read back wrong is never let stand.

Tests (`repeated_readback_test.go`).


## T46 — a held departure asked to call ready again

In a load run at CYYZ on 27 November 2026, JZA542 departing Billy Bishop
(CYTZ) pressed "ready for departure" 72 times and the same readback 70 times
in 35 minutes. Tower transmitted 74 times on 118.2, and that load alone opened
CYTZ's second Tower position (#1123).

The cause was two things on the menu of a departure held short (`HeldShort`):
- **"Ready" stayed the expected call.** It is offered whenever a departure on
  the ground has no clearance, and a held one has none. The AI pilot pressed
  it, and Tower held it again with a new hold short to read back. This is
  T28's arrival again: #1083 made "inbound" unexpected once Tower had told
  the arrival to continue.
- **The hold short stayed owed after it was read back.** `owedPhrase` offered
  it for as long as the departure was held, because a correct readback was
  answered with silence and recorded nothing. The AI pilot refused to read
  it back into silence and logged it 71 times.

Now:
- A held departure is expected to say nothing more. Tower works it from the
  hold as the runway clears (`workTheHeldDeparture`). The button stays.
- A correct hold-short readback records `tower.hold_short_read_back`, which
  marks `HeldShort.ReadBack`, and the hold short is no longer owed. Being held
  again starts a new hold short, owed again.

What Tower said to JZA542 was not kept, so the hold's reason at CYTZ is not
known. Why one departure was held for 35 minutes is left open.

Test: `TestAHeldDepartureIsExpectedToSayNothingMore` (`menu_test.go`).

## T47 — cleared to land nine miles out, on no final

Into Santa Ana (KSNA) on 28 November 2026, Approach handed SKW3911 to Tower
ten miles west of the field, heading 061 at 2,650 feet, on no final for 20R. It
called inbound at 03:29:42, nine miles out, and Tower answered "runway two zero
right, wind one three zero at three, cleared to land" and took the runway for
it. `arrival` cleared any airborne aircraft that called once the runway was
free and nothing was ahead on the final, however far out it was. The
clearance held 02L/20R against every departure for the minutes the aircraft
needed to get there.

Now a landing clearance waits until the aircraft is within six miles of the
runway (`landingClearanceMeters`). An arrival calling from farther out is told
"runway two zero right, continue" and recorded as `Continuing`, and
`workTheContinuingArrival` clears it, unasked, once it is close enough and the
runway is free. This is the same promise T28 and T35 keep. An aircraft whose
position cannot be measured is cleared as before.

In the same exchange SKW3911's AI pilot decided to go around a second after
the clearance. That was #1160 making "going around" the expected call for
every cleared arrival, and #1165 fixed it. EJA860 went around twice on a
four-mile final into KSNA for the same reason.

Approach handing over an aircraft heading 061, ten miles out and not set up
for 20R, was Approach's finding: A68 in `docs/approach.md`.

Test: `TestNoLandingClearanceForAnArrivalStillFarOut` (`landing_distance_test.go`).

## T48 — two departures from one hold line, both lined up

At Los Angeles (KLAX) on 29 November 2026, SWA2527 was at the 06R hold line
on E17 and UAL1768 was stopped behind it, nose to tail. An arrival was rolling
out on 06R. At 02:54:54 UAL1768 called ready and was told "runway zero six
right, line up and wait". A second later the held-departure worker told
SWA2527 the same thing, and both lined up on 06R with UAL1768 behind it.
Each departure is decided for itself, and line up and wait reserves nothing,
so neither decision knew the other aircraft was at the same line. Line up and
wait is for the departure that is next to go (FAA JO 7110.65 3-9-4).

Now `queuedBehind` looks for another aircraft on the ground within 150 m that
is off the pavement but nearer the runway. When there is one, a departure that
calls ready is told "hold short of runway …, traffic departing" and recorded as
held short. It is neither lined up nor cleared for takeoff through the aircraft
in front, and `workTheHeldDeparture` stays silent until the one ahead is on its
roll, then lines it up. An aircraft already on the pavement is still a question
for the occupancy check, not the queue.

A number two that called in the few seconds while the first was lining up,
moving slowly and already aligned, could still be read as lined up behind a
departure starting its roll (T19's `linedUpToDepart`). That gap is closed in
the runway authority (#1229, option 1). Line up and wait now takes the place it
waits in, `contract.LineUpSpot` at the end the aircraft departs from, held
under its own key beside the pavement's. The spot is taken before the words are
said and extended on every report while the aircraft waits. It is given back
when the aircraft is cleared for takeoff, and when its session ends; otherwise
it lapses after three minutes. A departure that finds the spot taken is told
"hold short of runway …, traffic departing" and recorded as held short, so the
held-departure worker lines it up once the spot is free. Tests:
`lineup_spot_test.go`, and `runway_test.go` in `internal/redis`.

The aircraft being nose to tail at the line was the AI traffic's taxi
following (`internal/aipilot/motion/follow.go`), which only looked straight off the
nose and missed an aircraft round the corner of the route. It now looks along
the route still to taxi as well.

Tests: `queue_test.go`.

## T49 — at the old end when the field turns round

29 November 2026 (#1230, following #1225). The runway in use is the field's,
and a new METAR can turn it round while a departure is waiting at the old end.
#1230 chose for Tower to depart such an aircraft from where it is. Ground now
re-taxis an aircraft still on its way (G78), so what reaches Tower at the old
end is one already handed over there, or one that called Tower directly.

What Ground hands over names the runway (`ExpectedRunway`), and that was
already right: "runway two five, wind zero seven zero at eight, cleared for
takeoff", with the wind telling the pilot what they are departing into. An
arrival on final to the new end holds it short, by the opposite-direction check
that came out of San Diego.

Naming no runway and with no handoff, though, the departure was given the end
in use. Holding short of 25 with 07 in use, it was told "runway zero seven,
cleared for takeoff", a runway length away. With an arrival six miles out on
final to 07, that clearance was not held either, because the check looked for
traffic on final to 07, which is behind a departure off 07.

**Fixed.** `endHeldAt`: an aircraft holding short of the pavement in use, at
the end that is not in use, is given the end it is at, and from there the
ordinary checks apply. Only the pavement in use: an aircraft at the hold line
of a runway it is crossing is never cleared off that runway. A tailwind limit,
past which the aircraft would be sent back to Ground for the new runway, is not
built: the wind is said and the pilot may decline.

Tests: `runway_change_test.go`.

## T50 — a runway change said to every aircraft one at a time

29 November 2026 (#1237). When the field turned round, Tower told each
aircraft it was working on its own ("runway change, …"), and an aircraft with
nothing to change heard nothing about it at all. A real tower controller says it once to
the frequency: "attention all aircraft, runway change, runway zero seven now in
use".

**Fixed.** Activation marks one aircraft per channel, tuned to it, to tell the
frequency through (`WorldEvent.Announce`). Every aircraft on the channel hears
what is said to that one. Tower says "attention all aircraft, runway change,
runway … now in use", in the pilot's language, with the runway the field names
for a broadcast. When it has something to say to that aircraft, the
announcement comes first in the same transmission, which still names the
aircraft and still wants its readback. When it has nothing, the announcement
goes out alone as a `broadcast`. The runtime lets a broadcast through without
a callsign only while it asks for no readback and carries no instruction.

Tests: `announce_test.go`.

## T51 — a departure lined up and waiting, passed over for eleven minutes

At Van Nuys (KVNY) on 29 November 2026, between 22:22 and 22:52Z, everything
used runway 16R. The South Winds flow sends jets and turboprops to 16R, and
16L only to props and helicopters. A console restart at 22:20 parked six AI
departures at once, each already past its call time, so all six called
together. At the same time arrivals kept coming in.

- **Lined up and passed over.** KOW513 was told "runway one six right, line
  up and wait" at 22:29:30 and cleared for takeoff at 22:40:58. Line up and
  wait held only its spot (T48), never the pavement. The pavement went to
  whoever asked first once it came free. While KOW513 waited, Tower cleared
  N168SW to land (22:30:37), PFT318 for takeoff from its hold line (22:35:56)
  and EJA984 to land (22:38:45). KOW513's outcomes over those eleven minutes
  cycle through `tower_line_up_runway_still_held`, `…_traffic_on_final` and
  `…_runway_still_occupied`.
- **Arrivals sent around.** EJA984 (22:29), N269ZR (22:44) and EJA873 (22:51)
  were each sent around for "traffic on the runway". A departure had been lined
  up in front of an arrival that then reached the three miles that hold a
  departure on the runway (`departureFinal`), and neither could go.
- **Told every two seconds.** PFT318 and PXT578 were held short because the
  spot was taken. On every telemetry report, the held-departure worker told
  them again: "hold short of runway one six right, traffic departing", 125
  times between them, by voice on 120.2.

A pilot taxiing to 16R was held by Ground behind this queue from 22:30 to
22:46.

**Fixed.**
- **The spot is the runway's queue.** Everybody else who would use the pavement
  takes the spot first (`claimSpot`). A departure cleared from a hold line rolls
  through it and gives it back with the takeoff clearance. An arrival cleared to
  land holds the spot at its landing end until it is on the ground, so nothing
  lines up in front of it. A departure that finds the spot taken holds short,
  with the reason the holder gives ("traffic departing", "landing traffic"). An
  arrival that finds it taken is told to continue, and is cleared without
  calling again once the departure has rolled. Giving the pavement back also
  gives back any spot this flight holds at either end.
- **No line-up in front of an arrival close in.** A departure is not told to
  line up and wait while an arrival is inside `landingClearanceMeters` (six
  miles) of the end it departs from. It holds short, "traffic five mile final",
  and goes between arrivals.
- **Told once.** A departure already held short of the runway is not told again
  by a report. A pilot who asks is still answered.

Tests: `lineup_queue_test.go`.

## T52 — two things in one breath, and Tower heard one of them

Delivery and Ground read a transmission as up to three acts and answer the one
their own priority puts first. Tower read exactly one, so whichever act the
model happened to choose made the others disappear. Measured against
`qwen4:35b-a3b-q4_K_M` with `tower-corpus-v1` (`make test-model`), three passes:

| Prompt | Heard |
| --- | --- |
| `tower-judge-v6`, one act | 24 of 33 |
| `tower-judge-v7`, acts in `also` | 33 of 33 |

Every miss under v6 was a compound call:
- "how do you read, and we're holding short two five ready to go" came back
  `off_procedure`, so a departure ready at the line was stood by.
- "clear of runway two five at bravo, can we go to ground" came back as the
  frequency change, and the runway vacated went unheard.
- "cleared to land two five, going around" kept the go-around but lost the
  readback.

No single-act call regressed.

What changed:
- **Several acts.** The judge may name up to two more acts under `also`, and
  a fourth act fails the reading.
- **Tower decides the order.** `intent.priority` ranks the acts: the
  go-around first, because it is happening rather than being asked for, then
  readback, runway vacated, crossing, departure, inbound, frequency change,
  radio check, off-procedure, contact.
- **Doubt.** A mumbled first act with a confident go-around behind it is the
  go-around, never "say again"; `hearing.doubted` is decided after the acts
  are ordered.
- **A broken `also` tail** keeps the first act, unless the tail names a
  go-around.
- **Recorded, not dropped.** The acts not answered are on the turn's event and
  in `State.AlsoHeard`.

Tests: `hearing_test.go`, `hearing_internal_test.go`, `acceptance_test.go`
(`-tags model`).

## T53 — a mayday on final, and Tower had no word for it (#1312)

**Found** 2 December 2026, auditing the controller packages for the style
pass: Delivery, Ground, Departure, Approach, Center and Oceanic each had an
`emergency.go`, and Tower had none. Its judge listed no distress or urgency
intent, so "mayday mayday mayday, engine fire, five mile final runway two
five" could only be judged as whatever else it said — an inbound report at
best, `unknown` and a stand-by at worst. The sentences were already in the
catalogue (#1028) and nothing said them.

**Standard.** FAA JO 7110.65 10-2-1: assistance starts as soon as there is
enough to act on — who, the nature, and the pilot's desires. 2-1-4: an
aircraft in distress has priority.

**Closed by** `tower-judge-v8` and `emergency.go`:
- `distress` and `urgency` are intents, ranked above everything else in a
  transmission, the go-around included for distress. Fire, smoke or an engine
  failure is distress without the word.
- An airborne arrival that names a runway, or already holds a landing
  clearance, is cleared to land on it at once, prefaced "roger mayday" or
  "roger pan pan". The runway is taken through the authority like any
  arrival's, so a runway somebody is on is still refused, with the emergency
  recorded.
- Anything else is asked for its intentions, and for the nature when the
  pilot did not say it. Nothing already issued is cancelled for the pilot;
  only an unanswered readback reminder is stopped, so it does not talk over
  the emergency.
- Distress once declared is not downgraded by a later pan-pan.
- It is answered before the check that sends an airborne departure back to
  Departure, because a mayday is answered on whatever frequency it is called.

**Measured** with `tower-corpus-v2` (four emergency calls added to v1's
eleven) on qwen4:35b-a3b-q4_K_M: 45 of 45 over three passes. The v7 prompt has no
emergency intent, so it cannot hear any of the four by construction.

**Left open.** A runway that is occupied is still refused to an aircraft in
distress, with "continue" and the reason. A real tower would clear the runway
for it — send the departure on it off, hold others — which is a decision
about another aircraft and needs the runway authority to know about priority (#1321).

## T54 — a mayday told to continue behind a departure that never moved (#1321)

**Found** 2 December 2026, closing T53. An arrival in distress on final to a
runway another aircraft held heard "roger mayday, runway two five, continue,
traffic on the runway", and nothing was said to the traffic. A departure
lined up and waiting stays there while anything is on final (T34), so the
aircraft in distress was the one sent around when it reached the threshold.

**Standard.** FAA JO 7110.65 2-1-4: an aircraft in distress has the right of
way over all other air traffic. A tower is one controller working every
aircraft on its runway, and makes the runway available.

**Closed by** `priority.go`, and one additive field outside Tower, which the
user chose (option 1 of #1321, delivered through "address another flight"):
- `contract.CoordinationEffect.FlightID` names the aircraft a coordination is
  about when that is not the one the outcome was decided for, and
  `internal/activation` delivers it with that flight's own world. Only a
  position telling its own role may use it; anything else is dropped with a
  warning.
- An arrival in distress refused the runway tells Tower, about the aircraft
  holding it, `tower.emergency_traffic`. A pan-pan does not.
- That aircraft's own activation decides what it would on any runway it had
  to give up:
  - lined up and waiting: "exit runway two five, emergency traffic on final";
  - cleared for takeoff and not rolling: "cancel takeoff clearance, exit
    runway two five, …" on the runway, "… hold position, …" short of it;
  - rolling at 40 knots or more, or airborne: nothing, because stopping it at
    speed is the greater danger;
  - an arrival ahead: nothing, because it is off the runway sooner than it
    could be sent around.
  The clearance is withdrawn and the runway and the line-up spot are given
  back. The instruction is kept in `GaveWay` so its readback is checked,
  rather than answered "say again" for want of a clearance.
- The arrival in distress was told to continue, and its landing clearance
  follows when the runway is free (T28).

**Left open.** If the runway is still occupied when the aircraft in distress
reaches the go-around point, it is sent around like any arrival. A real
controller would give it the traffic and leave the decision to the pilot.

## T55 — Los Angeles: "continue" half a mile behind the arrival ahead

**Found** 8 December 2026. DAL996 reached Tower 0.4 miles behind SKW5390 on the
06L final (Approach's part is A84), was told "continue, traffic three mile
final", and was sent around at 17:02:07, over the threshold.

An arrival was sent around only for something on the pavement. One still in the
air ahead kept it continuing, however close.

**Standard.** FAA JO 7110.65 3-10-3: an arrival does not cross the threshold
until the one ahead has landed and is clear of the runway. A mile is half a
minute at approach speed, and a landed airliner needs longer than that.

**Closed by** `tooCloseBehind`: on a three-mile final or closer, less than a
mile behind an airborne arrival and within 1,000 feet of its height, a
continuing arrival is sent around for landing traffic. Tests:
`in_trail_test.go`.

## T56 — Long Beach and Burbank: a crossing that never started never ended (#1402)

**Found** 8 December 2026. Four departures cleared across a runway had gone on
toward their own, and Tower still held the runway for each two hours later. A
crossing begins when the aircraft is seen within 50 metres of the runway, and
these never were: at KLGB the taxi to 30 goes round the end of 26L, and at KBUR
the only hold line for 26 on the way to 15 is on its far side.

**Closed by** `leftTheLine`: a cleared crossing is also over once the aircraft
is more than 300 metres from the runway and 150 metres farther from it than
when it was cleared. An aircraft waiting at its line (T5) is neither. Test:
`TestACrossingNeverSeenOnTheRunwayEndsOnceTheAircraftHasGone`.

**Left open.** Aircraft at Burbank still cross 26 before they are cleared,
because the near-side hold line is not in the diagram (#1402).

## T57 — nothing watched the ground

**Found** 15 December 2026, building `docs/architecture/terrain.md`. Tower read
an aircraft's height against the threshold and against other aircraft, and
never against the ground. An arrival flying itself into the ground two miles
short of the runway heard nothing. And an arrival going around from a visual
approach is told "fly runway heading", which is a heading of Tower's own that
nothing compared with the hill at the end of it.

**Standard.**
- FAA JO 7110.65 2-1-6: "LOW ALTITUDE ALERT (call sign), CHECK YOUR ALTITUDE
  IMMEDIATELY", a first priority (2-1-2), and no further alert once the pilot
  says action is being taken.
- NAV CANADA, IFR Phraseology: "low altitude alert, verify your altitude
  immediately, (unit name) altimeter (reading)".
- ICAO Doc 4444 12.6.1.1: "low altitude warning, check your altitude
  immediately, QNH is (number)". 15.7.4.2: an aircraft that is not being
  vectored is told of the warning and to check its level.
- CAP 413 5.10: "terrain alert, check your altitude, QNH 1006".
- Doc 4444 8.6.5.2 and FAA JO 7110.65 5-6-1: whoever gives a heading keeps it
  clear of the ground.

**Closed by** `tower/terrain.go`, on the terrain port and
`contract.TerrainWatch`, which holds the figures and why.
- Every position report of an aircraft on the frequency is looked at before
  anything else Tower does with it. An alert is said alone, and the landing
  clearance, the runway and the handoff are worked on the next report.
- It is said once, and again only after the aircraft has been clear of the
  ground. One the cockpit never played is said again (T132).
- The altimeter is said only from a report less than ninety minutes old, and no
  minimum altitude is said: an arrival on final is below it and meant to be.
- What the pilot says within a minute of it is the answer, and gets silence
  rather than "say again" or a landing clearance read to them again. If it does
  read back the clearance still owed, it is taken as that.
- `runwayHeadingClears`: where a climb at 200 feet a mile along the runway
  heading is not at the minimum over that ground three minutes on, and the
  runway has a published approach, the arrival is told to fly the published
  missed approach.
- An aircraft sent on to a position on this same channel is that position's to
  warn, so that it is not warned twice.
- With no port, no mesh or an error, Tower does what it did before.

Tests: `terrain_test.go`, and `contract/terrain_alert_test.go` for the figures.

**Left open.**
- A field with no diagram or no published elevation is not watched. Without the
  runway, every landing there looks like the ground coming up.
- Nothing is said within a mile of the runway, and an arrival with a shallow
  path is told late or not at all: of 4,091 runways with a published
  glideslope, a steady one degree from six miles raised the alert at 741, and
  three degrees to a point a mile and a half short at 4,072.
- The heading Tower gives a departure to diverge from the one ahead is not
  checked against the ground.
- The Spanish, French and Italian words are translations of Doc 4444's. No
  state's own phraseology was read for them.

## T58: "remain this frequency", and then nothing (#1460)

**What happened.** Into Tuxtla, where Tower and Ground are one controller on 118.6,
N508SB asked to taxi after landing and was not answered (G91). This position had
handed the aircraft to Ground, and takes what it cannot place from an aircraft it
has handed on for a goodbye.

**What changed** (`call_for_ground.go`). On the ground and sent to Ground on this
same channel, a call this position has no act for, an opening call, a crossing
request and a call in doubt are given to Ground to answer. Nothing is said here,
and that silence also ends the wait that brought the call, so the next one goes
straight to Ground.

- "Clear of three two, request taxi to gate five" is one call with two parts. The
  runway is given back, and Ground gets the aircraft and the call together. It is
  no longer answered "remain this frequency", which had the pilot ask again.
- A readback alone, a frequency change, a radio check and an emergency are this
  position's, as before.
- Where Ground has a channel of its own nothing changes.

**Tests.** `call_for_ground_test.go`.

## T59: "check your altitude" as the wheels left the ground

**What happened.** Out of Christchurch on 16 December ANZ115 lifted off at 18:17:23.8
and half a second later was told "low altitude warning, check your altitude
immediately". It was seven feet up at 150 knots, and climbing at over 1,000 feet a
minute two seconds after that.

**Why.** An aircraft climbing at 300 feet a minute is not warned (T57), but an
airliner's rate is under that for the first second or two off the ground. Five of the
six takeoffs recorded from real cockpits have two or three reports that would have
been warned, and none has now. Flown on for 40 seconds at the rate it
had, it was 35 feet up, and 1.7 miles on, past the mile round the runway where being
low is expected. The test for a liftoff flew at 60 knots, which never gets that far.
Positions are looked at every two seconds, so it was chance which takeoffs were
warned.

**What changed** (`contract.TerrainWatch`, so Departure too). An aircraft that is not
landing, is within a mile of the runway and under 300 feet over the field, and is not
sinking at 300 feet a minute or more, is taken to be climbing away. One settling back,
or still low a mile past the runway, is warned as before.

**Tests.** `contract/terrain_alert_test.go`, with the two moments from that flight, and
`TestADepartureLiftingOffIsNotWarned`.

## T60: too low for the runway it was cleared to, landing on the parallel

**What was wrong.** Found with A98. An arrival is measured against the runway it was
cleared to, whichever it is on. Cleared for one of two parallels and landing on the
other, whose threshold is a mile short of the first's, it was told its altitude was low
on a normal glidepath: 127 of 1,052 landings flown so, and none of those on the runway
they were cleared to.

**What changed** (`terrain.go`, `groundAhead`). One too low for its own runway is looked
at again on the one it is lined up with. Landing on the wrong runway is not a matter of
altitude, and this says nothing about it.

**Tests.** `TestALandingOnTheOtherParallelIsNotWarned`.

## T61: across the runway, at its departure hold line, and still "crossing"

**What happened.** At Washington National on 17 December eleven departures to 19
stopped moving and none took off; the one human pilot there waited four and a half
minutes behind them. AAL909 had been cleared across 15 at 16:57, taxied to the 19 hold
line and stopped. That line is 138 metres from 15's centreline. A crossing ended
beyond 150, so for half an hour this position read AAL909 as still on 15 every two
seconds. It was not handed back, not expected for 19, and not offered "ready for
departure", and the queue stood behind it.

**Standard.**
- AIM 4-3-20: an aircraft is clear of a runway when all of it is past the holding
  position marking. A fixed distance is not what is painted.
- FAA JO 7110.65 3-7-2: an aircraft is cleared across one runway and held short of the
  next in one clearance.

**What changed** (`far_side.go`).
- A crossing ends when the aircraft is on the other side from where it was cleared and
  past the hold line there by 20 metres, half an airliner, or stopped past it. 150
  metres still ends it, and is the only test where the field publishes no line.
- Seen on the other side, it has crossed, whether or not it was ever reported on the
  pavement. The 300 metres of T56 stays for a route that goes round the end.
- T32 kept an aircraft to depart only from a parallel. It is now kept for an
  intersecting runway too, when that runway's hold line is on the far side, within 400
  metres of the crossing and 800 of the threshold, with no third runway between:
  "cross runway one five, hold short of runway one niner".

**Tests.** `far_side_test.go`, on the Washington diagram, with the positions the
aircraft had.

## T62: cleared across with nowhere to go

**What happened.** The same queue. Behind AAL909, AAL601 was cleared across and stopped
73 metres from 15, its tail inside the hold line. N87ME was cleared across after it and
stopped on the runway, 37 metres from the centreline, and 15 was shut to the seven
behind it: "hold short of runway one five, traffic on the runway".

**Why.** A crossing asked whether the runway was free, and never whether there was room
on the other side.

**What changed** (`noRoomBeyond`). Before the runway is taken, the taxiway from the far
edge of it to the far hold line, and 85 metres on, has to be free of aircraft on the
ground. Otherwise it is "hold short of runway one five, traffic on the far side", and
the crossing is given without asking again when there is room, as for any other reason.

**Left as it is.** Which way the aircraft turns past the line is Ground's route, which
this position does not have, so traffic on any taxiway leading on from it counts. A
long queue standing across the exit holds a crossing until it moves. Where the diagram
has no line on both sides nothing is asked, as before.

**Tests.** `far_side_test.go`.

## T63: held for an arrival to the other runway

**What happened.** Flying the timetable at Los Angeles on 24 December, DAL515 held short
of 24L from 15:16:41 to 15:20:44 for "traffic on final". The traffic was SKW4115 and then
SKW3743, both landing on 24R. N77NG then stood first in the same line from 15:40:40 to
15:48:51 for the same reason, with nine aircraft behind it.

**Why.** Traffic counted as on final when it was within 450 metres of the extended
centreline, or a mile for the opposite end and for lining up. The centrelines of 24L and
24R are 217 metres apart, so an arrival to either was on final to both. Height was not
asked at all: an airliner passing over at 13,000 feet counted.

**What changed** (`final_traffic.go`).

- An aircraft nearer a parallel's centreline than this runway's is on the parallel's
  final. It no longer makes another arrival number two, or holds a crossing.
- It no longer holds a departure either, where the centrelines are 700 feet apart or more
  and the field reports basic VFR (FAA JO 7110.65 3-8-3). Closer together,
  it holds the departure as before. In worse weather or with no fresh report, T118.
- An aircraft higher than 1,500 feet above the field plus 600 feet for each mile out is
  passing over, not landing.

**Tests.** `final_traffic_test.go`, on the Los Angeles north complex. Not verified in the
simulator.

## T64: passed over by everyone at the next entry

**What happened.** The same queue. UAL336 reached an entry to 24L at 15:29:54 and was
still "behind another" twenty minutes later. Every aircraft that came to the entry 80
metres along, and was a little nearer the runway, was sent ahead of it.

**Why.** The aircraft ahead in the line was any within 150 metres and at least 15 metres
nearer the runway. That was meant not to reach the next entry, and at Los Angeles it does.

**What changed** (`queuedBehind`). An aircraft ahead has also to be in front: no more
than 2.2 times as far away as it is nearer the runway, which allows for a taxiway that
meets the runway at 30 degrees. Two at neighbouring entries are both first, and the
line-up spot decides between them.

**Tests.** `TestAnAircraftAtTheNextEntryIsNotAheadInTheLine`,
`TestAnAircraftAheadOnTheSameTaxiwayGoesFirst`. Not verified in the simulator.

## T65: two departures sent to one threshold from two entries

**What happened.** Simulated Los Angeles, 25 December 2026. UAL336 and FFT1184 were at
neighbouring entries to 24L. UAL336 was lined up, and then cleared for takeoff at 15:28:02
while still at its hold line. A second later FFT1184 was told to line up. Both taxied to
the threshold and stopped about ten metres apart. Tower rightly cleared nobody else, and
24L had no departure for the remaining hour and three quarters of the flight.

**Why.** The line-up spot was given back with the takeoff clearance, as if the aircraft
were already rolling. T64 made it matter: until then the one at the next entry was
"behind another".

**What changed** (`spotUntilEntered`). A departure cleared from its hold line keeps the
spot until it is on the pavement. Lined up already, it gives it back with the clearance,
as before.

**Tests.** `TestADepartureClearedFromTheHoldLineKeepsTheSpotUntilItIsOnTheRunway`. Not
verified in the simulator.

## T66: round the end of the runway, and still "crossing"

**What happened.** Simulated O'Hare, 25 December 2026. AAL1792 was cleared across 22L on
its way to 28R at 15:18. That taxi goes round the threshold of 22L: it came within 82
metres of the runway, never touched it, and stopped at 28R 250 metres off, on the side it
started from. Tower read it as a crossing not started for the remaining two hours. It
kept 22L, never took AAL1792 as a departure, and cleared SKW5825, standing behind it, for
a takeoff it could not make. Both runways lost their departures.

**Why.** T56 ends such a crossing only beyond 300 metres, and T61 only on the other side.

**What changed** (`wentRound`). A crossing is also over once the aircraft has been seen
within 150 metres of the runway past the end of it, and is then beside the runway and
more than 150 metres off. One waiting past the end, or beside the runway and still coming
up to it, is neither.

**Tests.** `TestACrossingThatGoesRoundTheEndEndsBesideTheRunway`, with the distances
AAL1792 had. Not verified in the simulator.

## T67: cleared for takeoff a mile from the end, behind somebody else

**What happened.** Simulated O'Hare, 25 December 2026. SKW553U called ready on the
taxiway beside 27L, 1,600 metres from the end it was to depart from, and was cleared for
takeoff. AAL3186 was a few hundred metres ahead of it on the same taxiway. At the end
SKW553U stopped behind AAL3186, which was held short because the runway was SKW553U's.
Nobody left 27L for the next 74 minutes.

**Why.** `queuedBehind` finds who is first by distance from the runway. On a taxiway beside
the runway everybody is equally far from it.

**What changed** (`queue.go`). For a departure still taxiing along the runway toward its
end:
- another aircraft ahead of it on that taxiway goes first;
- more than 300 metres from the end it is held short whoever is ahead, because others can
  still join in front. It is cleared when it gets there, without calling again.

One that has turned to face the runway is at an entry, and is decided as before.

**Tests.** `TestADepartureStillTaxiingToTheEndIsNotCleared`,
`TestADepartureFarFromTheEndIsClearedWhenItGetsThere`, `TestTheFirstOnTheParallelGoes`.
Not verified in the simulator.

## T68: round the end too wide to be seen near it

**What happened.** The next flight of O'Hare after T66. RPA4393 was cleared across 22L and
went round the end of it by a taxiway that is never nearer than 246 metres, to the 28R hold
line. T66 wants the aircraft within 150 metres past the end, so 22L stayed taken, and
RPA4393 stood first in the line for 28R without being taken as a departure.

**What changed** (`atItsOwnRunway`). A crossing cleared from past the end of the runway is
also over once the aircraft is beside it, more than 150 metres off, and stopped at the hold
line of the runway it is taxiing to.

**Left as it is.** One in the queue behind, not yet at the line, still has the crossed
runway until it gets there.

**Tests.** `TestACrossingRoundTheEndEndsAtTheHoldLineOfTheRunwayItIsTaxiingTo`. Not
verified in the simulator.

## T69: a line longer than 300 metres

**What happened.** Simulated O'Hare, 25 December 2026, three aircraft on Victor for 22L.
GJS4613 was at the hold line. SKW5261, 65 metres behind it and 309 from the runway, was
told to line up and then cleared for takeoff. ENY4131, next, was told it was holding short
of 10L. Nobody left 22L again.

**Why.** `queuedBehind` looked for a line only within 300 metres of the runway, and
`misplaced` took an aircraft farther than that from 22L, and nearer the end of 10L/28R, to
be at the wrong runway.

**What changed.** Both reach one queue length further, 450 metres (`lineMeters`). A
departure is still worked from its hold only within 300.

**Tests.** `TestALineLongerThanTheHoldLineIsStillALine`, with the recorded positions. Not
verified in the simulator.

## T70: second in the line, round the corner from the hold line

**What happened.** Simulated O'Hare, 25 December 2026. UAL1643 stood at 27L's hold line on
Papa Papa and UAL2333 19 metres from it, round the right angle before the line. UAL2333 was
lined up and cleared for takeoff through UAL1643. Nobody left 27L for the last 95 minutes.

**Why.** The one ahead had to be 15 metres nearer the runway, and it was 15.3. UAL2333 was in
the line at one report and out of it at the next.

**What changed.** Five metres nearer is enough (`lineAheadMeters`). Two abreast at two
entries are told apart by `queueSlant`, as before. The console's own aircraft also no longer
drive that close: they did not follow one facing more than a right angle away, though it had
only turned the corner first (`internal/aipilot/motion/follow.go`, `goingAlong`).

**Tests.** `TestTheOneRoundTheCornerFromTheHoldLineIsSecond`,
`TestATaxiStopsBehindOneFacingPastARightAngleRoundTheCorner`. Not verified in the simulator.

## T71: cleared through the first in the line, from the taxiway behind it

**What happened.** Simulated O'Hare, 25 December 2026, two runs. ENY4212 stood at the line for 28R,
turned in to face the runway. SKW3841 was 66 metres farther back, still on the taxiway beside it. SKW3841
called first and was cleared for takeoff. ENY4212 was held for that departure, and nobody left 28R for the
rest of the run. In the other run it was GJS4538 behind JIA5580.

**Why.** An aircraft ahead on the taxiway had to be within 20 metres of the same line, and ENY4212 had
turned 24 metres off it. Round the corner the two are farther apart than `queueSlant` allows, so they were
taken for the first aircraft at two entries.

**What changed** (`turnedIn`). For a departure still on the taxiway, one just ahead that has turned in
toward the runway is ahead of it. Two that have both turned in, at two entries, are told apart as before.

**Test.** `TestOneStillOnTheTaxiwayIsBehindTheOneTurnedInAtTheLine`. Not verified in the simulator.

## T72: cleared across from behind another aircraft in the line

**What happened.** Simulated O'Hare, 25 December 2026, three runs, once in each. FFT1596 was third
in the line beside 28R, 66 metres behind SKW3841, and was told "cross runway two eight right". It
could not move, and 28R was held for it for two minutes. In the other two runs it was UAL529, 70
metres behind the first aircraft at the line to cross 27C, round the corner. In one of them the first,
SKW5674, called 28 seconds later and was told "hold short, traffic crossing". An arrival had the runway
next, and SKW5674 crossed 13 minutes after UAL529 was cleared.

**Why.** T62 asks whether there is room beyond the runway. Nothing asked whether another aircraft
stood between this one and the runway, as `queuedBehind` does for a departure.

**What changed** (`queuedToCross`). A crossing waits for an aircraft ahead in the same line, no more
than 150 metres away. It is "hold short of runway two eight right", the runway is not taken, and the
crossing is given without asking again when the aircraft is first. One farther ahead on the taxiway
beside the runway does not count: it is past the place this one crosses at.

**Left as it is.** The hold for a crossing ran out after two minutes, and the clearance did not. That
is T73.

**Tests.** `TestACrossingBehindAnotherInTheLineWaitsItsTurn`,
`TestTheFirstAtTheLineCrossesAndTheOneRoundTheCornerWaits`,
`TestAnAircraftFarAheadOnTheParallelDoesNotHoldACrossing`. Not verified in the simulator.

## T73: still cleared across after the runway had gone back

**What happened.** The same flight as T72. The hold on 28R for FFT1596 ran out after two minutes, and
its clearance stood for the 71 minutes left of the run. GJS4614, UAL1878 and UAL1332 were cleared
across 28R in that time.

**Why.** The hold is a lease with an expiry (`crossingHold`). The clearance has none, and nothing
looked at it again.

**What changed** (`crossing_hold.go`). An aircraft cleared across and not started has the runway held for
it, or is told that the crossing is cancelled.
- 45 seconds before the hold runs out, a stopped aircraft is decided on again with the questions of
  `crossingRefusal`. If the crossing could still be given, the runway is taken again, once.
- Otherwise, or the second time: "cancel crossing clearance, hold position, hold short of runway two
  eight right". FAA JO 7110.65 has no phrase for this. It is built from "cancel takeoff clearance"
  (3-9-11) and the hold instructions of 3-7-2.
- The runway goes back on the next report of the aircraft still stopped after the words have played. Not
  delivered, they are said again. If they are never heard, the runway goes back when that last hold runs out
  with the aircraft still stopped, and they go on being said.
- The aircraft is then cleared again without calling. One that had the runway and did not go waits two
  minutes first, so that others can have it. A pilot who asks sooner is answered.
- An aircraft that is moving is not cancelled, and its hold is taken again as often as it needs. Nor is one
  that has moved from where it was cleared (T77).
- One that goes all the same is watched across, and the runway is taken for it if it can be.

**Left as it is.** This is decided on position reports. If none comes in the last 45 seconds of a hold, the
runway can go to another before the crossing is cancelled. The console's own aircraft stop for "hold
position" and do nothing for "hold short", so one stopped in a line does not move up until it is cleared.

**Tests.** `crossing_hold_test.go`. Not verified in the simulator.

## T74: two arrivals level on one final

**What happened.** Simulated O'Hare, 25 December 2026. SKW5414 and SKW6204 flew the 27R final level with
each other from 19 miles out, 1,000 feet apart until eight miles and at the same height from seven. Both
were handed to Tower and each was told to continue, "traffic one mile final" and "traffic two mile
final": the other. SKW6204 was sent around at 2.9 miles and 1,630 feet, two minutes after its first call.

**Why.** T55 sends the one behind around, from three miles in. Farther out the gap might still have
opened, and a runway still occupied hid the question altogether. Two aircraft level with each other had
no order: each report decided from where the other had been some seconds before, so both could have
been sent around, or neither.

**What changed** (`in_trail.go`).
- The question is asked from six miles, where a landing clearance is first given, and on the call as well
  as on every report (T124: from however far out). Between six miles and three, only aircraft both flying this final's course count, and
  not when the speeds they are flying will have opened a mile by the time the first lands.
- The one behind goes. Of two within a quarter of a mile, the one with the later flight ID goes, and inside
  three miles whichever is decided first.
- One arrival at a time is sent around for spacing on a final. That is a hold of a minute in the runway
  authority, under a name of its own, so it keeps nobody off the pavement. An arrival is not sent around for
  the one that has it. A third one waits, and may have room once the second has gone.
- An aircraft back from Approach after a go-around can be sent around again. It could not before.

**Checked against the flight.** On its recorded positions the rule applies to four pairs. In all four the
one behind went around in the end, and no aircraft that landed would have been sent around.

**Left as it is.** An uncleared arrival a quarter of a mile or more ahead of one that is cleared to land is
not sent around, and has to go around by itself.

**Tests.** `two_on_final_test.go` and `in_trail_test.go`, one with traffic level on the parallel final. Not
verified in the simulator.

## T75: cleared to land while flying away from the runway

**What happened.** The same flight. RPA3487 was told to continue on the 27C final behind traffic. It
reached its minimum without a landing clearance and went around by itself, as a pilot should. A minute later,
three and a half miles past the threshold, climbing through 3,180 feet and heading away, it was told
"runway two seven center, wind two zero zero at five, cleared to land". Nothing was said to it after that.
It turned back by itself and joined the final beside SKW5804. GJS4458 was cleared the same way, and six
more were never told anything.

**Why.** Going around without a word is seen only within a mile of the runway (`seenGoingAround`). At 250
knots that lasts half a minute, and Tower had decided nothing about RPA3487 for two and a half minutes. Past
that mile it was an arrival owed a clearance, near enough and with the runway free.

**What changed** (`gone_around.go`).
- Tower records that an arrival has been on its final (`OnFinal`). One that has, and is then past the
  threshold and more than 300 feet up, has gone around, however far away it is by then. The clearance ends,
  the runway goes back, and it is told what to fly and to contact Approach.
- An arrival never seen on the final still counts only within a mile. A downwind is past the threshold and
  high too. A call from off the final begins another approach.
- One that Tower sent around, and that has not answered, is told the same once it is past the threshold.
- "Going around" from an arrival told to continue ends what it was owed.

**Left as it is.** An arrival told to continue behind a departure lined up and waiting, or while the runway
is held for a crossing, is not sent around. It reaches its minimum without a word and goes around by itself.
Five did in this flight. The departure meanwhile waits for the arrival. Which of the two should go is not
decided here (T92 decides it: the arrival goes around.)

**Tests.** `gone_around_test.go`, with RPA3487's recorded position. Not verified in the simulator.

## T76: across the runway after its crossing was cancelled

**What happened.** `make explore`, 25 December 2026, on the departure from Ottawa. An aircraft did not go for
its crossing of 14, was told that it was cancelled (T73) and heard it. The runway went back. Then it crossed all
the same, and stood at the line for 25 for good: not sent to Ground, not offered "ready for departure", and
cleared across 14 again, behind it, if it called.

**Why.** Only an aircraft that had not heard the cancellation was looked for on the runway. One that had was
taken to be waiting at its line, wherever it was.

**What changed** (`crossingTakenBack`, `followAcross`).
- Heard or not, one seen on the runway or over it is worked as the crossing it is. The runway is taken for it
  as soon as it can be, and the crossing is watched to its end.
- One seen only when it is already clear is across, whoever has the runway by then. It goes back to Ground or,
  told to hold short of its departure runway, stays here to depart. A cancellation no longer forgets that.
- Where it is, is judged as for any crossing: by the side it was cleared from, and round the end by T66 and
  T68. One still at its line waits to be cleared again.
- The same for a crossing said again that did not play, and was withdrawn. The pilot may have heard it the
  first time. Seen on the runway, such an aircraft was cleared across from the middle of it.
- One that calls from there is answered by where it is, and is not cleared across again.

**Left as it is.** Tower says nothing to an aircraft entering a runway that is somebody else's by then. To stop
it there is worse than to let it go. An arrival is sent around for it and no departure is cleared, as for any
traffic on a runway. A takeoff clearance already given is not cancelled. One that turns away from its line
without crossing stays with Tower until it calls.

**Tests.** `crossing_hold_test.go`. Not verified in the simulator.

## T77: a crossing cancelled for an aircraft that had already gone round the end

**What happened.** Simulated O'Hare, 25 December 2026. UAL2032 was cleared across 28R, went round its east end
toward 22L and stopped in traffic 249 metres from the runway. Two minutes after its clearance it was told
"cancel crossing clearance, hold position", and stood there for the 74 minutes left of the run. ENY3960 was
stopped the same way 185 metres from the runway. SKW5261, behind them at the line, could not move: its
crossing was given and cancelled six times. The departures for 22L stood behind them.

**Why.** Tower decided on each aircraft about once a minute, so nothing showed it going round. "Not started"
meant not seen on the runway or close to its end, wherever the aircraft was by then. The reason given was
another aircraft ahead in the line. It was the next one behind, still at the line and so nearer the runway.

**What changed.**
- The place an aircraft is cleared from is recorded (`issuedAt`). One more than 20 metres from it has started
  (`startedOff`), whatever was seen in between, and is not cancelled, unless it stops before its hold line (T134).
  Nor is one whose place is not known.
- While it has started and is not yet clear, the runway is taken again for it, moving or stopped, from 75
  seconds before the hold runs out, so that reports a minute apart are enough.
- Round the end, the crossing is over when the aircraft is more than 150 metres from the line of the runway,
  carried on beyond its end, and more than 20 metres farther from it than where it was cleared
  (`roundAndAway`). It goes back to Ground or is kept to depart, as for any crossing. The same is asked of one
  whose crossing had been taken back.
- An aircraft that has started is not "behind another". For one still at its place that remains a reason to
  cancel: something has come between it and the runway, and it is cleared again as soon as it is first.
- One told to hold short, never cleared, and seen on the other side, or more than 300 metres from the runway
  and 150 farther than where it was told, goes back to Ground (`wentUncleared`). It was cleared across the
  runway behind it, or waited for good.

**Left as it is.** One that has started and stops for good short of the runway, or close in past its end, keeps
the runway until it moves. An aircraft that was never cleared and went round an end is not looked for there: the
line it waits at can be farther out than where it was told to hold.

**Tests.** `TestACrossingStoppedInTrafficRoundTheEndIsOverNotCancelled` (both aircraft, a minute apart),
`TestACrossingThatHasLeftItsPlaceIsNeverCancelled`, `TestAnAircraftThatCrossedUnclearedGoesBackToGround`,
`TestAHeldCrossingMovingUpInTheLineStillWaits`. Not verified in the simulator.

## T78: held for an aircraft at another entry, which was waiting for it

**What happened.** Simulated O'Hare, 25 December 2026. RPA4393 stood first at the 28R hold line on Victor
six from minute 52. From 54 to 82 it was "behind another". The other was UAL2744, at the hold line on
November 78 metres away, facing east and going round the end of 28R to 22L by Victor six. Ground did not
offer UAL2744 to Tower, because the pavement it needed was reserved for RPA4393 and the two behind it
(G106). Each waited for the other. Nobody left 28R between minutes 58 and 86.

**Why.** `queuedBehind` tells the line by distance from the runway. UAL2744 was 73 metres nearer and 78
metres away, which is well inside `queueSlant`. T64 let go only of one off to the side.

**What changed** (`inThisLine`, in `entry_line.go`). An aircraft at its hold line and facing the runway is
not behind one stopped at another entry. That is one whose nearest hold line for this runway, within 60
metres, is another one and on another taxiway. It counts all the same when it is within 20 metres of the
line off this one's nose or of the straight way to where the runway begins. Nobody is let go of who is
moving, or on the taxiway beside the runway for a departure still on it, or at a field whose diagram has no
hold lines or no taxiway names. Two first at their own entries are told apart by the line-up spot and the
runway hold, as since T64.

The same goes for an aircraft that is to cross. Which way it goes past the runway is Ground's, and Ground
offers it only with that way free (G106).

**The others held long in that flight** were behind an aircraft in front of them, and still would be:
- AAL249, minutes 59 to 94, on November behind AAL2896, 65 metres ahead on the same taxiway. AAL2896 was
  itself behind UAL2744 until 82, and then held by Ground for spacing until 93.
- AAL1792 behind RPA4393 on Victor six.
- AAL2828, 124 to 139, at 27L. Six aircraft in turn were nearer the one hold line it was going to, joining
  from the taxiway beside it. Nearest first is one order for two taxiways that join. It is not a fair one.
- UAL1283, 141 to 180, behind SKW559A, 66 metres ahead on November.

**Checked against the recordings.** On the positions of all 17 O'Hare runs the rule lets go of two pairs:
this one, and SKW5825 at 22L on Victor seven, held for 18 minutes for GJS4613 first on Victor. It does not let
go of SKW5825 behind AAL1792 in an earlier run. AAL1792 was at the same line as UAL2744, but facing the
other way and 17 metres from the way out. UAL2744 was 23 metres from it.

**Left as it is.** That difference is small. An aircraft stopped five metres farther over its line than
UAL2744 holds the departure as before. The reservation of an aircraft that Tower has is not renewed for a
departure. RPA4393's ran out at about minute 80, UAL2744 was offered and cleared, and in the simulation it
taxied through RPA4393 and AAL1792. That is Ground's.

**Tests.** `entry_line_test.go`, on the recorded positions. Not verified in the simulator.

## T79: cleared to land behind an aircraft that an old picture showed behind it

**What happened.** Simulated O'Hare, 25 December 2026, minute 173.5. UAL1928 was cleared to land on 27R from
3.4 miles, with SKW5977 on the same final 1.1 miles ahead of it and not cleared. The console was behind. UAL1928's own
position was four seconds old and the others were about 48. SKW5977 was then 4.1 miles out, so it counted as behind.

Looked for in the recordings, there are two more. UAL2465 was cleared across 27C with UAL2771 2.8 miles out. The
flight before, UAL2414 was cleared across 27C with SKW6300 1.3 miles out, 5.5 in a picture some 108 seconds old.

**Why.** Tower took every aircraft to be where it was last seen. Surveillance marks an aircraft as stale after 15
seconds, but when it builds the picture, so a picture that is late as a whole marks nobody. The picture's own time is no
help: it is the newer of its own and this aircraft's report. Each track does say when it was seen.

**What changed** (`old_picture.go`). Before a runway is given to anybody, an aircraft seen more than ten seconds ago
is judged by where it can be by now, at the speed it had.
- On the final, it is moved in as far as it can have flown. An arrival behind it is told to continue, and a departure
  or a crossing is held, by the same distances as before. One that may have landed since stays on the final until a
  picture shows it down.
- Turning onto the final, it counts when it has had the time to turn, at three degrees a second, and fly there. One
  climbing, or lined up with another runway, does not.
- Taxiing at the runway, it may be on it. One stopped short is taken to be there still, because it needs a clearance to
  go on and the runway authority knows of that. So is the next in the line behind the one that is waiting.

That is asked for a landing clearance, a takeoff clearance, line up and wait and a crossing, on the call and on every report,
and when the runway is taken again for a crossing that has not started. "Go around" is decided before it, as it was.
The pilot is told "continue" or "hold short", with traffic only where some was seen on the final.

**Why ten seconds.** The console's own aircraft report every two seconds. In the recordings of real pilots 99 reports
in 100 come within 1.1 seconds. The picture is rebuilt every second. That is under five seconds in all, and
a console carrying 150 flights at its limit had 95 in 100 under nine. In ten an arrival flies less than half a mile,
which T74 allows for.

**What ends the wait.** The next picture that shows the aircraft landed and off the runway, gone or stopped. The
clearance then follows without a call. In a picture that stays late it follows as late as the picture is. An aircraft
that has gone quiet is dropped by surveillance after two minutes. Where arrivals follow each other closer than the picture is
late, a crossing or a departure waits for a gap or for the console to catch up.

**Checked against the recordings** of the last two O'Hare flights, with the age of the picture estimated for every ten
minutes from what Tower decided. No clearance given on a picture up to eight seconds old is delayed. In the later flight, 7
of 307 are, by 2 to 106 seconds, besides UAL1928's, which is not given. In the earlier one, whose picture was up to 112
seconds old for the last 50 minutes, 32 of 294 are, by 2 to 140 seconds, and two are not given: UAL2414's, and a landing
behind an aircraft that had just gone around.

**Left as it is.**
- The input does not say when the picture was built. With no picture at all, or one from before an aircraft first
  reported, Tower sees nobody and cannot tell.
- The order in a line, the room beyond a crossing and the distance behind a departure are judged by where aircraft were
  seen.
- An aircraft turning onto the final toward a departure is looked for in the last three miles of it, not ten.

**Tests.** `old_picture_test.go`, with the recorded positions. Not verified in the simulator.

## T80: cleared for takeoff from the back of the line

**What happened.** Simulated O'Hare, 25 December 2026, minute 89.4. UAL2297 called ready on Bravo, taxiing to 27L,
and was cleared for takeoff. ASA583, SKW5475 and UAL751 stood in front of it on Papa Papa and had not called yet.
UAL2297 stopped behind them. ASA583, at the hold line, called at 92.0 and was told "hold short, traffic departing" for
UAL2297. Nobody left 27L for the last 90 minutes, with eight in the line. The flight before had it twice: UAL751,
cleared 507 metres from 28R, held SKW5825, and UAL321, cleared 1,346 metres from 27L, held UAL1511.

**Why.** `queuedBehind` looks for a line within 450 metres of the runway (T69). UAL2297 was 501 metres from it. Farther
away nobody was ahead, and the runway was free. T67 holds one far from the end, but only on the taxiway beside the
runway. T78's rule had no part in it. Then nothing took the clearance back: the line-up spot is renewed on every
report until the aircraft is on the runway.

**What changed.**
- `notAtTheLineYet`: a departure more than 300 metres from its runway, and not at a hold line for it, is told to hold
  short. It is cleared when it gets nearer, without calling again. That is the distance it was already worked from.
- `aheadInLine`: besides those `queuedBehind` finds within 150 metres, anybody on the taxiway between the aircraft and
  the nearest hold line for its runway is ahead of it, whether or not they have called. The field's diagram gives the
  way. One at another entry is not on it, so T78 stands.
- `departure_cancelled.go`: a departure cleared for takeoff that has stopped short of the runway behind an aircraft
  standing in its way is told "cancel takeoff clearance, hold position, hold short of runway two seven left, traffic
  departing" (FAA JO 7110.65 3-9-11). The runway and the spot go back once the pilot has heard it and is still stopped.
  Not heard, it is said again, and they go back after two minutes, as for a crossing (T73). While the aircraft moves
  they are kept. It is then an ordinary departure held short. The same goes for "line up and wait".

**No line up after a cancelled takeoff.** The next instruction onto the runway is a takeoff clearance. "Line up and
wait" could be taken for the first clearance again. An aircraft the console flies does take it so: `Rolling` in
`internal/aipilot/motion` outlives "hold position", and it would roll from the line up. That is not Tower's to fix.

**One ahead that never calls.** Those behind it on the same taxiway wait as long as it stands there, because they
cannot pass. They hold neither the runway nor the spot meanwhile, so the other entries go on, and one that leaves or is
no longer seen lets them go.

**Checked against the recordings** of seven O'Hare flights. All three clearances above are held. Of the others
given at O'Hare, the last two flights lose none, but for UAL2495's, given 325 metres out and half a minute later now.
In no flight do two aircraft wait for each other by the new rule.

**Left as it is.**
- A departure first in its line that is cleared and does not go keeps the runway.
- A crossing looks for the line only within 150 metres (T72).

**Tests.** `line_ahead_test.go` and `departure_cancelled_test.go`, with the recorded positions. Not verified in the
simulator.

## T81: past the hold line, never over the runway, and still "crossing"

**What happened.** Simulated O'Hare, 25 December 2026, minute 76.8. GJS4587, from 28C to the south cargo stands, was
cleared across 28R on Papa. Papa runs beside 28R, 182 metres from it, past two hold lines for it, and turns onto
Yankee, away from it. GJS4587 was never nearer 28R than 174 metres nor past its end. At 78.3 it stopped at the hold line
for 28C on Yankee, 251 metres from 28R, and stood there for the other 102 minutes. 28R was held for it all that time.
UAL321, told to line up on 28R at 79.9, never got its takeoff clearance, and nobody else was cleared to depart from it.

**Why.** Every way a crossing ended wanted the aircraft on the runway, over it, round its end, or more than 300 metres
away. One that has started is never cancelled (T77), so the hold was renewed on every report. Tower kept the aircraft,
so Ground never offered it for 28C.

**What changed.**
- `atTheNextRunway`: a crossing is also over when the aircraft has left the place it was cleared from, is more than 150
  metres from the runway, and has stopped at the hold line of another one, turned toward that one and away from the one
  it was to cross. It cannot come back without a clearance for the other. It goes back to Ground, which offers it for
  the next runway.
- A crossing held short is worked at its hold line however far from the runway that line is. The one for 28C on Yankee
  is 450 metres from the end of 28C, and beyond 300 metres nobody was cleared without calling again.

**Checked against the recordings** of eight O'Hare flights, 307 crossings: the new rule ends GJS4587's and no other.

**Left as it is.**
- One stopped anywhere else, such as in a line on Yankee behind another at that hold line, keeps the runway until it
  moves up.
- Ground offers a crossing for a hold line on a route that never goes over the runway. The simulator's diagram marks
  that piece of Papa as part of 28R's arrival area. That is Ground's to decide.

**Tests.** `next_runway_test.go`, with the recorded positions, and
`TestAnAircraftAtTheNextRunwayIsHandedBackAndClearedAcrossThat` with Ground and Tower together. Not verified in the
simulator.

## T82: kept to depart with another runway still to cross

**What happened.** Simulated O'Hare, 25 December 2026, minute 21. SKW5402 taxied at Milwaukee to 19R by Golf, Echo and
Foxtrot. Ground's route goes over 31 and then over 25R, and said to hold short of both. Tower said "cross runway three
one, hold short of runway one niner right", gave 31 back at 21.8, kept the aircraft to depart and told Ground its taxi
was over. SKW5402 stopped at the 25R hold line on Echo, 277 metres past the 31 line, as it had been told to. It called ready at
22.0 and was told to hold short of 19R, which is right there. Tower was waiting for it to come nearer and Ground was no
longer working it, so nobody cleared it over 25R. It stood for 158 minutes.

**Why.** The crossing ended at 19R because a 19R hold line lies just across 31 with no runway between
(`holdLineBeyond`). That line is on Victor, 382 metres down the runway. A full-length departure uses the one on Foxtrot,
98 metres from the threshold, and 25R is on the way there. For a parallel nobody asked what lay between.

**What changed** (`anotherToCross`, in `crossing.go`). A crossing does not end at the departure runway while a third runway
lies on the straight way to a hold line for its full length: one within 150 metres of the nearest to the threshold,
as Ground counts them. Without hold lines on the field's diagram the threshold is used. The aircraft goes back to Ground
on the far side, and Ground lends it again for the next runway. The last crossing still ends at the departure runway.

**What a pilot hears.** "Cross runway three one", without "hold short of runway one niner right", and then "contact Ground".

**Checked against the fields.** X-Plane draws 531 fields with three runways or more. Of 1,917 pairs of a hold line and a
departure runway for which the crossing ended there, 172 had a third runway on the shortest taxi. 156 of those now go
back to Ground. So do 54 that had none, at the cost of one more frequency change.

**It is older than this flight.** Ten earlier O'Hare recordings have the same clearance at Milwaukee, 20 times (SKW5402,
SKW5804, SKW5559). Ground's taxi did not name 25R then, and all 20 crossed it without a clearance and took off. Since
Ground names every runway on the route and the aircraft stops short of each, it stands there instead.

**Left as it is.** In the other 16 the taxi goes round over a third runway that is not on the straight way. Ground knows
its route and Tower does not. If the handoff said that another crossing follows, nothing would have to be judged from the
diagram, but that is a change to Ground too. It says so since T111.

**Tests.** `third_runway_test.go`, on the recorded positions. Not verified in the simulator.

## T83: nobody ever said whether the takeoff clearance was heard

**What happened.** Simulated O'Hare, 25 December 2026, minute 119.8. UAL436, lined up on 27L, was cleared for takeoff.
Its cockpit was dropped while the words were being said, so it was never reported as played or as not played. The
readback timer started again 171 times without a word, and the clearance stood. UAL436 stood on 27L for the other 60
minutes, and nobody else was cleared to take off from it. The Mac was overloaded from minute 96, but a console that is
killed or a real pilot's lost connection does the same.

**Why.** Tower waited for the result with no limit. A clearance is reminded of only once it was heard, and one not yet
heard is not said again to a pilot who does not call.

**What Tower can know.** Not whether a call is still in line, only that it has heard nothing of it. So a clearance now
says until when it may be said (`Transmission.StaleAt`). After that no result means that it was said and the report is
lost, or that it never will be said. It never means that the pilot did not hear it.

**What changed** (`result_overdue.go`).
- A takeoff, line-up or landing clearance without a result after four minutes is unresolved. It may not be said later
  than that either, so the first one never follows the second. The second has the first one's place in line.
- An aircraft that is moving is told nothing and keeps the runway. The runway is held again on every report while
  nothing is known. Before, that hold ran out after three minutes.
- A departure stopped on the runway is given its clearance again, as often as needed, once what a takeoff clearance
  needs is still so. It is never told to hold short.
- One stopped short of the runway is given it again once. After that, or at once if it could not be given now or the
  aircraft is on another frequency, it is taken back as in T80: "cancel takeoff clearance, hold position, hold short of
  runway two seven left". The runway goes back two minutes later if the aircraft is still stopped. It is not cleared
  again by itself until it has heard something. A pilot who calls is answered.
- An arrival still in the air is cleared to land again, unless there is traffic on the runway.
- A second clearance reported as not played does not give the runway back: the first may have been heard. Nor does one
  that was too late to say. The next report decides.
- A crossing may be said for two and a half minutes. T73 takes back one that does not start, heard or not, and the
  runway can go to somebody else from 3 minutes 15 on. One said after that would have been across a runway given away.

**Why four minutes.** In 18 recorded O'Hare flights Tower said 4,130 such instructions. Half had their result in 11
seconds, 99 in 100 in 58, 999 in 1,000 in 143, and the slowest in 185. The longest wait in line was 139 seconds, and
the longest from the channel to the result 56.

**Checked against the recordings.** In those 18 flights the rule acts once, on UAL436 at minute 123.8, when it was
still stopped on 27L with nothing ahead of it. No clearance that was said would have been too late.

**Left as it is.**
- A hold short, or "continue", is not said again. Neither holds a runway, and the aircraft is worked on every report
  until it is cleared. SKW4680 lost a "continue" in this flight, called again and was cleared to land. ENY3695 lost a
  hold short, called again and heard the next one. It then stood behind another aircraft to the end.
- "Contact Ground" is not either. SKW4651 lost it at Moline after crossing 13, at minute 119.8, and stood on Tower's
  frequency for the rest of the flight. It holds no runway. It is said again since T110.
- A first takeoff clearance reported as not played is still withdrawn, and the pilot has to call.
- "Go around" without a result is not said again.

**Tests.** `result_overdue_test.go`, with UAL436's recorded position, and two in `crossing_hold_test.go`. Not verified
in the simulator.

## T84: "verify readback" said after the readback

**What happened.** Simulated O'Hare, 25 December 2026, two flights together:

| | O'Hare before minute 72 | after it, when calls reached the cockpit late |
| --- | --- | --- |
| Reminders said | 26 | 84 |
| After the pilot had read back | 16 | 49 |

AAL1424 was reminded at minute 65.6, read its clearance back six seconds later, and was told "verify readback" 52 seconds after
that. A reminder says the whole clearance again, and could be said for four minutes: long enough for the clearance to have been
cancelled meanwhile.

**Why.** A reminder waited in line like any other call, and nothing looked again when it was reached. The second was decided
while the first was still in line.

**What changed** (`reminder.go`). What Departure does since P63, without its marker:
- A reminder may be said for ten seconds after it was decided. One reached later is dropped, and Tower looks again at
  once. A pilot who has read back hears nothing. Nor does one whose instruction was replaced or cancelled. One who has not
  is reminded, from the first reminder's place in line.
- One in line at a time. The next window opens when it has been said, and one that was dropped does not count toward the
  two.
- A pilot who is answering just then is waited for, as before.
- With no word of a reminder for four minutes, the next is decided without it.

**The runway does not wait for them.** An aircraft lined up that never reads that back is cleared for takeoff once two
readback windows have closed, as before, whether or not the channel had room for the reminders (`Clearance.Overdue`). Two
reminders said would have been the simpler rule. It would have held the runway for a minute longer behind a 60-second
line, and 14 takeoff clearances in the worse of the two flights were given that way.

**When things happen**, from the pilot hearing the words (H), with a reminder that takes five seconds to say:

| | Free channel, before and now | Calls wait 60 s, before | Calls wait 60 s, now |
| --- | --- | --- | --- |
| First reminder decided | H + 20 s | H + 20 s | H + 20 s |
| First reminder said | H + 20 s | H + 80 s, read back or not | from H + 80 s, if still owed |
| Second reminder decided | H + 45 s | H + 45 s | from H + 105 s |
| Second reminder said | H + 45 s | H + 105 s, read back or not | from H + 165 s, if still owed |
| Takeoff clearance after a line-up never read back | H + 45 s | H + 45 s | H + 45 s |

**With T83 and T86.** A clearance that nothing says was heard is said again from the position reports, and is never reminded
of. One that was heard is reminded of, and never said again for want of a result, even if the reminder's own result is lost.
When the first of two turns out to have played, the readback is owed from then. The second one playing too restarts that
clock. It does not start a second one, nor the count of reminders again.

**Checked against the recordings.** Of the 65 said after the readback, 60 were reached more than ten seconds after they were
decided, and would not have been said.

**Left as it is.** A readback made within the ten seconds, or in the moments the reminder is on its way to the cockpit, can
still be followed by it.
A crossing, a hold short and "give way" are not reminded of at all, as before.

**Tests.** `reminder_test.go`. Not verified in the simulator.

## T85: "cancel crossing clearance" 24 times, for a crossing never said

**What happened.** Simulated O'Hare, 25 December 2026, minutes 84 to 157, with every call reaching the cockpit late.
SKW5402 was given a crossing of 28R at 107.3. The channel was not free for it and it was never said. At 109.8 it was
cancelled because the aircraft had not started, and the cancellation was said again every two minutes to the end, 24
times. 19 of them are known to have played. None counted, and SKW5402 was not cleared across again. SKW559A had the
same from 132.9, twelve times, and UAL2771 from 84.6, thirteen times. The channel they filled is the one every other
aircraft there was waiting for.

**Why.**
- The two minutes to go counted from when the crossing was decided. An aircraft whose words were still in line "had not
  started".
- Only the result of the last cancellation counted, and the next was said after two minutes. Of 47 results in this
  flight, 8 came sooner than that. The others came after 141 to 553 seconds, 35 of the 39 as played.
- Nothing limited how long a cancellation could wait, so they gathered in line.
- With nothing heard of the cancellation, the runway went back two minutes after it. What became of the crossing itself
  was not looked at any more, although the pilot could have heard that one.

**What changed** (`crossing_heard.go`, `cancellation.go`).
- The time to go counts from when the pilot has heard the crossing, by the cockpit's report or a correct readback. Until
  then the runway is taken again as often as needed and nothing is said.
- An aircraft is not told that a crossing is cancelled for not starting while the crossing's result may still come. That
  is four and a half minutes: the two and a half in which it may be said (T83) and two for a late report. If it was not
  said, the runway goes back and it is given again. If nothing has come by then, it is cancelled out loud.
- A crossing that can no longer be given, with traffic on the runway or another aircraft ahead, is still cancelled out
  loud at once, heard or not. Tower cannot take words out of the line, and the cancellation follows them there.
- What becomes of the crossing still counts after it was cancelled. Never said, the runway goes back at once, the
  cancellation is not repeated, and the aircraft is cleared again when that has played or was dropped.
- The runway goes back only when a cancellation has played with the aircraft still stopped, or the crossing is known
  never to have played. Before, it also went back after two minutes (T73).
- Hearing any one of the cancellations is having heard it. One may wait four minutes for the channel. It is said again
  when it did not play, or after six minutes without a result, in the first one's place in line. So only one is ever in
  line.
- A crossing said a second time because the pilot asked again, or read it back wrong, is remembered as well. The first
  not having played does not give the runway back while the other may.
- A cancelled takeoff or line up (T80) counts results and is said again in the same way. When its runway goes back is as
  it was.

**An aircraft that stands at the line, by when the result of its crossing comes:**

| Result | Before | Now |
| --- | --- | --- |
| played, after 5 s | cancelled about 2:30 after the crossing | the same |
| played, after 100 s | cancelled at 2:30, 50 seconds after hearing it | cancelled two to three minutes after hearing it |
| played, after 150 s | cancelled at 2:30, as it hears it | cancelled two to three minutes after hearing it |
| played, after 500 s | cancelled at 2:30, and the runway given back at 4:30 | cancelled at 4:30. The runway is kept until that has played |
| not said, known after 500 s | the same | cancelled at 4:30. At 500 s the runway goes back, and it is cleared again |
| never | the same, and "cancel" every two minutes | cancelled at 4:30, and again every six minutes until one has played. The runway is kept until then |

One that goes is watched across whenever that is, as before. How the pilot answers makes no difference: the report that
the words played decides, or a correct readback by voice or by menu if that comes first.

**What a pilot hears.** "Cancel crossing clearance" no longer comes a few seconds after "cross runway", nor every two
minutes. It uses the same words.

**In the recorded flight.** SKW5402's crossing was known to be unsaid after 263 seconds and SKW559A's after 171, so
neither would have been cancelled. UAL2771's was cancelled for traffic on the runway. The runway would have gone back at
89.7 instead of 86.6, and the cancellation that played at 91.4 would have counted instead of the one at 109.2.

**Left as it is.**
- An aircraft that heard its crossing, stands there and cannot be told, because its radio is on another channel, keeps
  the runway. Before, others got it after two minutes. The runway goes back when it has heard the cancellation back on
  this channel, has crossed, has taxied more than 300 metres from the runway, or ends its flight, and two minutes after
  its last position report. Sent here by Ground again, it is told as soon as it is on this channel. In the last two
  flights nobody was off the channel when a crossing was cancelled. JIA5580 and DAL1567 left it for about a minute after
  hearing theirs, and came back.
- The runway of a cancelled takeoff still goes back after two minutes without a word of it having been heard.
- A transmission can be reported as not played and then as played. In the last two flights that is 72 of 13,600, or the
  other way about. Reported first as not played, the crossing is withdrawn. That is not Tower's to fix.

**Tests.** `crossing_heard_test.go`, and `TestADepartureCancellationHeardLateIsHeard`. Not verified in the simulator.

## T86: cleared again as the first clearance was being heard

**What happened.** The same flight as T85. After minute 82 Tower gave 17 takeoff and line-up clearances again because
nothing had said whether they were heard (T83). In 9 cases the one before had not been said. In 7 it had, and its
result came up to 75 seconds after the next was decided. The last one has no result in the recording. UAL1357 was given
its takeoff clearance again at 86.6 as the one before had just played. It was in the air at 87.7, and heard
"cleared for takeoff" once more at 88.1.

**Why.** The clearance could be said for four minutes, and was given again after the same four minutes. One said near
the end of that had no time to be reported. Once it was given again, the first one's result was not looked at.

**What changed** (`result_overdue.go`).
- A clearance is still dropped when it has not been said after four minutes, and is given again at once when that is
  reported. With no result at all it is given again, or taken back, after six minutes instead of four.
- The result of an earlier one still counts. If it played, the pilot has the clearance: it is not given a third time,
  and the later one not being said changes nothing.
- A clearance the pilot has heard or read back is not withdrawn when a second result says that it did not play.

**In the recorded flight.** None of those 7 would have been said again. Of the 9 not said, 5 would have been given again
when that was known, up to 75 seconds later than they were, and 4 after six minutes.

**Left as it is.**
- A clearance given again cannot be taken out of the line when the first one's result comes, or when the aircraft is in
  the air. It is dropped after four minutes. Taking it out would need a change to the transmission worker.
- When the result is truly lost, as UAL436's was (T83), the runway waits two minutes longer.
- A second clearance reported as not played while nothing is known of the first is given again as before.

**Tests.** `TestAClearancePlayedAtTheLastMomentIsNotSaidAgain`, `TestAnEarlierClearanceThatPlayedLateIsHeard` and
`TestAClearanceThatPlayedIsNotWithdrawnByASecondResult`, in `result_overdue_test.go`. Not verified in the simulator.

## T87: Tower remembered when it had said a clearance the pilot had heard

**What happened.** Found by the dead-end exploration, as G114 (`docs/ground.md`). Tower kept when a clearance or a
crossing was said (T83, T85) after the pilot had heard it, when that decides nothing any more. Every such time multiplies
the states the exploration has to search.

**What changed** (`forgetWhenHeard`). `SaidAt` and `OwedSince` go when the clearance has been heard, by the cockpit's
report or a readback. They are only read while it has not. One said again brings its own. Nothing that Tower decides or
says is different.

**Tests.** `TestAClearanceSaidAgainAfterItWasHeardIsWaitedForAnew` and
`TestACrossingGivenAgainAfterOneWasHeardIsWaitedForAnew`. Not verified in the simulator.

## T88: every transmission of a clearance never known to be heard was remembered

**What happened.** Found reading the code for T87. An aircraft on the runway with a takeoff clearance or a line up that
nothing says was heard is told again every six minutes for as long as that lasts (T83, T86). Tower kept every one of
those transmissions, and counted them in a number that goes back to zero after 255, which takes a day. At zero, one
reported as not played would have given the runway back under the aircraft. The cancellations of a crossing, a takeoff or a line up (T85) were
kept the same way.

A pilot who asks again for a takeoff clearance or a line up that they already have is told it again. That transmission was
not remembered. If it played and the first did not, Tower took the clearance back and gave the runway to others, with the
pilot having just heard "cleared for takeoff". The same went for a crossing asked for again in words that were taken for a
departure request.

**What changed** (`result_overdue.go`, `cancellation.go`, `departure.go`).
- Tower still says it every six minutes to an aircraft on the runway. A silent aircraft there is worse than one call in
  six minutes.
- It remembers the last three transmissions of a clearance, and of a cancellation. The slowest result recorded came 553
  seconds after its words were decided, before the third. An older one is ignored: it neither confirms anything nor gives
  a runway back.
- The count stops at the limit it is compared with.
- A clearance said again because the pilot asked is remembered until one has been heard. Hearing either is having heard
  it. The first not having played changes nothing while the second may. With the second not played, the runway stays
  theirs and the next report says the clearance again or takes it back, as for one said twice (T83).
- With no result, the six minutes count from when the pilot asked, so that one is not still in line when the next is said.

**What a pilot hears.** The same words. A pilot who asked again is no longer left with a clearance that Tower has taken
back without saying so.

**Left as it is.**
- Every transmission of a crossing not yet cancelled is remembered, because "none of them played" gives its runway back.
  They are added only when the pilot asks or reads back wrong.
- "Say your clearance", answered with "you have ..." (`answer.go`), is not counted as having heard the clearance.

**Tests.** `TestOnTheRunwayTheLastThreeTransmissionsAreRemembered`, `TestAClearanceHeardWhenAskedForAgainIsHeard`,
`TestAClearanceAskedForAgainAndNeverPlayedIsSaidAgain`, `TestAClearanceAskedForAgainIsWaitedForFromThen` and
`TestTheLastThreeCancellationsOfACrossingAreRemembered`. `TestARunwayBeingCrossedIsNeverATakeoffRunway` covers the
crossing. Not verified in the simulator.

## T89: two runways that cross, each cleared as if it were alone

**What was wrong.** Found by reading the code, before a simulated flight at Miami. 12/30 crosses 09/27 there, and Tower
kept the two apart only while an aircraft was within 75 metres of both. It cleared a takeoff on 27 with an arrival a mile
and a half out on 30, arrivals to 09 and 12 at the same time, and a takeoff on 27 with an aircraft rolling toward the
crossing on 12.

**Why.** The runway authority had one hold for each pavement and nothing for the place where two meet. Traffic on the
final was looked for only on the runway's own.

**Where they cross**, from the ends in the simulator's `apt.dat`:

| Runway | From one end | From the other |
| --- | --- | --- |
| 09/27 | 3,559 m from 09 | 404 m from 27 |
| 12/30 | 2,641 m from 12 | 212 m from 30, before its displaced landing threshold (287 m) |

**The rule.** FAA JO 7110.65 3-9-8 b: "Separate departing aircraft from another aircraft using an intersecting runway by
ensuring that the departure does not begin takeoff roll until one of the following exists: 1. The preceding aircraft has
departed and passed the intersection or is turning to avert any conflict. 2. A preceding arriving aircraft: (a) Is clear
of the landing runway, or (b) Has completed landing roll and acknowledged the instruction to hold short of the
intersection, or (c) Has completed landing roll and acknowledged the instruction to exit the runway prior to
intersection, or (d) Has completed landing roll and is observed turning at an exit point prior to the intersection, or
(e) Has passed the intersection." The third condition, land and hold short, is not used.

3-10-4 b: "Separate an arriving aircraft using one runway from another aircraft using an intersecting runway [...] by
ensuring that the arriving aircraft does not cross the landing threshold or flight path of the other aircraft until one
of the following conditions exists: 1. The preceding aircraft has departed and passed the intersection/flight path or is
airborne and turning to avert any conflict. 2. A preceding arriving aircraft is clear of the landing runway, completed
landing roll and will hold short of the intersection/flight path, or has passed the intersection/flight path."

**What changed** (`crossing_runways.go`).
- The crossing of two runways has a hold of its own in the runway authority, so two consoles agree on it.
- A departure takes it with its takeoff clearance, and keeps it until it has passed the crossing or is airborne. It is
  not cleared with an arrival on the other runway's final so near that the arrival would be sent around: at least three
  miles, and more where the crossing is far down the roll.
- An arrival takes it at three miles. Cleared to land farther out as before, it does not stop a departure until then.
  Still without it at one mile, it is sent around, as for its own runway. Inside three miles it is not cleared to land
  without it.
- An arrival gives it back as soon as it is over the edge of its runway, is turned 20 degrees from it below 40 knots, or
  has passed the crossing. One slowing down straight ahead, or stopped short of the crossing, keeps it: no hold short
  was said to it, and there is no land and hold short here.
- Traffic nobody here cleared is seen when it is on the other runway at 40 knots or more, or low over it, and has the
  crossing ahead of it. An aircraft lined up or taxiing there is not taken to be going.
- Nothing is taken back from a departure for this, but for a mayday, which asks for the runway as in T54.
- An aircraft takes every crossing on its runway or none, and takes them before the runway, so no two wait for each other.
- Where the diagram does not give two ends for both runways, everything is as before.

**What a pilot hears.** No new words. "Hold short of runway two seven, landing traffic", "line up and wait", "continue,
landing traffic" and "go around, traffic departing" can now be for traffic on the crossing runway, which is not named.

**What it costs at Miami.** An arrival to 12 has to be some three miles behind or ahead of one to 09. Nobody arranges
that: Approach spaces each final by itself. In a simple model of two such streams, with 5 miles between arrivals on each,
45% are sent around, and the two runways together land 31 an hour, against 28 for one of them alone. Deciding at the
threshold instead of at one mile would still send 37% around, so most of it is the paragraph and not the way it is done
here. With 6 miles on each and the two alternating nobody is, and 47 land. Departures from 27 go between arrivals
to 30 that are about four miles apart or more.

**Other fields.** O'Hare's 4R/22L crosses no runway; only the lines beyond its ends do. 4L/22R crosses 9C/27C and
9R/27L, and was not used in the last simulated flight. Its other runways are held for nothing new. Ottawa's 14/32 and
07/25 do cross, 2,054 metres from 14 and 575 from 07, and wait for each other when both are in use. 04/22 crosses
neither.

**Left as it is.**
- Spacing arrivals to runways that cross is Approach's.
- Runways that do not cross but whose paths do (3-9-9), such as 22L at O'Hare under the final to 28R. Finals: T104.
- Wake turbulence behind an aircraft on a crossing runway (3-9-8 c, 3-10-4 c), and telling each about the other
  (3-9-8 a, 3-10-4 a).
- A departure cleared for takeoff that stands there keeps the crossing, and arrivals to the other runway go around.

**Tests.** `crossing_runways_test.go`, on Miami's runways. Not verified in the simulator.

## T90: cleared across from behind another, on the taxiway beside the runway

**What happened.** Simulated O'Hare, 26 December 2026 (kord/22). Arrivals going to the north side stood in line on
Echo, beside 27C, to cross it at Foxtrot Foxtrot. ENY3413 was told "cross runway two seven center" at minutes 101.5 and
107.3 with AAL2644 stopped 66 metres in front of it, and SKW5105 at 147.4 and 158.4 with AAL423 65 metres in front.
Neither could move. Each time 27C was held for 2.7 to 2.8 minutes, 11 in all, until the crossing was cancelled. Three
arrivals flew to the threshold with no landing clearance meanwhile and went around: GJS4554, SKW5402 and SKW6017.

**Why.** T72 tells the line by distance from the runway, and on a taxiway beside it everybody is as far away as
everybody else: 168.4 and 168.1 metres. The rule for that taxiway covers only aircraft heading for the end departures
start from. These were heading the other way.

**What changed** (`queuedToCross`). One on the way to the hold line, as the field's diagram has it, is ahead too, as
T80 has it for a departure, but still only within 150 metres. With no diagram, or no hold line for this runway within
450 metres of taxiing, distance decides as before.

**Two are never behind each other.** Which way a stopped aircraft faces is not on the picture, so the one behind another
cannot see that the other is not coming toward it. The new rule therefore counts one ahead only if, whichever way that
one faces, it could not be waiting for this one. If it could, the diagram does not say who is first, and it is decided
as before. In two cases the older rule for the taxiway beside the runway gives way, where both would have waited: the
other is behind by distance, or this one faces away from every hold line near by and the other comes toward it.

**Checked against the recordings.** On the positions at all 245 crossings Tower gave at O'Hare in kord/18 to 22, the
rule holds those four and no other. With aircraft put at random on O'Hare's taxiways, no two waited for each other.

**Left as it is.**
- Two crossing aircraft that could each be going to a hold line past the other are told apart as before, by distance.
- An arrival told to continue is not sent around when the runway is only held for another. It is told nothing up to the
  threshold. That is what the three above met.
- Arrivals still get the runway before those waiting to cross.

**Tests.** `crossing_line_test.go`, on the recorded positions, and `TestNoTwoCrossingAircraftAreBehindEachOther`. Not
verified in the simulator.

## T92: to the threshold with no landing clearance, and nothing said

**What happened.** Simulated O'Hare, kord/18 to 22. Nine arrivals told to continue came inside a mile with 27C, 27R or
28C kept from them by another aircraft that was not on it, and went around by themselves. Tower had said nothing, or
"cleared to land" ten seconds before the threshold.

| What kept the runway | Arrivals |
| --- | --- |
| A crossing that had not started (T90) | GJS4554, SKW5402, SKW6017 (kord/22) |
| A departure told to line up | SKW4739 (19), ENY3398 (22) |
| The arrival ahead, off the runway and still taxiing clear | AAL2644 (20), SKW5708 and UAL2638 (21), SKW5844 (22) |

**Why.** An arrival told to continue was sent around only for an aircraft on the pavement, or for one too close on the
final. T75 found this and left it, because the departure lined up waits for the arrival while the arrival waits for the
departure, and it was not decided which should go. That no longer holds. The arrival cannot land without a clearance,
so it goes around in any case, and the departure can go when it has. Saying so early is all that is left to choose.

**The rule.** FAA JO 7110.65 3-10-3 has the arrival not cross the threshold until the other aircraft is clear. Nothing
there names a point to send it around, so it is a mile, as it is for a runway with an aircraft on it (`goAroundMeters`).

**What changed** (`uncleared.go`). An arrival on the final and told to continue is sent around at a mile when the runway
or the line-up spot is held for another, or an arrival ahead is still landing. It is given until three quarters of a
mile when the runway may still come free:
- the aircraft that has it is taxiing away from it, or is airborne;
- the arrival ahead is climbing, or has just been sent around, so that two level with each other do not both go at once;
- the traffic was not seen lately, or the runway authority does not answer.

Three quarters of a mile is some 230 feet up. SKW6198 was cleared 0.77 miles out and landed. The four cleared nearer
than that went around before they had heard it.

An aircraft in an emergency is not sent around for any of this. Nor is one near the runway and not on the final, as on
a downwind. One sent around on an earlier approach can be sent around again, also where no Approach hands it back, and
that is so for an aircraft on the runway too.

**What a pilot hears.** No new words: "go around, traffic crossing. Go around.", or "traffic departing" or "landing
traffic". For traffic not seen lately no reason is given.

**Checked against the recordings.** In the five flights this adds nine go-arounds, those above: five at a mile and four
at three quarters. None had a clearance it could use, and none landed. No arrival that landed is sent around. T90 takes
away the three for crossings.

**Left as it is.**
- The four behind an arrival taxiing clear had an empty runway in front of them. It is held until that aircraft is 150
  metres away. Clearing them then, as 3-10-6 allows, would have landed them.
- An arrival on another channel cannot be told. Nor is anything said where the field's runways are not known.
- An aircraft in an emergency can still be sent around for one on the runway, or on a runway that crosses it.

**Tests.** `uncleared_test.go`. Not verified in the simulator.

## T93: cleared for takeoff, read back, and it never moved

**What happened.** The live console at Miami, 27 December 2026 (issue #1644). AAL1445 was cleared for takeoff on 08R at
03:21:00, read it back and stood there until 03:56. No simulated departure left in those 35 minutes. Why it did not go is the
simulated pilot's side of it. A real pilot who does not go blocks the runway in the same way.

**Why.** T83 acts on a clearance nobody is known to have heard, and T80 on an aircraft stopped behind another. One that was
heard, with nothing in the way, stood for ever. Its hold on the runway even ran out after three minutes, with the pilot
still cleared.

**The rule.** FAA JO 7110.65 3-9-11: "Cancel a previously issued clearance for takeoff and inform the pilot of the reason if
circumstances require. Once an aircraft has started takeoff roll, cancel the takeoff clearance only for the purpose of
safety." 3-9-4, of an aircraft in position: it "should not be in LUAW status for more than 90 seconds without additional
instructions", and those are "CONTINUE HOLDING, or TAXI OFF THE RUNWAY". The order gives no time for one that is cleared and
does not go, nor words to ask it. The 90 seconds are borrowed from 3-9-4, and the question is ours. 3-9-5 lets a clearance be
given before the runway is free if it will be free when the roll starts. It says nothing of one that does not start.

**What changed** (`departure_standing.go`).

| Stopped for, having heard the clearance | What Tower does |
| --- | --- |
| 90 seconds | "you are cleared for takeoff runway two seven left, say intentions", if it could still be cleared now |
| 90 seconds, with an arrival on the final | takes the clearance back at once, "landing traffic" |
| 90 seconds after hearing the question | takes the clearance back |
| the pilot has spoken meanwhile | 90 seconds more, once |

- Any movement, onto the runway or down it, starts the time again and nothing is said.
- Each of the two may be said for ten seconds after it was decided. An aircraft that begins to roll while the words wait in
  line does not hear them, and goes to Departure as usual. One still standing is told from the first one's place in line.
- On the runway the words are "cancel takeoff clearance, exit runway two seven left, advise when ready". Short of it they are
  "cancel takeoff clearance, hold position, hold short of runway two seven left, advise when ready".
- It is not cleared again until the pilot calls. "Ready for departure" is the call expected then, on the panel too. On the
  runway it is answered with a new clearance, or with "exit runway" again if there is traffic.
- Short of the runway, the runway goes back when the pilot has heard the cancellation and is still stopped. T80 also gives it
  back after two minutes without that. Here the pilot had heard that they were cleared, so nobody else gets it before.
- On the runway, the aircraft keeps it until it has left, told to exit every six minutes. The hold on it has the purpose
  `blocked`, so the runway authority says who is in the way and that it is not a departure about to go.

**Checked against the recordings.** O'Hare flights kord/18 to 22: 505 takeoff clearances were heard and 501 departures went.
The longest any of those stood after hearing it was 24 seconds, the next longest 12, and the slowest was at 40 knots after 73
seconds. None would have been asked. Of the four that did not go, UAL751, UAL321 and UAL2297 stood behind others for over an
hour, before T80, and would now hear T80's words. T80 took SKW5261's back after 19 seconds. No recording has a case like
AAL1445's: that one is a test.

**Left as it is.**
- The simulated pilot has no way to taxi off a runway. It holds position, calls ready, and is cleared again.
- The field goes on giving a runway blocked this way to new arrivals and departures. `runwayinuse` counts only an aircraft
  that has been at speed on it. It could count a stand of three minutes, or read the `blocked` hold.
- An aircraft that keeps creeping is never asked. Nor is one lined up and waiting, heard, that does not enter the runway.
- One at the hold line that never calls again stays in the way of those behind it.
- What a pilot answers to "say intentions" gets the answer any other call gets, and 90 seconds, once.
- An aircraft that is on another channel when the clearance is taken back keeps the runway until it has been told.

**Afterwards.** The dead-end search did not end on its takeoff leg with this in (27 December 2026), and showed three faults.
- Each word from the pilot gave 90 seconds more, without end, so one who went on talking and did not go kept the runway
  until there was an arrival. It is given once now.
- Until the pilot had heard the cancellation, the panel offered "clear of runway" to a departure at the hold line, and
  that call sent it to Ground. It offers "ready for departure" now, also for the clearances T80 and T83 take back.
- One that heard neither the cancellation nor the clearance after it, and took off on the first, was taken for an arrival
  and stayed with Tower. It is sent to Departure now.

The search also counted the pilot's turns kept in `standing` as they were, not as how far back they are. That is why it
never ended, and `test/exploration/key.go` now lists the field with the others like it. Its pilot also took off after being
told "cancel takeoff clearance"; now it does not.

**Tests.** `departure_standing_test.go`. Not verified in the simulator.

## T91: two departures off different runways, sent across each other

**What happened.** Simulated O'Hare, 26 December 2026 (kord/22). AAL1994 was cleared off 22L at minute 103.27, to go west
once in the air. AAL1670 was cleared off 27L 40 seconds later, to go south. Both left the ground at 105.0 and they met
two minutes later, 0.05 miles and 44 feet apart. AAL461 off 27L and AAL463 off 28R, cleared 15 seconds apart, were given
headings 255 and 295, toward each other, and passed at 0.03 miles and 163 feet half a minute after take-off. Nine such
pairs came within 0.7 miles and 1,000 feet in the four minutes after take-off.

**Why.** Tower compared a departure with aircraft in the air within two miles of its own centreline, and with nothing
else. In all nine pairs the first aircraft was still on the ground when the second was cleared: AAL1994 was taxiing to
its runway. Looking at aircraft in the air alone would have caught none of them.

**The rule.** FAA JO 7110.65 5-8-3: "Separate aircraft departing from the same airport/heliport/vertiport or adjacent
airports/heliports/vertiports in accordance with the following minima provided radar identification with the aircraft will
be established within 1 mile of the takeoff runway end/helipad/vertipad and courses will diverge by at least the minimum
required, as stated below." a: "Between successive departures from the same runway/helipad/vertipad or parallel
runways/takeoff courses separated by less than 2,500 feet- 1 mile if courses diverge by 15 degrees or more immediately
after departure." b: "Between simultaneous departures departing in the same direction from parallel runways/takeoff
courses, authorize simultaneous takeoffs if the centerlines/takeoff courses are separated by at least 2,500 feet and
courses diverge by 15 degrees or more immediately after departure." For diverging runways: "Nonintersecting runways.
Authorize simultaneous takeoffs if runways diverge by 15 degrees or more", and "Intersecting runways and/or takeoff
courses that diverge by 15 degrees or more. Authorize takeoff of a succeeding aircraft when the preceding aircraft has
passed the point of runway and/or takeoff course intersection." 5-8-4 and 5-8-5 are about a departure and an arrival, and
are not used here.

The runways of AAL1994 and AAL1670 diverge by 50 degrees. Their courses, once each had turned, did not.

**What changed** (`departure_paths.go`).
- Before a takeoff clearance Tower draws the course of the aircraft and of each departure off another runway: the runway
  to four hundred feet, then the procedure on the strip, or straight to the first fix of the route. One given a heading
  is drawn both on that heading and turning to its route after two miles. The first eight miles are compared.
- Where two courses cross and the aircraft would be there within 70 seconds of each other, the second waits. That is
  three miles, and what the times are uncertain by. Courses that do not cross never hold anybody.
- Parallel runways less than 2,500 feet apart are one runway: the second is not cleared while the first is on the ground.
  In the air, the distance on one runway applies as before. 08L and 08R at Miami are such a pair.
- A departure is noted in the runway authority from its takeoff clearance until a minute after it is in the air, with its
  heading, so that another console sees it before it moves.
- An aircraft waits only for others that already have their clearance. While it waits it has the next turn, and nobody
  whose course would cross its own is cleared in front of it. One that has something else to wait for, such as an arrival,
  loses the turn after 20 seconds.
- One that has its clearance and does not go is waited for until it has heard that the clearance is taken back (T93). One
  still standing on the runway after that stops nobody off another runway. Cleared again, it is noted again. One that never
  hears it, on another channel, stops being waited for three minutes after the clearance is taken back.
- Where nothing says that the clearance was heard (T86) and the aircraft stands, it is not given again in front of one that
  has the turn. It is not waited for any longer either. If it did hear and begins to move, it is waited for again.

**What a pilot hears.** No new words. "Line up and wait" can now be for a departure off another runway, which is not named.

**What it costs.** Every take-off of the recordings put through the new rule again, later ones moved with it:

| Recording | Take-offs | Waited | Median, 90%, longest wait | Later in all, mean of every take-off | Within 0.7 NM and 1,000 ft |
| --- | --- | --- | --- | --- | --- |
| O'Hare, kord/22 | 164 | 42 | 35, 67, 129 s | 73, 38 s | 9 to 0 |
| O'Hare, kord/20 | 102 | 17 | 47, 63, 81 s | 34, 27 s | 0 to 0 |
| Los Angeles, klax/4, 6 and 9 | 263 | 0 | | 0 | 0 to 0 |
| Ottawa, 9 December, six banks | 60 | 0 | | 0 | 0 to 0 |

The recorded aircraft keep the vectors Departure gave them then, so the last column is an estimate. O'Hare has no
published departure procedure here for the runways it uses, so its aircraft turn to their first fix as soon as they can,
and many turn across each other. Los Angeles' and Ottawa's procedures do not.

**Generated departures.** The same flights with their order on each runway shuffled, 40 streams each, on seeds not used
to choose the change:

| | Take-offs | Waited | Longest wait | Mean of every take-off | Within 0.7 NM and 1,000 ft |
| --- | --- | --- | --- | --- | --- |
| kord/22 | 6,560 | 1,691 | 167 s | 30 s | 165 to 34 |
| kord/20 | 4,080 | 1,199 | 271 s | 39 s | 102 to 30 |
| klax/6 | 3,720 | 45 | 69 s | 0 s | 1 to 1 |
| kord/22, a fifth closer together | 6,560 | 2,739 | 345 s | 68 s | 222 to 59 |

Everyone went. Without the turn the longest wait was 273 seconds instead of 159 on twelve streams of kord/22.

**Tried and left out.**
- Waiting until the first aircraft is past the crossing, whenever that is: 59 of 164 waited, up to 467 seconds, and the
  mean take-off was 218 seconds later.
- Comparing a heading only as given, which leaves AAL1670 and AAL1994 together, or only with its turn to the route, which
  put UAL2802 and ENY3695 within half a mile.

**Left as it is.**
- Straight out off parallels 2,500 feet and more apart is not held for one still on the ground, although 5-8-3 b asks for 15 degrees. Closed by T102.
- UAL530 off 22L and AAL2731 off 28R (0.92 miles) are still cleared together. Their courses do not cross within eight
  miles, and Departure turned one toward the other.
- Tower still chooses a diverging heading by the aircraft ahead alone. Two that cross now wait. A heading clear of the
  other runway's departures would save some of the waits.
- Departures against arrivals to another runway, and wake turbulence where courses cross.
- One on the runway that lost its clearance (T93) and calls ready while another crosses its course is told to exit, as for
  other traffic, and has to call again.

**Tests.** `departure_paths_test.go`. Not verified in the simulator.

## T94: two taxiways meet at the runway, and the one behind was cleared first

**What happened.** Simulated Miami, 27 December 2026 (kmia/1). Mike, along 08R from the east, and Quebec, from the south,
each have a hold line for 08R, 42 metres apart, and one way onto the runway. An aircraft first on Quebec has to pass the one
first on Mike. Four times the one on Quebec called first and was cleared, and could not move:

| Cleared on Quebec | Standing on Mike | Cleared, and taken back (minutes) | Took off |
| --- | --- | --- | --- |
| DAL2428 | DAL1211 | 12.5 to 15.7 | 20 |
| AAL1868 | AAL1018 | 66.9 to 70.2 | 81 |
| UAL2417 | LXJ462 | 88.2 to 91.5 | |
| UAL2417 | AAL1557 | 96.4 to 99.7 | 106 |

The one on Mike was told "hold short, traffic departing" for it. AAL1445 on the live console (T93, issue #1644) probably
stood there for the same reason, but its surroundings were not recorded.

**Why.** T78 lets go of one stopped at the hold line of another entry unless it is off this one's nose, or within 20 metres
of the straight way to where the runway begins. The one on Mike is 40 metres from that. It is 16 from the way straight
onto the runway. T80 looked only along the taxiway to the hold line, so T93 had to take the clearance back, three minutes later.

**What changed.**
- `onTheWayOut`: the way straight onto the runway from the hold line counts too. The one standing there goes first, whoever
  called first and whether or not it has called. The other is cleared when it has gone, without calling again.
- `inTheWayOut`: if one stops there after the other was cleared, T80 takes the clearance back at once.
- `keepPlace`: a departure that lost its takeoff clearance is not told to line up (T80), so each later one that could be went
  in front of it. When it is next it now keeps the line-up spot while it waits for the runway. It gives the spot back when
  another stands in front of it, which would otherwise wait for it, and when an arrival is within six miles.

**Two are never behind each other.** The one ahead has to be five metres nearer the runway.

**What a pilot hears.** No new words. The one behind hears "hold short of runway zero eight right, traffic departing".

**Checked against the recordings.** On the recorded positions the rule holds the clearances above and DAL2428's "line up and
wait" before the first, and no other of the 78 at Miami. At O'Hare, kord/18 to 22, it changes none of 865 takeoff and
line-up clearances and none of 263 crossings.

**Left as it is.**
- The one on Quebec waits for everybody who reaches the line on Mike before it can go. With a steady stream on Mike that is
  long. Tower has no way to stop the next one short of the line.
- One on Mike that never calls, or waits there for something else, holds the one on Quebec, as in T80. A pilot could go round
  by Mike one, and the diagram shows that way. It is not looked at.
- The simulated pilot stops for anything within 25 metres of its way, and this counts 20. UAL2744 (T78) was at 23, and has to
  be let go of.

**Tests.** `meeting_entries_test.go`, on the recorded positions. Not verified in the simulator.

## T95: cleared across toward an arrival turning off the other runway

**What happened.** Simulated Miami, 27 December 2026 (kmia/1). At minute 77.1 ENY3640 was told "cross runway zero eight
right". The crossing ends on Lima niner, and AAL2591 was turning off 08L onto it at 15 knots, 240 metres from the hold
line. AAL2591 stopped there half a minute later. ENY3640 had not moved, for another reason (T96), and its crossing was
cancelled at minute 78.5. Had it gone, the two would have met nose to nose with its tail on 08R.

**Why.** Tower looked for an aircraft standing beyond the runway (`noRoomBeyond`), not for one on its way there.

**What changed** (`comingToTheFarLine`). A crossing is not given while an arrival is turning off another runway toward the
far hold line: at the edge of that runway or on it, at 30 knots or less, within 300 metres of the line and heading within
60 degrees of it. The first call is answered "traffic on the far side", as for one standing there.

**Safe because** it only makes a crossing wait. The arrival has gone by or stopped within a minute, and one that stopped is
seen as before. Traffic on a taxiway beyond the runway does not count, so a busy one holds nobody. For N74VZ's place it is so in 49
of 719 pictures ten seconds apart. A crossing not begun after a minute is cancelled for it, as it is for no room.

**Left as it is.** An arrival faster than 30 knots, or still in the air, may turn off there too.

**Tests.** `TestACrossingWaitsForAnArrivalTurningOffTowardIt`, on the recorded positions. Not verified in the simulator.

## T96: cleared across from behind one stopped at the hold line

**What happened.** Simulated Miami, 27 December 2026 (kmia/1). N74VZ stood at the hold line of 08R on Mike niner from minute
73.7. ENY3640 stood 54 metres behind it on Mike, and at minute 77.1 was the one told to cross. It could not move, and 08R was held
for it for a minute and a half.

**Why.** On the taxiway beside a runway one is ahead only if it could not itself be waiting for this one, whichever way it
faces (T90). Facing south, N74VZ could have been.

**What changed** (`firstAtTheLine`). One stopped within 20 metres of the hold line this one is on its way to is ahead, whichever
way it faces along its taxiway: this one cannot get past it. It is not counted where it would itself be told to wait for this
one, by distance or beside the runway.

**Safe because** it only makes the one behind wait. Two aircraft were put on every pair of places by 08R at Miami, 27C at
O'Hare and 24L at Los Angeles, 18,451 pairs, and no two waited for each other.

**Left as it is.** N74VZ and ENY3640 never crossed in the 106 minutes left. After minute 77 the way was free five
times for N74VZ, for 10 to 80 seconds, and each time 08R belonged to a departure or to another crossing. After minute 98.8
somebody was always on the runway or standing beyond it. This change does not give a crossing a turn between departures.

**Tests.** `TestACrossingWaitsForOneStoppedAtTheHoldLine`, on the recorded positions, and
`TestNoTwoCrossingAircraftAreBehindEachOther`. Not verified in the simulator.

## T97: a crossing waited fourteen minutes while seven departures went

**What happened.** Simulated Miami, 27 December 2026 (kmia/1). AAL2560 asked to cross 08R at minute 102.9 and was told to at
116.7. AAL1240 waited 11 minutes before it, and AAL2543 and AAL1593 ten and seven. Each departure lined up as the one before
rolled, then stood on the runway for up to a minute, so there was "traffic on the runway" nearly all the time.

**What changed** (`crossing_turn.go`). The first in line to cross that has been refused for five minutes has a turn. For three
minutes at most no other departure is lined up or cleared for takeoff on that runway, and the crossing is given when the
runway is free.

- A departure already lined up, cleared or on the pavement goes first, and nothing is taken back from it. One in an
  emergency does not wait.
- Arrivals are not touched: whether a crossing should have a turn before them is not decided.
- There is a turn only while the use of the runway is all that prevents the crossing. With an arrival inside three miles or
  the runway given to one, somebody ahead in the line, no room beyond or an arrival turning off toward it (T95), departures
  go. N74VZ would have stopped them for a hundred minutes otherwise.
- A turn not used is over, and the five minutes begin again. The next turn on a runway begins six minutes after the last one
  did, whoever's it is, so departures go in between.

The turn is a lease of 15 seconds in the runway authority, renewed on the aircraft's reports. It is gone when the crossing is
given or when the aircraft leaves the frequency or the line. No flight reads another's state.

**What a pilot hears.** "Hold short of runway zero eight right, traffic crossing", in words Tower already had. A departure
told so is lined up or cleared without calling again.

**Why three minutes.** The rule put through the recorded positions, with the departures it holds taken out of the picture. It is
an estimate: the others would be somewhere else.

| Longest turn, Miami 08R | Turns | Crossings given | Departures later | In all | Longest |
| --- | --- | --- | --- | --- | --- |
| 2 min | 6 | 0 | 4 of 48 | 5 min | 115 s |
| 2.5 min | 4 | 2 | 5 | 13 min | 200 s |
| 3 min | 3 | 3 | 11 | 11 min | 103 s |
| 4 min | 3 | 3 | 11 | 11 min | 103 s |

A departure lined up just before the turn begins goes first, and from its first clearance to airborne takes 1.6 minutes, 2.5 for
one in ten. In two minutes the turn was over before the runway was free. With three AAL2560 crosses 7 minutes sooner and AAL1240
3.5, and N74VZ, which never crossed, at minute 92.

At O'Hare (kord/22) nothing changes. The six that waited over five minutes at 27C waited for arrivals, and no departure
used that runway.

**Left as it is.** A departure that is cleared and does not go (UAL2417, twice) uses up a turn. One stopped on the runway for
good gives a crossing turns that are never used, which cost nothing there.

**Tests.** `crossing_turn_test.go`. Not verified in the simulator, nor by the dead-end search.

## T98: "turn left" with a takeoff clearance was sent with no direction

A takeoff clearance with a heading sent "right" with a right turn, and nothing with a left one, so an aircraft the console
flies turned to it the shorter way. Found with Approach's A127.

**What changed.** The words and the element ask the heading for its side (`initialHeading.turn`), and left is sent as right is.
The words are the same.

**On the recordings.** 56 left turns in kord/22 were sent without it, and none in kmia/1. None was flown the other way: a
diverging heading is less than half a circle from the runway's.

**Tests.** Every scenario (`test/scenario/elements.go`). Not verified in the simulator.

## T99: cleared across from behind another, 500 metres from the runway

**What happened.** Simulated Denver, 28 December 2026 (kden/3). Arrivals cross 34R on Whiskey Bravo, which goes round the end of
the runway. Its hold line is 440 metres before the end. SWA1645 stood at the line from minute 88, still with Ground. SKW420X stopped 63
metres behind it, called Tower at 89.4, and was told "cross runway three four right". It could not move, and the crossing was
cancelled at 92.0. SWA3428, behind SKW420X, was told the same at 151.5.

**Why.** Who is ahead was asked only of an aircraft within 450 metres of the runway, the farthest a departure waits. These two were at
500 and 490.

**What changed** (`wayToAnyLine`). For a crossing the way to the hold line is looked at however far from the runway the aircraft
is. It still has to be within 450 metres of taxiing from the line, and the one ahead within 150 metres. Departures are as before.

**Safe because** it only makes the one behind wait. Of the 155 crossings given in kden/3, kord/23 and kmia/1, it holds these two and
the one T96 is about. No two aircraft beside 34R, 34L or 25 at Denver, 27C at O'Hare or 08R at Miami wait for each other.

**What a pilot hears.** "Hold short of runway three four right", and the crossing when it is first, without calling again (T100).

**Tests.** `TestACrossingWaitsForTheOneAheadAtALineFarFromTheRunway`, on the recorded positions. Not verified in the simulator.

## T100: told to hold short, and never spoken to again

**What happened.** The same flight (T99). SWA1645 crossed at minute 95.7, and nobody was in front of SKW420X any more. It had been told
"hold position", so it did not move up, and Tower took it for an aircraft that had taxied away from the line: it was 500 metres from the
runway and 69 from the hold line, and 60 counts as at the line. It stood there for 88 minutes, to the end. SWA3428,
SWA3967 and UAL2493, landed on 34L, stopped behind it from minute 151, and SWA1241 was held on the apron for them.

**What changed** (`waitsWhereTold`). An aircraft stopped within 20 metres of where it was told to hold short, or of where it was
cleared from before the crossing was cancelled, is waiting to cross, however far that is from the runway.

**Safe because** a call from the same place is already answered with the crossing. Every check a call gets is made: the
runway, final, who is ahead, room beyond and the hold on the runway. One that has moved somewhere else is still left alone.

**What a pilot hears.** The crossing they were waiting for, without calling again.

**Left as it is.** One that moved up more than 20 metres and stopped again short of the line has to reach the line, or call.

**Tests.** `TestAnAircraftStoppedWhereItWasToldToHoldIsClearedAcross`, `TestACancelledCrossingFarFromTheRunwayIsClearedAgain` and
`TestAnAircraftThatTaxiedAwayFromWhereItWasToldToHoldIsNotCleared`, on the recorded positions. Not verified in the simulator.

## T101: cleared for takeoff with its back to the runway

**What happened.** The same flight (T99). After the change to 35L four departures had a taxi that crosses 35L on Echo Alpha and goes down
Mike to its end. Ground handed them over at the first hold line, as ready to depart. Told to line up or cleared for takeoff there, they
went on along their taxi, across the runway. SWA874 stopped at Mike at minute 155, behind others, and lost its clearance. SWA1471 stopped 66
metres behind it at 163. SWA1471 was then cleared for takeoff three times and could not move: 35L was kept for it for about 8 of the
last 17 minutes, and SWA1650 waited 17 minutes. SWA874 was held for SWA1471, which was behind it, and blocked Mike.

**Why.** Who is ahead is told by who is nearer the runway. For an aircraft facing away from it that is the one behind.

**What changed** (`backToTheRunway`). For a departure facing within 60 degrees of straight away from its runway:

- one stopped within 80 metres off its nose is ahead of it (`offItsNose`). It is not cleared, and a clearance it has is taken back, as in T80;
- one nearer the runway is not ahead of it. Where the diagram shows its way to the hold line, only one on that way is. Where it does not,
  one just behind its tail is left out.

**Safe because** a departure at its line does not face away from the runway. Of the 592 line-up and takeoff clearances in kden/3, kord/23
and kmia/1, it changes the three given to SWA1471 and no other.

**What a pilot hears.** No new words: "hold short of runway three five left, traffic departing", or the cancellation T80 says.

**Left as it is.** Tower still clears an aircraft whose taxi crosses the runway it departs from as if it were at an intersection. Tower
does not see the taxi route. Ground knows it, and could hand it over to cross.

**Tests.** `back_to_runway_test.go`, on the recorded positions. Not verified in the simulator.

## T102: two departures side by side off parallel runways, on one course

**What happened.** Found on paper, before Denver departs from 34L and 34R together. They are 2,589 feet apart, just over the 2,500 at
which T91 takes two runways for one. Two departures whose procedures go the same way did not cross, so both were cleared at once and
would fly half a mile apart. Atlanta and Dallas depart from such parallels today. T91 left this open.

**The rule.** FAA JO 7110.65 5-8-3 b allows simultaneous takeoffs off parallels at least 2,500 feet apart only if "courses diverge by 15
degrees or more immediately after departure", which its note says is a turn that "commences no later than 2 miles from the DER". Without
that it is the three miles of 5-5-4. 5-8-3 c needs only 10 degrees when both are on RNAV procedures.

**What changed** (`departure_paths.go`).
- Off parallels less than three miles apart, two departures go together only where both courses are known and turn away from each other
  by 15 degrees within two miles of the runway, and are still that far apart in course at four miles.
- Otherwise the second waits until the first is in the air and three miles ahead, or one mile once their courses differ by 15 degrees: what
  Tower asks behind a departure off the same runway. A procedure that is not found, or a route with no known first fix, is not known.
- A heading flown to meet the course published to the next fix ends where it meets that course, as the console's own aircraft fly it
  (#1651). It was drawn two miles long, so that none of Atlanta's procedures turned in time.
- An aircraft lined up that waits for distance behind a departure off the other runway keeps the next turn. 34R begins 0.73 miles farther
  north than 34L, so the next one off 34L had its three miles first, every time, and 34R could wait for as long as 34L had a queue.

Beside an arrival to a parallel (3-8-3, `final_traffic.go`) nothing changes. That rule is about the runways, not two aircraft climbing out.

**What a pilot hears.** No new words: "line up and wait", then the takeoff clearance without calling again.

**What it costs.** Tower's own checks over the departures of each timetable or recording, one after another on each runway, with no arrivals
and every aircraft a medium jet:

| | Cleared side by side before | Held by this rule alone, median, longest | Take-offs in the busiest hour | Longest wait at the front |
| --- | --- | --- | --- | --- |
| Denver, 34L and 34R, as shared now | 0 | 4, 60, 60 s | 35 to 36 | 34R: hours, to 140 s |
| Denver, each on the side it turns to | 7 | 8, 60, 60 s | 64 to 63 | 140 to 145 s |
| Atlanta, 08R and 09L | 15 | 25, 50, 65 s | 55 to 54 | 145 to 145 s |
| O'Hare, kord/23, 27L and 28R | 12 | 16, 60, 65 s | 75 to 75 | 412 to 180 s |
| Miami, kmia/1, 08R alone | 0 | 0 | 21 to 21 | no change |

At O'Hare the mean take-off is 30 seconds later, at Atlanta six minutes at the end of a long queue (132 off in three hours, not 140).

**Left as it is.**
- The 10 degrees of 5-8-3 c. `contract.Procedure` does not say that a procedure is RNAV. With it Atlanta loses nothing.
- Denver's two runways work almost as one while each departure is on the side it turns away from: 94% of pairs cross. Which runway a
  departure gets is not Tower's.
- One with no procedure waits, although a heading given with its clearance could turn it away from the one beside it.
- Two VFR departures wait too, as they do on one runway.

**Tests.** `side_by_side_test.go`, on the published thresholds, fixes and procedures. Not verified in the simulator.

## T104: cleared for takeoff under an arrival to another runway (#1703)

**What happened.** Simulated O'Hare, kord/23. The final to 28C passes over 22L 600 metres from its start, a third of a mile before 28C.
RPA3436 was on its take-off roll there when UAL467 went over it, 158 feet above. Counted from the recordings, the arrival passed over the
departure runway before the departure was past that place in five take-offs:

| Departure | Arrival | Into the roll | Closest |
| --- | --- | --- | --- |
| O'Hare 22L, RPA3436 | UAL467, 28C | 21 s | 0.02 NM, 158 ft |
| O'Hare 22L, SKW6434 | AAL3174, 28C | 25 s | 0.08 NM, 151 ft |
| O'Hare 22L, DAL2570 | GJS4393, 28C | 5 s | 0.22 NM, 206 ft |
| O'Hare 22L, SKW5261 | UAL247, 28C | 44 s | 0.64 NM, 235 ft |
| Denver 25, SKW4759 (kden/3) | SWA1241, 34L | 41 s | 0.28 NM, 322 ft |

That is 4 of 60 off 22L and 1 of 37 off 25. Miami (kmia/1) had none.

**Why.** T89 looks for traffic on another runway only where the pavements cross.

**The rule.** FAA JO 7110.65 3-9-9 b: "Separate departing aircraft from an aircraft using a nonintersecting runway when the flight paths
intersect by ensuring that the departure does not begin takeoff roll until" the preceding arrival "has completed the landing roll and will
hold short of the projected intersection, passed the projected intersection, or has crossed over the departure runway". And c: "If the
extended centerline of a runway crosses a converging runway or the extended centerline of a converging runway at a distance of 1 NM or
less from either departure end, apply the provisions of paragraph 3-9-8".

**What changed** (`arrivalOverhead` in `crossing_runways.go`).
- A departure is not cleared in front of an arrival whose final passes over its runway, or over its line within a mile of its far end,
  until the arrival has passed that place. Only the last three miles of a final count; farther out it is more than 1,000 feet up.
- One far enough out does not hold it. The measure is T89's: three miles from the place, or more where the departure needs longer to
  be past it.
- The departure only looks. It takes no hold, so no arrival is sent around for it, and nothing is taken back once it is cleared.

**What a pilot hears.** No new words: "hold short of runway two two left, landing traffic", then the takeoff clearance without calling again.

**What gives a departure its gap.** Nobody makes one. It goes as soon as the next arrival is more than three miles from the place. The
closest two arrivals to one runway in kord/23 and kden/3 were 112 seconds apart, about 4.4 miles. A stream three miles apart would hold it for
as long as it lasted, as one on its own final does.

**What it costs.** 14 of 61 clearances off 22L are held, for 40 seconds in the middle and 106 at most, and 2 of 37 off 25 at Denver. With
the recorded queues and arrivals the busiest hour stays at 75 take-offs at O'Hare, 43 at Denver and 21 at Miami. No two runways at Atlanta
converge. 22L alone, with a queue that never ends, manages one take-off for each gap: 35 an hour with arrivals every 4 miles, 28 every 5, 23
every 6, and 38 with none.

**Left as it is.**
- The arrival that comes over the departure's path only after landing, or going around, which c asks for too. A departure would wait from
  three miles out until the arrival had slowed down. Built and measured, it held five departures off 35L at Denver for 154 to 362 seconds
  each behind arrivals to 26, and let nobody go against arrivals less than about 5 miles apart. Here that is 35L against 26 at Denver, and
  O'Hare's north and south flows. 08 at Denver against arrivals to 35L or 35R would be one more.
- A departure that has its clearance and is slow to begin its roll. O'Hare's took 24 seconds in the middle and 77 at most.
- Wake turbulence behind such an arrival (3-9-9 d).

**Tests.** `under_the_final_test.go`, on O'Hare's thresholds and the recorded positions. Not verified in the simulator.

## T110: "contact Ground" that nobody knew was heard (#1639)

**What happened.** Simulated O'Hare, kord/22. SKW4651 crossed 13 at Moline and was told to contact Ground. Nothing said whether it
heard that. It stood on Tower's frequency to the end: Ground may not speak to it there, and Tower had finished with it. A call reported as
not played did the same.

**What changed** (`ground_call.go`). As Ground (G104) and Center (C110) do for their own handoffs:
- With no result for four minutes, and the aircraft on the ground and still on Tower's frequency, it is said again. For less than that it
  may still be in line.
- One that was not played is said again on the next report.
- Twice at most. A repeat may wait 30 seconds for the channel, in the first one's place in line. One dropped for that does not count.
- Nothing is said again once either has played, or once Ground has sent the aircraft back here for another runway.
- Ground on Tower's own channel, or with no channel known, is left alone.
- A pilot who reports clear of the runway is told by the same rule. Only a handoff on observation was kept to be repeated before.

**What pilots hear.** The same "contact Ground", again.

**Left as it is.** One that was heard and not acted on is not said again by itself: the pilot who calls is told. "Contact Departure" with no
result is not said again either.

**Tests.** `ground_call_test.go`. Not verified in the simulator.

## T111: whether another crossing follows is Ground's to say (#1595)

**What happened.** T82 left 16 of 1,917 pairs of a hold line and a departure runway where a crossing aircraft could still be stranded:
KSEA 34C to 34L and KMKE 25L to 1R are two. The taxi bends over a third runway that is not on the straight way. Tower, which looks
along the straight way, kept the aircraft to depart. It would stop short of the third runway, as told, and nobody would be working it.

**What changed** (`anotherFollows`, in `crossing.go`). Ground's handoff for a crossing carries `anotherCrossing`: whether its route
goes over another runway before the one the aircraft departs from (G130). Tower takes that over the diagram, both ways. Where another
follows, the aircraft goes back to Ground on the far side. Where none does, T82's 54 needless returns to Ground end too.
A handoff without the field, from a console not yet updated, is judged from the diagram as before.

**What pilots hear.** In those 16, "contact Ground" after the crossing instead of "hold short of" the departure runway.

**Tests.** `TestGroundSaysWhetherAnotherCrossingFollows`. The 16 pairs were not taxied again, and this is not verified in the simulator.

## T112: "cross runway" to an aircraft that never crosses it (#1594)

**What happened.** Simulated O'Hare, 25 December 2026. GJS4587 taxied from 28C to the south cargo stands along Papa, beside 28R and
182 metres from it. The diagram draws two lines for 28R across Papa. It was told to hold short of 28R at the first, and then to "cross
runway two eight right", which it never did.

**What changed** (`passing.go`). Ground says when a route only goes past a runway's hold line, and where the last such line is (G131).
Then Tower
- says "proceed past the runway two eight right hold line";
- holds the runway meanwhile as for any crossing, so nobody lands over the aircraft;
- gives the runway back once the aircraft is 60 metres past the last line, not only when it stops at the next runway;
- does not ask for room on the far side of the runway, which it is not going to;
- takes it back, where the aircraft does not move, with "hold position, hold short of runway two eight right".

A simulated pilot is still given the `cross_runway` element. To it that means "go on past the line for this runway", which is right here.
A real pilot's client is not sent elements.

**What pilots hear.** The words above, and "contact Ground" sooner.

**Left as it is.** It always goes back to Ground, also where its departure runway is next. The published orders have no words for this
line that a crossing does not share, so these are the console's own. The model was not run on how pilots read them back.

**Tests.** `passing_test.go`, on the recorded positions. Not verified in the simulator.

## T113: every departure sent to one full Departure channel (#1574)

**What happened.** Simulated O'Hare, kord/23, 27 December 2026. Tower sent all 184 departures to 127.4, the frequency in their clearance.
It was held for 81% of the time, and half of them waited 106 seconds or more to make their first call. 125.0 and 125.4 never opened.

**What changed** (`channelOf`, in `channels.go`). At the handoff, Tower asks the field which Departure position to name, and tells it the
cleared frequency. It names another only where that one is far busier: `docs/development/routing-and-delivery.md`, "Sharing departures by
load". A pilot who asks for the frequency before the handoff is told the cleared one, and after it the one the handoff named
(`departureChannel`). The handoff said again is the same words, never a new choice.

**What pilots hear.** Sometimes "contact Departure" with another frequency than the one in the clearance.

**Tests.** `TestADepartureIsHandedToTheQuieterPosition`, and `departure_share_test.go` in routing. Not verified in the simulator.

## T103: a clearance onto the runway said after "hold position, emergency traffic"

**What was found.** 28 December 2026, checking what Tower does with a call that a safety alert overrules (A143). For an aircraft in
distress Tower takes a take-off or line-up clearance back, with "cancel takeoff clearance, hold position" or "exit runway". That alert
skips the line. A clearance still in line would be said after it, and "cleared for takeoff" would be the last thing the pilot heard. It
could be so for a crossing too. The alert says nothing about where to fly, so the rule for turns and levels did not apply. Found by reading
and shown by test: the three flights looked at (kden/3, kord/23, kmia/1) have no such alert.

**What changed** (`internal/transmission/overruled.go`). An alert with `hold_position` or `vacate` sends back an older `cleared_takeoff`,
`line_up_and_wait` or `cross_runway` of the same position to that aircraft, as never said. Tower itself needed no change:

| Sent back under an alert | What Tower then holds |
| --- | --- |
| "cleared to land", under a go-around | No clearance, and no readback waited for. The go-around is what was decided instead. |
| Take-off or line up and wait, under "hold position" | No clearance, no runway held, and no readback waited for. |
| A crossing, under "hold position" | No crossing. It is cleared again without asking when the runway is free. |

**What pilots hear.** "Hold position, emergency traffic on final", and no clearance after it.

**Left as it was.** A departure held for an aircraft in distress was not cleared again by itself. T115 does that.

**Tests.** `tower/overruled_test.go`, `transmission/overruled_test.go`. Not verified in the simulator.

## T115: a departure held for an aircraft in distress was not cleared again

**What was found** (#1716). 28 December 2026, by reading, with T103. A departure at the hold line that has its takeoff clearance taken back
with "cancel takeoff clearance, hold position, emergency traffic on final" was cleared again only if its pilot called. A real pilot would
call. A simulated one stood there for good. It is in none of the recorded flights.

**What changed** (`after_distress.go`). Tower remembers which flight in distress it was for, and clears the departure again without a call
when that one no longer wants the runway and the runway is free:

| The aircraft in distress | The departure |
| --- | --- |
| In the air within 10 miles, or farther and coming this way | Held |
| On the ground, still on the runway or holding it | Held, as for any aircraft on the runway |
| On the ground and off the runway | Cleared |
| Beyond 10 miles and going another way | Cleared |
| Not in the picture | Held for 10 minutes from the instruction: it may have lost its transponder on the final |

A pilot who calls ready before then is told "hold position, emergency traffic on final". Before this, that call could clear it in front of the
mayday. What it hears next is a takeoff clearance, never "line up and wait", as after any cancelled takeoff.

The 10 miles, the 60 degrees that count as coming this way, and the 10 minutes are our choices. FAA JO 7110.65 2-1-4 gives the priority and
no distance.

**Left as it is.** One lined up on the runway is told to leave it. It is somewhere else then, and asks again from there. Other departures at
the field are held only by the ordinary spacing from an arrival.

**Tests.** `after_distress_test.go`. Not verified in the simulator.

## T114: an arrival over the hold line of the runway beside its own

**What was found** (#1717). Simulated O'Hare, 27 December 2026 (kord/23), at Northwest Arkansas. ENY3453 and SKW5434 landed on 16L and were on
16R within seconds of "contact Ground". The two are 180 m apart, and there are 22 m between their hold lines: an aircraft clear of one stands
over the line of the other. Nobody had told them to stop.

**The rule.** "Advise the aircraft to hold short of a runway or taxiway if required for traffic", with the hold short read back, and "not
normally ... prior to, or immediately after, touchdown" (FAA JO 7110.65 3-10-9).

**What changed** (`hold_beside.go`). An arrival that has slowed to 60 knots is told once "hold short of runway one six right", where a parallel
has a hold line within 85 m of one of its own runway's, on the same side and ahead. 85 m is the room an airliner needs to stand between them
(`roomMeters`). It is read back like any hold short, and is on the pilot's menu. A readback that
has not come 8 seconds after it played is asked for once (3-10-9). Dropped unsaid, it is said again on the next report.

**Left as it is.** No turn-off is named: Tower does not know which one the aircraft can make. An arrival that leaves on the other side hears it
too. The simulated pilots choose the side with no runway by themselves (docs/architecture/traffic.md).

**Tests.** `hold_beside_test.go`. Not verified in the simulator.

## T116: a field with several runways was said to have one (#1704)

**What was found** (#1704). A pilot heard one runway, the first of the field's configuration: "Denver information Charlie, runway three four
left in use", and "runway change, runway three four left now in use". At Denver to the north nobody lands on 34L. At Atlanta the one named
is for landings only, and at Dallas to the south no jet uses it. The runway each aircraft was given itself was right.

**The rule.** An ATIS gives the "landing and departure runway(s) in use" (FAA JO 7110.65 2-9-3).

**What changed.** The field's configuration says which ends jets land on and depart from (`contract.FieldRunways`), and the runway-change call says
"landing runways three five left and three five right, departing runways three four left and three four right". A field that does everything
on one runway, or publishes no configuration, is said as before. Four languages.

**Tests.** `TestTowerNamesTheLandingAndTheDepartingRunways`. Not verified in the simulator.

## T105: the first at the line held behind those behind it, for 137 minutes

**What happened.** Simulated Denver, 28 December 2026 (kden/4). The taxi to 34L by Delta two goes round the south end of 34R, with a hold
line for 34R on Foxtrot 460 metres from the runway. SKW5686 stood at that line from minute 40 to the end, and was never cleared. SKW3876
behind it was cleared four times, SKW5757 twice and SKW5306 once. None could move, so each clearance was cancelled, and 34R was held for 18
minutes for nothing. From minute 74 the front of the line on Foxtrot was held behind UAL1521 at the back of it, still with Ground.
At the end 14 aircraft stood there.

**Why.** Who is ahead was told first by who is nearer the runway. Past the end of a runway the taxiway leads away from it to the
line, so everybody behind is nearer. T96 puts the one at the line first, but not where distance says otherwise. T99 was at the other
side of the same end, where Tower asked too little; here it got the order backwards.

**What changed** (`lineFartherOut`, in `queuedToCross`). It is for an aircraft past the end of the runway that is at a hold line there,
or whose line is farther from the runway than it is. Only one on its way to the line, or stopped off its nose, is ahead of it. An
aircraft beside the runway, or whose line is nearer the runway, is judged as before. So are departures.

**Safe because** it changes only whose turn it is. The runway still has to be empty, with nobody on final and no other hold, and one
crossing at a time has it. Of the 309 times Tower gave a crossing or refused one as behind another in kden/3, kden/4, kord/23 and
kmia/1, it changes nine, all in kden/4: the seven useless clearances are not given, SKW5686 is not behind anybody, and SWA758,
already moving, was cleared either way.

**What a pilot hears.** The first is cleared when the runway is free. The ones behind hear "hold short of runway three four right"
and no clearance that is taken back.

**Left as it is.**
- Two face to face on one taxiway now each wait for the other, where one was cleared before. Neither can move either way. Trying
  pairs of places at Denver and O'Hare also finds a few with one of them facing away from the line, whose way there is a loop round
  the block. No clearance given in the four recordings is held by it.
- The route passes 420 metres behind the start of 34R and never touches it, and still needs all of 34R: no departure rolls while
  one goes round. Ground counts a route round the end as a crossing (G131). Whether a departure may roll meanwhile is a decision
  about separation.

**Tests.** `TestTheFirstAtALineRoundTheEndOfTheRunwayIsClearedAcrossFirst`, on the recorded positions,
`TestOneStoppedJustPastTheLineRoundTheEndIsAhead` and `TestNoTwoGoingToTheLineRoundTheEndAreBehindEachOther`. Not verified in the
simulator.

## T117: the way beyond a crossing given back while it waits, and asked for again (#1693)

A crossing refused for a minute gives back the pavement beyond the runway, which Ground had reserved since before the
offer (`way_beyond.go`). The check that Ground has it again is the last before the runway is taken, so Ground is
asked only when the crossing could otherwise be given. The question goes to the Ground position that lent the
aircraft, every 15 seconds until it is answered. The answer clears nobody by itself: every check is made again.
An aircraft that only passes the hold line gives nothing back. The reasons and the numbers are in G142 (`docs/ground.md`).

## T118: a departure beside an arrival to a parallel, when the tower cannot see

**What happened.** Found on paper, before Denver lands on 34R beside departures off 34L. In weather below basic VFR a departure was held
only for an arrival within 450 metres of its own centreline and three miles of its own threshold. O'Hare's 27C beside 27L (1,612 feet) and
Detroit's 21L beside 21R (2,001) held nobody. Atlanta's 26R beside 26L (1,005) did. An arrival within a mile to either side and six miles
out also kept a departure from lining up, on however distant a parallel.

**The rule.** FAA JO 7110.65 5-8-4: "Except as provided in paragraph 5-8-5 [...] separate a departing aircraft from an arriving aircraft on
final approach by a minimum of 2 miles if separation will increase to a minimum of 3 miles [...] within 1 minute after takeoff." Its note:
the departure may go "so long as an arriving aircraft is no closer than 2 miles from the runway at the time", which is "the time the
departing aircraft commences takeoff roll". 5-8-5 authorizes the two together "if the departure course diverges immediately by at least 30
degrees from the missed approach course" and the centerlines are 2,500 feet apart with even thresholds; with staggered ones, "at least 1,000
feet apart and the landing thresholds are staggered at least 500 feet for each 100 feet less than 2,500" for an arrival to the nearer
runway, and more than 2,500 "by at least 100 feet for each 500 feet the landing thresholds are staggered" for one to the farther.
Runways that diverge by 15 degrees and do not touch are exempt too. 7-2-1 a 2 lets the tower use visual separation instead where it sees the
aircraft, but not where wake turbulence separation is required.

**What changed** (`arrival_beside.go`).
- Below basic VFR, or with no fresh report, a departure is not cleared for takeoff beside an arrival to a parallel closer than 5-8-5 asks,
  from two miles out, and what it flies before the roll begins, until it is on the ground. The roll is counted 15 seconds after the clearance
  from the runway and 45 from the hold line, as in T89. In kden/6, kden/7 and kord/23 40 knots came after 28 and 48 in the middle.
- The distance is measured to the arrival's own threshold.
- The departure lines up and waits. From its runway it needs a gap of 2.6 miles, from the hold line 3.75.
- An arrival to a parallel far enough away no longer keeps it from lining up either.
- The departure takes no hold, and no arrival is sent around for it.
- In basic VFR nothing changes. An arrival that has gone around was seen already, in any weather, as an aircraft ahead in the air.

Denver's 34R is 2,589 feet from 34L and its threshold 4,435 feet farther on: 3,387 feet would be enough, so it holds 34L.

**What a pilot hears.** No new words: "line up and wait" where it was "hold short, landing traffic", then the takeoff clearance without calling
again.

**What it costs.** An estimate: the recorded flights of 6 to 12 December 2026, the weather reported then, the runways this console would choose,
one take-off every 75 seconds at most.

| Departing beside | Off in such weather, of the week | Held before | Held now, median, longest | Busiest such hour, no rule, before, now |
| --- | --- | --- | --- | --- |
| Atlanta 26L, 26R | 121 of 1,708 | 57 | 69, 60, 195 s | 28, 28, 28 |
| Atlanta 08R, 08L | 551 of 1,786 | 92 | 103, 55, 105 s | 48, 46, 46 |
| O'Hare 10L, 10C | 227 of 602 | 41 | 38, 45, 160 s | 48, 48, 47 |
| O'Hare 27L, 27C | 32 of 1,454 | 0 | 19, 50, 140 s | 32, 32, 32 |
| Detroit 21R, 21L | 114 of 1,115 | 0 | 27, 55, 105 s | 27, 27, 27 |
| Denver 34L, 34R, were it landed on | 226 of 1,101 | 0 | 50, 50, 115 s | 47, 47, 46 |

With a queue that never ends, one departure goes in each gap: 33 an hour with arrivals every 4.4 miles, the closest recorded in kord/23 and
kden/3, 41 every 3.5 and 27 every 3, against 48 with none. Arrivals less than about 2.6 miles apart would leave no gap.

**Left as it is.**
- The 30 degrees of 5-8-5. No missed approach is known here, so where the runways are far enough apart the departure goes, as before.
- Whether the distance grows to three miles within a minute is not worked out. The note's two miles are what is kept.
- A departure slower to roll than counted. After 90 seconds without moving it loses its clearance if an arrival is then inside two miles.
- Wake turbulence in good weather (5-8-5 NOTE, 7-2-1), beside a heavy arrival that goes around.

**Tests.** `arrival_beside_test.go`, on the thresholds of Atlanta 26L and 26R and Denver 34L and 34R. Not verified in the simulator.

## T119: sent past the end of a runway toward an aircraft standing in its way

**What happened.** Simulated O'Hare, 29 December 2026 (kord/24). GJS4613 went to 22L by November and Victor six, past the end of 28R.
UAL723 stood at the line on Victor six for 28R, facing it. At minute 42.1 Tower told GJS4613 to proceed past the 28R line. It moved 35
metres and stopped 60 metres short of UAL723. 28R was held for it to the end, 138 minutes, and nobody left.

**Why.** Tower asks for room on the far side of a runway before a crossing (T62), and skipped that for an aircraft that stays on this
side (T112). It asked for nothing in its place. Once an aircraft has gone more than 20 metres its crossing is renewed for as long as it takes,
moving or not, because it is past the hold line. The record of that says `"moving": true`, which means only that
the renewal is not the one it is allowed at the line.

**What changed** (`inTheWayBeyond`, in `passing.go`). Before an aircraft is sent past a line, the taxiway from its own line to the last
one, and 85 metres on, has to have nobody standing on it or coming the other way. One going the same way is followed. The aircraft is
cleared when the way is free, without calling again.

**Checked against the recordings.** Of the 23 such clearances at O'Hare in kord/23 and kord/24 it holds this one and no other.

**What a pilot hears.** "Hold short of runway two eight right", with no reason.

**Left as it is.**
- One that stops for somebody after it was sent past the line still holds the runway for as long as it stands there. It is where the
  line keeps aircraft out for others to land and depart (T121).
- The two still face each other, and neither can go. Ground had offered GJS4613 and sent UAL723 to that line within three seconds.

**Tests.** `TestNobodyIsSentPastTheLineTowardAnAircraftInItsWay` and `TestWhoIsNotInTheWayPastTheLineDoesNotHoldIt`, on the
recorded positions. Not verified in the simulator.

## T120: a departure that could not go was cleared again as soon as it called

**What happened.** The same flight, before T119. UAL723 stood at the line on Victor six and was cleared for takeoff from 28R at minute 38.4.
GJS4613 stood on November, 23 metres to the side of UAL723's way out. The simulated pilot stops for anything within 25 metres of its way, facing
any way since #1770, so UAL723 did not move ("waiting for traffic ahead", GJS4613). The clearance was taken back at 41.9 (T93). In
kord/23 it had stood at the same place with ENY3681 there, and taxied past.

**Why it matters now.** Tower counts 20 metres (T78, T94), because the one on November can be waiting for the departure to go. So
it would clear UAL723 again at its next call, for three and a half minutes in each five, and those on Yankee would go in between. In the flight that did
not happen only because GJS4613 had moved.

**What changed** (`besideItsWayStill`, in `departure_standing.go`). A departure that lost its takeoff clearance is held short for ten
minutes after that while somebody stands at another entry within 30 metres of its way out. It keeps neither the runway nor the
line-up spot. It is cleared without calling again when that one has gone, or after the ten minutes. The time is the one the cancellation
already records (`owedSince`), so the state has nothing new.

**Why not for ever.** The one beside it may be waiting for it, as in T78, and a pilot who was only slow could then never leave.

**What a pilot hears.** "Hold short of runway two eight right, traffic departing", in place of a second takeoff clearance.

**Left as it is.** UAL723 and GJS4613 still stand there until Ground sends one of them another way. Every ten minutes UAL723 has the
runway for three and a half.

**Tests.** `TestADepartureThatLostItsClearanceBesideAnotherLetsTheOthersGoFirst` and
`TestADepartureThatLostItsClearanceGoesWhenItsWayIsFree`, on the recorded positions. Not verified in the simulator.

## T121: an aircraft stopped past the line held the runway and nothing said so

**What happened.** GJS4613 (T119) stood past the line of 28R for 138 minutes, and it took a look at the positions to find out why nobody left.

**Decided.** An aircraft that has stopped past the line keeps the runway, because it stands where the runway is protected. No departure goes
meanwhile, from any entry. One that stops before the line does not (T134).

**What changed** (`crossing_stopped.go`). Two minutes after it stopped the log has one warning, "aircraft on its crossing has stopped, and
keeps the runway", with the runway, its place and the aircraft nearest to it. It is written again only when the aircraft has moved and stopped again. One
that stops on the runway itself is logged too. The state has `stopped` in the crossing: since when, and whether it was logged.

**What a pilot hears.** Nothing new.

**Tests.** `TestAnAircraftStoppedPastTheLineKeepsTheRunwayAndIsLoggedOnce`, on the recorded positions.

## T130: a landed aircraft kept the runway after it was clear of it

**What happened.** In simulated flights kden/8 and kord/24 Tower gave the runway of a landed aircraft back when it was 150 metres from the
centreline (`vacatedMeters`). Counted from where the aircraft were, that was 10.5 seconds at Denver and 8.7 at O'Hare after they passed 75
metres, in the middle (66 and 26 arrivals that could be measured), and 4.4 and 2.7 seconds after they passed 107 metres, which is about where
the tail of an airliner is over a hold line at 87. An arrival told to continue was looked at 90 and 20 times in those last seconds, with the
runway "still held".

An earlier flight, kord/23, had 8 of 21 go-arounds with the aircraft ahead already off the runway. None of tonight's seven at O'Hare was
one: there the aircraft ahead was still within 75 metres.

**The rule.** An aircraft is clear of a runway when all of it is past the holding position (AIM 4-3-20). Tower already ends a crossing by that
(`acrossAndClear`).

**What changed** (`rollingOut`, with `wholePastTheLine` in `far_side.go`). The runway goes back, and the pilot is sent to Ground, once the
middle of the aircraft is half its published length past the nearest hold line on its side, and at least 20 metres. Its reported position is
taken as its middle. Where the field publishes no line, or the length of the type is not known, it stays 150 metres.

**What a pilot hears.** "Contact Ground" a few seconds sooner. No new words.

**Left as it is.**
- An aircraft that stops off the pavement gives the runway back wherever it stops, as before (`stoppedOffThePavement`), even with its tail over
  the line. From there only the check for traffic within 75 metres of the centreline keeps others off.
- Inside 75 metres an aircraft still counts as on the runway, whatever line is there.
- An arrival told to hold short of the runway beside its own (T114) is kept to 150 metres until it has read that back.

**Tests.** `TestAnArrivalPastTheHoldLineGivesTheRunwayBack` and `TestAnArrivalThatOwesAHoldShortIsKeptPastTheHoldLine`. Not flown again and
not verified in the simulator.

## T132: a terrain alert that did not play twice was not given again

**What was found.** Read in the code beside Approach's A136, 30 December 2026. No terrain alert has failed to play in a recorded flight that was looked at. One that did
not play was sent once more, and then nothing until the aircraft was clear of the ground, however long it flew on towards it.

**What changed** (`terrainAlert`), as Approach does it. After the two tries it is given again every 30 seconds while the ground is still ahead (`alertedAgainAfter`).
Those are said in turn and not ahead of everybody, because a cockpit that cannot speak would otherwise go first each time. One still waiting for the channel when the next is due is not said (`StaleAt`). One that played is said once, as before.

**What pilots hear.** The terrain alert again, once their radio works.

**Tests.** `TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead`. Not verified in the simulator.

## T131: a departure went in front of an arrival that would go around over its path (#1703)

**What was missing.** T104 holds a departure for an arrival whose final passes over its path. One that comes there only after it has landed, or by going
around, held nobody. Here that is 35L and 35R against 26 at Denver, 10L against 04R and 28C against 22R at O'Hare, and 22L against 10C.

**The rule.** FAA JO 7110.65 3-9-9 c: where the extended centreline of one runway crosses the other, or its extended centreline, a mile or less from a departure
end, "apply the provisions of paragraph 3-9-8": the departure does not begin its roll until the arrival has passed, or has landed and will not come there.

**What changed** (`arrivalOverhead`). Such an arrival holds the departure from three miles before its threshold, or more where the departure needs longer, until it
has slowed down or has passed.

**What a pilot hears.** No new words: "hold short of runway two two left, landing traffic", then the takeoff clearance without calling again.

**What it costs.** Worked out on recorded queues and arrivals (kden/3, kord/23, kmia/1), not flown. Denver: 3 of 99 departures wait, all off 35L for
arrivals to 26, for 285, 360 and 415 seconds, with nobody, one and two at most behind them. With T104's rule, all 99 together wait 200 minutes where they waited 164,
and the busiest hour stays at 43. O'Hare and Miami: nobody waits for this.

**No end to the wait.** Nothing limits it. In a steady stream to 10C a departure off 22L never gets away with 3 or 4 miles between arrivals, nor from the hold line with 5. With 6 it goes in
every gap. No recorded flight has such a stream: 67 to 92% of the landings on the busy runways of kden/7, kden/8, kord/23 and kord/24 came 150 seconds or more after
the one before, which is enough room. The longest anybody would have waited for such a gap in those flights is 557 seconds, on 27C in kord/24.

**Left as it is.** The rule names "either departure end". Only the end the departure leaves by is looked at, as in T104.

**Tests.** `TestADepartureWaitsForAnArrivalThatWouldGoAroundOverItsPath`. Not flown and not verified in the simulator.

## T122: two going past the same hold line each waited for the other, for two hours

**What happened.** Simulated O'Hare, 30 December 2026 (kord/26). RPA4393 and AAL1792 were both going past the hold line for 22L on Victor seven,
which leads beside the runway and not over it. AAL1792 was pushed back 71 metres in front of RPA4393, which was cleared, rolled 12 metres and stopped. After 90 seconds
its clearance was cancelled. From then on neither was cleared, for 125 minutes, though 22L was often empty for minutes.

**Why.** T119 refuses one whose way past the line somebody stands on. The way behind it was told only by its nose: a taxiway more than 120 degrees off it. The
taxiway both came by was 119 degrees off RPA4393's nose and 89 off AAL1792's, so it counted as the way on, with the other standing on it.

**What changed** (`cameFrom`, in `passing.go`). The taxiway an aircraft comes by is told from where it stands on the field's diagram, and is never the way on.
One within 20 metres of the line, or on a taxiway leading to it with its back to the line, may be past it. For those the nose decides, as before.

**What a pilot hears.** "Proceed past the runway two two left hold line" where nothing came before. No new words.

**Checked on.** Every aircraft lent for such a line in kord/25 and kord/26, six in all, every two seconds. One answer changes: AAL1792 is no longer refused for
RPA4393, which stood behind the line. At 320 hold lines of O'Hare, Denver, Miami and Los Angeles the taxiway come by is right from every place on it 22 to 90 metres short, and
nobody ahead of one already past the line is lost from view.

**Limits.** A simulated pilot stops 80 metres behind another, so RPA4393 may still not move until AAL1792 has gone. That Ground let the two out onto one place is Ground's.

**Tests.** `TestTwoOnTheSameSideOfTheLineDoNotBothWaitForTheOther`, `TestOneStandingPastTheLineIsStillWaitedFor`. Not flown and not verified in the simulator.

## T123: a crossing lost its turn in the second the runway came free

**What happened.** Simulated O'Hare, 30 December 2026 (kord/26). GJS4183 had waited since minute 57 to cross 28R and had its turn between departures (T97) at
76.25. At 76.76 ENY3798 was told to hold short, "traffic crossing". At 77.08 the runway was free, and Ground was asked for the way beyond, which GJS4183 had given
back while it waited (T117). In the same second ENY3798 was told to line up and wait. GJS4183 crossed at 84.1.

**Why.** A turn was given up on any refusal but the runway's use by a departure. The way beyond is asked for only when nothing else is in the way, so the
question itself ended the turn. The pavement had only an aircraft rolling over it.

**What changed** (`awaitsTheWay`, in `crossing_turn.go`). A turn that has begun is kept while the crossing lacks only the way beyond, for 90 seconds after it was
first asked for in that turn. It is still over after three minutes in all, whatever it waits for.

**What a pilot hears.** No new words. A departure told "hold short, traffic crossing" waits until that crossing has gone or its turn is over.

**Worked out on the recordings, not flown.** Four turns in kord/26 ended this way, none of the 28 in kord/25. What Ground holds is not recorded, so when the way came free is
judged from who still had to pass over it.

| Turn | Way free | Turn over | Then |
| --- | --- | --- | --- |
| GJS4183, 76.25 | within seconds of 77.1 | 79.25 | crosses about 6 minutes sooner; ENY3798 lines up over a minute later |
| GJS4449, 50.16 | about 53.0 | 53.16 | may just cross, 10 minutes sooner; UAL1972 lines up 1.4 minutes later |
| UAL1005, 56.20 | about 60.7 | 59.20 | does not cross; SKW5411 is cleared 0.4 minutes later |
| GJS4183, 68.21 | 71.5 or later | 71.21 | does not cross; another crosses meanwhile, and AAL463 loses seconds |

So 16 or 17 of 24 turns are used in time, where 15 were. In kord/25 it stays 7 of 28: the rest waited for something else.

**Left as it is.** A turn still ends when another aircraft is crossing. That happened twice in the two flights (GJS4183 at 69.3, SKW5241 at 96.9). Neither could have crossed
before its turn was over, so keeping it would only have held departures.

**What it costs.** Where the way beyond stays taken, departures wait up to 90 seconds for nothing, at most once in eight minutes for each aircraft waiting.

**Tests.** `TestATurnIsKeptWhileGroundIsAskedForTheWayBeyond`, `TestATurnDoesNotWaitLongForAWayBeyondThatStaysTaken`. Not flown and not verified in the simulator.

## T124: two arrivals on top of each other were told to continue for a minute

**What happened.** Simulated O'Hare, 30 December 2026 (kord/26). SKW5213 came to Tower level with RPA4443 on the 27C final, 0.04 miles and 14 feet apart. Both
were told to continue, SKW5213 at 8.2 miles from the runway. It was sent around 48 seconds later, at 5.7. SKW5105, half a mile behind RPA4768, was told to continue at 9.0
miles and sent around 62 seconds later, also at 5.7.

**Why.** T74 asked the question from six miles only, where a landing clearance is first given. The spacing beyond was left to Approach, which has
no more to say once the aircraft is with Tower.

**The rule.** FAA JO 7110.65 3-10-3: an arrival does not cross the threshold until the one ahead has landed and is clear of the runway.

**What changed** (`noRoomToLand`). The question is asked on the first call and on every report after it, however far out. All else is T74's: both fly this final's
course, they are within a mile and 1,000 feet, and at the speeds they are flying there will not be a mile by the time the first lands. The one behind goes. Of two within a quarter
of a mile it is the one with the later flight ID, and one at a time on a final.

**What a pilot hears.** "Go around, landing traffic. Go around", as before, but up to a minute or two sooner, and as the answer to the first call where "continue" was. Then
the missed approach and Approach's frequency, as after any go-around. Tower has no words to take back an approach otherwise, or to give a speed.

**Checked on.** The recorded positions of 948 arrivals in 13 flights at O'Hare, Denver, Los Angeles and Miami. The rule now applies beyond six miles to nine: SKW5213 and
SKW5105 (kord/26), UAL1660 (kord/25), UAL1695 (kord/23), SKW5402 (kord/22), SWA4578 (kden/10), and UAL1260, FFT3303 and SKW3725 (klax/9). Tower sent each of the
nine around later in its flight, for the same reason. No arrival that landed would have been sent around, so there is no go-around more.

**Limits.** Nobody in those flights was so close beyond nine miles. The speeds are taken to stay as they are, so of two slowing down at different times one could be sent around that would
have had room. How they came to be so close is Approach's (A178).

**Tests.** `TestOneTooCloseToAnotherIsSentAroundOnItsFirstCall`, `TestOneWhoseSpacingWillOpenIsNotSentAroundFarOut`. Not flown and not verified in the simulator.

## T127: why a crossing waits was not written down, and turns began where nothing departs

**What happened.** Simulated Denver, 30 December 2026 (kden/12). Aircraft waited about 800 minutes in all to cross 35L, and every silent answer to those Tower had refused gave one reason,
`tower_held_crossing_runway_busy`. Which refusal kept them there had to be worked out again from positions. Eight turns between departures (T97) began on 35L, where
nothing departed in the whole flight.

**Why.** The reason was dropped after the first refusal. A turn begins when the runway is occupied, and an arrival rolling out occupies it too.

**What changed.** The silent reason names the refusal: `tower_held_crossing_occupied`, `_traffic_on_final`, `_behind_another`, `_no_room_beyond`, `_way_beyond_given_back`, `_runway_held_for_arrival`
and so on. No turn begins while the runway is held for an arrival (`givenToAnArrival`, in `crossing_turn.go`).

**Decided** by the coordinator of this work, so that the next recording says by itself what a crossing waited for.

**What a pilot hears.** Nothing new.

**Limits.** Where a runway has arrivals and departures, a turn that would have begun behind an arrival begins with the next departure instead. `docs/controller-fsm/data.js` still has the old
reason.

**Tests.** `TestAnArrivalRollingOutBeginsNoTurn`, `TestWhyACrossingWaitsIsWrittenDown`. Not flown and not verified in the simulator.

## T125: an arrival five miles out took the runway from an aircraft ready to cross

**What happened.** Simulated Denver, 30 December 2026 (kden/12). AAL1313 waited 17 minutes to cross 35L. From 157.3 it was first in the line and Ground held the way beyond for it. At 157.9 the
aircraft before it was across, and in the same second AAL2767 was cleared to land, 5.3 miles out. At 161.15 AAL1313 had the way again. At 161.29 SWA2124 was cleared to land, 5.2
miles out. It crossed at 164.6. SKW5629 lost 2.7 minutes the same way.

**Why.** A landing clearance holds the runway from six miles. A crossing is refused for an arrival inside three. Between the two there was room to cross, and whichever was decided first after the runway came free
had it.

**What changed** (`crossing_ready.go`). A crossing that lacks only the runway says so in the runway authority, for 15 seconds at a time. It has the way beyond, or asked for it less than 20 seconds
ago. An arrival more than four miles out is then told to continue, and cleared to land once the crossing has gone, stops reporting, or the arrival is four miles out. An arrival in an emergency does not
wait. A crossing refused for a departure does not say so, because the departures would take the runway.

**Decided** by the coordinator of this work. The three miles are as they were. Four leaves the one crossing a mile more than that: three crossings of 35L took 46, 58 and 68 seconds, and four miles
are 100 at 142 knots.

**What a pilot hears.** An arrival may hear "continue" on its call, and its landing clearance up to about 50 seconds later than it would have. An aircraft at the hold line hears "cross runway" sooner.

**Worked out on the recording, not flown.** Of the 16 times an arrival between six and three miles was all that kept the first in line from 35L, the way beyond was held at the start of three: about 9 minutes for AAL1313 and
SKW5629 together, and some for those behind them, not worked out. In the others Ground did not have it, or it had not been asked for.

**Limits.** AAL1313's first ten minutes are not Tower's: it was sent to Tower while UAL1129, ahead of it, was still with Ground.

**Tests.** `TestACrossingThatIsReadyGoesBeforeAnArrivalFiveMilesOut`, `TestAnArrivalDoesNotWaitLongForACrossing`, `TestACrossingWithMoreToWaitForIsNotReady`,
`TestACrossingAskingForTheWayBeyondIsReadyForTwentySeconds`, `TestAnArrivalInAnEmergencyDoesNotWaitForACrossing`. Not flown and not verified in the simulator.

## T126: a departure waited for the one ahead to pass the end of the runway

**What happened.** Simulated Denver, 30 December 2026 (kden/12). Aircraft waited 360 minutes in all for 34R. Of 65 departures cleared from a line-up behind another, half were cleared
more than 103 seconds after it, 38 of them after the one ahead had left the ground. UAL2269 left the ground 2,055 metres ahead of UAL8100, which was standing on the runway
eight seconds later. UAL8100 was cleared 38 seconds after UAL2269 left the ground.

**Why.** Two rules, one after the other. A departure in the air counted as on the runway until it was past the end, about 20 seconds. Then it had to be three miles from the
threshold before the next was cleared, about 16 more. This entry is both; each is a commit of its own.

**The rule.** FAA JO 7110.65CC, effective 24 December 2026, read on the pointsixtyfive.com copy.

- 3-9-6: "Separate a departing aircraft from a preceding departing or arriving aircraft using the same runway by ensuring that it does not begin takeoff roll until: The other
  aircraft has departed and crossed the runway end or turned to avert any conflict. ... If you can determine distances by reference to suitable landmarks, the other aircraft needs only be
  airborne if the following minimum distance exists between aircraft: ... When either is a Category III aircraft- 6,000 feet." Two small propeller aircraft need 3,000 or 4,500.
- 3-9-5: "Takeoff clearance need not be withheld until prescribed separation exists if there is a reasonable assurance it will exist when the aircraft starts takeoff roll."

**What changed, first part** (`climbingAwayAhead`, in `departure_ahead.go`). For an aircraft lined up, a departure ahead is no longer on the runway once it is 100 feet up, climbing, going
the same way, and will be 6,000 feet away in 15 seconds, when the roll begins. It is the arrival rule of 3-10-3 b (`departedAhead`), asked from where the departure stands. 6,000 feet is asked
of every type, which is never less than the order asks. One not climbing may be about to land, and still counts.

**Decided** by the coordinator of this work: Tower should not hold a departure for longer than its order does. Only where the FAA's order applies. The Canadian text was not read, so
Canada and every other country are as they were.

**What a pilot hears.** The same words, sooner.

**Limits.** By itself the first part changes almost nothing at Denver: the three miles are then what the departure waits for. An aircraft still to line up is as before.

**Tests.** `TestADepartureClimbingAwayFarDownTheRunwayIsNotOnIt`, from the recorded pair. Not flown and not verified in the simulator.

### T126, second part: the three miles behind a departure

**The rule.** FAA JO 7110.65CC 5-5-4 a asks for three miles between two aircraft on a terminal's radar, and 5-5-1 b 2 lets it be applied to "an aircraft taking off and another radar identified
aircraft". 5-8-3 lowers it to one mile where the courses part by 15 degrees, and says nothing of when it is measured. 3-9-5, quoted above, does: "when the aircraft starts takeoff roll".

**Not built: three miles when the second aircraft leaves the ground.** That was what was first asked for. The order has the words, "at or prior to the time an aircraft becomes airborne", in 3-9-6 i,
but only for the wake minima of its TBL 5-5-1. Nothing says it of the three miles, so the start of the roll is as late as it goes.

**What changed** (`wakeAhead`). Behind a departure that is climbing on the same course, one on the runway is cleared once the one ahead will be three miles from the threshold in 15 seconds, at the speed it is
flying. The wake minima behind a heavy or a super are asked for at the clearance, as before. So are the one mile of a diverging course, and everything under another country's order. A jet behind a slower
aircraft still gets the distance it would close (`overtakeNM`).

**What a pilot hears.** The same words, about 16 seconds sooner in a busy line.

**Worked out on the recordings, not flown.** Every departure cleared behind another off the same runway within four minutes, with both parts in force and nobody else moved. The rule was copied into a script, without
the extra distance behind a slower aircraft, so the real one is never sooner than this.

| | kden/12 | kord/26 |
| --- | --- | --- |
| pairs, and how many go sooner | 140, 110 | 99, 57 |
| seconds sooner, half of them and nine in ten | 16, 34 | 9, 30 |
| miles apart when sent to Departure, half of them, before and after | 5.7, 4.7 | 7.9, 6.6 |
| least, before and after | 3.5, 3.3 | 3.3, 3.3 |
| under 3.5 miles, before and after | 1, 2 | 1, 1 |

The one more is UAL405 behind LYM3102, a slow turboprop: 4.8 miles, and 3.3 after.

**Limits.** Two off the ground closer than before are Departure's to keep apart. The leader's speed is taken to stay as it is.

**Tests.** `TestTheThreeMilesBehindADepartureAreAskedForWhenTheRollBegins`. Not flown and not verified in the simulator.

## T128: three arrivals went around for aircraft crossing round the end of the runway

**What happened.** Simulated Denver, 30 December 2026 (kden/13). UAL2648 was 2.96 miles out on 35L when SKW5634 was cleared across it on taxiway ED, UAL1129 was 3.42 when AMX658 was, and SWA4569
3.02 when SWA2494 was. Each was sent around a mile out, at 99.99, 160.18 and 176.16 minutes, with the other still on its way. Tower had done as its rules said.

**Why.** A crossing was refused for an arrival inside three miles, whatever crossing it was. Three miles at 142 knots is 76 seconds, and the arrival goes around a mile out, 25 before the threshold. That leaves 51. In 51
crossings on kden/12 and kden/13 the aircraft moved about 14 seconds after the clearance, 20 for nine in ten, and taxied at 15 knots. One over the pavement was over it in 25 to 36 seconds. ED is 415 metres past the end of
35L and starts 330 to 460 metres from the centreline, and there it took 53 to 75.

**The rule.** FAA JO 7110.65CC 3-7-2, effective 24 December 2026, read on the pointsixtyfive.com copy: "During arrival operations, ensure the following: An aircraft/vehicle has completed crossing prior to an arriving
aircraft crossing the landing threshold".

**What changed** (`arrivalBeforeAcross`, in `crossing_time.go`). A crossing is refused for an arrival that would be a mile out before it is over: one mile, and what the arrival flies in 20 seconds and the taxi at 15 knots.
The taxi is to the far hold line and 20 metres more. Past the end, more than 150 metres from the runway, it is to the centreline, where the crossing already counted as over. Never less than three miles. A crossing's turn against the departures (T97) is asked the same.
One that only goes past a hold line on its own side is as it was.

**Decided** by the coordinator of this work: the longer wait, and not a later go-around.

**What a pilot hears.** The same words. An aircraft waiting to cross past the end of a runway can hear "hold short, traffic four mile final" where it would have been cleared.

**Worked out on the recordings, not flown.** The distances were compared with every crossing given at 35L, with nobody else moved.

| | kden/12 | kden/13 |
| --- | --- | --- |
| crossings given, and how many of them now wait | 25, 2 | 24, 3 |
| arrivals that went around for one of those | 0 | 3, the three above |
| minutes more for those that wait | 2.7, 5.6 | 1.1, 1.3, 1.1 |

The minutes are to the next gap. Those in line behind them were not counted. Of the two in kden/12, both missed by 0.05 miles.

**Limits.** An aircraft that starts later than 20 seconds, or taxis slower than 15 knots, can still be in the way. The arrival then goes around as before.

**Tests.** `TestACrossingRoundTheEndIsNotGivenToOneAnArrivalWouldGoAroundFor`, `TestACrossingWaitingForAnArrivalHasNoTurnAgainstDepartures`. Not flown and not verified in the simulator.
## T129: an arrival went around for an aircraft already turning off

**What happened.** Simulated Denver, 30 December 2026 (kden/13). SWA3428 (128.79 minutes) and AAL2762 (141.19) were sent around a mile out, 24 seconds from the threshold. VOI1760 and SWA189, which had landed
ahead of them, were 60 metres off the centreline 4 seconds after the one call and 2 seconds before the other. UAL1607 (43.89) had its clearance only 0.8 miles out, and went around before it was said.

**Why.** Two things. A landed aircraft kept the runway until its tail was past the hold line (T130), about 14 seconds after its tail was past the edge. And an arrival a mile out went around for anybody within
75 metres of the centreline, whatever they were doing.

**The rule.** FAA JO 7110.65CC, effective 24 December 2026, read on the pointsixtyfive.com copy.

- 3-10-3: "Separate an arriving aircraft from another aircraft using the same runway by ensuring that the arriving aircraft does not cross the landing threshold until one of the following conditions exists ... The
  other aircraft has landed and is clear of the runway."
- Glossary, Clear of the Runway: "A pilot or controller may consider an aircraft, which is exiting or crossing a runway, to be clear of the runway when all parts of the aircraft are beyond the runway edge and there
  are no restrictions to its continued movement beyond the applicable runway holding position marking."
- 3-10-6: "Landing clearance to succeeding aircraft in a landing sequence need not be withheld if you observe the positions of the aircraft and determine that prescribed runway separation will exist when the
  aircraft crosses the landing threshold."

**What changed** (`turning_off.go`).

- A landed aircraft gives the runway back once its middle is half its published length, and at least 20 metres, past the edge. It has to be taxiing away at 10 degrees or more from the runway's course, with a hold line
  published on that side and nobody on the ground in front of it before its tail is past that line.
- It stays with Tower until it is past the line, as in T130, and "contact Ground" is said there. `TurningOff` in the state is the runway it is leaving.
- Such an aircraft no longer keeps an arrival from landing (`landingTraffic`).
- For one still turning off, an arrival is not sent around at a mile but at three quarters (`goesAroundAt`), if at its speed it will be clear 5 seconds before the arrival is at the threshold.

**Left as it is.**
- One that may not get past the line, was told to hold short of the runway beside its own, or is of a type whose length is not known, keeps the runway as before.
- A departure or a crossing still finds the runway occupied by anything moving within 75 metres of the centreline. Beyond that it can now have it some seconds sooner.

**Decided** by the coordinator of this work.

**What a pilot hears.** The same words. An arrival behind an aircraft turning off can be cleared to land as late as three quarters of a mile, where it was sent around.

**Worked out on the recordings, not flown.** The rule was copied into a script, with every aircraft 40 metres long, one ahead in the way not looked for, and nobody else moved.

| | kden/12 | kden/13 |
| --- | --- | --- |
| landings that gave the runway back when clear of it | 68 | 65 |
| seconds sooner, one in ten, half and nine in ten | 12, 14, 14 | 12, 14, 15 |
| of these, another was given the runway within 6 seconds | 38 | 43 |

All of them went on to 100 metres from the centreline within 25 seconds. SWA3428 waits at a mile and can be cleared 0.88 miles out. AAL2762 can be cleared 1.1 out, and UAL1607 1.3. UAL2360 and UAL1302 are still sent
around: the aircraft ahead of them was going straight down the runway, at 37 and 103 knots.

**Limits.** An aircraft that stops after it was clear has given its runway back. Within 43 metres or so of the centreline an arrival is still sent around for it, as before.

**Tests.** `TestAnArrivalPastTheRunwayEdgeGivesTheRunwayBack`, `TestAnArrivalThatMayNotGetPastTheLineKeepsTheRunway`, `TestAnArrivalIsClearedBehindOneThatIsClearOfTheRunway`,
`TestAnArrivalWaitsToThreeQuartersOfAMileForOneThatWillBeClearInTime`, `TestAClearedArrivalWaitsAsLongForOneTurningOff`. Not flown and not verified in the simulator.


## T133: an aircraft was cleared across with another stopped at the line in front of it

**What happened.** Simulated Denver, 31 December 2026 (kden/15, minute 51.9). SWA1795 and UAL405 were both to cross 34R past its end, at the line where Foxtrot and Bravo November meet. UAL405 had stood at it on
Foxtrot for 18 seconds and was still to call. SWA1795 was turning onto Bravo November, 95 metres from the line, and was cleared across. It went 23 metres and stopped, 72 short of the line. It could not get past UAL405, and
UAL405 was not cleared because the runway was held for SWA1795. Nobody crossed 34R or departed from it again: ten minutes later two aircraft stood in the line behind them, and one lined up on the runway with two behind it.

**Why.** An aircraft ahead in the line is looked for within 20 metres of the way to the hold line, or of the line itself, which is half the length of an airliner. UAL405 is a 737-900. Its middle was 21.7 metres from the line, so it was
missed by 1.7. SWA1795 was in the turn, where the diagram shows no way ahead of it at all.

**What changed** (`firstAtTheSameLine`, in `crossing_same_line.go`). A crossing is also refused while another aircraft, nearer to the hold line this one is to cross at, is stopped with its nose at it, or up to 10 metres short, or is
taxiing straight to it. The nose is half the published length ahead of the middle, or 20 metres where the type has none. While turning, the line is the nearest one on the aircraft's side of the runway. The one at the line goes first. It does not
count where it would itself be told to wait for the other, so two never wait for each other. One that only goes past a line on its own side (T119) is as it was.

**What a pilot hears.** "Hold short of runway three four right", and the crossing without calling again once the other has gone.

**Checked on.** The positions at the 116 crossings of Denver's runways given in kden/12 to kden/14 and the first 100 minutes of kden/15, compared in a script. SWA1795's is the only one that would have been
refused. Of 137 aircraft standing at a hold line there, two had their middle farther than 21.7 metres from it, at 25.6 and 28.3.

**Limits.** That Ground brought the two to one place is Ground's.

**Tests.** `TestACrossingWaitsForOneStoppedAtTheSameLineOnAnotherTaxiway`, from the recorded positions, `TestACrossingWaitsForOneTaxiingUpToTheSameLineOnAnotherTaxiway` and
`TestACrossingDoesNotWaitForOneStoppedBackFromTheSameLine`. Not flown and not verified in the simulator.

## T134: a crossing stopped short of its hold line kept the runway for two hours

**What happened.** The same flight, after T133. SWA1795 stood 72 metres short of the hold line with 34R held for it from minute 52.2 on, to the end of the flight at 180. (The flight is not used after minute 100.) UAL1874 had
lined up at 53.7 and was never cleared for takeoff. The log had one warning, "aircraft on its crossing has stopped, and keeps the runway".

**Why.** An aircraft more than 20 metres from where it was cleared counts as on its way (T77), and one that stops on its way keeps the runway because it is past the line (T121). Round the end of a runway an aircraft can be cleared 95
metres before the line, so it can also stop before it.

**What changed** (`stoppedShort`, in `crossing_stopped.go`). A crossing is cancelled once the aircraft has stood for a minute and is

- nearer to the centreline than where it was cleared, so that it has not gone past and turned off,
- and with its middle at least half its length farther from the centreline than the nearest hold line on its side, so that its nose is not over that line.

It then goes as for one that never started: the runway goes back when the pilot has heard the cancellation and still stands, others can have it for two minutes, and the aircraft is cleared again without calling. Where it was told to
hold is kept in the cancellation, or Tower would take it to have taxied away.

**Left as it is.** One that stops past the line, or with its nose over it, keeps the runway and is logged (T121). So does one that only goes past a line (T119), and one where the diagram has no line.

**The minute is a choice.** Nobody else stopped on a crossing in kden/12 to kden/15, so there is nothing to measure it by.

**What a pilot hears.** "Cancel crossing clearance, hold position, hold short of runway three four right", a minute after it stopped. Later "cross runway three four right" again.

**Worked out on the recording, not flown.** SWA1795 would have been told at about 53.3, and 34R was free once it had heard that. UAL1874 and UAL405 could then go.

**Tests.** `TestACrossingStoppedShortOfItsLineGivesTheRunwayBack`, from the recorded positions, and `TestACrossingStoppedAtOrPastItsLineKeepsTheRunway`. Not flown and not verified in the simulator.

## T135: an arrival on its way to gate A6 was cleared for takeoff on runway 06

**What happened.** Simulated O'Hare, 30 and 31 December 2026 (kord/28, and the same again in kord/30). ENY4067 landed at Green Bay, asked Ground for a taxi to the gate and was given gate A6 by Delta, holding short of runway 18. Tower said to cross 18 and hold
short of runway 06, told Ground that its taxi was over, and then cleared it for takeoff on 06. It took off.

**Why.** Ground's offer of a crossing carries where the taxi goes, and for a stand that is the stand's name: "A6". `departingBeyond` read the name as it reads a runway a pilot says. That keeps the digits and the letters L, C and R and drops the
rest, so "A6" is 06, "Gate C23" is 23C, and "19A" is 19. Where a runway of that name begins just past the one being crossed, the aircraft was kept to depart from it.

**What changed** (`runwayTaxiedTo`, in `crossing.go`).

- The destination is a runway only where the whole of it is the name of a runway end the field publishes. Ground writes a runway in just that way.
- A stand can have the same name as a runway end, as 24 or 27L. Where the field publishes such a stand, the destination is the runway only if the offer also says whether another crossing follows, which Ground says for a taxi to a runway and
  never for one to a stand (G130).
- `atItsOwnRunway` (T68) read the destination in the same way, and could end a crossing round the end of a runway at the hold line of a runway with the gate's number. It uses the same function now.

No other part of Tower reads the destination.

**Left as it is.**

- An offer without a destination is a plain crossing. The aircraft goes back to Ground on the other side.
- A runway a pilot names is still read loosely, because it is said in many ways. Tower's model is told to put only a runway there.

**What a pilot hears.** On the way to a gate, "cross runway one eight" without "hold short of runway zero six", and "contact Ground" on the other side.

**Checked on.** The 273 different crossing offers in kord/28, kord/30, kmia/2 and kden/14. All 83 for a runway name its end and say whether another crossing follows. None of the 190 for a stand says it. No stand there has just the name of a
runway end, so that case is only in the tests.

**Limits.** An offer from a console older than G130 does not say whether another crossing follows. At a field with a stand of the same name its aircraft goes back to Ground once more than it needs to.

**Tests.** `TestACrossingOnTheWayToAGateGoesBackToGround`, `TestARunwayWithAStandOfTheSameNameIsStillTheRunway`, `TestACrossingRoundTheEndToAGateDoesNotEndAtTheLineOfARunwayWithItsNumber` and
`TestACrossingWithNoDestinationGoesBackToGround`. They are at Washington National and Ottawa, not at Green Bay. Not flown and not verified in the simulator.
