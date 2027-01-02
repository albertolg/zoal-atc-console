# Hardening Center

What is wrong with the enroute Center controller, what the evidence for it is,
and what was done about it.

The rule this document works under is in `CLAUDE.md`: a finding whose fix lives
outside `internal/atc/center` stops and asks.

## C1 — the aircraft had to ask for its own cruise

**Inside center, with the strip port added by approval. Found flying it,
2026-09-16.**

Reported from the cockpit: checked in with the centre after the departure
handoff, and was not cleared to cruise until asking for it.

That is not how the clearance reads. A departure leaves the gate cleared to a
level its own terminal facility owned — twelve thousand out of Ottawa, because
Ottawa Terminal stops at 12,500 — and told to "expect flight level three four
zero, one zero minutes after departure". The expect element is not manners. It
names a promise, and the controller who keeps it is whoever takes the aircraft
next. A pilot who has to ask for the level their clearance already told them to
expect has been handed to a controller who did not read their strip.

This one could not read it. `Center.identify` said "radar contact" and stopped,
and the module had **no `Strips` port at all** — so it had no way to know what
the aircraft was cleared to, let alone what it was working toward.

It is the same shape as Departure's P6, which was the same sentence in a
different seat: a position that can see an aircraft, has it on frequency, and
says nothing about the level it is climbing to.

**Fixed.** `contract.Strips` reaches Center, and a departure checking in is
answered "radar contact, climb and maintain flight level three four zero" where
the strip's `CruiseAltitudeFt` says that is where it is going.

Bounded by exactly the two rules a *requested* climb is bounded by, because it
is the same decision and this package already had both: the published boundary
says whether the level is this controller's to give, and 7110.65 4-5-2 says
whether it is the right one for the direction of flight. Neither is a preference
— a level in somebody else's airspace is theirs to assign, and a wrong-direction
level is one the aircraft would fly against everybody coming the other way.

And it says nothing at all where nothing is owed, which is most of the time: no
strip, no level written on it (C112), an aircraft already at or above the level, a
level this position does not own, or a climb-via procedure that assigns its own.
None of those is an error, none of them reaches the radio, and the pilot may
still ask.

The cruise only appears on a strip because Delivery started splitting the two
numbers (D40 in `docs/delivery.md`): `AltitudeFt` is what the aircraft may climb
to now and `CruiseAltitudeFt` is where it is going. Before that split there was
nothing here to read, so this finding could not have been fixed first.

## C2 — the arrival, and who an arriving aircraft is handed to

**Inside center, with the airport and station ports added by approval. Asked
for from the cockpit, 2026-09-16: "ctr will give me STAR then hand over to
approach."**

Two halves and they are different decisions.

### The arrival

The pilot filed `DCT TUKIR Q806 ILUSI TICAT1` and the destination publishes it:

```
CYHM procedures: 15
  STAR TICAT1   runways=[06 12 24 30] transitions=[ILUSI]
```

So clearing them for it invents nothing. The name is on the strip's route and on
the field's plate, matched exactly the way Delivery matches a SID — by whether
the word appears in the filed route, never by shape.

"Cleared via the TICAT one arrival" is the whole instruction. The track and the
altitudes are printed on a chart the pilot is holding, and an enroute controller
reading them out would be reciting a plate at somebody looking at it.

Once, and only where there is one to give: a strip naming a procedure the field
publishes, and an aircraft close enough that the arrival is the next thing it
flies. A route naming no published arrival gets none.

### The handoff, which is not the boundary's to decide

This is a deliberate departure from how every other handoff here works, and it
has to be. The column over Hamilton, out of the live dataset:

```
  3000 -> CYHM_TWR   tower    HAMILTON   119700000
  4000 -> CYHM_TWR   tower    HAMILTON   119700000
  5000 -> CZYZ_CTR   center   TORONTO    119700000
 12000 -> CZYZ_CTR   center   TORONTO    119700000
 18000 -> CZYZ_CTR   center   TORONTO    119700000
```

There is no terminal area over the field at all — the tower's zone, and then
Toronto Centre to the top. A handoff decided by the published boundary sends an
IFR arrival from the centre straight to the tower and skips the approach
controller that sequences it.

The field does publish one:

```
destination approach: CYHM_APP   Toronto Terminal APP   119700000
```

So an arrival goes to the approach control **its destination publishes**. The
facility serving a field is a fact about the facility rather than about a volume
somebody drew, and this is the mirror of the departure side, where Tower hands
to Departure by coordination rather than by asking which volume the aeroplane is
in.

Two things about it are worth saying plainly.

**It uses a distance, and `CLAUDE.md` says handoffs do not read distance from
the field.** That rule is right for a boundary this console can see, and there
is no boundary here to read. Real facilities transfer arrivals at a published
line or a point in a letter of agreement and the dataset has neither, so the
number is named and defended rather than hidden: fifty miles for the transfer,
a hundred and fifty for the arrival clearance, which is about where a jet leaves
the flight levels.

**A field with no approach control is left alone.** There the boundary decides
it like every other handoff and the tower is the answer, which is correct for a
field that has no approach control.

### Two positions, one channel

Hamilton publishes `CYHM_APP` "Toronto Terminal APP" and `CYHM_APP_2` "Toronto
Terminal DEP", and both are 119.700 — two sectors of one facility reached on one
channel. The rule was "a field working several positions for a role gets none,
because naming the wrong one is worse than naming none", and it would have
refused to hand anybody off at Hamilton. It now asks about the channel rather
than the count: several positions agreeing on one frequency are one thing to
say. Several frequencies still get nothing.

### Centre to centre

Already worked, and now carries something. `CTR-HANDOFF-001` hands to whoever
owns the sky, so CZUL to CZYZ fires at the boundary west of Ottawa without
anything new — but the coordination that went with it carried a callsign and no
level, because `assignedAltitude` fell back from "what this controller assigned"
straight to "what the pilot said" and skipped the strip in between. A handoff
carrying only a callsign is an introduction. It reads the strip now, in the
order of how sure each answer is: what this position assigned, then what the
clearing position wrote down, then hearsay.

## C3 — the second centre inherited the first one's handoff

**Inside center. Found flying it, 2026-09-18.** The flight was thirty-three
miles off Toronto with the arrival cleared and nothing left that could happen to
it.

```
center state: {"identified":true, "assigned":{"altitudeFt":8000},
               "handedTo":"center", "arrival":"IMEBA9", ...}
aircraft:     44.1006,-79.1301  14,999 ft  33.2 nm from CYYZ
CYYZ:         CYYZ_APP "Arrivals" 132.800, IMEBA9 published with TUKIR transition
boundary:     CZYZ_CTR at every level over the aircraft
```

Everything needed was there. The arrival had been matched off the filed route
and cleared, the destination publishes exactly one approach control, and the
aircraft was well inside the range at which it should have been handed to it.

Controller state is private to a **role** and a flight, not to a position. Every
centre a flight crosses shares one of them. So Montreal handing the aircraft to
Toronto wrote `handedTo: center` into the state Toronto then works from, and
both `handoff` and `toApproach` open with:

```go
if state.HandedTo != "" { return }
```

Toronto read that as "I have already handed this aircraft on" and would never
hand it to anybody again — not to the approach control, not to the next centre,
not anywhere. The aircraft was done being controlled the moment it crossed a
sector boundary.

**Fixed.** The handoff records the station that did it, and the gate asks
whether *this* position has handed the aircraft on rather than whether anybody
has. "Somebody handed this aircraft on" was never the question.

A state written by an older console carries no station, and that falls back to
the old behaviour deliberately: it stops a position handing an aircraft on
twice, and the worst it costs is the handoff this finding is about.

The regression test was checked against the old behaviour rather than assumed.

It is worth noting what else is shared for the same reason and is fine: the
assignment is the aircraft's current cleared level whoever gave it, and the
arrival is cleared once and stays cleared. `HandedTo` was the only field that
meant something about a position rather than about the flight.

## C4 — one gate ate the arrival, both handoffs and the descent

**Inside center. Found flying it Toronto to Montreal, 2026-09-23. Fixed.**

The pilot reported three things missing: no handoff from Toronto Centre to
Montreal Centre, no descent, and no arrival procedure. They are one defect.

`observe` began:

```go
if !state.Identified {
    return contract.Outcome{NoActionReason: "center_has_not_identified_this_aircraft"}, nil
}
```

AC21 checked in with Toronto Centre and was never recorded as radar contact, so
that line refused **897 world changes** while the aeroplane sat inside CZYZ's
airspace on CZYZ's frequency, plainly being worked: this position had already
issued it flight level three three zero and taken the readback. The pilot-facing
paths are not gated, so from the cockpit Centre was answering normally. Nothing
observational ran at all.

Everything `observe` does was behind it, in the order the pilot should have had
it:

| owed | why it never came |
| --- | --- |
| the arrival procedure | `clearArrival`, due at 150 NM and the aircraft was ~100 NM from CYUL |
| the handoff to Approach | `toApproach` |
| the handoff to Montreal Centre | `handoff`, at the published boundary |

The last one is the trap, and it is what makes this worse than a missed call.
Once the aircraft crossed into CZUL, the station resolved to the position that
owns the sky — and **that position cannot address a pilot still tuned to the one
behind them**. 308 further outcomes committed
`aircraft_not_addressable_on_center_frequency`. Three requests for lower went
unanswered. The pilot found Montreal themselves:

```
16:45:01 PILOT  ...when are we expecting to lower our attitude and which arrival are we going to fly?
16:45:04 CENTER AC21, unable, Center has no information on that.
16:48:08 PILOT  Toronto's centre AC21 requests lower attitude.
16:48:31 PILOT  Toronto Centre AC21 requires lower attitude.
16:49:36 PILOT  Montreal Center AC21 with you descend to flight level 250 via 295.
```

**The gate moved rather than went.** Identification is about whether this
position can point at a radar return and tell somebody where it is, which is
what a traffic call needs and what it now guards. It is not about whether an
aeroplane that was coordinated to this position and has reached the edge of its
airspace gets handed on: that must never wait for anything, because the aircraft
leaves either way and the only question is whether anybody is talking to it.

The outer gate is untouched. A pilot who is not listening is still not somebody
to transmit at.

**Why it was never identified is a separate question and is not answered here.**
The check-in was judged and produced no radar contact; the prompt has the right
example for it (`"montreal center, november one two three, flight level two
three zero"`), so this is a judgement to reproduce against the real model rather
than a rule the prompt is missing. Recorded for its own round — and the point of
this fix is that it should not have mattered.

**Left open: nothing plans a descent.** This position assigns the level a pilot
asks for, bounded by its airspace, and has no top-of-descent of its own. The
requests above would have been answered once the aircraft was addressable, but
an enroute controller that never offers lower is still a gap rather than a bug,
and it wants the arrival's published altitudes to say anything sensible. C2's
territory.

## C5 — the handoff has to happen before the line, or it never does

**Inside center. Found replaying AC21 Toronto to Montreal, 2026-09-24. Fixed.**

C4 took the identification gate off the boundary handoff, and the replay still
had Toronto Centre keep the aircraft to the line and lose it there. `handoff`
asked who owns the sky *where the aircraft is*. While that was Toronto, the
answer was "mine" and nothing happened. The first observation after the line was
already addressed to CZUL_CTR on 118.47 — the pilot was on 124.02 — so the outer
addressability gate refused it before `handoff` ran. There is no observation on
which the old rule could fire. The answer timer from a stand-by Toronto had just
given died the same way, and so did two requests for lower:

```
16:45:01 PILOT  Toronto Centre AC21 when are we expecting to lower our attitude...
16:45:01 CENTER AC21, stand by.
16:45:10        (the aircraft crosses into CZUL; every later input is Montreal's)
16:48:08 PILOT  Toronto's centre AC21 requests lower attitude.      (not routed)
16:48:31 PILOT  Toronto Centre AC21 requires lower attitude.        (not routed)
```

7110.65 5-4-5 is the rule a real controller works to: transfer communications
before the aircraft enters the receiving controller's airspace. `ahead` projects
the aircraft along its heading at its groundspeed one and two minutes out, and
if both points belong to the same other centre (or oceanic area), that one gets
the aircraft now. Two points rather than one because the replay also climbed
through a two-second slice of CYPQ's Toronto Centre sector, and a handoff to a
sector the aircraft is leaving before the pilot has tuned it is worse than none.
The terminal area is not anticipated: that transfer still happens on descent
into it, where `toApproach` already looks.

**C4's open question has an answer, and it is not this role's.** AC21's check-in
("Toronto Centre AC21, flight level 12000") was never identified because it
never reached Center. The pilot keyed up while flipping from 128.8 to the new
channel; the gateway stamps a turn with the freshest telemetry, which was 1.1 s
old and still said 128.8, and at 12,900 ft nobody staffs 128.8 there, so routing
dropped it as a call on an unstaffed channel. That is the shipped `audio_start`
carrying no frequency, recorded in `CLAUDE.md` as the gateway's to stamp with
its uncertainty. What to do about it belongs to the gateway and routing.

## C6 — an arrival's descent was refused as a wrong-direction level

**Inside center. Flown into Montreal, 2026-09-25. Fixed.**

```
15:00:31 PILOT   Control center is E21 request flight level 220.
15:00:31 CENTER  AC21, unable wrong direction altitude.
```

Sixty miles from CYUL and descending for the arrival, eastbound, an even flight
level was refused under 7110.65 4-5-2. That table is for aircraft cruising past
each other; 4-5-3 excepts aircraft climbing and descending to and from their
fields. A requested level below the aircraft, within the arrival range of the
destination on the strip, is now assigned without it. Cruising, the table still
applies.
## C7 — nothing planned a descent

**Inside center. Flown into Montreal, 2026-09-25. Fixed; closes C4's open half.**

```
14:56:18 PILOT   Toronto Centre is C21 request lower attitude.
14:56:44 PILOT   Toronto Centre AC21 which arrival are we expecting today?
14:57:31 PILOT   Toronto Centre AC21, when are we expecting lower altitude?
14:57:34 CENTER  AC21, unable, Center has no information on that.
```

The pilot asked for lower three ways and got a level at a time only when they
named one. `descend` now plans it: with the destination on the strip, the lowest
level this position owns over the aircraft — never below ten thousand feet, where
the terminal area takes over — is given as "descend and maintain" once the
aircraft is inside a three-to-one profile of it plus ten miles. It is given once:
an assignment already at or below the target is the descent already given,
whether planned or asked for. It runs after the arrival clearance and before the
handoff to the terminal facility, so the arrival is handed over coming down.

What it does not do: descend via the procedure's own published altitudes. That
wants the STAR's constraints decoded to the fix, which the dataset does not yet
give this position.

## C8 — a position was named by its abbreviation and its role

Replaying CYYZ → CYUL, the approach handoff said "contact Montreal Arr Approach
one one eight point niner". The field publishes the position as `MONTREAL ARR`;
"arr" was not a word the naming recognised as a position, so the role was
appended to it and the abbreviation was read out as a word. The position is
called Montreal Arrival.

A published name is now said word by word from one table that knows both the
full words and the abbreviations the source data writes — ARR, APP, CTR, DEP,
TWR, GND, TML — and says each as the word it stands for. An abbreviation after a
name that has already said what it is repeats it and is dropped, so
`Toronto Terminal APP` is Toronto Terminal. Departure and Oceanic name positions
the same way and carry the same table.

## C9 — a pilot asking for the frequency change had no answer

At CYUL, 48 miles out and descending, the pilot asked "request frequency change
to Montreal Approach". Center had no act for it, so the call went to the answer
sheet: "stand by", then "unable, Center has no information on that". The
pilot found Approach themselves.

`frequency_change_request` is now one of Center's intents, answered by the same
decisions the radar makes: the destination's approach control inside fifty
miles, then whoever owns the sky ahead. A pilot asking before either is due is
told "remain this frequency". One who was already handed on hears the same
contact instruction again, which is kept on the handoff event for exactly that.

## C10 — the filed arrival was not something Center could say

At Toronto Centre, two hundred miles from Montreal, the pilot asked "which
arrival are we expecting today?" and was told "unable, Center has no information
on that". The strip named HABBS7 the whole time; the answer sheet only offered
an arrival once this position had cleared it, which happens a hundred and fifty
miles out.

Before the clearance the sheet now offers the filed arrival as
`expected_arrival`, said "expect the HABBS seven arrival" — telling a pilot what
to brief, and clearing nothing. After it, the cleared arrival is said as a
procedure name rather than read out as an identifier.

"Weather on route" still gets the honest answer: Center holds no weather along
the route, and naming some would be the model's.

## C11 — radar contact, again and again

Replaying CYYZ → CYUL, Montreal Center answered "Montreal Centre, AC21 with
you" with "radar contact" three times inside a minute, and Toronto said it again
five minutes after it first had. Every call that looked like a check-in was
identified afresh.

The state records which position identified the aircraft. A check-in to the
position that already did gets whatever climb is still owed, or "roger". It is
by station rather than a flag because every centre a flight crosses shares one
state: Montreal taking an aircraft from Toronto still says radar contact.

## C12 — the arrival read back was checked against a level

From the cockpit: "AC21, cleared via the HABBS seven arrival", read back
"cleared via the HABBS 7 arrival, AC21", was answered "negative. climb and
maintain flight level three three zero" — twice. The level had been assigned and
read back correctly long before. Center checked every readback against its
level assignment, the only instruction it tracked, and the arrival clearance was
never something a readback could be checked against.

The arrival clearance is an instruction of its own now, with its words and
whether it came back. A readback is checked against whichever instruction is
still outstanding, the newest first; one that repeats instructions already read
back is answered with silence rather than checked again. The arrival's readback
timer is its own too, so an overdue arrival is not answered with the level.

## C13 — the aircraft Departure handed over was sent back to it

Out of Ottawa, Departure handed the aircraft to Montreal Center near the top
of the terminal area, as FAA JO 7110.65 5-4-5 wants — transfer before the
boundary, not after. The pilot checked in at 11,700 feet, still inside the
terminal area's 12,500-foot ceiling, and Center found the terminal owning that
sky and answered "contact Ottawa/Gatineau Approach". The coordination saying
Departure had given it the aircraft had arrived and been recorded, and was never
read.

An aircraft a terminal departure position handed to this one is accepted on
check-in — "radar contact" — while it climbs out of the terminal area into
this airspace. One that calls from inside a terminal area with no handoff is
still sent to the terminal controller. (Which terminal owned the sky was itself
wrong that day: Gatineau had taken Ottawa's terminal area. That is routing's
and navdata's, fixed separately.)

## C14 — a departure climbing out was sent back to the tower

Out of Ottawa, the pilot of a departure on the wrong frequency tuned Montreal
Center and called at 2,500 feet, still inside the tower's zone. The smallest
volume over the aircraft was the tower's, so Center answered "contact Ottawa
Tower one one eight point eight" — the position that had just handed the
aircraft on.

The tower's zone contains every aircraft climbing out of its field for the
first few miles; a departure there belongs with Departure, the controller whose
sky it is climbing into (FAA JO 7110.65 5-4-5). Where the owner of the sky is a
tower, the aircraft is airborne and its strip says it departed that field,
Center now sends it to that field's Departure. An aircraft that departed
somewhere else, or a field with no Departure, still hears the tower.

## C15 — a check-in before the boundary reached nobody

Edmonton handed AC21 to Vancouver Centre on 120.675 a minute short of the
boundary (FAA JO 7110.65 5-4-5: communications are transferred before the
aircraft enters the receiving controller's airspace). "Vancouver Centre, AC21
with you" was keyed up at 115.12 west with the line at 115.15, still in
Edmonton's sky, and routing dropped it as a channel nobody staffs: it matched a
call only against the facilities whose sky the aircraft was in at that moment.
Nobody said "radar contact". The Winnipeg and Edmonton check-ins before it were
answered only because the pilot happened to call after crossing.

The fix is routing's, not this role's (`internal/routing`, asked for by the
pilot after the finding): a call nobody over the aircraft works is matched to a
centre or oceanic position the aircraft will be in one or two minutes along its
track — the same lead the handoff uses — or was in one or two minutes ago, for
the readback to the centre just left. Only centres, and only an exact channel.
## C16 — the arrival was cleared without its altitudes, and the descent came too late for them

Into Vancouver on CANUC7, Center would have said "cleared via the CANUC seven
arrival" at a fixed 150 miles and "descend and maintain one zero thousand" at
about 97, from a three-to-one profile to ten thousand measured to the airport
plus a ten-mile margin. Two things wrong with that. "Cleared via" is a route
clearance: with an altitude assigned on top of it, none of the procedure's
published altitudes is mandatory. And CANUC7's first restriction off 08 and 13
is VITEV at or below FL190, forty-three miles from the field — started at 97
miles the aeroplane is still near FL210 there.

An arrival whose legs publish an at, at-or-below or between restriction is now
cleared once, with them: "descend via the CANUC seven arrival" (FAA JO 7110.65
4-5-7, AIM 5-4-1), which is the route and the descent in one. It is said where
the aircraft has to start down to meet the first restriction it is above: the
restriction's track miles, counted from the aircraft to the arrival's first fix
and then fix to fix, against three miles per thousand feet to lose plus the
miles flown at the aircraft's own groundspeed in the two minutes it takes to say
it, read it back and start down. The destination's runway in use picks the
runway transition — off 26L/26R the restriction is STAVE at 12,000, which needs
the descent sooner — and without one the most demanding transition plans it. An
arrival with no published altitudes keeps "cleared via" and the profile descent,
whose margin is now the same groundspeed lead rather than ten fixed miles.

## C17 — descending via, the handoff still said the cruise level

Two gaps C16 left. Handed to the terminal controller after "descend via", the
coordination carried the level the aircraft was last assigned — the cruise —
because nothing replaced it, and a pilot asking what they were cleared to was
told to maintain it. And the descent was planned straight through ten thousand
feet as if nothing happened there, when an aircraft has to slow to 250 knots
(14 CFR 91.117(a), CARs 602.32) before it can carry on down.

Descending via an arrival is a clearance to its lowest published altitude, so
that is what the handoff carries — off 26 at Vancouver, GOPAD's 9,000 — and
asked their altitude the pilot is told "descend via the CANUC seven arrival".
A restriction below ten thousand feet now also needs a mile of level flight for
every ten knots the aircraft is above 250, from the indicated airspeed it
reports; the flight projection carries that airspeed now, which it had been
decoding from telemetry and dropping. At cruise the reported airspeed is the
cruise one, which is usually below the speed an aircraft descends at, so the
allowance is the least it can be rather than the most.

## C18 — "request lower" was asked what level, with the descent already planned

Into Vancouver, a minute before Center cleared AC21 to descend via CANUC7 on
its own, the pilot asked twice — "requests lower altitude", "expecting lower
altitude" — and was told "say requested altitude" both times. The prompt had
nowhere to put a request that names no level, so it reached the policy as an
altitude request without one, and the only answer to that was the question.

A request naming no level now carries which way the pilot wants to go
(`direction`, center-judge-v4). For an arrival asking for lower, this position
answers from the descent it has already planned: due now, it is given — "descend
via the CANUC seven arrival", or "descend and maintain" where the arrival
publishes no altitudes; not yet due, "expect descent in seven five miles", the
miles until it rounded up to the next five (FAA JO 7110.65 4-5-7); already
descending via, the clearance again. A request for higher, or for lower with no
plan behind it, is still asked for the level.

The new slot has not been measured against the model: Center has no corpus for
`make test-model`, and the examples in the prompt are the only evidence the
model will use it.

## C19 — a runway question was asked for the pilot's request

Into Vancouver, "which runway are we expecting today?" was stood by and then
answered "say your request": the answering call ran out of its budget, and had
it finished, nothing on Center's sheet was about a runway, so the best it could
have said was "unable, Center has no information on that".

The runway is not this position's to give. Approach assigns it and the field's
ATIS broadcasts the one in use (FAA JO 7110.65 4-7-10), and that is what a real
centre says. The sheet now carries `landing_runway` wherever the destination
publishes an approach position, described as not this position's, and the
answer to it is the referral: "Vancouver Terminal will assign your runway,
check the ATIS". No runway is named. A question the model cannot place is still
asked for again, as before.
## C20 — "descend via" left the pilot to guess which runway transition

CANUC7 publishes different altitudes off each runway transition: VITEV at or
below FL190 off 08 and 13, STAVE between 12,000 and 9,000 off 26. Center already
planned the descent from the destination's runway in use, and then said only
"descend via the CANUC seven arrival" — so the pilot was cleared to meet
restrictions without being told which set.

Where the runway in use is known and the arrival's runway transitions differ,
the clearance now says which: "descend via the CANUC seven arrival, landing
west" (FAA JO 7110.65 4-5-7). The landing direction is the compass point the
runway lands toward, and it is used where it names the transition uniquely;
where two runways landing the same way fly different transitions, the runway
transition is named instead — "runway two six left transition". An arrival
flown the same way off every runway, or a runway not known, says nothing more.
The repeat of the clearance and the answer to "what are we cleared to" say the
same words.

Checked against FAA phraseology only. NAV CANADA's own wording for a runway
transition on a descend-via clearance has not been verified.

## C21 — "contact Arrival Low Inner"

Into Vancouver, the handoff to the terminal controller said "AC21, contact
Arrival Low Inner one three three point one". That is CYVR's 133.1 exactly as
apt.dat publishes it: the sector of the arrival airspace it works, and nowhere.
A controller says "contact Vancouver Arrival".

A published name made only of position words, sector words (north, south, low,
high, inner, outer and the like) and numbers is now said as the field's city —
apt.dat's own `city`, not a guess from the airport's name — and the kind of
position the name says: "Vancouver Arrival", "Toronto Ground". A name that
already says where, "Toronto Terminal" or a centre's "MONTREAL", is kept. Every
place Center names another position goes through it: the handoffs, the answer
to a frequency-change request, a level that is somebody else's, and the runway
referral.
## C22 — "repeat last transmission" was stood by

Straight after the handoff into Vancouver, "Vancouver Centre, AC21, repeat last
transmission please" was heard perfectly, placed on no list, stood by and sent
to the answering model — a minute or more for a frequency the pilot needed now.
Center had no act for a pilot asking it to repeat itself.

`say_again` is now an intent (center-judge-v5): "say again", "repeat the last
transmission", "didn't copy that". Every transmission this position makes is
recorded with its category, and the answer is the last one, said again in the
same category — an instruction is still an instruction and still wants its
readback, whose timer keeps running from when it was first issued. With nothing
said yet there is nothing to repeat, and that is "say your request".

## C23 — handed over early, then handed straight back

In the four-aircraft convoy replay out of Ottawa (5 October), every aircraft
crossing the Montreal/Toronto line was told "contact Toronto Center" by Montreal
and, about twenty seconds later, "contact Montreal Center" by Toronto. Montreal
was right: a transfer is completed before the aircraft enters the next
controller's airspace (FAA JO 7110.65 5-4-5), so it handed over with the line a
minute ahead. Toronto then asked who owned the sky overhead, got Montreal — the
aircraft had not crossed yet — and handed it back. Center state is shared by
every centre a flight crosses, so `HandedFrom` already said who had just done
the handing.

A centre no longer hands an aircraft back to the position that handed it over
while the aircraft's own track, one or two minutes ahead, takes it into this
position's sky. An aircraft that turns back toward the old centre is handed
back as before.

The first fix covered the radar and not the radio. Rerunning the convoy with it,
the loop had moved to the check-in: "Toronto Centre, AC21 with you", still east
of the line, was answered "contact Montreal Center", because the check-in asks
the same question of the sky overhead through its own path. Both paths now ask
one predicate, `handedHereEarly`, so the exception cannot be in one and not the
other. A check-in from an aircraft handed here early is identified here.

## C24 — "unable, expect it from Toronto Center", said by Toronto Center

DAL114 out of CYYZ on 7 October was handed to Toronto Centre at 11,700 feet,
before the terminal boundary as it should be (FAA JO 7110.65 5-4-5). It checked
in and heard "radar contact" with no climb toward its filed FL400. Three minutes
later it asked for FL400 and heard "unable, expect it from Toronto Center" —
from Toronto Center. It asked to be handed to the next centre, was told "remain
this frequency", and six minutes on, west of the terminal area, the same request
was approved.

At its position the sky at 12,000 feet is the terminal's and the sky at FL400
is Toronto's (`CYTZ_APP` and `CZYZ_CTR` in the published airspace). The check
compared those two owners with each other and found them different, when the
question is whether the level is this position's. It is now asked that way: a
level in this centre's own sky is given wherever the aircraft is climbing
through, and a level in another centre's sky is still refused with its name.
The filed level is offered at check-in again for the same reason.

## C25 — two aircraft cleared to one level four miles apart

With two pilots out of CYYZ on 7 October, Toronto Centre cleared AC21 to FL400
and, six minutes later, DAL114 — about four miles behind it on the same route —
to FL400 as well. They climbed through each other's levels 0.17 NM apart with
1,130 feet between them, and levelled off together at FL402 three and a half
miles apart. The only thing Center did about the other aircraft was call it as
traffic, which is an advisory (2-1-21) and not separation. En route radar
separation is 5 miles below FL600 (5-5-4) or 1,000 feet up to FL410 (4-5-1).

Nothing separated anybody because each controller decides for one flight and
its state is private to that flight; the level one aircraft had been given was
not anywhere another could see it.

Every level this position assigns now goes into a shared record,
`contract.Levels`, the way a runway hold does. Before giving a level Center
projects both aircraft along their tracks, each changing level toward the one it
has been given, until the level is reached and a few minutes beyond, and a level
that would come inside both minima is not given. What is given instead is the
nearest separated level for the direction of flight: "unable flight level four
zero zero due traffic, climb and maintain flight level three eight zero, expect
higher". The rest is owed, and given without the pilot asking once the traffic
is clear. A loss predicted inside two minutes, whoever caused it, is a safety
alert (2-1-6): "traffic alert, twelve o'clock, eight miles, flight level three
five zero, A339, advise you descend and maintain flight level three four zero
immediately", once per encounter.

Not yet: vectors and speed as separation. Departure and Approach record and
separate their levels the same way (P23, A8).

## C26 — two aircraft in trail cleared to one level

Replaying AC21 and DAL114 together through C25's separation, Center cleared
DAL114 to FL400 at 15:07:52 while AC21, 2.8 miles ahead on the same route, held
FL400 already; they ended up 914 feet apart, one directly above the other. The
check projected both along their headings for the eight minutes the climb would
take, and a few degrees of difference between two aircraft flying one airway
carried them more than five miles apart on paper.

Two aircraft going the same way (tracks within 45 degrees) and already inside
the lateral minimum are in trail, and they stay together whatever a straight
line says; their final levels now have to be separated vertically before any
projection is asked. Departure and Approach apply the same rule with their own
minimum. A safety alert's resolution is also said as a climb or a descent from
where the aircraft is, so an aircraft climbing behind another is stopped below it
with "climb and maintain" rather than told to descend.

## C27 — the safety alert read back as if it were a clearance

In the same replay a safety alert was kept as the assignment's words, so its
readback was checked against the whole alert and every reminder and correction
said it again: "verify readback. traffic alert, six o'clock, one miles, one two
thousand, A339, advise you descend…" and "negative. traffic alert…", up to eight
times, with the traffic's position minutes out of date. An alert is said once
(FAA JO 7110.65 2-1-6); what is read back is the instruction in it. The
assignment now holds the resolution alone — "descend and maintain one zero
thousand" — and that is what is checked, reminded and corrected. Departure and
Approach do the same.

## C28 — a check-in owed a climb, answered "radar contact" and nothing more

Replaying AC21 and DAL114 together, AC21 checked in at twelve thousand behind
DAL114, which was climbing to FL400. Both had filed FL400. AC21 heard "Alfa
Charlie two one, radar contact." and nothing about the level its clearance had
told it to expect. Four minutes later it asked, and only then heard "unable
flight level four zero zero due traffic, expect higher". Center had already
recorded the level as owed at the check-in, and said nothing about it.

The check-in gives the rest of the climb when a separated level exists. When
traffic holds every level between the aircraft and the one it filed, it now
says so, the way a request for that level is answered: "radar contact, unable
flight level four zero zero due traffic, expect higher". A second check-in that
is still waiting gets the same words instead of "roger". The level is given
without being asked for once the traffic is clear.


## C29 — the descent planned from where the arrival begins, not where the aircraft is

Flown live on 22 October, CYOW to CYYZ on DCT TUKIR IMEBA9. TUKIR is a few
miles southwest of Ottawa and is where the route joins the arrival's TUKIR
transition. Over Lake Ontario, about a hundred miles from Toronto at FL345,
the pilot asked for lower and Toronto Centre said "expect descent in one four
five miles". The FMC put the top of descent five miles ahead.

The descent was planned in track miles from the aircraft to the arrival's
first fix and on from fix to fix (C16). The first fix was TUKIR, long behind
the aircraft, so the count went back to TUKIR and forward again. Now it starts
from the end of the leg the aircraft is nearest, or from the first fix if the
aircraft has not reached the arrival. A restriction on a leg already flown no
longer sets the plan either.

## C30 — the first call to Toronto Centre read as a readback

Flown live out of CYYZ on 22 October. The first call to Toronto Centre was
"Toronto Centre, Air Canada 21, climb, flight level 370, passing 17,000". The
model read it as a readback at 0.98 confidence, and twice more with the same
shape of words. Center had told the aircraft nothing yet, so the readback path
found nothing to check and said "say again" all three times. Only a bare "with
you" was read as the check-in.

A readback to a position that has not identified the aircraft is now its check-in.
Nothing that position said can be read back to it yet, and a first call that
reports the level being climbed to is what a check-in is. The level said is the
one reported. The judge prompt (center-judge-v7) also has the climbing-and-passing
check-in as an example. That has not been measured against the model:
Center has no corpus for `make test-model`, and the policy above does not depend
on it.

## C31 — FAA runway-transition wording in Canadian airspace

Flown live into CYUL on 22 October. Montreal's HABBS7 publishes a different
route off each runway: RW06L ends at XULTA, RW06R at FULFO, and RW24B goes
another way. With both 06 runways landing the same way, C20's rule named the
transition: "descend via the HABBS niner arrival, runway zero six left
transition". That is FAA phraseology. The FAA examples name a STAR's runway
transition ("descend via the SITEE two arrival, runway 26L transition"), and a
controller changes it the same way. NAV CANADA's RNAV phraseology (v1.0, June
2020) names a STAR's transitions only by their enroute fix ("recleared KATIE
two arrival, POLTY transition"), and a Canadian controller gives the runway as
the one to expect.

At a Canadian field (the airport's own country, "CAN") the arrival clearance
now says "expect runway zero six left" whenever the runway in use is known,
whether or not the landing direction alone would have named the transition.
Everywhere else the FAA wording of C20 stands.

Open, and not decided here: whether a Canadian controller says "descend via"
at all. In Canada published STAR altitude restrictions stay mandatory unless
ATC cancels them ("all STAR altitude restrictions cancelled"), and NAV CANADA
suspended "climb/descend via" phraseology in June 2017. Whether that suspension
still stands needs NAV CANADA's current MATS and TC AIM RAC 9.2, which were not
available here. This position still says "descend via" at Canadian fields.

## C32 — the next journey's check-in answered from the last one

Flown live on 22 October: CYYZ to CYUL, then CYUL to LOWW under the same flight,
without "new flight" pressed between them. Montreal Center's record still held
the first leg: the HABBS7 descend-via, the handoff to Approach, its own
identification. The second leg's check-in got "roger" rather than radar
contact, and every later call was answered as if the aircraft were arriving at
Montreal. The pilot thought ATC had lost the flight plan.

The airport rule (T16, G54, P25, A10) left Center and Oceanic out on purpose,
because their record has to carry over from one centre to the next within a
journey. What marks a new journey is a new clearance. Center now records the
strip's clearance ID it is working, and an input under a different one starts
from nothing, the way "new flight" does. Delivery clears an aircraft only on
the ground, so this cannot fire in the air. Oceanic does the same, and now
reads the strip for it.

## C33 — "request direct ANTEG" had no act

Out of CYUL for LOWW, level with Montreal Center, the pilot asked twice for
direct ANTEG, the first fix on the filed route (`DCT ANTEG ... BUDE2W`). Center
had no intent for it: both calls were stood by and answered from the answer
sheet, and neither was a clearance.

A direct to a point on the route already issued is the commonest amendment
there is, and the published wording needs nothing else said: FAA JO 7110.65
4-2-5, "cleared direct (fix)", with no "rest of route unchanged" because the
point is on the route. NAV CANADA's RNAV Phraseology Guide says "proceed direct
(waypoint)", and "proceed direct (waypoint) rejoin STAR" for a point on an
arrival.

Center now has `direct_request` (center-judge-v8, slot `fix`). The filed route
on the strip is placed fix by fix, with the filed arrival's fixes after it, and
the aircraft's place along it decides what is still ahead. A fix ahead is given
in the country's words and read back like the arrival clearance, on the same
timer. A fix behind the aircraft or not on its route is "unable direct": off the
route is a reroute through sectors this position does not own, and it stays
CTR-ROUTE-001's open half. The country is the position's ICAO location
indicator, whose first letter is the State that assigned it (Doc 7910): C is
Canada.

## C34 — "do you have our flight plan" was asked for the request

Out of CYUL for LOWW the pilot asked Montreal Center whether it had their flight
plan, after the check-in had been answered "roger" (C32). The answer sheet held
the assigned level, radar contact, the observed altitude and the arrival, and
not the plan, so the honest answer was "say your request".

The strip is the plan this position works from, and it is now on the sheet as
`flight_plan`: the clearance limit, the route as filed and the level the flight
asked for. Said from the strip, "I have your flight plan, cleared to Lima Oscar
Whiskey Whiskey airport as filed, requested flight level three five zero", with
the route string in the fact's detail so a question about the route is
recognised as one about the plan. Only an IFR strip with a clearance limit is
offered.

## C35 — a record from before C32 took the next journey's clearance

C32 resets the record when the strip's clearance changes. A record written
before C32 names no clearance, and it took the first one it saw as its own.
Out of CYUL for KMIA, Center still held the HABBS7 arrival into CYUL and its
handoff to Montreal Arrival: "flight level three seven zero" got "roger", and
"request direct FAWNS" got "contact Montreal Arrival one one eight point niner".

A record that has worked the aircraft and names no clearance is about another
journey, and it is reset when a clearance appears. Oceanic does the same. The
cost falls once, on an aircraft airborne at the moment a console carrying C32
first starts: it is identified again.

## C36 — flight level three eight zero refused as the wrong direction

Out of Montreal for Miami on 25 October, AC21 was cleared direct FAWNS,
southwest of it, and asked three seconds later for flight level three eight
zero — the level Delivery's clearance had told it to expect — while still on
the runway-06 heading of 048. `wrongDirection` was given the heading, called the
aircraft eastbound, and Center said "unable, wrong direction altitude" to the
even level a southwest course wants (7110.65 4-5-2; CAR 602.34).

The direction of flight is now the bearing to the next point on the cleared
route the aircraft has not passed and is more than three miles from, placed the
way a direct already places it; the heading is used only where there is no
route to read. Every level decision reads it: a request, the owed climb, the
cruise climb on check-in, separation and a resolution.

## C37 — "request flight level 370" answered "roger"

The pilot's next call came through the transcriber as "Perquas, flying level
370" from an aircraft at twelve thousand. The judge read it as a check-in
carrying a level, and Center, which already had the aircraft, answered "roger"
— which a pilot hears as a level granted. A level named by an aircraft already
identified here, a thousand feet or more from the level its transponder
reports, is not a report of where it is; it is now handled as the request it
sounds like, through every rule a request goes through. (FL370 southwestbound
is then refused, correctly, as the wrong direction.)

## C38 — "contact New York Center one one eight point five five", on 118.55

Flown live out of CYUL for Miami on 25 October. Boston handed AC21 to New York
Center on 118.55, and from then on every call on 118.55 reached a centre
position routing built from State College airport (KUNV), which publishes New
York Center's channel. The boundary named New York Center's own record
(a different station ID and facility on the same channel), so that position
read the aircraft as somebody else's and said "contact New York Center one one
eight point five five" four times to a pilot already on it, until the aircraft
crossed into Cleveland's sky. The first call on 118.55 had reached Boston's
record instead and was answered "roger" rather than "radar contact".

A centre position on the channel the pilot is talking on is now this one, as
the same station ID or facility already was: a handoff is to another
frequency, never the one the pilot is already on.

Routing's half, decided and built: a frequency is assigned to one sector of
one facility, so a handoff now names the position it sent the pilot to
(`CoordinationEffect.StationID`), and a call on that channel reaches it while
the aircraft is in or within two minutes of its sky. Boston publishes 118.55 as
well as New York, which is why the check-in made in Boston's sky reached Boston.
An airport's listing of a centre channel is where to reach that centre, not a
centre of its own, so airborne it resolves to the centre working that channel
in the aircraft's sky; on the ground it still stands.

## C39 — the arrival never given back after a safety alert

Flown into Miami on 25 October. Miami Center cleared AC21 to "descend via the
CSTAL three arrival, runway zero niner transition" at 16:30:54, and two minutes
later an A320 at flight level three four eight in the descent produced a safety
alert: "advise you descend and maintain flight level three three zero". The
alert was right. What followed was not: the A320 passed and nothing more was
said, and when the pilot asked for "descend via arrival" — twice — it was taken
as a wrong readback of flight level three three zero and answered "negative,
descend and maintain flight level three three zero".

An altitude assigned during a descend-via clearance suspends the arrival's
published altitudes until "descend via" is said again (FAA JO 7110.65 4-5-7,
AIM 5-4-1). Center now records that suspension, and gives the arrival back as
soon as the descent it publishes is separated from every other aircraft —
without waiting for the pilot, because the level only ever stood in for the
arrival while the traffic passed. A request for lower while the traffic is still
there is answered "unable lower due traffic, maintain flight level three three
zero"; a wrong readback of the level once the traffic is clear is answered with
the arrival rather than the level again. The reminder for the replaced level is
cancelled with it.

## C40 — "climb and maintain flight level two five zero" to an aircraft descending away

The same descent, at 16:38:10: AC21 was at flight level two four five, coming
down at 1,800 feet a minute, with an A21N nine miles off at flight level two six
niner. Center still believed the aircraft was going to flight level three three
zero — C39's level, never replaced — so it projected a climb back up through the
traffic and alerted with "climb and maintain flight level two five zero". It was
C39 again; with the arrival given back, where the aircraft is going is the
arrival's bottom. The safety alert now measures against that while descending
via, rather than against a level assigned before the arrival replaced it.

## C41 — "request radar vectors to avoid weather" answered "Center has no information"

At 16:36:23, with a line of cells across the CSTAL three, the pilot asked for
radar vectors around weather. Center had no act for it, stood the pilot by,
reasoned for three minutes and answered "unable, Center has no information on
that".

FAA JO 7110.65 2-6-4 is the answer: approve the deviation, with what traffic
requires, and say where to rejoin. This console has the simulator's weather
file and the conditions at the aircraft, not a radar picture of the cells, so a
heading it chose around them would be a guess; the pilot has the weather on a
screen, and the controller's part is the traffic. Center now has a
`weather_deviation` intent: "deviation left of course approved, when able
proceed direct BOOTH" — or "deviations left and right of course approved" where
no side was named — rejoining at the first fix on the route at least 25 miles
on, read back like a direct. A side with an aircraft on it within 20 miles and
inside the vertical minimum is not approved, and a deviation with traffic on
every side asked for is refused with the traffic (2-6-4 c).

## C42 — "standby" answered

At 16:33:14 the pilot said "Standby, Air Canada 21" to the safety alert. Center
stood them by in return and then answered "unable, Center has no information on
that". A pilot saying "stand by" is asking the frequency to wait, and the answer
is silence; a `standing_by` intent now says nothing and restarts the clock on
any readback still owed, so the pilot is not reminded while busy.

Not built, recorded: the pilot's "Negative" to the reminder at 16:34:23 was a
refusal of the instruction, which a controller answers with an alternative.
There is no `unable` act yet. Approach and Departure have no weather deviation
either; Departure's vectors would carry the same objection, that this console
cannot see the cells.

## C43 — after a safety alert, the aircraft left at the alert's level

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

The same audit found a third: the count of traffic advisories capped at three
per aircraft travelled with the record from one centre to the next, so after the
third call on a trip no centre called traffic again. A new station identifying
the aircraft is a new controller, and starts its own count.

Recorded, not fixed: a reminder timer set for the level an alert replaced can
fire against the alert's level, which reminds the pilot once about the right
instruction a little early. And on a tick where the boundary handoff and a
predicted loss coincide the handoff is said first, because the order is handoff
then separation; the receiving controller alerts on its first look.

C43 as first built closed an encounter against the resolution level, which is
clear of the traffic by construction, so every encounter ended on the report
after its alert. Replaying the Miami flight showed it: AC21 was climbed to
FL360 for an A320 at FL347 and five seconds later told "descend and maintain
one two thousand", back through it. An encounter now ends when the level the
aircraft is owed is clear of that traffic over twice the alert horizon, and the
owed level is not given back while any encounter is open. The same in
Departure and Approach.

## C44 — a deviation off a descend-via arrival

C41 approved a deviation the same way whether or not the aircraft was
descending via its arrival, and left the descend-via standing. A descend-via
clearance is a lateral path and a vertical one together: an aircraft deviating
around weather has left the path the altitudes are published along, cannot meet
them, and the separation the procedure provided is now the controller's to
provide by hand (FAA JO 7110.65 2-6-4, 4-5-7; AIM 5-4-1).

A deviation for an aircraft descending via its arrival now cancels the
descend-via and comes with an altitude to maintain — the thousand at or below
where the aircraft is, or the nearest separated one beneath it: "deviations
left and right of course approved, descend and maintain flight level two four
zero". The arrival is not given back on its own, unlike C39's suspension for
traffic, because the pilot is the one who knows when the weather is behind
them. They say so by asking to go direct to a fix on the arrival, which is
answered with the arrival and its altitudes in one clearance: "proceed direct
RECEK, descend via the CSTAL three arrival" (4-5-7's own example is "proceed
direct LEMON, descend via the MUDDE THREE arrival"), and in Canada "proceed
direct (fix) rejoin STAR, descend via …".

A deviation toward traffic is refused with the traffic, and where the other side
is clear it is offered — "unable deviation right due traffic, two o'clock,
niner miles, flight level three eight eight, A339, advise if able deviation
left" — rather than approved unasked, because the pilot knows where the cells
are and this position does not. With traffic on every side asked for, the
pilot is asked their intentions.

Which traffic stops a deviation is the traffic near where the aircraft is now
— within ten miles and inside the vertical minimum of its present altitude —
because a deviation is minutes long. Replaying the Miami arrival through this
change first counted every aircraft in the whole descent band out to twenty
miles, and refused the request over a B738 twenty-four miles away and eight
thousand feet below.

Not built: offering a climb or descent as the alternative, and a pilot's
emergency deviation reported after the fact.

## C45 — an aircraft off its level, never asked about

Replaying the CYUL–KMIA flight, Center believed AC21 was at flight level three
eight zero while Mode C showed it descending through the twenties (the recorded
aircraft followed the original console's "descend via"; the replayed Center had
never cleared it down). Center built on the number it held: a safety alert to
an aircraft at FL245 descending away from traffic said "climb and maintain
flight level two five zero", and later "climb and maintain flight level three
eight zero" went to an aircraft at nineteen thousand feet. Nothing asked where
the aircraft actually was.

A Mode C readout within 300 feet of a level is the aircraft at it (FAA JO
7110.65 5-2-16, 5-2-17). Center now records the aircraft reaching the level it
holds for it, and an aircraft that has reached it and is then 300 feet or more
off it is a deviation: it is asked once per level, "verify assigned altitude
flight level three six zero, showing flight level three three zero". Until it
is resolved, safety alerts are worked from the Mode C altitude and no owed level
is given back. The pilot's answer that says a level is reconciled: where they
report the assigned level and the readout disagrees at or above FL180, the
altimeter is checked, "verify altimeter two niner niner two"; otherwise a
clearance from where the aircraft is — the nearest separated thousand,
"maintain flight level three three zero" — so controller and pilot hold the
same number again.

Climbing or descending toward a level is never a deviation: the aircraft has to
have been seen at the level first, which one passing through it also is, so an
overshoot is caught by the same rule. Vertical speed is not used, because the
contract does not carry it. The 300 feet is the FAA's, used in Canada too until
NAV CANADA's figure is confirmed (the UK CAA uses 200 feet).

Not built: the altimeter check below FL180, which needs the local setting; and
the "possible pilot deviation" notification.

## C46 — "descend via the DEANS four arrival", refused three times

Into Ottawa on 26 October the readbacks reached the shared readback check as
"DENDS4", "DINGS4" and "Delta Echo Alpha November, SYRIA4" — the name whisper
had in its prompt, bent, and the same name spelled in phonetics with "Sierra
four" run together — and each was ruled incorrect, so Center said "negative"
and the whole clearance three times until the pilot used Center's own words.
The prompt already told the model that garbled proper nouns and phonetic
letters count; the model did not apply it.

Fixed in the shared check rather than here, with the user's approval: a name
the controller said and the pilot spelled is given to the model as the name,
and an "incorrect" that differs only in a spoken name's letters — five letters
or more — is the same name when the first letter and any number match within
two edits (DENDS), and a "say again" within three (DINGS). A four-letter airport
identifier is spelled, not spoken: CYUL for CYYZ is still the wrong airport. Another name, or the same name with another
number, is still wrong. The four readbacks are cases in the readback corpus.

## Found by the convoy, and not this role's

- Center calls the other aircraft as traffic now that the replay's surveillance
  is fixed. AC22 closed on AC21 at the same level to no distance at all, each
  traffic called once and nothing more; C25 is what separates them now.

- The terminal area over Pearson is published to Billy Bishop. At 12,000 feet
  west of CYYZ the smallest volume is `CYTZ_APP` "Billy Bishop Toronto City",
  not Pearson's terminal. Class C is the primary airport's, and its satellites
  are worked by that airport's approach control (AIM 3-2-4); which airport a
  terminal volume belongs to is decided in `internal/navdata` and
  `internal/routing`, not here.

## C47 — "verify altimeter two niner niner two", then the same climb over and over

Out of Ottawa, 26 October 17:26Z. AC21 was at FL380 on standard, on a day with
QNH 1024 hPa and −60 °C at altitude. The simulator's geometric altitude was
37,692 feet, and Center compared that number with the flight level, so C45's
check saw the aircraft 308 feet low.

What followed:
- Toronto asked "verify assigned altitude flight level three eight zero,
  showing flight level three seven seven".
- Cleveland asked "verify altimeter two niner niner two" (29.92 is standard).
- From then on, every time the pilot read the level back, Cleveland answered
  with "climb and maintain flight level three eight zero" and a readback
  reminder, five times in three minutes.

A Mode C transponder reports pressure altitude, and a flight level is a
pressure altitude. Below the flight levels, a controller's display corrects
the readout with the local altimeter setting, which makes it the aircraft's
altitude above sea level.

What changed:
- **The plugin sends pressure altitude.** It now sends `pressure_altitude_ft`
  (additive; zoal-atc#23), and the flight projection carries it.
- **Center and Oceanic compare it at flight levels.**
  `contract.AircraftState.ReadoutFt` returns pressure altitude at a flight
  level and altitude above sea level below the flight levels. Center's
  level-reached, deviation, verify and reconcile checks use it, and so does
  Oceanic's check of a reported level. A plugin that predates the field is
  read the old way.
- **No reissued climb.** Once the altimeter has been checked, a pilot saying
  the assigned level is their answer, and it goes where a readback goes. The
  level is never reissued to an aircraft as a correction to itself. That last
  part holds whatever the readout says.

## C48 — the goodbye stood by, and Approach unreachable for five minutes

Into Cincinnati, 26 October 17:46Z. Indianapolis Center handed AC21 to
Cincinnati Approach on 119.7, and the pilot said "One 9.7, good day". The
frequency matcher could not read "One 9.7" as 119.7, so the judge saw a remark:
off-procedure at 0.9. Center stood the pilot by and gave the remark to the
reasoning answer. That call held the model for its full 300-second deadline.
Approach's intent judgements queued behind it, and each one ran out at 55
seconds. The pilot called Approach four times and heard "say again" every
time, until the answer call failed at 17:51:26 and the next check-in was
answered in thirty seconds.

A position that has handed an aircraft on now says nothing to a doubted
reading, a readback, an off-procedure remark or an unknown call from that
aircraft, as Tower has done since the CYYZ departure. It is checked by the
station that did the handing (`handedOnBy`), because every centre a flight
crosses shares one state.

Recorded and left: the model's reasoning answer can still starve every judge
call for up to its deadline, whichever role asks. That is `internal/llm`'s
scheduling, outside this role.

## C49 — "Romeo India November Tango Echo" was RINTEG

Into Cincinnati, 26 October 19:13Z. AC21 asked for "direct to Romeo India
November Tango Echo". The judge filled the fix slot with RINTEG, a letter
nobody said and a fix nobody publishes. Center answered "unable direct RINTEG"
twice, then "say again". Only "direct to RINTE", said as a word, was cleared.

Turning the ICAO spelling alphabet into letters is a table, not a judgement.
Center now reads a run of two to five spelling-alphabet words in the
transmission as the fix itself, ahead of whatever the model wrote; a fix said
as a word is still the model's reading. The readback that followed, "cleared
direct to RENT", was accepted under C46's name tolerance, as it should be.

## C50 — no strip, no arrival: "say requested altitude" to a descend-via request

Into Toronto, 26 October 20:29Z. The console's shared store was lost mid-flight
when a redeploy restarted Redis, which runs without persistence, and Delivery's
strip went with it. Toronto Centre identified AC21 again, but "requires lower
altitude" and then "request descend via number six arrival into Toronto
Airport" (whisper's "NUBER6") were each answered "say requested altitude".
Center plans an arrival's descent from the strip's destination and route, and
there was no strip. The plan the pilot filed, KCVG to CYYZ, had been fetched
again a minute earlier.

A centre works from the filed flight plan whether or not it was handed a
strip. Center now reads destination and route from the strip, and where there
is none, from the filed plan (`contract.FlightPlans`). That covers the arrival
it clears, the arrival's transition, and the route it gives directs along.

Recorded and left: Redis running without persistence makes any restart of it
lose every flight in progress. That is deployment configuration, outside this
role.

## C51 — a climb-via departure never climbed, and alerted traffic called again

Replay of KCVG–CYYZ, 27 October.
- **No climb.** AC21 was cleared "HAGOL five departure, climb via SID, expect
  flight level three seven zero ten minutes after departure". It checked in
  with Indianapolis Center at 10,600 feet and heard "radar contact" and nothing
  else, for the rest of the climb to FL370. Center skipped every climb-via
  strip on the argument that a procedure assigning its own levels is the
  procedure's business. A SID takes an aircraft to its top altitude and no
  further. The expected level is a promise, and the radar controller who has
  the aircraft next keeps it. On a climb-via strip the expected level is the
  strip's altitude. Center now climbs to it on check-in like any other owed
  cruise, separated from everybody and in its own sky.
- **Alerted traffic called again.** A CRJ2 was the subject of a safety alert
  at 01:02:20, and was then called as ordinary traffic at 01:02:28, "two
  o'clock, six miles", as if it were news. An aircraft already alerted about is
  no longer a traffic advisory.

Recorded and left: the alert itself, and the "verify assigned altitude … showing
flight level three seven four" two seconds after it, came from comparing a
geometric altitude with a flight level. The recording predates the plugin
sending pressure altitude (C47).

## Not this role

- Oceanic separation, which is procedural (FAA JO 7110.65 Chapter 8) and is not
  built.


## C52 — Chicago, 27 October: the arrival handed to Approach at FL245

Into O'Hare on WYNDE3 Center said "descend and maintain one zero thousand" at
ninety miles from FL351 and handed AC21 to Approach fifty miles out at FL245
and 325 knots. The descent was planned on a three-to-one profile to reach ten
thousand feet at the airport itself, so it came forty miles late, and as an
open "descend and maintain" it left the rate entirely to the pilot, who flew
it at a thousand feet a minute. Approach had seventeen miles of final to lose
the rest in.

WYNDE3 publishes no altitudes, so there was nothing to descend via. The tool
FAA JO 7110.65 gives a controller for this is the crossing restriction (4-5-7c,
"cross (fix) at (altitude)"), and the note to 4-5-7 says controllers issue
clearances that conform with normal aircraft capabilities and need no
last-minute amendment, and that "expedite" is not to be used in lieu of a
restriction. So:

- The descent is planned to reach the level at the handoff to Approach, not at
  the airport: three miles to the thousand feet, the miles flown while it is
  said and started, and the miles to slow to 250 knots before ten thousand,
  counted along the cleared arrival's track to its fix inside the handoff
  ring. From FL340 that is about 140 miles out, where it used to be ninety.
- Where the arrival has a fix between twenty-five and fifty miles from the
  field, the descent is said as "cross (fix) at and maintain (level)", which
  makes meeting it the pilot's to plan. Where it has none, the plain descent
  is timed to reach the level at the fifty-mile handoff.
- Inside the handoff ring the arrival is Approach's to bring down, and Center
  hands it on rather than starting a descent there.

"Expedite descent" is not used: it is not always possible or safe for the
aircraft, and the restriction is the correct way to say when it has to be down.


## C53 — an emergency stood by

Center had no act for a mayday or a pan-pan. Now distress and urgency are acts
answered with what 10-2-1 needs, nothing said afterwards is stood by, 7700 is
asked about once, and an aircraft in an emergency wanting to land is handed to
the Approach (or Tower) of the airport it named — where the dataset knows it by
that name — or of the one it filed for, with the emergency on the handoff.


## C54 — an aircraft taken on a vector never turned back

Out of Toronto Departure turned AC21 left to two seven zero for traffic and
handed it to Toronto Center. The pilot checked in "flying heading two seven
zero to avoid traffic", Center answered "radar contact, climb and maintain
flight level three eight zero", and nobody ended the vector: the aircraft flew
west, away from its route, until the pilot asked to resume own navigation.
Center did not know it was on a vector — the handoff did not say and the
check-in's heading was not read — and had nothing that turns an aircraft back.

The position that takes an aircraft on a vector owns ending it (FAA JO 7110.65
5-6-2). Center now learns the heading from the handoff, which carries it, or
from the check-in, and clears the aircraft direct to the next fix on its route
("proceed direct" in Canada, "cleared direct" in the US) as soon as a straight
track there keeps five miles or a thousand feet from every other aircraft for
three minutes and nothing is waiting to be read back. "Request resume own
navigation" is answered the same way, or "unable, traffic, continue heading …,
expect direct …" while the traffic is still there.


## C55 — two centres, one aircraft, and nobody owning what was said

Into Chicago on WYNDE3, Cleveland said "cleared via the WYNDE three arrival"
and "contact Chicago Center" two seconds apart; reminded the pilot of the
arrival after handing them on; issued "cross WYNDE at and maintain one zero
thousand" after that; and Chicago, before it had identified the aircraft,
reminded the pilot to read back Cleveland's crossing. The pilot's check-in,
"Chicago Center, Air Canada 21, descend via WYNDE three arrival", was read as a
request for a level and answered "say requested altitude".

Every centre works one record of the flight, so each now keeps to its own:

- a position hands an aircraft on only once the arrival clearance or crossing
  it has just said is read back, for up to forty-five seconds;
- once it has handed it on it clears no arrival and gives no descent;
- a readback reminder is sent only by the position working the aircraft — not
  one that has handed it on, and not one that has yet to identify it while
  another has;
- a first call naming no level is the check-in, as a first readback already
  was (C30); and
- the check-in to the next position says what stands where the last one's
  instruction was never heard back: "radar contact, cross WYNDE at and
  maintain one zero thousand."

## C56 — "expect descent in eight four six zero miles" into Incheon

Into Incheon on 29 October, AC21 (filed "… SAPRA Y685 GUKDO GUKD3C") asked
Incheon Control for lower twice. It was told "expect descent in eight four six
zero miles" and then "eight four three zero miles". Between those, at 00:08:50,
88 NM from the field at FL324, it was given "cross NODUN at and maintain one
zero thousand".

Center resolves each fix of the arrival nearest the one before it. The GUKD3C
arrival runs GUKDO, KAKSO, NODUN, GC072, GC071, SEL, LASIG, and so on. SEL is the
Anyang VORTAC (37.41N 126.93E), but the lookup answered with a waypoint "SEL"
near Perth (32.03S 115.90E). `navdata.Dataset.Fix` took any waypoint of a name
before any navaid of it, wherever each was, while its comment said waypoints win
only at equal distance. The track along the arrival went to Australia and back,
about 8,500 NM. So the descend-via plan put the descent 8,000-odd miles away,
and Center fell back to the profile descent, which ends at NODUN before SEL is
reached. That is where the crossing restriction came from. "Cross (fix) at and
maintain (altitude)" is the FAA JO 7110.65 4-5-7c phraseology, and NODUN is the
first arrival fix inside the handoff ring.

Fixed in navdata: the nearest waypoint and the nearest navaid are both found,
and the waypoint wins only when it is within a mile of being as near. Not changed
here: Center does not sanity-check a track that jumps thousands of miles between
consecutive arrival fixes. With SEL in Seoul the arrival has published altitudes
all the way down (GUKDO at or above FL180, SEL at or above 13,000), so Center
should now clear it to descend via the arrival rather than give a crossing.
That has not yet been flown.

## C57 — overlapping enroute areas handed off as if they were a boundary

Departure and Approach stopped treating overlapping published volumes as a
boundary in P46/A39. Center and Oceanic still handed an aircraft to whichever
area was smallest. Where two centres' polygons, or two oceanic areas, overlap,
that is the neighbour from the first mile of the overlap, not where the
working controller's own airspace ends.

Real airspace is delegated to one controller at a time, and the transferring
controller completes the handoff before the aircraft enters the airspace
delegated to the receiver (FAA JO 7110.65 2-1-14, 5-4-5). Now, when the
smallest owner at a point is another centre or oceanic area, Center and Oceanic
ask `contract.Jurisdictions` for every area covering the point. If one of them
is their own, they keep the aircraft. "Their own" means this position, its
facility, or, for a centre, a position of its role on its channel.

Center's existing lookahead then hands the aircraft over a minute before its
own area ends ahead.

A terminal or tower volume under the centre still wins. That is airspace
delegated out of the centre's, and it remains the terminal controller's, which
is how an arrival reaches Approach.

## C58 — "verify altimeter two niner niner two" is not the phraseology

Over China on 2 November AC21 was assigned FL380, and its Mode C read FL377.
The aircraft really was low: pressure altitude 37,800 feet, sinking to 37,650.
Its altimeter was set to 29.96, forty feet from standard. Center asked "verify
assigned altitude flight level three eight zero, showing flight level three
seven seven", and the pilot answered "climb and maintain flight level 380".
Center then said "verify altimeter two niner niner two". The pilot asked what
that was.

The check is right. JO 7110.65 5-2-15 (Validation of Mode C Altitude
Readout): for an aircraft at or above FL180 whose readout differs from the
pilot's reported altitude by 300 feet or more, verify that the pilot is using
29.92. The words were not the published ones. In the current text they are
"VERIFY USING TWO NINER NINER TWO AS YOUR ALTIMETER SETTING", followed by
"VERIFY FLIGHT LEVEL" for an aircraft known to be at a flight level. Center
now says exactly that. The rule was cited as 5-2-17, which is altitude
confirmation for an aircraft without Mode C; the citations now say 5-2-15.

## C59 — a planned descent through a safety alert, and two descents for one arrival

Into Chengdu on AKDK6K on 2 November, Kunming Center said in turn:

- 02:29 "cleared via the AKDK6K arrival";
- 02:30 "descend and maintain one zero thousand";
- 02:32 "descend via the AKDK6K arrival";
- 02:34:28 a traffic alert, "advise you descend and maintain flight level
  three two zero immediately", for an A20N at FL304;
- 02:34:30, two seconds later, "descend and maintain one zero thousand";
- 02:36 "descend via the AKDK6K arrival" again.

Center's radar pass runs three things in this order: descend via, clear the
arrival, then the planned descent. The safety alert only comes after them.

- **The planned descent ignored the alert.** The alert's FL320 was above the
  planned bottom, 10,000, so the planned descent gave 10,000. That is a
  descent through the traffic the alert had just been issued about. It also
  never asked whether its level was separated, which every other level this
  position gives does (5-5-4).
- **An arrival with published altitudes got a plain level first.** The
  comment said such an arrival "is not descended here", but the only guard was
  `state.DescendVia`, which is set once descend-via has been issued. The plain
  descent and descend-via plan the start of the descent at different points,
  and the plain one came due two minutes earlier.

Now the planned descent says nothing when any of these holds:

- descend-via is suspended for traffic;
- an alert is in force;
- its level is not separated;
- the arrival has altitudes to descend via, which descend-via owns.

The 02:36 "descend via" was descend-via being given back once the traffic was
no factor (C49). That is correct, and it is unchanged.

Also seen, not changed: the arrival readback "Cleared AKD6K arrival" was
answered "negative". The transcriber dropped a letter. A real controller would
correct it the same way, and AKDK6K is too short for the readback check's
name allowance, which requires five letters or more.

## C60 — an arrival lost to Center once it was under the terminal ceiling

Into Chengdu on 2 November, Kunming Center's last radar input for AC21 was at
02:40Z, at 19,800 feet. For the next fifteen minutes the aircraft descended
through Chengdu's terminal area to 8,700 feet, six miles from the field. Center
never handed it to Approach, and the pilot asked why.

The cause was activation's custody check for a centre. It accepted the centre
on record only when the smallest volume over the aircraft was that centre. Once
the aircraft was under Chengdu's terminal ceiling, the smallest owner was
Chengdu Approach, so custody failed and no radar input reached Kunming at all.
That happened before the aircraft reached the 50 NM ring where Center hands an
arrival to its destination's approach.

A terminal area is airspace delegated out of the centre's. An arrival
descending into it is the centre's until the centre hands it on (FAA JO
7110.65 5-4-5; the same rule as C57). Custody now also accepts the centre on
record wherever that centre's own airspace still covers the aircraft, using
`contract.Jurisdictions` from #882. Center then hands the arrival to Approach
at the ring, as it was written to.

## C61 — the arrival filed is cleared whatever runway the field is using

Into Chengdu on 2 November, AC21 filed AKDK6K. Its only runway transition is
`RW02B`, meaning 02L and 02R. Chengdu was landing 20L: the wind was 170 at 4
knots, and the scenery publishes no runway-use rules. Kunming Center cleared
the filed arrival anyway, and Approach then vectored the aircraft round onto
20L at the bottom of it.

A centre assigns the arrival that serves the destination's runway
configuration. It knows that configuration from the field's information and
from the terminal facility it hands the aircraft to. Center already asks the
same runway-in-use question Approach does.

**The rule.** Center now clears the filed arrival only if it serves the runway
in use, or serves all runways. Otherwise it assigns the arrival from the same
entry point that does serve it.

- **Same entry point** means the same basic indicator. ICAO Annex 11,
  Appendix 3 names a STAR for its entry point, then a number, then a route
  letter, so AKDK6K and AKDK2E both start at AKDK.
- **Which one:** an arrival naming the runway end beats one serving every
  runway, and ties go to the first identifier.
- **What is said:** the clearance names the new arrival and which way it
  lands: "cleared via the AKDK2E arrival, landing south", or "expect runway"
  in Canada. Descend-via says the direction the same way.
- **No match:** where nothing from that entry point serves the runway, the
  filed arrival stands.

**Left for Approach.** Approach still reads the arrival from the filed route,
which says AKDK6K. Center's handoff now carries the amended `arrival`, from
#893, and Approach should read it from there when it decides whether an
arrival joins its approach (A35).

**Not done.** The amendment is re-decided while the runway in use is stable,
and it is not pinned to what was said. A configuration change between the
clearance and the descent could change it again.

## C62 — cleared via one arrival, then told to descend via another

C61 left this open. A replay of the Incheon–Chengdu flight with Center on
per-position memory (2026-11-02) produced:

```
02:29:46  CENTER  Air Canada twenty-one, cleared via the AKDK2E arrival, landing south.
02:32:37  CENTER  Air Canada twenty-one, descend via the AKDK6K arrival.
```

Every question about the arrival chose it again from the runway in use at
that moment: the descent plan, the descend-via, the answer sheet, the direct
route and the handoff to Approach. Between the two transmissions the answer
changed, and the pilot was given two arrivals. A controller amends an arrival
by saying so (7110.65 4-5-7); it never names a different one in the next
transmission.

**Fixed.** Center now names the arrival it already cleared:
- The arrival this position's record says the aircraft was cleared via is
  passed into each decision. That record comes from this position's own
  clearance or from the centre that handed the aircraft over.
- `assignedArrival` returns that arrival, provided the destination publishes
  it and it starts from the same entry point as the one filed. Only before
  any clearance is the arrival chosen from the runway in use.

**Not done.** A runway change after the clearance is not yet amended out
loud. Approach turns the aircraft onto the new runway at the bottom of the
arrival, as it did before C61.

## C63 — handed to Shanghai, sent straight back to Incheon (recorded)

From the same replay:

```
00:52:56  CENTER  Air Canada twenty-one, contact Shanghai Center one one eight point niner seven five.
00:53:37  PILOT   (on 118.975) … climbing flight level 380 via FL325.
00:53:37  CENTER  Air Canada twenty-one, contact Incheon Center one one eight point niner two five.
```

After that, the pilot's next two calls went unanswered, including "Wuhan
Center, Air Canada 21 with you" at 01:44:45. The replay retunes the aircraft to
follow the replay's own handoffs ("retuned: recorded 118.900, replayed
118.925"), so that silence may come from the replay rather than the console.
The bounce itself is a console finding. Either Incheon handed the aircraft over
while its own airspace still covered it, or Shanghai sent back an aircraft the
handoff had told it was its own. The replay's Redis was cleaned up with the
test, so the outcomes that would settle which one are gone. The next replay
should keep them: read `controller-outcome-center` for 00:52–00:54 before the
test's cleanup removes it.

## C64 — a departure handed back to the terminal area it was climbing out of

On a live flight out of Chengdu for Chongqing (2026-11-02, AC21):

```
14:03:22  PILOT   KUNMING Centre, Air Canada 21, climb and maintain flight level 190.
14:03:22  CENTER  Air Canada twenty-one, radar contact, climb and maintain flight level three seven one.
14:03:36  CENTER  Air Canada twenty-one, contact Chengdu Approach one one niner point two five.
```

Chengdu Departure handed the aircraft to Kunming at FL190, which was still
inside Chengdu's terminal area. That airspace is published under Chengdu
Approach, so Departure did not count it as its own. The check-in kept the
aircraft, because `handedUpToHere` recognised Departure's handoff. The radar
then found the terminal volume, owned by Approach, below the centre and handed
the aircraft down to it, as it would an arrival descending into it. A centre
hands an aircraft to a terminal facility when the aircraft is arriving there
(7110.65 5-4-5). A departure the terminal has already handed up is the
centre's to climb.

**Fixed.**
- `climbingOut` covers the terminal area of the field on the aircraft's strip
  as its departure field, unless that field is also the destination. Both the
  check-in and the radar handoff treat that area as not owning the aircraft.
- The radar handoff does not reuse `handedUpToHere`. That flag never
  resets, so it would also block an aircraft returning to its own field.
- An overflight entering any other terminal area is still handed to it, as
  before.

**Recorded, not fixed: metric levels in China.** "Flight level three seven
one" is FL371, which is 11,300 metres on China's metric RVSM table. Chinese
controllers speaking English assign levels in metres ("climb to one one three
hundred metres"), and pilots fly the table's foot equivalent. Choosing
national phraseology for metric levels is a separate decision.

## C65 — a handoff the pilot did not take was never said again

On the live Chengdu–Hanoi flight (2026-11-02), Kunming handed AC21 to
Chengdu Approach at 14:03 (C64). The pilot stayed on Kunming's 118.95.
Kunming took their FL371 readback, called traffic and said "roger", all on its
own frequency. Because the aircraft was recorded as handed on, the boundary
handoff that mattered never came. AC21 crossed into Guangzhou's airspace at
14:50 without a word.

A transfer of communications is complete when the pilot is on the new
frequency (7110.65 2-1-17). A controller who still hears the aircraft says it
again.

**Fixed.**
- The handoff records the channel it named and when it was said
  (`HandedFrequencyHz`, `HandedAt`).
- If the aircraft is still on this position's frequency a minute later, and
  the handoff named a different frequency, the handoff is said again. It is
  repeated at most twice.
- A pilot calling a centre that has already handed them on hears the handoff
  again, whatever they asked. The exceptions are a goodbye readback, which
  stays silent, and distress or urgency, which is still answered.

## C66 — a centre on the same channel read as this centre

Kunming and Guangzhou both publish 118.95. `mine()` treated any centre on
the channel the pilot was using as this position. That rule was written for
New York Center's 118.55, which State College also publishes as "NEW YORK
CENTER". So Guangzhou's sky ahead counted as Kunming's own, and no handoff
was ever due.

**Fixed.** A centre sharing the channel counts as this one only if it is
published under the same place name. Words like CENTER, CENTRE, CTR, CONTROL,
ACC and RADAR are ignored, so "NEW YORK" and "NEW YORK CENTER" are one
position, and KUNMING and GUANGZHOU are two. When the next centre uses the
same number, the pilot now hears "contact Guangzhou Center one one eight
point niner five". Two existing tests had used a shared channel to make
"Toronto" stand in for Montreal's airspace. They now put the aircraft in
Toronto's sky, on Toronto's channel.

## C67 — a centre worked on its second channel was never told the aircraft moved

Over Guangxi (2026-11-02, AC21, Chengdu to Hanoi), the pilot moved from
Guangzhou's 118.95 to its 118.975 at about 14:58. Calls on 118.975 reached
Guangzhou, because routing places a call by the channel it was keyed on. But
every radar input activation sent named Guangzhou on 118.95, the one channel
the airspace record carries. So every one was refused with
`aircraft_not_addressable_on_center_frequency`, and the handoff to Hanoi at
the border was never decided. The pilot found Hanoi on 123.3 by themselves at
15:20.

**Fixed in `internal/activation`, with the user's approval for this
session.** When activation places a centre (by custody, by the covering
volumes, or by the airspace), it asks the directory whether that same centre
works the channel the aircraft is tuned to, where the aircraft is. If it does,
the input carries that channel. `routing.Directory.Reaches` already answers
that question for routing, so both legs now agree on which channel the pilot
is working the centre on. `cmd/console` checks at compile time that the
directory provides it.

## C68 — a wrong-direction filed level left the aircraft at the top of the SID

Hanoi Centre, 3 November 2026, 17:56Z. AC21 checked in at 15,400 feet,
climbing to the NAH3A's FL160, with FL380 filed and the clearance's "expect
FL380 ten minutes after departure". Center answered "radar contact" and
nothing more. AC21 asked for FL370 a minute and a half later and was given it.

The course to the next point on the route was 172° true, 174° magnetic. Under
FAA JO 7110.65 4-5-2 (and ICAO's semicircular table) that course is eastbound,
and eastbound levels are odd. FL380 is not one. Until #909 Center did not
apply the rule within 30° of due north or south, because it had no magnetic
variation. With the declination model it now knows the course is magnetic
174°, applies the rule as written, and finds FL380 wrong for the direction.
What it then did was the defect: `climbing` treated a wrong-direction filed
level as "a conversation this position does not start unprompted" and owed
nothing, so the aircraft was left at the SID's top altitude.

Fixed: the filed level is not assigned, and the aircraft is climbed to the
level a thousand feet below it, which is the right one for its direction
(FL370 here). A pilot who then asks for the filed level is answered the way
any wrong-direction request is.

Delivery's share, recorded and not fixed here: the clearance promised "expect
FL380" on a departure whose first track is eastbound. Which level to promise
is Delivery's decision, and that role's next hardening pass inherits it.

## C69 — "climb, flight level, 150" answered "say requested altitude"

Hanoi Centre, 4 November 2026, 16:46Z. Departure handed AC21 to Hanoi
Centre, and the pilot's first call reached the console as "Center Air Canada
21, climb, flight level, 150." The pilot was climbing through 14,900 feet to
FL150. The judge returned `altitude_request` with `altitude_ft` "150000". That
is the flight level multiplied by a thousand rather than a hundred.
`requestedAltitude` rejected a number above 60,000 feet as no altitude at all,
and Center asked "say requested altitude" of a pilot who had just said it.

Two things were wrong.

- **The level.** The prompt's slot description gave only spelled flight
  levels ("flight level three five zero" is "35000"). It now says a flight
  level is its number times a hundred and gives the digit form. The parser
  also reads the two ways a slot gets it wrong: the bare level ("150") and a
  thousand times over ("150000"). Neither is a height anything flies at, so
  reading them as the level is not a guess.
- **The intent.** A first call to this position that names a level with
  "climb" or "descend" is a check-in reporting where the aircraft is going,
  even when the transcriber drops the "-ing". A request says "request". The
  check_in definition says so, and the transmission is an example
  (`center-judge-v13`).

Not measured: the new prompt has not been run through the production model.

## C70 — "when able proceed direct ELALO", 33 miles past ELALO

Singapore Centre, 4 November 2026, 18:27Z. AC21 was descending on the
ELAL1B, 33.7 NM south of ELALO and heading 174, and asked for a heading
around weather. The answer was "deviations left and right of course
approved, when able proceed direct ELALO", and ELALO was behind it.

The rejoin fix is the first point on the route ahead that is far enough
on. Two things put ELALO there.

- **The arrival had no path.** Singapore's ELAL1B is published as one
  runway transition and nothing else: ELALO, KANLA, KILOT, PIBAP, PASPU,
  NYLON, filed under RW20B, in CIFP and the Navigraph database alike.
  `Procedure.Path` asked for a runway it does not serve, or for no runway,
  returns nothing. So the route Center measured progress along was the
  filed route alone, ending at ELALO, the STAR's entry fix.
- **Past the last point was still "next".** `notYetPassed` picks the route
  segment nearest the aircraft and answers the point at its end. With the
  aircraft beyond the end of the last segment, it answered that last
  point.

Fixed: where the runway in use gives an arrival no path, Center measures
along the route the procedure publishes for a runway it serves, because
the lateral route is the same. And an aircraft past the last point of the
route has nothing ahead on it, so a deviation is approved with "advise
when able to proceed on course" rather than a fix behind it.

Recorded, not fixed: whether Singapore was landing 02 at the time. If it
was, Center cleared an arrival published only for runway 20, and choosing
an arrival that serves the runway in use is a decision for the next
hardening pass on arrivals.

## C71 — "direct to Papa Kilo Papa" after a deviation, stood by

Jakarta Centre, 5 November 2026, 00:22Z. AC21 had deviated around weather
and been told "deviation left of course approved, when able proceed direct
PKP." Back on course, the pilot reported it, and the report reached the
console as "Center Air Canada 21, Dirac 2, Papa, Kilo, Papa." The judge's
facts carried the open direct to PKP, but Center's intents had no act for a
pilot reporting that they have done what a "when able" waited on. It
returned `off_procedure`. The pilot was stood by, and a minute later the
answer pass said "unable, Center has no information on that."

Fixed: `on_course` is a pilot reporting they are back on course or now
proceeding direct to a fix (`center-judge-v14`). It asks for nothing, and
the answer is "roger." A fix other than the one this position named is a
pilot asking for that one, and is answered as a direct request.

Not measured: the new prompt has not been run through the production model.

## C72 — handed to Gisborne Approach at FL390, 200 miles out of Auckland

Auckland, 5 November 2026, 02:04Z. AC21 was inbound to NZAA at FL390, 205 NM
west of Auckland, and had just asked Auckland Centre for lower ("expect
descent in six zero miles"). Thirty seconds later Center and the oceanic
position both handed it to NZGS_APP, Gisborne Approach on 118.2. Gisborne
is a field 349 NM east of where the aircraft was, and AC21 was not going
there. Gisborne Approach said "radar contact, three four niner miles west of
Gisborne", refused a descent, and left the pilot at FL390 with nobody owning
the arrival.

Neither role was wrong about the rule it applied: an aircraft goes to
whoever owns the sky it is in. The dataset said Gisborne did. A terminal
area is built from the published volumes that stack up from a tower's zone.
Gisborne's zone tops out at 2,500 feet, and AUCKLAND CTA/C starts at 1,500
and runs to FL600 over 380 NM of New Zealand and the sea west of it, so it
became Gisborne's terminal area. The same thing gave 427 of 1,578 terminal
areas a volume reaching past 100 NM, Frankfurt's to 361 and Sydney's to 470.

Fixed in navdata: no volume reaching more than 100 NM from the field is part
of its terminal area. Gisborne's is now its own 33 NM, Auckland's 35,
Frankfurt's 53, Sydney's 80, and the largest anywhere 99. 92 fields whose
only stacked volume was a country-wide one have no terminal area, which is
what they have published.

The controllers' share is fixed too. An arrival's next controller is the
terminal facility serving its destination, so Center (at the boundary and
at check-in) and Oceanic no longer hand an aircraft to another field's
approach on airspace alone from above 10,000 feet. Busy terminal areas are
why this is not "the destination's own position or nothing":

- **One facility, several fields.** New York's approach is published by JFK,
  LaGuardia, Newark and Teterboro ("NEW YORK APP" and "DEP", with channels
  shared between them). SoCal's is published by Los Angeles ("SOCAL APP 1"),
  Ontario, San Diego and Burbank ("SOCAL APP/DEP"). A position that shares a
  name, with the role words and numbers taken off, or a channel with any
  terminal position the destination publishes is the destination's approach.
  So an arrival for LAX descending into the SoCal sky published under
  Ontario is handed there.
- **Low transits.** At and below 10,000 feet an aircraft crossing a
  neighbouring terminal area on the way is handed through it, as facilities
  do with low traffic. Approach already works such an aircraft as passing
  through: identified, called traffic and handed onward, never sequenced.
- **No approach of its own.** A destination publishing no terminal position
  is worked by whichever one is over it.

Oceanic has no position directory, so it reads the strip's destination: a
terminal position for another field gives way to the centre covering that
sky, and with no centre there the aircraft stays with Oceanic.

## C73 — "cleared via the UBDA6B arrival", parked, on every New Flight

Centre Bush, 8 November 2026, 02:09Z. The aircraft (ACA21 on its SimBrief
plan, N172SP to the simulator) sat parked at NZCB with COM1 on 120.9, which
routing resolves to NZZC_CTR, Christchurch Centre, over an untowered field.
Its plan went into Queenstown, about 50 NM away, on the UBDA6B arrival. Each
press of "New Flight" was followed a second later by "Air Canada
twenty-one, cleared via the UBDA6B arrival", and the pilot pressed it six
times in twenty seconds trying to make it stop.

The session ending did what it should: Center committed
`center_flight_session_ended` and forgot the flight. The next world change
was the problem. The arrival is decided before the identification gate
(the lesson recorded in `observe.go`), and its only conditions are a filed
STAR the destination publishes, 150 NM of the destination, and this
position not having said it already. An aeroplane parked 50 NM from its
destination meets all three, and "not said already" is exactly what a New
Flight resets. Every other world change in between was refused with
`center_has_not_identified_this_aircraft`, which hid the pattern: the
clearance came only on the first tick after each reset.

Fixed in Center: an aircraft on the ground gets nothing from the radar
path. Its arrival, descent, handoffs and traffic are all about an
aeroplane in the air, and none of them apply while it is parked or taxiing.
An emergency squawk and a handoff the pilot has not taken are still handled
before that check.

Not Center's, and left here: the callsign spoken was the plan's (ACA21),
while the simulator reported N172SP. Which one a flight is called is the
flight projection's and the strip's question, not this role's.

## C74 — traffic alerts on Approach's frequency after the handoff

Into Montreal, 8 November 2026. At 20:26:22Z Center said "Air Canada
forty-five fifty-two, contact Montreal Arrival one one eight point niner",
and the pilot changed and checked in with Approach, which identified them
and vectored them for the ILS 24R. At 20:35:30Z, on 118.9, `CZUL_CTR` said
"traffic alert, two o'clock, niner miles, two thousand niner hundred, C750,
advise you climb and maintain five thousand immediately". At 20:38:50Z it
said "advise you descend and maintain one thousand immediately", two
seconds after Approach's own alert about the same traffic and thirty
seconds after Approach had cleared the aircraft for the approach at three
thousand. Then it made a traffic call at 20:39:20Z.

Montreal Centre's `atc.dat` block lists 118.9 among its channels, so the
world changes reached Center with the station addressed on the channel the
pilot was now tuned to, and `OnFrequency` was true. Nothing after the
handoff asked whether this position had already given the aircraft away.
`repeatHandoff` only covers a pilot who stayed on the old channel.

Fixed in Center: a position that handed the aircraft to a channel, and is
being addressed on that same channel, does nothing. The transfer of
communications gave the aircraft away (FAA JO 7110.65 2-1-17). A handoff
back, as after a missed approach, records another station as the one that
handed it, and the check stops applying.

The underlying cause was in routing. `Directory.Handed`, which activation
asks whether a position still reaches an aircraft on the channel it is
tuned to, matched any channel in the centre's list. The pilot-call path,
`enrouteAt`, already gave a channel to the field that claims it. `Handed`
now refuses a claimed channel too, so Montreal Centre is no longer
addressed on 118.9 at all. The check in Center stays, because a centre that
hands an aircraft on to a channel nobody claims is still not the one who
should talk there.

The data, checked against the installation: X-Plane's `atc.dat` (the 1200
ATC data pack) lists `FREQ 11890` in CZUL's block, and CYUL publishes 118.9
as Montreal Arrival. The Navigraph export can't replace `atc.dat` for
centres. It carries one frequency per FIR boundary (Montreal FIR: 134.400
"WEST" only), and only 324 of 917 centre boundaries and 235 of 271 FIRs
have one at all. Most of China's CTAs have none. Its CYUL listing calls
118.9 "CTA MONTREAL" rather than an arrival, so it wouldn't have named the
claimant either.

## C75 — no arrival filed, and none assigned

Sydney to Sanya, 11 November 2026: CCA858 filed
"… PANDI DCT DONDA DCT LENKO DCT". The route ends 73 miles south-east of the
field and names no arrival. The installation's CIFP publishes twenty-five
Sanya arrivals from three entry points: KAGUK from the south, DABUB from the
north and UPRIS from the north-east, each for 08 and for 26.

Center only ever looked for an arrival the route named, so it had nothing to
clear. It gave a plain "descend and maintain one zero thousand" on a profile
measured straight to the airport. At fifty miles it handed the aircraft to
Sanya Approach, still pointed at the middle of the airport and with no
lateral plan. Approach then had nothing to work with until its vectors
started at twenty-five miles.

A centre does not leave that to the terminal. FAA JO 7110.65 4-7-1 clears an
arrival via a STAR and its transition where one is appropriate, and lets one
be assigned instead of the route filed. AIM 5-4-1 is the pilot's side of
this: a pilot who will not fly one writes "NO STAR" in remarks, and nothing
here can read remarks. ICAO's standard arrival clearance carries the
designator too. In China, where this flight was going, a field that
publishes arrivals assigns one.

**Fixed.** An aircraft whose route names none of its destination's arrivals
is assigned one, on the same 150-mile ring a filed arrival is cleared on.
The choice:

- an arrival that serves the runway the field is using;
- entered at whichever point costs the fewest extra miles beyond flying
  straight to the field;
- an entry point at least 15 miles ahead of the aircraft and closer to the
  field than the aircraft is;
- a detour of no more than 40 miles.

It is said as a route: "cleared direct KAGUK, KAGU1A arrival, landing east"
("recleared" at a Canadian field). The transition is named where the entry
point is not already its name.

The record keeps the transition and the entry fix, because nothing in the
route says either. Every later word names the same arrival (C62), and a
centre the aircraft is handed to is told the same. An arrival with published
altitudes is routed first, and "descend via" comes afterwards when it is
due. It is never said before the route, because that would clear the
aircraft onto a track nobody had sent it to.

Nothing is assigned where:

- the runway in use is not known, since an arrival is chosen for a runway;
- every entry point is a long way round, since Approach's vectors are then
  the shorter way in;
- nothing is placeable.

In those cases the plain descent and the handoff work as before.

Approach was already reading the handed arrival: an assigned one joins its
approach at the bottom exactly as a filed one does (A35, A40).

**Not this role's:** what Approach does with an aircraft that reaches it
with no arrival at all, for example when no runway is known or the detour
is too long, is recorded as A49 in `docs/approach.md`.

## C76 — a departure from a tower-only field sent back to the tower

Thunder Bay, 14 November 2026: CYQT publishes a tower and a ground and nothing
else. AC4418 called Winnipeg Center on 118.0 at 1,500 feet, still inside the
tower's zone, and was answered "contact Thunder Bay Tower one one eight point
one" three times. `departingFrom` sent a departure climbing out of a tower's
zone to its field's Departure, and "a field with no Departure still hears the
tower".

A field with no terminal radar is worked from above by the centre, which is
its departure controller (FAA JO 7110.65 3-9-9; NAV CANADA hands to the ACC
where no terminal unit exists).

**Fixed.** A departure climbing out of a tower's zone, from the field its strip
was issued at, is this centre's where that field publishes neither Departure
nor Approach. A field with only an Approach sends it there.

## C77 — an arrival to a field with no Approach kept to final

Into Thunder Bay, 14 November 2026: ACA122 was level at 5,500 on the NOTER4,
above CYQT's zone. It asked Winnipeg for the tower twice and was told "remain
this frequency", and changed to Tower itself on final. With no Approach
published, `toApproach` left the handoff to the boundary, and the tower's zone
is below the level the arrival flies.

**Fixed.** Where the destination publishes no Approach, the centre hands the
arrival to the destination's Tower inside 20 NM, by name and frequency.

**Fixed, the rest of it.** The centre clears no approach there. An approach
controller clears the visual or the instrument approach before the tower
(FAA JO 7110.65 4-8-1, 5-9-1, 5-9-2, 5-9-4); here the centre is that
controller. Rather than a second copy of Approach inside Center, routing binds
the field's Approach and Departure roles to the centre's channel where a towered
field publishes neither, the way it binds Ground to a tower. The centre hands an
arrival inside 50 NM to that seat without a word, and the seat takes it
identified. It vectors the aircraft to final, clears the approach ("maintain
three thousand until established on the localizer, cleared ILS runway two five
approach"), and hands it to the tower once established. The 20 NM tower
handoff above remains for a field where no centre is found over it.

## C78 — no handoff from Minneapolis to Winnipeg

Toronto to Thunder Bay, 14 November 2026: Minneapolis Center (KZMP_CTR) took
ACA122 from Toronto at 01:28Z and cleared the NOTER4 at 02:01Z. It never
handed the aircraft on. The pilot retuned to Winnipeg on their own, and at
02:16Z Winnipeg, with no record of the aircraft, cleared the same arrival
again.

The published airspace has KZMP over Lake Superior and CZWG from 30 NM east of
CYQT. Center hands an aircraft on only once none of the volumes over it is its
own, which is after it has left. Activation resolves a position by custody
only while the aircraft is within that position's reach, so once ACA122 left
KZMP's sky, the position updates that would have made the handoff went to
CZWG, not KZMP.

The boundary there is a level rather than a line: Minneapolis owns FL200
sixty miles out, Winnipeg 12,000 feet thirty miles out. Center already handed
off ahead of a boundary (`ahead`, one and two minutes along track) but
projected the aircraft at the level it was passing. A descending aircraft
stayed in Minneapolis's sky at every point ahead, left by descending, and was
never seen again by Minneapolis.

**Fixed.** The look-ahead projects the level as well, toward the altitude the
aircraft was sent to (the descend-via bottom, the assigned level, or the
strip's) at the 2,000 fpm separation assumes. The handoff is offered before
the aircraft descends out (FAA JO 7110.65 5-4-5). No activation change. The
console restarted at 01:06Z and that hour was not recorded, so the fix is
proven by a regression test on a vertical boundary, not by a replay.

## C79 — asked for the destination's weather, "unable, no information"

Seattle to Ottawa, 17 November 2026, 17:49Z: Toronto Center (CZYZ_CTR) was asked
at FL387 for the weather at Ottawa. The transcriber wrote "TORONTO's sender
requests weather information at Ottawa International Airport". The answer
call saw the three exchanges before it and placed the request correctly on
nothing the sheet held: Center had no weather. The explain call that follows
"unable" (#970) had no weather option and chose `nobody_has_it`, and the pilot
heard "unable, Center has no information on that". No centre controller with
the field's observation in front of them would say that.

**Fixed.** Center gets the field observations and the published ATIS, wired in
`internal/atc/roles` the way Tower and Approach already get them.
- **The weather fact:** `destination_weather`, for the strip's destination or
  else the filed plan's, is on the sheet when the observation is less than two
  hours old. The model sees the report it is choosing, and Center says it: "Ottawa
  weather at one seven zero zero zulu, wind two five zero at one zero,
  visibility one five miles, few two thousand five hundred, broken four
  thousand, temperature five, altimeter two niner niner two". The sky is said
  up to the first ceiling, and the pressure in the convention the field
  reported it in.
- **The fallback:** without a current observation, `destination_atis` is a
  next step, offered only where the destination publishes an ATIS channel:
  "unable, I have no weather for Ottawa, the ATIS is on …".

The transcript as heard is a case in both shared corpora. Against
qwen4:35b-a3b-q4_K_M, three runs each:
- **Answer call:** picked `destination_weather`, 3/3, in 18–20 s.
- **Explain call:** picked `destination_atis`, 3/3, in 0.5–1.6 s.

Not yet flown in the sim.

## C80 — any other field, any fix, any frequency: "unable"

C79 gave Center the destination's weather and nothing else. A centre
controller is asked about a lot more than one fact on their own strip:
- Montreal's weather, because the pilot might need it as an alternate;
- how far out of Ottawa they are, or how long until EPH;
- Ottawa Tower's frequency "for later";
- the field elevation.

Each of these is on another display a real controller reads, and each was
"unable, Center has no information on that".

**Fixed** with the first lookups (`docs/architecture/lookups.md`, tier 1).
Center offers:
- `field_weather:<icao>` and `field_atis:<icao>`, for any field the dataset
  knows;
- `facility_frequency:<icao>:<service>`, for the delivery, ground, tower,
  departure and approach positions a field publishes;
- `distance_to:<point>`, to an airport or a fix near the aircraft;
- `field_elevation:<icao>`.

The model names the lookup with its arguments, `answer` checks each argument
against Center's domain, and Center reads the value and says it: "you are seven
one miles east of Ottawa, about one zero minutes at your present speed", "Ottawa
Tower is on one one eight decimal seven". A field or fix the dataset does not
know is never looked up. A lookup with nothing behind it, such as a field with
no current observation, is left out rather than guessed.

Real model, production prompt (`TestLookupCorpusAgainstTheRealModel`, 12
transmissions, qwen4:35b-a3b-q4_K_M):
- **First run, 11/12.** It missed "say the Ottawa altimeter", because the
  weather lookup did not say an observation carries one.
- **After the description named it, 12/12, at a 26 s mean.** Every request
  for authority and every question nothing provides (FL410, direct Ottawa,
  NOTAMs, winds aloft) came back as no lookup.

**Known gap:** asked only for the altimeter, Center reads the whole
observation, where a controller would say just "Ottawa altimeter two niner
niner two".

Not yet flown in the sim.

## C81 — "what approach are they running into Ottawa?"

That is Ottawa Arrival's to decide, and a centre controller asked it picks up
the landline. Center could only say "Ottawa Arrival assigns it, check the
ATIS" from its `landing_runway` fact, and the ATIS names no approach.

**Fixed** with the landline (`docs/architecture/lookups.md`). When the flight's
destination publishes an approach position, Center offers
`ask_position:destination_approach:<runway_in_use|expected_approach>`.
1. The answer names the call, and Center sends a `contract.CoordinationInquiry`
   to that position. The pilot is already stood by, so nothing more is said.
2. Approach answers from the same `runwayInUse` and `expectedApproach` it uses
   for its own arrivals, and writes no state.
3. Center says "Ottawa Arrival advises expect the ILS approach runway two
   five", together with anything else the pilot asked in the same
   transmission.
4. With no reply in twenty seconds, it says "unable, Approach will have that
   after your handoff", or what it can say without the reply. A reply to a
   question it gave up on is not said.

The carrier needed one change. `internal/activation` addressed only handoff
offers to the position they named; everything else went to whoever works the
role near the aircraft. That was nobody, for an aircraft 200 miles from
Ottawa at FL390. `TestALandlineCallReachesThePositionItNamesAndIsAnsweredToTheCaller`
fails without the change.

Real model, production prompt (`TestLookupCorpusAgainstTheRealModel`, now 15
transmissions):
- **First run, 14/15.** "Which runway should we expect at Ottawa?" came back
  "unable": the `landing_runway` fact said "not assigned by this position",
  and the model took that as the answer.
- **After the fact named the lookups that find the runway, 15/15, at a 33 s
  mean.** "What approach are they running into Ottawa" and "check with Ottawa
  what approach to brief" both phoned for `expected_approach`, and the runway
  question phoned for `runway_in_use`. Every earlier case still passed.

Not yet flown in the sim.

## C82 — "what altitude do you see selected in our window?"

That is the Mode S downlink a centre's display shows, and a controller reads
it off the display. Center saw only the squawk and the indicated airspeed,
because the client did not send what the instruments were set to and the
console dropped the transponder's mode.

**Fixed.** The client sends `selected_altitude_ft`, `baro_setting_inhg` and
`selected_heading_deg` with every telemetry frame (x-z7a/zoal-atc#30). The
console carries them, with `transponder_mode`, as `AircraftState.Cockpit`, nil
where a reading was not reported. Center offers `aircraft_reading:<item>` for
the items this aircraft reported, and says them as seen on the display: "I show
flight level three niner zero selected", "I show your altimeter set to two
niner niner two", "I show your transponder on, with altitude". It is what the
aircraft reports, never what it was told.

Real model, production prompt, `lookup-corpus-3`: 23/23 at a 34 s mean.
- "Check what altimeter we have set" read the baro setting.
- "What's Ottawa's altimeter, and what do you see us set to?" looked up
  both.
- "Set our transponder to standby", "we're declaring minimum fuel" and
  "cabin pressure" came back with no lookup.

Not yet flown in the sim. The plugin is installed locally.

## C83 — what nobody listed: the open tier

Each lookup Center has was added after a pilot asked for it. A pilot asks
for a lot more than has been listed so far:
- how gusty Montreal is;
- what arrivals Ottawa publishes;
- the transition altitude there;
- whether anybody is near them;
- how long to the destination at this speed.

Every one of these was "unable", although the console had the data.

**Built** as the open tier (`docs/architecture/lookups.md`, tier 2), behind the
console's `-open-lookups` switch (`ZOAL_ATC_OPEN_LOOKUPS`).
1. When the catalogue places a question on nothing, the explanation can choose
   `look_it_up`. It is offered only while the switch is on.
2. The model is then given Center's read-only tools: `field_weather`,
   `field_atis`, `facility_frequency`, `distance_to`, `field_facts`,
   `field_procedures`, `aircraft_state` and `traffic_near`. Each takes open
   arguments and returns decoded text.
3. The model writes one sentence, which is spoken only if `answer.Grounded`
   passes it, and Center reads its numbers in its own voice.
4. Said or refused, the question is recorded as `center.question_looked_up`,
   with the tools it called.

Real model (`TestTheOpenGateAgainstTheRealModel`,
`TestTheOpenTierAgainstTheRealModel`, qwen4:35b-a3b-q4_K_M):
- **Gate, 7/7, at about 1.3 s each.** Every information question chose
  `look_it_up`. "Request direct Ottawa" chose `request_direct`, "flight level
  four one zero" chose `request_level`, and restaurants chose
  `nobody_has_it`.
- **Open tier, 7/7, at a 16.6 s mean.** All six information questions came
  back with a sentence that passed the check, for example "Montreal wind is
  240 at 12 knots gusting 22." and "About 24 minutes to Ottawa.". NOTAMs,
  which no tool provides, came back with nothing.

The first draft of the check read raw METARs and refused correct numbers:
1700 from `171700Z`, 3500 from `SCT035`. So tools return decoded text, and the
check matches whole numbers only.

Not yet flown in the sim.

## C84 — "how long is the runway at Boston?" answered with Miami's ATIS

Ottawa to Miami, 17 November 2026, 21:42Z, Boston Center: "How long is the
runway at Boston Airport? The longest runway." The answer call read it
correctly as "runway length at KBOS" with nothing to report it from. Then two
things went wrong:
1. **The open tier was off, and couldn't have answered anyway.** Its eight
   tools were drawn around questions, and none could see a runway. Center was
   never given the airport diagrams that hold runways.
2. **The explain step picked `destination_atis`.** That option said "the
   weather *and runway in use* at KMIA", and its sentence assumes weather. The
   pilot heard "unable, I have no weather for Miami, the ATIS is on …".

**Fixed:**
- **Tools are sources of data, not questions.** There are eleven:
  `airport`, `procedures`, `weather`, `place`, `airspace`, `aircraft`,
  `traffic`, `flight`, `position_record`, `conversation` and `operator`. Each
  returns its whole record decoded. `OpenReads` names the port each one
  reads, and a gate test fails when a port that holds data reaches no tool.
- **Center is handed the ports it was missing:** Surfaces, TerminalAreas,
  WakeCategories and AircraftSizes.
- **The wind and temperature at the aircraft are kept.** The client sent them
  in every frame and the projector dropped them. They are now in
  `AircraftState.Cockpit`.
- **The destination-ATIS option** is offered only for the destination's
  weather. `look_it_up` says to prefer it whenever the pilot asked for
  information.
- **Runway names are said as names:** "one five right, three three left".

Real model (qwen4:35b-a3b-q4_K_M):
- **Gate, 9/9.** The Boston transmission picks `look_it_up`, and "how's the
  weather looking in Miami?" still picks `destination_atis`.
- **Open tier, 10/10, after one fix.** The first run missed "who will we be
  talking to next?", because the `airspace` tool's description never said
  "next facility". Rerun three times, it answered "Next facility is New York
  Center." each time.
- **The Boston question:** "The longest runway is 10080 feet long."
- **The winds at our level:** "Winds are 275 true at 88 knots." This is
  the wind that used to be dropped.

Not yet flown in the sim. The open tier runs only on a console started with
`-open-lookups`.

## C85 — asking the arrival position something no topic covers

The landline (C81) asks Ottawa Arrival one of two closed topics. "Can you
check with Ottawa Arrival what approach they'll give us?" fits one of them, but
"could you ask Ottawa what ceiling they're working with?" is a question in
words, and it is the open tier's.

**Built:** the open tier's `ask_position(position, question)`, its first tool
that waits.
1. Calling it stops the conversation, which is kept with the question
   (`center.question_waiting`).
2. Center sends the question as a `contract.InquiryQuestion`.
3. Ottawa Arrival answers through its own answer desk, from its own sheet,
   with the facts it chose as values, in 40 seconds at most.
4. The reply carries the conversation on. With no reply in 45 seconds, it
   carries on with "no answer".

The sentence is checked against the values the reply held, like any tool's.

Real model (`TestTheOpenTierAgainstTheRealModel`, `open-corpus-3`, 13
transmissions):
- **The three phone cases behaved as they should.** "What approach will you
  assign?" was phoned and answered "Ottawa Arrival has runway 25 in use for an
  ILS approach." A question Arrival holds nothing for came back with nothing.
- **The run showed the check refusing ordinary English.** "Two aircraft
  nearby: one 14 NM northeast…" was refused as numbers written in words,
  because any two digit words anywhere counted. Now only digit words in a row
  ("two niner eight eight") or radiotelephony's own (niner, tree, fife) do. The
  same sentence then passed 2/2.

Not yet flown in the sim.

## C86 — what the aircraft does not stream: read_dataref

"What vertical speed do you see us selected for?", "how much fuel do you show
us with?", "are our landing lights on?". The client streams none of these,
but it reads any scalar dataref on request (`telemetry_query`, which every
shipped client answers).

**Built:** the open tier's `read_dataref(path)`, a tool that waits on the
aircraft.
- **Center:** the path goes out as `Outcome.Queries`.
- **The transmission worker** sends it to the aircraft as `telemetry_query`
  and remembers who asked (`AircraftQueries`, two minutes).
- **The gateway** publishes the `telemetry_query_result` it used to drop.
- **The reading** returns to the asking position as an `InputAircraftReading`
  and resumes the conversation.

Only a path shaped like a dataref is sent. A path that doesn't exist reads
nothing, and the conversation is told so.

Real model:
- **Without help it guessed paths from memory, and guessed wrong.** Fuel went
  to `sim/cockpit2/fuel/tank_total_quantity_lbs`, landing lights to
  `ext_landing_on`. Both read nothing, so nothing false was said, but nothing
  was answered either.
- **With known-good paths named in the tool's description, 6/6:** "The
  autopilot shows 1500 feet per minute selected.", "Fuel on board is 18240
  kilograms.", "Landing lights are on.".
- **The check had refused "Selected vertical speed is 1500 feet per minute."**
  for the word "speed". "Speed" and "heading" are what a reading is about;
  instructions need a verb, which stays on the list, with "fly" added.
- **A draft saying "Next contact will be New York Center" is refused**, because
  "contact" is the instruction to change frequency. The prompt (`open-v2`)
  now says to name the facility instead: "New York Center is next.", 3/3.

Full open set, 16 transmissions: 14 passed before the `open-v2` fix. The other
miss was a question that ran out of the tier's 90 s of model time, where it
had taken 54 s on the run before. That is variance in how long the model
reasons, and the limit stands.

Not yet flown in the sim.

## C87 — "unable, expect it from …" with nothing of its own

**Inside center. Found by reading, after Departure's P51 (DAL1500 out of
Atlanta, 18 November 2026). Fixed.**

Departure refused a request for the flight levels with "unable higher, expect
higher from Atlanta Center": no level, and a centre with no frequency. The
pilot left the frequency. Center's `assign` has the same two dead ends:

- **A level in another position's sky** (`elsewhere`) is answered "unable,
  expect it from Toronto Center". That gives no level of Center's own, even
  where it owns everything between the aircraft and the boundary: a low sector
  under a high one, or a centre whose top is below the requested flight level.
- **A wrong-direction level** (4-5-2) is answered "unable, wrong direction
  altitude", with nothing in its place.

What the order asks for in both cases is the nearest level that *can* be
given, and what to expect. 4-3-2e is "an altitude as near as possible to the
altitude requested by the pilot", with when or where to expect the request or,
if it is unavailable, what to expect instead. Its example: "Climb and maintain
one three thousand. Expect one five thousand at San Jose. One seven thousand
is not available." 4-5-2 is a table of levels by course, and the level to give
is in the table. Center already answers this way for traffic ("unable … due
traffic", the nearest separated level, "expect higher").

**Fixed.** Both now give the nearest level that can be given, and keep the
bare refusal only where there is none.

- *Wrong direction* (`rightDirection`): the level either side of a wrong one
  is right below FL410, and the one that is still a change in the direction
  asked is given, as C68 already did on check-in. "Unable flight level three
  four zero, wrong direction altitude, climb and maintain flight level three
  three zero." Where that one is where the aircraft already is (FL360 asked at
  FL350), it is the level beyond: FL370. The given level then goes through the
  airspace and separation checks like any other.
- *Another position's sky* (`nearestOwnLevel`): Center walks back from the
  request toward the aircraft a thousand feet at a time, and gives the first
  level that is its own and right for the direction of flight. "Climb and
  maintain flight level two niner zero, expect higher from Winnipeg Center."
  Descending into a terminal area, it is "descend and maintain one three
  thousand, expect lower from Ottawa Terminal". Center's lookahead (`ahead`,
  C78) hands the aircraft on before the boundary, so the frequency follows.
- A level traffic stops part way is owed as Center's own level, never as the
  one it has just said is somebody else's or the wrong way.
- "Unable, expect it from …" and "unable wrong direction altitude" remain
  where there is nothing between the aircraft and the request to give.

Tests in `center_test.go`: the nearest right level, the level beyond it, the
climb to a centre stacked above, the descent into the terminal area, and the
refusal with nothing between. Disabling either fallback fails its own pair.

**Approach** has neither shape: it assigns only on the way down, and never
refuses a level as somebody else's. A request for lower gets the altitude the
approach is joined at, when Approach has planned an intercept. Otherwise, in
visual conditions, it gets "unable lower, report <field> in sight". Its one
bare refusal is "unable lower" in instrument conditions with no intercept
planned. That one is deliberate: nothing in the console holds a minimum
vectoring altitude, so there is no safe lower level to offer. It is a dead end
of a different kind, and closing it needs terrain data, not phraseology.


## C88 — a repeated readback met with silence

Out of Ottawa on 20 November 2026 Departure's silence after a readback, then
its "say again", had AC42 reading one climb back three times (Departure P54).
Center did not ask again, but met every repeat with silence
(`center_already_read_back`): checking a repeat again finds whatever the
second saying left out. That concern is kept. A repeat that only leaves
something out still gets silence. But a pilot repeating a readback is asking
whether it was heard, and silence leaves them asking. A repeat is now
checked against the newest thing said, the direct or arrival clearance where
that is it, the level otherwise (`repeatedReadback`).

The rule, the same as Departure's (P54 in `docs/departure.md`):
- **Correct:** "readback correct", an advisory that wants no readback, so
  the exchange ends.
- **A different value:** a correction, waiting for its own readback.
- **Only something left out:** silence. The whole of it already came back.
- **The check can't say:** silence. Asking a third time is not an answer.

Only a level is reissued. A wrong repeat of a direct or an arrival is
corrected the way its first readback is, by saying it again.

Tests (`repeated_readback_test.go`). The arrival test's short repeat is
still silent.

## C89 — a deviation off the arrival stopped the descent it was in

Into Punta Cana on 24 November 2026, Santo Domingo Center had cleared ACA252
to descend via the POKE2B. Passing flight level three seven two at 2,400 feet
a minute, the pilot asked "request left heading 140 due to weather". Center
answered "deviation left of course approved, descend to flight level three
seven zero". The pilot read it back as "the ATC seemed to forget I was
approved for descend". Two things went wrong:

- **The level.** `deviationLevel` gave the thousand at or below the aircraft,
  which was a level the aircraft would go through within seconds. It was
  also read from the geometric altitude (37,532) and not the Mode C readout
  (37,222), so it came out "descend to" instead of "maintain". The descend-via
  still has to end when the aircraft leaves the arrival (FAA JO 7110.65 2-6-4,
  4-5-7; AIM 5-4-1), but the arrival keeps coming down. It is now given the
  descent this position plans for an arrival anyway (`descentTarget`, the
  lowest level it owns, no lower than 10,000), or the nearest separated level
  above that. An aircraft with no level beneath it to go to is stopped at the
  thousand at or below its readout.
- **The check.** `noteLevelReached` counted FL370 as reached one second after
  the assignment, while the aircraft was still descending through it. Ten
  seconds later it asked "verify assigned altitude, showing three six seven",
  and the deviation itself was not played in the cockpit until five seconds
  after that. A level now counts as reached only once its assignment has been
  heard or read back. A level heard and then gone through is still an
  overshoot.

Considered and not done: adding vertical speed to `contract.AircraftState`,
so that any level Center gives is one the aircraft can still stop at. The
telemetry carries it, but the change is outside this role.

Tests: `TestADeviationOffTheArrivalKeepsTheAircraftDescending`
(`deviation_via_test.go`), `TestALevelPassedBeforeItIsHeardIsNotADeviation`
(`altitude_check_test.go`).

## C90 — "back to arrival" with no fix named

Into Punta Cana on 24 November 2026, after deviating off the POKE2B (C89),
ACA252 asked "request heading 160, back to arrival", and twenty seconds later
"heading 160, continue descending via standard arrival procedure". The
transcriber heard the second one's "Request" as "Press". Both were judged
`off_procedure`. Both were stood by, and each was then answered "say your
request". Center can put an aircraft back on its arrival only from a direct to
a fix on it (`rejoinArrival`), and the pilot had named none.

- **Policy.** A `direct_request` naming no fix, from an aircraft whose
  descend-via was cancelled, is put back on at the first fix on the arrival
  it has still to fly to (`arrivalFixAhead`): "proceed direct (fix), descend
  via the (arrival)" (FAA JO 7110.65 4-5-7), or "rejoin STAR" in Canada. The
  heading the pilot proposed is not given. A fix on the arrival is where the
  procedure's altitudes resume.
- **Prompt** (`center-judge-v15`). `direct_request` now also covers asking to
  go back onto the route or arrival without naming a fix, with the fix slot
  left empty.

Against the production model (`qwen4:35b-a3b-q4_K_M`, `model_probe_test.go`,
three rounds), four sentences that must not move kept their intents 3/3. The
first live sentence and "clear of weather, request to rejoin the STAR" went
from `off_procedure` to `direct_request` 3/3. "Press heading 160, continue
descending via standard arrival procedure" is judged `readback` 3/3.
Nothing is outstanding, so that reading got "say again", which is safe. A
rule that only what this controller said can be read back, plus an example,
did not move it, and both were taken out.

**Closed on 7 December 2026** (#1391, `center-judge-v18`). What moved it was
saying it beside the pilot's words, and only to an aircraft it is true of: one
taken off its arrival that owes no readback (`offArrivalNote`). It is told that
a heading said together with the arrival is a `direct_request`, and that a level
said back alone is still a readback, with an example of each. Every other
transmission is judged by the prompt as it was. The sentence is now
`direct_request` 9/9, where it was `readback` 3/3. Twelve others, with real
readbacks in the same situation among them, are right 9/9. A first wording with no
examples heard it 1/3 and took "descend flight level 240" for a request once.

Tests: `TestBackToTheArrivalWithNoFixRejoinsAtTheNextFixAhead`
(`deviation_via_test.go`),
`TestTheJudgeIsToldAnAircraftIsOffItsArrivalOnlyWhenItOwesNoReadback`
(`off_arrival_internal_test.go`), `TestPuntaCanaTransmissionsAgainstTheModel`
(`model_probe_test.go`, `-tags model`).

## C91 — "radar contact" to an aircraft parked on the ramp

Yampa Valley (KHDN), 28 November 2026, 00:23Z. UAL762, an A320 parked at the
field with 0 kt on the ground, typed "IFR clearance" on 120.475, Denver
Center, then "IFR clearance to KDEN". The first was judged `unknown`, the
answer desk's call came back empty, and the seat said "go ahead with your
request". The second was judged `check_in` (0.95), and Center answered
"United seven sixty-two, radar contact."

Two things were wrong, and only one was Center's.

- **Routing (#1152).** KHDN publishes an AWOS and a CTAF and nothing else, so
  nothing on the centre's channel could issue a clearance. At a field with
  no tower the clearance is the centre's to give (AIM 5-2-1; FAA JO 7110.65
  4-3-4), and Delivery already gives the void time such a field needs (D16).
  Routing now binds the field's Delivery to the centre's channel, combined
  with it and in its voice, for an aircraft on the ground there. Center does
  not learn to clear anybody.
- **Center.** An aircraft on the ground is not identified. No radar sees it
  on the ramp, and "radar contact" tells a pilot they are being watched when
  nobody is. A check-in from the ground is acknowledged with "roger" and
  nothing is taken on, the way C73 keeps the radar path quiet for a parked
  aircraft.

Tests: `TestAnAircraftOnTheGroundIsNotIdentified` (`center_test.go`);
`TestAFieldWithNoTowerGetsItsClearanceFromTheCentreAboveIt`,
`TestTheCentresChannelIsTheClearanceOnlyOnTheGround` and
`TestTheClearanceSeatLetsGoOfTheAircraftOnceItIsAirborne`
(`internal/routing/overlying_test.go`).

## C92 — a handoff the pilot never took, and nobody chased it

Into Chicago on 28 November (recording `2026-11-28-204119-7a90cf`), Toronto
Centre told ACA252 "contact Cleveland Center one one eight point six two five"
at 21:18:35. It played in the cockpit at 21:18:41. The pilot neither read it
back nor changed frequency. They stayed on Toronto's 124.025 at FL379 for 38
minutes and about 300 miles, and called Cleveland at 21:56:58, 63 miles from
O'Hare.

C65 would have had Toronto say it again a minute later, but Toronto was never
asked. The aircraft was in Cleveland's sky, so every position report went to
Cleveland. Toronto's last outcome was at 21:18:43. Cleveland returned
`aircraft_not_addressable_on_center_frequency` 451 times and did nothing else.

A transfer of communications is complete only when the pilot is on the new
frequency (FAA JO 7110.65 2-1-17). A receiving controller who does not hear from
an aircraft it was handed asks the controller who handed it, and that
controller, whom the pilot is still listening to, says the frequency again.

**Fixed.**
- A handoff from another centre records when it arrived
  (`HandoffReceivedAt`).
- If the aircraft has not called this position two minutes after the handoff,
  and is reported on another channel, this position tells the centre that sent
  it (`center.no_contact`). It does so silently, because the pilot is not on
  this frequency. It calls again two minutes later, and no more.
- The centre that sent the aircraft, told the pilot never called, says its
  handoff again if the pilot is still on its own frequency, even after C65's
  repeats have run out. If the pilot is not there either, it says nothing.
- A pilot who calls is identified, and the chasing stops.

Tests (`no_contact_test.go`):
- `TestACentreNotCalledTellsTheOneThatSentTheAircraft`
- `TestACentreToldThePilotNeverCalledSaysTheHandoffAgain`

## C93 — "cross WYNDE at and maintain one zero thousand" from eighteen miles at FL379

In the same flight, Cleveland handed ACA252 straight on to Chicago Center at
FL379. At 21:57:09 Chicago Center said "cross WYNDE at and maintain one zero
thousand", with WYNDE about eighteen miles ahead: 28,000 feet in eighteen
miles. A normal descent needs about eighty. `profileDescent` already knew the
descent was late (`dueInNM` well below zero) and gave the restriction anyway.

A crossing restriction is the pilot's to plan and meet (FAA JO 7110.65
4-5-7c). One nobody can meet gets an "unable", or whatever it takes to make it.
A controller who has the aircraft too late for it gives the descent plainly and
hands the aircraft over high. The aircraft here reached Approach at 21,000 feet
twenty-five miles out (docs/approach.md A71).

**Fixed.** The restriction is given only where the track miles to the fix
cover the height at `steepestMilesPerThousandFt` (two miles to the thousand
feet, about 5,000 feet a minute at 450 knots), plus the miles flown while it is
said and started. Late but still able, it stands: the pilot plans it. Too late,
the descent is "descend and maintain one zero thousand", with no fix.

Test: `TestACrossingTooLateToMeetIsAPlainDescent` (`crossing_test.go`), from 30
miles at FL388. It fails without the change ("cross BOOTH at and maintain one
zero thousand").

## C94 — the arrival kept for a runway the field stopped using

29 November 2026 (#1237). Center keeps the arrival it cleared, on purpose
(C62), and nothing told it when the destination turned round. An aircraft
cleared via AKDK6K for Chengdu's 02s was handed on still flying it after the
field turned to the 20s. A descent cleared via CANUC7 "landing east" kept the
east transition when Vancouver turned to 26.

**Fixed.** An arrival clearance records the runway it was cleared for
(`ArrivalRunway`). Once that clearance is read back, and before the aircraft
is handed on, a runway in use that is now another is an amendment:
- **The arrival no longer serves the runway.** The arrival from the same entry
  point that does is said with the reason, "runway change, cleared via the
  AKDK two echo arrival, landing south", and wants its readback. A descend-via
  stays a descend-via.
- **It serves the new runway too.** Nothing is said, unless a descend-via's
  runway transition is now another ("runway change, descend via the CANUC
  seven arrival, landing west"). The runway is recorded either way.
- **Nothing from that entry serves it.** The arrival is left as it is, and
  Approach takes the aircraft from its end.

An arrival cleared before the runway was recorded has nothing to measure
against and is left alone. Center is not on the field's runway-change fan-out
(its facility is the centre, not the field), so it notices at the next
position report.

Tests: `runway_change_test.go`.

## C95 — another field's terminal area hid the next centre

30 November 2026. 30893 (MML101, E135, Seville for Tenerife South) crossed
TERTO at FL340 out of Casablanca's centre at 18:03Z and was never spoken to
again: no handoff to Canaries, no arrival, no descent. Ninety miles from the
field it was still at FL340 on Casablanca's 124.5, and its "destination
weather, please" reached "nobody is staffing the channel the pilot called".

atc.dat files Gran Canaria's "tracon" (GCLP, 121.3) from 1,000 feet to FL460
and three hundred miles out, over the whole of the Canaries centre (GCCC,
119.3). Past TERTO it is the smallest volume at every level. So:
- `ahead` looked for a centre beyond the boundary, found an approach, and
  did not hand the aircraft on;
- `nextOwner` refused that approach as another field's from the centre's own
  levels (C72) and found nothing else;
- once across, activation could resolve no centre for the aircraft — Casablanca's
  custody was out of its sky and nothing had been handed to Canaries — so Center
  heard nothing more; and `descentTarget` would have found no level of its own
  under Gran Canaria's volume anyway.

**Fixed.** `keptAt` applies C72 to the sky: another field's terminal area
above 10,000 feet is not the owner a centre works to; the centre under it in
`Jurisdictions` is. The boundary, the handoff and the descent all read the
owner through it, so Casablanca hands the aircraft to Canaries before TERTO,
and Canaries owns the levels it descends the arrival through.

Left in navdata, and not changed here: 130 atc.dat TRACONs file volumes
reaching more than 100 NM from their middle (Gran Canaria, Hong Kong, Tokyo,
the European free-route areas filed as TRACONs). `SplitTowers` keeps a tower
to its zone and `TerminalArea` refuses an airspace-file volume past
`terminalReachNM`; nothing bounds an atc.dat TRACON the same way.

Tests: `another_fields_terminal_test.go`.

## C96 — "descend via" into climbing traffic, and the alert that changed its mind

30 November 2026, #1266. KZLA_CTR on 118.025, UAL2177 (B39M, KSFO–KSAN) at
FL350 on COMIX2. Center cleared it to "descend via the COMIX two arrival"
with an E75L five miles away at FL330 climbing. Thirteen seconds later it
issued "traffic alert … advise you descend and maintain flight level three
five zero immediately", although UAL2177 was already at FL350. Fourteen
seconds after that it issued "traffic alert … advise you climb and maintain
flight level three seven zero immediately". It then cleared the descend via
again, and "descend and maintain flight level three five zero" was said
twice more within a minute.

Four causes, all in Center:
- `descendVia` checked the published descent against traffic only when
  giving back an arrival a level had suspended, so the first descend via was
  never checked.
- The resolution was said as a climb or a descent, never as "maintain", even
  when it was the aircraft's present level (7110.65 4-5-7).
- `others` took an aircraft with no recorded level to be level where it was.
  The E75L climbing through FL331 was 1,900 feet below, so the alert held
  UAL2177 at FL350. At FL340, 1,000 feet below, the encounter counted as
  over. Just above FL340 it was a loss again, and the new alert climbed
  UAL2177 the other way. Seen as level, the E75L also let the descend via be
  given back at once.
- An overdue readback timer reminded the pilot of whatever level stood now,
  even when the timer belonged to a level since replaced.

**Fixed.**
- Every descend via is checked against traffic before it is said, the same
  check every other level this position gives already gets (5-5-4, 4-5-1).
  Where the descent is not separated, the aircraft gets a plain "descend and
  maintain" to the lowest separated level, and the arrival is held
  (`ViaSuspended`) until the descent is clear. No step is given while an
  alert is open.
- A resolution at the aircraft's own level, within 300 feet (5-2-17), is
  said as "maintain".
- An aircraft climbing or descending at 500 feet a minute or more, with no
  recorded level in the direction it is moving, is projected along its trend
  for the alert horizon. One aircraft gives one encounter, resolved one way.
- A reminder repeats only the level its timer was set for.

Tests: `descend_via_traffic_test.go`.

## C97 — handed across the border and back, six times in an hour (#1294)

**What was wrong.** Out of Toronto on 1 December ROU7167 (CYYZ→CYVR, FL400)
flew west along the Canada/US border over Lake Superior and was handed
between Toronto and Minneapolis Center six times in an hour: to Minneapolis
at 19:04, back at 19:12, to Minneapolis at 19:18, back at 19:22, to
Minneapolis at 19:24, back at 19:54, then to Winnipeg at 20:02. Each crossing
into the other's sky was a transfer, however short. `handedHereEarly` only
stops a hand-back to the centre that sent the aircraft while its track is
entering this one's sky. It says nothing about an aircraft leaving for a few
minutes across a corner of the neighbour's.

**What changed.** `backSoon`: an aircraft whose straight track brings it back
into this position's sky within ten minutes (`returnHorizon`), looked at every
minute at the level it will be at, is not handed to another centre or oceanic
position. A controller keeps it and coordinates the corner. Once nothing
ahead returns, the handoff is made as before, ahead of the boundary when the
next sky is for good. A terminal area the aircraft descends into is handed
over as before.

Tests: `TestACornerOfTheNextCentresSkyIsNoHandoff`,
`TestTheNextCentresSkyForGoodIsAHandoff`.

Not this position's: a corner kept this way is coordinated in reality with a
point-out to the neighbour (FAA JO 7110.65 5-4-7). Nothing here models one,
and the neighbour does not hear about the aircraft.

## C98 — two things in one breath, and Center heard one of them

Delivery and Ground read a transmission as up to three acts and answer the one
their own priority puts first. Center read exactly one, so whichever act the
model happened to choose made the others disappear. Measured against
`qwen4:35b-a3b-q4_K_M` with `center-corpus-v1` (`make test-model`), three passes:

| Prompt | Heard |
| --- | --- |
| `center-judge-v15`, one act | 21 of 33 |
| `center-judge-v16`, acts in `also` | 33 of 33 |

Every miss under the old prompt was a compound call:
- "request flight level three five zero, and direct ANTEG when able" was climbed, and the request for the direct was lost.
- "request direct ANTEG, and pan pan, we have a sick passenger" was answered as the pan-pan, and the direct was lost.
- "descend flight level two four zero … mayday, smoke in the cabin" was answered as the mayday, and the readback was lost.
- "flight level two three zero, request flight level three five zero" was climbed and the check-in lost. It is still climbed, with the check-in now recorded
- answering both at once ("radar contact, climb and maintain …") is C131.

No single-act call regressed.

What changed:
- **Several acts.** The judge may name up to two more acts under `also`, and
  a fourth act fails the reading.
- **Center decides the order.** `intent.priority` ranks the acts. A mayday comes first, then a pan-pan, a readback, a return to land, a weather deviation, an altitude request, the check-in, a direct, back on course, traffic in sight, say again, the frequency change, the radio check, standing by, and off-procedure. The altitude request is above the check-in because ranked under it a check-in asking for higher was told only "radar contact".
- **Doubt.** A mumbled first act with a confident emergency behind it is the
  emergency, never "say again"; `hearing.doubted` is decided after the acts
  are ordered.
- **A broken `also` tail** keeps the first act, unless the tail names an
  emergency.
- **Recorded, not dropped.** The acts not answered are on the turn's event and
  in `State.AlsoHeard`.

Tests: `hearing_test.go`, `hearing_internal_test.go`, `acceptance_test.go`
(`-tags model`).

## C99 — "expect higher" from the centre the sector belongs to

Since sectors, a centre's low sectors stop below FL180 and the sky above
is the centre's own position, `KZMP_CTR`. Center read that sky as somebody
else's: a check-in to a low sector at 12,000 feet with FL380 filed heard
"climb and maintain one seven thousand, expect higher from Minneapolis
Center", from Minneapolis Center, and a request for the flight levels the same.
#1342 had made that the rule, along with a hand-up near the sector's top.

A sector and the sky above it are one facility, and a climb between them is
coordinated inside it. `elsewhere` now treats another position of the same
centre (`sameCentre`) as no reason to stop short: the sector gives the filed
or requested level, and `ahead` hands the aircraft up a minute or two before
the projected climb reaches the floor above (FAA JO 7110.65 5-4-5). A
different centre's sky above still gets the top of this one and "expect
higher" (C87).

The same pilot heard an ASOS on the frequency the centre above named. atc.dat
files Minneapolis as two blocks, the surface to FL180 and FL180 up, and
navdata asked whether a field was under each at the surface, so the upper
block was over no field at all: nothing claimed its channels, it had no
sectors, and its channel was the first it lists, 118.05 — Aitkin's
Minneapolis Approach, and Roscommon's ASOS in northern Michigan, which the
simulator played. `Facility.Over` asks about the boundary at any level, and a
field's recorded broadcast is now kept on `Facility.Broadcast`, which the
centre's own channel skips while it has another. Both Minneapolis blocks now
name 118.825.

Tests: `sector_climb_test.go`; `navdata/strata_test.go`.

## C100 — "expect higher" from the centre the aircraft is leaving

Out of Ottawa on 7 December Montreal cleared ACA181 to FL360 and handed it to
Toronto a minute before the boundary. Toronto answered the check-in at 12,600
feet "radar contact, climb and maintain one six thousand, expect higher from
Montreal Center", and POE9825 behind it heard the same.

`elsewhere` asked who owned FL360 over the aircraft, which was still Montreal,
and the rule that a column all one owner's is no reason to stop short compared
positions: since sectors, Montreal's low sector and its own sky above are two.
It now compares centres (`oneCentre`), and for an aircraft not yet in this
centre's sky a level that is this centre's on the track within `handoffLead` is
this centre's to give (`oursAhead`).

Tests: `early_handoff_climb_test.go`.

## C101 — a mayday that said where it was going, asked its intentions

Over Pueblo on 7 December DAL1561, a B752 at FL400, lost both engines.

| Time | Who | Said |
| --- | --- | --- |
| 16:43:38 | Center | verify assigned altitude flight level four zero zero, showing flight level three niner seven |
| 16:55:42 | Pilot | Mayday, Mayday, Mayday, Delta 1561 requesting direct KPUB, engine fire both engines |
| 16:56:02 | Center | roger mayday, say intentions |
| 16:56:18 | Pilot | Landing K-U-P-U-B |
| 16:56:27 | Center | roger, say airport |
| 16:56:34 | Pilot | Kilo, Bravo, Uniform, Bravo |
| 16:56:43 | Center | roger, say intentions |

It landed off the airport at 16:58, eight miles short. FAA JO 7110.65 10-2-1
starts assistance as soon as there is enough to act on, and there was in the
first call. What was wrong, and what changed:

- **The airport was heard and not read.** The judge filed the mayday as one act
  and "direct KPUB" as another, and only the first act's slots were read.
  `gatherDesires` gives an emergency what the rest of the call asked for, never
  what it read back. Departure, Approach, Tower and Oceanic lost it the same
  way and have the same rule, each for its own acts.
- **An identifier was matched letter for letter or not at all.** Letters said
  one at a time are read from the transcript, because the model given
  "K-U-P-U-B" wrote KUPU. One letter too many is the only field within 100 NM
  it can be, and once a field is known, one a letter from it is the same field:
  KBUB is Broken Bow, Nebraska. A field named in an emergency is taken whatever
  act the call was read as.
- **The answer was a frequency and no direction.** It is now "roger mayday,
  cleared direct Pueblo airport, eleven o'clock, one five miles, contact …".
- **The field's controller was named from any distance.** Two hundred miles out
  the call would have reached nobody. The frequency is given within the range an
  arrival is handed over at, and until then Center keeps the aircraft.
- **The filed arrival was still planned.** `Emergency.Airport` is where the
  aircraft is going, so nothing is cleared, descended or handed over for the
  filed destination.
- **A mayday saying an altitude was given a level.** Off its level and asked
  about it, "mayday, dual engine failure, passing flight level two zero zero"
  was answered "maintain flight level two zero zero". An emergency is no answer
  to a verify.

Not fixed here, and fixed since, in C102 and Departure P59:

- the twelve minutes from FL397 to the mayday in which nothing more was said (#1386);
- naming the nearest field to a pilot who has not chosen one (#1387);
- the twenty seconds the first answer took (#1388);
- Departure sending every emergency to its own field (#1389).

Tests: `emergency_test.go`, `hearing_internal_test.go` in each role,
`altitude_check_test.go`'s aircraft, and the recorded calls against the model in
`acceptance_test.go` (`-tags model`).

## C102 — the rest of the Pueblo mayday

- **Twelve minutes of silence (#1386).** An aircraft that does not answer "verify
  assigned altitude", and is then 3,000 feet below its level and 1,000 below
  where it was when asked, is asked once more: "showing flight level three two
  zero, descending, say intentions". It is not asked where the pilot has
  transmitted since the verify or an emergency is declared. The two numbers are
  ours; no order gives one.
- **No field offered (#1387).** A mayday naming no airport hears the nearest that
  can take the aircraft: "roger mayday, nearest suitable airport is Pueblo
  airport, eleven o'clock, one five miles, say intentions". It is an offer, and
  the aircraft is sent nowhere until the pilot takes it. "We'll take that" is a
  landing request, which the prompt now says (`center-judge-v17`). A pan-pan is
  asked its intentions, as before.
- **Which fields are suitable.** `contract.LandingFields` takes the nearest
  within 100 NM with a runway of 2,500 feet for a light propeller aircraft,
  5,000 for anything else and 7,000 for a heavy. These are ours: nothing here
  holds a landing distance by type. The dataset does not say what a runway is
  made of, so all but the light aircraft also need a published instrument
  approach.
- **A field called by its name** is looked for among the fields close by, and no
  longer only the two ends of the flight.
- **The emergency follows the aircraft** from Departure as well as from another
  centre, with the field it is going to.
- **The model had unloaded (#1388).** Ollama drops a model not asked anything for
  thirty minutes, and loading it took 9.9 of the twenty seconds. `llm.Warmer`
  keeps it loaded while a real pilot is connected and lets it go when none is.

Against the simulator's own files (`nearby_live_test.go`, `-tags xplane`) a B752
where DAL1561 was is offered KPUB, 15 NM away.

Tests: `emergency_test.go`, `altitude_check_test.go`, `acceptance_test.go`
(`-tags model`).

## C103 — every predicted loss was a safety alert (#1423)

**What was wrong.** Any loss of separation predicted inside two minutes was said
as "traffic alert … immediately", to both aircraft of the pair. FAA JO 7110.65
2-1-6 asks for that only for "unsafe proximity", in the controller's judgement.
The same rule gave Washington's Approach thirty alerts in 25 minutes
(Approach A86). It was also sent as an ordinary instruction or advisory, so a
real alert waited behind routine ones for the channel.

**What changed.**

- An alert is for `contract.EnRouteProximity`: inside 2.5 NM and half the
  vertical minimum and closing, within 75 seconds. **The order gives no figures; these are this
  console's.** It is sent as a safety alert, ahead of everything waiting, and one
  that moves the aircraft is owed a readback.
- Any other loss inside two minutes is prevented: "traffic, twelve o'clock, two
  five miles, …, descend and maintain flight level three four zero". With nothing to
  give, the traffic is called once and every report looks again. If the two
  still come into unsafe proximity, the alert follows, once.
- Where this position works both aircraft it moves one of them: the one behind,
  of two going the same way. An alert is still said to both.
- Traffic a mile away is "one mile", not "one miles", here and in Approach.
- The level an alert gives now travels as an instruction element. It never did,
  so an aircraft the console flies read it back and stayed where it was.

Tests: `separation_test.go`, `TestALossStillAWayOffIsPreventedRatherThanAlerted`,
`TestOneOfAPairIsMoved`, and `contract/separation_test.go`. Not verified in the
simulator.

## C104 — levels, directs and deviations given without reading the ground

**What was wrong.** An IFR aircraft on a heading or a direct it was given is kept
clear of the ground by the controller (Doc 4444 8.6.5.2; FAA JO 7110.65 4-5-6,
5-6-1). Center planned every descent to ten thousand feet, stepped an aircraft
down from traffic a thousand feet at a time, cleared a pilot direct to any fix
ahead and approved a deviation to either side, and read no minimum for any of
them. The ground is `docs/architecture/terrain.md`; this is Center's share of it.

**What changed** (`terrain.go`). The minimum is read for an aircraft this
position's own record has off its published route: on a vector, cleared direct, on
its way to an arrival it was assigned, deviating around weather, or going straight
to a field in an emergency.

- **A descent** stops at the minimum of the way ahead, and the rest is given once
  the aircraft is past it: "unable one one thousand due terrain, descend and
  maintain one five thousand, expect lower". It is the level owed for traffic,
  with the other reason. The planned descent does the same.
- **An alert or a resolution** that would go down into the ground goes up.
- **A direct** over ground above the aircraft comes with a climb, where the level
  is this position's to give, separated, and reached before the ground at 200 feet
  a mile. Otherwise "unable direct EASTC due terrain", and it stays on its route.
  The turn back from a vector waits the same way.
- **A deviation** is not approved to a side with high ground the aircraft cannot
  be kept over. The other side is offered where it is clear.
- **An arrival's altitudes** are never raised. An aircraft on a direct to the
  arrival, over ground higher than the first of them, is stepped down and cleared
  to descend via once it is past.

An airway, a route or an arrival flown as filed or cleared is not checked: its
published altitudes are its minimum. Nor is a climb, which is no worse for
stopping short, or an emergency's direct to a field, which is never refused. With
no terrain data every transmission is the one it was.

A level said as a flight level is compared as the height above the sea it is
flown at (`AircraftState.AboveSeaFt`), which on a day of low pressure is below
what it reads. "Unable … descend and maintain" carries the level as an
instruction element, for terrain and for traffic, so an aircraft the console flies
goes there; it used to read it back and stay where it was.

Tests: `terrain_test.go`. Not verified in the simulator.

## C105 — nothing told an aircraft it was about to hit the ground

**What was wrong.** C104 keeps what Center assigns above the ground. An aircraft
that went below that, or was too low when it arrived on a vector, heard nothing,
and neither did one sinking on its own route. FAA JO 7110.65 2-1-6 makes the alert
a first priority (2-1-2), and Doc 4444 15.7.4 asks it of any radar position.

**What changed** (`terrain_alert.go`), on `contract.TerrainWatch`, which holds the
figures and why, and the same way as Tower (T57):

- Every position report of an aircraft on the frequency is looked at first, and an
  alert is said alone. Traffic due an alert on the same report is called on the
  next one.
- It is said once, until the aircraft is clear of the ground, and once more where
  the cockpit never played it.
- What the pilot says within a minute is the answer, and gets silence. For that
  minute, or until it is clear, no descent is given.

**Two forms** (Doc 4444 15.7.4.2). An aircraft this position has off its published
route (C104) is told to climb, to the minimum over the way it is going as a level,
never one below the aircraft. That is its assigned level, read back and
corrected as one, and a descent it stopped is owed. Any other is told of the
warning and to check its altitude. So is an aircraft in an emergency, which may
have no engines to climb with.

| | On its route | Off it |
|---|---|---|
| FAA 2-1-6 | low altitude alert, check your altitude immediately | …, the minimum IFR altitude in your area is (altitude), climb and maintain (level) |
| NAV CANADA | low altitude alert, verify your altitude immediately, (field) altimeter (setting) | terrain warning, immediate safe altitude (level) |
| ICAO 12.6.1 | low altitude warning, check your altitude immediately, QNH is (setting) | terrain alert, climb to (level), QNH (setting) |
| UK, CAP 413 5.10 | terrain alert, check your altitude, QNH (setting) | terrain alert, climb to (level), QNH (setting) |

The FAA's words hold no climb, so the level is added as an instruction. The
minimum altitude is said only where Center holds one: on a published route it is
the one published there, which Center does not have. The setting is from the
nearest field within 100 NM with a report under two hours old, and is left out at
the flight levels.

**Fields with no tower.** Center works them, and nobody tells it the runway. An
aircraft is taken to be landing on the runway whose final it is on, within 15 NM at
a field it is bound for and 5 NM at any other, or on the nearest runway within
5 NM of a field it is bound for. Those fields are its emergency field, its
destination, the one it left and the nearest there is. **The 5 NM is this
console's.** A field with no airport diagram is not watched near: without the
runway every landing there looks like the ground coming up.

**Left open.**

- An aircraft above the highest minimum there is is not looked at. Any lower, the
  ground is read on each report, cruise at flight level two five zero included.
- The safe level is not compared with traffic. The traffic alert on the next
  report does that, and goes up where down is into the ground.
- The Spanish, French and Italian words are translations of Doc 4444's. No state's
  own phraseology was read for them.

Tests: `terrain_alert_test.go`, and `contract/terrain_alert_test.go` for the
figures. Not verified in the simulator.

## C106 — a level the pilot was passing became the level it was assigned

**What was wrong.** NER12 (N552AA), Washington to Montreal on 17 December, was
level at flight level three five zero when Boston Center said "traffic, four
o'clock, one mile, one four thousand four hundred, CRJ7, descend and maintain
flight level two one zero". The traffic was twenty thousand feet below it. Flight
level two three zero and one niner eight followed within a minute.

- "New flight" had been pressed just after takeoff, so Delivery took the strip
  down, and flight level three five zero with it.
- Departure handed the aircraft over with 35,000 feet. Center read the level only
  from another centre's handoff.
- The pilot checked in with Washington climbing, with the level it was passing.
  With no strip, `assignedAltitude` answered with that report: 19,800 feet.
- Washington handed 19,800 to New York as the assigned level, and New York to
  Boston. Neither check-in, at 34,700 and at 35,000, changed it.
- Boston projected a descent to 19,800 beside a jet climbing through 14,400, and
  stopped it above the jet. Flight level one niner eight was the level "owed"
  once the jet was clear.

**What changed.** All of it is in `standing_level.go`.

- A level that was said is kept with where the aircraft was when it was said. One
  it was passing counts only while the aircraft is level at it. One it was going
  to counts until the aircraft has gone past it.
- Departure's level is kept as a level that was said, not as an assignment. The
  strip still comes first. A check-in that gives only where the aircraft is does
  not replace it.
- A level from another centre stands where some position recorded giving it
  (`contract.Levels`), or the aircraft is at it or flying to it. Otherwise it is
  set aside, and separation uses the altitude the aircraft is at.
- With none of these, no level is handed on.

**Left open.** "New flight" in the air still takes the strip down, so the filed
level is no longer owed (#1477). An aircraft with no strip, and no level given by
anybody, is not asked to verify its altitude when it leaves the one it checked
in at.

Tests: `reported_level_test.go`. Not verified in the simulator.

## C107 — stopped for traffic, sent on, and stopped again ten times in a minute

**What happened.** Flying the timetable at Los Angeles on 24 December, FFT1184 and
UAL417 closed head-on under one centre. FFT1184 was stopped at 17,000 and climbed
again to flight level 270 seven times in 80 seconds, and UAL417 was stopped and
climbed four times. AAL2710 was told to descend via the ANJLL four arrival and
stopped at flight level 320 eight times. All of it queued for one channel, and a
clearance given to AAL2710 there was heard almost five minutes later.

**Why.** Two causes:

- Each of the two head-on looked clear because of the other's stop. Both were let go
  on the next report, and both were in the way again.
- An arrival stopped off a published descent was measured against the level it was
  stopped at, which is clear by construction, and not against the descent it is owed.

After the handoff FFT1184 read its last level back nine times. A readback from an
aircraft handed on was taken for a sign-off and ignored, so it stayed owed.

**What changed.** A stop for traffic stands for a minute before the encounter may be
called over (`alertHold`, as at Approach). An arrival is measured against the bottom of
the descent it is owed. After that minute an arrival whose published descent is still
not clear is stepped down as far as it is. A readback the pilot pressed is heard after a
handoff where one is still owed.

**Tests.** `TestAStopForTrafficIsNotTakenBackOnTheNextReport`,
`TestTheArrivalIsGivenBackOnceTheTrafficHasPassed`,
`TestAPressedReadbackIsHeardAfterTheHandoff`. Not verified in the simulator.

## C108 — descending via an arrival it never heard

**What happened.** Flying the timetable at Los Angeles on 24 December, SKW6290 was
cleared "descend via the IRNMN two arrival" while its reports had stalled, so the words
were not sent. Eight minutes later it was handed to Approach still level at flight level
310.

**Why.** A level nobody heard was withdrawn. An arrival or a direct was not: the record
said the aircraft was descending via it, and nothing was owed.

**What changed** (`route_unheard.go`). The route before an arrival or a direct is
cleared is kept until the words have played, and put back if they never do
(`center.route_withdrawn`). The next report works it out again from where the aircraft
is. A level given in the meantime stands.

**Tests.** `TestAnArrivalNobodyHeardIsGivenAgain`. Not verified in the simulator.

## C109 — "verify readback" said after the readback

**What happened.** Simulated O'Hare, 25 December 2026, two flights together:

| | O'Hare before minute 72 | after it, when calls reached the cockpit late |
| --- | --- | --- |
| Reminders said | 58 | 115 |
| After the pilot had read back | 31 | 74 |

Those 105 took 524 seconds of the channel.

**Why.** A reminder waited in line like any other call, and nothing looked again when it was reached. The second about a level
was decided while the first was still in line.

**What changed** (`reminder.go`). What Departure does since P63, without its marker:
- A reminder may be said for ten seconds after it was decided. One reached later is dropped, and Center looks again at
  once. A pilot who has read back hears nothing. Nor does one whose instruction was replaced, or that was handed on. One who has not
  is reminded, from the first reminder's place in line.
- One in line at a time. The next window opens when it has been said, and one that was dropped does not count toward the
  two.
- A pilot who is answering just then is waited for, as before.
- With no word of a reminder for four minutes, the next is decided without it.
- A level is reminded of twice, and an arrival or a direct once, as before.

**When things happen**, from the pilot hearing the words (H), with a reminder that takes five seconds to say:

| | Free channel, before and now | Calls wait 60 s, before | Calls wait 60 s, now |
| --- | --- | --- | --- |
| First reminder decided | H + 20 s | H + 20 s | H + 20 s |
| First reminder said | H + 20 s | H + 80 s, read back or not | from H + 80 s, if still owed |
| Second reminder decided | H + 45 s | H + 45 s | from H + 105 s |
| Second reminder said | H + 45 s | H + 105 s, read back or not | from H + 165 s, if still owed |

Nothing waits for a reminder here. An instruction not read back holds a handoff for 45 seconds from when it was issued, as before.

**Checked against the recordings.** Of the 105 said after the readback, 96 were reached more than ten seconds after they were
decided, and would not have been said.

**Left as it is.** A readback made within the ten seconds, or in the moments the reminder is on its way to the cockpit, can
still be followed by it.

**Tests.** `reminder_test.go`. Not verified in the simulator.

## C110 — told again to contact the next position, before the first time was said

**What happened.** Simulated O'Hare, 25 December 2026. ENY3549 was handed on at minute 92.1 and told again at 93.2 and
94.2. The first of the three was heard at 127.7, and there was no repeat left for a pilot who had missed it. In two flights
Center handed on 989 aircraft and said it again 421 times. In 385 of those the pilot had heard none of it yet. Before minute
72, with the channels less full, it was 21 of 22.

**Why.** The minute a pilot has to change frequency was counted from the decision and not from the hearing.

**What changed** (`handoff_repeat.go`).
- The minute runs from when the pilot heard the handoff (`State.HandedID`, `center.handoff_settled`). Nothing is said again
  while the call may still be in line. A repeat is waited for in the same way.
- One that did not play is said again on the next report. It took a minute.
- With no word of it for four minutes it is said again. It took a minute here too.
- The next position telling this one that the pilot has not called does not add another while the first is in line. It asks
  a second and last time two minutes later, which is past the four minutes, so that one is always answered.

A pilot who asks for the frequency is still told at once. On a free channel a repeat comes a minute after the words were
said, a few seconds later than before.

**Checked against the recordings**, with the frequency each aircraft was on when the new rule first looks. Of the 989 handed on,
68 were still on Center's frequency then and would be told again, 64 of them after minute 72. The aircraft were flown as they
heard the old calls, so this is an estimate.

**Tests.** `handoff_waiting_test.go`. Not verified in the simulator.

## C111 — waiting for ever for word of a level or an arrival

**What happened.** Simulated O'Hare, 25 December 2026, with jammed channels: AAL1670's climb waited 58 minutes (#1602). With
no delivery result the readback clock set itself again every 30 seconds and did nothing else. In the clean flight of 26
December (kord/22) 3 of the 2,339 things Center said had no result, all in the last seconds of a session or of the recording,
and the slowest result took 93 seconds.

**What changed** (`result_missing.go`). What Departure does since P63. After 90 seconds without a result a marker goes in line:
a reminder already out of date, which is never said. Word that it was dropped means the line has got past the call. If there
is still no result one window and the length of the call later, the call is said again as "verify readback", with what it told
the aircraft to do, from the marker's place in line. With no word of the marker for ten minutes it is said again without it. A
level or a direct whose time was not recorded has its marker at the first look.

**Why it is safe.** The call counts as heard only when one of the two has played, and a late "not played" for the first does
not withdraw it once the second is decided. So it is said again only while both a pilot who has it and one who has not may fly
it:
- Not at all once something newer has replaced it: another route, a level in place of an arrival's altitudes, a deviation, a
  handoff, or a direct's fix passed.
- Not yet while the traffic or the ground does not allow it, the aircraft is on a heading or was just alerted, or the pilot is
  on another channel. It stays watched.
- An arrival some of whose fixes are behind the aircraft is said without its element: one that flies the element from its
  start would turn back.
- Two at most, then it is left, neither heard nor withdrawn.

**Left as it is.** "Cross WYNDE at one one thousand" said again after WYNDE still names it.

**Tests.** `result_missing_test.go`, `result_missing_internal_test.go`. Not verified in the simulator.

## C112 — an aircraft Departure stopped low was never climbed

**What happened.** Simulated O'Hare, 26 December 2026.
- RPA4768 out of Louisville: Departure gave it four thousand at minute 60.3 and handed it on 13 seconds later. Center said
  "radar contact" in five sectors, one after the other, and it flew to Chicago at four thousand.
- GJS4601 out of St Louis: the same at eight thousand from minute 94, filed for FL230.
- RPA3448 and ENY3352: the same at four thousand.

**Why.** Center climbed a check-in to the cruise on its strip, and read a strip without one as "nothing owed". No separate
cruise means that the level and the cruise are the same (`contract.Strip`), and Departure reads it so.

**Whose strips are like that.** An aircraft the console flies, caught in the air already cleared to its cruise. A real pilot
too: Delivery writes a cruise only where it cleared them to something lower first, so one cleared straight to the filed level
has none.

**What changed** (`climb.go`). With no cruise on the strip, its only level is owed, by the rules of any other climb: whose sky
it is, the direction of flight, and traffic. It is not owed to an aircraft that
- has no IFR clearance or no level on the strip. No level is taken from anywhere else.
- is within 300 feet of the level, or above it.
- is coming down, or cleared to a level below where it is.
- was brought down by the last centre, for its destination or because the pilot asked. The level is handed on with a mark that
  says so (`lowered`). ENY3398 would otherwise have been climbed back from ten thousand to fourteen.
- is nearer its destination than where the descent from that level begins.

**Checked against the recording.** The new rule was worked out for each aircraft's first call to each Center position. 54 such
calls, from 38 aircraft that were still climbing or had been stopped, would be answered with the climb. No arrival would. The
aircraft were flown as they heard the old calls, so this is an estimate.

**Heard by pilots.** "Radar contact, climb and maintain flight level two three zero", where it was "radar contact". One already
climbing to that level hears it once more, as one with a cruise on its strip always has.

**Left as it is.** A strip with a cruise beside its level does not look at the `lowered` mark: an aircraft brought down by one
centre may still be climbed back by the next. Changed by C138.

**Tests.** `only_level_test.go`. Not verified in the simulator.

## C120 — a pair held by two positions, and both moved their own (#1607)

**What was found.** 26 December 2026, making Departure hand over sooner (P66). Of two aircraft one position works, one is moved
(`contract.OtherAircraft.WorkedInstead`). With one on Departure and the other on Center, nothing said which: both deciding on the same
report, both moved their own. Two moves were never seen to undo each other. The second is an instruction nobody needed.

**What changed.**

- `contract.EncounterWatch.Due`, which Departure and Center use, leaves a predicted loss to the other position when the aircraft that is to
  move is theirs. It is the same one of the two as before: of two going the same way the one behind, and otherwise the lower flight ID.
- It waits only while the loss is more than a minute away. If it is still coming then, that aircraft could not be moved, and this
  position moves its own. Unsafe proximity is said to both, as before.
- Who works an aircraft is read from the shared level record. Departure takes its name off at the handoff, and Center wrote its own only with
  the first level it gave. Now it puts its name on the level an aircraft came with when that aircraft calls (`takeLevelOver`).

**Why not wait longer, or always.** A position cannot see why another does not act: an instruction still waiting, no level free, a
heading it may not give. Neither moving is worse than both.

**Left as it is.** Approach climbs or turns one of a pair by flight ID whoever holds the other (A107, A116). It may still stop its own
aircraft's climb or descent short of traffic the other position is moving. That is one instruction more and takes neither toward the other.
Inside a minute both Departure and Center may act.

**Heard by pilots.** Fewer turns and levels for traffic another controller is already moving, and some a minute later than before.

**Tests.** `test/scenario/handed_pair_test.go` flies the real Departure and Center on one encounter, each way round: both deciding at once,
and the chosen one not moving. `encounter_test.go`. Not verified in the simulator.

## C113 — what a call lost under a safety alert had in it

**What was found.** 28 December 2026. A safety alert that says where to fly now sends back every older call still in line that does (A143),
and Center is told each was never said. Tests through the module showed what Center then did:

| Never said | What Center did |
| --- | --- |
| A climb or descent | Right: the level the alert replaced was owed, and given when the traffic had passed. |
| An arrival, or the turn back to the route after a vector | Right: decided again on a later report. |
| A direct the pilot had asked for | Took it back and forgot the request. The pilot would have had to ask again. |
| Any direct | Put back what was owed before it, and so lost the level the alert had taken the aircraft off. It would have stayed at the alert's level. |
| A deviation around weather with "when able, direct" | Forgot the request, and kept "deviating" on record. |
| "Radar contact" with a level | Gave the level later, and never said "radar contact". |

AAL2285 at a simulated O'Hare, 27 December 2026, is the last one: "radar contact, climb and maintain flight level three four zero" was in
line when it was told to descend for traffic.

**What changed.**

- `unsaid.go` keeps the call that said "radar contact" (`State.Contact`) and the pilot's request for a direct or a deviation
  (`State.RouteAsked`) until they are heard. "Radar contact" is said on the next report after one that was not. The request is answered
  again through the same rules, from where the aircraft is then, once the alert is over and its level is read back.
- Taking an arrival or a direct back (`withdrawRoute`) leaves the level owed since. Where that level was the direct's own, the one before
  it is owed.
- A deviation that comes with a direct is taken back with it.

It is the same for a call lost any other way, such as one to an aircraft that had left the frequency.

**Left as it is.** "Deviation approved, maintain flight level two four zero", off an arrival, is sent with no elements. So an alert does not
send it back, and it can still be said after one.

**Heard by pilots.** "Radar contact" and "proceed direct" after an alert, where there was nothing.

**Tests.** `overruled_test.go`. Not verified in the simulator.

## C121: a field with several runways was said to have one (#1704)

**What was found** (#1704). A pilot heard one runway, the first of the field's configuration: "Denver information Charlie, runway three four
left in use", and "runway change, runway three four left now in use". At Denver to the north nobody lands on 34L. At Atlanta the one named
is for landings only, and at Dallas to the south no jet uses it. The runway each aircraft was given itself was right.

**The rule.** An ATIS gives the "landing and departure runway(s) in use" (FAA JO 7110.65 2-9-3).

**What changed.** The field's configuration says which ends jets land on and depart from (`contract.FieldRunways`), and the ATIS answer says
"landing runways three five left and three five right, departing runways three four left and three four right". A field that does everything
on one runway, or publishes no configuration, is said as before. Four languages.

**Tests.** `TestAnATISNamesTheLandingAndTheDepartingRunways`. Not verified in the simulator.

## A level is taken until the aircraft at it is seen leaving it (#1740)

The check this position makes before it gives a level now counts an aircraft at the level it is still flying, as well as at the
one it was given, until it is seen on its way (FAA JO 7110.65 5-5-5). The reasons and the numbers are in A148 (`docs/approach.md`).

## C122: a climb through the level of traffic it met was given

**What was found.** Denver, simulated, 30 December 2026. Departure turned UAL647 four times for FFT2818 and the arrivals around it, and
handed it on level at 12,000 feet. Center answered its first call with "climb and maintain flight level three three zero". FFT2818 was
nine miles ahead at 12,900 feet, the other way. Center said "traffic alert" a second later, with nothing to do about it, and they passed
at 0.52 miles and 340 feet.

The level was checked. The check lets a moment inside both minima pass where the two are moving apart vertically, so that an aircraft can
leave a level it shares. UAL647 was to pass 13,000 feet after half a minute, 4.2 miles from the arrival, and to be moving apart from it
from then on. So nothing was found.

**The rule.** Radar separation is five miles, or a thousand feet (FAA JO 7110.65 5-5-4, 4-5-1), through the climb and not only at the end.

**What changed.** `climbedThrough` also looks for an aircraft whose level the climb or descent goes through and that comes inside both
minima on the way. The climb is then owed, as it is behind any other traffic, and given on the first report it is clear.

**What pilots hear.** "Radar contact, unable flight level three three zero due traffic, expect higher", and the climb a minute or so
later.

**What it costs.** The recorded pictures of six simulated runs were asked again: 1,262 climbs, 20 of them newly held. Of those 20, 14
did come inside five miles and a thousand feet.

**Left as it is.** `contract.EncounterWatch`, which looks on every report, makes the same allowance. Approach uses the same check and has
the same gap. Both are in `contract`, and were not changed here.

**Tests.** `climbed_through_test.go`, from the recorded positions. Not verified in the simulator.

## C123: a direct turned an aircraft back towards the traffic it had been alerted about

**What was found.** The same meeting as C122. UAL647 came to Center on Departure's heading of 215, given for FFT2818. Center alerted it about
FFT2818, and four seconds later said "cleared direct WITNE". WITNE was northeast, behind it. It turned left, across the nose of the
arrival eight miles off, and they passed at half a mile.

The turn back from a vector was checked for traffic, on a straight track from where the aircraft was. That track was clear. The turn onto it,
through 180 degrees, was not looked at. A direct that a pilot asked for was not checked for traffic at all.

**What changed** (`turnBackBlocked`).

- A direct is not given to the side of an aircraft there is an alert open about. A turn of more than 150 degrees may be flown either way and
  counts as both sides.
- A direct a pilot asks for, and the direct back onto an arrival, are checked for traffic as the turn back from a vector is.
- All of them also look for a climb or descent through the level of traffic (C122), inside the same three minutes.

A turn back from a vector waits, and is given on the first report it is clear.

**What pilots hear.** "Unable direct WITNE due traffic" where they asked. On a vector nobody asked about, the direct a little later. Four
languages.

**What it costs.** In four simulated runs Center gave 67 directs, 7 of them with an alert open. At most those 7 would have waited for the
alert to end.

**Left as it is.** The turn itself is still not predicted where no alert is open. "When able, proceed direct", with a deviation around
weather, is not checked: nobody knows when the pilot will turn.

**Tests.** `direct_traffic_test.go`, and `direct_traffic_internal_test.go` from the recorded positions. Not verified in the simulator.

## C130: a terrain alert that did not play twice was not given again

**What was found.** Read in the code beside Approach's A136, 30 December 2026. No terrain alert has failed to play in a recorded flight that was looked at. One that did
not play was sent once more, and then nothing until the aircraft was clear of the ground, however long it flew on towards it.

**What changed** (`terrainAlert`), as Approach does it. After the two tries it is given again every 30 seconds while the ground is still ahead (`alertedAgainAfter`).
Those are said in turn and not ahead of everybody, because a cockpit that cannot speak would otherwise go first each time. One still waiting for the channel when the next is due is not said (`StaleAt`). One that played is said once, as before.

**What it costs.** For a minute after each, nothing here sends the aircraft down (`terrainAnswerWithin`).

**What pilots hear.** The terrain alert again, once their radio works.

**Tests.** `TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead`. Not verified in the simulator.

## C131: a first call that asked for a level was climbed and never identified

**What was found.** 2 December 2026, with `center-corpus-v1` (#1317); read in the code again on 30 December. "Montreal center, test one two three, flight level
two three zero, request flight level three five zero" is heard as a level request with the check-in beside it. It was answered "climb and maintain flight level
three five zero". The pilot was never told "radar contact", and the position kept no record that it had identified the aircraft.

**What changed** (`firstCallAsking`). A first call to this position that names the level it asks for is identified and answered in one transmission: "radar
contact, climb and maintain flight level three five zero". Whatever the request is answered with comes after "radar contact", a refusal included. It applies
to an aircraft in the air in this position's own sky. One in somebody else's is answered as before.

**What it costs.** Nothing found. The level said again later is the level alone.

**What pilots hear.** "Radar contact" in front of the answer to a level asked for on the first call.

**Tests.** `TestAFirstCallAskingForALevelIsIdentifiedAndAnsweredTogether`, `TestALevelAskedForAfterTheFirstCallIsNotIdentifiedAgain`. Not verified in the
simulator. Approach and Oceanic have the same shape and are not changed (#1317).

## C132: the weather deviation had no button

**What was found.** 30 December 2026, reported by the user: Center has answered a deviation around weather since C41 and C44, and pilots did not know,
because nothing on the HUD offered it. Spoken or typed was the only way to ask, so a pilot flying by button, or on a console with no model, could not ask at
all, and one a deviation had taken off a descend-via arrival had no button to get its altitudes back.

**What changed** (`offerWeather` in `menu.go`). An identified aircraft is offered **Weather deviation**, a choice of *Left*, *Right* or *Either side*: the
pilot picks the side because the pilot is the one who sees the cells. Each is the `weather_deviation` act C41 answers, so the approvals, refusals and
alternatives are the same ones. What ends it is offered too. An aircraft told "advise when able to proceed on course" is offered **Back on course**
(`on_course`). One off its arrival is offered **Rejoin arrival** instead, a `direct_request` naming no fix, which C44 answers with a direct to the next fix
of the arrival ahead and "descend via"; it is offered only while such a fix is ahead.

**What it costs.** Three more calls for `make explore` to press from every identified Center state. Not run for this change.

**What pilots hear.** Nothing new. They see the buttons.

**Tests.** `TestAWeatherDeviationIsAskedForAndEndedByButton`, `TestAnArrivalLeftForWeatherIsRejoinedByButton`. Not verified in the simulator.

## C134: traffic about to level off was taken to go on through its level

**What was found.** In `kmia/3`, a simulated Miami of 1 January 2027, C101 was level at 7,000 feet when Miami Oceanic took it down to 4,000 for AAL599. Approach had given AAL599 8,000, and it was at
8,095, still descending at 1,700 feet a minute. It levelled three seconds later, a thousand feet above C101. ENY3926 was told "traffic alert ... descend and maintain four thousand
immediately" for DAL2347, at 8,088 feet on its way to 8,000. Both lost their climb for nothing.

Since C96 `trending` let a recorded level stand only until the traffic was within 100 feet of it. From there to the moment its rate fell below 500 feet a minute it was projected two minutes further on,
3,400 feet through its level. The traffic had levelled within 100 feet, twenty seconds after the instruction, in 13 of the 111 instructions and alerts for traffic in `kmia/2`, `kmia/3`, `kden/14` and `kord/30`,
and was a thousand feet from the aircraft that was moved for it. The level those aircraft had been given was heard on the radio for two and is taken from where they levelled for the rest.

**What changed** (`trending`). A level recorded for the traffic stands until the traffic is more than 300 feet past it. Traffic with no recorded level is projected on as before.

**Why 300 feet.** It is what this package already calls being at a level (`atLevelFt`), from the tolerance a Mode C readout is validated by (FAA JO 7110.65 5-2-15). Less would
move others for an ordinary overshoot.

**Traffic that busts its level.** Past the 300 feet it is projected two minutes on again, by the report it is seen on. At 1,700 feet a minute that is some 14 seconds later than before, with 700 feet left above an aircraft
a thousand feet under it, and where the two are converging inside two and a half miles the alert comes at once (`EnRouteProximity`). Traffic that stays inside the 300 feet is judged at its recorded level, as
before. A level recorded and since changed is the risk that was there before.

**C133 was dropped.** It kept a departure still owed its climb from being descended under an arrival Approach was bringing down, written for `kmia/2`, where that was done to departures 16 times until 15:04. Departure's P81 was
flown first: in `kmia/3` it was 5 times, on three flights. Two of the three are the fault above. The third, EJA189 under AAL1448, is what C133 was for, and came no nearer than 3.2 miles and a thousand feet. And calculated
from the recording, with nobody reacting, C133 would have kept AAL1868 at 4,000 feet to meet AAL1020 there at 0.2 miles.

**What pilots hear.** Fewer descents and alerts for traffic that is levelling off a thousand feet away.

**Tests.** `TestTrafficAboutToLevelIsNotTakenToGoOnThroughItsLevel`, `TestTrafficAboutToLevelOffAClimbIsNotTakenToGoOnThroughItsLevel`, `TestTrafficThroughItsLevelOrWithNoneIsTakenToGoOn`. Not flown, and not
verified in the simulator.

## C135: where the one of a pair chosen to be moved had no level to go to, the other was never asked

**What was found.** In `klax/10`, a simulated Los Angeles of 1 January 2027, AAL686 and DAL782 left on DOTSS2 and climbed together in Center's sky, DAL782 behind and
above. AAL686 climbed 200 feet a minute faster. At 16:19:47 they were under a thousand feet apart, less than a mile from each other, and nothing was said for 39 seconds. AAL686 was stopped
at 16:20:26, after DAL782 had been handed to the next sector, and they had come to 827 feet.

Of two aircraft one position works, it moves one, and the rule names it: of two in trail the one behind. That was DAL782. Every level above AAL686 was one AAL686 was about to climb
through, so DAL782 had none to go to. AAL686 had one, 13,000, and was never looked at, because the pair was DAL782's to solve. The same held for an aircraft that had been moved for
this traffic once already:

| Flight that could have been stopped | The one chosen | Nobody acted from | They came to |
| --- | --- | --- | --- |
| FDX803, climbing to 390 | JBU300, level at 330 | 15:05:39 | 2.79 NM and 557 ft |
| DAL515, climbing to 350 | LXJ270, moved to 15,000 a minute and a half before | 15:20:05 | 2.25 NM and 37 ft |
| UAL2743, climbing to 390 | DAL515, climbing to 350 | 15:30:49 | 3.96 NM and 572 ft |
| AAL686, climbing to 350 | DAL782, climbing to 410 | 16:19:50 | 0.76 NM and 827 ft |
| FDX3901, climbing to 370 | AAL335, level at 370 | 16:39:23 | 4.77 NM and 930 ft |

Read again from six recordings, with neither aircraft on an arrival's published descent, a predicted loss stood a minute away or less for eight seconds or more with nobody asked 13 times:
seven in `klax/10`, one in `klax/9`, two in `kmia/2`, three in `kden/14`, none in `kmia/3` and `kord/30`. Seven of the 13 came inside five miles and a thousand feet.

**What changed** (`due`, `approaching`). A pair is still worked through the one the rule names. When the loss is a minute away or less and is still coming, the other one is looked at as well, and
given a level if it has one. A level given to the first ends the predicted loss the moment it is given, so a loss still coming means it was not moved, or not far enough. It is the
same half of two minutes after which this position already steps in for another one that did not act (`TheirsFirst`). Only a loss the two are flying into counts, not two final levels that are too near.

**No dead end.** The level it was climbing to is owed, and comes back as after any other traffic. Where the second has no level either, the traffic is called to it once.

**What it costs.** A few more calls an hour at a busy centre: at most twelve in the three hours of `klax/10`, with five on an arrival's descent, where the calculation does not know the level
an aircraft is going to. Two reports handled in the same moment could move both, one up and one down, which are away from each other.

**What is left.** DAL515 had no level in the calculation: a third aircraft was climbing under it. LXJ270 had been climbed into its way, from 13,000 to 15,000 (C136). And the check takes every aircraft to climb
at 2,000 feet a minute, so it cannot see one overtaking another from below until they are a thousand feet apart (`contract.LevelAfter`, which is not Center's).

Considered and not done: refusing a climb through the level of an aircraft in trail. It would have held 51 climbs in the same six recordings, and two of them came close.

**Left on purpose.** Center's climb at check-in cancels the altitudes still ahead on the SID, which is what "climb and maintain" means (FAA JO 7110.65 4-3-2 e.5). In `klax/10` all 11 that passed
FIXIT, published at 10,000, crossed it at 13,300 to 14,600 feet, and four passed LADYJ, published at 8,000, at 8,200 to 8,500.

**What pilots hear.** "Traffic, six o'clock, one mile, one five thousand six hundred, A359, descend and maintain one three thousand", sooner, and sometimes said to the other aircraft of the two.

**Tests.** `TestTheOtherOfAPairIsMovedWhereTheOneChosenWasNot`, `TestTheOtherOfAPairIsNotMovedWithoutALossComing`. Not flown, and not verified in the simulator.

## C136: an aircraft was climbed into the way of traffic that was climbing through its new level

**What was found.** In `klax/10` at 15:18:37 LXJ270 was level at 13,000 feet and DAL515, eight miles away, was climbing through 9,000 to flight level 350. They were to miss five miles by a little in
a minute and a half, and Center climbed LXJ270 to 15,000. DAL515 was on its way through that level too. On the straight lines the check flies they would have been ten miles apart by then. Both
turned onto the same route, and they met at 15,000 feet, 37 feet and 2.25 miles apart.

It was not the rate of climb: DAL515 climbed at the 2,000 feet a minute the check assumes. In six recordings Center moved an aircraft five times to a level that traffic it worked too was still on its way to or through,
with more than half a minute left and no alert:

| Moved | For | They came to | Had it stayed (calculated from the recorded tracks) |
| --- | --- | --- | --- |
| LXJ270, 13,000 to 15,000 | DAL515, climbing to 350 | 2.25 NM and 37 ft | DAL515 could be stopped at 11,000 |
| UAL1978, 360 to 370 | UAL2601, climbing to 370 | 4.05 NM and 734 ft | UAL2601 could be stopped at 350 |
| AAL1919, 340 to 360 | AAL1868, climbing to 360 | 5.49 NM and 1,072 ft | AAL1868 could be stopped at 310 |
| AAL2519, 25,100 to 22,000 | AAL1868, climbing to 360 | 6.51 NM and 1,208 ft | no loss within a minute |
| AAL3189, 230 to 240 | C101, climbing to 400 | 11.6 NM and 1,989 ft | no loss within a minute |

**What changed** (`inItsWay`). Such a level is not given where this position works the traffic too. The traffic is called, and the climbing aircraft is stopped with a minute left if the two are still coming together,
which is C135. This needs C135.

**No dead end.** With half a minute left the traffic was not stopped, and any level that is clear is given, as before. So is one in a traffic alert, and one where another position works the traffic.

**What it costs.** A loss is prevented up to a minute later than before in these cases, and by the climbing aircraft, which loses some of its climb.

**What pilots hear.** "Traffic, twelve o'clock, eight miles, niner thousand, A21N" without a climb after it, and the climbing one "climb and maintain one one thousand".

**Tests.** `TestAnAircraftIsNotClimbedIntoTheWayOfTrafficThatIsClimbing`, `TestTheTrafficIsStoppedInsteadWithAMinuteLeft`, `TestALevelTheTrafficWillNotReachIsStillGiven`. Not flown, and not
verified in the simulator.

## C138: an arrival on its way down was climbed back to its cruise by the next position

**What was found.** In `kden/14`, a simulated Denver of 1 January 2027, SKW5324 was on its way down to flight level 180 for Oklahoma City. Kansas City Center handed it to Fort Worth Center at
18:59:13, 81 miles from the field and through 26,300 feet. Fort Worth answered its first call with "radar contact, climb and maintain flight level three seven zero", which was its cruise.

A position that takes an aircraft gives it the rest of its climb at the first call. It asked whether the aircraft was under its cruise, and not whether it had been brought down for its destination.
The position before sends a mark that says so (`lowered`, C112), and it was only looked at where the strip had no cruise of its own.

In six recordings a centre position handed on an aircraft it had brought down 25 times. Eight times, on seven flights, the next one climbed it back:

| Flight | For | Where | Was going down to | Climbed to | What came of it |
| --- | --- | --- | --- | --- | --- |
| SKW5324 | Oklahoma City | 79 NM out, 25,800 ft | FL180 | FL370 | The recording ends there |
| SKW4759 | Sioux Falls | 139 NM out, 36,100 ft | 10,000 | FL370 | Brought down again 2:46 later, and only to FL180. Approach got it at 18,600 ft |
| SKW571G | Lincoln | 90 NM out, 26,000 ft | 10,000 | FL310 | Descended again a second later |
| SKW571G | Lincoln | 65 NM out, 19,500 ft | 10,000 | FL310 | The same, by the next sector |
| UAL1045 | Omaha | 75 NM out, 19,500 ft | 10,000 | FL310 | Descended again a second later |
| SKW5542 | Los Angeles | 59 NM out, 10,400 ft | 10,000 | 12,000 | Descended again after 47 seconds |
| SKW6204 | O'Hare | 57 NM out, 10,000 ft | 10,000 | 16,000 | Descended again after 47 seconds |
| SKW5783 | O'Hare | 58 NM out, 10,100 ft | 10,000 | 16,000 | Stopped at 12,000 after 31 seconds |

**What changed** (`owedCruise`, `descentBegun`). The cruise is not owed to an aircraft that was brought down and is nearer its destination than where the descent from that cruise begins. The offer a centre makes
before a handoff says it too, so the position below does not refuse an aircraft as one it would send straight back up (`wouldHandBack`).

**What stays.** One brought down far from its destination still gets its cruise: SKW6099, 250 miles from Oklahoma City, was given its thousand feet back, and still is. So does every departure.

**No dead end.** The aircraft keeps the level it has read back, and the rest of its descent and its handoff come as for any arrival.

**What pilots hear.** "Radar contact" at the next position, where it was "radar contact, climb and maintain flight level three seven zero" in the middle of a descent.

**Tests.** `TestAnArrivalOnItsWayDownIsNotClimbedBackToItsCruise`, `TestAnAircraftBroughtDownFarFromItsDestinationGetsItsCruiseBack`, `TestTheSectorBelowTakesAnOfferedAircraftOnItsWayDown`. Not flown, and not
verified in the simulator.
