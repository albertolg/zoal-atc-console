# Hardening Ground Control

What the Ground controller does today, which real-world duties are missing, and
the scenario plan and implementation record for closing the gap. The accepted
profile below authorizes only the phased work it names; every unmodeled fact
continues to withhold positive movement authority.

The audit was performed on 2026-08-31 against the current `internal/atc/ground`
package, its then-current tests, the Ground use-case catalog, the v1 state machine at
`~/Documents/ATC`, and the current public
[FAA Order JO 7110.65BB](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/),
effective 2026-07-09. The primary procedural sources are:

- [Chapter 3, Section 7 — Taxi and Ground Movement Procedures](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap3_section_7.html)
- [Chapter 3, Section 1 — Airport Traffic Control, General](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap3_section_1.html)
- [Chapter 3, Section 3 — Airport Conditions](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap3_section_3.html)
- [Chapter 3, Section 6 — Airport Surface Detection Procedures](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap3_section_6.html)
- [Chapter 3, Section 11 — Helicopter Operations](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap3_section_11.html)
- [Chapter 2, Section 1 — General Control](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap2_section_1.html)
- [Chapter 2, Section 4 — Radio and Interphone Communications](https://www.faa.gov/air_traffic/publications/atpubs/atc_html/chap2_section_4.html)

FAA procedure is the first acceptance profile for this controller. Local
facility directives and letters of agreement can alter position ownership,
frequencies, runway-use coordination, low-visibility procedures, and ramp
boundaries. Those must be represented as explicit profile facts; the controller
must not invent them from an airport identifier or from the LLM.

Per `CLAUDE.md`, any eventual fix outside `internal/atc/ground` stops and asks.
This document labels those dependencies instead of silently assigning them to
Ground.

## Audit conclusion

The two reported failures are confirmed:

1. Ground transfers a departure to Tower, or requests an intermediate runway
   crossing, only after the pilot explicitly reports holding short. A world
   update showing that the aircraft has reached the assigned hold point does not
   trigger either action.
2. Ground receives participant, stale-participant, non-participant, and unknown
   tracks in `World.Tracks`, but never reads them. It can therefore route two
   participants head-on, taxi through an observed non-participant, or omit an
   FAA-style `follow A321`, hold, give-way, or traffic instruction.

The second issue is larger than adding traffic words to the prompt. The current
controller decides one flight at a time and keeps only per-flight private state.
It has no shared record of surface routes, movement authority, queues, or
conflicting instructions. Surveillance can show where another aircraft is now,
but not what another Ground instance already told it to do. Realistic
multi-aircraft behavior therefore needs both traffic-aware Ground policy and a
shared, fenced surface-authority contract.

The audit found 27 material gaps. The highest-risk ones are automatic runway
boundary handling, traffic-aware multi-aircraft sequencing, exact Ground–Tower
crossing coordination, operationally valid routes, surface surveillance
quality, runway-incursion detection, emergency priority, readback integrity,
and real-model acceptance coverage.

“Enough room” has a deliberate boundary. Ground must use known traffic and
conditions to avoid issuing conflicting movement instructions and must provide
traffic, follow, hold, or caution information when appropriate. FAA 3-6-3 also
leaves visual navigation and avoidance of parked or taxiing aircraft, vehicles,
and persons with the pilot. The simulation should not claim guaranteed wingtip
clearance unless it has aircraft dimensions, pavement geometry, obstacles, and
fresh enough position evidence to make that claim.

## Current implementation

The package has useful foundations:

- deterministic airport-diagram routing with one-way edges and a preference to
  avoid runway pavement;
- one preferred direction on each of two parallel taxiways, from the runway in
  use (`direction.go`, G101);
- outbound and inbound taxi instructions;
- a hold at the first runway encountered and sequential handling of later
  runway holds;
- a pilot-requested progressive-taxi mode;
- Tower approval before a Ground-issued crossing instruction;
- a route reserved as far as the next runway it crosses, and the rest before
  that crossing (`onward.go`, G106);
- a conservative wait when Tower does not answer;
- exact currently modeled taxi/crossing readbacks, transaction-fenced bounded
  reminders, and delivery-result compensation for those instructions;
- an own-aircraft runway-proximity alert; and
- a runway-in-use fact rather than an LLM-selected runway.

Its language boundary now also accepts `distress` and `urgency`, preserves up to
three acts from one transmission, and applies deterministic emergency priority
after language judgement. Explicit callsign mismatches and unusable transcript
capture fence movement-bearing acts. Required Ground readbacks include the
callsign, assigned departure runway, and every hold-short or crossing runway;
any route or destination the pilot supplies is also checked. The configured
real model is exercised by a tagged corpus through the production prompt and
parser; routing and authority remain deterministic policy.

The executable catalog now covers the full Ground use-case inventory with
implemented, partial, missing, or deferred status mapped to the findings and
milestones below. Traceability tests require every G1–G27 finding to land in the
catalog and require every active spoken use case to have clean, colloquial, and
plausibly STT-damaged corpus evidence.

## FAA duty inventory

This table is the bounded answer to “all situations.” It covers duties that can
reach, constrain, or be observed by a civil Ground position at an FAA towered
airport. Military-only rules, non-towered advisory service, and airline/ramp
business functions remain explicit profiles rather than being mixed into the
first controller.

| Duty family | FAA basis | Current status | Finding |
|---|---|---|---|
| Establish position and issue a specific movement route | 3-1-7, 3-7-1, 3-7-2 | Partial: ownship is snapped to the nearest node or pilot-stated origin; route is graph-only | G6, G7, G12 |
| Confirm the departure runway and handle an intersection departure | 3-7-1, 3-7-2, 3-1-4 | Partial runway selection; no intersection-departure length or Tower notification | G5 |
| Hold short, obtain acknowledgment, and monitor compliance | 2-4-3, 3-7-2, 3-7-4 | Partial: hold readback and centerline-distance alert for own flight only | G11, G19 |
| Transfer a departure to Tower at the runway | 2-1-14 through 2-1-17, local directive | Reactive only after a pilot report; no accepted transfer | G1, G23 |
| Cross or otherwise use a runway with Local/Tower authority | 3-1-3, 3-7-2 | Partial: no crossing point and no explicit completion notice/profiled visual aid | G3, G4 |
| Cross each runway separately and hold after crossing as needed | 3-7-2 | Partial: later holds exist, but point, geometry, delivery, and completion contracts are incomplete | G3, G4, G24 |
| Sequence known surface traffic; follow, hold, give way, or provide traffic | 3-1-1, 3-1-6, 3-7-1 through 3-7-4 | Missing; all world tracks are ignored | G2, G8 |
| Control multiple participant aircraft without conflicting authorities | 2-1-1, 2-1-2, 3-1-1 | Missing shared surface authority and frequency sequencing | G2, G8, G27 |
| Account for non-participant and unidentified traffic | 3-1-1, 3-1-6, 3-6-2 through 3-6-4 | Missing | G2, G12 |
| Progressive taxi by request, controller need, field condition, or low visibility | 3-7-2 | Partial: pilot-requested only | G9, G14 |
| Stop, amend, cancel, reroute, expedite, or recover a lost/wrong-turn aircraft | 2-1-5, 2-1-18, 3-7-2 | Mostly missing | G9, G18 |
| Protect for jet blast, prop wash, rotor wash, and abnormal power | 3-7-3, 3-11-1 | Missing | G17 |
| Support wheeled, hover-, and air-taxi helicopter/powered-lift operations | 3-11-1 | Missing | G17 |
| Hold for approach/departure areas, ILS critical areas, POFZ, and OCS | 3-7-2, 3-7-5, 3-7-6 | Missing facts and policy | G15 |
| Use current closures, construction, braking, contamination, lighting, disabled-aircraft, and ash information | 3-3-1 through 3-3-3, 3-1-14 | Missing | G16 |
| Control vehicles, equipment, and personnel on the movement area | 3-7-1, 3-7-2 | Missing entity/input model | G13 |
| Use surface detection, identify tracks, handle false/unidentified targets, and respond to safety logic | 3-6-1 through 3-6-4 | Partial world picture; no source quality, identity lifecycle, or alert input | G11, G12 |
| Observe and relay aircraft abnormalities or unsafe airport conditions | 3-1-10, 3-3-1 | Missing | G16, G22 |
| Handle emergency, distress, urgent, medical, minimum-fuel, and priority movements | 2-1-2, 2-1-4, 2-1-6, Chapter 10 | Partial: own-flight distress/urgency preempts routine acts and is acknowledged; station/facility priority and recovery are missing | G22 |
| Correct callsign/readback errors, similar callsigns, blocked or deceptive communications | 2-4-3, 2-4-6, 2-4-8 through 2-4-15 | Partial: modeled readback elements and explicit identity mismatches are fenced; facility-wide and session evidence are incomplete | G19, G20, G27 |
| Coordinate ramp/nonmovement-area boundaries, pushback, tow, deicing, gate return, or long tarmac delay | 3-1-15 and facility directives | Not modeled; ownership is profile-dependent | G10, G16 |
| Apply local runway-use, split-position, combined-position, low-visibility, and LOA procedure | 1-1-10, 2-4-1, 3-1-3 | No operational profile beyond published role/frequency | G23, G27 |

## Findings

### G1 — reaching a runway boundary does not advance the operation

**Inside Ground for detection; cross-package for the accepted transfer.**

`holdShortReport` is the only path that either sends `ground.handoff` for the
departure runway or asks Tower for an intermediate crossing. `observe` watches
for an incursion and progressive-taxi steps, but it never recognizes “the
aircraft has arrived and stopped at the assigned hold point.” If the pilot does
what they were told without making an extra report, the flight remains on
Ground indefinitely.

The deterministic behavior should distinguish:

- approaching an intermediate runway: issue or preserve the hold, then request
  the crossing at the profiled coordination point;
- stopped at an intermediate runway: request/continue waiting for Tower, once;
- approaching the assigned departure runway: arrange the Tower transfer early
  enough that the frequency change is useful;
- stopped at the departure runway: complete the transfer even without the
  phrase “holding short”; and
- moving across the line without authority: safety alert, not handoff.

Position alone is not proof that the aircraft is holding. The decision needs
hold-line geometry, along-route progress, speed, direction, instruction state,
and evidence freshness. Duplicate world events must not repeat handoffs or
crossing requests.


**Partly closed after a live flight.** An aircraft that had been taxied to
runway 07 sat at the hold line until the pilot called Ground to say so, and was
then sent to Tower. Ground could see it arrive the whole time. Reaching the
runway it was taxied to now hands the aircraft over without being asked, once,
and only when it has stopped — an aeroplane still rolling up to the line has not
finished arriving. A hold short on the way somewhere else is untouched: that is
a crossing to coordinate, and giving the aircraft to Tower there would abandon
it halfway.

What remains of G1 is every other boundary event: leaving a hold short after a
crossing, arriving at a gate, and the runway-vacated report an arrival makes.


**The first attempt at it did not fire, and the reason is worth keeping.** It
measured the aircraft against the one holding position the route had planned
through, within ninety metres. A field of any size has several ways onto one
runway, a pilot stops at whichever the taxi actually reached, and a hold node
is the end of a taxi segment in the airport's own data while an aeroplane stops
with its nose at the line and reports a datum well behind it. Measured that
way, an aircraft parked at the hold short is never seen to arrive.

It now takes the nearest holding position protecting the runway it was sent to,
at a distance wide enough for the difference between a charted node and a
parked aeroplane. What it will not do is drop the requirement that the aircraft
has stopped, because a handoff spoken to a moving aeroplane is one the pilot
answers and then interrupts.

**A field publishing one channel twice is not publishing two.** Ground said
"contact Tower" with no frequency, because it counted the published positions
for a role rather than the distinct frequencies they name. CYOW publishes its
tower more than once and every entry says the same number. Genuinely different
frequencies still get the role and no number: choosing between them is deciding
which controller a pilot talks to, which belongs to the facility.


**The handoff then went out twice.** Two consoles working one station both
produced the outcome for one world change and queued it two hundred
milliseconds apart, and the pilot heard "contact Tower" twice. The station
arbiter deduplicated a transmission still waiting its turn and not one already
said: the first had gone out and been taken off the queue before the second was
offered, so there was nothing left to recognise it by. A station now remembers
what it has said for as long as it would have kept something unsaid.

That is a fault in the arbiter rather than in this handoff, and it was reachable
by anything two consoles both decide. Ground found it because Ground is where
the same world change reliably produces the same answer on both.

**And the frequency was still missing, for a different reason than the last
one.** Counting distinct frequencies rather than positions was right, and CYOW
publishes its tower on genuinely different ones, so the rule correctly declined
to choose. What settles it is the published boundary: whoever owns the sky the
aeroplane is sitting in is the position it is being sent to, which is the same
question the radar controllers already ask and the reason a departure could name
Tower's frequency while Ground could not. With no boundary to ask, several
frequencies still get the role and no number.

### G2 — Ground ignores every other aircraft

**Ground policy plus cross-package shared state.**

`World.Tracks` contains participant, stale-participant, non-participant, and
unknown tracks. No Ground path reads it. The current router can consequently:

- give two participant aircraft the same taxiway in opposite directions;
- clear one across the projected path of another;
- send an aircraft into a blocked intersection or queue;
- omit known traffic when instructing a hold;
- fail to say `follow Airbus A321` for observed, unambiguous traffic; and
- treat an empty picture and a broken/stale picture the same way.

FAA 3-7-1 permits a `follow` instruction for observed movement-area traffic but
prohibits a conditional runway instruction such as crossing “behind” landing or
departing traffic. The planner must keep those concepts separate. `Follow` also
does not confer runway authority; FAA 3-7-2 requires an explicit crossing and
any necessary hold instruction as well.

Non-participant traffic must constrain the participant Ground controls even
though the controller cannot address the non-participant through this session.
Unknown or stale intent should produce a hold/traffic advisory or an explicit
unknown outcome, not a fabricated route prediction.

**Partly closed in #612.** A target on the planned route that this console
cannot name, or cannot place any more, now holds the aircraft with "hold
position" and a traffic advisory. An identified target seen a moment ago does
not, deliberately: taxiing behind one is a queue, and 3-7-1's answer to it is a
follow instruction rather than a hold. `Follow`, give-way, and sequencing an
identified aircraft remain open, and they need the observed traffic to become
addressable evidence rather than an obstacle.

**The follow is built now, and with it the answer to traffic coming the other
way.** There are three answers where there were two, and the missing one was
the ordinary case: an aircraft taxiing the same way as the one being routed is
a queue, and a queue is what an airport is most of the time.

- A target this position cannot name, cannot place any more, or that is not an
  aeroplane holds the aircraft. Unchanged.
- An identified aircraft **coming the other way** down the same pavement holds
  it too. That is the first line of the list above — two participants given one
  taxiway in opposite directions — and it produced nothing at all until now.
- An identified aircraft **going the same way** is a leader, and the taxi is
  issued behind it with a follow. It is described by type where there is one
  and by callsign otherwise: the type is what a pilot can actually see, and a
  callsign is painted nowhere the aircraft behind can read it.
- One this console can name neither way holds instead. A pilot told to follow
  something unnameable has nothing to look for, and the hold it would have
  replaced is the safe answer.

Direction is asked only of a target that is moving, because `GroundTrackDeg` is
meaningless otherwise and a stopped aeroplane ahead is one to taxi up behind
whatever its last report carried. The boundary is a right angle and deliberately
generous: a taxiway is not straight, a reported track wanders, and the question
is "is this coming at me" rather than "what is its heading".

A follow confers no runway authority. 3-7-2 wants the hold short said anyway and
it is, in the same instruction — and the shared readback corpus carries both
halves of that: a pilot who reads back the route and the hold short but not the
follow has read the instruction back, and one who reads back the follow and
drops the hold short has not.

One comment was wrong and is corrected with it. `holdForTrafficWords` said a
follow would be movement authority contingent on somebody else's movement and
therefore forbidden. What 3-7-2 forbids is conditional *runway* authority —
"cross behind the landing 737" — and a FOLLOW on the movement area is what
3-7-1 is for. Nothing here issues any runway authority at all; since the
crossing became Tower's, Ground's routes stop at a hold line.

**Still open:** give-way, sequencing more than one aircraft, clearing one
across the projected path of another, and the crossing point (G3).

### G3 — runway-crossing coordination is missing the point and completion

**Ground and Tower contract; outside Ground in part.**

FAA 3-1-3 requires the Ground–Local coordination to include the crossing
point/intersection, and requires Ground to advise Local when the operation is
complete. The current coordination payload contains only runway and callsign;
the spoken crossing instruction also omits the point.

Tower currently observes the flight and releases its runway hold when the
aircraft is far enough from the runway centerline. That may be a valid automated
visual aid only when an explicit facility profile defines it as the completion
mechanism. It is not the same contract as Ground reporting completion, and it
does not identify the crossing point or distinguish a crossing from taxi along
the runway.

The crossing transaction needs a request ID, flight/session ID, runway,
pavement, crossing point, operation type, expiry, Ground instruction ID, and a
single completion/withdrawal result. A late approval or completion must not
apply to a newer request at another point.


**Identity and withdrawal closed; the point and the operation type are not.**
A crossing was matched by runway name, and a runway name is not an identity: an
aircraft that asked about 14, was refused, and asked again could not tell the
two answers apart, and an approval arriving after the request had been replaced
read as an answer to the request in force. The asking now carries an identity
and Tower echoes it back, so an answer is matched to the question. An answer
carrying no identity still falls back to the pavement, because a Tower too old
to send one is trying to help and refusing to hear it would be worse.

A crossing the aircraft never heard is now withdrawn to Tower as well as inside
Ground. Tower was holding the runway for a crossing that was not going to
happen, and nothing said so, so the pavement stayed held until the two-minute
crossing hold expired — a runway nothing else could be cleared onto, for an
aeroplane still sitting at the line. The withdrawal is resolved through the
field, because it names the end Ground spoke and the hold is on the whole
runway: 07 and 25 are one piece of concrete.

What remains of G3 is the crossing point and the operation type. A crossing
still says which runway and not where on it, so Tower cannot tell a crossing at
the approach end from one at the midpoint, and cannot tell a crossing from a
back-taxi. Both are what G4 is about, and both need the diagram to say where a
hold line sits along a runway rather than only which runway it protects.

### G4 — crossing, back-taxi, and taxi-on-runway are conflated

**Cross-package runway authority and facility-profile decision.**

The route search first avoids `OnRunway` edges and then allows them if no other
path exists. The resulting taxi instruction can name that route even though
ordinary Ground crossing coordination authorizes only a crossing. FAA 3-1-3
normally puts taxi/proceed-on-or-along-active-runway authority on Local's
frequency unless a facility directive says Ground may issue it after
coordination.

The plan must represent at least three different operations:

- perpendicular or nearly perpendicular crossing at a named point;
- back-taxi/taxi along a runway to a threshold or exit; and
- an inactive or closed runway used as a movement route, still with the
  required authority and local profile.

Each operation needs its own authority, phraseology, completion test, and
handoff rule. Multiple crossings remain sequential unless the explicit
closely-spaced-runway facility procedure allows a combined clearance.

**Rarer, and said as a runway; the authority is still a crossing's (#1220).**
Out of Ottawa on 29 November POE2267 was sent to Cargo Gate 40 "via Echo,
14/32, Charlie, Bravo, hold short of runway three two": 1,166 metres along
14/32, named by its whole pavement as if it were a taxiway. Two things are
closed:

- Runway pavement is the last thing the route search tries, after a taxiway
  route that starts behind the aircraft (#1219), so the field's taxiways are
  used wherever they reach.
- A leg along a runway is said as that runway, named by the end the aircraft
  taxis toward: "via Echo, runway three two, Charlie, Bravo". A hold line on a
  runway the route has already taxied along is the way off it and is never a
  hold short. The route readback reads "runway three two" as the leg.

The hold short at the line before the runway stays, and that is what still
gives Tower the runway: Ground hands the aircraft over there as it does for a
crossing. What is open is the rest of this finding. The offer still says
"crossing", Tower still says "cross runway three two" to an aircraft about to
taxi the length of it, and its completion test is a crossing's.

### G5 — intersection departures are invisible to Tower and the pilot

**Ground plus shared airport data/coordination.**

Ground chooses among runway hold nodes, currently favoring the hold nearest the
named threshold. It does not record whether the chosen point is an intersection
departure, tell Tower that fact, or provide remaining runway length on request
and to military aircraft as FAA 3-7-1 requires.

The controller needs an authoritative intersection identifier and measured
remaining length. It must not derive a performance number from a rough graph or
call a temporarily shortened runway “full length.” Zero or several matching
intersections require clarification.

### G6 — the graph describes connectivity, not operational usability

**Mostly outside Ground facts; deterministic Ground policy once supplied.**

`contract.Surface` has nodes, edges, one-way flags, runway edges, and runway
width. It cannot express taxiway closures, construction, hotspots, movement
area ownership, temporary direction restrictions, wing-span/weight limits,
surface condition, unavailable pavement, deicing routes, tug-only areas,
low-visibility routes, or protected areas.

Ground therefore cannot know whether a topologically connected route is open or
appropriate for this aircraft now. The LLM must never fill that hole. Missing,
stale, contradictory, or unsupported operational data needs a deterministic
standby, clarification, alternative, or unable outcome.

### G7 — route choice and place resolution can silently choose the wrong answer

**Inside Ground, after richer facts exist.**

Routing minimizes number of graph segments, not distance, turns, published taxi
routes, complexity, runway exposure, traffic, or aircraft suitability. Edges
are visited in source order. Duplicate named gates/ramps and multiple reachable
runway holds are tried in array order, so an ambiguous destination can become a
confident instruction to the wrong place.

The resolver needs zero/one/many semantics. A single valid candidate may be
used; several materially different candidates require clarification or an
explicit deterministic preference from the facility profile. Route scoring
should remain deterministic and explainable, with safety constraints applied
before convenience.

### G8 — per-flight state cannot prevent conflicting surface authorities

**Outside Ground: shared surface-authority service.**

The only shared authority today is runway pavement. Taxi instructions live in
each flight's private Ground state. Two simultaneous decisions cannot see each
other's newly issued routes, and a world track does not show an instruction
that has been issued but not yet acted on.

A realistic multi-participant controller needs a shared, fenced record of
committed route segments or conflict zones, queues, holds, follow relationships,
and release conditions. It must support atomic conflict checks, expiry,
withdrawal on failed delivery, and session-safe ownership. This need not claim
that ATC guarantees every wingtip separation; it prevents the simulator itself
from issuing incompatible movement authorities.

**Partly closed in #612.** `contract.SurfaceZones` is the shared authority and
a directed conflict zone is its unit: one `Place` per contended piece of
pavement, one `Movement` per direction over it, and compatibility is the two
being equal. A route is taken whole or not at all before the instruction is
spoken, released as surveillance shows the aircraft past it, and withdrawn on
failed delivery, replacement and an ended flight session. The expiry every zone
carries is crash recovery and nothing else.

What remains is amendment of a route already under way — a new instruction
replaces the old authority wholesale rather than editing it — and follow
relationships, which wait on G2.

### G9 — Ground cannot amend or recover a taxi operation

**Inside Ground, with route/traffic facts.**

There is no explicit pilot or controller path for `hold position`, `give way`,
`taxi without delay`, new route, stop, cancel taxi, return to gate, wrong turn,
blocked taxiway, unable, lost/disoriented, or resume after the conflict clears.
Pilot-requested progressive taxi exists, but controller-initiated progressive
taxi for traffic, construction, field conditions, or reduced visibility does
not.

A new instruction must replace the old authority atomically. A route amendment
cannot leave the old segments reserved, silently retain an obsolete hold, or
accept a readback for the superseded route.

The wrong turn has a design of its own, G92.

### G10 — movement-area Ground, ramp, and service authority are conflated

**Facility-profile and product-scope decision before Ground work.**

The judge classifies pushback as `taxi_request`, and destinations include gate,
ramp, apron, parking, terminal, and FBO. The policy then treats them as ordinary
Ground movement over one graph. At real airports, pushback, engine start,
nonmovement-area taxi, ramp control, tow, deicing, gate assignment, and
marshalling may belong to the operator, ramp control, or a locally combined
position.

The first FAA profile should define the movement-area boundary and safe
redirect/handoff at it. If ramp and services are out of scope, Ground must say
who to contact or that it is unable; it must not issue ATC-sounding authority it
does not own.


**Partly closed after a live flight.** A pilot at a gate asked for pushback and
was told to taxi across the airport to a runway. The prompt was the cause and
it was explicit: `taxi_request` was described as "the pilot asks to taxi, push
back, or be moved on the surface", so the model classified a pushback exactly
as instructed and Ground routed it. A pushback is now its own request, refused
with the reason and with the next thing Ground can actually do.

The profile's other branch — redirect to the published position that owns the
ramp — is not implemented and cannot be. `contract.Stations` publishes the
seven control roles and a ramp is not one of them, so there is no nonmovement
position to name and naming one would invent it. Whether a facility should be
able to publish one is a cross-package question and is not Ground's to answer.

**Pushback approved by Ground (#1068, 26 November).** Once the console flew
its own departures out of gates, nobody decided who pushed when: two aircraft
at neighbouring stands could push into each other, or into an aircraft taxiing
past behind them, and an AI aircraft given a route that began behind it turned
round on the spot to taxi it. With no ramp position to hand to, Ground now
works the push the way a combined ground and apron position does (ICAO Doc 4444
12.3.4.6, "push back approved", with the direction to face): "push back
approved, tail south". The push is planned from the diagram — back along the
lead-in to the first junction, nose turned toward the route to the runway in
use — and carried as a `pushback` uplink element. It is approved only where
nothing is on that pavement and nothing is moving near the junction, and its
pavement is reserved in the shared surface authority like a taxi's, so a push
and a taxi through the same junction, or two pushes onto it, never both go. A
held push is told "hold position, traffic, expect pushback" and approved
unasked when the pavement clears. The taxi that follows starts where the push
ended and gives back the push's pavement. A stand the aircraft faces out of
gets "no pushback required". FAA 3-7-2 still puts pushback in the nonmovement
area; a facility that publishes a ramp position one day is where this goes.

### G11 — runway-incursion monitoring is only a coarse ownship heuristic

**Ground plus surveillance/geometry dependencies.**

The monitor checks only the controlled flight, only while it is on Ground's
frequency, only when a taxi instruction with a hold is in force, and measures
distance to runway centerline using fixed 60/120 metre thresholds. It does not
use the actual hold line or protected surface, see another aircraft/vehicle
entering the runway, consume a surface-safety alert, or coordinate the observed
hazard to Tower.

It can miss a conflict, alert late, or alert an aircraft legitimately near a
runway whose local geometry differs. The hardening scenarios need approaching,
stopped, nose-over-line, crossing-authorized, wrong runway, parallel taxiway,
stale position, oscillating position, other-traffic incursion, and off-frequency
ownership cases.

### G12 — surveillance has targets but no evidence quality

**Outside Ground contract.**

Tracks have class, identity, type, position, altitude, and on-ground state, but
no observation time, velocity/heading, source, covariance/accuracy, identity
confidence, or false/unknown-target lifecycle. `World.ObservedAt` timestamps the
snapshot, not each track. A failed feed and a truly empty movement area are
indistinguishable.

FAA 3-6-2 requires target identification by correlation with a position report,
visual observation, or another identified display; FAA 3-6-3 permits using
surface detection for spatial relationship and compliance. The simulation
needs the same epistemic boundary. A stale participant is still visible but
must not be projected as confidently moving; an unidentified runway target must
block a crossing or departure rather than be ignored.

**Mostly closed in #611, consumed in #612.** A track carries its own
observation time, motion, source, position accuracy, actor type and
identification, and the picture carries its own health, so a facility with no
picture, one this console could not read, and one assembled while a reporter's
feed was down are three distinguishable failures rather than an empty surface.
Every evidence field's zero value is the one that refuses to act. None of it
was new data: the shipped plugin already reported all of it and the console
dropped it.

What remains is a controller that varies its decisions on picture health. Ground
reads identity and age; an impaired picture neither stops a taxi nor is said to
a pilot, and deciding what it should do is a question about what a controller
without surface radar is allowed to assert.

### G13 — vehicles, equipment, and personnel do not exist

**Outside Ground entity and input model.**

FAA 3-7-1/2 applies Ground movement instructions to aircraft, vehicles,
equipment, and personnel, with runway crossings controlled separately. The
current activation contract is flight-shaped and `Track` is aircraft-shaped.
There is no vehicle/operator radio turn, work-area operation, runway inspection,
tow, snowplow, maintenance convoy, pedestrian, or emergency-vehicle scenario.

Decide whether these actors are in product scope. If yes, use an entity-neutral
surface actor/authority contract and test mixed aircraft/vehicle traffic. If
not, non-participant vehicle tracks still have to constrain participant
aircraft, and the limitation must be explicit.

### G14 — reduced-visibility operations are not modeled

**Facility facts and Ground policy.**

Visibility does not affect route availability, spacing, controller-initiated
progressive taxi, position verification, hold timing, or transfer. There is no
low-visibility procedure state or ability to say that a route/area cannot be
seen from the tower.

The test plan needs thresholds and procedures from the chosen mock facility,
not universal constants invented from the order. It must include a degraded or
failed surface display, pilot position reports, unseen route segments, and
restoration without prematurely releasing old holds.

### G15 — protected approach and departure areas are absent

**Outside Ground surface/weather/arrival facts, then Ground policy.**

The only hold-node type is `runway_hold`. There is no approach/departure hold
area, ILS localizer/glideslope critical area, POFZ, or final-approach OCS.
Weather thresholds, arriving-aircraft position, coupled/autoland requests, and
protected-area occupancy are also absent.

FAA 3-7-2, 3-7-5, and 3-7-6 make these operational holds, not alternate wording
for a runway hold. The model needs separate geometry and authority so clearing a
runway crossing cannot accidentally clear an ILS or approach-area hold.

### G16 — current airport conditions never constrain the route

**Outside Ground condition source; Ground owns the response.**

The controller has no facts for closed/unsafe pavement, construction, rough
movement areas, contamination, braking action, snowbanks, parked aircraft,
lighting outages, disabled aircraft, volcanic ash, or a temporarily shortened
runway. FAA 3-3-3 requires timely useful information; Ground today can neither
route around the condition nor advise it.

Condition provenance and time matter. Pilot reports, authorized airport
reports, NOTAMs, and visual observations do not all authorize the same claim.
Mock events must cover receipt, confirmation, amendment, expiry, conflict, and
reopening. A long-tarmac-delay return-to-gate request under 3-1-15 belongs here
as a priority reroute/coordination scenario, not as a normal shortest path.

### G17 — aircraft category and ground-effect hazards do not affect movement

**Ground policy plus aircraft/performance and geometry facts.**

Although tracks may name an aircraft type, the route planner does not use the
controlled aircraft's type or dimensions. It cannot protect a small aircraft or
helicopter from jet blast, prop wash, rotor wash, or abnormal power from a heavy
aircraft, and it cannot distinguish wheeled taxi, hover taxi, or air taxi.

FAA 3-7-3 and 3-11-1 require those distinctions. Scenarios should include a
light aircraft behind an A321/heavy, a helicopter near personnel or loose
debris, a request to hover/air taxi, a route requiring excessive power, and a
single-pilot helicopter for whom a frequency change during hover/air taxi is
unsafe.

### G18 — compound and follow-up conversation paths remain incomplete

**Inside Ground.**

A pilot can report position, request taxi, report ATIS, ask a question, state an
inability, and declare an urgent condition in one transmission. The original
judge returned one intent, discarded everything else, and had no pending
request. Most of that boundary is now explicit, but a request for an alternative
route and most wrong-role calls still need the M-G4 route and movement-area
boundary rather than an invented answer.

The language result should be a bounded list of grounded acts. Deterministic
priority must put safety/emergency first, then readback/correction, then
movement requests and informational acts. Incomplete requests need explicit
turn memory with expiry and replacement rules.

**M-G1 progress:** the result is bounded to three acts, ordered by Ground's
deterministic priority, and every deferred act and pilot-supplied slot is
journaled and retained inertly. Distress and urgency cannot be buried behind a
routine request. A contact position or incomplete taxi request is retained for
five minutes; the newest explicit position or destination replaces the older
one, expiry prevents reuse, and issuing taxi clears the exchange. Bare details
work only after Ground has asked. Questions are answered only from exact issued
instructions, acknowledgments are silent and never satisfy a readback, and an
inability is recorded without amending authority while Ground asks for
intentions. Exact readbacks and timer fencing are complete for the currently
modeled taxi and crossing instructions. Alternative-route negotiation and
wrong-role redirects remain tied to M-G4's facility boundary and route facts.


**A live flight found the readback outliving its own answer.** An aircraft
stopped at the hold line Ground sent it to was asked to read the instruction
back, twice, while it sat there reporting exactly that. A pilot at the hold
short has received the instruction and complied with it, which is better
evidence than repeating it, so the report now retires the reminder. It is
recorded as heard rather than read back: Ground knows the words arrived and
does not claim the pilot repeated them.

### G19 — the readback contract can accept the wrong instruction

**Inside Ground.**

Every instruction and clearance category was marked readback-required, but the
original validator checked only the hold-short runway. It ignored a wrong taxi
route, runway assignment, destination, crossing point, and callsign. More
seriously, a crossing readback with no runway slot was accepted as correct. FAA
2-4-3 requires all read-back items to be correct, all instructions to be
acknowledged, hold short to be read back, and the aircraft identification to
appear in the acknowledgment.

The required-element set must be built from the actual instruction. It must
distinguish acknowledgment from readback, correct every item the pilot does
read back incorrectly, require the hold and crossing elements, validate
identity, tolerate plausible STT uncertainty without granting authority, and
fence reminders/corrections to the exact instruction ID.

**M-G1 progress:** Ground now derives the required set from what it actually
issued. A departure taxi readback requires the assigned runway, every hold-short
requires the protected runway, a crossing readback requires that exact runway,
and both require the flight callsign. A route or non-runway destination may be
omitted, but if spoken it must match. Reciprocal runway names are accepted for
one physical hold line but never as crossing authority. Taxi and crossing
readbacks have separate confirmation state, correction transaction, and bounded
timer. The remaining G19 boundary is a crossing point once M-G3 represents one,
plus explicit flight-session and facility-wide similar-callsign evidence.

### G20 — spoken identity and radio evidence are not grounded

**Inside Ground in part; transcript/session correlation outside.**

The original judge did not extract or evidence the spoken callsign. It now
extracts a claimed identity and deterministically compares formatting, spoken
digits, and ICAO phonetics with the flight fact. An explicit mismatch, including
a merely similar callsign, fences taxi, crossing, progressive, readback, and
hold-report effects; omission is not treated as disagreement. Emergency calls
remain answerable whoever is calling. Facility-wide similar-callsign warnings
and explicit flight-session correlation remain outside Ground.

Radio checks no longer invent “readability five.” Ground makes only the binary
readable/unreadable statement supported by transcript confidence, and routine
authority-bearing acts require usable capture.

The acceptance boundary needs spoken-address evidence, omission/mismatch rules,
similar-callsign handling, cross-readback protection, and a defensible radio
check based on exposed audio facts or narrower phraseology.


**A live flight found the omission rule inverted for readbacks.** FAA 4-2-3
wants a callsign in a readback, and `identityReadbackIssue` enforced it by
asking whether the model had filled in a callsign slot. A pilot read back
"taxi to runway 07 via Bravo, Charlie, hold short of runway 32, AC21" and the
model returned the destination, the route and the hold short with no callsign
slot, so Ground asked an aircraft that had just named itself to verify its
callsign — and went on asking until the pilot gave up on the readback entirely.

An extracted slot is the model's summary of a transmission. A missing slot
means the model did not write something down, which is not evidence the pilot
did not say it. The check now reads the transcript, comparing reduced forms so
the transcriber's spelling does not matter. The rule itself is unchanged: a
readback with no callsign anywhere in it is still queried.


**The same mistake was in six controllers, and is now fixed in all of them.**
Flying found it three times — Ground refusing a readback whose callsign the
model omitted, Delivery asking for a squawk the pilot had just said, Tower
reissuing a takeoff clearance at a pilot who read it back three times — before
it was recognised as one bug rather than three.

Every role validated its readback by asking whether the *model* had filled a
slot. A slot is the model's summary of a transmission; its absence means the
model did not write something down, which is not evidence the pilot did not say
it. Each role now falls back to its own transcript when the slot is empty:
Ground and Delivery for the callsign, Delivery for the squawk, Tower and
Approach for the runway, Departure, Center and Oceanic for the level.

The fallback only ever confirms the value that was actually issued, so it
narrows false rejections without widening acceptance: a readback of the wrong
runway, level or code is refused exactly as before, and a readback that says
nothing at all is still nothing. Each role carries its own copy, because a
controller never imports another.

### G21 — real-model acceptance was absent

**Inside Ground test architecture.**

The original deterministic tests all stubbed language judgement. The tagged
Ground suite now calls the configured real model through the production prompt,
strict parser, confidence gate, and deterministic policy, while the ordinary
gate remains hermetic.

Every pilot-initiated use case needs at least one acceptance scenario that
calls the configured real model through the production prompt, parser, and
confidence gate. Airport layouts, traffic, weather, conditions, timers,
coordination, delivery outcomes, and clocks stay mocked. Exact authority and
state remain deterministic assertions; the LLM never chooses a route, traffic
sequence, runway, frequency, or clearance. Corpus v6 adds correct, wrong and
missing taxi/crossing readbacks and withholds the expected callsign, route,
runway, clearance text and transaction IDs from the model. Its recorded
two-pass run made 120 model calls with zero misheard outcomes.


**The corpus is not yet a stable gate, and the provider is why.** Running it
while fixing the live-flight findings, three or four cases fail per run and
which ones changes between runs — including between the two passes of one run,
which the harness reports as "temperature-zero seeded judgement changed between
acceptance passes". The same three cases sampled six times each scored 17 pass
and 1 fail on the current prompt and 17 and 1 on the prompt before it, so the
rate is the provider's rather than any wording's.

This matters for how the corpus is read. A single failing run is not evidence
of a regression and a single passing run is not evidence of its absence; a
prompt change has to be sampled against the prompt it replaces, on the same
cases, before either can be claimed. That is how the compound-emergency
regression below was caught and how the three cases above were cleared.

### G22 — emergency, abnormal, and priority speech falls into `unknown`

**Ground plus facility/runtime priority.**

Mayday, Pan-Pan, fire/smoke, collision, evacuation, medical urgency, and minimum
fuel now have distress/urgency language and state paths. Ground acknowledges the
condition, asks pilot intentions per FAA 10-2-1, suppresses routine readback and
crossing reminders, and never invents a stop or taxi maneuver for an aircraft
that may be unable to comply. Known equipment abnormalities are still not
observed or relayed, and facility-wide priority categories such as MEDEVAC and
emergency vehicles remain missing.

FAA 2-1-2 puts separation and safety alerts first, and 2-1-4 defines operational
priority. The plan needs a preemptive abnormal/emergency overlay shared across
all lifecycle states, deterministic priority over routine taxi, coordination to
affected positions, and safe resumption or termination. Facility-specific VIP,
military, SAR, flight-check, and security categories can be later profile data,
but must not be silently treated as ordinary first-come traffic when enabled.

### G23 — the Ground–Tower handoff has no acceptance contract

**Outside Ground coordination/station routing in part.**

Ground marks `HandedToTower` and sends the pilot immediately after emitting a
coordination event. Tower records an expected runway, but there is no accept,
reject, or ready response and no proof that the receiving split Tower position
was selected. When several Tower stations are published, Ground says only
`contact Tower`.

FAA permits omitting a known local-control frequency, so absence of a number is
not by itself a phraseology defect. The missing behavior is deterministic
position resolution and transfer state: requested, accepted, pilot instructed,
delivery confirmed, pilot checked in, completed, rejected/expired, or recovered.
An unaccepted or undelivered transfer must leave one controller clearly
responsible and must not discard the taxi/hold state.


**Closed for the offer, open for the check-in.** Ground told the pilot to change
frequency and found out afterwards whether anybody had agreed to work them. It
now offers the aircraft to Tower, says nothing, and speaks only when Tower has
taken it — which is the order FAA JO 7110.65 2-1-14 puts them in. Tower answers,
accepting with the runway it is taking or refusing when it cannot resolve one.

A refusal leaves the aeroplane at the hold short and tells the pilot nothing,
because they were never told they were going anywhere. That case could not be
expressed at all before: the aircraft had already gone.

The wait is bounded at five seconds. A facility hosting no Tower would otherwise
park every departure at the line with nothing said, so running out sends the
aircraft — a degradation to the old behaviour rather than to silence. That
bound is the one thing here that is a simulator's compromise rather than a
procedure, and it is deliberate.

What remains of G23 is the other half of a real transfer: the receiving
controller's own check-in completing it, so that an aircraft that never calls
Tower is still somebody's. v1's `TowerContactHandoff` kept the transfer pending
until that call, and this does not.

### G24 — failed delivery does not compensate every stateful effect

**Ground and Tower transaction contract.**

The original taxi instruction and crossing transmission have delivery handlers.
Other stateful transmissions do not all have equivalent compensation. A failed
Tower-contact instruction can leave Ground marked handed off and Tower expecting
the aircraft. A crossing that Tower approved but the pilot never heard is
withdrawn locally, but there is no immediate explicit release/withdrawal back to
Tower; pavement remains held until Tower observation or expiry.

Every stateful transmission—issue, amendment, stop, correction, crossing,
handoff, emergency instruction—needs a defined failed-delivery effect. Replays
and out-of-order delivery results must be idempotent and fenced to the exact
transmission and flight session.

### G25 — timers and coordination are not fenced to the current transaction

**Inside Ground and coordination contracts.**

`handleTimer` originally switched on timer kind and current state, not the timer
ID that opened the wait. A stale readback timer could remind for a newer
instruction, and a stale crossing timer could resend the current request.
Coordination matching is mostly runway-name based, so a late answer for an
earlier request at the same runway can still act on a later one.

All time-dependent events need transaction IDs, expected state/version or
generation, and flight-session identity. Tests must deliver each timer and
coordination event early, late, duplicated, reordered, after amendment, after
handoff, and after session replacement.

**M-G1 progress:** taxi readback, crossing readback, and crossing-wait timers
now carry the exact transmission or request identity. Replacements and
corrections cancel the superseded timer, and a late callback is silent without
mutating or reminding for current authority. Coordination payloads still need
the request identity, and all transactions still need the G26 flight-session
identity; those cross-contract parts remain open.

### G26 — Ground state can outlive the flight it describes

**Cross-package session identity plus Ground reset policy.**

Private state is keyed by flight/plugin identity and includes the taxi route,
crossing, progressive mode, alert, and handed-off flag. `WorldSessionEnded`
exists, but Ground does not clear or fence this state on it. A later flight from
the same installation can inherit yesterday's instruction, timers, crossing,
or handoff.

The solution needs explicit resumable flight-session identity, an end/replace
event, and retention rules that distinguish a brief reconnect from a new
journey. Callsign change alone is useful evidence, not a globally sufficient
session key.

### G27 — one per-flight decision is not a radio position

**Outside Ground runtime/station architecture.**

Several participant aircraft can call or require safety action at once. The
current role produces per-flight outcomes without a station-level transmission
arbiter, shared duty-priority queue, combined/split-position state, or model of
blocked/stepped-on calls. Two individually correct replies can overlap, and an
ordinary taxi response can race ahead of a safety alert for another flight.

The station needs deterministic arbitration across flights, emergency/safety
priority, frequency occupancy, similar-callsign context, and HA-safe ownership.
Off-frequency participants and non-participants remain in the world picture;
frequency gates addressability only, never visibility.

**Where it lives is still open, and it is not Ground's to choose.** The M-G2
decision says the station is the serialization point; it does not say which
boundary implements it, and the two candidates cost very different things.
Neither is in `internal/atc/ground`, so both stop and ask.

What is already true, and narrows the problem: one controller worker's
`processAll` is a sequential loop, so a single console already decides one
input at a time per role. The exposure is two consoles hosting one station —
different consumers of one group get different messages — and priority, since
a worker takes inputs in arrival order and a safety alert queued behind an
ordinary taxi answer waits for it.

*Option A — arbitrate at the decision.* A fenced per-station lease held across
the state commit and the outcome publish inside the controller runtime. It
serializes authority-bearing policy itself, which is the strongest reading of
the decision. The cost is that it is `internal/atc/runtime`, so the blast
radius is seven roles on one role's evidence; and holding the lease across the
model call is forbidden, while *not* holding it across the model call means
splitting judgement from commit inside `Runner.Execute` — a change to the
controller interface every role implements.

*Option B — arbitrate at the radio.* A per-station lease in
`internal/transmission`, draining one station's committed transmissions one at
a time in duty order rather than arrival order, with safety alerts and
emergencies ahead of ordinary work. The cost is that it does not serialize
policy: two consoles still decide two flights at one station concurrently.

The argument that Option B is enough is that every cross-flight decision those
two consoles could collide on already has its own fenced authority — the
runway, the beacon pool, and now surface conflict zones — and each of those is
a question about every other aircraft answered outside private state on
purpose. What is left over, once those are fenced, is the frequency itself:
two individually correct replies overlapping, and a safety alert transmitted
behind a taxi instruction. Those are radio facts, and Option B is where radio
facts live.

The argument against is that "authority-bearing policy commits serially" is
what the accepted decision says, and Option B delivers the transmission half
of it while leaving the policy half to the resource ports. If a future shared
decision has no fenced resource behind it, Option B will not cover it.

**Option B was chosen and is implemented.** `transmission.Airtime` is one
station's frequency: a fenced lease over it, and a queue ordered by duty first
and by when the turn behind it happened second, so within one duty the position
answers pilots in the order they called. Nothing is said over a
console that already holds the station, a safety alert decided after two taxi
instructions were already waiting is still said first, and a console that dies
mid-drain leaves the queue behind for another to finish — which is why the
outcome stream can be acknowledged the moment a transmission is in line.

It deliberately does not model airtime. Nothing here says how long a
transmission takes; it orders them and lets one finish before the next begins,
which is what this console can honestly claim.

What is still missing from G27 and G22: frequency occupancy as a fact a
controller can read, blocked and stepped-on calls, similar-callsign context
across flights, and the policy half — two consoles still decide two flights at
one station concurrently, and what keeps those decisions compatible is the
fenced authority behind each shared thing rather than the station itself. The
runtime-side commit lease stays available as a later round if a shared decision
appears with no fenced resource behind it.

### G28 — the readback clock is started from the wrong instant

**Inside Ground.**

Found by flying, at CYOW. Ground issued a taxi instruction and asked for a
readback of it twice before the pilot had finished hearing it once.

The window was opened at `Input.Since()`, which is when the controller began
deciding. Between that instant and the pilot hearing anything sit the language
model, the outcome commit, the station queue, the trip to the aircraft, and the
time it takes to read a sentence out loud. On the flight that found this the
model alone took 13.3 seconds of a 20-second window, and the first reminder
went out 7 seconds after the instruction was produced — inside the time the
instruction itself takes to speak.

Two things were wrong and both are the same mistake: treating a console's
instants as a pilot's. The window now starts when the aircraft is known to have
the transmission — the delivery result already reaches Ground and was being
recorded and otherwise ignored — and it allows for how long the words take to
say before the pilot's own time begins.

What remains open is that a delivery result says the frame reached the
aircraft, not that the pilot heard it. Nothing in the shipped protocol reports
when speech finished playing, so the allowance is an estimate from the text
rather than a fact from the cockpit. An additive protocol revision could
replace it with the real thing.

### G29 — a slot that is not a place is treated as one

**Inside Ground.**

Found by flying. A pilot said "Ottawa ground AC21 ready for taxi" — a complete
and ordinary departure request — and was asked to say their destination. The
model had returned `destination: "ready for taxi"`, the words of the request
itself, and Ground only consulted the runway in use when the destination slot
was *empty*. A slot filled with prose therefore suppressed the very fallback
that exists for a pilot who named nowhere.

Ground now falls back whenever the words do not name a place at all, which is
not the same as the slot being empty. A place is a parking word or a number,
because runways, gates and stands are all numbered; words with neither are not
a destination. The rule is deliberately asymmetric: a pilot who named somewhere
this field does not have is still asked, because sending an aircraft that asked
for a gate to a runway instead would be worse than any question.

The residue is an unnumbered place this field does not have, said in words the
parking list does not know — "the south hangar" at a field with no hangar node.
That still falls through to the runway in use. Closing it needs the destination
vocabulary to be a fact about the field rather than a word list in this package.

### G30 — a runway a field does not have resolves to a stand that shares its number

**Inside Ground. Not fixed; found while testing G29.**

`judgement.slot` normalises a destination that looks like a runway, which drops
the word "runway": "runway 12" becomes "12". `diagram.destination` then tries
the runways, fails, and falls through to parking, where "12" matches the stand
named "Gate 12".

So a pilot asking to taxi to a runway this field does not have is taxied to a
gate instead, with no indication that the console understood something
different from what they said. It is reachable whenever a field has a stand
whose number matches a runway designator the field lacks, which is common.

An impossible runway is already safe: the slot normaliser drops a number above
36, so "runway 99" becomes nothing said rather than a wrong place. The gap is
the possible-but-absent runway.

The fix is not a one-line change and should not be rushed into a round about
something else: the word is dropped in the judge, and the place resolver cannot
tell a runway request from a stand number by the time it sees one. Either the
slot keeps enough of the pilot's words to say which kind of place was meant, or
the resolver is told. Both touch the readback comparisons that share these
helpers.

### G31 — one malformed character loses a whole transmission

**Model output; Ground's response is correct and the exposure is real.**

Found by flying. A pilot reported "Holding short of runway 32 ready to cross
runway AC21" and Ground said "say again". The model had classified it correctly
— `hold_short_report` with a `crossing_request` behind it — and then emitted
`"slots":{"runway":"AC21"]}`, closing an object with a bracket. The document
does not parse, so the judgement is discarded, and a hold-short report at a
runway boundary is lost.

Discarding it is right: invalid model output must become a safe outcome and
never an inferred clearance. What is worth recording is that the malformation
was inside the secondary `also` entry while the primary intent was complete and
well formed, so the strictness costs more than it protects here. A parser that
kept a valid primary judgement and dropped an unparseable secondary would move
in the safe direction — Ground would work one act instead of two — but it is a
change to how this role reads the model at all, and it needs its own round and
its own corpus evidence rather than being folded into a live-flight fix.

### G32 — a route leg the field never named makes every readback wrong

**Inside Ground. Fixed in this round.**

Found by flying, at CYOW. Ground said "AC21, taxi to runway one four via Alpha,
Lima, hold short of runway one four." The pilot read it back correctly six
times, in every form — spelled, abbreviated, phonetic, digits, with and without
the callsign — and was answered "negative" and the same instruction every time,
then the reminder, indefinitely. The committed state says why:

    "route":["","A","L"],
    "path":["s24","n185","n184",...]

The walk begins at stand `s24`, and the apt.dat segment joining that stand to
the taxiway system carries no taxiway ident. `legs` recorded it as a leg named
"", so the stored route had three entries. `spokenRoute` drops a blank when it
speaks, so the instruction named two taxiways. `sameRoute` compares lengths
first, so two can never equal three: the pilot was being failed on a leg they
were never given and could not have said. The rejection is in the journal with
`"expected":" A L"` — the leading space is the leg that does not exist.

Nothing else is wrong. The model's judgement was correct on every attempt, the
destination and hold short matched, and the identity check passed. This is one
comparison against a route that was never spoken.

The fix is in `legs`: a segment the field did not name is not a leg. The stored
route is now exactly the taxiways Ground said, so the instruction, the readback
comparison, "say the route again" and the reminder all work from one list.
`FAA-COMPLEX`'s North Ramp link is now unnamed for the same reason a real one
is, and the regression flies the live shape — taxi off that ramp, read back the
two taxiways spoken, and be told the readback is correct.

Why it never appeared before: every edge in the acceptance diagram was named,
so no test could produce a blank leg. The condition is common in real data and
affects any flight that starts on a stand, which is most departures.

### G33 — progressive taxi on an unnamed segment says nothing

**Inside Ground. Not fixed; found while fixing G32.**

The same unnamed apt.dat segments reach `nextStep`, which asks
`taxiwayBetween` for the name of the segment the aircraft is on and hands it
straight to `progressiveWords`. On the ramp link that produced G32 that is the
empty string, so a pilot who asked for progressive taxi is told "AC21, continue
on ." — and on the last leg, "AC21, continue on  to runway one four."

G32's fix does not reach this: it corrects the route Ground stores and says,
while this reads the graph again at the moment the aircraft is observed.

It is left for its own round because the answer is a phraseology decision, not
a filter. An unnamed segment is real pavement the aircraft is really on, so the
choice is between naming the next segment that does have a name, saying
something like "continue ahead" for the unnamed one, or declining to give
progressive taxi from a position Ground cannot name. Each is a different
promise to a pilot who has already said they are lost, and picking one deserves
its own evidence rather than being folded into a live-flight fix.

### G34 — the last journey's handoff eats this one's

**Inside Ground. Fixed in this round. G26 is the finding this is a case of.**

Found by flying, at CYOW, on the second flight of the day in the same
airframe. The pilot taxied to runway 25, reported holding short, and heard
nothing. They reported holding short again. Nothing. A minute later they
called Tower themselves.

Ground had done its half. The journal shows the offer both times:

    14:31:18  hold_short_acknowledged, handoff_offered   ground_handoff_offered
    14:31:24  coordination_received                      ground_handoff_not_outstanding
    14:31:45  hold_short_acknowledged, handoff_offered   ground_handoff_offered
    14:31:48  coordination_received                      ground_handoff_not_outstanding

Tower accepted both times, and both times Ground dropped the acceptance. The
gate in `handoffAccepted` is:

```go
if state.HandedToTower || state.OfferedToTower == "" {
    return rec.silent("ground_handoff_not_outstanding")
}
```

`HandedToTower` was already true. It had been true since **21:28:26 the
previous evening**, which is when `ground.handed_to_tower` was last emitted for
this flight ID — the end of the previous flight, seventeen hours earlier. The
event never fired today at all.

A `flight.session_ended` was published at 14:20:11, sixteen minutes before the
pilot said a word, and Ground received it. It released the route reservation
and deliberately kept everything else, which is what the code said it was
doing:

    // Ground's own state outliving the flight is G26 and belongs to M-G7;
    // not leaking a shared resource in the meantime does not.

So this is G26, and G26 was filed as a tidiness matter for a later milestone.
It is not one. A stale boolean silently cost a whole flight its handoff, and
the failure is invisible from the cockpit: Ground says nothing, which looks
exactly like Ground not having heard.

The reset now discards the state rather than clearing chosen fields. Naming
the fields is how this happened — `releaseRoute` was written by somebody
thinking about the pavement, and `HandedToTower` is not pavement. A reset that
listed what to clear would have missed it in exactly the same way, so it lists
nothing and keeps only the schema version.

What this does not close is the rest of G26: state still outlives a flight
that ends without a session event, and the readback and crossing transactions
are still fenced only to their transmission IDs.

### G35 — the readback reminder answers a pilot who has already answered

**Not Ground's alone. Fixed in this round, for all seven roles.**

Every role did it in one flight, and it is the loudest thing wrong with the
console from the cockpit:

    14:24:42.212  transmission_confirmed   SET readback_overdue
    14:25:08.120  readback_overdue         SET readback_overdue    <- reminder
    14:24:54.611  transmission_confirmed   CANCEL readback_overdue <- "readback correct"

The pilot read the taxi instruction back at 14:24:54, twelve seconds into a
twenty-six second window. Their readback committed *after* 14:25:08, because
transcription and the language model took fourteen seconds on it. So the
reminder fired at a pilot who had already answered, and then the answer landed
and was found correct. Tower did the same thing one second after a readback;
Center six seconds after one.

G28 moved the clock's start to the moment the aircraft has the transmission,
which was right and is not this. This is the other end: the window is measured
against when the pilot spoke and tested against when the console finished
thinking, so the console's own latency is spent inside the pilot's allowance.
Lengthening the window would only move the collision, since the latency scales
with how much the pilot said.

The fix is to ask a different question at the deadline: has this aircraft keyed
up since it was told? The console knows when a transmission was captured
before it knows what was in it — the gateway stamps PTT at ingress and
publishes the audio turn — so a reminder could stand down for a turn already in
flight. Ground cannot see that fact. `contract.Input` carries the flight, the
station and the world, and none of them says when the pilot last keyed up.

So it needed a fact added to the controller input, which is machinery all seven
roles run on, and it was decided once rather than seven times.

`FlightView.TurnsCaptured` is how many transmissions the console has taken in
from the aircraft, advanced by the flight projection the moment the audio is
stored rather than when it is understood — which is the whole point, since the
gap between those is where this lived. `internal/flight` follows the audio
stream for that one fact, fenced on the ordinal in Redis so a re-delivered or
late turn cannot walk the count backwards between two consoles.

It is a count and not a timestamp, and that is the load-bearing part. "The
pilot has spoken since I told them" is true forever once they have answered, so
a reminder reading a clock would stand down permanently after the first
readback. A count can be compared against a mark.

The mark is on the timer. `TimerChange.ArmedAtTurn` records what the aircraft
had said when the deadline was set, and the *runtime* stamps it rather than the
roles: seven controllers each copying the same number off the same field is
seven chances to forget, and the one that forgot would have a reminder firing
at a pilot mid-sentence for no visible reason. So `atc/runtime` fills it in on
every timer that is not a cancellation, and what a role does with it when the
deadline comes due is still entirely the role's own.

Each role's readback timer then asks one question — `input.PilotIsAnswering`
— and a role that finds a turn in flight restarts its clock and says nothing.
It does not spend a reminder, so the bounded count still means what it said:
three chances to be answered, not three chances to be transcribed.

What this does not do is give up. A turn that lands and turns out to be
something else re-arms the deadline at that turn, so the next one is due and
the reminder comes. A pilot who says nothing at all is reminded on exactly the
clock they were before.


### G36 — a transmission Ground understood perfectly is answered "say again"

**Inside Ground for the answer. The shared question and the model task are
`internal/atc/answer` and `internal/atc/contract`, decided at the user's
direction. Fixed.**

Ground's share of `docs/delivery.md` D49, which is where the evidence and the
measurement live. A confident `unknown` is the model reporting that the words
arrived and the request is on no procedural list; "say again" says the
opposite, so the pilot repeats themselves and hears it again. Most of what a
real frequency carries between the taxi instructions is exactly this.

Three things used to reach that branch and only one of them is this. A provider
that failed and a reading below the confidence gate keep "say again" — nothing
arrived, or what arrived is in doubt, and reasoning over a reading nobody
trusted produces a confident fiction. Telling them apart needed the
low-confidence mark taken after act promotion rather than before, because a
mumbled taxi request with a confident mayday behind it is a mayday.

`unknown` turned out to catch almost none of it, which D49 measured at
Delivery: an apology came back as an opening call and got "go ahead", and a
question about conditions was redirected to a position with no more of an
answer. So Ground gains the same `off_procedure` act and the same narrowed
`contact` — an opening call reports who and where and nothing else.

What Ground can report is deliberately narrow, because Ground owns none of the
pavement. The runway in use is a fact it reads from the field's own
configuration rather than an authority it holds, and saying which runway is in
use is not clearing anybody onto it. The rest is what it has already issued:
the route, the destination, the hold short, the crossing it asked Tower about,
and the published Tower and Delivery channels. Every answer is an advisory,
never a readback, and nothing in it approves a taxi, a push or a crossing.

The pilot is stood by first and answered on a second activation. That is not a
nicety: the answering call is the one in this console allowed to reason and
takes tens of seconds, and one activation produces at most one transmission.
A pilot who has transmitted since is answered about the newer thing instead.

**What the corpus measured.** 174 calls, none misheard, prompt v13. Getting
there took two rounds and both are worth the record. Narrowing the `contact`
description was not enough on its own: all three new utterances still came back
`contact`, because Ground's prompt carries a worked contact example that looks
exactly like them — a callsign, a place, and then something else. The boundary
had to be said next to that example rather than only in the intent list.

Two existing cases moved out of `unknown` and both moved correctly: "what a
beautiful afternoon" and "the baggage cart is blue" are things you can tell the
meaning of, so they are `off_procedure` now and their pilots get stood by
rather than told to say again. That left `unknown` needing utterances of its
own, and what is left in it is narrower than it was — not a pilot saying
something this seat has no act for, but words that never became a sentence.

**Two pre-existing acceptance failures were confirmed on a clean tree and are
not this finding's.** A brief taxi readback is called incorrect over the hold
short wording, and a damaged crossing readback with no runway in it is called
correct; both are `internal/atc/readback`'s verdict. A hold-short report is
answered with silence where the corpus expects "contact Tower". All three
reproduce with these changes stashed.


### G37 — a runway crossing was one clearance in two controllers' hands

**Inside Ground and Tower. Fixed, at the user's direction, after a live flight
at CYYZ.**

An aircraft taxiing to 05 sat at the hold line for 15L for the rest of its
departure, being told "hold short of runway one five left, stand by for
crossing" three times while nothing came. Two independent defects put it there
and only one of them was in a controller.

**The clearance was issued and never spoken.** Ground asked Tower, Tower
approved and coordinated the approval back, and Ground — which owns no pavement
— was the position that had to say the words. The approval arrives as a
coordination, and a coordination resolves its own station: at a field
publishing three Ground positions it resolved to the first, the aircraft was on
the third, and `Input.OnFrequency` was false. Ground built the crossing
clearance and correctly refused to transmit it to an aeroplane it believed was
not listening. 429 outcomes committed
`aircraft_not_addressable_on_ground_frequency` on that flight.

That half is fixed in `internal/routing` and `internal/activation` and is not
this finding: a station is now the position the aircraft is tuned to. But it is
the reason this one exists, because it is only possible at all when the
controller that decides a clearance is not the controller that says it.

**So the crossing is a handoff.** Ground gives the aeroplane to Tower at the
hold line with purpose `crossing`, Tower owns both the pavement and the radio
and clears it across itself on check-in or request, and hands it back on the far
side with the taxi unfinished. One controller, one decision, one transmission.
What goes with the old shape: Ground's crossing request, the approval, the
denial, the withdrawal, the coordination timer, its `Crossing` state and its
crossing readback. What arrives: a purpose on the handoff, `AwayAtTower`, and
the taxi resuming when the aircraft comes back.

Ground's schema goes to 6. Schema 2 is refused rather than migrated — it stored
a crossing receipt bit for a round trip that no longer exists — and 4 and 5 are
read with their stored crossing dropped, because a crossing those versions
believed they were coordinating is one Tower either gave or did not, and this
position cannot tell which. The aeroplane comes back as Ground's with its taxi
intact and the pilot can ask again.

**The second defect is Tower's and is fixed with it.** The release test asked
whether the aircraft was more than 150 metres from the runway centreline. An
aircraft correctly holding short of CYYZ 15L is 132 metres from it — 101 metres
clear of the pavement — so a crossing that had not started was indistinguishable
from one in progress, the release branch was unreachable from a standing start,
and the pavement was never given back. Tower committed
`tower_crossing_still_on_the_runway` ninety-five times on that flight. Getting
on is now watched before getting off means anything.


### G38 — a damaged movement act behind a mayday is lost

**Inside Ground's prompt. Observed and not fixed.**

The corpus utterance is one the transcriber actually produced:

> ground test one two tree tack see zero seven and may day smoke cock pit

"Tack see zero seven" is "taxi zero seven" after whisper has had it. The
configured model reads the opening as a plain contact and returns
`also:[contact]` rather than `also:[taxi_request]`, so the movement act behind
the emergency is lost.

The half that matters survives and is why the case exists: the mayday is heard
as a mayday through the same damage, and 10-1-1's rule that an emergency is
handled whether or not the word was clean is not at risk. What the pilot loses
is the taxi request, and what it costs them is saying it again — after the
emergency has been acknowledged, which is the right order anyway.

It is the model's reading rather than the multi-act machinery: the schema, the
ordering and the record all work, and a clean version of the same transmission
is read correctly. Confirmed pre-existing by running the case against `main`
with this round's changes stashed; it fails identically there, so it belongs to
neither the crossing rebuild nor the traffic work it was found during.

Fixing it means teaching the prompt what a damaged "taxi" sounds like, and D38's
rule applies: this prompt has a budget, an example that costs an existing
capability is not free, and the corpus is what says so. Its own round.

### G39 — a transfer to Tower had no end inside one flight

**Inside Ground. Fixed, after the same CYYZ aircraft was stuck a second time.**

The aeroplane was at a hold line again, and the frequency defect and the
centreline margin from G37 were both fixed. This was a third thing wearing the
same coat: Ground committed `ground_handoff_not_outstanding` eight times against
acceptances Tower had genuinely sent.

`HandedToTower` means "transferred for departure, Ground is finished". G34
found that it survived the end of a flight and cleared the whole state on a
session event. Nothing cleared it *within* one. A departure that was transferred
and then taxied again — back to the gate, to a different runway, for any reason
at all — carried it, and `handoffAccepted` refused every later offer on the
strength of it.

The live route there was the console being rebuilt under a flight already in the
air, which left schema 5 state whose `handedToTower` migrated forward untouched.
That is how it was found rather than what caused it; the taxi-again path needs
no rebuild and no upgrade.

Three changes, and they are one idea:

- **Issuing a taxi clears it**, with `AwayAtTower`, `OfferedToTower` and
  `OfferedPurpose`. Issuing a taxi is this position taking the aircraft, so
  everything about having given it away stops being true.
- **Migration clears it when a taxi is unfinished.** An aircraft mid-taxi has
  not been transferred to anybody, whatever the old state said. One with no taxi
  keeps it, because nothing in the stored state contradicts it and migration
  should not invent an answer it does not have.
- **A crossing offer is answered even where the transfer is still set**, and
  that asymmetry is deliberate. The two cannot both be true of an aeroplane
  Ground is working: a crossing offer means an unfinished taxi and a transfer
  means there is none. Where they disagree something has carried over, the offer
  is the newer fact, and refusing it deadlocks the aircraft with nothing able to
  release it. A *departure* transfer for an aircraft already gone still moves
  nobody, which is the case the asymmetry has to leave standing.

The pattern G34 named holds and this is its second instance: a reset that names
the fields it clears misses the one nobody thought of. Here the reducer that
should have cleared it was written by somebody thinking about a route, and a
handoff flag is not a route.

### G40 — arriving at the runway it was taxied to handed the aircraft to nobody

**Inside Ground. Fixed, after a live CYYZ flight was stranded at the threshold
of 05.**

A taxi across a runway carries two runways: `destination: "05"`,
`holdShort: "15R"`. Both of the ways Ground finishes a taxi compared the
aircraft against the hold short alone.

```
16:12:06  Tower   AC21, contact Ground one one niner point one.      ← back from 15L
16:12:36  Pilot   Toronto ground AC21 with you.
16:14:26  Ground  AC21, hold position. Hold short of runway one five right.
16:14:53  Pilot   Negative ground AC21 already crossed runway 15R.
16:17:18  Pilot   ...hold short of runway 05.
16:17:18  Ground  AC21, roger.
```

The aircraft missed the hold short reissued when Tower handed it back from
crossing 15L, crossed 15R, taxied on to its departure runway and reported
holding short of it. `holdShortReport` compared "05" against `HoldShort` of
"15R", found no match, and took the branch for pavement Ground knows nothing
about — so the branch three lines below it, which hands an aircraft at its
destination runway to Tower, was **unreachable for every taxi with a runway in
the way of it**.

Ground's own eyes had the same blind spot from the other side. `watchArrival`
watches the hold lines protecting `instruction.HoldShort`, which after the bust
was a runway behind the aeroplane. The ordinary flow keeps that right — Tower
crosses the aircraft, hands it back, and the reissued taxi names the next
runway — and an aircraft that crosses *without being crossed* breaks out of it,
because the hold short it busted is never retired.

So nothing offered the aircraft to Tower. The pilot, at their departure runway
with no frequency and no answer, tuned Tower themselves — which is what a pilot
does — and that is how this was found: every world activation afterwards
committed `aircraft_not_addressable_on_ground_frequency`, because Ground works
119.100 and the aeroplane was on 118.350.

Both halves are fixed, and deliberately together: `watchArrival`'s own note says
a controller that answered differently depending on whether the pilot called
first or Ground saw it first would be two controllers, and fixing one of them
would have built exactly that.

- A report names a runway this taxi sent the aircraft to if it is **either** the
  hold short or the destination runway. The hold short is still a crossing and
  the destination is still a departure; anything else is still only
  acknowledged.
- `watchArrival` watches both, hold short first, because it is the nearer of the
  two on any route that has both. They collapse to one entry on a taxi straight
  to a departure runway.

**Left open, and it is the deeper half.** A hold short the aircraft is
demonstrably past is still carried as a constraint, so Ground keeps a stale
runway in the instruction and keeps alerting about it. Retiring it means
deciding what a busted hold short becomes once the aeroplane is beyond it —
a violation already recorded, or a constraint still in force — and that touches
the safety alert rather than the handoff. Recorded rather than guessed at.

### G41 — a pilot already across the runway was told to hold short of it

**Inside ground. Found replaying AC21 at CYYZ, 2026-09-24. Fixed for the
readback; G40's open half is otherwise still open.**

Tower handed the aircraft back after crossing 15L with the taxi resumed to 05
and a hold short of 15R, which was right: the route crosses 15R next. The
aircraft was still changing from Tower to Ground and crossed 15R on the way,
unseen by this position because it was not yet on its frequency. Then:

```
16:14:53 PILOT   Negative ground AC21 already crossed runway 15R.
16:14:53 GROUND  AC21, negative. continue taxi to runway zero five, hold short of runway one five right.
```

The readback check did its job — the hold short was not read back — and the
correction restated an instruction that could no longer be followed, prefixed
with "negative" to a pilot who had reported their position accurately. The
aircraft was 1.6 km west of 15R on the route to 05.

`resumePastHold` runs before the correction. When the aircraft is on the route
beyond every hold line for that runway and more than `incursionClearMeters`
from it, the hold is spent: the taxi resumes from there exactly as a hand-back
from Tower resumes it, to the next runway on the route or the destination.
Whether the crossing was authorized is not this position's question — it was
Tower's pavement.

The aircraft is placed on the route by the leg it is nearest, not the node. The
first version used the nearest node within `locatedMeters`, and the replay
proved that wrong at once: AC21 was on the last leg to 05, 262 m from the
closest node, and was not placed at all.

What is still open is G40's: nothing retires a passed hold short from
*observation*. This fix answers the pilot who says so; an aircraft that crosses
silently still carries the stale constraint until somebody talks.

### G42 — "negative" to a readback of an instruction issued after the pilot spoke

**Inside ground for the guard; the cause is the runtime's and is open. Flown at
CYYZ, 2026-09-24.**

```
20:59:49 PILOT   Toronto ground AC21 crossed runway 15L on Romeo.        (turn 13)
21:00:02 PILOT   Hello, ground AC21 taxi on echo.                         (turn 14)
21:00:02 GROUND  AC21, taxi to runway zero five via Echo, ... hold short of runway one five right.
20:59:49 GROUND  AC21, negative. taxi to runway zero five via Echo, ...
```

Two consoles each took one of those turns from Ground's consumer group and
judged them against the same state, with the model taking 80 and 95 seconds.
Turn 14 committed first. Turn 13 lost the compare-and-set, ran again against the
newer state, and was checked as a readback of the taxi turn 14 had produced —
an instruction issued after the pilot said turn 13 — and told "negative".

The guard is this role's: a taxi instruction records how many transmissions the
aircraft had made when it was issued, and a turn at or below that count was
spoken before the pilot could have heard it, so it is not a readback of it
(`ground_turn_predates_instruction`).

What is not this role's is that one flight's turns ran concurrently at all.
Routing releases them in order; the controller's consumer group then hands them
to whichever instance is free. Recorded for the runtime, not changed here.

### G43 — a taxi resumed while the pilot was on Tower was never said

**Inside ground. Found replaying CYYZ, 2026-09-24. Fixed.**

```
20:59:16 TOWER   AC21, contact Ground one one niner point one.
20:59:49 PILOT   Toronto ground AC21 crossed runway 15L on Romeo.
20:59:49 GROUND  AC21, stand by.
21:01:01 PILOT   Toronto Grant, AC21 with you.
21:01:01 GROUND  AC21, Ground, go ahead.
```

Tower gave the aircraft back across 15L while the pilot was still on its
frequency, so `backFromTower` resumed the taxi on the board and could not say
it. Nothing said it later: the pilot's position report went to the answer pass
and their check-in was told to go ahead, by a position holding "continue taxi
to runway zero five, hold short of runway one five right" for them.

A taxi resumed off frequency is now marked unspoken, and the pilot's next call
that checks in or says where they are — contact, a hold-short report, anything
the judge could not place — is answered with it.

### G44 — taxiing in, the pilot was told to hold short of the runway just vacated
### G45 — a readback already confirmed was checked again and answered "negative"

**Inside ground. Found replaying CYUL, 2026-09-25. Fixed.**

```
15:22:25 GROUND  AC21, taxi to Gate 12 via Bravo three, Bravo, Echo, Charlie, Delta,
                 Alpha Mike, hold short of runway two four right.
```

The aircraft had landed on 06L and was coming off it; 24R is the same pavement.
The route in started inside that runway's protected area, and the first hold line
it met was the one for the runway being left. A hold line whose runway protects
every node the route has passed so far is now behind the aircraft rather than
ahead, and the hold short is the next runway the route actually crosses.
15:23:06 GROUND  AC21, readback correct.
15:23:34 PILOT   Continue taxi to gate 12 AC21.
15:23:34 GROUND  AC21, negative. taxi to Gate 12 via Bravo three, Bravo, Echo, ...
```

The taxi had been read back and confirmed; the pilot saying it again was checked
as a fresh readback, found without the route, and corrected. A readback against
an instruction already confirmed is now silent.

### G46 — an aircraft already taxiing ran up behind the one in front

Found by the four-aircraft convoy replay out of Ottawa (5 October), the first
time this console has had several controllable aircraft on one taxiway. AC24
taxied a quarter faster than AC23, was cleared to the runway while AC23 was
still on the gate, and ran up to four metres behind it — twice — with nothing
said. A taxi instruction issued behind traffic already says "follow the A330"
(FAA JO 7110.65 3-7-1), but that covers the queue Ground can see when it speaks;
nothing watched an aircraft that was already taxiing close on another.

Ground now watches the space ahead of an aircraft it is taxiing. Moving faster
than three knots with another aircraft on the ground within 120 metres ahead
(within forty-five degrees of its heading), it is stopped: "hold position, A339
ahead". When the gap has opened past 250 metres it is told "continue taxi".
Traffic behind is that aircraft's to watch, and one standing still is not about
to run into anything.

### G47 — "continue taxi" to an aircraft already handed to Tower

Found by the convoy rerun with G46 in place. AC24 was told "hold position, A339
ahead", reached the runway while still held, and was handed over: "contact
Tower one two zero point one". Five seconds later the A330 moved off and Ground
said "AC24, continue taxi." — on a frequency the aircraft had been sent away
from, about a taxi that ended at the hold line, over the controller who now had
it.

The spacing watch now says nothing about an aircraft that is Tower's, whether
handed over for departure or lent to cross a runway.

### G48 — a clearance asked of Ground was answered "go ahead"

Found with two pilots at CYYZ on 7 October. DAL114 called Ground four times
with the same request — "Pearson ground, Delta 114 at spot 142, looking to pick
up IFR to Los Angeles" — and heard "Ground, go ahead" twice and "stand by …
unable, Ground has no information on that" twice. The transcripts were clean.
A clearance request was on no list of Ground's, so the model filed it as an
opening call and then as something off-procedure, and the pilot found
Clearance Delivery by themselves eight minutes later.

A request for an IFR or VFR departure clearance is now an act of its own, and
Ground answers it the way a ground controller does: "contact Clearance Delivery"
and the field's published channel. Ground issues nothing. A field that publishes
no Delivery position has nowhere to send the pilot and the request falls back to
the stand-by and answer every unplaced call gets.
### G49 — "we'll hold position" answered "say again"

Found with two pilots at CYYZ on 7 October. DAL114 asked to taxi, was told
"hold position, traffic" and said "Roger, we'll hold position, Delta Alpha Lima
114" — twice. Both were answered "say again". The model read each as a readback,
correctly, but the only readback Ground knew how to check was a taxi
instruction's, and a taxi request stopped for traffic leaves none behind.

The hold is now what a readback is checked against when it is the only thing
outstanding, through the same shared check as a taxi: read back correctly it
needs no answer, read back as something else — a route the pilot was never
given — it is said again. The pavement Ground held the aircraft for was also
never cleared, so a readback long after a later taxi had ended would have been
checked against a hold from the start of the flight; issuing a taxi now ends
it.
### G50 — "hold position, traffic on n448"

Found with two pilots at CYYZ on 7 October. DAL114 asked to taxi while the
pavement it needed was given to another aircraft, and was told "hold position,
traffic on n448". `n448` is the diagram's key for a point on the field: where a
place has no name in apt.dat, its identifier was what Ground said.

A place is now said as its name, its runway, or the one taxiway every segment
through it belongs to, and otherwise not at all — "hold position, traffic." A
junction of two taxiways is on neither by name.
### G51 — a correct taxi readback refused for the callsign after the hold short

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

### G52 — "verify callsign" to a callsign the model cut in two

Replaying AC21 and DAL114 together, DAL114 read back "We will hold position,
delta alpha Lima, 114" and was asked to verify its callsign. The model had
filed "delta alpha Lima" as the callsign and "114" as a hold short. A claimed
callsign that is the start of this flight's own, with the whole of it in what
the pilot said, is now the pilot saying it. A claim that is the start of it and
nothing more is still asked about, and so is a different callsign. Delivery
reads it the same way.

### G53 — handed to Tower as a departure from the middle of the route

Flown live at CYOW on 22 October, AC21 was taxied to 32 via Alpha, Bravo and
Echo, holding short of 07. On Echo, a quarter of a mile short of the 07 hold
line, Ground told it "hold position, E195 ahead", and it stopped. Four seconds
later Ground handed it to Tower as a departure for 32. The watcher counted any
hold line for the runway within 150 metres of a stopped aircraft, and AC21 had
stopped 118 metres from a hold line for 32 on another taxiway. Tower took it as
a departure, so when the pilot reached 07 and asked to cross, Tower had no
crossing to give: "stand by", then "unable, Tower has no information on that".

A hold line off the taxi route now counts only for an aircraft that has left
the route (more than 75 metres from it), which is the pilot who went another
way and is still handed over where they stopped. It does not count while Ground
is holding the aircraft for traffic, because an aircraft stopped on
instruction has not arrived anywhere. Hold lines on the route count as before.

### G54 — Ground at Toronto still held Ottawa's taxi

Flown CYOW to CYYZ on 22 October. When the aircraft landed at Toronto, Ground's record for it still held the Ottawa taxi to 32 and "handed to Tower", because Tower's T16 has no counterpart here. No record said which airport it was about, and a flight keeps one ID for its whole journey. The record now says which field it belongs to. An input on this position's frequency at another field starts from nothing, the way "new flight" does. Off the frequency nothing changes, because position reports are filed under whichever airport is nearest and passing one is not working it. A record written before this change is stamped with the next field it hears from, and not cleared.

### G55 — an arrival with no gate to name had nowhere to go

Flown live into CYUL on 22 October. After landing, the pilot asked Ground twice
to "taxi to gate" and had no gate to name. In real operations the airline or
the ramp assigns a gate and Ground taxis the aircraft there, but a pilot in a
simulator has nobody to ask, and the user wanted Ground to do the company's part.

An arrival that asks for "the gate", or the ramp, without naming one is now
asked "say gate". An answer that still names none ("we don't have a gate
assigned", "any gate") gets a gate named and the taxi to it. A gate the pilot
names is checked first. If the aircraft does not fit it, or somebody holds it
or is parked on it, the pilot is told why and sent to one that suits:
"Gate 30 is too small for your aircraft, taxi to Gate 21 via …".

A gate suits an aircraft when its published ICAO width letter is at least the
one the aircraft's FAA-published wingspan needs, and when its published classes
include the aircraft's kind (heavy, jets, turboprops, props, helos). Among
those, a stand that publishes what it takes comes before one that publishes
nothing, then one used by the aircraft's kind of operator (an airline callsign
in the FAA JO 7340.2 table wants an airline stand), then the smallest that
fits, then the nearest. It is taken in the shared stand authority for thirty
minutes before it is named, so two arrivals are not sent to one gate, and a
change of gate gives the old one back. A field that publishes no stand facts
still gets a gate, by distance alone.

The judge prompt (ground-judge-v16) has the "say gate" answers as examples. It
has not been measured against the model.

### G56 — held at the gate for traffic a kilometre away

Flown live out of CYUL on 25 October. AC21 asked to taxi and was told "hold
position, traffic on E": TS106, an A321 taxiing the other way on E, 1,080 metres
off at seven knots. Ground held a taxi for any opposing, unidentified or stale
target anywhere on the planned route, so the length of the route decided it.
Traffic more than 800 metres away no longer stops the clearance: two aircraft
closing at taxi speed take most of a minute to cover that, and Ground stops a
taxiing aircraft within 120 metres of anything ahead of it.

### G57 — "hold position" with no taxi after it

The same flight. The pilot read the hold back (judged off-procedure and stood
by, which ground-judge-v17 now has an example for) and heard nothing more; a
minute and a half later they asked again. The request was kept
(`TaxiConversation`) but nothing looked at it: with no taxi instruction in force
`observe` returned at once. Ground now plans the held request again on each
world change and issues the taxi as soon as the route is clear, saying nothing
while it is still blocked.

### G58 — "hold position, DH8D ahead", then "contact Tower"

The same flight, at the 24L hold line behind a DH8D: Ground's spacing watch held
the aircraft and two seconds later its arrival watch handed it to Tower. The
queue at the runway is Tower's; within 300 metres of the holding point a taxi
ends at, Ground no longer holds for spacing.


### G59 — "Air Canada 2 run" asked to verify its callsign

Into Toronto, 27 October 01:38Z, and again in the replay. "Toronto Ground, Air
Canada 2 run, request taxi to gate 253" was the transcriber's "Air Canada
two-one". The model kept "Air Canada 2" as the callsign, and Ground answered
the only Air Canada on the frequency with "verify callsign". A claim that is the
start of the flight's callsign already settles identity when the whole callsign
is in what the pilot said. "Run" or "won" right after a digit is now read as
"one" for that check, so the whole callsign is there. Anywhere else it is
still a word, and a claim that is not the start of the callsign is still
somebody else.


### G60 — a check-in after the crossing answered "negative"

Into Toronto, 27 October 14:22Z. Tower crossed AC21 over 15L and handed it back
while the pilot was still on Tower's frequency, so Ground decided "continue taxi
to runway zero five, hold short of runway one five right" and could not say it
(G43). The pilot's check-in, "Toronto Ground, Air Canada 21, with you, taxi on
runway echo", came back from the model as a readback. G43 answers the owed taxi
only for an opening call, a position report or a remark, so this went to the
readback check against an instruction the pilot had never heard. The check
found the hold short missing, and the pilot was told "negative" and given the
taxi as a correction. Nothing unsaid can be read back. While the taxi is still
unspoken, a call judged a readback is answered with the taxi like any other
check-in.

## Where this pass is

One place to read the state of the hardening, because thirty-five findings and
eight milestones spread over a thousand lines do not answer "what is done" on
their own. Each milestone's own entry below still says what closes it; this says
whether that has happened and what it landed as.

| milestone | state | landed as |
| --- | --- | --- |
| M-G0 profile and inventory | closed | the accepted profile decisions below |
| M-G1 safe conversation | closed | #604–#610 |
| M-G2 traffic and authority | **decisions accepted, two of three built** | #611 track evidence, #612 conflict zones, #613 station arbiter |
| M-G3 boundaries and Tower | **in progress** | G1's arrival half in #618, G23's offer in #622, G3's identity and withdrawal in #623 |
| M-G4 routes and amendments | open | G29's half of it in #616 |
| M-G5 low visibility | open | — |
| M-G6 mixed actors | open | — |
| M-G7 lifecycle | open | — |

What M-G2 still owes: `follow`, give-way and sequencing an identified aircraft
(G2), amendment of a route already under way (G8), and a controller that varies
its decisions on picture health rather than only reading identity and age (G12).
Its third decision — the station as the serialization point — is built at the
radio and not at the commit, and G27 records why.

Findings G28 to G35 were not in the original audit. They came from flying, which
is the point of the exercise, and each was fixed in the round that found it
except the three named below.

### What flying has found so far

Every one of these was invisible to the deterministic tests and to the corpus,
and every one changed a pilot's experience. They are listed together because the
pattern in them is more useful than any single entry: a controller can pass its
own tests while doing something absurd, and only flying it says so.

| what happened | why | closed |
| --- | --- | --- |
| pushback answered with a taxi route | the prompt listed "push back" under taxi_request | #615 |
| readback demanded before it could be heard | the window opened when the turn arrived, not when the pilot could hear it | #615 |
| correct readback refused | a missing model slot read as a silent pilot — in six controllers | #615, #617 |
| "ready for taxi" asked for a destination | the runway in use was consulted only for an empty slot | #616 |
| aircraft left at the hold short | Ground waited to be told it had arrived | #616, #618 |
| departure bounced back to Tower | the tower's surface area contains every aircraft climbing out of it | #616 |
| "contact Tower" with no frequency | positions counted rather than frequencies, then frequencies without a boundary | #618, #621 |
| "contact Tower" twice | the station arbiter recognised a waiting transmission, not a said one | #621 |
| departure given no level | the level was on the strip and never spoken | #619 |
| every correct readback refused | the stored route kept a leg the field never named and never said | #623 |
| no handoff to Tower at the hold short | yesterday's completed handoff was still set on this flight | #629 |
| reminded to read back, just after reading back | the console's own transcribe-and-judge time is spent inside the pilot's window | #630 |
| stuck at a hold line for a crossing Tower had approved | the approval resolved a station the aircraft was not tuned to | #636, #637 |
| stuck at the same hold line again | a departure transfer from earlier in the flight refused every later crossing | this round |
| stranded at the departure runway after busting a hold short | arriving was only ever compared against the runway in the way | this round |

Three are recorded and deliberately unfixed: G30, a runway a field does not have
resolving to a stand that shares its number; G31, one malformed character
discarding a whole transmission; and G33, progressive taxi speaking an empty
taxiway name for a segment the field never named.

## Cross-check against v1

The v1 surface state machine already named several branches that the rewrite
does not yet carry: proactive runway-boundary cues, a departure-queue handoff,
runup areas, route conflict and stop instructions, crossing completion, and a
reactive handoff whose pilot check-in completes the transfer. It also explicitly
deferred give-way traffic and closure/congestion rerouting because the necessary
traffic and condition data did not exist.

Useful v1 behavior should be preserved as scenario intent, not copied as an
authority model. In particular:

- the proactive `surface_gate_due` cue directly supports G1;
- `PendingRunwayCrossing` shows why a crossing is a lifecycle, not a phrase;
- `TowerContactHandoff` keeps the transfer pending until the receiving contact;
- the taxi-conflict/stop branch supports G2/G8/G9; and
- v1's own documentation confirms that traffic-aware give-way and
  closure-aware amendments were knowingly absent, not already solved elsewhere.

The rewrite's separate role packages and runway-authority port are stronger
foundations. The hardening should extend those contracts rather than re-import
v1's monolithic session state.

## The readback comparison moved out of this package

Done deliberately and outside a hardening pass, at the user's direction, because
the same class of bug had been found and fixed separately in several roles.

What moved is the comparison and only the comparison. `internal/atc/readback` is
handed the words this controller transmitted and the words the pilot said back,
and returns correct, incorrect or unverified. What stayed is everything this
document is about: the callsign rule is still Ground's own and is
still asked first, because FAA 4-2-3 is not a comparison with any instruction
and no other role does it; a crossing correction still reissues the crossing
without touching the taxi instruction; and the hold short is still named to the
check as required back whatever the wording suggests.

Three findings in this document were closed by per-role string handling that no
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

These must be decided before the affected implementation milestone begins:

1. **Shared surface authority (G2/G8).** Choose the unit of reservation—route
   segment, conflict zone, or time-bounded movement authority—and its atomic
   acquire/amend/release lifecycle. It must include authorities issued but not
   yet visible in surveillance.
2. **Surface track evidence (G2/G11/G12/G13).** Add per-track observation time,
   motion, source/quality, identity confidence, and actor type. Decide how a
   broken feed differs from an empty surface and how unidentified targets block
   operations.
3. **Operational airport facts (G5/G6/G14–G17).** Choose authoritative sources
   and schemas for intersections/remaining length, closures, construction,
   restrictions, protected areas, visibility procedures, obstacles, and
   aircraft dimensions. Unknown must remain unknown.
4. **Ground–Tower transaction (G1/G3/G4/G23/G24).** Define crossing point and
   operation type, accepted handoff, completion/withdrawal, and whether an
   automated visual aid satisfies the facility's crossing-complete notice.
5. **Facility profile (G10/G14/G15/G23/G27).** Encode movement/nonmovement
   boundaries, ramp ownership, split/combined positions, runway-use LOAs,
   multiple-runway-crossing authority, low-visibility rules, and frequency
   resolution explicitly.
6. **Entity scope (G13/G17).** Decide whether vehicles, personnel, tows,
   helicopters, powered lift, and ramp actors are controllable participants in
   the first release or observed traffic with explicit safe limitations.
7. **Station arbitration (G22/G27).** Decide where cross-flight duty priority,
   frequency occupancy, blocked calls, and transmission ordering live.
8. **Flight sessions (G20/G25/G26).** Add a session identity and end/replace
   lifecycle shared by activation, state storage, timers, coordination, and
   delivery results.

Items 1, 2 and 7 were accepted on 2026-09-01 and are recorded under the M-G2
decisions below. The rest still pause before the milestone that changes their
contracts.

## Accepted M-G0 profile decisions

The following decisions were accepted on 2026-08-31 before implementation
began. They define the first acceptance profile; they do not make a missing
operational fact true and do not close the later findings by declaration.

1. **Real FAA procedure, synthetic facilities.** The controller is tested
   against the duties and limits in FAA Order JO 7110.65BB. `FAA-SIMPLE` and
   `FAA-COMPLEX` are visibly fictional fact sets, so their geometry, staffing,
   ramp boundary, and local rules cannot be mistaken for facts about an
   operating airport. The synthetic identity is not permission to simplify the
   FAA duty being tested.
2. **Movement-area authority only.** The facility profile must identify the
   movement/nonmovement boundary. Ground may issue movement instructions only
   on the movement area. A pushback, ramp, deicing, gate-assignment, or other
   nonmovement-area request is redirected to a published responsible position;
   without one, the safe result is unable and hold position. FAA 3-7-2's
   assignment of nonmovement-area responsibility to the pilot, operator, or
   airport management is not modeled as Ground authority.
3. **First controlled actor.** The first profile directly controls connected
   fixed-wing aircraft using wheeled taxi. Helicopters, powered lift, vehicles,
   personnel, tows, and ramp-service actors remain visible constraints that can
   block participant movement, but Ground does not address them or invent
   authority for them in this release. Ground still responds to an emergency
   from any connected participant. M-G6 must test the explicit safe limitation
   for each observed-only actor.
4. **Explicit local exceptions and unknown facts.** A local procedure exists
   only when a versioned facility fact names it. The baseline synthetic
   facilities have no LOA/directive exception for combined runway crossings,
   taxi along an active runway on Ground frequency, or automated
   crossing-complete notice. Missing, stale, contradictory, or unsupported
   facts withhold positive movement authority.
5. **Flight sessions are explicit.** The target identity is an immutable flight
   session distinct from installation, connection, and callsign. The preferred
   additive protocol is a server-minted resumable session token. A legacy
   client that cannot present one starts a new session on connection; callsign
   or elapsed time alone will not silently resume authority. This is implemented
   in its own cross-package round before M-G7 closes.
6. **Acceptance and delivery workflow.** Ordinary catalog/corpus consistency
   stays hermetic. The production Ground prompt, parser, confidence gate, and
   current deterministic paths also run against the configured Ollama through
   the explicit `model`-tagged command. Each coherent round lands in its own
   pull request. A new product, safety, contract, or cross-package decision
   pauses that pull request; otherwise the verified pull request is merged
   before the next round begins.

## Accepted M-G2 authority decisions

The following decisions were accepted on 2026-09-01, before M-G2 began, and
answer cross-package items 1, 2, and 7. Each changes a contract outside Ground,
which is why it was decided rather than assumed, and each is recorded here so
the next role's hardening pass inherits the answer instead of reinventing one.

1. **Conflict zones are the unit of shared surface authority (item 1, G2/G8).**
   An accepted taxi instruction still travels as an ordered list of segments,
   because that is what was said and what a later controller has to be able to
   read. What is enforced is a directed conflict zone per segment, and the two
   are not the same object: the route is the audit trail, the zone is the lock.

   The zone is directed because the compatibility rule is directional. Two
   aircraft going the same way down one taxiway are a queue and are compatible;
   two going opposite ways are exclusive, and so is anything overlapping an
   intersection. Locking a whole taxiway per aircraft would deadlock every
   field with one parallel taxiway, and ignoring direction would let the
   console issue a head-on.

   Release follows observed progress, not predicted time. An aircraft holds a
   zone until surveillance shows it past, because the console cannot know how
   long a taxi takes and an authority that lapsed on a timer would be given
   away under a still-moving aircraft. A zone still carries an expiry, and that
   expiry has exactly one purpose: a console that dies holding a zone must not
   keep a field's taxiway. It is crash recovery, never a scheduling mechanism,
   and nothing may be built that depends on it firing.

2. **Track evidence is categorical, and no track is not evidence of no
   traffic (item 2, G2/G11/G12/G13).** A track carries its own observation
   time, its motion, the source that produced it, how accurate that source's
   position is, what kind of actor it is, and how it came to be identified.
   Identification is a category and never a decimal: FAA 3-6-2 asks which
   evidence was available, not how much of it, and a confidence float invites a
   controller to compare it against a threshold it invented for itself.

   The picture carries its own health beside its tracks. A reporter whose feed
   did not resolve, a facility with no picture at all, and a picture this
   console could not read are three different failures, and none of them is an
   empty surface. A stale or unidentified target blocks a zone overlapping it
   rather than being ignored, because the safe reading of "something is there
   and I cannot say what" is not "nothing is there".

   None of this evidence is invented. The shipped plugin already reports
   groundspeed, heading and weight-on-wheels for the ownship and for every TCAS
   target, and already distinguishes a traffic feed that did not resolve from
   one that resolved to an empty sky. All of it was decoded and dropped before
   a controller could see it.

3. **The station is the serialization point (item 7, G22/G27).** A durable
   station actor owns the order in which one position's work commits. Language
   judgement stays concurrent, because it is network work, it is slow, and
   holding a lock across it is already forbidden; authority-bearing policy and
   the transmission that announces it commit serially per station. Two
   individually correct replies then cannot overlap on one frequency, and an
   ordinary taxi answer cannot be spoken ahead of a safety alert for another
   aircraft.

   Priority is by duty rather than by arrival, so safety alerts and emergencies
   preempt ordinary work. Ownership is fenced the way every other shared
   resource here is fenced, so a station taken over by another console does not
   leave two consoles talking on one frequency.

   Which boundary implements this is deliberately not settled here. Both
   candidates are outside Ground, they cost very different things, and G27
   states them; that choice is taken before the arbitration round begins, not
   during it.

## Test contract for the hardening pass

Keep two distinct layers:

1. **Deterministic policy scenarios.** Use the production Ground module and
   runtime harness with injected judgements where a precise branch or provider
   failure must be forced. Airport, station, aircraft, traffic, weather,
   conditions, clocks, coordination, delivery, and authority services are
   mock facts/events. These stay the fast ordinary test gate.
2. **Real-model acceptance scenarios.** Use the production Ground prompt,
   schema, parser, and confidence gate and call the configured Ollama model.
   Keep all non-language facts mocked. Every pilot-initiated use case and every
   safety-critical compound act has this path. Provider timeout and malformed
   output remain deterministic injections because a real provider cannot be
   asked to fail reproducibly.

The real-model command must record model name/digest, prompt version/hash,
decoding options, corpus version, latency, and pass/fail by use-case ID. Use a
declared seed set where supported and repeat safety-critical or ambiguous
utterances. Assert parsed acts, committed state, effects, and invariants rather
than a changing raw response or confidence decimal.

### Mock fact sets

- **FAA simple towered:** one Ground and one Tower position, one runway, no
  intermediate crossing, good visibility, fresh identified traffic.
- **FAA complex towered:** parallel/intersecting runways, several Ground and
  Tower positions, runway crossings, intersection departures, hotspots,
  movement/ramp boundary, and published facility procedures.
- **Mixed surface traffic:** two to five participant aircraft, identified and
  unidentified non-participants, a stale participant, a vehicle, and a tow.
- **Low visibility/protected approach:** reduced visibility, surface display
  available/degraded/failed, ILS critical areas, POFZ/OCS, coupled approach,
  and position reports.
- **Restricted/damaged field:** closed taxiway/runway, construction, snow or
  contamination, lighting outage, disabled aircraft, ambiguous gate names,
  stale/contradictory facts, and no usable route.
- **Mixed aircraft:** heavy/A321, light single, helicopter/powered lift, and an
  aircraft whose dimensions or operating mode are unknown.
- **Damaged event stream:** duplicate, missing, delayed, reordered, superseded,
  wrong-flight, and old-session world/timer/coordination/delivery events.

Use a synthetic FAA facility unless real airport data has authoritative and
versioned local procedures. A real airport identifier with invented local rules
would look more realistic while testing the wrong controller.

### Scenario families

Every row beginning with pilot speech uses the real model at least once, with
clean, colloquial/abbreviated, and plausible STT-damaged variants. Every fleet
scenario runs in at least two event orders to expose per-flight race assumptions.

| Family | Required cases |
|---|---|
| Contact and identity | initial contact with position/ATIS; callsign omitted, abbreviated, mismatched, changed, or similar; wrong-aircraft readback; radio check with and without audio-quality evidence; blocked/partial/deceptive transmission |
| Taxi request | outbound, inbound, no destination, no position, uncertain telemetry, runway assignment mismatch, named versus ambiguous gate, repeat request, wrong role, no diagram, no route |
| Multi-aircraft traffic | same-direction queue, head-on taxiway, converging intersection, crossing paths, overtaking, blocked gate, traffic clears, two simultaneous requests, participant versus participant, participant versus non-participant, stale and unidentified target |
| Follow/hold/traffic | follow A321; target unambiguous/ambiguous/lost; hold for traffic; give way; traffic advisory; follow plus runway crossing; never a conditional crossing behind landing/departing traffic |
| Runway boundary | approach and stop at own departure runway without reporting; intermediate crossing without reporting; explicit holding-short report; nose over line; authorized crossing; wrong runway; duplicate position events |
| Crossing/Tower | request/approve/deny/standby; named point; wrong point/runway/flight; sequential and profiled combined crossings; arrival/departure conflict; crossing complete; approval withdrawn; taxi/back-taxi along runway; Tower unavailable |
| Handoff | simple and split Tower positions; request/accept/reject; instruction delivery succeeds/fails; pilot checks in/does not; early/late/off-frequency; reconnect; controller remains responsible until completion |
| Readback | acknowledgment only; correct/incorrect/missing route, runway, hold, crossing point, destination, callsign; extra or uncertain item; correction ladder; stale reminder; cross-readback from similar callsign |
| Amendment/recovery | stop, resume, hold position, taxi without delay, unable, alternative route, wrong turn, lost, progressive requested/controller-initiated, closure/traffic reroute, cancel taxi, return to gate |
| Conditions | closure, construction, rough/contaminated/braking surface, snowbank, parked/disabled aircraft, lighting, ash, temporary runway shortening; current/stale/conflicting/withdrawn report |
| Low visibility/protected areas | controller cannot see route; pilot position report; ASDE fresh/degraded/false/unidentified target; ILS/approach/departure hold; POFZ/OCS; coupled/autoland; visibility improves/worsens |
| Aircraft/vehicle modes | heavy/light blast conflict; excessive-power route; helicopter ground/hover/air taxi; rotor wash/debris/personnel; single-pilot helicopter frequency change; vehicle inspection and runway crossings; tow/convoy |
| Abnormal/emergency/priority | Mayday, Pan-Pan, fire/smoke, fuel spill, collision, brake/steering failure, disabled aircraft, evacuation, medical, minimum fuel, MEDEVAC, emergency vehicle, suspicious/deceptive call; alone and combined with a readback/request |
| Effects and resilience | fail/replay every stateful transmission; duplicate/CAS retry; out-of-order world, timer, coordination, condition and delivery events; feed loss versus empty field; station restart/HA takeover |
| Lifecycle/facility | ramp-to-movement boundary, pushback redirect/profiled approval, deicing/tow, runup area, intersection departure/remaining length, long-delay gate return, combined/split positions, session end and later flight |

### Core invariants

- The LLM extracts bounded, transcript-grounded acts. It never selects a route,
  traffic sequence, runway, intersection, frequency, facility policy, clearance,
  or authority.
- Frequency controls who Ground may address, not which traffic Ground can see.
- Participant, stale-participant, non-participant, unknown, vehicle, and
  off-frequency traffic remain in the surface picture with their uncertainty.
- No two committed participant authorities conflict on a modeled surface
  conflict zone; surveillance absence alone never proves an authority is free.
- Unknown, stale, ambiguous, or contradictory facts cannot become positive
  movement authority.
- Zero or several deterministic matches cause clarification, hold, standby, or
  unable—never array-order selection.
- A runway crossing names runway and point, has Tower authority, is heard by the
  correct flight, and completes or withdraws exactly once.
- Reaching a hold point advances the appropriate crossing or handoff lifecycle
  without requiring magic pilot wording and without treating motion across the
  line as a handoff.
- A superseded instruction, timer, coordination, delivery result, world update,
  or retired session cannot mutate current authority.
- Failed delivery cannot leave Ground, Tower, the pilot, and shared authority
  believing different instructions are in force.
- Safety alerts and emergencies preempt ordinary taxi work at the station, not
  only within one flight's private state.
- Exact accepted instructions are the instructions visible to later controllers
  and the shared surface planner.

## Milestones

Each milestone closes its deterministic scenarios, applicable real-model
corpus, ordinary gate, and explicit real-model command. In-simulator validation
is separate evidence.

- **M-G0 — define the FAA Ground profile and executable inventory.** G10, G13,
  G21, G23, G27. Choose the synthetic facilities and scope, replace the
  all-green catalog with implemented/partial/missing/deferred entries mapped to
  findings, and add the real-model corpus before growing the prompt.

- **M-G1 — Ground can hold a safe conversation.** G18–G22, G25. Add grounded
  multi-act language, identity, questions/acknowledgments/unable, exact
  readbacks, emergency priority, and transaction-fenced timers. Close with
  emergencies combined with ordinary acts and similar-callsign cross-readbacks.

- **M-G2 — shared surface traffic and authority.** G2, G8, G12, G27. Add track
  evidence quality, shared movement authority, queues/conflict zones, and
  station arbitration. Close with at least five participants/non-participants
  under event-order and HA variation before adding `follow` phraseology.

- **M-G3 — runway boundaries and Tower transactions.** G1, G3–G5, G11, G23,
  G24. Detect arrival at the hold point, distinguish departure handoff,
  crossing, and taxi-on-runway, include the point, complete/withdraw exactly
  once, and preserve responsibility through delivery and receiving check-in.

- **M-G4 — operational routes and amendments.** G6, G7, G9, G16. Consume
  authoritative restrictions/conditions, resolve ambiguity, choose a
  deterministic safe route, and atomically amend/stop/resume/release it as
  traffic and conditions change.

- **M-G5 — low visibility and protected areas.** G11, G12, G14, G15. Add
  facility-specific visibility procedure, surface display state, actual hold
  geometry, ILS/approach/departure areas, POFZ/OCS, and controller-initiated
  progressive taxi.

- **M-G6 — mixed actors and ground-effect hazards.** G13, G17. Add only the
  aircraft modes and vehicle/personnel operations selected in M-G0, including
  blast/wash cautions and runway-crossing authority. Explicitly test the safe
  limitation for every actor kept out of scope.

- **M-G7 — lifecycle and operational resilience.** G24–G27. Fence every
  effect to the flight session and transaction, compensate failed delivery,
  survive delayed/reordered events and station takeover, and clear or resume
  state correctly on disconnect/session replacement.

Deferred until explicitly profiled: military-only procedure, non-towered
UNICOM/CTAF behavior, alternate light-signal control for no-radio aircraft,
airline/ramp business services, detailed VIP/security categories, and local
multiple-runway-crossing or runway-taxi exceptions. Their safe outcome remains
redirect, hold, standby, or unable; they must not fall through to invented ATC
authority.


## G61 — "I don't have a gate" answered "say again"

Into Chicago Ground asked "say gate" and the pilot answered "Request a gate. I
don't have one", which is exactly the case Ground assigns a gate for. The model
read it correctly — a taxi request to a gate — and wrote the act it put behind
it as `"slots:{}`, and the whole reply failed to decode into "say again". The
model server cannot hold this model to JSON. Where only the acts behind the
first are broken, the first is now read on its own; where the broken part could
be an emergency, the turn is still "say again", because losing a mayday without
a word is worse than asking.


## G62 — "Please assign your gate" answered "no information"

Into Chicago, asked "say gate", the pilot answered "Please assign your gate".
The model read it as a remark rather than as the answer it was, so it was stood
by and handed to the reasoning answer, which found gates were nothing this
position reports and said "unable, Ground has no information on that" — on the
one turn Ground assigns a gate for. This is the second wording of the same
answer to fail (G61 was the first, by broken JSON), so the answer no longer
depends on the model reading it: while Ground is waiting for a gate, a
transmission that speaks of a gate and names none is the pilot having none,
and a gate the aircraft fits is given. The judge's examples carry the wordings
too.

## G63 — a taxi readback cut off before the hold short answered "verify callsign"

Out of Tokyo Haneda, two taxi readbacks ended at "…Charlie one, H": the
plugin log gives `command_released` at 7.9 and 10.1 seconds, so the button
came up mid-sentence and the transcriber was not at fault. Both lost the hold
short and, because the callsign goes last, the callsign too. Ground asked
"verify callsign" both times, because it asked who was speaking before asking
whether the readback was right — and the pilot, reading back again, was cut
off again with nothing told them about the part that mattered.

The readback is now checked first. A readback missing a hold short is asked for
it by name, "read back hold short instructions" (FAA JO 7110.65 3-7-2 b), with
the readback timer running, rather than the whole route said again or the
callsign asked for. A readback that is right and carries no callsign is still
asked to verify it, because a right readback from another aircraft is not this
one complying.

## G64 — a crossed parallel named by its far end

At CYYZ, taxiing for 15L, the pilot was told "taxi to runway 15L via Romeo
Alpha, Romeo 11, Alpha 11, Bravo, Echo, Charlie, Kilo, Delta, hold short runway
33L". The route crosses 15R/33L, the parallel, and a controller in a south
flow calls that pavement 15R. The same strip is still the same strip, but a
pilot hearing "33L" on the way to 15L is listening to the wrong end of the
airport.

The name came from the diagram. A hold node names its runway by the end
nearest the hold line (`SurfaceNode.Runway`), which for a crossing halfway down
the pavement is an accident of where the line is painted. A taxi instruction
now records its flow: the runway the aircraft was sent to, or the runway the
field is using (`contract.Configuration`) when it was sent to a gate. Every
runway the route meets is named by the end pointing within 30° of that flow,
in the first hold short and in the next one after a crossing. A runway across
the flow, like 06L/24R from 15L, has no such end and keeps its name.

The comparisons that found "the holds for the runway just crossed" compared
names, so a pavement with a hold named 33L on one side and 15R on the other
read as two runways. They now compare pavements, as the readback check
already did.

### G65 — across the departure runway and back to reach it

At Incheon on 2 November, the pilot was told to "taxi to runway 15L via Romeo 1,
Alpha 15, Bravo, Kilo, Delta, hold short of runway 15R". The route crosses 15R,
then crosses 15L itself at Kilo, and comes back to 15L on Delta from the far
side. The pilot asked why not Charlie after crossing 15R.

The route search was a breadth-first walk that counted segments and knew
nothing of runways. It took the first hold for 15L it could reach, in order of
distance from the threshold. RKSI's diagram has one full-length entry to 15L:
the Delta hold, 234 m from the threshold, on the far side. On this side the
nearest holds are Kilo at 675 m and C5 at 849 m. So a full-length 15L departure
from the terminal does have to cross 15L. What Ground could not do was tell
those cases apart, or offer the other.

Each runway crossing needs its own explicit clearance (FAA JO 7110.65 3-7-2).
The FAA's airport design guidance treats every crossing as an incursion exposure
to be minimised (AC 150/5300-13B). A departure from partway down a runway is an
intersection departure: the controller names the intersection, and the pilot
may refuse it or ask for the length remaining. So:

- The path search counts runway crossings: a segment whose ends lie either side
  of a runway's centreline. It takes the route with the fewest, then the fewest
  segments. Edges are still taken in the diagram's order, so a route is the same
  every time it is asked for.
- Among the holds for the runway asked for, those within 150 m of the nearest
  reachable one count as full-length entries. Ground takes the one with the
  fewest crossings among those. A hold further down is an intersection, and is
  never given unasked.
- A pilot who asks for one gets it. "Request runway one five left at Kilo",
  "intersection Kilo" and "Kilo intersection" read as that runway at that
  taxiway; a request naming no runway takes the runway already given, or the
  one in use. The aircraft is routed to that taxiway's hold and told "taxi to
  runway one five left at Kilo via …". The resumed taxi after a crossing says
  it too.

At Incheon the default is still Delta, because that is 15L's only full-length
entry. "Runway 15L at Kilo" and "at Charlie 5" each cross 15R alone.

**Left for others:**

- Tower's takeoff clearance does not name the intersection. It should say
  "runway one five left at Kilo, cleared for takeoff". Done in T36: the
  handoff to Tower carries the intersection.
- Nobody offers the remaining runway length.

Both are recorded against GND-INTERSECTION-001.

## G66 — held at the stand for a 737 creeping on Victor

Hanoi, 3 November 2026, 17:36Z. AC21 was stopped at Ramp 43A, groundspeed
zero, and asked to taxi to runway 11R. Ground answered "hold position, traffic
on V." The traffic was KJ512, a B733 seen by TCAS on taxiway V, 26 m from its
centreline and 362 m from AC21. It was moving at 1.2 knots with a reported
track of 108, against the way the route runs there. Ground's trace recorded
`ground.taxi_held_for_traffic` with `why: opposing`.

Two things were wrong.

- **A creep is not an aircraft coming at you.** Surveillance calls a target
  moving from one knot (`contract.StoppedBelowKts`). That is deliberate, so a
  creep toward a hold line still counts. But at one knot the reported track is
  mostly the position wandering, and the opposing test asks whether two
  aeroplanes will meet nose to nose. A target now counts as opposing only from
  3 knots. Slower than that it is traffic ahead, and the taxi goes out behind
  it with a follow instruction (FAA JO 7110.65 3-7-1).
- **"Traffic on V" named the letter, not the taxiway.** The hold now says the
  place the way the taxi instruction does: "traffic on Victor". The readback
  check compares against the same words.

Recorded, not fixed here, because the fix belongs outside Ground:

- "Follow the B733" says the ICAO type designator. A controller says "follow
  the Boeing 737". `internal/aircraft` holds Doc 8643 wake categories and FAA
  wingspans, but no manufacturer or model names, so there is nothing to say
  the type with. Adding them changes a shared package and is a decision for
  the user.

## G67 — "hold position" read back, stood by and asked for the request

Hanoi, 4 November 2026, 16:33Z. AC21 was taxiing to 11R and closed on a
B752. Ground's spacing watch stopped it: "hold position, B752 ahead." The
pilot read it back, and it reached the console as "Hope position Air Canada
21." The judge returned `off_procedure` at 0.85, so Ground said "stand by"
and handed the turn to the answer pass. That call timed out after 60 seconds,
and its failure branch asked "say your request." Ground did send "continue
taxi" by itself at 16:35:30, once the gap opened, so the hold worked. What
broke was the read-back exchange in the middle of it.

The judge could not have known better. Its controller facts carried
`taxi_issued` and `last_intent`, but nothing about the hold Ground had given
nine seconds earlier, so "hope position" had nothing to be a read-back of.

Fixed:

- The judge's facts carry `hold_position_issued` while a hold for spacing or
  for traffic is outstanding. The prompt says a damaged "hold position" with
  the callsign is a read-back then, with an example
  (`ground-judge-v20`).
- A read-back while held behind traffic is checked against "hold position",
  not against the taxi read back minutes earlier. Correct is silence, wrong
  hears the hold again, unverified is "say again".

Not measured: the new prompt has not been run through the production model.
That is `make test-model`, and Ground has no corpus there yet.

## G68 — round Lima to a runway Tango reached directly

Singapore, 4 November 2026, 20:21Z. AC21 asked to taxi from its stand and
was given "taxi to runway zero two center via Papa seven, Papa four, Papa
eight, Papa five, Tango, Uniform niner, Uniform, Lima, Charlie one four,
Delta, Delta one three, hold short of runway zero two center." That is
eleven taxiways and 6.7 km, leaving Uniform for Lima and circling back to
the 02C threshold on Delta.

Rebuilt offline from the same diagram, two things produced it.

- **A route was the fewest segments.** `shortest` minimised runway
  crossings and then the number of graph edges. Edges are how the scenery
  is drawn, not how far an aircraft taxis. A straight taxiway drawn in many
  short pieces lost to a detour drawn in a few long ones.
- **The hold was the nearest to the threshold.** Six holds are within
  150 m of the 02C threshold and so count as full-length entries: D13 at
  116 m, T12 at 123, D14 at 164, T13 at 173, D12 at 184 and T11 at 187. With
  no crossings anywhere, the tie went to the one nearest the threshold, D13,
  whatever it took to reach it. T12 was 4.2 km away by Tango.

Fixed: a route is the fewest crossings and then the shortest distance, and
among full-length entries the fewest crossings and then the shortest taxi
wins. The same request is now "via Papa seven, Papa five, Tango, Tango one
one": 4.0 km and four taxiways. Sampled from five stands at each field to
every runway end, routes got simpler everywhere. The mean number of named
taxiways went from 6.2 to 4.2 at EGLL, 6.7 to 5.3 at KJFK, 9.2 to 7.7 at
WSSS, 5.4 to 4.9 at CYYZ, 6.6 to 6.1 at VVNB, and 2.9 to 2.8 at CYOW, with
no longer worst case.

## G69 — a hand-over to the controller already speaking

Queenstown, 10 November 2026, 16:43Z. NZQN publishes no Ground, so routing
binds Ground to the tower's 118.1 as `NZQN_TWR_GND` (T38): one controller
working both seats, which is what a pilot there talks to. ANZ1551 was given
its taxi at 16:43:37. Ground's arrival watch offered the aircraft to Tower a
second later, because the stand is within 300 m of the hold. Tower accepted,
and at 16:43:54 Ground said "remain this frequency" in the middle of the
taxi. At 16:44:41, after the pilot's taxi readback had been answered "say
again" by the wrong seat, Tower said "go ahead" to an aircraft that had said
nothing to it.

One person working local and ground control on one frequency does not hand
an aircraft to themself. FAA JO 7110.65 2-1-17 says "remain this frequency"
where a pilot would otherwise expect to change, which is after landing (T38).
It is not something to say to a pilot taxiing out, who expects nothing.

Fixed:

- **A hand-over on a shared channel is silent.** Ground still offers the
  aircraft and Tower still accepts it, because the runway and the aircraft
  change custody between the seats. When Tower's published channel is the one
  Ground is speaking on, Ground says nothing on acceptance.
- **The offer says whether the pilot is waiting.** The coordination carries
  `sameFrequency` and `ready`. `ready` is set when the pilot called at the
  hold line: a crossing request, a hold-short report, or "ready for
  departure", which the judge now reads as a hold-short report (prompt v21).
  The arrival watch sets it only for a crossing, where the aircraft has
  stopped at the line.

Tower's half is T40. The taxi readback that went to the wrong seat is
routing's, recorded there.

## G70–G72 — after landing at Sydney

Sydney, 10 November 2026, 18:42–18:50Z, ANZ1551. Most of what went wrong was
not Ground's:

- the gateway split the aircraft into a second flight, `#2`, after a double
  redial (gateway PR, #937);
- Tower's handoff went to the Queenstown Ground that had worked the
  departure (T41, #938);
- the simulator stopped reporting the callsign at 18:41:58.

Ground then made it worse in three ways of its own.

**G70 — "continue to taxi" became a departure.** The aircraft was taxiing to
gate 112 on an instruction it had read back. At 18:45:44 it was held for an
A333 and at 18:47:00 told "continue taxi". The pilot answered "continue to
taxi". The judge called that a taxi request naming nowhere, and Ground gave
the departure default: "taxi to runway three four left, hold short of runway
three four left". The aircraft was beside the 34L hold line, so the arrival
watch handed it to Tower six seconds later. "Negative" and "verify taxi
instructions" followed for three minutes.

**Fixed.**

- A pilot holding a taxi they have read back who names nowhere keeps it, and
  is answered with nothing (`ground_taxi_continues`).
- A pilot who has lost the route asks for it, and that is a question.
- The judge (prompt v22) reads an echoed "continue taxi" as an acknowledgement.
- A readback reminder is not sent once the aircraft has been handed to Tower.

**G71 — addressed to nobody.** With no callsign on the flight, every
transmission began with nothing: ", hold position, traffic on Bravo niner",
"Say gate.", "Continue taxi."

**Fixed.** While the flight reports no callsign, Ground keeps the one the pilot
says (`HeardCallsign`) and addresses them with it, flight number in groups:
"New Zealand fifteen fifty-one, say gate." The words are the pilot's own,
they authorize nothing, and the written callsign returns the moment the
simulator reports one.

**G72 — "Hope position" answered "Negative. Hold position."** The judge
already reads a damaged hold as a readback (G67). The shared check then judged
"Hope position" incorrect, and the correction carries "negative". That stays:
a pilot who reads back a taxi route over a hold must hear that it was wrong
(`TestSomethingElseReadBackOverAHoldGetsTheHoldAgain`).

**Open (G72):** the readback corpus should get a "hope position" case, so
the check learns the transcriber's version of the word.

## G73 — "Air China 858" answered "verify callsign"

Sydney, 11 November 2026, CCA858 at the gate on 121.7:

| Time | Pilot | Callsign as the judge returned it | Ground |
|---|---|---|---|
| 15:45:12 | "Sydney Grand Air China 858, Request Taxi to RWY 16R." | `China 858` | "verify callsign" |
| 15:45:41 | "Request taxi to RWY 16R/ airchina 858." | `airchina 858` | "verify callsign" |
| 15:46:11 | "Air China 858 requires taxi to RWY 16R." | `Air China 858` | the taxi |

FAA JO 7340.2 lists CCA as AIR CHINA, and Ground already read "Air China
858" as CCA858 (D64). Each of the two failures broke the telephony a
different way.

- **"Grand Air" taken for the facility.** The judge kept "China 858" of
  the callsign, which is neither the designator nor the telephony.
  `truncated` only covers a claim that is the start of the callsign, not
  its end.
- **Written as one word.** The transcriber wrote AIR CHINA as "airchina".
  The table holds two words, so `asWritten` found no operator.

**Fixed.**

- `asWritten` reads the telephony written as one word ("airchina") as the
  telephony. Only the whole telephony joined counts, so "air" on its own is
  nothing.
- A claim that is the tail of this flight's callsign as spoken (telephony
  plus flight number, so "China 858" of AIR CHINA 858) is this pilot, but
  only where the transmission says the whole callsign. "Ground, China 858,
  request taxi" with no "Air China" anywhere is still "verify callsign".

**Somebody else's:** Delivery kept its own copy of `asWritten`, with the same
one-word blind spot, and was not changed in this pass. Both roles have read a
callsign with the same code since 14 December
(`internal/atc/contract/callsign_heard.go`), so Delivery hears "airchina 858"
too. Each still decides for itself whether it is the pilot's.

## G74 — a taxiway left out of the route, and "readback correct"

Toronto, 14 November 2026: ACA122 was given "taxi to runway three three right
via Echo Yankee, Echo, Victor, hold short of runway three three right". It
read back "via Echo Yankee Vector, hold short of runway 33R" and heard
"readback correct". Echo was left out.

Ground required only the hold short back, and the shared check allowed a route
left out. Requiring the route back (`taxi_route`) did not help on its own:
qwen4:35b-a3b-q4_K_M called this readback correct with full confidence, with and
without a prompt sentence saying a required route comes back whole. "Echo
Yankee" contains an Echo.

**Fixed.** The route is required back. Ground also checks one fact as letters:
a route read after "via" whose taxiways are Ground's, in Ground's order, with
some missing, is incorrect, and the route is given again. A route garbled in
any other way, or not read back, is still the model's to judge. The shared
prompt is unchanged.

## G75 — a taxi route that started behind the aircraft

Winnipeg, 15 November 2026, 17:41Z. AC1122, an A319, pushed back onto Echo
and stopped facing 076 true, eight metres past the junction with Lima, then
asked for runway 18. Ground answered "taxi to runway one eight via Echo,
Whiskey, Foxtrot, Tango, hold short of runway one eight". The first leg went
west along Echo at 258, straight behind the aircraft. The pilot turned the
aircraft through north onto about 310 and said the route was the opposite of
their heading.

Rebuilt offline from CYWG's diagram, the junction it had just rolled over,
`n549`, was the nearest node and the route started there. Nothing in
`route` or `shortest` knew which way the aircraft pointed, and the westbound
route was 3 m shorter than the one ahead (2,525 m against 2,529 m). v1 never
considered heading either.

**Fixed.** A route's first leg must go within 90 degrees of the aircraft's
heading, measured from where the aircraft is to the node the leg goes to.
That rule is checked before runway avoidance: a route along a runway can be
taxied, and one that starts with a U-turn cannot. A field with nothing ahead
still gets the old route rather than none. An aircraft at a parking position
is exempt, because it is pushed back and turned before it taxis. The same
request now gets "via Lima, Kilo, Foxtrot, Tango", the left turn onto Lima the
pilot flew anyway. `testdata/cywg_surface.json` is the diagram, built by the
console's own navdata from X-Plane's global apt.dat.

**Open.** Only the first leg is checked. A route that doubles back on itself
later, at a junction too tight to turn on, is still possible. Shortest-path
search does not produce one on its own, but nothing rules it out.

## G76 — an arrival is given a gate, not asked for one

20 November 2026. With the pilot menu (`docs/architecture/pilot-menu.md`) a
pilot can call by button, and "Taxi to the gate" names no gate. Ground
answered it "say gate" (G55), which a pilot calling by button has no way to
answer, and on a console with no model the spoken answer is "say again".

**Changed at the user's direction.** A request for "the gate", or the ramp,
that names no gate is now given one the aircraft fits on the first call, by the
same choice G55 made after the second: the published width letter and classes,
the operator's kind, the smallest that fits, the nearest, held in the stand
authority. A gate the pilot names is still checked and, where it fits, given.
G55's "say gate" and G62's answers to it are no longer reached by a new flight;
`anyGate` stays for a conversation already waiting on the question when a
console is upgraded.

## G77 — "gate 8" at VECC: "say destination", then runway 01L

27 November 2026, arrival into VECC (#1101). The pilot asked to "taxi to gate
8" and was told "say destination"; answered "Gate 8" and was sent to runway
01L, a departure route for an arrival; and every later request for gate 8 got
"say destination" until they gave up.

The DEBUG log has what the model returned, and it was right both times the
request came whole: `destination: "gate 8"`. Two things went wrong after it.

- VECC publishes no gate 8. Its gates are 41 to 61 and its stands 15 to 32, so
  the request could never resolve, and asking again only got the same answer.
- The answer to "say destination", `Gate 8`, came back as `taxi_detail` with
  the value in `origin`. The request still named nowhere, so it was given the
  runway in use.

**Fixed.** The answer to "say destination" is the destination whichever slot
the model filed it under. A gate or stand named by a number the field does not
publish is said so and given one the aircraft fits ("there is no gate 8, taxi
to Gate 52 via …"), by G76's choice, or "unable taxi to gate 8, say
intentions" where none fits. A leading zero is no longer part of a stand's
number, so "gate 8" finds a stand charted "Gate 08". A place named without a
number that the field does not have ("the south apron") is still asked about.

## G78 — taxied on to the runway the field stopped using

28 November 2026 (#1225). The runway in use is the field's, decided from its
flows and its weather, and a new METAR can turn the field round while a
departure is on its way out. Ground kept the instruction it had given and
handed the aircraft to Tower at the old runway's hold line. With the console
now reading X-Plane's weather service every fifteen minutes (#1226), the wind a
field is decided from changes during a taxi rather than only between flights.

**Fixed.** A taxi records the runway the field was departing when it was
issued (`TaxiInstruction.FieldRunway`). When it was sent to that runway and
the field's runway is now another, Ground taxis it again from where it is,
"runway change, taxi to runway zero seven via …", and the new instruction owes
its readback like any other. A runway the pilot asked for that was not the one
in use stays theirs. An aircraft offered or given to Tower is Tower's, and a
new route that traffic would hold or that cannot be routed is not said: the
aircraft keeps what it has and Ground tries again on the next report rather
than stopping it to say so.

**Left for others.** A departure already at Tower's hold line for the old
runway, an arrival being vectored to the old final, and a departure procedure
Delivery cleared off the old runway are Tower's, Approach's and Delivery's,
recorded on #1230. Nothing damps a field that flips between two
runways on successive METARs; each flip moves the aircraft again.

## G79 — a runway change said to every aircraft one at a time

29 November 2026 (#1237). When the field turned round, Ground told each
aircraft it was working on its own ("runway change, …"), and an aircraft with
nothing to change heard nothing about it at all. A real ground controller says it once to
the frequency: "attention all aircraft, runway change, runway zero seven now in
use".

**Fixed.** Activation marks one aircraft per channel, tuned to it, to tell the
frequency through (`WorldEvent.Announce`). Every aircraft on the channel hears
what is said to that one. Ground says "attention all aircraft, runway change,
runway … now in use", in the pilot's language, with the runway the field names
for a broadcast. When it has something to say to that aircraft, the
announcement comes first in the same transmission, which still names the
aircraft and still wants its readback. When it has nothing, the announcement
goes out alone as a `broadcast`. The runtime lets a broadcast through without
a callsign only while it asks for no readback and carries no instruction.

Tests: `announce_test.go`.

## G80 — "hold position, traffic" for a gate Ground chose itself

29 November 2026, ACA252 into Ottawa. After landing the pilot asked for "the
gate". Ground chose Gate 28 (G76), whose lead-in Porter 277 held from a
push twelve minutes before (G81), and the route's reservation was refused:
"hold position, traffic", naming nowhere, because the lead-in has no name.
Ground then planned the same route to Gate 28 every two seconds for a minute,
until the pilot typed "taxi to gate 16" and was cleared at once.

**Fixed.** A gate Ground chooses — for a pilot naming none, one naming a gate
the field does not publish, or one naming a gate that is refused — is the best
that fits *and can be reached now*: a route to it, no traffic on it to hold
for, and its pavement not reserved by anyone else. That pavement is taken while
the gate is chosen, as the instruction would take it, and given back if the
stand turns out to be somebody else's. Only where no gate can be reached does
the aircraft get the best one anyway and wait for its pavement. A gate the
pilot names is still the one they get, where it fits.

Tests: `gates_test.go` (`TestAGateWhoseLeadInSomebodyHoldsIsNotTheOneChosen`,
`TestWithEveryGateBlockedTheBestIsStillGiven`).

## G81 — pushed back beside the next gate, and never expected to call

29 November 2026, Porter 277 out of Ottawa's Gate 28. Pushed back and stopped
30 metres from the end of its push (within `pushStoppedMeters`) and 34
metres from Gate 30's point. `pushing` read any stand within 40 metres as
"approved and not moved yet: the tug is still being connected", so Ground never
expected the call for taxi. The AI pilot reported the stall at five minutes
(`no_expected_call`) and sat holding Gate 28's lead-in until the flight was
dropped, which is how G80 met it.

**Fixed.** Only the stand the push was approved off says the tug is still
being connected. Pushed onto a neighbour's spot, the push is judged by where it
ended, like any other.

Tests: `push_swing_test.go` (`TestAPushThatEndsBesideAnotherGateIsOver`).

## G82 — green lights past the gate and back

29 November 2026, ACA252 to Ottawa's Gate 16. The taxi route lit in the
cockpit ran up the taxilane well past the gate and came back across the apron
to it. Ottawa's default scenery draws no taxilanes among its gates, and navdata
joined each gate to the nearest *node* of the taxi network. For Gate 16 that
was the far end of the taxilane, 225 metres off, shared with Gates 12 to 15;
six gates shared one node at 17 to 23, three at 26 to 30.

**Fixed in `internal/navdata`, at the user's direction** (it is outside
Ground). A gate is joined where the network comes nearest it: the nearest point
along a segment, split into a node of its own, unless a node is within ten
metres of being as near. A segment is never split on runway pavement or inside
a runway's protected area, so no gate gets a way onto a runway that skips the
hold line. Gate 16 now joins the taxilane 120 metres from it. The parser
version moved to v27, so every dataset rebuilds.

Tests: `internal/navdata/stand_join_internal_test.go`, and
`cyow_stand_live_test.go` (`-tags xplane`) against the installation's own
Ottawa.

## G83 — Van Nuys: the callsign verified, the takeoff sent to Delivery, the hold-up misstated

At Van Nuys (KVNY) on 29 November 2026, FB14 taxied from 22:25 to 22:46Z to
16R via B3, B and C. It was held behind an E35L on the way out while Tower
worked a queue at 16R (Tower's T51). Ground made three mistakes.

- **Callsign verified for a garbled name.** The transcriber heard FB14 as
  "Socal Approach, 14", "FOXTRABRO 14" and "Puck Trout, Bravo 14". Ground
  answered "verify callsign" three times (`ground.identity_unsettled`, claimed
  "14", "foxtrabro 14", "bravo 14"). Each time the pilot was holding where they
  had been told to, and no other aircraft at the field was numbered 14.
- **Takeoff request sent to Delivery.** "Requesting clearance for takeoff" was
  judged `clearance_request`, and Ground told the pilot, mid-taxi, "contact
  Clearance Delivery one two six point six".
- **The hold-up misstated.** The pilot asked about the hold-up and was told
  "hold short of runway one six left". That is the end of the taxi, not the
  instruction they were stopped by. Their readback of it got "negative, hold
  position".

**Fixed.**
- **Garbled letters with the right number are this aircraft**
  (`garbledLetters`). A claim with this flight's number whole and letters
  that spell nothing is accepted, as long as no other aircraft in the picture
  flies that number. Letters said cleanly that are not this callsign's
  ("Delta 14", "DAL14" for FB14) are still verified, and so is any different
  number. A word of the flight's own operator name stays `clipped`'s question,
  so "China 858" without "Air China" is still verified.
- **A takeoff request on the way out gets the standing instruction.** An
  aircraft Ground is taxiing to its departure runway that asks for a clearance
  is told the instruction it is working to: the hold, if it is held for
  spacing, otherwise the taxi. Ground hands it to Tower at the runway as before.
- **The hold-up is the hold.** Asked about the hold-up or the hold short while
  held for spacing, Ground answers "hold position, <type> ahead".

Tests: `van_nuys_test.go`.

## G84 — San Diego: a spacing hold for a ghost, and Gate 47 shut for an hour

**What was wrong.** At San Diego on 30 November, all console-flown:

- **21:03:04** SWA421 (B38M), landed, was approved to push. At 21:04:54 it
  parked and left the picture; surveillance coasts a track two minutes after
  its last report.
- **21:04:55** DAL894, landed, was told "taxi to Gate 48 via Bravo seven,
  Bravo, WEST TERM, follow the B38M": the clearance's check counted SWA421,
  one second old, as a leader.
- **21:05:18** "Delta eight ninety-four, hold position, B38M ahead", 42
  metres, for SWA421, 24 seconds after it had gone. DAL894 was never sent on.
- **21:05:53** SWA2187, pushed back from Gate 47 into the lane DAL894 was
  cleared down, asked to taxi and was held, `why: reserved`: DAL894's route.
  Its request expired, and its pilot logged "nothing to do" from 21:11.
- **21:24:29** SKW3163, taxiing out the same lane, "hold position, B737
  ahead", 120 metres behind SWA2187, and never sent on.

All three stood there until 22:15, when the pilot flying the area left and
the traffic was removed.

**Cause.** `watchSpacing` sends a held aircraft on only when nothing on the
ground is within 250 metres in the 90° in front of its nose (`trafficAhead`).
That question is geometric and nothing else: a target that has stopped
reporting, an aircraft parked at a gate beside the lane, and one waiting off
the route all keep the hold for as long as they stand there. The clearance's
own check (`blockingTraffic`) asks whether a target is on the route; the
spacing watch did not.

**What changed.** `trafficAhead` ignores a stale target (`TrackStaleParticipant`,
or one observed longer ago than `trafficFreshness`) and, while the aircraft
has a cleared route, any target not on that route (`placeOnRoute`).

Tests: `TestAHoldForTrafficThatHasGoneEnds`,
`TestTrafficBesideTheRouteDoesNotStopATaxi` (`spacing_test.go`); both fail
with the change taken out. `TestGroundSaysNothingAboutSpacingOnceTowerHasTheAircraft`
now takes one more tick at the hold line, because the A330 100 metres past
it is off the route and the aircraft is sent on before it is offered.

**Open.**

- Two aircraft on one lane head-on, each waiting for the other, still have no
  way out. Here DAL894 was cleared down the lane SWA2187 had just pushed into,
  and SWA2187's taxi was then refused for DAL894's reservation. A real
  controller resolves it: one of them is told to go, or rerouted. Nothing here
  notices a hold that cannot end. The evidence is one airport deep; the
  traffic left before its positions could be read.
- A held request that expires (`ground_held_request_expired`) says nothing
  to the pilot, who is still holding.
- DAL894's readback of the taxi crossed the spacing hold (21:05:13 "say
  again", 21:05:37 and 21:06:02 "verify taxi instructions") with the
  aircraft already told to hold position.

## G85 — San Diego: at the gate before it had moved, then sent to the runway

**What was wrong.** At San Diego on 30 November, console-flown AAL2438
(A321) landed 27 and was handed to Ground at 22:38:41, stopped where it
vacated.

- **22:38:53** "taxi to Gate 7 via Bravo, GATES 9-12, follow N4204U". The
  same second Ground recorded `ground.taxi_completed`: the aircraft, still
  stopped at the exit, was 112 metres from Gate 7's point straight across
  the apron, and the route to it was several hundred.
- With no taxi in force the menu offered the gate again, and the pilot asked
  for it at 22:39:13, 22:39:38 and 22:40:33, each answered and each
  "completed" the next time the aircraft stopped within 150 metres of a
  stand point (Gate 7 at 107, Gate 10 at 91).
- **22:40:54** stopped on the lane 30 metres from Gate 6, with no taxi in
  force, Ground's menu expected a pushback (`standAt`), and the pilot asked
  for one. Withdrawn at 22:41:07 (`not_at_stand`) once it moved.
- **22:41:21** "ready to taxi, runway 27", the call Ground's menu now
  expected, and Ground cleared an arrival that never reached a gate back to
  the runway it had landed on.

**Cause.** `watchParked` ended a taxi to a stand at `arrivedMeters`, 150
metres, the allowance widened for an airliner stopping at a hold line with
its datum well behind the nose. Stands sit a wingspan apart across an
apron, so 150 metres is the next gate, or the taxiway the aircraft has not
yet left.

**What changed.** A taxi to a stand ends within `atStandMeters` (40), the
radius `standAt` already uses for an aircraft standing on one. A taxi to any
other node keeps `arrivedMeters`.

Test: `TestATaxiToTheGateDoesNotEndStoppedShortOfTheStand` (`menu_test.go`),
which fails with the change taken out.

**Open.**

- The arrival is still offered "pushback" and "request taxi" the moment a
  taxi to the gate ends, and the AI pilot presses what is expected; parked
  at its gate, AAL2438 would have turned round at once. Whether an AI
  arrival should is the timetable's question, not Ground's.

## G86 — Ottawa: parked at Gate 28, and expected to push

**What was wrong.** At Ottawa on 1 December, console-flown RPA3569 (E75L,
KORD→CYOW) landed 25 and was told "taxi to Gate 28 via Echo, Bravo" at
19:04:14. Once it was on the stand, Ground's menu marked pushback as the
call expected, because `expected()` reads an aircraft on a stand with no
taxi in force as one about to leave. The AI pilot asked at 19:06:29, was
pushed, taxied to 25, took off again at 19:11 and circled Ottawa for four
hours. JZA536 and RPA4623 did the same at LaGuardia (#1293). This is the
first open item under G85.

**Cause.** Ground remembered nothing of how the aircraft came to be on the
stand. A pilot who has just parked does not call Ground; they call when
they want to go, and that call is theirs to start.

**What changed.** `State.Parked` is set when a taxi to a stand ends on it
(`ground.taxi_completed` for a taxi not to a runway), and `expected()`
expects nothing while it is set. Pushback and the taxi are still offered,
just not as the expected call. The next push or taxi clears it.

Test: `TestATaxiToTheGateEndsAtTheGate` (`menu_test.go`), which fails with
the change taken out. The AI pilot also stops asking once its own flight is
over (#1289), so either change alone stops the turnaround.

## G87 — Toronto: nose to nose in the lane to Gate A3, and a ramp that never moved again

Into CYYZ on 2 December two separate hold-ups on the ramp stopped eleven
aircraft.

The first was a head-on. ACA763 was cleared in to Gate A3 at 12:21:57. JZA780
was boarded at A3 by the fleet, pushed at 12:33:35 and was cleared out of the
lane at 12:34:50, over the pavement ACA763 was still taxiing in on. Ground then
stopped each aircraft behind the other with "hold position, A320 ahead". A
spacing hold ends when the aircraft ahead moves, so neither one ever did.
ROU1963, WJA629, ACA739 and JZA690 queued behind them.

The second was a chain of followers. UAL2603 at 12:59 and ROU1642 at 12:34
were told "hold position, traffic" before they taxied. Their requests lapsed
after five minutes, and every report after that was
`ground_held_request_expired`, so nobody sent them. ACA1039 was told "follow
the B38M" (UAL2603) and ACA105 "follow the A321" (ROU1642), and both stopped
behind aircraft that were never going to move.

Findings, and what changed:

1. **A held taxi request lapsed.** A request held for traffic is still the
   pilot's request, so it stays open however long the hold lasts
   (`openTaxiConversation`). Test: `TestAHeldTaxiOutlastsTheRequestWindow`.
2. **An aircraft holding was named as one to follow.** A stopped aircraft is
   a leader only if the shared authority shows it holding some of this
   route's pavement in the same direction. One holding no route, or holding
   it the other way, is traffic to hold for. Tests:
   `TestAnAircraftHoldingIsNotOneToFollow`,
   `TestAStoppedAircraftWithARouteIsStillOneToFollow`.
3. **The segment under the aircraft went back.** `releasePassed` released
   the segment's far node once the aircraft was nearest it, which handed the
   lane ACA763 was in to JZA780. Pavement goes back only when the aircraft is
   past it. Test: `TestTheSegmentUnderTheAircraftIsNotGivenBack`. The
   gate-choice trial (`reachFrom`) also gave back zones the flight already
   held, and now gives back only what it took.
4. **A route outlived its reservation.** Zones expire after fifteen minutes,
   and aircraft held on the ramp were there longer than that. A route is
   renewed every five minutes while its aircraft is on it (`renewRoute`).
   Test: `TestARouteIsRenewedWhileItsAircraftIsOnIt`.
5. **An arrival kept coming at a departure coming out.** An arrival watches
   300 m ahead for an aircraft on its stand, coming down its route the
   other way, or standing on the route and not queued its way. It is stopped
   short, its pavement ahead goes back so the departure can be routed out
   (since G140 not where the other has a route already),
   and it is told "continue taxi" once the way is clear (`watchRamp`). If its
   stand is still occupied after its patience (about three minutes), it is
   routed again, which gives it another gate. Tests:
   `TestAnArrivalGivesWayToADepartureComingOutOfTheLane`,
   `TestAnArrivalWhoseStandStaysOccupiedIsGivenAnother`.
6. **Nose to nose for ever.** A departure spacing-held behind an aircraft that
   is not going its way, standing still for a minute or more, is routed round
   it with "traffic ahead, new route" (`breakHeadOn`). A taxi held before it
   started is treated the same way (`rerouteHeld`). An arrival waits three
   minutes rather than one, and each flight adds up to a minute of its own,
   so two aircraft never turn away from each other at once. A queue, an
   aircraft holding this route in the same direction, is never routed round.
   Tests: `TestADepartureNoseToNoseIsSentRoundTheOtherWay`,
   `TestAHeldDepartureIsRoutedRoundAnAircraftThatIsNotMoving`,
   `TestAQueueIsNeverRoutedRound`.

Closed outside Ground: the fleet boarded JZA780 at a stand Ground was holding
for ACA763 (#1325). The fleet now boards a departure only at a stand nobody
holds in `contract.Stands`, and holds it itself from boarding until a quarter
of an hour past its off-block time (`fleet.standFor`). Ground's re-gating
above stays, for a real pilot parked where it sent an arrival.

## G88 — Toronto: two pushes onto one junction, and a lane G87 came too late for

Into CYYZ on 2 December, after G87 went live at 14:18 UTC, two more groups of
aircraft stopped on the ramp.

The first formed under G87. FJO67M (E550) was pushed off Ramp 248 at
14:19:02 (`s39 → n769`, nose to `n770`, "tail east"), and ROU1701 (B38M) off
Gate 193 at 14:19:18 (`s193 → n770`, "tail north"). Both were pushed at once,
from 14:19:23, and finished 40 metres apart on Delta Victor. FJO67M was told
to taxi at 14:20:10, "follow the B38M", while ROU1701 was still being pushed
at 3 knots; ROU1701 at 14:20:20, "follow the E550". Neither moved again.

1. **A push did not hold the junction it faced.** FJO67M's push held the
   segment `n769|n770` and ROU1701's held the intersection at `n770`:
   different places, so neither refused the other, though ROU1701 was pushed
   onto the junction FJO67M's nose was pointed at. A push now also holds the
   junction ahead of the nose, entered from the end of the push by a way out
   not yet known, which matches no other traversal (`pushZones`,
   `facedJunction`). It goes back with the rest of the push when the taxi is
   issued, unless the taxi goes through it. Test:
   `TestNoPushEndsOnTheJunctionAnotherPushIsFacing`.
2. **Both AI aircraft waited for each other (fleet, #1330).** The fleet's
   taxi stops behind an aircraft ahead, and two that each see the other ahead
   decide which goes first. It measured "ahead" along its own route but
   asked whether the other was waiting for it off the other's nose alone:
   ROU1701 found FJO67M 47 m along its route, FJO67M found ROU1701 32 m off
   its nose, and both waited. Each neighbour now carries its route still to
   taxi, and both ask the same question (`motion.Neighbour`).

The second group was formed before G87 was deployed and is a record of what
G87 cannot undo. ROU1642, held for traffic off Gate 140 since 12:34, was the
"A321" that ACA105 (13:47), ACA501 (13:48) and WJA1110 (13:50) were told to
follow, and RPA3553 was sent at 14:06 along the lane ROU1642 stood in, to Gate
A2, and stopped nose to nose with it at 14:19 ("hold position, A321 ahead").
Run through Ground from the live state at 15:04, every way out is refused:
ROU1642's taxi is held for RPA3553, a route round RPA3553 is refused by the
pavement RPA3553 holds, the only other way goes back through the three
aircraft queued behind it, and RPA3553's route round ROU1642 has no way past
it in the lane. Under G87 neither half would have formed — a held aircraft is
no longer one to follow, and RPA3553 would have been stopped short of the lane
— so nothing was changed for it. Ground's route round (`rerouteHeld`) keeps
treating the aircraft behind as in the way, because in a lane the way round is
back through them. A single-lane stand-off with aircraft queued behind both
ends has no answer on the radio; in the world it is a tug.

## G89 — Toronto: round the traffic along the arrival runway, and "negative" eighty times

Into CYYZ on 2 December JZA837, taxiing in to Gate 531 behind ROU1962 and
EDV5187 at the 24R crossing (ROU1962 was waiting on a crossing Tower never
gave: T-held-crossing, #1332), was held and then routed round them (G87's
`rerouteHeld`): "traffic ahead, new route, taxi to Gate 531 via Delta four,
runway zero six right, Delta one, Delta two, runway two four right, Charlie
four, Foxtrot, Foxtrot Alpha". The AI pilot read it back word for word, and
from 15:26 Ground answered "negative" and the same route every three or four
seconds, more than eighty times.

1. **A route round traffic ran along runways.** Runway pavement is the last
   pass of an ordinary taxi, for a field that offers nothing else. Round
   traffic it took that pass too, and sent JZA837 along 06R, the runway
   arrivals were landing on, and then along 24R. A route round traffic is a
   taxiway route or none (`route`, when the diagram has obstacles); an
   aircraft that cannot be taxied round on taxiways waits where it is. Test:
   `TestARouteRoundTrafficIsOnTaxiwaysOrNone`.
2. **The side of a parallel ended the route readback.** The dropped-taxiway
   check reads the route as letters after "via", and stopped at "right":
   "Delta four, runway zero six right, Delta one" was D406, a subsequence of
   the route, so a taxiway was "missing". The side is now part of the
   runway's name, as the route writes it (06R). Test:
   `TestARunwaysSideIsPartOfTheRouteReadBack`.
3. **One parser gap, eighty transmissions.** The letter check overrides the
   model's "correct", and the correction is the same route, so a readback it
   misreads is misread every time. A readback that says the route exactly as
   Ground said it, word for word from "via", has dropped nothing and is never
   overridden (`repeatsRoute`). Test:
   `TestARouteReadBackWordForWordIsNeverADroppedTaxiway`.

## G90 — Los Angeles: a crossing agreed with one tower, and the pilot sent to the other

Into KLAX on 8 December FFT3303 landed 25L with Tower North (133.9) and was
taxied in to the Tom Bradley terminal, holding short of 25R. Ground offered it
to Tower to cross, and told the pilot "contact Tower one two zero point niner
five", which is Tower South. Tower South answered "negative, you are holding
short of runway zero seven left, not runway two four left" to three calls, as
to a departure, and the aircraft sat at the hold line for two hours.

The offer named no position, so it was carried to the Tower that had worked
the aircraft last, Tower North, which agreed to the crossing and kept it. The
channel the pilot was given came from a second question, which Tower works the
aircraft where it is. Every crossing at a field with several towers had the
two answers to disagree about; an arrival, worked by one of them minutes
before, is where they did.

The offer now names the position on the channel the pilot will be given, as
Tower's handoffs do (`coordinateAt`), and that channel is kept with the offer
(`TowerChannel`) and said at the transfer, when the pilot asks again and on
the menu. Test: `TestACrossingIsOfferedToTheTowerThePilotIsSentTo`.

## G91: a taxi request the other seat on the channel had heard (#1460)

**What happened.** Tuxtla publishes one channel, 118.6, and one controller works
every position on it. N508SB landed there on 16 December, was told "remain this
frequency", and asked to taxi to gate 5 fifty seconds later. Replayed, the request
went to Tower, which was still owed a readback of "remain this frequency" and
therefore got the next call (`routing.sharedBy`). Tower took it for a goodbye. The
pilot was answered by nobody, and Ground never knew they had asked.

**What changed.** The seat that hears the call gives it to Ground with the pilot's
words, and Ground judges and answers it as its own. Delivery has done this since
AA1123 at TBPB; Tower (T58) and Approach (A94) now do it after a landing
(`passed_call.go`).

- A readback passed here with nothing of Ground's outstanding is of the other
  seat's words. It is not told "say again", and a request behind it is answered.
- Ground keeps which turn it was given. The runtime counts the turns that reach a
  role as turns, and a passed call arrives as coordination. A Ground that had
  worked the aircraft earlier in the flight therefore took the pilot to be still
  talking each time its readback reminder came due, and would never have sent it.
  Delivery's passed calls had the same fault.

**Tests.** `passed_call_test.go`. The end of N508SB's recording, replayed through
the whole console: "verify callsign", because the transcript has it as "5, 08, CRO
Bravo". With that one transcript made legible, "clear of runway 32, request taxi to
gate 5" is answered "there is no gate 5, taxi to Gate 2 (Pax) C via Bravo", and the
readback is asked for twice.

**Open.** Two seats each read the words, so the answer takes two judgements rather
than one. Not verified in the simulator.

## G92: a pilot who taxis the wrong way is never told

Status: design accepted 17 December 2026; steps 1 to 4 of the plan are built
(`route_watch.go`) and speak. The pilot's guide (step 5) is not, and it has not
been seen in the simulator.

**What is wrong.** Ground gives a route, checks the readback, and stops
watching it. An aircraft that misses its turn hears nothing until it stops at a
hold line or calls. `metersFromRoute` is asked in one place, `watchArrival`, and
only to decide which hold lines count as arriving. Two things follow from that:

- `watchHoldShort` watches one runway, the one in `HoldShort`. An aircraft on a
  wrong taxiway can roll onto any other runway and Ground says nothing.
- A pilot who says "we missed the turn" and names no place is a taxi request
  naming nowhere, on a taxi already read back. That is answered with silence
  (`ground_taxi_continues`).

This is the wrong-turn half of G9.

### What the rules say

FAA JO 7110.65 3-7-2, read 17 December: the clearance "must include the
specific route to follow", and the controller issues progressive instructions
when "the specialist deems it necessary". No phrase is published for a wrong
turn. The correction is therefore an ordinary taxi instruction from where the
aircraft is, with a short reason before it, and "hold position" where it has to
stop. The pilot deviation notice (2-1-27) asks for a telephone call and is not
used.

### What was measured

A prototype ran over the recorded taxis and over wrong turns made up on the
real apt.dat diagrams. It is evidence about geometry, not about the simulator.

Five taxis by two human pilots (MMTG, NZQN), 3,032 reports while moving: never
more than 19.3 m from the route. Aircraft the console flies reached 91 m, all
in the first 45 s of a taxi, coming onto the route.

| Rule | False alarms, human | False alarms, AI | Wrong turn found, past the junction |
| --- | --- | --- | --- |
| more than 75 m from the route (today's constant) | 0 | 5 reports, joining | 77 m median |
| 25 m off, on another taxiway, for 15 m | 0 | 3 | not run |
| **30 m off, on another taxiway, for 25 m** | **0** | **0** | **62 m median, about 8 s at 15 knots** |
| 40 m off, on another taxiway, for 40 m | 0 | 0 | 92 m median |

The last column is KLAX's. Four hundred wrong turns were made up at each of KLAX,
CYYZ, CYUL, CYOW, MMTG and NZQN, and the chosen rule's median was 62 m at five of
them and 77 m at CYUL. Of the 389 turns it did not find, 351 were onto pavement
with no name. Two more results shaped the design:

- At the four large fields 11 to 21% of the wrong turns came within 90 m of a
  runway centreline before the rule above had fired. Runways need a rule of
  their own.
- Up to 14% of the turns found (CYOW) still led to the destination along the
  taxiways the pilot had been given, in order. Correcting one of those would be
  telling a pilot off for doing what they were told.

Five human taxis is a small sample, and none of them took a wrong turn.

### The decision on every position report

Two new watches in `route_watch.go`. `watchWrongRunway`, the guard, runs directly
after `watchHoldShort`, before anything that could end the turn first.
`watchRoute` runs after the runway-change and arrival watches and before
progressive taxi.

**They look only when** the taxi has played in the cockpit and is not held
unspoken; the aircraft is on the ground and on frequency; it is not offered, lent
or handed to Tower; and it is not an emergency. `watchRoute` also waits while the
aircraft is held behind traffic. Played is enough, read back or not: a pilot who
misheard the route is the one most likely to be on the wrong one.

**Joined first.** A route starts at the nearest charted point, which can be
250 m from the aircraft. Until the aircraft has been within 20 m of the route
once, it is off it only if it is also 40 m further from it than when the taxi
was issued. Both watches keep to this: an arrival turning off between two
parallel runways points at the second one before it has reached its route. Tower
handing the aircraft back after a crossing starts it again.

**Off the route** means all of these while moving above 3 knots, for 25 m from
where it was first seen, or until the aircraft is standing still 10 s later,
which is a pilot who knows something is wrong:

1. more than 30 m from every leg of the path;
2. within 20 m of a charted taxiway that is not on the path, and lined up with
   it within 45 degrees; and
3. that taxiway has a name.

It ends only within 20 m of the route, so an aircraft wandering about the 30 m
line is not found and lost on every report. Going the wrong way is the other
form: on a leg of the path, pointing more than 120 degrees from the way it runs,
for 60 m.

Off the route and on no charted taxiway is not a wrong turn. It is a ramp, or
scenery the console does not have, and Ground says nothing. The same goes for
unnamed pavement: on a ramp the pilot picks the way (3-7-2, nonmovement areas).

**The words, not the path.** The pilot was given taxiway names; `Path` is only
how this console would drive them. Before calling it a wrong turn, Ground asks
whether the destination can still be reached from here, ahead, along the
remaining names in order, every one of them, meeting the same hold short. If so
the aircraft is right. Its path is replaced without a word, and the lights and
the reserved pavement follow it (`ground.taxi_path_adopted`). If the pavement is
refused, Ground says "hold position, traffic on Delta" as it would to anybody,
and not that the pilot is off the route. The runway guard runs first and is not
excused by this.

### What Ground says

| Situation | Transmission |
| --- | --- |
| Off the route with a runway ahead | "N508SB, hold position. Hold short of runway two five." (safety alert, at once) |
| Wrong taxiway, a route is clear | "N508SB, you are off your route on Charlie, taxi to runway three two via Charlie, Delta, hold short of runway three two." |
| Wrong way along the right taxiway | "N508SB, you are taxiing the wrong way on Alpha, taxi to runway …" |
| Wrong taxiway, traffic has the only route | "N508SB, you are off your route on Charlie, hold position, traffic on Delta." The taxi follows when it clears, as today |
| No route from there | "N508SB, unable taxi to runway three two, say intentions." |

The new route is planned by `taxiAround`, as a runway change is, so it takes
the pavement before it is spoken, prefers the way the aircraft points, and
needs its readback. Its first leg is the piece of taxiway the aircraft is on, in
the direction it is rolling, so that taxiway is named and the aircraft is on its
new route at once. The nearest charted point, where a route starts today, can be
on the parallel taxiway. The aircraft is not stopped first when a route is clear.

**The runway guard** does not wait for the 25 m, and does not need a charted or
named taxiway. It speaks once the aircraft is 30 m off the route, within 180 m of
a runway centreline and closing. Every runway
counts, the one it was sent to included: reached by a wrong entrance, that runway
is otherwise watched only inside 60 m of the centreline, which is past most hold
lines. The exception is a runway the path itself taxis along.

On made-up wrong turns onto a runway it gave 8 to 20 s before the pavement at the
four large fields and missed 0 to 5 of 200 at each. Speaking at 20 m off gained
no time and missed three fewer in 800, and is too near the 19.3 m a complying
pilot reached. At Queenstown, where the taxiway is beside the runway, it gave 6 s
and missed 43 of 200. It raised nothing on the recorded taxis.

It speaks again if the aircraft comes within 60 m of the centreline, or if the
first alert was not delivered, and otherwise once per runway until the aircraft
is 180 m clear. The correction follows once the aircraft has stopped or turned
away, with "you are off your route" and no taxiway where there is none to name, and
`watchArrival` does not hand the aircraft to Tower until it has: stopped at a
wrong entrance to its own runway, it would otherwise hear "hold position" and
then "contact Tower", and Tower would not know where it was. The guard keeps its
own record: `AlertedRunway` is cleared by `watchHoldShort` measuring a different
runway, so sharing it would alert on every report.

### Not talking over the pilot, and not nagging

- A transmission captured since the aircraft left the route holds the
  correction for up to 20 s. The pilot is probably saying so themselves. One
  spoken before the correction was issued is answered by it.
- The correction carries `StaleAt`, 15 s. Still waiting for the channel then, it
  is dropped and decided again from where the aircraft is, as Approach does with
  a vector.
- A correction that is not delivered must not leave the aircraft with no
  instruction. Today a failed delivery withdraws the taxi and Ground waits for
  the pilot to call (`handleDelivery`). For a correction the previous instruction
  goes back on the record instead, so the next report finds the aircraft off it
  and decides again. Pavement given to somebody else meanwhile stays theirs:
  taking it again is refused like any other request.
- Each wrong turn is corrected once. The next needs the aircraft to have joined
  the new route and left it, or to be moving away from it. A pilot whose new
  route starts behind them is not told they are going the wrong way while they
  look for somewhere to turn, and one told "unable" is not told again until they
  are back on the route.

### Human pilots and the console's own aircraft

Ground does not ask which it is looking at. No controller may
(`TestNoControllerReadsSimulated`), and the rule needs no exception: an aircraft
the console flies follows the path it was sent, and none of those recorded
tripped the chosen rule. One that does is a bug worth hearing about.

### State

`State.RouteWatch`, reset by every `ground.taxi_instruction_issued` and
`ground.taxi_resumed`: `Joined`, `StartMeters`, `OffSince`, `OffAt`, `TurnsAtOff`,
`WrongWay`, `TurningRound`, `Told`, `OwedSince`, and the guard's `Runway`,
`AlertID` and `Repeated`. `State.Correction` is the last correction not yet known
to be heard, with the instruction it replaced. Three
events, written when something changes and never per report:
`ground.route_watched` (the new record), `ground.route_corrected` (with the
instruction it replaced) and `ground.taxi_path_adopted`.

### Plan

All of it is inside `internal/atc/ground`. Steps 1 to 3 are one pull request.

1. **Watch and record.** Both detectors, the words test and the record, with
   nothing said. Tests: a missed turn, a wrong turn, the wrong way, a wide
   corner, a late join after a landing, a return from Tower, a ramp, unnamed
   pavement, a second way that fits the words, stopping on the wrong taxiway,
   and a telemetry gap. The wrong turns made up for this design become a test
   over real diagrams, so finding them is measured as well as not crying wolf.
   Replay every recording; report the alarms and the furthest each aircraft was
   from its route.
2. **The runway guard speaks.** Tests: a wrong turn toward a runway, the assigned
   runway by a wrong entrance, a taxiway alongside one, an ordinary arrival at
   the hold line, an alert not delivered, and an aircraft that keeps rolling.
3. **The correction speaks.** The first leg in `taxiAround`, the reasons in all
   four languages, `StaleAt`, and the previous instruction put back. Tests: each
   row of the table above, the new route's readback, and a failed delivery.
4. **The pilot's half.** "We missed the turn" and "we're on the wrong taxiway",
   on the radio, get a new route from where the aircraft is, never silence. New
   corpus cases through `make test-model`.
5. **The pilot's guide**, in the plugin repository, and a flight in the
   simulator that takes a wrong turn on purpose.

`make explore` runs after steps 1 and 3: new states must not add a dead end.

### What was built, measured

On 17 December, through the controller itself rather than the prototype:

- The recordings: 38 taxis, five of them by human pilots (MMTG, MMOX, NZQN,
  NZAA), 1,233 reports while moving. Nothing said and nothing adopted. Two
  aircraft the console flies were seen pointing back along their route in the
  first 17 s of a taxi, turning round, and neither for the 60 m it takes.
- 430 taxis driven as given over CYOW, CYWG and KSAN: nothing said about the route.
- 231 wrong turns made up on them that spend 100 m on a named taxiway: 179 given
  a new route, 45 stopped for a runway, 7 still on the taxiways they were given.
  None unseen. A smaller run of both is in the gate
  (`TestRouteWatchOverRealDiagrams`).

Two faults put right on the way. Looking 60 m ahead for a runway looks past the
centreline from inside 45 m of it, where an aircraft about to cross seemed to be
leaving; the look now stops at the centreline. And a route that begins by turning
back from a hold line has that line on it, so `watchArrival` took the aircraft to
have arrived there; where a route begins no longer counts.

The pilot's half is `off_route_report`, judge prompt v23. It is answered with the
route and no reason, and a pilot who turns out to be on their route is told the
next piece of it. "Request new taxi instructions" and "request progressive" from an
aircraft off its route get the same answer, never `ground_taxi_continues`. On the
whole corpus, two passes each, 17 December: the six new cases pass, and three old
cases fail in both passes ("damaged resumed taxi readback without the hold short",
"a keyed microphone and no words", "words without grounded meaning"). v22 fails
those three, two more in both passes and one in the second. The first wording of v23
made "test one two tree unable tack see route" a callsign of "test 123 tree", which
is why the prompt now says what "tree" is.

**The first false alarm**, eight minutes after it went live. At Van Nuys JTZ448, an
aircraft the console flies, stood behind traffic on Alpha beside 34L and was given
"traffic ahead, new route", which began behind it. Turning round took it 49 m off
the taxiway toward the runway. It was told to hold position twice and that it was
off its route twice, and a wider turn each time kept it there for 40 s. Turning
round had been allowed for only after a correction. Now any route that begins
behind the aircraft when it is given, for whatever reason, is one it is turning
round to, and until it is on that route and pointing along it the guard speaks
only within 60 m of a runway centreline, where the hold-short watch does. The
other 12 aircraft taxied in those 15 minutes heard nothing.

### Decisions

Taken 17 December:

1. A rolling aircraft is corrected without being stopped first, unless a runway
   is ahead.
2. Ground says nothing on ramps and unnamed pavement. At a field whose chart
   names no taxiways, only the runway guard works.
3. It goes live at once. The recommendation was to record silently until ten
   human taxis had been flown with no false alarm; the recordings replayed are
   the evidence instead, and a false alarm in flight is a finding to fix.
4. A route that can only start behind the aircraft is given, and the pilot may
   say unable: a simulator has no tug to call.

### What the debate changed

Two local models argued the design in two rounds on 17 December, and each point
was checked against the code and the measurements.

Taken: the assigned runway is guarded at a wrong entrance; the new route includes
the taxiway the aircraft is on; the watch starts again after Tower hands back; an
alert not heard or not obeyed is said again; the hand-off to Tower waits for the
correction; a refused adoption is not called a wrong turn; detection is tested,
not only silence; five events became three. Starting progressive taxi at the third
wrong turn was cut, and stays with G9 and G33.

Not taken:

- *Run the guard whether or not the aircraft is off its route.* It would tell
  every departure to hold position as it taxied up to its own hold line.
- *Excuse any taxiway named in the route.* Staying on Alpha past the turn onto
  Bravo is a missed turn, and Alpha is named in the route. The words test covers
  the honest case.
- *Excuse any runway the route crosses.* Tower has the aircraft while it
  crosses, and neither watch runs.
- *Let a failed delivery withdraw the taxi as it does today.* Ground would then
  wait for a call from a pilot who does not know there is anything to call
  about.
- *Never adopt a path within 180 m of a runway.* Parallel taxiways run that close
  for their whole length, and the pilot on one may be right.

## G93: taxied across a runway and told only to hold short of the one after it

**What happened.** Out of Washington National on 17 December NER12 was pushed back
to 105 metres from the centreline of 15/33 and taxied to 19, across it: "taxi to
runway one niner via Kilo, Sierra, follow the E75L, hold short of runway one niner."
Nobody said "hold short of runway one five", and the pilot crossed it with no
clearance. UAL2317, sent along the same nodes from a stand further out, was told to
hold short of 15.

**Why.** A hold line is not one to stop at when the aircraft is coming off that
runway (G44). That was decided by distance alone: every place the route had passed
was inside 120 metres of the runway. A push that ends that close to a runway looks
the same as an arrival turning off it.

**Standard.** FAA JO 7110.65 3-7-2: a taxi clearance does not authorize crossing any
runway, and a runway the route crosses needs a specific clearance.

**What changed** (`route.go`, `entersFrom`). A line the route goes on from to the
pavement is one to stop at, however near the route began. An aircraft already
standing at the line and sent over its runway is held there too; the line a route
starts on was never looked at before. A route that goes away from the runway first is
still not held where it starts, so G44 and the Ottawa route along 14/32 are as they
were.

**Tests.** `hold_short_started_near_internal_test.go`, on the Washington diagram.

## G94: a departure long gone kept its taxi route

**What happened.** Flying the timetable out of Ottawa on 24 December, JZA869 asked to
push and was told to hold position for traffic on Bravo. The traffic was POE2208,
which took off about two minutes later. JZA869 was held for nine minutes, while
another flight asked after it and was pushed first.

**Why.** A route is given back as Ground sees the aircraft past it, and Ground looked
only at aircraft on its own channel. One on Tower's, crossing a runway or gone, kept
every place it had not been seen past until the reservation lapsed after 15 minutes.

**What changed** (`observe.go`, `watchPavementAway`). Ground gives back what is behind
an aircraft Tower has, and all of it once a departure is in the air. It still says
nothing to an aircraft that is not on its channel.

**Tests.** `TestPavementGoesBackWhileTowerCrossesTheAircraft`,
`TestADepartureInTheAirHoldsNoPavement`.

## G95: stopped short of a runway, and never told to go on

**What happened.** Also out of Ottawa, POE2208 took a wrong turn toward 14 and was told
"hold position. Hold short of runway one four." The new route that follows was still
waiting for the channel when it was dropped as stale. By then the aircraft was back
beside its route, so Ground had nothing to correct. It stood there until the run ended.

**Why.** The stop was remembered only as the runway it was about, and coming back onto
the route cleared that. Nothing recorded that the pilot had been told to hold.

**What changed** (`route_watch.go`, `RouteWatch.HeldSince`). A stop is remembered until
the aircraft is given a taxi, is told to go on, or has gone on by itself. One standing
on its route is told "continue taxi". One standing off it is given its new route
again if the first was not heard.

**Tests.** `TestAnAircraftStoppedAndBackOnItsRouteIsSentOn`,
`TestAStoppedAircraftWhoseCorrectionIsNotHeardIsGivenItAgain`.

## G96: two aircraft pushed nose to nose

**What happened.** Flying the timetable out of Atlanta on 25 December, DAL1704 was
pushed onto the lane between two concourses facing south, and EDV4644, 350 m further
south, was pushed facing north. Each asked for taxi and was held for the other.
DAL1704 was given another route ten minutes later but could not turn onto it. Both were
still there over half an hour later, with SKW3904 and DAL380 pushed in between them.

**Why.** A push reserves its own pavement and the junction it faces. The two had other
junctions between them, so neither push refused the other, though each one's way to the
runway ran through the other's nose.

**What changed** (`pushback.go`, `nosesAlong`). Before choosing which way a push faces,
Ground looks along the route to the runway for an aircraft within 500 m that was pushed
to face the other way. The push then faces another way out. Where there is none, it is
held until the other has taxied.

**Tests.** `TestAPushFacesAwayFromAnAircraftAlreadyPushedIntoTheLane`,
`TestAPushWithOneWayOutWaitsForTheAircraftFacingIt`.

## G97: two aircraft pushed onto the same spot

**What happened.** Flying the timetable at O'Hare on 25 December, SKW3841 at H9 and
ACA500 at K10 were approved to push two seconds apart. Both stands push back onto the
same point of the taxiway, and both aircraft were pushed onto it. Each then asked for
taxi and was told to hold for the other.

**Why.** Two routes that join at a point and leave it the same way are a merge, and the
surface authority grants both, because one taxis on behind the other. Two pushes from
different stands onto one point looked the same. But a pushed aircraft stops there.

**What changed** (`pushback.go`, `pushStops`). A push also holds each point it goes over
or ends on against every other push. The second is held until the first has its taxi
and has moved off. Taxiing aircraft do not contend for it, so no taxi is refused that
was granted before.

**Tests.** `TestTwoStandsAreNotPushedOntoOneSpot`.

## G98: a way out refused for the aircraft further along it (#1534)

**What happened.** Flying the timetable at O'Hare on 25 December, AAL2896 on Uniform and
UAL2610 and AAL2285 on Golf each stood on the other's way to its runway. AAL2896 was held
for 110 minutes. Aircraft that pushed back later were held for those, and take-offs went
from about ten every ten minutes to less than one.

**Why.** After a minute or two a held taxi is planned again round what stands in the way.
That went round everything within 300 m, but a route is refused for a stopped aircraft up
to 800 m away. AAL2896 had a way out only 3 percent longer than its first, and it was
refused for UAL1511, 318 m off, which the new route had not been asked to avoid.

**What changed** (`standoff.go`, `refusing`). The new route goes round the aircraft that
refuses it, and then round the one that refuses that route, up to six. Only if that finds
nothing does it go round everything near by as before. On the recorded positions at
minute 70, with no other pavement reserved, five of seven held aircraft are given a route
where one was before. The other two are behind aircraft that then leave.

A route round traffic also no longer ends at another entry when the full-length ones are
blocked (`route.go`). It could end at the far end of the runway, which is meant for a field
where nothing else is connected.

**Left as it is.** Nothing limits how much longer the new route is: UAL751's, measured
on the same positions, is 4.8 km against 2.1. A route refused because its pavement is reserved is not helped (#1398).

**Tests.** `TestAHeldDepartureIsRoutedRoundAnAircraftFurtherAlongTheWayOut`. Not verified in
the simulator.

## G99: a pushed aircraft lost its pavement while it stood on it

**What happened.** Simulated O'Hare, 25 December 2026. RPA4393 pushed back and was held for its
taxi. A push's pavement was held for fifteen minutes from the approval and never renewed. When it
lapsed, ENY3575 was told to follow RPA4393 and given the pavement ahead of it. RPA4393 was then
refused a route because ENY3575 held it, and ENY3575 stood behind RPA4393, for the rest of the run.

**What changed** (`renewPushback`). The pavement of a push is renewed while the aircraft waits for
its taxi, as a taxi route is while its aircraft is on it.

**Test.** `TestAPushedAircraftKeepsItsPavementWhileItWaitsForItsTaxi`. Not verified in the simulator.

## G100: "continue taxi" that was never heard was not said again

**What happened.** Simulated Denver, 25 December 2026. SWA1840 was held behind another aircraft,
then told to continue. The call was not delivered: the simulator had stalled and the cockpit was
not listening. Ground had ended the hold when it decided to say so, so nothing said it again, and a
queue built up behind.

**What changed** (`handleDelivery`). A "continue taxi" the cockpit reports unheard puts the hold
back as already read back, and the next report with room ahead says it again.

**Test.** `TestContinueTaxiThatWasNotHeardIsSaidAgain`. Not verified in the simulator.

## G101: a taxi held for a stream coming the other way (#1506)

**What happened.** Flying the timetable at Los Angeles on 25 December, a departure at the
east end of Charlie asked to taxi to 24L and was held almost ten minutes, while three
departures for 25R came along Charlie the other way. One of them got its route after the
held aircraft had asked.

**Why.** Each route was the shortest, so aircraft going opposite ways were sent along
whichever of two parallel taxiways was nearer. A route is reserved for its whole length,
and the first to reserve one kept everybody opposite off it.

**What changed** (`direction.go`), as decided on the issue. Two named taxiways side by side
along a runway are preferred one way each. No file publishes which way, so it is taken from
the field's runway in use: the one beside the runway goes to the departure threshold, and
the one outside it goes the way the runway is used. At Los Angeles in west flow that is
Bravo and Echo east, Charlie and Delta west. A taxiway has one direction along the whole of
a runway, and all of them turn round with the field.

It is a preference. A metre against the direction counts as one and a half, so a route still
goes against it where the way round is much further, and no request is refused for it. The
push faces the way the taxi will go.

**Measured** on the global scenery, over a sample of routes from stands to the departure
runways and from the arrival runways to stands. Opposed is the share of the distance taxied
that meets another of the routes going the other way.

| Field, runway | Opposed before | After | Longest detour |
| --- | --- | --- | --- |
| Los Angeles, 25R | 35% | 21% | 191 m |
| Los Angeles, 07L | 34% | 21% | 181 m |
| Atlanta, 08R | 33% | 17% | 147 m |
| Atlanta, 26L | 16% | 16% | 234 m |
| Dallas/Fort Worth, 17R | 22% | 19% | 242 m |
| O'Hare, 28R | 27% | 26% | 293 m |
| San Francisco, 28R | 33% | 30% | 161 m |
| Heathrow, 27L | 6% | 7% | 201 m |

**Left as it is.** The direction is a convention and not what each field publishes, so it can
differ from a field's own. Routes still meet on the connectors and where there is no second
taxiway, and a held aircraft still has no place in line.

**Tests.** `TestParallelTaxiwaysAreWorkedOneWayEach`,
`TestDeparturesForTwoRunwaysDoNotMeetOnOneTaxiway`, `TestATaxiKeepsToTheTaxiwaysDirection`.
Not verified in the simulator.

## G102: "contact Tower" that was never heard was not said again

**What happened.** Simulated O'Hare, 25 December 2026. JIA5580 and ENY3575 were sent to Tower. The
simulation was behind at the time, and neither cockpit was given the call. Ground had recorded both as
Tower's, so nobody spoke to them again. JIA5580 stood at the runway for an hour with every departure
for 28R behind it.

**What changed** (`repeatHandoff`). An aircraft sent to Tower, for a departure or a crossing, and
still on Ground's frequency a minute later is told again, twice at most, as Center does.

**Test.** `TestAnAircraftThatNeverCallsTowerIsToldAgain`. Not verified in the simulator.

## G103: a push that ended near its stand was never over

**What happened.** Simulated O'Hare, 25 December 2026, in two runs. LYM5745 was pushed off Gate F12
and stopped 30 metres from it. Ground took an aircraft within 40 metres of its stand to be waiting for
the tug, so it never expected the taxi request, and the aircraft blocked the alley for the rest of the run.

**What changed** (`pushing`, `PushbackApproval.From`). The approval records where the aircraft was. The
push has begun once it is 10 metres from there.

**Test.** `TestAPushThatEndsNearItsStandIsOver`. Not verified in the simulator.

## G104: a repeated "contact Tower" that played after the aircraft had come back

**What happened.** Simulated O'Hare, 25 December 2026, flying G102. ENY3918 was sent to Tower to cross 28R.
The call was waiting for the channel when the repeat was decided a minute later. The pilot heard the first,
crossed, and came back to Ground, where the repeat was said 88 seconds after it was decided. It went back
to the first Tower's frequency, missed its handoff to the other, and stood in the line for 22L for an hour.

**What changed.** The minute starts when the pilot heard the call (`handoffSettled`). One that was not heard
is said again at once, and one nobody has reported on stops another for four minutes. A repeat that has
waited 30 seconds for the channel is not said, and does not count toward the two.

**Test.** `TestAnAircraftThatNeverCallsTowerIsToldAgain`. Not verified in the simulator.

## G105: a push approved, and then told to hold

**What happened.** Simulated O'Hare, 25 December 2026. UAL723 asked to push off Gate M24 and was
held for AAL1424 passing behind it. A position report from 2.6 seconds before the request was
handled after it, found the way clear and approved the push. The pilot heard "push back approved"
and then, 11 seconds later, "hold position, traffic, expect pushback". The tug stopped 14 metres
off the gate. Ground had the push down as approved and still going, so it said nothing more and
kept the pavement for the 45 minutes left in the run. AAL809 was refused its taxi for that
pavement, SKW5593 and UAL1017 were held for AAL809, and SKW6213 for UAL1017.

**Why.** Transmissions on a channel are said in the order of what prompted them, not of when they
were decided. An approval prompted by a report older than the request goes ahead of the hold.

**What changed** (`resumeHeldPushback`). A held push is not approved on a report from before the
hold. The next report, about two seconds later, approves it if the way is still clear.

**Left as it is.** A held taxi is resumed the same way and could be said out of order too. In four
recorded runs at O'Hare it was not.

**Test.** `TestAHeldPushIsNotApprovedByAReportFromBeforeTheHold`. Not verified in the simulator.

## G106: departures stood for hours because of pavement nobody was near

**What happened.** Simulated O'Hare, 25 December 2026, three hours. RPA4393 was pushed back at Terminal 5
at minute 2 and asked to taxi to 28R at minute 9. It was held for 105 minutes, UAL723 and AAL1792 beside
it for 85 and 65, and a dozen others for an hour or more, at their gates and on the taxiways.

**Why.** RPA4393's way to 28R is down Victor and over to the line on Victor six. Departures for 22L from
the main terminals come the other way over the same 250 metres, after crossing the end of 28R. Each had
its whole route reserved from its gate, so that piece was held by aircraft over a kilometre off and by those
stopped at the line for 28R, and before one had passed there was always another.

The pushes held longest were not held by the routes of taxiing aircraft, as #1398 says of Los Angeles.
Rebuilt minute by minute from the recording, what they needed was held by an aircraft already pushed back and
standing on it, itself waiting for a taxi:

| Held | By | Which was held by |
| --- | --- | --- |
| AAL1682 at 104B, ENY3575 on the lane | RPA4393 | the 22L stream past 28R |
| UAL2495, UAL2787, UAL2145 at Terminal 5 | ENY3575 | RPA4393 |
| UAL723 on Victor five | AAL1792 and the stream | the 22L stream past 28R |
| UAL729, AAL3198, ENY3798, RPA4717 at the K gates | SKW5593 | UAL535, then UAL723 and AAL1792 |
| ENY3550 at B21, ENY3420 | UAL1094 | UAL723 and AAL1792, and traffic on Bravo |

**What changed** (`onward.go`). A route over a runway holds its pavement as far as the line it is held short
at. The rest is taken when the aircraft is at the line, before it is offered to Tower. If it is not free the
aircraft waits there, as it was told to, and is offered as soon as it is.

**Why two aircraft cannot be left facing each other.**

- To take any pavement, all that is left of the route has to be free, although only the first piece is kept.
  An aircraft at its line can then wait only for one that took its pavement later than it did itself. That
  cannot go round in a circle, so neither two aircraft nor any ring of them wait for each other.
- The rest is taken before the offer and not when Tower clears the crossing. Ground is not told of the
  clearance, and an aircraft refused after it would stop on or just past the runway.
- The pavement past the crossing is marked, and nobody is pushed back onto it (since G181, only one whose whole way out is free). An aircraft there could have no
  way out but over the same crossing. No push in this recording was near any.
- The way on is renewed while Tower has the aircraft. Before, it lapsed after fifteen
  minutes; AAL2896 waited ten.

**Not done.** Holding only the next few hundred metres of a route with no runway to stop at was left out. Two
aircraft could each be given their piece of one taxiway and meet where neither can turn off.

**Measured** on the recording's positions, minute by minute, taking away each aircraft a few minutes after it
would have gone. It is an estimate: the aircraft that go would be somewhere else.

| Flight | Held in the same estimate before | After |
| --- | --- | --- |
| RPA4393 | 79 min | 12 min |
| ENY3575 | 73 min | 6 min |
| UAL2495 | 75 min | 8 min |
| UAL2787 | 67 min | 1 min |
| UAL723 | 83 min | 30 min |
| AAL1792 | 39 min | 4 min |
| SKW5593 | 62 min | 24 min |
| UAL729, AAL3198 | 68 min | 30 min |

UAL1094 is not in the estimate. From minute 86 to 101 only UAL723 and AAL1792 refused it, and both would have
gone.

**Left as it is.** The jam round Terminals 1 and 2 after minute 126 is another fault: ENY3695, AAL1328 and
SKW4996 stood pushed back in each other's way with no crossing between them, and RPA4757, AAL1670, RPA3581,
FFT3241 and others waited for those. Nobody has a place in line: a stream from Terminal 5 could now keep
an aircraft for 22L waiting at the line, though far fewer go that way. An aircraft waiting for Tower at the line
still holds the way on.

**Tests.** `TestAnAircraftWaitingToCrossDoesNotHoldThePavementPastTheRunway` on the recorded positions,
`TestTwoAircraftAreNotSentHeadOnOverACrossing`, `TestARouteIsRefusedForAnAircraftComingPastTheCrossing`,
`TestNobodyIsPushedOntoThePavementPastACrossing`. Not verified in the simulator.

## G107: departures faced away from the runway, and into each other (#1534)

**What happened.** Simulated O'Hare, 25 December 2026. Between concourses B and C of Terminal 1 four aircraft
for 27L were pushed back in 40 seconds, and all of them were still there when the run ended 48 minutes later.

| Aircraft | Gate | Pushed to face | Asked to taxi | Held for |
| --- | --- | --- | --- | --- |
| UAL436 | B12 | north | first | SKW4996's push |
| UAL2802 | B8 | south | fourth | SKW4996 |
| ENY3634 | E10 | north | second | UAL2802 |
| SKW4996 | B18 | south, down the same lane | third | UAL2802, then UAL436 |

UAL436 and SKW4996 blocked each other. The way to 27L is north out of the lane and east on Golf, past B18. EDV5029
at B20 never pushed, and UAL1486, UAL2773, ENY3591, UAL2249 and AAL2917 were held behind them. In the run before,
SKW4996 was pushed south from the same gate, against ENY3695 coming north.

It is not the jam at 28R. The way to 27L was open: AAL1652, pushed from the next gate, taxied past them and left.

**Why.** Ground faced a push the way its route leaves, but only looked within a right angle of the way the aircraft was
pushed. Most lead-ins do not meet the taxiway square. From B18 the way east is 103 degrees off, so Ground chose the other
one, which goes round every terminal. A tug turns the nose less to face east, not more: the aircraft was nose in to
its stand. The check on noses (G96) then saw UAL436, found a way round it by the C side of the
lane, and approved the push. It asked whether SKW4996 could get out past UAL436 and not the reverse.

**What changed.** A push may face up to 135 degrees from the way it was pushed (`pushTurnDeg`).

**Measured.** At O'Hare 40 to 43 of 348 stands faced the long way, depending on the runway, by 400 to 630 metres on
average and 3.6 km at most. At Los Angeles it was 33 or 34 of 326. No stand looked at needs more than 135 degrees. Of
the pushes approved in the two recordings, 26 of 134 and 25 of 120 now face another way.

Flown again from the approvals in the recording, with everybody else where they were recorded, the four are in each
other's way for about half an hour with the old code. With this change all four have a taxi within four minutes of the last
push. The same for the 12 pushes at Terminals 1 and 2 late in the run before, measured
with the marks below as well, shows no gain: neither jams, and the mean
wait at the gate is 94 seconds against 69. That recording is poor evidence, as the console had old positions by then.

The recorded push requests of both runs were also put through Ground from the start, in a simple model of the taxiing,
six times each with the times varied and in half of them the traffic a quarter heavier:

| | Before | Facing only | Facing and marks |
| --- | --- | --- | --- |
| Pushes | 1638 | 1636 | 1636 |
| Held at all | 1359 | 1347 | 1352 |
| Mean wait at the gate | 110 s | 104 s | 106 s |
| Over 5 minutes | 173 | 175 | 172 |
| Over 15 minutes | 49 | 40 | 40 |
| Longest | 43 min | 65 min | 70 min |

The model did not jam with the old code either, so it shows what the change costs and not what it cures. The two pushes
missing are two flights the model had at one gate. The 65 minutes was for AAL2896, pushed for 22L and kept off Bravo by
the stream for 27L.

**Tried and left out.** A push also marked the first 500 metres of its way out until its aircraft had a taxi, and
nobody was pushed across a mark. In the recorded standoff the facing cured everything and the marks nothing, no
recorded push needed one, and an aircraft stuck behind a stream (#1398) then kept others at their gates as well.

**Left as it is.** The check on noses still does not ask whether the aircraft already there can get out past the new
one. A pushed aircraft whose way is reserved by a stream still has no place in line (#1398). Nothing undoes a standoff
that has formed.

**Tests.** `push_facing_test.go`, on the recorded positions. Not verified in the simulator.

## G109: handed to Tower beside a hold line the route only goes past

**What happened.** Simulated O'Hare, 25 December 2026, minute 13.5. SKW553U was taxiing to 27L by Golf and Papa Papa
and was told "hold position, E170 ahead". 22 seconds later Ground handed it to Tower as a departure, 1,390 metres before
the end of its route. ENY3453 taxied on, but the "continue taxi" that follows was never said, because an aircraft with
Tower is not Ground's to move. Tower waited for it to reach the end. It stood there for the 166 minutes left of the run,
with seven others behind it.

**Why.** A stopped aircraft within 150 metres of a hold line for its runway has arrived. G53 left out the lines off
its route, and counted every line on it. Golf goes past one of 27L's, 110 metres from where SKW553U stopped.

**What changed** (`goesPast` in `observe.go`). For a departure on its route, a hold line does not count when the route
only goes past it. It still counts when
- it is the line the route ends at, which for an intersection departure is the one at the intersection;
- the aircraft is within 300 metres of that line;
- the route goes on from it onto the runway or to the other side, even round the end. The aircraft holds short there,
  and only Tower can take it on.

An aircraft that has left its route, a crossing of another runway, and a pilot who reports holding short are decided as
before. An aircraft stopped in a long line stays with Ground until it has moved up to within 150 metres of the end.

**Checked.** The diagrams of 14 airports, O'Hare, Los Angeles and Ottawa among them, with a route from the stands to each
runway end: wherever the console's own pilot stops, the aircraft is still handed over. Counting only the lines the
route goes onto the pavement from would have left some at Dallas and Minneapolis that go round the end of the runway.

In 29 recordings at O'Hare, Los Angeles and Ottawa, 1,084 handoffs for departure were decided again. 13 change.
SKW553U's would come about three minutes later, at the end. The other 12 are at Los Angeles, where Bravo goes past a line for
25R 2,060 metres before the end. The pilot of those days stopped at it (#1529). In the recording made since, three of the
four flights take that way, and go on to the end before they are handed over.

**Left as it is.** An aircraft held for traffic near the end, or at a runway it has to cross, is still handed to Tower
while it is held.

**Tests.** `arrival_route_test.go`. Not verified in the simulator.

## G112: a new route given at the hold line, and never offered to Tower

**What happened.** Simulated O'Hare, 25 December 2026. UAL1793 landed on 27C and was sent back over it on Foxtrot
Foxtrot. It stopped at the line at minute 53, held for traffic on the other side. At minute 60 Ground gave it
a new route from there, "hold short of runway two seven center", which it read back. It was never sent to Tower, and
was still at the line when the run ended at minute 180.

| Aircraft | Stood from | Why |
| --- | --- | --- |
| UAL1793 | minute 53 | at the line, with Ground, never offered to Tower |
| UAL1181 | minute 53 | with Tower, held as the second in the line for the crossing |
| SKW6198 | minute 68 | behind it, the same |
| UAL2070 | minute 90 | behind them |

**Why.** Ground offers an aircraft to Tower when it stops at a hold line on its route. The place a route begins
did not count, because an aircraft that turns back from a line, or has just come off the runway over one, has that
line behind it. The new route began at the line UAL1793 was standing at. The first route, from Echo, had it further
on, and an aircraft on such a route is offered. A pilot who calls holding short is offered either way.

**What changed.** The line a route begins at counts when the route goes over the runway from there
(`crossesFromStart`). That is the test that already made it the line to hold short of.

**Safe because** it only makes the offer. Tower still decides the crossing, with the checks it makes for everybody,
and nothing is said to the pilot until Tower has accepted. A line the route leads away from still does not count.

**Not the same.** ENY3960 and ENY4023, held about 90 minutes in the run before, were at 28R on November. They were
behind SKW5825, a departure at the next entry whose place on the runway was held for UAL751, itself further back.
That is Tower's order for departures.

**Tests.** `TestAnAircraftWhoseRouteBeginsAtTheLineIsOfferedForTheCrossing` on the recorded position, and
`TestAnArrivalIsNotOfferedAtTheLineItCameOffTheRunwayOver`. Not verified in the simulator.

## G108: told to give way to the aircraft behind it

**What happened.** Simulated O'Hare, 25 December 2026. Three arrivals on 27C came off on Echo two, one behind another.

| Aircraft | Where | What held it |
| --- | --- | --- |
| RPA3653 | the hold line, from minute 86 | nothing from Ground: see below |
| SKW4991 | 65 metres behind it, from minute 89 | RPA3653, and from minute 94 "hold position" for UAL2465 |
| UAL2465 | 65 metres behind that, from minute 94 | SKW4991 |

UAL2465 stood 31 metres from the centreline of a runway 61 metres wide, with its tail on it. Tower kept the runway for
it, rightly. For the 86 minutes left 26 arrivals called for 27C, and none was cleared to land.

**Why.** An arrival gives way to an aircraft standing on its route. What is left of a route begins at a place behind the
aircraft, so UAL2465 counted as standing on SKW4991's. It was still with Tower and had no route, so it did not
count as a queue either. SKW4991 could not go until UAL2465 did, and UAL2465 was waiting for SKW4991.

**What changed.** An arrival does not give way to a stopped aircraft that it has already passed: one behind its tail
that is not near any of the route still to go (`behindOnRoute`).

**Safe because** both have to be true. One anywhere on the way ahead still stops it, also round a corner, and so does
one behind an aircraft that faces the wrong way and has to turn round. A moving aircraft is judged as before.

**This alone would not have cleared the exit.** RPA3653 stood first and had been told to continue. The simulated pilot
stopped at the wrong line. Its route began at the hold line it had just come off the runway over, n391, and crossed 27C
later on Foxtrot Foxtrot, at n411. "Hold short of runway two seven center" is about n411, but `Places.HoldShort` in
`internal/navdata` takes the first of two lines equally near the route, which is n391. That is outside Ground, and is
left for a decision.

**Tests.** `TestAnArrivalDoesNotGiveWayToTheAircraftBehindIt`, on the recorded positions. Not verified in the simulator.

## G110: "hold position" and "continue taxi" said minutes after both were pointless

**What happened.** Simulated O'Hare, 25 December 2026, with the Ground channels jammed. AAL463 was told to hold at
22:57:03, to continue at :05, to hold at :07 and to continue at :11, and heard the four at 23:04:05, :16, :26 and :36.
Of 234 holds behind traffic or short of a stand, the way had cleared before 133 were said. Aircraft waited 556
aircraft-minutes for a "continue taxi" already decided.

**Why.** Each was put in line for the channel on its own. Nothing asked whether the one before had been said.

**What changed** (`hold_heard.go`). After a "hold position" for traffic ahead, or short of the stand, Ground says nothing
more about it until the pilot has heard it. Then it says one "continue taxi", if the way is clear.

- The "continue taxi" takes the place in line it has been owed since the way cleared, and never goes ahead of anything
  said to that aircraft since.
- Traffic that appears meanwhile needs no words: the hold on its way stops the aircraft for that as well.
- A hold reported not heard is said again if the aircraft is still closing. If the way is clear it is sent on once.
- Word that never comes is waited for four minutes, as for "contact Tower" (G104). Nothing in this package can tell a
  call still in line from a lost result. The "continue taxi" said then is behind the hold if that is still in line.
- An arrival giving way takes its pavement back as soon as the way clears, not when it is told to go on, because one that
  has not heard the hold is still rolling.

**Estimated** by putting the recorded calls through a model of the channel. The model waits longer than the recording
did, so only the difference means anything.

| Ground channel | Wait before, median and 95th percentile | After |
| --- | --- | --- |
| 121.675 | 311 s, 855 s | 129 s, 500 s |
| 121.75 | 227 s, 490 s | 123 s, 286 s |
| 121.9 | 145 s, 576 s | 30 s, 332 s |

123 calls fewer, about 25 minutes of channel. On the quieter flight before, 4 calls fewer.

**Left as it is.** The hold itself is still said when its reason has gone: taking back a call in line needs a change to
the contract and to transmission. An aircraft off its route is not given a new one while a hold is on its way to it,
though one heading for a runway is still stopped at once. A runway alert does not stop a "continue taxi" owed
for traffic from being said after it, as before.

**Tests.** `hold_heard_test.go`. Not verified in the simulator.

## G111: stopped, sent on, and stopped again seconds later

**What happened.** Simulated O'Hare, 25 December 2026. Of 204 aircraft held for traffic and sent on, 82 were sent on within
ten seconds of being stopped, and 34 were stopped again within ten seconds of being sent on.

**Why.** An aircraft is held under 120 metres and sent on at 250, but the 250 was seldom what ended a hold. One report
on which nobody counted as ahead ended it as well:

| What ended the hold | All | Within ten seconds |
| --- | --- | --- |
| The aircraft ahead was out of the 45 degrees that count | 85 | 43 |
| The gap reached 250 metres | 53 | 4 |
| The lane an arrival gave way at was clear | 44 | 32 |
| The aircraft ahead was off the route | 11 | 1 |
| It was more than 500 metres off | 5 | 0 |
| Its report was old, or it had gone | 5 | 1 |
| Not settled by the recording | 1 | 1 |

An aircraft turning ahead is out of the 45 degrees for a few seconds and then in them again.

**What changed** (`way_clear.go`). The way has to have been clear for ten seconds before "continue taxi".

- An old report never counts as clear. It keeps a hold for two minutes, as long as surveillance keeps the aircraft, so a
  hold cannot last for one that has gone (G84). As before, it never begins a hold.
- An old report of an aircraft already passed keeps nothing, whichever way it was last moving (G108).
- Neither distance changed.

**Why ten seconds.** From the recorded decisions, and at most this long extra for each aircraft sent on:

| Seconds | Pairs saved, of 204 | Extra time held | For each pair |
| --- | --- | --- | --- |
| 4 | 12 | 13 min | 64 s |
| 6 | 19 | 19 min | 58 s |
| 8 | 26 | 24 min | 55 s |
| 10 | 34 | 28 min | 50 s |
| 15 | 45 | 40 min | 53 s |
| 20 | 52 | 51 min | 58 s |

A pair takes about 25 seconds of a channel on which everybody else is waiting. Past ten seconds the holds saved are mostly
new ones. In a model of the channel the median wait goes from 311 to 238 seconds on 121.675, from 227 to 154 on 121.75
and from 145 to 53 on 121.9. On the quieter flight before, 4 pairs of 68 are saved.

**Why two aircraft cannot be left waiting for each other.** The ten seconds count what the picture shows and not what the
other aircraft was told. Two that have stopped do not move in the picture, so a way that is clear stays clear and both are
sent on ten seconds later. Traffic that comes back does not restart the wait to be routed round it (`breakHeadOn`).
Walked through the recorded positions, two aircraft are held for each other 5 times without the change, for 8 seconds
at most, and 9 times with it, for 18 at most. The standoffs of G105 to G107 were of pushes and of taxis not yet given,
which this does not touch.

**Tests.** `way_clear_test.go`. Not verified in the simulator.

## G113: over a runway without a clearance, on a route given by Ground

**What happened.** Simulated O'Hare, 25 December 2026. Two arrivals were sent to a hangar over 27L on Foxtrot Foxtrot,
round on Golf, back over 27L on Sierra Sierra, and over 27C on Victor Victor.

| Aircraft | 27L | 27L again | 27C |
| --- | --- | --- | --- |
| RPA3690 | cleared by Tower, minute 70 | not cleared, minute 72.0 | not cleared, minute 73.8 |
| UAL2771 | cleared by Tower, minute 78 | not cleared, minute 79.4 | not cleared, minute 81.2 |

UAL529 was cleared to land on 27C. Tower sent it around at minute 81.1, 5 kilometres from UAL2771 and about 370 feet up.
In this run and an earlier one, no other aircraft taxied onto a runway without a clearance.

**Why.** There were two causes.

- The next hold short after a crossing was looked for at another runway only. The hold lines of the runway just crossed
  were passed over, since a diagram has one on each side. So nobody was told about the second time over 27L.
- "Hold short of runway two seven center" was decided when Tower gave the aircraft back, and said when the pilot called.
  UAL2771 called two minutes later. An aircraft does not stop after a crossing, and it was at the line half a minute
  after that.

**What changed.** Every hold short is given with the route: "hold short of runway two seven left, hold short of runway
two seven left again, hold short of runway two seven center" (FAA JO 7110.65 3-7-2 a). Each is a place on the route
(`crossingLines`), so a runway met twice is held short of twice, and is offered to Tower each time at its own line. The
aircraft is not offered for the first crossing until the pilot has read the route back with its hold shorts. One
standing there is asked again every two minutes. After a crossing the rest of them are said again, and nothing depends
on that being heard in time.

"Continue taxi" after a hold for traffic now names the hold short still in force: "continue taxi, hold short of runway
two seven left." It can wait for the channel until the aircraft is at the line, where the bare words could be taken as
leave to cross. A hold for traffic also ends when Tower gives the aircraft back from a crossing. It was kept before, and
the aircraft then heard a "continue taxi" for a hold it had long left.

The simulated pilot stops at each line too. A runway named again in the taxi is the next time over it
(`Places.HoldShort`), and "cross runway" lets it past the next line only where that is a line of the runway named.

**Safe because** it only adds stops. The first hold short of a route is the one it was, on every recorded route. An
aircraft coming off a runway that it holds short of next is not told to hold position until it points at it again.

**Who hears it.** Of 566 different recorded routes 26 go over more than one runway, and those get the longer words.

**Going there and back.** A route takes the way with the fewest crossings that does not turn the aircraft round. Both
aircraft had stopped past Echo pointing south, and there was no other way on from there. The same is true of the other
recorded routes that cross one runway twice.

**Left as it is.** A runway with no hold line drawn where the route goes over it is still not held short of. That is 4
of the 566: Sioux Falls 15/33, Bagotville 11/29, Montreal 10/28, and Los Angeles 24L for an aircraft placed just past
the line. None of the four is a missing line (#1589). The first two are crossed where they meet another runway, which the
aircraft is held short of; 10/28 is closed and is a taxiway now; the last has its line, behind the aircraft. Lines that are
missing elsewhere are added when the airport data is read (docs/development/navdata.md).

**Tests.** `every_crossing_held_test.go`, on the recorded route, `flown_there_and_back_test.go`, where the simulated
pilot flies it, and `TestARunwayLeftOutOfAReadbackIsSeen`. Not verified
in the simulator.

## G115: "verify taxi instructions" said after the readback

**What happened.** Simulated O'Hare, 25 December 2026, two flights together:

| | O'Hare before minute 72 | after it, when calls reached the cockpit late |
| --- | --- | --- |
| Reminders said | 36 | 97 |
| After the pilot had read back | 16 | 65 |

Those 81 took 909 seconds of the channel. A reminder is a whole taxi instruction, eleven seconds on average.

**Why.** A reminder waited in line like any other call, and nothing looked again when it was reached. The second was decided
while the first was still in line.

**What changed** (`reminder.go`). What Departure does since P63, without its marker:
- A reminder may be said for ten seconds after it was decided. One reached later is dropped, and Ground looks again at
  once. A pilot who has read back hears nothing. Nor does one whose instruction was replaced, or that is Tower's by now. One who has not
  is reminded, from the first reminder's place in line.
- One in line at a time. The next window opens when it has been said, and one that was dropped does not count toward the
  two.
- A pilot who is answering just then is waited for, as before.
- With no word of a reminder for four minutes, the next is decided without it.
- An aircraft standing at the first of several runways is asked for its hold shorts without a limit (G113). One of those
  dropped unsaid is said again even where the two reminders of the clock are spent.
- A pilot who asks for the crossing and still owes the hold shorts is asked at once, in the place of a reminder already in
  line.

**When things happen**, from the pilot hearing the words (H), with a reminder that takes five seconds to say:

| | Free channel, before and now | Calls wait 60 s, before | Calls wait 60 s, now |
| --- | --- | --- | --- |
| First reminder decided | H + 20 s | H + 20 s | H + 20 s |
| First reminder said | H + 20 s | H + 80 s, read back or not | from H + 80 s, if still owed |
| Second reminder decided | H + 45 s | H + 45 s | from H + 105 s |
| Second reminder said | H + 45 s | H + 105 s, read back or not | from H + 165 s, if still owed |

After two, nothing follows: the hold short stands either way. At the first of several runways the asking goes on every two
minutes, as before, but not while one is in line.

**Checked against the recordings.** Of the 81 said after the readback, 79 were reached more than ten seconds after they were
decided, and would not have been said.

**Left as it is.** A readback made within the ten seconds, or in the moments the reminder is on its way to the cockpit, can
still be followed by it.
An aircraft at the first of several runways whose reminder is lost without a result is asked again after four minutes, where
it was two.

**Tests.** `reminder_test.go`. Not verified in the simulator.

## G114: Ground remembered a finished handoff

**What happened.** Found by the dead-end exploration, not in a flight. The arrival's taxi in used to be searched to the
end in 167,005 states. Since G102 it was not finished at five million. Ground kept when it had said "contact Tower", for
which runway and how often, for as long as the aircraft was away. The four minutes of G104 could also run out while a
pilot was on Tower's channel, so one who came back by themselves could still be sent to Tower again.

**What changed** (`forgetHandoff`). Ground forgets the call as soon as it can lead to no other:
- the pilot is seen on the Tower channel they were sent to (`reachedTower`). Another channel does not count;
- the aircraft is Ground's again: Tower gave it back, or it has a new taxi;
- the taxi is over;
- the last repeat has a result, unless that says it was never said.

That Tower has the aircraft is still remembered. A pilot who never switched is told again exactly as before.

When Ground last asked for the hold shorts (`AskedAt`, G113) is now kept only while they are owed. If the pilot takes
another way that goes over several runways and has not read those hold shorts back, the two minutes before Ground asks
start when it takes up that way. They started at the last time it asked.

**Tests.** `TestAPilotWhoHasBeenToTowerIsNotToldAgain` and the three after it in `completes_test.go`, and
`TestAnAircraftIsNotOfferedForTheFirstCrossingUntilItHasReadBackTheRest`. Not verified in the simulator.

## G116: a renewed route took back pavement already passed

**What happened.** Simulated O'Hare, 26 December 2026. AAL947, on its way to 27L, stopped on A16 at minute 91.5 behind a
junction (the reason is another fault). From minute 94.5 it took back, every five minutes, the lane by the K and L gates 250
metres behind it. AAL2828, SKW4809, UAL2137, UAL1793 and DAL1147 waited there for their pushback until the end, 250 minutes
between them.

**Why.** A route is renewed from the place the aircraft has got to (G87), and that was only looked for within 30 metres of a
place on the route. AAL947 stood on its route, between two places 98 metres apart: 43 from one and 55 from the other. So
where it had got to was not known, and then the whole route was reserved again. Of the 398 renewals in that recording, 120 took
back passed pavement like this. In every one the aircraft was on its route, between two places.

**What changed** (`progressAlong`, `renewRoute`, `wayOn`).
- An aircraft between two places is on the segment that joins them, and has got as far as the first of them.
- One off its route, or beside two separate parts of it, has got nobody knows where. What it still holds is renewed, and
  nothing more is taken.
- One that holds nothing any more, after no console ran for a quarter of an hour, takes what is ahead of it. Off its route
  that is all of it, as before: the way ahead has to be its own.
- The same holds where pavement is taken for a crossing, or for an arrival sent on after giving way. An aircraft off its route
  is given it from the first piece it still holds.

**What did not change.** Pavement is given back only when the aircraft is seen at a place, and never because it is between
two. A pilot who took a wrong turn may cross a later part of the route and come back. An arrival that gives way between two
places therefore still keeps its pavement ahead.

**Checked against the recording.** With who held what worked out again from the events, AAL947 was the only thing in the way of
the five for 248 of the 250 minutes. With this change nothing is in their way in those minutes. The other three were behind JIA5580.

**Tests.** `passed_pavement_test.go`, with AAL947's route and positions, and `passed_pavement_internal_test.go`. Not verified in
the simulator.

## G118: waiting for ever for word of a taxi

**What happened.** Simulated O'Hare, 25 December 2026, with jammed channels: UAL1061 waited 25 minutes for its taxi and
AAL3174 13 (#1602). With no delivery result the readback clock set itself again and did nothing else. In the clean flight of 26
December (kord/22) all 2,141 things Ground said had a result, 24 of them after more than 90 seconds and the slowest after 126.

**What changed** (`result_missing.go`). What Departure does since P63. After 90 seconds without a result a marker goes in line:
a reminder already out of date, which is never said. Word that it was dropped means the line has got past the taxi. If there
is still no result one window and the length of the taxi later, it is said again as "verify taxi instructions", with its route,
from the marker's place in line. With no word of the marker for ten minutes it is said again without it.

**Why it is safe.**
- The taxi counts as heard only when one of the two has played. A late "not played" for the first does not withdraw it, nor
  give its pavement back, once the second is decided.
- It waits while a newer instruction stops the aircraft: held behind traffic, stopped short of a runway or off its route,
  alerted about a runway, being given to Tower, or in an emergency.
- The route goes with it only to an aircraft on it and more than 150 m short of its first hold line. Past there the route
  would be joined beyond the line and the hold short lost. The words still say where to hold.
- Two at most, then it is left, neither heard nor withdrawn. Nothing is said to an aircraft with Tower, and one off the channel
  is told when it is back.

**Left as it is.** "Continue taxi" and a pushback approval with no result are not said again. "Contact Ground" after a crossing
is Tower's to say again: the aircraft is on Tower's channel, where Ground may not speak to it.

**Tests.** `result_missing_test.go`, `result_missing_internal_test.go`. Not verified in the simulator.

## G117: a stop at a junction not seen, because the last segment is short

**What happened.** Simulated O'Hare, 26 December 2026. AAL947 was told to give way to RPA4583 (minute 89.5), and AAL2419 to
AAL947 (minute 90.6), at the same junction, n263 on Alpha one six. Both orders were right, and RPA4583 was through by
minute 90. From minute 91.4 AAL2419 stood 54 metres from the junction and AAL947 55, each waiting for the other, for the
88 minutes left of the run. Five others were held behind them for 33 to 79 minutes: ACA502, UAL436, SKW5890, SKW571T
and UAL2773.

**Why.** Each simulated pilot counts any aircraft within 60 metres of the junction as traffic to wait for. Ground's own way out,
a pilot who reports holding for traffic (`merge.go`), came after that flight and would not have helped. It asked for each
aircraft to be within 30 metres of the last segment before the junction. AAL2419's last segment is 21 metres long, and it
stood 49 metres from it, on the segment before. AAL2419 would have heard "stand by", and AAL947 too, since the other aircraft was
not seen to be stopped at the junction.

**What changed.** Where an aircraft stands is measured along its route, back to 75 metres before the junction (`wayIn`). The
other aircraft's route is read from the pavement it holds. The room between them is measured against all of the way each
still has to the junction, not only the last segment.

At O'Hare both now hear "hold position, traffic", and once both have read it back AAL947 hears "continue taxi, hold short of
runway two seven left". AAL2419 follows when the junction is clear.

**Safe because** every other condition is as it was: both stopped, 45 metres or more for the wingspans, nobody else at the
junction, both holds read back. A stop on the last segment is judged exactly as before. Real pilots and simulated ones are
treated the same.

**The simulated pilots** no longer need it here. Of two that stand giving way to each other at one junction, one goes by
itself (`internal/aipilot/motion/giveway.go`). A real pilot is always waited for, so with a real pilot in the pair this
entry is what gets both moving.

**Left as it is.** Two closer than 45 metres, as where taxiways join at a narrow angle, still hear "stand by". So do two giving
way at two different junctions.

**Tests.** `TestAnAircraftStoppedBeforeAShortLastSegmentIsAtTheMerge`, on the recorded positions, and
`TestAStopOffTheRouteOrInTheOthersWayIsNotSortedOut`. Not verified in the simulator.

## G120: a taxi held for reserved pavement was never sent round it (#1627)

**What happened.** Simulated O'Hare, 26 December 2026. UAL1094 stood on Golf for 22 minutes on its way to 22L. Its route by
Victor was refused for pavement that UAL441, UAL723 and then others held. A way by November was free and 314 metres longer.
UAL2610 and UAL1511 stood behind it for ten and nine minutes. Thirteen others were held like UAL1094 while there was a way round.

**Why.** After a wait Ground plans a held taxi again round the aircraft that refuse it (`rerouteHeld`). It only knew aircraft
standing on the route. Pavement held by one far off was nothing it could go round.

**What changed** (`roundReserved`). After the same wait, one to two minutes, the pavement that refused the route is closed in the
direction it is held, and the taxi planned again. What refuses the new way is closed as well, up to six times. The way
round is given only where
- it is free to its end, and reserved like any other route;
- it is at most 700 metres longer than the usual one, over no more runways, and starts the way the aircraft points;
- it passes every aircraft standing off a stand with room for both wings: 45 metres, or more where the two need it;
- nobody stands beside a junction on it who goes through that junction first. SKW5890 would have been sent to wait behind
  AAL947 and AAL2419, which never moved.

The pilot hears "traffic ahead, new route" once. The route answers the request, so it is not planned again, and the aircraft
keeps it when the usual way comes free.

**Checked against the recording.** The held taxis were put to this code every 30 seconds, with the positions, and with who held
what worked out again from the events. It is an estimate: the others would be somewhere else.

| | Minutes |
| --- | --- |
| Saved by the 14 sent round: AAL3198 25, UAL1094 21, SKW6434 19, AAL1424 11, AAL2896 9, nine others 22 | 106 |
| Saved by those behind them: UAL2610 and UAL1511 19, AAL2285, UAL2200 and DAL2251 about 12 | about 30 |
| New waits: 18 routes and pushes that were granted and would now be refused, 10 seconds to 6 minutes each | at most 44 |

**Left as it is.** Nobody has a place in line. ENY4023, held for 28 minutes in the same stream, had no way round at any time, nor
had SKW5890 for 54. A way round can have a dozen taxiways in it, and the pilot reads them all back.

**Tests.** `round_reserved_test.go`, with UAL1094's and SKW5890's recorded positions, and `round_reserved_internal_test.go`. Not
verified in the simulator.

## G130: Tower is told whether another crossing follows (#1595)

**What happened.** Tower keeps an aircraft it has crossed when the departure runway is next. Whether a third runway lies between was
judged from the diagram, which does not show the route, and was wrong where the taxi bends (docs/tower.md, T82).

**What changed** (`beyondTheRunway`, in `tower_handoff.go`). The handoff for a crossing carries `anotherCrossing`, from the hold shorts
left on the route: true where the next is another runway, false where it is the one the taxi goes to. A taxi that is not to a runway
says nothing about it. What Tower does with it is T111.

**Tests.** `another_crossing_internal_test.go`. Not verified in the simulator.

## G131: a taxi past a hold line was offered as a crossing (#1594)

**What happened.** A route along a taxiway beside a runway can go past a line drawn for that runway and never over it (T112 in
docs/tower.md). Ground offered it to Tower as a crossing.

**What changed** (`onlyPasses`, in `passing.go`). The stop stays: the line can protect the approach. The handoff also says that the route
only goes past, and gives the last line for that runway on it. That is said only where the rest of the route stays on one side of the
runway, and of the line of it beyond both ends. A route that goes over it later, or round the end, is a crossing as before.

**Tests.** `passing_internal_test.go`, on the recorded diagram. Not verified in the simulator.

## G119: a push held for taxis a kilometre behind it, going its way

**What happened.** Simulated O'Hare, 26 December 2026. Pushes waited 449 minutes in all for a taxi going the push's own
way. AAL793 asked to push off H16 at minute 152 and was still there at 180. For 19 of those minutes all that refused it
was the stream along Alpha to 22L, where it was going too. UAL723 lost nine minutes to AAL1424, two kilometres off.

**Why.** A push holds the junction its nose is left pointing at (G88), and held it as a way through that nobody else's
matches. A taxi route is held whole from the start, so one aircraft refused every push along the way it had yet to go.

**What changed** (`push_ahead_of.go`). A push refused only for that junction goes out in front of the taxi when:

- each taxi refusing it comes over the end of the push and leaves the junction by the push's own way out. One crossing,
  coming the other way or joining from another taxiway refuses it as before, and so does another push;
- each is reported now, and is far enough off for the aircraft to be out on the taxiway before the taxi is within 120
  metres: 40 seconds for the tug to start, the push at 3 knots, and the taxi at 15 knots, or faster if it is. That is
  about 650 to 900 metres in a straight line. One standing still counts as taxiing;
- the whole way to the runway is free of anybody going another way. It is asked for with the push and not kept.

**How the taxi behind waits** (`keepSpacing`). It is told "hold position, traffic ahead" 300 metres short of the push,
whether the push has begun or not, and "continue taxi" when the pushed aircraft has its taxi and has gone. The hold lapses
unsaid if it could only be heard within 90 metres of the push, where the aircraft would stop in the way. Watching the spacing alone
was not enough: an aircraft still coming off its stand is not on the route, so it is not seen as ahead.

**Why nobody ends up nose to nose.** The taxi behind goes the push's way over the junction. When the push is approved, no
taxi holds any of its way out in another direction, so what the pushed aircraft needs is not held by the one waiting for it.
A taxi asked for after the push is refused the junction, as before (`notPastAPush`). Two pushes still exclude each other
there: the junction faced is now also held as a point pushed onto.

**Measured** on the recording, every two seconds, with the pavement G116 gives back taken out of it. Nobody moves differently
in it, so the minutes are the most it could save.

| | Minutes |
| --- | --- |
| Refused only by the junction | 204 |
| Of those, the way out is free as well | 182 |
| Of those, every taxi comes over the end of the push | 102 |

Not all of that is safe to give: most of it has a taxi too near. Six pushes go sooner, by 59 minutes in all: AAL793 26, UAL723 9, UAL1283 8, SKW5825 7,
UAL441 7, AAL846 3. About 245 more of the 449 minutes were pavement held by aircraft that had passed it, which is G116.

| Push | Taxi behind | Taxi 300 m off after | Push out on the taxiway after, if the tug starts in 36 s |
| --- | --- | --- | --- |
| UAL723 | AAL1424 | 293 s | 92 s |
| UAL441 | AAL1424 | 143 s | 94 s |
| SKW5825 | UAL1094 | 300 s | 96 s |
| UAL1283 | RPA3422 | 410 s | 65 s |
| AAL793 | RPA3503 | 101 s | 66 s |
| AAL846 | UAL2389 | 95 s | 65 s |

Nine tugs in ten started within 36 seconds. The slowest took 92, and then the taxi behind AAL793 or AAL846 is stopped first.

**Left as it is.** Some of the wait moves from the gate to the taxiway. Half the pushed aircraft were
more than two minutes from the end of the push to their taxi, and the taxi behind stands for that. After a minute or two it is planned
round one that is out and not moving. The way out is not kept after the push, so somebody else can be given it before the taxi is asked for.
A push in a dense stream still waits for a gap, and has no place in line (#1398).

**Tests.** `push_ahead_of_test.go`, with AAL793 and RPA3503 where they were recorded. Not verified in the simulator.

## G122: "hold position" for a stop reported in the queue at the runway

**What happened.** Simulated O'Hare, 27 December 2026 (kord/23). GJS4472 stopped behind AAL3180 on Golf in the line for 27L, 172
metres from the hold line, and reported holding for traffic. It was told "hold position, B38M ahead" and a minute later "contact
Tower". AAL3180 was at the hold line by minute 33 and on the runway by 36. GJS4472 stood until minute 43, nearly 13 minutes, and
four aircraft that came up Papa Papa went in front of it. Behind it on Golf stood UAL764, SKW5795, ENY3453 and SKW5250, each for
11 minutes or more, and then AAL2896, UAL2610 and UAL2200. AAL2896 was for another runway.

AAL249 was held the same way at minute 76, for 8 minutes with two gaps in front of it, and RPA3581 behind it for 10.

**Why.** Ground watches the spacing of taxiing aircraft but not in the queue at the runway, which is Tower's: a pilot there moves up
as the queue does. A stop the pilot reports was answered with a hold wherever it was. Such a hold ends when there are 250 metres
clear ahead, which a queue seldom has, and nobody ends it once Tower has the aircraft.

**What changed** (`trafficReport`, `inRunwayQueue`). Within 300 metres of the runway it is departing from, an aircraft that reports
a stop behind another is told "stand by", as spacing already leaves it alone there. Farther back it is told to hold as before,
and so are two that give way to each other at a junction, wherever it is.

**Safe because** the hold gave no protection there: the pilot had already stopped behind the other aircraft. The hold short of the
runway stands, and who goes onto it is Tower's to say.

**On the recording.** Seven of the ten such holds were in a queue at a runway. They stood 31 minutes in all, not counting GJS4472's
time with Tower or those behind. 27L was in use nearly all that time, so much of the wait moves to others and is not saved.

**Left as it is.** Where Golf and Papa Papa meet at 27L the aircraft nearest goes first, however long the other has waited. An
aircraft handed to Tower for a crossing while held behind another still stands until it is cleared.

**Test.** `TestAStopReportedInTheQueueAtTheRunwayIsNotAHold`, on the recorded positions. Not verified in the simulator.

## G121: an aircraft at the old runway after a runway change belonged to nobody

**What happened.** Simulated Denver, 28 December 2026 (kden/3). The field turned from 26 to 34L at minute 120. UAL480 stopped at
the hold line of 25 at minute 120.8, five metres from it, and stood there for the 59 minutes left. Fourteen aircraft stood behind
it on Golf. Six more, sent round by Bravo four, stood behind it at Tower, "traffic departing". None of the 21 flew.

**Why.** After a runway change Ground plans the taxi again on every report until it can (G78), and did nothing else on that report.
The way back from 25 is Golf, one taxiway a kilometre long, and the aircraft behind UAL480 held it the other way. So the new route
was refused every time, and the step that gives an aircraft at its runway to Tower was never reached. Those behind could not move
until UAL480 did.

**What changed** (`watchRunwayChange`). Ground tries as before. Once the new route has been refused for two minutes (`changeWaitsFor`)
the taxi the aircraft has goes on as well: at the hold line of the old runway it is given to Tower. The next one moves up, and is given
the new route if there is one by then. The pilot hears "contact Tower", and nothing new.

**Safe because** no clearance or pavement is given that was not given before. The hold short stands, and Tower decides about the
runway, as it always has for an aircraft given to it just before a change. It holds a departure for an arrival coming the other way
within ten miles. Tower did clear 25 after this change: SKW4759, SWA2605, FFT1150, DAL346, FFT2797 and SWA1715 took off from it.

**On the recording.** Waits that end at UAL480 come to about 850 aircraft minutes, the largest single cause in the flight. In the
20 minutes before the change 25 sent out one departure every 90 seconds, so 21 would be gone in about half an hour. This is an
estimate: nothing was flown again.

**Left as it is.** Where the field turns right round, to the other end of the same runway, Tower may hold the aircraft for as long as
arrivals keep coming. The change at minute 60 sent 13 aircraft in line for 35L round the field to 25. That is a separate decision.

**Test.** `TestAnAircraftAtTheOldRunwayGoesToTowerWhenItCannotBeTaxiedToTheNewOne`, on the recorded positions. Not verified in the
simulator.

## G123: two aircraft one behind the other, each held for the other

**What happened.** Simulated Denver, 28 December 2026 (kden/3). SWA189 stood on Delta off 34L, facing south, with VOI760 42 metres
behind it. SWA189 asked for its gate at minute 162.9 and was held for VOI760. VOI760 asked at 166.8 and was held for SWA189. Neither
heard anything more in the 13 minutes left. SKW5634, DAL1553 and UAL1666 were held behind them, SWA1953 stopped on the way off the
runway, and four arrivals to 34L went around. Ahead of SWA189 Delta was clear for 1.2 kilometres.

**Why.** A taxi route starts at the nearest charted place, wherever the aircraft points. For SWA189 that was 33 metres behind its
position, beside VOI760, so VOI760 counted as standing on its route. A stopped aircraft that holds no taxi of its own is one to
hold for. Every later try gave the same answer.

**What changed** (`blockingTraffic`). A stopped aircraft behind this one is not in its way. Behind is what an arrival giving way already
means by it (`behindOnRoute`, G108): behind the tail, and nowhere near the route still to go. So the one in front is given its taxi, and
the one behind is then told to follow it.

**Safe because** only an aircraft that is behind is passed over. One in front, beside the route ahead, unidentified, not seen
lately, or coming the other way still holds the taxi. The pavement is still reserved before anything is said, so no two are
given the same piece against each other. A pushback is judged as before, since it goes backwards.

**On the recording.** The line had room: about ten aircraft fit on the empty part of Delta. SWA189 would have gone at 162.9, before the
first of the four went around at 166.8. This is an estimate: nothing was flown again.

**Left as it is.** An aircraft behind that is moving can still be named as the one to follow.

**Test.** `TestOfTwoHeldForEachOtherTheOneInFrontGoes`, on the recorded positions. Not verified in the simulator.

## G124: a departure whose taxi crosses its own runway was given to Tower as ready to depart

**What happened.** Simulated Denver, 27 December 2026 (kden/3). The field turned round to 35L at minute 120 with SWA1471, SWA874,
SWA1603 and FFT3219 northbound on Mike. Their new route went round the north end of the runway, over it on Echo Alpha and down
Mike to the south end. Ground handed all four to Tower at Echo Alpha "for departure", between minutes 140 and 157. Tower does not
see the route. It told them to line up or cleared them for take-off, and they taxied on across the runway with no clearance to cross.

**Why.** Two things. The purpose was "departure" whenever the hold short and the destination were the same runway. And the only hold
line kept was the first on the route, at the north end, which is passed and not crossed: the line on Echo Alpha was dropped, because
the route had not been over the runway since the first.

**What changed** (`overItsOwn`, `crossingLines`, `arrivalsFor`, `reserveUpTo`, `holdShortReport`). Where the route goes over the
runway it departs from before the line it ends at, that line is a crossing like any other runway's: the route is reserved up to it,
the way on is taken before the offer, and Tower is asked for a crossing. When Tower hands the aircraft back, the hold short is the
line at the end of the route, by name, so the line it came off over is not mistaken for it. There it is handed over to depart.
No field is added to the state.

**Safe because** it only turns a departure into a crossing. A route that ends at the line, as an intersection departure's does, is
still handed over to depart there. Other runways are decided as before.

**On the recording.** These four are the only ones of 229 taxis to a runway here. There are none in 294 at O'Hare (kord/23) or 58 at
Miami (kmia/1).

**Left as it is.** The aircraft waits east of the runway until the pavement on Mike is free, as at any crossing. A shorter way with no
crossing would go round a block at Alpha Alpha and back south on Mike, 4.9 km and not 10.4, but the search visits a place once
and cannot find it.

**Tests.** `own_runway_crossing_test.go`, on SWA1471's recorded positions, and the same with Ground and Tower together in
`test/scenario`. Not verified in the simulator.

## G125: "hold position" at a runway was words only

**What happened.** Three simulated flights (kmia/1, kord/23 and kden/3, 27 December 2026). Ground told an aircraft "hold position, hold
short of runway ..." 30 times, and 29 of those calls carried nothing a cockpit the console flies could act on. At Miami 15 of the 22
told so taxied on over 08R before any clearance to cross. They had stood between the parallels, already over the line for 08R, so their
route did not stop them. Six heard an older "contact Tower" after the alert, and AAL461 and SKW5250 (kord/23) an older taxi.

**What changed.**
- The alert carries `hold_position`, as the one for an aircraft off its route did already. It goes to cockpits the console flies only,
  so the plugin's wire is as it was.
- The hold has an end. Near its line the aircraft is offered to Tower, as before. Farther off, one stopped pointing at the runway is
  offered to Tower too, and one beside it with its line ahead is told to continue taxi (`watchStopped`).
- An alert that was not heard is said again at the next report. Its transmission is kept as `alertId`.
- A taxi dropped from the line because an alert overruled it is taken back, its pavement released and an unanswered offer to Tower
  withdrawn. The request is kept, and answered from where the aircraft has stopped.
- An aircraft standing with a taxi it has not heard is not alerted. AAL461 was, in the same second as its taxi.
- Where Ground and Tower share a channel and Tower has the aircraft, the alert stays words only: Tower may have cleared it.

**Left as it is.** An older taxi is still said after the alert until `internal/transmission` drops it. "Contact Tower" should not be
dropped: it moves nobody, and only Tower can end the hold. The alert is decided about 45 metres from the centreline and takes 5 to 19
seconds to be heard, so six of the 15 would have stopped on the runway. Not starting from beyond the line is the cure for that. The route
round a head-on by M5 at Denver goes over the edge of 35L (UAL2159, UAL405).

**Tests.** `alert_stops_test.go`, on ENY3858's and AAL461's recorded positions. Not verified in the simulator.

## G126: a new route began on the pavement of a runway

**What happened.** Simulated Denver, 28 December 2026 (kden/3). UAL2159 and UAL405 stood on Mike, 183 m west of 35L, each held for an
aircraft ahead. At minutes 69.9 and 72.8 Ground gave them "traffic ahead, new route, taxi to runway three five left via Mike five, Mike,
Mike two". They taxied onto 35L and off it again by Mike five, at minutes 72.8 and 76.2, with no crossing asked for. Tower did not know:
Ground first offered it UAL2159 at 85.2 and UAL405 at 89.7. Nothing was landing or departing on 35L then. UAL480, cleared across, had
left the pavement 48 seconds before UAL2159 was on it.

**Why.** A route began at the nearest charted place, whatever lay between. Mike has no place for 890 m there, and the nearest was the
runway end of the exit Mike five, 22 m from the centreline. The way on along Mike was closed by the aircraft ahead, so the route came off
35L by the exit. A route that begins inside a runway's hold lines is read as coming off the runway, so it had no hold short.

**What changed** (`open_runway.go`, `route`, `start`). Every route is held against the runways themselves and not only the hold lines on
it. One that goes inside a runway's hold lines, or onto its pavement, without stopping at one of its lines first is planned again without
that way, and there is none where there is no other. The way from the aircraft to where the route begins counts as well. Where a runway
lies between, the route begins at the end of the taxiway the aircraft is on. No field is added to the state.

**Out of the head-on.** Where the aircraft ahead stands on that same piece of taxiway there is no way round, and "hold position" stands.
It ends when the one ahead goes, as here at 79.8, or by a new route for the one ahead. Two nose to nose on one piece of taxiway, neither
with another way, still wait for each other.

**Safe because** it only takes routes away, or adds a hold short. An aircraft on a runway may still leave it by any exit.

**On the recordings.** Of 841 taxis at kden/3, kord/23 and kmia/1, six went onto a runway or inside its lines with no stop: these two,
which began across the line; ACA500 at Toronto, which began past the last line; GJS4538 at Sioux Falls and RPA4717 at Madison, which met
a second runway with no line of its own; and ATN3391 at Denver, 89 m from 16R, inside its lines but not on it. All six now get a route
that stops first or keeps clear, and the other 835 still get one. Of 14,127 sampled routes at 64 fields two are lost, both starting at
Minneapolis's line n396 for 22.

**Left as it is.** Where a runway has no line within 110 m only its pavement is protected. Routes are straight lines between charted
places, so a wide turn is not seen.

**Tests.** `open_runway_test.go`, on both aircraft's recorded positions, and `open_runway_internal_test.go`. The test field had no line
for 14 on the east side of it, and has one now. Not verified in the simulator.

## G132: a field with several runways was said to have one (#1704)

**What was found** (#1704). A pilot heard one runway, the first of the field's configuration: "Denver information Charlie, runway three four
left in use", and "runway change, runway three four left now in use". At Denver to the north nobody lands on 34L. At Atlanta the one named
is for landings only, and at Dallas to the south no jet uses it. The runway each aircraft was given itself was right.

**The rule.** An ATIS gives the "landing and departure runway(s) in use" (FAA JO 7110.65 2-9-3).

**What changed.** The field's configuration says which ends jets land on and depart from (`contract.FieldRunways`), and the runway-change call says
"landing runways three five left and three five right, departing runways three four left and three four right". A field that does everything
on one runway, or publishes no configuration, is said as before. Four languages.

**Tests.** The sentence is tested in Tower, and the choice of runways in `contract` and `runwayinuse`. Not verified in the simulator.

## G127: a taxi that was only tried gave back the pavement of the one in force

**What happened.** Simulated Denver, 28 December 2026 (kden/4). At minute 59.4 the field turned from 34 to 25 with a line on Foxtrot for
34R. Ground tried to send UAL2806 to 25, could not, said nothing and left it on its taxi to 34R. Twelve minutes later UAL652 was sent
south to 25 over the same piece of Foxtrot, and then UAL1003, SWA264, UAL1026, UAL619, SWA1715 and others. From minute 83 UAL1003 and
UAL2806 stood nose to nose to the end of the flight.

**Why.** "Hold position" replaces a taxi, so `holdRequest` gives back the pavement of the old one. Ground also plans a taxi only to see
whether it can go: after a runway change, and to go round an aircraft that is not moving. Where it cannot, what it says is thrown away,
and the aircraft stays on its old taxi. The pavement had been given back all the same, on every report. In this flight no taxi went
against another aircraft's route before minute 59.4. 29 did after it, 18 of them against aircraft in this wait.

**What changed** (`recorder.trial`, `holdRequest`). A taxi that is only tried gives nothing back. No field is added to the state.

**Safe because** it only keeps pavement with the aircraft that is still on its way over it. A "hold position" that is said still gives
it back, and so does a new taxi.

**On the recording.** 16 scored departures that never flew stood behind that pair or behind those sent against the line. Aircraft waited
1,932 minutes there in all. Not all of it is won: the line for 34R did not move either (G128), so some would have waited elsewhere.

**Left as it is.** Two already nose to nose with no other way still wait for each other. An arrival that gives way still gives back all
its route ahead: FFT2350 did for a minute's traffic at 48.9 and went on at 101, with up to ten landed aircraft behind it.

**Test.** `TestARunwayChangeThatCannotGoKeepsThePavement`, on the recorded positions. Not verified in the simulator.

## G128: a taxi went through a runway's hold line to save fifty metres

**What happened.** Simulated Denver, 28 December 2026 (kden/4). 19 of 64 aircraft for 34L were taxied by Whiskey Bravo and Delta two, 420 m
past the south end of 34R. That way goes over no pavement of 34R but through its hold line, so each was told to hold short of it and
given to Tower to cross. The others went by Whiskey Alpha, with nothing to stop for. The first four stood at the line one to eight
minutes until they were cleared. From minute 40 it did not move again, and the line behind it closed 34R as well.

**Why.** A route is chosen by the runway centrelines it crosses and then by its length. Whiskey Bravo crosses none and is 40 to 90 m
shorter. Nobody was coming the other way on Whiskey Alpha at any of these times.

**What changed** (`stopsOf`, `weigh`). A step from a runway's hold line toward that runway, over it or round its end, counts as 400 m
more. That is what an aircraft taxis in a minute, and no stop took less. Fewest crossings still comes first. No field is added to the
state.

**Safe because** it only chooses between routes. Hold shorts, reservations and what Tower is asked for are as before.

**On the recording.** Of the 21 routes given that way, 18 go by Whiskey Alpha instead without passing the line, never more than 54 m farther
than the shortest way past 34R. 20 scored departures that never flew stood in that line or were waiting for it. Tower's part, which kept the
crossings from going, is its own. Of 14,125 sampled routes at 64 fields 352 change, 121 m longer on average, with none lost.

**Left as it is.** Three taxis down Foxtrot pass the same hold line going away from 34R, and are still told to hold short there.

**Test.** `runway_stop_test.go`, on the recorded positions. Not verified in the simulator.

## G129: a taxi held since before a runway change was sent to the old runway

**What happened.** Simulated Denver, 28 December 2026 (kden/4). UAL1521 asked for 34L at minute 32 and was held for pavement others had.
The field turned to 25 at 59.4. At 60.0 the way was clear and Ground taxied it to 34L. SKW5306, UAL1836 and LYM3102 were sent to 34L and
UAL2733 to 34R in the same way, and UAL302 to 25 after the field turned back. None of the first five flew.

**Why.** A held request keeps the runway the pilot asked for. The taxi was then issued with 25 as the runway in use, so 34L looked like
the pilot's own choice, which a runway change does not move.

**What changed** (`TaxiConversation.InUse`, `followsTheChange`). A held taxi keeps the runway that was in use when it was asked for. If
that is the runway asked for and the field has changed, the taxi is given to the new one, with "runway change" before it. One field is
added to the state, `taxiConversation.inUse`.

**Safe because** a runway other than the one in use is still the pilot's choice and stands. The new taxi is planned, reserved and read
back like any other. A request held by an older console has no such runway and is answered as before.

**Left as it is.** An aircraft on Tower's frequency to cross a runway is not told. It is sent to the new runway when it is back with
Ground, if that taxi can go.

**Test.** `TestAHeldTaxiFollowsARunwayChange`, on UAL1521's recorded position. Not verified in the simulator.

## G140: an arrival that gave way gave back its whole taxi

**What happened.** At the simulated Denver (28 Dec) FFT2350 and DAL1113 stood three metres apart on Papa, taxiing in
the same way. DAL1113 turned on the spot and rolled, so for a moment it came the other way. FFT2350 gave way to it and
gave back its whole route. DAL1113 then found FFT2350 with no route its way, gave way too, and gave back its own.
DAL1113 was on its way after 1.4 minutes. FFT2350 stood 52.

**Why.** An aircraft giving way goes on only when all of its route is free at once, and the last lane, two kilometres
off, was taken in turn by a push and by departures. With no pavement ahead it also no longer counted as queued the same
way, so each arrival behind it gave way to it and gave back a route as well: nine more, for 23 to 53 minutes each.
NASH47 went on 32 minutes after FFT2350 did, for a crossing three kilometres off was never free.

**What changed.** The pavement ahead is kept while the aircraft given way to holds a taxi route leading on from where
it is (`yieldPavement`, `hasWayOn`). Two routes that contend are never both held, so it needs none of what is kept.
It all goes back, as before, where the other has no route yet, has given way itself, or cannot be read. What is kept is
extended like any other, and nothing is added to it until the way is clear.

**Safe because.** The hold itself is unchanged, and so is what ends it. Nobody is given pavement another holds. It
cannot lock two aircraft: when the other is still standing there and this one's patience is out, all of the pavement goes
back whatever the other holds, since it may wait for a third that needs it. From then on it is as it was before.

**On the recording.** Of the 31 times an arrival gave way (486 minutes in all), the ten long ones from FFT2350 to
NASH47 (407 minutes) follow from the first. The aircraft given way to had no route in four, and those lasted 0.3 to 2.8
minutes. SKW4741 (23 minutes) gave way to one taxiing off with a route of its own, and would have kept its pavement.

**Left as it is.** One that did give its route back, and finds it taken again and again, still waits without a word.
Planning it round after some minutes would not have helped NASH47, whose way was closed by a stream that crosses it, and
no such wait is left on this recording once the route is kept.

**Test.** `TestTwoThatGiveWayToEachOtherKeepTheirTaxis` has the recorded positions;
`TestPavementKeptWhileGivingWayIsGivenBackToOneThatDoesNotMove` has the lock. Not verified in the simulator.

## G141: two aircraft bound for one junction were each held for the other

**What happened.** At a simulated Denver (28 Dec, third flight) SWA2104 came south on Hotel and FFT3294 west on Alpha
Sierra to where the two join. SWA1445 stood in the junction for the queue ahead of it, and SWA2104 was told to hold
position for it, at 17.8 minutes. FFT3294 was told to hold for SWA2104 twelve seconds later. They stopped 28 and 30
metres short, 48 from each other. SWA1445 taxied on, but now FFT3294 was the one ahead of SWA2104, so its hold went on.
Neither moved again in 162 minutes. By minute 100 there were 38 aircraft behind them. In the flight before, UAL2354 and
SWA1755 stood 32 minutes that way at Kilo and Alpha Alpha (#1739).

**Why.** "Ahead" is anything on the route within 45 degrees of the nose, and at a junction each is ahead of the other.
Nothing settled who goes first. The only order Ground gave was "give way", when the taxi was issued: FFT3294 was told to
follow SWA1445, and so got none, and UAL2354's was for an aircraft long gone. The hold came at 110 metres from the other
aircraft and not at a distance from the junction, so both stopped where the other had no room to pass.

**What changed.** The first to come near a junction takes it from the shared authority (`orderAtJoins`), so two consoles
cannot both send one. It is not stopped for the others bound there from another side. They are told "hold position" soon
enough to stop 65 metres short, and go on once it is through. One told to give way does not take the junction from one
still coming. One held behind something else does not keep it. One that has no room to pass, by both wings and never less
than 45 metres, does not take it.

**Safe because.** Being first gives no pavement and lifts no hold short, and it ends the moment another is in the way.
Everything else ahead still stops the aircraft. The mark lapses after twenty seconds if its aircraft is no longer seen.

**On the recording.** Flown again from where they were at 17.3 minutes, with SWA1445 as it was recorded and nine seconds
for a pilot to do what is said, both are through and come no nearer than 96 metres. Without the change they come within
30. UAL2354 and SWA1755 without it stand 43 metres apart for good, and with it both are through.

**G128 made it likely.** It sends departures for 34L by Whiskey Alpha and not D2, and so down Hotel: of the 80 taxis to
34L and 34R in this flight 40 go by this junction with it, and 16 would without. SWA2104 is one of the 24. FFT3294's own
way was north on Hotel, against that stream, and so it was sent south through the junction instead. The rule of G128 is
kept: 44 and 67 taxis went through the same junction in the two flights before, and nothing put them in order either.

**Test.** `TestTwoBoundForOneJunctionDoNotBothHold`, `TestTwoToldToGiveWayAtOneJunctionDoNotBothStand`. Not verified in
the simulator.

## G150: nothing ended it where two at a junction had no room to pass each other

**What happened.** The two pairs of G141 stood until a runway change, or for good. A hold ends when the aircraft ahead
has gone, and one that is not going to move is routed round (`breakHeadOn`), but not where it holds the same pavement
the same way: that is a queue. Two bound for one junction leave it the same way, so each took the other for its queue.
UAL2354 asked fourteen times and was told "stand by".

**What changed.** Where neither has room to pass, and the hold has lasted this aircraft's patience, it gets "traffic
ahead, new route", if there is a route that passes the other with room for both wings (`clearOf`). The way is measured from
where the aircraft stands: planned from the junction ahead, FFT3294's would have taken it past SWA2104 at 28 metres. The
other goes on as soon as it has room. An aircraft that is first, and stands there all the same, is told "continue taxi"
when its pilot reports holding for traffic. Before, it could be told to hold for the one that waits for it.

**Safe because.** Only a route clear of the other aircraft is given, or one that comes no nearer than it stands now. A
queue is still never routed round: one that stopped short enough has left the other room, and only waits for its turn.

**On the recorded positions.** SWA1755 is sent by Alpha Sierra after a minute, and UAL2354 goes on. For SWA2104 and
FFT3294 there is no safe way at all, and both stay: every way on goes by the other. Only G141 keeps it from coming to
that. SWA1755's new route begins eight metres behind it, and Ground does not know whether a pilot can turn there.

**Test.** `TestOfTwoLockedAtAJunctionOneGoesAnotherWay`, `TestNeitherOfTwoLockedIsSentIntoTheOther`,
`TestTheFirstIsSentOnWhenItsPilotAsks`. Not verified in the simulator.

## G142: pushes held for pavement beyond a runway somebody was waiting to cross (#1693)

**What happened.** Simulated O'Hare (kord/23). AAL570 waited 26 minutes to be pushed and UAL2212 18. The junction
each needed on Uniform was reserved by arrivals standing south of 27L, waiting for Tower to clear them across.
UAL1558 was first in that line for 15 minutes, and three more came up behind it, each with its way on reserved.

**Why.** G106 takes the way beyond before the aircraft is offered to Tower, and kept it until the aircraft was across.

**What changed** (`way_back.go`, and Tower's `way_beyond.go`, T117).

- Tower, having refused a crossing for a minute, records that it no longer has the way beyond and tells Ground,
  which gives the pavement back.
- When nothing else is in the way Tower asks for it. Ground takes it as it did before the offer, and answers only
  that it is held. Tower clears the crossing on that answer and on no other: each question has a number.
- Asked for and not free, the pavement is marked as wanted for 45 seconds (five minutes since G156), and again with each question. No new
  route the other way and no push is given it. Those already on it, or on their way over it, go first.

**Why it cannot stop an aircraft on the runway.** Tower starts both steps and writes each down before Ground hears
of it. If Ground gave the way back by itself, a clearance could cross that message. A message lost leaves the
pavement held, or the question asked again after 15 seconds.

**Why it cannot leave two facing each other.** The mark refuses newcomers only, so the aircraft at the line waits
only for those who had their pavement first (G106). A push is let onto pavement given back only where its whole way
to its runway is free. One that could leave only over that crossing is held, as before.

**Searched.** `TestConsoleCrossingRefusedHasNoDeadEnds` is the departure with another aircraft on the runway when it gets
there. The ordinary departure search meets nobody, so its crossings are never refused. 695,527 states, no dead end. In it
the positions always answer each other and nobody else wants the way beyond; those are scenario tests.

**Not covered.** For a taxi the mark is on the taxiways and not on the junctions, so traffic straight across the way beyond can
still be given a junction on it. For a push it is on both since G156.

**Expected** on that recording, before it was built: AAL570 25 minutes earlier and UAL2212 18, some 76 minutes saved
in all for 29 of new waits at crossings, and the median crossing unchanged at 2.9 minutes. It is an estimate from one
flight. No flight has shown it yet.

## G151: an aircraft was sent past one that had not heard it was to hold

**What happened.** On the fourth flight at the simulated Denver (28 Dec) SKW5267 stood on Green, held behind a queue.
SKW5315 came along Charlie Sierra to the junction the two shared. Ground decided at 72.9 minutes that SKW5315 was to
hold. The channel was full, the words were said 47 seconds later, and SKW5315 taxied 360 metres in that time. The queue
had gone, and SKW5267 was told "continue taxi". When Ground saw that there was no room it stopped both, 14 metres apart.
They stood there 106 minutes, with the west side of the field behind them.

**Why.** Since G141 the first at a junction is not stopped for the others, because they were to stop for it. That was
counted from when the hold was decided and not from when it was obeyed. One more than 300 metres off did not count at all.

**What changed.** No aircraft is sent past one still rolling toward the junction, unless it will be through first
(`getsThereFirst`). One that stands is counted 30 seconds to get going, which is what SKW5267 took. One that rolls goes on
while it can still stop, and is stopped too if the other has not by then. Others count from 500 metres.

**Safe because.** It only ever adds a hold, or makes one last longer. Once the other stands, the first goes as before.

**Test.** `TestAStandingAircraftIsNotSentPastOneStillRolling`, on the recorded positions. Not verified in the simulator.

## G153: an aircraft told to hold for its route kept the pavement of that route

**What happened.** On the third and fourth flight at the simulated Denver (28 Dec) an arrival stood where its exit from 35L or 35R meets
the taxiway beside the runway, waiting for its first route. UAL318 waited 16 minutes, SKW4692 until it was gone. Others
taxied up that taxiway and through it at 15 knots. They were held for it only 90 to 120 metres off, and the words came
after they had passed.

**Why.** Ground chooses a gate the aircraft can reach, and takes the pavement to it to find out (`reachFrom`). The route
itself asks for more, such as not to face an aircraft waiting to cross, and could still be refused. The aircraft was
told to hold, and the pavement stayed with it, taken again at every report. So everybody else was refused that
pavement, and to an aircraft coming the same way the one standing there was one in a queue on its way: the check that
stops an arrival 300 metres short of traffic on its route (`watchRamp`) passes over those.

**What changed.** Where no route is given, what was taken to choose the gate goes back at once.

**In the recordings.** They do not hold the pavement authority, so that it was held there is inferred: from the "reserved"
hold each of them was given, from `watchRamp` silent in the four passes traced, and from a model of the field, where
arrivals waiting for a route were found with the whole of it reserved.

## G154: a stream was taxied through an aircraft that had no route yet

**What happened.** The same standing aircraft as in G153. With the pavement given back an arrival was stopped 300 metres
short of it, but a departure still only at 120 metres, by words that could wait behind routine calls. At 15 knots that is
14 seconds. And once the aircraft standing there had its route, the others were sent on, though it had not heard the
route yet: in the model that took more than a minute, and they went through it.

**Why.** An aircraft with a route the same way counted as one in a queue on its way, whether or not it had moved. And one
stopped in the middle of a long piece of taxiway gave nothing back: Ground looked for the charted place it was at, and at
Denver the next one can be 800 metres off. So it kept the pavement the standing one needed.

**What changed.** An arrival given its route where it stands is marked as not moved in the pavement authority until it
rolls (`stranded.go`). An aircraft without pavement, or with that mark, is in the way of arrivals and departures alike:
an arrival stops 300 metres short, a departure 200. For one that stands the words go ahead of routine calls, and they are
never dropped. What is given back begins at the next place ahead, however far off that is.

**What pilots hear.** "Hold position, B739 ahead", sooner. Nothing new.

**Safe because.** Holds are given sooner and last longer. The mark refuses nobody any pavement.

**Test.** `TestNobodyIsTaxiedThroughAnAircraftWaitingForItsRoute` and `TestAnArrivalWithARouteIsInTheWayUntilItMoves`, on
the recorded positions. Not verified in the simulator.

## G152: a hold said late stopped an aircraft in the wrong place

**What happened.** On the fourth flight at the simulated Denver (28 Dec) SKW5315 was to hold short of a junction for
SKW5267. The words waited 47 seconds and stopped it 360 metres further on, 14 metres from SKW5267 (G151).

**What changed.** A hold for traffic on the move is said only while it still stops the aircraft where it was meant to
(`whileItFits`). Later it is dropped, and the next report decides again, with the place in line the first had. A hold for
two that would meet at a junction goes ahead of routine calls (`contract.Separating`). A hold for an aircraft standing
still is never dropped: that one is where it was, and driving through it is worse than stopping late.

**Test.** `TestAHoldThatCameTooLateIsDropped`, `TestTwoBoundForOneJunctionDoNotBothHold`. Not verified in the simulator.

## G156: the way beyond 35L was never free for the aircraft waiting to cross it

**What happened.** On the seventh flight at the simulated Denver (29 Dec) arrivals from 35R stood at the line for 35L. UAL2772, the
first of them, waited from minute 34 to 91, and UAL1770 from 131 to the end. Up to eight stood behind. Tower asked for the way beyond
87 times for the one and 103 for the other. Ground found it taken, kept silent as it should, and told nobody.

**Why.** Three things, all of them in the way given back at a crossing (G142):

- The marks were on taxiways and not on junctions. A push stands on the junction it ends on. UAL1561 was pushed onto one on the way of
  UAL1770 in the second it was given back. Nothing asked whether its own way out was free, and it was not: six aircraft
  were coming up Hotel. It stood there 47 minutes. Three of those that kept UAL2772 waiting were let out so as well.
- The mark for a way wanted lasted 45 seconds after each question. Tower asks nothing while somebody has the runway, up to four and
  a half minutes. Eight new routes and pushes went out over the way of UAL2772, each 46 seconds or more after the last question.
- An aircraft pushed out onto the way before it was wanted was refused its own route by the marks. Each waited for
  the other.

**What changed.** The marks are on the junctions too, and only a push contends for those: a taxi may go straight across as
before. The mark lasts five minutes after the last question. One already pushed onto it is
given its route out over the marks. It is told by the push recorded and not by the pavement held: planning a way round
takes that pavement again as a taxi's, and by that sign it was still refused (found in a model of the field).

**What it keeps.** A push whose whole way to its runway is free is still let onto a way given back (#1693), until it is wanted.

**In the recordings.** They do not hold the pavement authority. It was rebuilt from the routes, pushes and positions recorded, and
Ground's own code was asked. At minute 133 it approved UAL1561 as it did in the flight. With the change it
holds it, and the way is free for UAL1770.

**Test.** `TestAPushDoesNotEndOnAJunctionOfAWayGivenBack`, `TestAnAircraftPushedOntoAWantedWayIsGivenItsRouteOut`,
`TestAPlaceInLineOutlastsAPauseInTheAsking`. Not verified in the simulator.

**Left open.** Somebody else can still stand on the way for a long time, and then nobody is told and nothing is planned round it.

## G157: a held pilot who named no runway was never sent round what held them

**What happened.** Found in a test, not in a flight. A pilot who says "ready to taxi" is given the runway in use. Held for traffic,
that aircraft waited until its usual way came free, however long: planning a way round (`rerouteHeld`) stopped where no
destination was named. The simulated pilots always name the runway: none of the 523 held at Denver on five flights had left it out.

**What changed.** The way round is planned to the runway in use, as the first route was.

**Test.** `TestATaxiHeldThatNamedNoRunwayIsSentRoundToo`, on UAL1094's recorded positions. Not verified in the simulator.

## G159: a way another aircraft had asked for again was not gone round

**What happened.** Found reading the code for SWA1715, held 69 minutes at the simulated Denver (29 Dec). The way beyond a runway that an
aircraft waiting to cross has asked for again refuses a new route (G142). When a way round was planned (`goingRound`) that
mark was not known as pavement, so the same route was planned again and refused again, up to six times. G156 lets the mark last longer.

**What changed.** Every mark is gone round as the pavement it is on.

**What it does not change.** SWA1715 would have stood as long. The search ended after its first try and not its sixth. The one way
round, by Foxtrot, crosses 34R and had aircraft standing on it at each of the seven minutes looked at.

**Test.** `TestATaxiHeldForAWayWantedIsSentRoundIt`. Not verified in the simulator.

## G160: the first in line waited for the one behind it

**What happened.** Denver in the taxiing model with departures on 25 and 34L (29 Dec), not in a flight. A21N OUT150 came up from the
ramp and turned back south onto Hotel, with B739 OUT155 65 metres behind. OUT150 was told to hold for traffic ahead, which left. It
stood for the rest of the run, and so did everybody behind.

**Why.** Two bound for one junction are put in order (G141). An aircraft counted as before the junction while it was within 30 metres
of the taxiway it came in on. Where a route turns back on itself, that is still so well past the corner. OUT150 was 37 metres past it and
waited for OUT155, and an aircraft that waits its turn at a junction is not told to continue.

**What changed** (`wayTo`). An aircraft nearer to the taxiway out of the junction than to the one in has passed it. That holds for
the aircraft itself and for the others bound for the junction. The one behind still holds for the one in front.

**Test.** `TestTheFirstRoundACornerDoesNotWaitForTheOneBehind`, on the positions in the model. Not verified in the simulator.

## G161: an aircraft that came to one standing at a junction was told to hold too late

**What happened.** At the simulated Denver (29 Dec) SKW5267 stood on Hotel, 41 metres short of Charlie Sierra, behind a queue.
FFT3219 came along Charlie Sierra and was told to hold 175 metres before the junction. It rolled 139 metres more in twenty seconds
and stopped 36 metres short. When the queue had gone, neither had room to pass the other. They stood there from minute 111 to the
end, 70 minutes, with eight aircraft standing behind them since before that and more held on every side.

**Why.** Ground counts fifteen seconds from its decision until the aircraft stands (`joinStopSeconds`). On this flight and the one
before, a quarter of the pilots rolled on for about as long or longer, and a tenth for 22 seconds or more: the words wait for the channel.

**What changed.** One still rolling may be through before the other has to stop, so that one is told as late as before. One that stands
is not going to be, and the other is told as soon as the junction counts, eight seconds sooner. It stops further back, never nearer.

**Test.** `TestOneThatComesToAnAircraftStandingAtAJunctionStopsClearOfIt`, on the recorded positions. Not verified in the simulator.

**Left open.** Two that do stand in each other's way are still locked where no other way has room. One pilot in ten still rolls further.

## G162: a way round lost the order at the junction where it joins another

**What happened.** At the simulated Denver (29 Dec) SKW5608 and SKW4759 stood on Golf Romeo Echo Echo November, on either side of
Bravo Sierra, each held for one in front. Both got "traffic ahead, new route" by Bravo Sierra within the same second. Neither was told to
give way. They stopped 25 metres apart at the junction and stood there from minute 130 to the end.

**Why.** Ground first tries which aircraft refuse the route (`refusing`). The try that found the way free kept its pavement. The
route was then planned again, and a junction the flight already holds shows nobody to give way to. On that flight 2 of 27 ways round
a standing aircraft had "give way to", against 58 of 142 first routes.

**What changed.** The try gives back what it took (`giveBackSince`), and the route takes it anew. The second of the two is told
"give way to the CRJ7".

**What it does not change.** Which route is given, and what the first of the two hears.

**Test.** `TestATaxiSentRoundIsToldToGiveWayWhereItJoinsAnother`, on the recorded positions. Not verified in the simulator.

## G163: two locked at a junction, where one has room to pass by the published clearance

**What happened.** SKW5267 and FFT3219 (G161) each stood nearer than 45 metres to the other's way. That is the least Ground leaves
between a path and another aircraft (`wingClearance`), whatever their size, and no other way led round. So nobody was sent on.
The field was shut behind them for 70 minutes.

**What changed.** Where both stand, each in the other's way, and the hold has lasted this aircraft's patience (one to two minutes, up to
four for an arrival), the one that has room to pass by the published figures is told "continue taxi". The other keeps its hold until
the first is through. The room is half the wing of the one that goes, half the wing or length of the one that stands, whichever is
longer, since which way it points is not known, and the taxilane wingtip clearance of FAA AC 150/5300-13B, Table 4-1: 20 feet for these two.
FFT3219 passes at 41.4 metres and needs 40.2. SKW5267 would pass at 36 and stays.

**Why the taxilane figure.** It is the FAA's for low speed and precise maneuvering, which is what starting from a stand past one that
stands is. The taxiway figure, 26.5 feet, allows for an aircraft that wanders at taxi speed. FFT3219 would miss it by 0.7 metres.

**Safe because.** Both the pavement and who goes first are taken from the shared authority, so only one of the two goes. As soon as
the one that stands is seen to move, the 45 metres count again. Where a size is not published, nobody is sent. Two that are not
locked are kept as far apart as before.

**Where neither has room** and no other way is found, `ground.taxi_locked_at_junction` is recorded once for each, naming the other.
SKW4759 and SKW5608 (G162), 25 metres apart, are such a pair: only G162 keeps them from it.

**Test.** `TestOfTwoLockedAtAJunctionTheOneWithRoomGoesPast`, `TestTwoLockedWithNoWayOutAreRecorded` and
`TestTwoTooNearToPassAreNotSentPastEachOther`, on the recorded positions. Not verified in the simulator.

**Left open.** Where a pilot looks out from is not modelled: a pilot who sees too little room should say so, and stays. An aircraft this
console flies that was told to give way at that very junction still waits by itself for one within 60 metres of it.

## G164: a taxi past the end of a runway, through the line its departures leave from

**What happened.** At the simulated O'Hare (kord/24, 29 Dec) GJS4613 was sent to 22L by November and Victor six. That way goes over a
28R hold line on November and through the one on Victor six that departures use. UAL723, a departure, was sent to the second. GJS4613 stopped
at the first, 23 metres beside UAL723's way onto the runway, and UAL723 stood where GJS4613 had to go. 28R was lost from minute 37 on.

**Why.** A stop at a hold line counts as 400 metres of taxiing (`stopMeters`), but only where the route goes nearer to the runway behind
it. Past the end the route goes away from it, so a line that is only passed cost nothing. Yankee and Victor lead to 22L over neither
line, and are 24 metres longer from there.

**What changed.** A route that stops at a line it only passes is given up for one with fewer stops, no more runways, and no
more than those 400 metres longer (`sparingLines`). GJS4613 goes by Yankee and Victor.

**How much it changes.** Every sixth stand to every runway on eight fields, 2,494 routes: 22 change, all at O'Hare to 4L, by 10 metres
on average. At Washington 20 keep such a line, since there is no other way.

**Why nobody is sent on by November east.** It was looked at as a way out once the two stand there. It joins Victor 72 metres from the
threshold of 22L, on the way 22L's departures line up: eight did so on that flight. GJS4613 would have met them head on.

**What it costs.** The whole of the new way is reserved from the start, where before the part past the line was only marked (G106).
Somebody coming the other way by Victor waits until the aircraft is past.

**Test.** `TestATaxiKeepsOffTheLinesARunwayIsOnlyPassedBy`, on the recorded positions. Not verified in the simulator.

**Left open.** Where there is no other way the two can still meet. Tower then holds the one that would pass (T119), and nothing sends
either of them another way.

## G180: a runway change sent aircraft already in line round the field (#1702)

**What happened.** Simulated Denver, 28 December 2026 (kden/3). The field turned at minute 60 with 13 aircraft in line for 35L. Ground
sent every one across it and round the field to 25. That took 43 to over 100 minutes each, and eight never took off. No flight since has
shown it: Denver has other runways now and turns less often.

**Why.** Ground taxis every departure that is not Tower's yet to the runway now in use (G78), wherever it is.

**What changed** (`keepsRunway`, in `kept_runway.go`). A departure in line for its runway keeps it. In line is within 300 metres of the hold line
it taxis to, or behind others on its way that reach from there back to it with no more than 150 metres between any two. Once kept it stays
kept while the line moves up. It is sent to the new runway all the same where

- the field now lands on or departs from the other end of its runway, or
- the wind behind its runway is over five knots (FAA JO 7110.65 3-5-1), or there is no report of it in the last 90 minutes.

Both are looked at again on every report. Ground is given the field's weather for it (`contract.Weather`).

**What a pilot hears.** "Attention all aircraft, runway change", as before, and no new taxi. Then "contact Tower" at the old runway.
A pilot who asks for the new runway is taxied to it.

**Left as it is.** Nothing closes a runway to departures: one with an aircraft stuck on it is only taken from new arrivals
(`internal/runwayinuse/blocked.go`). So nobody in line is moved off a closed runway, before this or after it.

**Safe because** no clearance is given that was not given before. Tower decides about the runway, and keeps traffic on runways that
cross apart, as it does for an aircraft handed to it just before a change (G121).

**What it costs.** The old runway stays in use beside the new traffic until the line is gone. At one departure every 90 seconds, as on 25 in
that flight, 13 aircraft take about 20 minutes. This is an estimate: nothing was flown again.

**Tests.** `kept_runway_test.go`, on Denver's taxiways with a made-up line on Golf. Not verified in the simulator.

## G181: pushes stood at their gates for arrivals still waiting to cross 35L

**What happened.** Simulated Denver, 29 December 2026 (kden/8). Before minute 111, when a lock at a junction began to hold everything, pushes were held for 572
minutes. In 313 of them nothing refused the push but marks: pavement that arrivals waiting to cross 35L will go over afterwards, G106's and those of a way given back
(G142). SWA1755, UAL1765 and UAL1607 were most of them. The pavement authority is not recorded. It was rebuilt from the routes, pushes and positions.

**Why.** A push was let onto such pavement, with its whole way to its runway free, only once it had been given back (#1693). Most arrivals in the line have not come
to that yet, and hold G106's marks.

**What changed** (`pushedClear`). A push with its whole way to its runway free is let onto pavement with G106's marks too. A way that is wanted still refuses it (G156).

**Why nobody is left facing another.** The arrival holds its route as far as the line, so a push that would have to go over the same crossing does not have its way
free. Whoever takes the way of a push after it is out has all the rest of their own route free, and goes.

**What it wins.** In 72 of those minutes the way out was free, for eight aircraft. For 107 it is not known, because the aircraft never taxied. In 103 the way was held by others.
Nothing in this is for O'Hare: 1,360 of kord/24's 1,641 minutes were behind a lock.

**What it costs.** An arrival at the line can wait for a push to taxi away. Not measured.

**Tests.** `TestAPushIsApprovedOntoAWayPastACrossingThatNobodyHasTakenYet`, `TestAPushBetweenTwoWaitingToCrossGoesAndSoDoTheyBoth`, `TestNobodyIsPushedOntoThePavementPastACrossingToComeBackOverIt`. Not flown and not
verified in the simulator.

## G183: "contact Tower" waited behind calls that could wait, and the runway stood empty

**What happened.** At a simulated Denver (kden/7, 29 Dec) runways 34L and 34R stood empty for 19 minutes together while an aircraft
waited at the line and had not called Tower (33 aircraft). For 9.3 of those minutes "contact Tower" was waiting for Ground's
frequency, up to 110 seconds at a time. Ten calls asked for later were said first (#1777).

**What changed.** Ground marks "contact Tower" to a departure when the runway is empty (`Transmission.RunwayWaits`): nobody on it or over it,
and nobody in the air within 3 miles flying toward either end on its centreline (`standsEmpty`). What cannot be measured counts as in
use. In the line for the frequency a marked call counts as having waited two minutes longer (`runwayLead`). It goes ahead of the
ordinary calls to the console's own aircraft of the last two minutes, and not of an older one, so none waits for ever.

**What stays.** Alerts and instructions for separation go first. Real pilots go before all of it, and among themselves in the order they
called: the mark does nothing for one of them. The frequency must still be clear. What the same aircraft was told earlier and has not
heard goes up the line with it, because a pilot sent to Tower first would never hear it.

**What it costs.** The calls it passes wait one call longer each time. How much of the 9.3 minutes it wins back is not known.

**Tests.** `TestContactTowerSaysWhenAnEmptyRunwayWaitsForIt`, `TestACallAnEmptyRunwayWaitsForGoesAheadOfNewerRoutineOnes`,
`TestACallAnEmptyRunwayWaitsForTakesItsOwnAircraftsCallsWithIt`. Not flown and not verified in the simulator.

## G182: "readback correct" is not said in the United States

**What was found.** In two measured hours of a simulated O'Hare Ground frequency (121.85) "readback correct" was said 49 and 55 times. With
the silence after each it took 209 and 241 seconds, 6 to 7% of the hour.

**The rule.** FAA JO 7110.65 2-4-3 has the controller make sure that what is read back is right, and 3-7-2 has them ask for a hold
short that was not read back. Neither paragraph gives words for a readback that is right, and nor do 4-3-2 and 4-3-3.

**What changed.** At a field under the FAA standard Ground says nothing to a right readback (`ground_readback_correct`). The
instruction is recorded as read back and its reminder ends, as before, so the taxi lights still come on. A wrong readback is
corrected, a missing hold short or callsign is asked for, and nobody reading back is still reminded. Every other country, and a field
that names none, hears what it heard before. What their orders say has not been looked up.

**What it costs.** A pilot no longer hears that the readback arrived. One that was not heard shows itself, because the reminder comes.
One the model wrongly takes for right does not: silence follows, where "readback correct" was said before. That was no better a
check, since it was the same wrong reading said aloud. The dropped taxiways and hold shorts of G74 are still checked in code.

**Tests.** `TestARightReadbackIsNotAnsweredInTheUnitedStates`, `TestAWrongReadbackIsStillAnsweredInTheUnitedStates`. Not flown and not
verified in the simulator.

## G166: one that starts beside another's way is stopped with its taxi

**What happened.** In the same model OUT116 stood 72 metres from the way of OUT113 with its taxi in line to be said for 65 seconds.
OUT113 took the junction ahead of both meanwhile. Nothing was said to OUT116, because a hold is only for one that moves. It
rolled, was told to hold four seconds later, and stopped 36 metres from OUT113.

**What changed.** An aircraft that has yet to move on its taxi is told to hold at once, where another has taken the junction and is
coming, and it could not stop clear of that one's way once it rolls. It goes on when the other is through, as after any hold.

**Safe because.** The hold is one for separation, which takes what already waits for its aircraft along ahead of it. So it is never heard before
the taxi, which would lift it.

**What pilots hear.** "Taxi to runway three four right via ...", and then "hold position, B737 ahead".

**Test.** `TestOneThatStartsBesideAnothersWayIsStoppedBeforeItRolls`. Not verified in the simulator.

## G167: "continue taxi" names the one that stands there for it

**What happened.** OUT165 was told to give way at Hotel. By the time it was sent on, Ground had put it first, and OUT160 stood 45 metres from
the junction for it. Its pilot still gave way to whoever was near the junction, so both stood, and the field behind them.

**Why.** Only the answer to a pilot who reports traffic named the one that holds (`Passing`). The ordinary "continue taxi" did not. The
answer was given once, waited 80 seconds for the channel and was dropped as stale after 20.

**What changed.** The ordinary one names it as well: of those that stand for this aircraft, the one nearest the junction it was told to give
way at.

**Safe because.** Which aircraft is named changes nothing that is said or cleared. The pilot passes it only while it stands at least 45 metres
from the junction, and still stops for anybody else.

**How sure.** Seen in the taxiing model only. Nothing in kden/7 and kden/8 shows a pilot kept there by it.

**Test.** `TestOneSentOnIsToldWhoHoldsForIt`. Not verified in the simulator.

**Left open.** One held short of its stand (`RampHeld`) is not put in order at junctions, so its "continue taxi" names nobody.

## G168: one sent on after a hold, into the way of one that took the junction since

**What happened.** On the taxiing model at Denver OUT211 stood 75 metres from Hotel behind a third aircraft. Its "continue taxi" was
heard 100 seconds after it was decided, on a full channel. OUT214 had taken the junction by then. OUT211 rolled, was told to hold at once,
and stopped 28 metres from OUT214. Seven aircraft stood behind them to the end of the run.

**What changed.** G166 counts for an aircraft that has been sent on after a hold as well, as long as it stands: "hold position" follows the
"continue taxi" it may still have to hear.

**Safe because.** It only adds a stop. It ends when the other is through, as any hold does.

**Test.** `TestOneSentOnIntoAnothersWayIsStoppedBeforeItRolls`. Not verified in the simulator.

## G169: the second is told as soon as the first has the junction

**What happened.** On the taxiing model at Denver OUT159 took the junction of Golf and Whiskey Alpha with OUT156 218 metres from it on the
other side, as far away as itself. OUT156 was told only at 156 metres, since one still rolling may be through before the other has to stop. The channel was busy, the
hold was dropped as too late after 14 seconds, and the two passed 11 metres apart.

**What changed.** The hold waits only where the first is out of the junction by the time the second has to stop, both at the speed they
have. Otherwise the second is told at once, which here leaves it 22 seconds to hear it.

**Safe because.** The same stop is said sooner. The hold ends when the first is through, as before.

**Test.** `TestTheSecondIsToldAsSoonAsTheFirstHasTheJunction`. Not verified in the simulator.

**Left open.** Two still locked in the model. OUT202 heard its taxi, rolled, and heard the hold decided two seconds before that 22
seconds later, 100 metres on. Only a stop in the taxi itself would come in time.

## G170: a "continue taxi" the channel had no room for is said again

**What happened.** On the taxiing model at Denver OUT169 reported traffic at Hotel. It was first there, and was answered with "continue taxi", naming
OUT170. Those words are too old after 20 seconds, and the channel was busy, so they were dropped. A pilot reports once. OUT169
stood for 37 minutes, with ten aircraft behind the two. OUT165 (G167) had lost its answer the same way.

**What changed.** An answer dropped as too old is owed (`SentOnOwed`), and is given again on the next report, where the aircraft still stands and is still
first. It keeps its place in line for the channel.

**Safe because.** It is decided afresh each time, from who stands where then. It ends when the words are heard, when the aircraft moves, or with a new taxi.

**How sure.** Seen in the taxiing model only. None of 2,398 such calls on the recorded flights was dropped.

**Test.** `TestAContinueTheChannelHadNoRoomForIsSaidAgain`. Not verified in the simulator.

## G171: an aircraft told to hold beside its gate was counted as parked there

**What happened.** At a simulated Denver (kden/9, 30 Dec) SKW5082 was told to hold for SKW4710, and stopped 35 metres short of Gate A64E.
In the same second Ground counted it as parked, and its taxi was over. Nobody could tell it to go on. It stood in the lane for the last 100
minutes, and SKW5348, SKW5134 and SKW4782 behind it.

**Why.** Two faults. SKW4710 was parked on its own stand, which the taxi had been planned past. And an aircraft that stands within 40
metres of its stand (`atStandMeters`) has arrived, also where it stands because Ground told it to.

**What changed.** An aircraft parked on a stand the route does not lead to is not traffic ahead (`onOtherStand`). One held has arrived only
on its stand (`onStandMeters`, 15 metres).

**What ends such a hold.** For a parked neighbour there is none. For one that has left its stand, or was stopped near it, the hold ends as any does: when
it has gone, or is no longer ahead.

**Why it is safe.** Of the 165 holds of that flight eight were for a parked aircraft, five of them for SKW4710, each at 0 metres from its
stand. One that moves, or stands further than 15 metres from a stand, still counts. Of the 15 taxis that ended with a hold open, seven others were at a
gate, all within a metre of the stand, and end as before. Seven had taken off.

**Tests.** `TestAnAircraftIsNotHeldForOneParkedOnAnotherStand`, `TestAnAircraftHeldShortOfItsStandKeepsItsTaxi`,
`TestAnAircraftOnItsStandHasArrivedThoughHeld`. Not flown and not verified in the simulator.

## G172: a taxi named the aircraft it follows, and not the one standing at a junction before it

**What happened.** At a simulated Denver (kden/9, 30 Dec) UAL405 had stood for 40 seconds 33 metres short of where Hotel joins Alpha Sierra. SWA1661 got
its taxi through that junction from 419 metres away: "follow the CRJ2", which was past it. "Hold position, B739 ahead" was decided at 228 metres
and heard 27 seconds later. SWA1661 stopped in the junction, 39 metres from UAL405, and they needed 44 to pass. Nobody passed there again. Two
hours later 34 aircraft stood behind the two.

**Why.** A taxi that joins another's route says "give way to" it, and the pilot stops short of the junction without another word. One that
also follows somebody was told only that.

**What changed** (`standAtJoin`). Where another aircraft stands within 65 metres of a junction before the leader, with no room to pass it, the taxi
says to give way to that one. Its pilot stops 50 metres short and goes on once the junction is free.

**Why not a hold from further out.** The code allows 23 seconds from deciding a hold to the aircraft standing. Of 528 holds for a rolling aircraft in
kden/7 to kden/9 nine in ten took 21.8 seconds or less. The 35 of SWA1661 are the slowest one in twenty. Allowing for them would stop many more aircraft early.

**What a pilot hears.** "Give way to the B739" in place of "follow the CRJ2". Nothing is said that was not said before.

**Safe because** the taxi is the same and no hold is dropped: Ground still says "hold position" where it did.

**Tests.** `TestATaxiSaysToGiveWayToOneStandingAtAJunctionBeforeTheLeader`, where the pilot hears nothing after its taxi, and
`TestATaxiFollowsPastOneStandingClearOfItsWay`. Not flown and not verified in the simulator.

## G173: two aircraft were each told to give way at one junction

**What happened.** At a simulated Denver (kden/10, 30 Dec) SWA1838 was told at minute 12.5 to give way to FFT2907 where Hotel meets
Alpha Alpha. FFT2907 was through half a minute later. At 13.6 SWA4428 was told to give way to SWA1838 at the same place. The first "hold
position" for each waited 16 seconds for the channel and was not said. Each stopped by itself, 54 metres short. The way of one passed 42
metres from the other, and they needed 44. 33 aircraft stood there at minute 179.

**Why.** A taxi that joins another's route says "give way to" that one, whatever that one was told. A pilot who gives way at a junction waits
for whoever comes to it, and not only for the aircraft Ground named.

**What changed** (`gives_way.go`). With a taxi that says "give way", Ground marks the junction among the pavement the flight holds. Another
taxi that joins there is not told to give way to a flight with that mark. It is told to give way to the next one that has none, or to nobody.
The mark goes with the pavement, or with the next taxi.

**Why an old "give way" does not end by itself.** The pilot still has it, and Ground would count on an aircraft that stops. With SWA1838's
taken away in the recorded minutes, the two still stood in each other's way.

**What a pilot hears.** The same taxi, without "give way to the B38M" where that one gives way itself, or with another aircraft named.

**Safe because** the order at the junction is still settled there, and "hold position" is still said as before. The mark refuses nobody any
pavement. If it cannot be stored, both are told to give way, as before.

**Effect.** Of 324 departure taxis of kden/9 and kden/10 asked again, 17 change: 8 name nobody and 9 another aircraft. In the taxiing model,
24 streams of three hours against main: take-offs 41.8 to 44.6 an hour (+2.8, range -0.1 to +5.6), pairs under 15 metres 8 to 2, under 25
metres 21 to 13, groups locked for good 18 to 5. The median taxi out is 0.25 minutes longer (0.04 to 0.47).

**Limits.** The stop 50 metres short is too near at some junctions, and one aircraft that gives way can still stand in the other's way there.
Six of 39 streams with this change still locked for good.

**Tests.** `TestNobodyIsToldToGiveWayToOneThatGivesWayThere`, from the recorded places and with nothing heard after the taxi, and
`TestTheMarkOfAGiveWayGoesWithItsTaxi`. Not flown and not verified in the simulator.

## G184: the mark of an arrival that has not moved yet was never stored

**What happened.** G154 marks an arrival given its route where it stands, so that nobody is taxied through it. None of the taxis recorded in
kden/10 and kden/12 has the mark.

**Why.** The mark had no movement, and the shared authority refuses a zone without one. The refusal only meant "not marked". The tests' own
authority did not check, so they passed.

**What changed.** The mark carries its flight as its movement. The tests' authority now refuses what the real one refuses.

**Decision.** The check is in the tests' authority and not in one test, so that no other mark can fail this way unseen.

**What a pilot hears.** A taxi past such an arrival is held or goes another way, as G154 meant.

**Tests.** Those of G154, now against an authority that checks. Not verified in the simulator.

## G186: two that lock at a junction because one was told to stop too late

**Seen.** kord/30, a simulated O'Hare, minute 32, where Golf Golf meets November (n700). AAL873 (A319) had been told to give way to DAL2251,
which was long through. 117 metres before the junction it was told "hold position, CRJ7 ahead", for GJS4613, 268 metres away. It stopped 35
metres short. That left GJS4613 no room, so it was held too, and it stopped 33 metres short. Neither moved again for two and a half hours, and
42 departures stood behind them.

**Why.** An aircraft told to give way waited for anyone who comes to the junction within 300 metres. Nobody asked whether it could still stop.
At 15 knots Ground counts 181 metres for that. The way out for two that are locked (G163) asked for 35.6 metres to pass AAL873, and there were
35.0. It counted the longer half of the standing aircraft on every side. For AAL873 that is half its wing, and it pointed at the junction with
its nose.

**What changed.** In `join.go`, one that gives way and rolls and is nearer than it needs to stop no longer waits for that reason. The usual
order at a junction decides, and the other can still be held with room. In `standoff.go`, room to pass a standing aircraft is also measured
from its nose, its tail and its wingtips, along the taxiway it stands on. The clearance is the FAA's, as before.

**What a pilot hears.** No late "hold position" at a junction where they are nearly through. One of two that are locked hears "continue taxi".

**Safe because** no clearance is smaller. An aircraft that stands, or that can still stop, gives way as before. The ends are only counted where
the next place on its route is further off than its nose and it points there within 10 degrees, so one that stopped in a turn is not counted.

**Effect.** Taxiing model at Denver against main, 12 streams of three hours: groups locked for good 10 to 2, in 4 streams and in 1, and the
aircraft in them 55 to 7. Take-offs 40.9 to 42.4 an hour (-2.7 to +5.7), pairs under 25 metres 6 and 6, under 15 metres 4 to 3, median taxi out
9.2 minutes in both.

At O'Hare the model shows no gain. 13 streams (1021 to 1033): groups locked for good 12 to 15, in 6 streams and in 5. Take-offs 54.1 to 53.9 an
hour (-5.3 to +4.8), pairs under 25 metres 41 and 41, under 15 metres 5 to 3, median taxi out 9.3 to 9.5 minutes. The first nine streams alone had
shown 8 groups to 3 and the last four 4 to 12, so one lock starts others and the count swings. The lasting locks of those four begin with an
arrival held for a push, a wait for the way past a crossing, and two locked at a junction, and this change had let none of those aircraft go. In one
of the 41 pairs it had let one go for the other, at another junction three minutes before.

**Evidence from a second flight.** At a simulated Denver (kden/13) LYM3102 and UAL1836 locked at 52.9 where Golf Romeo Echo Echo November meets
Hotel, and 36 aircraft stood behind them at the end. UAL1836 gave way and was told to hold 127 metres before the junction. Both taxis were
replayed from their places at 51.7, with the pilot's reaction set to the 15 seconds recorded and its sight to the 160 metres it has live:

| | UAL1836 | LYM3102 | Both |
| --- | --- | --- | --- |
| recorded | stops 9 m from the junction | stops 37 m from it | locked for good |
| replay before G186 | stops 8.6 m from it | stops 34.9 m from it | locked for good |
| replay with G186 | is not stopped | holds, then follows | through, never nearer than 63 m |

At 9, 13 and 17 seconds the replay did not lock before G186 either. This is evidence and not a test here: the tests' pilots react in 9 seconds
and see everybody.

**The model.** It counted a reminder that was dropped unsaid as spoken. One with two hold-shorts takes longer to say than a reminder is good
for, so it was never said, and the aircraft stood at its line. That is corrected in these numbers. Those written here before it are too high in
groups locked.

**Limits.** Two that stand where neither has the room are still locked. Ground has nothing to say to them.

**Tests.** `TestOneTooNearToStopGoesFirstThoughItGivesWay` and `TestOneLockedAtAJunctionGoesPastTheNoseOfTheOther`, with the recorded taxis
and places. Not flown and not verified in the simulator.

## G187: a push was approved onto the last aircraft pushed off that stand

**What happened.** At a simulated Denver (kden/13, 31 Dec) SWA2251 was pushed off gate A60 at 91.49 and waited there for its taxi. UAL1029 took the
gate and was approved the same push at 122.62. It was pushed onto SWA2251, and neither moved again.

**Why.** The point a push stops on was held against every push from another stand. Two off the same stand were one movement to the shared
authority, which lets the same movement queue. The look for traffic on the way (`pushBlocked`) took SWA2251 for parked: it stood 23 metres from
the point of gate A64D, and within 40 metres counts.

**What changed** (`pushStops`). The points a push goes over, ends on and faces are held against every other flight. They are given back when the
one that was pushed gets its taxi or leaves, as before.

**Decision.** The pavement decides, and the 40 metres stay as they are. "Parked only when really on a stand" was considered and left out: that check
(`onOtherStand`) allows 15 metres and the distance to the nose gear, and by that SWA2251, 23 metres off, may still have been on A64D.

**What a pilot hears.** "Hold position, expect pushback" while the last one off the stand still waits there.

**Test.** `TestTheNextPushOffAStandWaitsForTheLastOne`, from the recorded places. Not verified in the simulator.

## G189: an aircraft told to hold was reminded to taxi

**What happened.** At a simulated Denver (kden/13, 31 Dec) UAL1079 was told "continue taxi to Gate B65" at 154.96 and "hold position" two seconds
later. It read back the hold, and was then told "verify taxi instructions, continue taxi to Gate B65" five times. Ground decided 39 such reminders
in that flight for an aircraft that was held, 38 of them after it had read the hold back. Some were dropped before they were said.

**Why.** The clock for a taxi's readback ran on, and did not ask whether the aircraft had been stopped since.

**What changed.** While an aircraft is held for traffic the clock is only started again. It is asked once it has been told to continue.

**Decision.** A taxi with a hold short is not chased either. The aircraft stands, and is asked for its hold shorts at the line as before
(`askForHoldShorts`).

**What a pilot hears.** Nothing that contradicts "hold position" while it stands.

**Test.** `TestAnAircraftToldToHoldIsNotRemindedToTaxi`. Not verified in the simulator.

## G190: the recording did not say whose pavement an aircraft waited for

**What happened.** At a simulated Denver (kden/13, 31 Dec) SWA489 waited on Hotel for 72 minutes for "reserved", UAL1079 for 26 at the line for 35L,
and SWA264 for 6 while Tower asked 25 times for its way on. Nobody could say afterwards who had that pavement.

**What changed** (`way_refused.go`). `ground.taxi_held_for_traffic` and `ground.pushback_held` name the holders in `by`. While an aircraft waits,
before its taxi or for the way past a crossing, `ground.way_refused` says who it waits for each time that is somebody else.

**Decision.** An event for each change and not for each refusal: one aircraft was refused 2,371 times. The names are kept in Ground's state only to
see the change, and nothing is decided from them. A push says it once, when it is held.

**What a pilot hears.** Nothing different.

**Tests.** `TestWhoHasTheWayPastACrossingIsRecordedOnceForEach`, `TestAHoldForPavementNamesWhoHasIt`.

## G188: a gate was given to a second arrival while the first was still taxiing to it

**What happened.** At a simulated Denver (kden/13, 31 Dec) UAL1047 was given gate A52 at minute 50.7. At 81.9 Ground gave A52 to SWA2079, which parked
there. UAL1047 was told "continue taxi to Gate A52" at 93.2 with SWA2079 on it, stood 75 metres off until SWA2079 left again under its next callsign, and
parked at 135.2. SWA2251 waited behind it.

**How often.** 19 gates in two flights: 10 of the 97 Ground gave in kden/12, and 9 of the 87 in kden/13. The first arrival had been given the gate 30.1 to
57.5 minutes before. The fleet put 4 more departures on a gate an arrival was taxiing to, 30.2 to 34.0 minutes after it was given.

**Why.** Ground holds the gate for 30 minutes in the shared stand authority and never held it again. Of 139 taxis to a gate that ended, 18 took longer.

**What changed** (`gate_kept.go`). Ground holds the gate again every 10 minutes while the taxi to it is in force, on the aircraft's position reports. They
come while it is on Tower's channel too. An aircraft nothing is heard of still loses its gate after 30 minutes. Where somebody else has the gate all the
same, held or parked on it, the arrival is given another. Where there is none it can be sent to now, it keeps its taxi and Ground looks again after 15
seconds.

**What a pilot hears.** "UAL1047, Gate A52 is occupied, taxi to Gate A48 via ...", the words a pilot who asks for an occupied gate already hears. It now
also comes without being asked for, and only on Ground's channel.

**Decision.** The hold is renewed and not made longer. The longest taxi took 84 minutes, and a hold that long would keep a gate from everybody after a
console died.

**Safe because** the new taxi is planned, held for traffic and reserved like any other, and the old one stays in force until the new one is given.

**Decision.** An aircraft on the gate counts even when it is about to push. The arrival is sent to another gate at once and does not wait for the push,
which can be held for a long time.

**Limits.** Where no other gate can be given, it does wait.

**Tests.** `TestAnArrivalKeepsItsGateHoweverLongItsTaxiTakes`, with the recorded order of things, and
`TestAnArrivalWithAnotherAircraftOnItsGateIsSentToAnotherGate`. The field is the test one, not Denver. Not flown and not verified in the simulator.

## G196: arrivals were pushed back and took off again

**What happened.** At a simulated Miami (kmia/2, 1 Jan 2027) 20 of the 29 arrivals off 08L made "request pushback" their first call to Ground. It was approved.
They were pushed, taxied out to 08R and were cleared for takeoff as the same flight. AAL1593 was given to Ground at 03:45:27, asked for the push 20 seconds
later, had its taxi at 03:48:15 and was in the air again at 03:58.

**Why.** All 20 stood at the end of one exit, 11 to 27 metres from a charted stand ("Miami Tech"). Within 40 metres Ground takes an aircraft to be on
the stand, and there it offers the push before it looks at anything else. A simulated pilot makes the first call offered. Ground was told of each landing,
by Tower's hand-on, and only noted that it had lent nobody.

**Why not before.** In kmia/1 (27 Dec) the arrivals off 08L turned off to the south, 376 metres from that stand. None was offered a push.

**What changed** (`landed.go`). Tower's hand-on of an aircraft that Ground had not lent for a crossing is a landing. In kmia/2 and kden/14 that held for
all 136 of them, and all 61 crossings were loans. Ground keeps it until the aircraft has parked. Until then the gate is the first call offered, and no
push and no taxi out are. A push asked for in words is answered "no pushback required, advise ready to taxi". A taxi asked for without saying where to
goes to a gate.

**Parked** is stopped at the stand Ground sent it to. It is also standing on a stand more than 150 metres from where Tower gave it over, for a pilot who
went in without asking. Of 230 arrivals none had gone more than 66 metres at the first call.

**Decision.** The filed plan is not used. It can be missing, and for a pilot who comes back to the field they left it says the opposite. An aircraft
nobody gave to Ground after a landing is offered what it was before, as at a gate where a session starts.

**Decision.** A pilot who names a runway in words is still given the taxi to it. That is their own choice, and nothing offers it.

**Limits.** Without a Tower nobody tells Ground of a landing. Parking by oneself within 150 metres of the exit is not seen, and the taxi to the gate settles it.

**Known limit, left as it is.** Whether another aircraft is parked is still asked of its place alone (`parkedBeside`, `standingNear`, 40 metres). One that stands
at the end of that exit, 25.80533, -80.27984, can be taken for parked, and a taxi can be planned past it. No case was seen.

**Not this.** ENY4067 took off again from Green Bay (kord/28). Ground sent it to gate A6, and Tower took "A6" for runway 6 when it crossed runway 18.

**Tests.** `landed_test.go`, with the place at Miami. Not flown and not verified in the simulator.

## G198: an arrival bound for gate F12 was given to Tower to depart from runway 12

**What happened.** At a simulated Miami (kmia/3, 1 January) FFT2676 landed, was taxied to gate F12 and stopped short of runway 12 on the way. Ground offered
it to Tower with the purpose "departure", Tower cleared it for takeoff, and it left again. AAL3192 did the same in kmia/2, also for F12. In kmia/1, kden/13,
kden/14, kord/28 and kord/30 there was none.

**Why.** An aircraft stopped short of a runway is a departure where its taxi ends at that runway. Ground compared the name of the destination with the name
of the runway, and read as a runway "F12" is 12. Nobody asked whether the destination was a runway at all (`arrivalsFor`).

**What changed.** Only a taxi to a runway is a departure. One to a stand is offered for the crossing, whatever number the stand has.

**What a pilot hears.** Such an arrival is cleared to cross, and goes on to its gate.

**Tests.** `TestAStandNumberedLikeTheRunwayInTheWayIsNoDeparture`. Not flown and not verified in the simulator.

## G199: a taxi to stand 14B, planned again, could go to runway 14

**Not seen in a recording.** It was found by reading, on the way to G198.

**What could happen.** Ground plans a taxi again when the pilot takes a wrong turn, when it is sent round traffic, when its gate is no longer free, and when
the instruction was never heard. It asks for the destination in the words a pilot would use. For a runway it says "runway 22". For a stand it gave the
name alone, and a stand named "22" or "14B" was then read as that runway. 1,127 stands at 822 fields of the installed data can be read so, among them at Boston
and LaGuardia.

**What changed** (`destinationSlot`). Ground says "gate" before a stand, and a place said to be a gate is never a runway. The word is left out again when
stands are compared by name, so "gate North Ramp" is the North Ramp. A "say again" for a taxi that was never heard uses the same function.

**Limit.** A pilot who says only "22" still gets the runway.

**Tests.** `TestAStandPlannedAgainIsTheStandNotARunway`. Not flown and not verified in the simulator.

## G200: arrivals at the end of an exit waited for an aircraft parked on the stand ahead

**What happened.** At a simulated Miami (kmia/3, 1 January) AAL1448, AAL1240 and AAL2318 landed on 08L, stopped at the end of the exit and asked for the gate.
Each was told "hold position, traffic" and stood there for 30 minutes, until its session ended. AAL2344, and the same aircraft as AAL1851 on its next flight,
was parked on the stand ahead of them from minute 19 to 152.

**Why.** A taxi begins at the charted place nearest the aircraft. Here that is the stand Miami Tech, 25 metres ahead, and the last point of the taxiway is 49
metres behind. So the route led from the stand. An aircraft parked beside a route does not block it, except on the stand the route leads to or from, where it
has to move first. AAL2344 stood on what Ground took for the arrival's own stand, and an aircraft that stands there with no taxi is waited for.
Until G196 arrivals here were pushed back instead.

**What changed** (`startFor`). The route of an aircraft that has landed and not parked begins at the nearest taxiway point or hold line with no runway between,
also when a stand is nearer. Only where it is sent to that very stand does it begin there.

- The point may be behind the aircraft, as here. All the charted pavement is behind it then, and the pilot turns round, as before.
- With no such point within 250 metres the route begins at the stand as before, and waits for whoever is parked there.

**A stand in the middle of a route.** Each stand of the eight recorded fields is joined to one segment only, so no route can pass over one. Nothing was changed there.

**Limits.** An aircraft whose landing Ground does not know of still begins at the stand. The turn is made beside the parked aircraft, 39 metres off at Miami.
Where several stands share a name, as the seven called Miami Tech do, asking for that name can still lead to one that is taken.

**Tests.** `TestAnArrivalBesideATakenStandTaxisFromTheTaxiway`, `TestAnArrivalSentToTheStandBesideItGoesStraightThere`,
`TestWhereTheTaxiOfAnArrivalBesideAStandBegins`. Not flown and not verified in the simulator.
