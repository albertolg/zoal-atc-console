# Audit: the simulator's "nearest airport"

Every telemetry frame carries `airport_id`, X-Plane's nearest airport to the
aircraft. `internal/flight` stores it as `Record.AirportID`. This audit lists
everything that reads it, what each reader uses it to decide, and what that has
cost in live flights. It ends with a proposal to stop using it for anything
except an aircraft on the ground.

Written on 29 October 2026, after the Haneda–Incheon flight. Incheon Control
handed AC21 to Seoul Approach for Incheon (RKSI_APP_2). The handoff was
delivered to Wonju's approach, and the check-in was answered by Gimpo's. Wonju
was the nearest airport, and Gimpo was the nearest airport publishing the
channel (A32, fixed in #865).

## Why it keeps going wrong

The nearest airport is a fact about geography. Who a pilot is talking to is a
fact about custody: an aircraft is worked by one controller at a time and
moves to the next by a handoff. The pilot is told which position and which
frequency, and the frequency confirms it (FAA JO 7110.65 5-4-5). Below
about 3,000 feet near a field the two usually agree. Everywhere else they
diverge:

- **Climbing out:** the nearest airport becomes a satellite under the terminal
  area (Carp under Ottawa, Oshawa under Toronto).
- **Enroute:** it is whatever field is under the aircraft (CYAM under Toronto
  Center, State College under New York Center).
- **Inbound:** it is a small field near the destination (CPK7 short of Ottawa,
  RK52 and Wonju short of Incheon).

Whatever is resolved first then becomes `input.Station`. A role takes its
airport from `Station.Facility`: the field, runways, strip and radar-contact
reference. So one wrong guess turns into a whole wrong airport. Gimpo's
approach identified AC21 "southeast of Gimpo", expected it on Gimpo's 32R, and
refused Incheon's 16L.

## Inventory

| # | Where | What the nearest airport decides | Seen failing | State |
|---|---|---|---|---|
| 1 | `routing/worker.go` `assign` → `Directory.AddresseeAloft(record.AirportID, …)` | Which station a pilot's transcript reaches, unless a handoff names one | CYUL final from a small field; State College answering for New York Center; Gimpo for Incheon (A32) | Each patched separately: `nearbyField`, centre listings, `Handed`, `HandedAtField` |
| 2 | `activation/resolve.go` `resolve`, `tunedTo`, `working` | Which station a timer, coordination or world change is delivered to | Oshawa took Toronto Departure's aircraft (#638); CYAM took Toronto Center's; Carp took Ottawa Departure's (P38, #825) | Four ordered fallbacks, each added after a flight |
| 3 | `activation/facts.go` `assembleNamed` | Where a named handoff is looked for | CPK7 / Raleigh tower (T25); Wonju for Incheon (A32) | Now looks at the station's own facility first (#865) |
| 4 | `internal/transcription/situations.go` | Which station's name goes in whisper's prompt | **Open.** It calls `AddresseeAloft` directly and never asks about the handoff. Since #865 the prompt can name Gimpo while routing sends the turn to Incheon | Not fixed |
| 5 | `surveillance/worker.go` `reportFrom` | Which facility picture a position report is filed in | An aircraft with no nearest airport is in no picture; two aircraft either side of a "nearest airport" line are in different pictures | Known open: design.md "airspace partitioning" |
| 6 | `world/around.go`, called by routing and activation | Which picture a controller sees as its traffic | **Open.** Approach working an arrival whose nearest airport is RK52 sees only traffic filed under RK52, not Incheon's | Not fixed; affects traffic calls, separation and safety alerts |
| 7 | `panel/projector.go` | Shown on the in-sim panel | — | Display only; harmless |
| 8 | `internal/navdata/apt.go`, `contract/surface.go` | Unrelated: an airport's own identifier | — | Not a use of the telemetry field |

So rows 1, 2 and 3 are one question asked in three places with three
different fallback orders: who is working this aircraft? Row 4 asks it a
fourth way. Rows 5 and 6 are the traffic picture, which is built by the same
geography.

## What the real system does

- **Custody.** One position has the aircraft at a time. It changes when a
  controller hands it off and the pilot checks in on the frequency they were
  given. A pilot's first call on the ground is to the field they are on. A cold
  call airborne, with nobody handing, goes to whoever publishes that frequency
  for the airspace the aircraft is in.
- **Traffic.** A radar display shows the airspace a controller works, not the
  aircraft whose nearest airport matches.

## Proposal

1. **One answer to "who is working this aircraft".** Add a per-flight custody
   record: station ID, facility and since when. Set it when the aircraft is on
   the ground at a field (that field's position), when a handoff names a
   position, and when a pilot checks in on another position's frequency.
   Routing, activation and the STT prompt all read it through one resolver, in
   this order:
   1. custody, where the channel matches;
   2. the custody facility's other positions on that channel;
   3. a cold call: the airspace the aircraft is in, then fields within reach
      that publish the channel;
   4. the nearest airport, only on the ground.

   This replaces `activation.resolve`/`tunedTo`/`working`, the handoff
   branches in `routing.assign`, and the duplicate in `situations.go`. The
   handoff record that `interest.Handed` keeps already holds most of it.
2. **Traffic by area, not by nearest airport.** Partition position reports by
   a fixed geographic grid. `surveillance.Around` should read the cells within range of
   the aircraft and filter by distance and level. This is the airspace
   partitioning design.md already lists as remaining; the RK52 case shows it is
   needed below 10,000 feet too, not only enroute.
3. **Nearest airport kept for:** an aircraft on the ground, which field it is
   at; and the panel display.

## What was done

All three, in one PR at the user's request.

- **Custody.** Activation records the station each role worked a flight
  from, next to the facility it already kept. `routing.Directory.Calling` is
  the single answer to "who is this call for":
  1. the handed position;
  2. then any worked position, both only while the position works the channel
     and the aircraft is within its reach;
  3. then a cold call.

  Routing and the STT prompt both call it, so the prompt names the station the
  turn will reach. Activation resolves a role by its custody first.
- **Nearest airport, airborne.** An airborne cold call no longer asks the
  nearest airport first. Every field within reach that publishes the channel
  is a candidate, nearest first, then the airspace. Height decides two cases
  (#1204, #1181): from 18,000 feet the centre whose sky the aircraft is in
  answers first, and more than 5,000 feet above a field its tower gives way to
  the field's approach or departure on the same channel. In activation the nearest
  airport is consulted only on the ground.
- **Session end.** "New flight" forgets custody, because one flight ID covers
  every flight an installation makes, and roles are told the session ended
  without a station, so their reply records none.
- **Traffic by area.** A report is filed into the two-degree cell the reporter
  is in and every other cell within 40 NM. `surveillance.Around` reads the cell the
  aircraft is in, which holds every reporter within 40 NM of it. Fusion is
  unchanged; only the partition key moved. The dashboard counts a track once
  when it appears in two cells.

Behaviour that changed on purpose:

- At 26,000 feet over Oshawa with no frequency reported, Departure's input
  now goes to Toronto Departure, which was working it, rather than Oshawa's.
  The test that asserted Oshawa was rewritten.
- A picture is named for an area ("N36E126"), not an airport, on the
  dashboard and in a controller's surveillance health.

## Afterwards: the handed position, on the handed channel only (2 November)

Out of Wuhan, Center said "contact Kunming Center one one eight point niner
five". The pilot read it back on Wuhan's 118.90, and the next centre answered
"radar contact". Both centres publish 118.90, and custody asked the handed
position first on any channel it works. A pilot is with the next controller
once they call on the frequency they were given, and with the one who gave it
until then.

Activation now records that frequency from the handoff's own transmission, as
`controller-handed-channel`, cleared with the rest of custody. Routing takes
the handed position only on it. On any other channel, the position that has
been working the flight answers. A record without a channel, such as a handoff
that named none or a store that cannot keep one, places the handed position as
before.
