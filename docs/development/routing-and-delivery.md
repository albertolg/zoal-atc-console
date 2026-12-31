# Routing and delivery

Four packages surround the controllers. `routing` and `activation` produce
controller inputs. `transmission` and `conversation` consume controller
outcomes. None of them reads what a pilot meant or changes what a controller
said.

```text
stt-completed ─► routing ─┐
                          ├─► controller-input-<role> ─► runtime ─► controller-outcome-<role>
telemetry, timers,        │                                              │
outcomes ─► activation ───┤                                              ├─► transmission ─► egress
                          │                                              ├─► activation (timers, coordination)
delivery-result ─► transmission (acknowledge) ─┘                         └─► conversation
```

## `internal/routing`

Answers one question: on this channel, from this aircraft, which position is
being called?

| File | Contents |
| --- | --- |
| [`directory.go`](../../internal/routing/directory.go) | `Directory`, built over the navdata dataset. Station and airspace lookups. |
| [`directory_enroute.go`](../../internal/routing/directory_enroute.go) | The centres and oceanic positions in it, placed by airspace. |
| [`combined_roles.go`](../../internal/routing/combined_roles.go) | A role the field does not publish, bound to the position that works it. |
| [`custody.go`](../../internal/routing/custody.go) | `Directory.Calling`, the single entry point for "who is this call for". |
| [`addressee.go`](../../internal/routing/addressee.go) | Which position a channel is, where the aircraft is: what `Calling` falls back on when no position has the flight. |
| [`sector.go`](../../internal/routing/sector.go), [`sector_prompt.go`](../../internal/routing/sector_prompt.go) | `Directory.Working`: at a field that publishes several positions for one role, which one works an aircraft where it is. This reads the published position names with the language model. |
| [`ground_area.go`](../../internal/routing/ground_area.go) | The same question for Ground, answered first and with no model: the part of the field each Ground position works, from the preferences table, the published names, or strips along the main runways (`docs/architecture/traffic-flow.md`, "Ground by area"). |
| [`gate.go`](../../internal/routing/gate.go) | The same question for arrivals where the names do not say: split by the gate the aircraft comes in over. |
| [`approach_share.go`](../../internal/routing/approach_share.go) | An arrival's first handoff to Approach shared by load, and the position a flight was already told. |
| [`sequencer.go`](../../internal/routing/sequencer.go) | The `Sequencer` port: `Offer`, `Sweep`, `Abandon`. |
| [`worker.go`](../../internal/routing/worker.go) | `Worker`, which turns each completed transcript into one controller input. |

### The directory

`Directory` is used by several components for different questions:

- **Routing** asks `Calling` to assign a transcript.
- **Controllers** receive it as `contract.Stations`, `Airspace`,
  `Jurisdictions` and `TerminalAreas`, so "contact Ground one two one point
  niner" names the published channel and a radar controller knows whether a
  climb is its to give.
- **Activation** uses it to place a role's station for a timer or
  coordination input.
- **Transmission** uses `Host` so a combined position speaks in one voice.

`cmd/console` builds two directories over the same dataset. The one routing
uses has no model, because assigning a transcript must never wait on a
provider. The one controllers receive as `contract.Sectors` has the model.

Key methods:

| Method | Answers |
| --- | --- |
| `Addressee(facility, channel)` | Which role answers an uncoordinated call on this channel at this airport. Configuration only; never phase of flight. |
| `AddresseeAloft(...)` | The same for an aircraft not at an airport: airspace first for centre and oceanic positions. |
| `Resolve(facility, role, tunedTo)` | One role's station at an airport. A combined station binds a missing role to its host's channel and marks `CombinedWith`. |
| `Controller(lat, lon, alt)` | The position owning the smallest airspace volume containing the point. |
| `Covering(lat, lon, alt)` | Every position whose volume contains the point, smallest first. |
| `InTerminalArea(airport, ...)` | Whether a point is inside the airport's published terminal airspace. |
| `Handed`, `HandedAtField`, `Reaches` | Whether a named position works this channel within reach of the aircraft. |

### Custody order

`Calling` resolves in this order:

1. The position the last handoff named, if the pilot is calling on the channel
   that handoff told them to use and the aircraft is within that position's
   reach.
2. A position that has already been working this flight, on the same
   conditions.
3. Otherwise geography: `AddresseeAloft` by where the aircraft is.

On a channel two roles share, a role still waiting for a readback receives the
transmission before the role the aircraft was handed to. Activation writes the
custody record (`Handoffs`); routing only reads it.

### Sharing arrivals by load

The arrival gate chooses an Approach position and does not see how busy it is.
In a simulated O'Hare (kord/20, 25 December 2026, before minute 96) 119.0 said
270 instructions and never said 170 more, with 12 aircraft on it at once on
average; the other three had about 4 each and missed 15 between them. In kord/19
the full one was 124.7 (#1574). So `Directory.Working` answers for Approach in
this order:

1. **Already told.** The flight's last handoff named an Approach position at this
   field, and it has not been handed away since: that position, open or not.
   Tower's handoff of a go-around names only a channel, so it is matched by that.
2. **Going around** (`SectorQuery.GoAround`, which only Tower sets): the open
   position that last worked the flight. Closed, or none on record: the gate.
3. **Being handed over now** (`SectorQuery.Handoff`, which only Center sets, for
   an arrival or an emergency landing), at a field split by gate:
   an open position that has worked the flight keeps it. An offer counts as
   work, so one waiting for its answer is not made again to somebody else
   because the load moved. Otherwise the gate's position, unless its channel was
   held at least 50% of the last five minutes (`reliefBusy`) and 30 points more
   than the quietest open one (`reliefMargin`), which then gets the aircraft.
4. **Anything else**, such as a departure sent to Approach, the
   landline or a pilot asking for a frequency: the gate, and never the load.

The record is the custody activation keeps in Redis (`DirectoryConfig.Handoffs`),
so every console gives the same answer. A flight with no record, or a record or
load that cannot be read, gets the gate's position. A real pilot and an aircraft
the console flies are answered alike. Departure is shared as below.

- **A frequency asked for before the handoff can differ from the handoff's.** The
  lookup says the gate's channel, and the load may send the aircraft elsewhere
  when it is handed over. The handoff is the instruction.
- **The record follows the commit.** Activation writes it from the committed
  outcome, a moment after the words are decided. A second mayday answered within
  that moment could be shared by load again.
- **A landline call counts as work.** Where Center has phoned an Approach position
  about an arrival, that position gets the aircraft, however busy it is.
- **Two positions then work one corner**, which costs coordination, so the margin
  is wide. The assignment was replayed over both flights before minute 96, with
  every aircraft flying and talking as recorded. That does not show what the
  aircraft would have done instead. Channels in the order 119.0, 121.15, 124.35, 124.7:

| | kord/20 before | after | kord/19 before | after |
| --- | --- | --- | --- | --- |
| Mean aircraft at once | 12.1, 3.8, 3.7, 4.9 | 7.9, 4.8, 5.5, 6.4 | 8.0, 2.1, 4.4, 9.9 | 5.4, 5.8, 4.9, 8.4 |
| Most at once | 16, 6, 8, 8 | 12, 8, 8, 12 | 16, 5, 8, 15 | 9, 8, 7, 14 |
| Close pairs across two positions | 107 of 147 | 104 | 71 of 129 | 83 |
| Handoffs moved | | 15 of 57 | | 17 of 59 |

**Why a go-around goes back.** It is over the airport, about a mile from its
centre, so its bearing says which runway it was landing on and not which gate it
came over. In kord/19 from minute 96, Tower sent 27 of 30 to 124.35, at bearings
of 44 to 64 degrees, and 124.35 had 37 aircraft at once. The same replay with the
load rule on, without and then with go-arounds returning:

| | kord/19 to 96 | with | kord/19 from 96 | with | kord/20 to 96 | with | kord/20 from 96 | with |
| --- | --- | --- | --- | --- | --- | --- | --- | --- |
| Go-arounds sent to each | 0, 1, 5, 3 | 3, 0, 0, 6 | 0, 1, 27, 2 | 7, 8, 3, 12 | 0, 0, 4, 5 | 2, 4, 2, 1 | 0, 0, 7, 5 | 4, 2, 1, 5 |
| Most at once | 9, 7, 7, 14 | 9, 7, 7, 13 | 10, 7, 31, 15 | 10, 11, 19, 21 | 12, 8, 8, 12 | 13, 8, 9, 8 | 7, 4, 10, 11 | 6, 5, 11, 11 |
| Sent to a channel held 50% or more | 3 of 9 | 7 of 9 | 27 of 30 | 18 of 30 | 5 of 9 | 4 of 9 | 5 of 12 | 1 of 12 |

It needs the load rule: without it, 124.7 would have had 35 at once in kord/19.
kord/20 from minute 96 is not clean, because the Mac was overloaded.

"Last worked" is the custody record's one entry for Approach, the position whose
Approach controller last committed a decision about the flight. A position that
was only phoned or offered the aircraft is overwritten by the one that then works
it. In all 65 go-arounds Tower handed to Approach in the two recordings, at every
field, that entry was the position that last spoke to the aircraft on Approach. One thing can
make it wrong: a late delivery result for an earlier position writes that
position back, which was seen after an aircraft changed Approach position. The aircraft then goes to a
position that worked it before the last one.

### Sharing departures by load

Delivery puts the departure frequency in the clearance: the one the runway flow
publishes, where it does. O'Hare's flows name 127.4 for every runway, though it
publishes 125.0 and 125.4 too. The clearance is given before the pushback, when
nobody can say how busy that channel will be, so Tower asks again as it hands the
aircraft over (`SectorQuery.Handoff` with `Cleared`, `departure_share.go`). The
answer is the cleared frequency, unless its channel is far busier than the quietest
open position's, by the same two limits as an arrival's gate. A load that cannot be
read leaves the cleared one. Asking is also what opens more positions: before, nobody
asked, and the two others never opened.

Until then everything else that names a departure frequency (the clearance, "say
departure frequency") says the cleared one. The handoff is the instruction: Tower
keeps the channel it named, and says that one from then on.

The first published position always counts as open, so 125.0 can take aircraft at
once. The next one opens when 125.0's own transmissions wait too long, as anywhere.

**Why.** In simulated O'Hare flights kord/22 and kord/23 the first call to Departure
came 97 and 106 seconds after tuning at the median, 294 and 277 at the 90th
percentile (#1574). Both flights were replayed over the rule, every aircraft talking
as recorded, at 150 words a minute and a second for each transmission. The first
fifteen minutes are left out.

| | kord/22 as flown | shared | kord/23 as flown | shared |
| --- | --- | --- | --- | --- |
| Aircraft on 125.0, 125.4, 127.4 | 0, 0, 164 | 37, 32, 95 | 0, 0, 182 | 40, 38, 104 |
| 127.4 held, mean | 75% | 44% | 81% | 45% |
| Five-minute spells with 127.4 over 80% | 18 of 33 | 0 | 24 of 33 | 2 |

With one other position open and not two, 127.4 is held 47% and 50%, and its spells
over 80% are the same. The replay takes each aircraft to be handed over 100 seconds
before its first call, and does not show what was never said because the channel was
full. Two positions then work departures through the same airspace. They share the
record of assigned levels, as two Approach positions do.

A margin of 40 points moved about as many. One of 20 moved 19 and 22, and put 88
of kord/19's pairs across two positions.

### The worker

`Worker.Process` validates the envelope, offers the completion to the
sequencer and assigns whatever the sequencer releases. See
[Data flow, path 1](data-flow.md#path-1-a-pilot-speaks-and-hears-a-reply) for
the full sequence.

Things worth knowing when changing it:

- A turn with no speech is still sequenced, so the ordinal run stays
  contiguous, and is then dropped.
- The frequency used is the one captured at push-to-talk
  (`completion.Radio.FrequencyHz`), never the currently tuned one.
- "Nobody staffs this channel" is a debug log, not an error or dead letter.
- `refusals` reads `stt-dead-letter` and calls `Sequencer.Abandon`, so a
  refused turn does not hold up the next one for the full gap tolerance.
- `sweep` releases a turn whose predecessor never arrived after
  `DefaultGapTolerance` (30 s).
- No lock is held across model work anywhere. Ordering is applied afterwards,
  to results.

### Role, station, frequency and regime

Role, staffed Station, frequency and control regime are separate facts. A
combined station binds several independent roles to one station; it does not
merge their implementations. A towered field that publishes no Ground (or no
Delivery) is one: routing binds the missing role to the tower's (or Ground's)
channel, marked `CombinedWith`, and the controller handing over on its own
channel says "remain this frequency" (T38). Taxiing out, there is nothing to
hand over: Ground gives the aircraft to Tower without a word, and Tower answers
the call the pilot already made at the line (G69, T40). A towered field that
publishes neither Approach nor Departure is worked by the centre over it, so
both roles are bound to that centre's channel, marked `CombinedWith` center
and filed under the field (`CYQT_CZWG_CTR_APP`). They are the same
controllers as anywhere else: a transfer between seats on one channel says
nothing, the receiving seat takes the aircraft identified, and Tower gets an
IFR departure's release from that seat before the takeoff clearance (T43). A
field with no tower and no Delivery of its own gets its IFR clearance from the
centre over it the same way: its Delivery is bound to the centre's channel
(`KHDN_KZDV_CTR_DEL`) and reaches only an aircraft on the ground there, which
Delivery clears with a void time; airborne, the channel is the centre's (#1152).
A combined seat speaks
in its host's voice, because it is one person. On a channel two roles share, a
readback reaches the role still waiting for it before it reaches the role the
aircraft was last handed to: the pilot reads back what they heard. A request
that reaches the wrong one of them that way is given to Ground with the pilot's
words (`<role>.call_for_ground`) and Ground answers it, so the pilot asks once
(G91, T58, A94).

Which role answers a channel is configuration, never inference. A combined
position names the role that takes an uncoordinated call; nothing reads phase of
flight to decide who a pilot meant.

### The frequency gate, applied twice

Frequency gates addressability, not visibility. A controller may address a
flight only when the captured transmission/fresh radio fact matches its staffed
frequency. Off-frequency aircraft remain in the shared world picture and
continue to affect occupancy and conflict decisions.

The gate is applied twice, and deliberately from two different facts. Routing
assigns a transcript by the frequency captured when the pilot keyed up, because
that is who they were talking to. `internal/transmission` checks the reply
against the freshest observed frequency, because a pilot who has retuned since
will not hear it. A pilot's own call is an observation too: the radio the
cockpit read at the button counts until telemetry newer than it says otherwise,
because a telemetry pause is not a pilot leaving (A61). For the same reason a
reply waits in line, rather than going undelivered, for a pilot still
connected whose reports stopped while tuned to its channel, for up to thirty
seconds past the freshness window (`flight.Record.Paused`): into Ottawa a
sixteen-second stall dropped a "readback correct". A reply the check
stops is reported to the role as a failed delivery, never only logged, so the
role does not wait on the readback of something nobody heard. Neither check
substitutes for the other.

### Custody, not geography

Who a pilot is talking to is custody, not geography. Activation records the
position each role worked a flight from, and `routing.Directory.Calling` is
the one answer to "who is this call for", used by routing and by the STT
prompt alike. The order is the position the last handoff named, then a position
that has been working the flight, both while it works the channel and the
aircraft is within reach, and only then a call nobody can account for. That one
goes to the approach or departure of the field the flight filed to, where that
field publishes the channel and the aircraft is within its terminal reach
(#1452: filed to Queenstown, ANZ115 was worked for Wanaka, which lists the same
channel and was nearer). Any other is placed by where the aircraft is. The handed position takes a call only on the frequency
the handoff told the pilot to use, which activation records from the words of
the handoff: until the pilot calls on it they are still with the controller who
sent them, however many centres list the channel they are on. Activation
resolves a role the same way: its custody first, and custody only while the
aircraft is within that position's reach — into Sydney, Ground's last position
was Queenstown's from four hours before, and Tower's arrival handoff went
there; a handoff names the position the pilot was told to call. The simulator's nearest airport is consulted only for an aircraft on the
ground, which is the one place it is where the aircraft is talking. "New
flight" forgets custody, because one flight ID spans every flight an
installation makes. `docs/nearest-airport-audit.md` is why.

**A position told that a session ended does not hold the next flight.** The end
goes to each role with no position, and the runtime commits it at every position
still holding a record of the flight, after custody was forgotten. Those
outcomes name their position, and each wrote itself back as the one working the
aircraft. In a simulated Denver (kden/13, 31 December 2026) Los Angeles Center
was put back that way for UAL1424, which had left its sky near Las Vegas. 75
minutes later the aircraft tuned Denver Tower's 135.3 on short final. Los Angeles
publishes 135.3 too, so it was taken to be still on its radio, sent the aircraft
to Denver Approach, and Tower never gave the landing clearance. SWA2346 went the
same way in kden/12, and Minneapolis spoke to UAL1281 there. Those outcomes now
record no position. Activation knows them by the end of the event ID it gave the
input (`endedSuffix`).

**An outcome that did nothing does not take an aircraft from the position the
pilot is talking to.** Every committed outcome used to write its position into
the record. A position report is placed before the pilot calls the next position
and answered after it, so the position they had left answered with silence and
was the owner again. In a simulated O'Hare (kord/21, 25 December 2026) `KORD_GND_2`
approved DAL2570's pushback at minute 130.8, a report still with `KORD_GND` was
answered "not on my frequency" at 131.2, and every report went to `KORD_GND`
from then on: "ready to taxi" was never offered, and the aircraft stood until the
recording ended 26 minutes later. ENY4196 stood the same way for 69 minutes in
kord/20, its pushback held and never released. Ground's owner went back like
that 25 times in kord/21 and 15 in kord/20. The others were put right within 1.3
minutes, all but one only because the delivery result of the new position's
first words wrote it back.

So an outcome with no words, events, coordination or queries leaves the record
alone while the pilot is on the recorded position's channel, within its reach,
and not on the channel of the position that decided it. The role still hears
about the aircraft. A position that takes an aircraft without a word (an accepted
handoff, an arrival Tower expects) records an event, so it becomes the owner as
before, and so does the first position to work a flight. With the pilot on
neither channel, the record follows the outcome as before. The outcome's reason
text is not read: it belongs to the role.

## `internal/activation`

Carries every controller effect that is not a transmission, and every wake-up
that is not a pilot speaking.

| File | Contents |
| --- | --- |
| [`activation.go`](../../internal/activation/activation.go) | The ports it reads: `Flights`, `Stations`, `Interest`. |
| [`worker.go`](../../internal/activation/worker.go) | `Worker.Run` starts one goroutine per role's outcome stream plus the timer clock, the telemetry follower and the session follower. |
| [`outcomes.go`](../../internal/activation/outcomes.go) | What a committed outcome sets off: coordination carried, interest and custody recorded. |
| [`timers.go`](../../internal/activation/timers.go) | The `Timer` type, the `Timers` port, and firing what is due. |
| [`world.go`](../../internal/activation/world.go) | The aircraft moved, or its session ended. |
| [`behind.go`](../../internal/activation/behind.go) | Which windows of each flight's movement have been shown, and saying so when some are passed over. |
| [`runway.go`](../../internal/activation/runway.go) | A field changed runway, told to every role working an aircraft there. |
| [`facts.go`](../../internal/activation/facts.go) | Builds an input's flight, station and world view, for all of the above. |
| [`resolve.go`](../../internal/activation/resolve.go) | Which station an activation is for: custody, airspace, then the airport. |

Four loops, one output: a `contract.Input` on the role's input stream for
the flight (`runtime.InputStreamFor`): `controller-input-<role>-pilot` for a
real pilot, `controller-input-<role>` for an aircraft the console flies.

| Loop | Reads | Produces |
| --- | --- | --- |
| `followOutcomes` → `Outcome` | every `controller-outcome-<role>` | Stores or cancels timers. Carries each coordination effect to its target role. Records interest, and custody unless the outcome did nothing and the pilot is talking to another position. |
| `fireTimers` → `FireDue` | Redis timers, once per second | A `timer_fired` input for each deadline that has passed. |
| `followTelemetry` → `Reported` | `plugin-telemetry` | A `world_changed` input per interested role, at most one per two seconds per flight. |
| `followSessions` → `Ended` | `flight-session-ended` | A `world_changed` input of kind `session_ended` to every role. |

Design points:

- **Idempotent by event ID.** A timer input's ID is derived from the flight,
  role, timer ID and deadline; a coordination input's from the producing input
  and the effect index; a world change's from the flight and the time window.
  A repeat is deduplicated by the runtime rather than doubled.
- **Every flight is seen, however far behind the console is.** Different
  flights' reports are carried side by side, 16 at a time. A report only says
  that the flight moved: the input shows the flight's record as it is now, dated
  when that was observed, so several reports waiting become one input and none
  is dropped for being old. One that cannot be carried is claimed again later
  and stops nobody else. A console passing windows over logs how many, and how
  late the oldest was, every ten seconds. Until 25 December 2026 reports were
  carried one at a time and dropped once two seconds old: at O'Hare at three
  times real speed (75 reports a second at real speed) 18 to 28% were carried,
  and Tower heard nothing about some arrivals for the whole of their final.
- **A report waits up to 50 ms for its own record.** The record is written from
  the same stream by another reader, and in three simulated flights on 30
  December 2026 7 to 15% of the inputs were built before it was, so they showed
  the position before, two seconds old (#1818). When the record is older than the
  report it is read again after 10 ms and once more after 40 ms (`recordWith`).
  One still older is used as it is and dated by itself.
- **The input is only as new as the record.** `flight` and `surveillance` read
  the same reports, also side by side; if they fall behind, inputs are frequent
  and old. All three say in the log when they are behind.
- **Timers live in Redis** because the console that set one may not be running
  when it comes due. A due timer is cleared only after its input is published.
- **Interest is derived.** A role that has committed an outcome for a flight
  has state about it, so it hears about that flight moving. Nobody declares
  subscriptions.
- **A handoff is always delivered**, even when the receiving position cannot
  be resolved yet (for example a centre while the aircraft is still inside a
  terminal area). It tells the receiver the aircraft is theirs and asks
  nothing of them.
- **Session end goes to every role**, not just the roles in the interest
  record, because that record expires and controller state does not.
- **Station placement** for a timer or coordination uses the role's custody
  first, then the airspace the aircraft is in for centre and oceanic roles,
  then the airport.

### Why it works this way

`internal/activation` carries everything a controller decided that is not a
transmission: the timers it set for itself, the coordination it addressed to
another role, and the world changes it watches. All three become the same thing
— one `contract.Input` on the target role's stream — with an event ID stable
enough that firing twice is deduplicated rather than doubled. Timers wait in
Redis because the console that set one may not be running when it comes due; a
due timer is cleared only after its input is published. World changes are
throttled to one window per flight, and the window is the event ID, so two
consoles watching one aircraft produce one input. A session ending reaches every
role, whether or not a station can be resolved for it, because forgetting a
flight needs none — and every role rather than those the interest record names,
because that record expires after two hours and a controller's state about the
flight does not. A coordination is about the flight that decided it, except that
a position may tell its own role about another aircraft
(`CoordinationEffect.FlightID`): a tower is one person working both the mayday
on final and the departure lined up on its runway (#1321). A handoff is
delivered the same way: it tells the receiver an aircraft is theirs and asks
nothing of them, so the next controller not resolving where the aircraft is — a
centre over a terminal area — does not drop it. It names the position the pilot
was told to contact, so a call on a channel two centres publish reaches the one
they were sent to, and a handoff to an airport's position is delivered to that
position rather than to whatever the sky over the aircraft resolves. Which
handoff was last is decided by when each was decided (`OutcomeEvent.DecidedAt`,
kept with the committed turn), never by the order outcomes are read: one
consumer group per role reads them, and Tower's handoff read after Departure's
sent calls back to a position the pilot had left. Timers are fenced the same way
on the controller's state version. A centre or oceanic position is placed by the
airspace the aircraft is in before the airport it is nearest, because an airport
listing a centre's channel is not where that centre is working the aircraft.

Who hears about an aircraft moving is derived, not declared: a role that has
committed an outcome for that flight is a role with state about it. The record
is built from the outcomes the carrier already reads.

## `internal/transmission`

Puts a committed transmission on the right aircraft's radio and returns the
acknowledgement. It never chooses or rewrites words.

| File | Contents |
| --- | --- |
| [`transmission.go`](../../internal/transmission/transmission.go) | Ports: `Generations`, `Ledger`; the `Record` kept per queued transmission. |
| [`worker.go`](../../internal/transmission/worker.go) | `take` (queue for airtime), `drain` (speak in turn), `send` (the gates and the egress publish). |
| [`stations.go`](../../internal/transmission/stations.go) | `speak`: which stations have something waiting, each drained by one goroutine and apart from the reading. |
| [`airtime.go`](../../internal/transmission/airtime.go) | `Airtime`, `Waiting`, `Duty`. |
| [`voice.go`](../../internal/transmission/voice.go) | `Accent`, `AccentOf`, `VoicesFor`, the `Voices` port. |
| [`partyline.go`](../../internal/transmission/partyline.go) | Sends each transmission to other aircraft tuned to the same frequency. |
| [`recent_flights.go`](../../internal/transmission/recent_flights.go) | The list of flights the stations waiting for a channel share. |
| [`acknowledge.go`](../../internal/transmission/acknowledge.go) | `FollowAcknowledgements`: `delivery-result` back to the role as an input. |

### Sending

1. `takeAll` reads outcomes, a loop per role. Those that say nothing, over
   98% of them, are acknowledged together.
2. With an arbiter configured (`Arbitrated`), the transmission joins its
   station's queue in Redis and the outcome is acknowledged. The queue now
   owns the work, so a console that dies before speaking leaves enough for
   another to finish.
3. `drain` claims the station's microphone (a short lease), then says queued
   transmissions one at a time. `DutyImmediate` (safety alerts and emergency
   assistance) goes first and waits for nothing. `DutySeparation` is next: an
   ordinary climb, descent, turn or stop given to keep the aircraft apart from
   traffic (`contract.Transmission.Separates`). It waits for a clear channel
   like any other. It takes what its own aircraft was told earlier and has not
   heard up the line with it, to be said just before it, so an older level is
   never the last thing the pilot hears. After four of them in a row
   (`MostSeparationsRunning`) a routine call is next, so clearances and
   handoffs are always said. Then come `DutyRoutine` (real pilots),
   `DutySimulated`, and `DutySimulatedAdvisory` (traffic called to an aircraft
   the console flies). The order is the queue's score, not the duty's number:
   the numbers are in recorded flights and never change. Within
   `DutySimulated`, "contact Tower" for an empty runway
   (`contract.Transmission.RunwayWaits`) counts as having waited two minutes
   longer (`runwayLead`), and takes what its own aircraft is owed with it
   (`docs/ground.md` G183). One whose
   `StaleAt` has passed is not said: it goes back to the role as a failed
   delivery, `contract.DeliveryStale`, and the role decides again. A
   `DutySeparation` one goes back at once, wherever it is in line. Any other is
   dropped only when it is reached, and in order. The "verify readback" reminders
   of all seven roles rely on that: a dropped one is decided again at once, in the
   first one's place in line, only if the readback is still owed
   (`docs/departure.md` P63, `docs/approach.md` A120, `docs/tower.md` T84,
   `docs/ground.md` G115, `docs/center.md` C109, `docs/delivery.md` D68,
   `docs/oceanic.md` O3). A station
   left with something waiting is tried again every 200 ms; one with nothing in
   line is not looked at. Each look asks whether a real pilot hears the channel,
   and the stations share one list of flights for it, up to 200 ms old. Reading
   it for each station was four in five of all the lists at a simulated O'Hare.
   Only "somebody hears it" is taken from the shared list. "Nobody does" lets a
   transmission go at once, so it is read afresh.

   A safety alert skips the line, so what its aircraft was told before it, and
   has not heard, would be the last thing the pilot hears. In two simulated
   flights, Denver kden/3 and O'Hare kord/23, 29 calls that turned, climbed,
   descended or cleared an aircraft were said 4 to 50 s after an alert that had
   told it where to fly. VOI760 climbed to 10,000 feet for the alert, and then
   descended to 9,000 on the older call. So just
   before an alert that says where to fly goes out, `dropOverruled` sends back
   every older call of the same position to that aircraft that says so too
   (`flownElements`), as `contract.DeliveryStale`. All of the call goes back: a
   clearance, "radar contact" or a frequency in it is said again only if the
   role decides so. A speed or a change of frequency alone is still said, and so
   is everything after an alert that only calls the traffic. "Hold position" and
   "exit the runway" send back a take-off, line-up or crossing clearance the same
   way (`runwayElements`), and "hold position" an older "taxi" or "continue taxi"
   too (`taxiElements`), never "contact Tower". It reads the elements, never the words, so a "verify
   readback", which carries none, is not covered.
4. `send` applies the addressability gate: the flight must be connected and
   observed on the station's frequency within 10 s, or still connected with
   reports that stopped while tuned to it, for up to 30 s more. If not, the
   role is told of a failed delivery. It is not retried.
5. It allocates a generation number from Redis, unique per aircraft across
   consoles. The plugin echoes it in `speak_ack`.
6. It picks the voice. The first time a station speaks it is assigned the
   least-used voice at its facility from those with its place's accent, and
   that choice is stored. A combined station uses its host's voice.
7. It records the transmission in the ledger, settles it as said
   (`Airtime.Settle`), and publishes the `atc_reply` frame to the flight's egress
   stream (`Airtime.Publish`).
8. Other aircraft on the same frequency receive the same words with no
   generation, so only the addressee acknowledges.

**A transmission is said or reported unsaid, never both.** `Airtime.Settle`
records which, with the exact event to publish and its stream, only for the
console holding the station and only once. The event is published after that,
because its stream is on another Redis key and one script keeps to the station's.
A console that stops anywhere after settling leaves the transmission in line, and
the next look (`Waiting.Settled`) publishes the same event, writes the record of
what was said, and takes it out. It decides nothing, even where the words have
gone out of date. If the pilot has reconnected since, the event is for the old
connection: the gateway does not send it and reports it undelivered. Before, that look
decided afresh: the role was told that a call the pilot had heard was unsaid
(#1578), or the pilot heard it twice.

The next look cannot know whether the event went out, so it may publish a repeat.
A role commits an input once by its event ID, so a second report changes nothing.
An aircraft would say a second frame: the gateway, the plugin and the simulated
cockpit all take what they are sent. So `Airtime.Publish` puts words on the
aircraft's stream only if they are not there already, in one script on that
stream, which looks back as far as when they were settled.

A transmission costs one call to Redis more than when nothing was settled: 17
where there were 16 for one said, 12 where there were 11 for one out of date. If
a console stops after the addressee was sent the words and before step 8, the
other aircraft do not hear them.

Reading never waits for speaking. Until 25 December 2026 each role's loop asked
for the microphone of every station the console had ever queued for between two
reads. With 165 of them, in a simulated O'Hare flight, Center's and Approach's
outcomes waited up to ten minutes. Streams keep 20,000 entries, so 464
transmissions were trimmed unread, 15 of them safety alerts, and nothing said
so. A loop that is late now logs it, and so does one whose stream dropped
entries it had not read (`Subscription.Log`).

### Acknowledging

`acknowledge` matches a `DeliveryResult` to its ledger record by flight and
generation and publishes a `delivery_result` input to the role that spoke,
with `Delivered` true or false and a reason. The correlation ID is restored to
the original pilot turn. A missing ledger record is logged and dropped; the
role's own timer covers that case.

Roles commit meaning on this input. A readback window starts when the pilot
has heard the instruction, and a clearance strip is posted when the aircraft
has the clearance.

One goroutine reads the results, and the cockpits' reports of what they have
overheard come on the same stream. An aircraft the console flies acts only once
those reports are read, so a slow result holds back both the aircraft and the
controller. A result to an instruction needs the list of flights, to know
whether a real pilot hears the channel, and so does each step of a drain. Until
25 December 2026 `flight.Flights.List` asked Redis for the lease and the plan of
each flight in turn, two calls for every flight heard from in the last half
hour. At a simulated O'Hare calls then waited 40 to 60 seconds with their
channel held. It now reads all the leases together and all the plans together.
Never put a call to Redis for each flight on this path.

Reading them together was still a read of every flight, and most flights are
aircraft the console flies. In a load run on 30 December 2026 with 458 AI
aircraft at ten fields, each with scripted pilots listening, Redis's one thread was at
80% and handled fewer commands a second than at 287 aircraft; a sample at 290
had put about 40% of its commands in these lists, read some 25 times a second.
Whether a person hears a channel turns on the real pilots and the speaker alone,
so that is asked of `flight.Flights.Pilots` or `Hearers`, which never read an AI
aircraft's record, lease or plan.

What goes to every aircraft on a channel, the party line and each listener's
radio log, read `List` until 31 December 2026: with 283 AI aircraft that was
every flight read 13 times a second, a fifth of the time Redis spent running
commands. Redis now keeps the flights on each channel (`flights:on:<Hz>`),
written in the trip that already indexed each report, and both ask
`flight.Flights.On`. A flight is taken off the list it was on when it retunes. It
may be on a list it has left, never off one it is on, and `Addressable` reads the
record to say which.

`make test-load` exercises this package with a bank of aircraft on one
frequency.

### Voices

`internal/transmission` carries a committed controller transmission back to the
aircraft, gated on it still being addressable there, and returns the aircraft's
acknowledgement as a delivery result. Each station speaks in a voice of its own:
the first time a position transmits it is given the voice least used at its
facility, from the voices with its place's accent — American in Canada and the
US, British in the UK and the Commonwealth, French in France, Quebec and
French-speaking Africa, and Spanish, Italian, Portuguese, Hindi, Japanese and
Mandarin where those are spoken, as `transmission.AccentOf` lists — kept in
Redis so every console and every restart agrees, and `atc_reply` carries it as
an additive 1-based `voice`, entry n-1 of the plugin's voice catalogue: Kokoro
v1.0's 54 speakers in model order (1-19 American, 21-28 British) and then blends
of them. A voice past 28 is sent only to a cockpit whose hello declared
`voice_catalogue_2`, and one past 72 (Italian blends) only to one that also
declared `voice_catalogue_3`, which otherwise hears an earlier Italian voice;
any other hears its own default, and the channel it was said on as
`frequency_hz`, so a cockpit with two radios plays it through the one tuned
there. Ground and Tower are two people, and a pilot handed between them should
hear it; a tower working ground control on its own channel is one, and speaks
both seats in its own voice. A registry that cannot be reached costs the voice,
never the words.

### A channel no real pilot can hear

A channel no real pilot can hear (`flight.Audible`: only the console's own
aircraft are tuned there within radio range) is worked as fast as its controllers decide. The
time a sentence takes to say, the channel marked busy while it is said, the
readback window and an AI pilot's wait for a quiet channel are all for a person
listening, so none applies there; the moment a real pilot tunes in they all
do again, and they stop when the last one leaves. An AI pilot's reaction and
dwell times stay: they spread its calls, not its voice. Recorded flights from before the cockpit transcribed carry
`Source: voice` transcripts with audio checksums; `turn` still accepts them so
they replay.

## `internal/panel/conversation`

The per-flight record of what was said. It is the panel's chat window.

- [`conversation.go`](../../internal/panel/conversation/conversation.go) — `Entry`
  (JSON field names are the panel's contract), `Chronological`, and the `Log`
  port. `Append` is idempotent on the entry ID.
- [`worker.go`](../../internal/panel/conversation/worker.go) — `Worker` reads
  `stt-completed`, `transmission-aired` and
  `flight-session-ended` through its own consumer group
  (`conversation-writers`), so it takes no work from routing or transmission.

For each line it appends to the speaking flight's record, pushes a `gui_event`
to that flight's panel, and, with `WorkerConfig.Listeners` set, does the same for every
other connected aircraft tuned to the frequency, marked as overheard. A
session ending clears the record; a late line from the old session is not
recorded.

A message it cannot read is acknowledged rather than dead-lettered: this is a
record of work somebody else already did.

### What goes on the record, and who else sees it

`internal/panel/conversation` is the record of what was said, per flight,
written from transcripts and from each transmission as it goes on the air
(`transmission.AiredStream`), through consumer groups of its own. Not from the
committed outcome: on a busy frequency a transmission waits minutes for its
channel, and at Denver Ground the HUD showed words the radio would not say for
three minutes. It is the chat window, and appending is idempotent because every
stream here delivers at least once. A frequency is a party line: every other
aircraft connected, tuned to the frequency a line was said on and within radio
range of the aircraft it was said to or by (`flight.Record.Hears`: the VHF
horizon between the two, because 121.9 is Ottawa's Ground and Memphis's) gets it
too, marked overheard — a pilot's call labelled with their callsign, a
controller's transmission with who it was for — and `internal/transmission`
speaks each transmission to them as well, with no generation so only the
addressee acknowledges it. Other pilots are read, not heard: the shipped client
can only speak text, and relaying a voice would be a negotiated protocol change.
"New flight" starts it again: the session ending clears the record, and a line
from the old flight processed only afterwards is not recorded.
