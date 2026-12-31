# Published facts and the world picture

A controller decides from facts it does not own: where the airport's taxiways
are, who owns the sky at a point, what traffic is nearby, what the wind is.
These packages produce those facts. Controllers read them through read-only
ports in `atc/contract` and never import these packages.

| Fact | Produced by | Reaches a controller as |
| --- | --- | --- |
| Airports, taxi diagrams, procedures, fixes, airspace | `navdata` | `contract.Surfaces`, `Airports`, `Fixes`, `Declination` via `navdata.Controller…`; `Stations`, `Airspace`, `Jurisdictions`, `TerminalAreas`, `Sectors` via `routing.Directory` |
| Nearby traffic | `surveillance` | `Input.World` (a `contract.WorldView`), assembled by `surveillance.Around` |
| Weather | `weather` | `contract.Weather` |
| Runway in use | `runwayinuse` over navdata flows and the weather | `contract.Configuration` |
| ATIS | `atis` | `contract.ATIS` |
| Filed plan | `flightplan` | `contract.FlightPlans` |
| Wake category, wingspan, length | `aircraft` | `contract.WakeCategories`, `AircraftSizes` |
| Operator radio name | `airline` | `contract.Telephony` |

## `internal/navdata`

Turns an X-Plane installation folder into an immutable, versioned dataset
stored in Redis. Which file it believes for what, and why, is in
[Where published facts come from](navdata.md).

### Build pipeline

1. **Survey** ([`source.go`](../../internal/navdata/source.go)). `Locate` and
   `Survey` find every readable source file under the installation. Each
   `Source` has a `Kind` (airports, navaids, fixes, airways, holds, MSA, MORA,
   procedures, airspace, ATC, and others) and an `Origin`. Precedence is
   custom scenery before global, and an installed navigation cycle before the
   shipped data.
2. **Fingerprint** ([`manifest.go`](../../internal/navdata/manifest.go),
   [`cycle.go`](../../internal/navdata/cycle.go)). Every source is hashed.
   `DatasetID` is a SHA-256 over the schema version, parser version, cycle and
   source hashes, computed before anything is parsed. Same inputs, same ID.
3. **Build once** ([`build.go`](../../internal/navdata/build.go)).
   `Builder.Ensure` returns immediately if that ID already exists. Otherwise
   it takes a build lease, parses, writes chunks, writes the manifest and
   switches the active pointer. The previous dataset stays for rollback.
4. **Store** ([`chunk.go`](../../internal/navdata/chunk.go),
   [`store.go`](../../internal/navdata/store.go)). Data is stored as
   compressed chunks, one per airport plus shared ones, each with a checksum
   in the manifest. `DecodeChunk` refuses bytes that do not match.

### Parsers

| File | Reads | Produces |
| --- | --- | --- |
| [`apt.go`](../../internal/navdata/apt.go) | `apt.dat` | `Airport`: runways, taxi network, stands, frequencies, authored `Flow`s |
| [`frequency.go`](../../internal/navdata/frequency.go) | frequency rows | `Frequency` with a `Service`. The controller role comes from the published name, not the row code |
| [`surface.go`](../../internal/navdata/surface.go) | the taxi network | the `contract.Surface` a Ground controller routes over, with derived holding positions |
| [`atc.go`](../../internal/navdata/atc.go) | `atc.dat` | `Facility` and `Volume`, from the installed cycle or else the copy X-Plane ships: tower, terminal and centre controllers with their airspace polygons |
| [`channel.go`](../../internal/navdata/channel.go) | facilities plus airports | `ClaimChannels` removes from a centre's list the channels a field publishes as another position's |
| [`openair.go`](../../internal/navdata/openair.go) | `airspace.txt` | `ControlledAirspace` |
| [`terminal_area.go`](../../internal/navdata/terminal_area.go) | that airspace plus airports | `TerminalFacilities` gives a field's approach and departure positions the published volumes over it |
| [`oceanic.go`](../../internal/navdata/oceanic.go) | a built-in table | oceanic positions and HF channels, which no file publishes |
| [`nav.go`](../../internal/navdata/nav.go) | `earth_*.dat` | `Fix`, `Navaid`, `Airway`, `Hold`, `MinimumSafeAltitude`, `MORACell`, `AirportMeta` |
| [`internal/cifp/cifp.go`](../../internal/navdata/internal/cifp/cifp.go) | CIFP files | `contract.Procedure` with legs: fix, path terminator, course, altitude |
| `navigraph*.go` | the Little Navmap Navigraph SQLite export, when present | extra frequencies, FIR outlines, magnetic declination grid, localizers, procedures. It only adds to what `apt.dat` publishes |

### Read side

[`dataset.go`](../../internal/navdata/dataset.go), with the positions a field or
a facility publishes in [`station.go`](../../internal/navdata/station.go).
`Open` loads the active
manifest; chunks load lazily and are cached per process. The methods other
packages use most:

- `Airport`, `Surface`, `Airports`, `Index` — airport data.
- `PublishedStations`, `EnrouteStations` — positions and their frequencies.
- `ControllingFacility`, `CoveringFacilities`, `TerminalCovers` — who owns the
  sky at a point. Airspace nests, so the smallest containing volume wins;
  `CoveringFacilities` lists all of them because published volumes overlap.
- `Fix`, `SafeAltitudes`, `Variation` — navigation lookups.

`make test-xplane` checks what is read from a real installation.

## `internal/surveillance`

Builds one canonical traffic picture from each aircraft's report of itself.

| File | Contents |
| --- | --- |
| [`worker.go`](../../internal/surveillance/worker.go) | `Worker` reads `plugin-telemetry`, files each aircraft's newest report into every nearby cell, different aircraft side by side. |
| [`rebuild.go`](../../internal/surveillance/rebuild.go) | Assembles the pictures of the cells reports were filed in, apart from the filing, and publishes a change notice. |
| [`tracks.go`](../../internal/surveillance/tracks.go) | `Participant`, one aircraft's report of itself, and `Tracks`, the picture's tracks made from them. |
| [`area.go`](../../internal/surveillance/area.go) | `Cell` and the two-degree partition. |
| [`picture.go`](../../internal/surveillance/picture.go) | `Picture`, `PictureStore` and `Health()`. |
| [`around.go`](../../internal/surveillance/around.go) | `Around` builds the `contract.WorldView` a controller receives: the aircraft's own state, the tracks in its cell with its own track removed, and the surveillance health. Routing and activation both call it, so a transcript input and a timer input see the same picture. |

How it works:

- **Every aircraft reports itself.** A real pilot's telemetry or an AI
  aircraft's trajectory is one `Participant`, and its track's identity is its
  flight. Nothing a simulator's TCAS saw is read.
- **Partition by area.** A report is filed into the two-degree cell the
  reporter is in and every cell within 40 NM, so the picture of any cell holds
  every reporter within reach of it. That is 3.7 cells for a report at a busy
  field, and they are written in one trip to Redis (`Reports.RecordIn`), a
  script call for each cell because each cell's keys are on their own slot. A
  trip for each was 524 calls a second with 283 aircraft flying, and the
  largest script Redis ran. With one trip, and the report's time read off the
  stored report without decoding it, a call took 26 microseconds where it took
  43 and Redis used 45% of its thread where it used 48% (31 December, one run
  each, six fields on two consoles).
- **Derived, not accumulated.** `surveillance.Reports` stores what each
  aircraft last said. The picture is rebuilt from it, at most once a second per
  area and one at a time, each covering everything filed since the last. A
  report filed when the area is not due waits for its next picture. Reports used
  to be filed and pictures made in one loop: at O'Hare at three times real speed
  Tower's decisions fit a picture some 50 s behind, and it cleared an arrival to
  land with another ahead that the picture still showed farther out (25 December
  2026).
- **A refused picture loses nobody.** Revisions are given out as reports are
  filed, and a picture is read after its newest report was, so the later
  revision has everything the earlier one had.
- **Staleness.** A participant silent for 15 s is marked stale; a stale track
  is dropped after two minutes. `Around` judges the 15 s again when the picture
  is read, because the picture itself may be late.
- **Fencing.** Redis fences reporter timestamps and picture revisions so late
  work from another console cannot overwrite newer data.

### Every aircraft is a participant

There are no non-participants (decided 26 November;
`docs/architecture/traffic.md`). Every aircraft near a pilot is another pilot
or one the console flies, and the picture is each aircraft's report of itself:
a real pilot's telemetry, an AI aircraft's trajectory at the present. Nothing a
simulator's TCAS saw is read from any client, so a multiplayer layer's
injected traffic, which flooded frequencies with alerts, is not on it. The
picture is what each aircraft does and never what it was told, so a
controller watching an AI aircraft's track can still catch it disobeying.

Ownship telemetry carries participant callsign, ICAO aircraft type, Mode S and
pressure altitude when the simulator supplies them. A flight level is compared
with the pressure altitude, which is what Mode C reports; the geometric
altitude is a different number by the day's pressure and temperature, and at
FL380 on a cold day it put a level aircraft 308 feet low. A track's identity
is its flight. Reject non-finite, out-of-range and null-island
positions at ingestion even though the current plugin also filters them; the
console cannot assume every connected client is current or correct.

Two things the surveillance worker must keep doing. An aircraft that stops
reporting goes stale before it is dropped, because gone and silent are
different. And Redis fences reporter timestamps and picture revisions so late
work from one HA instance cannot replace a newer position or facility
projection.

The picture is partitioned by area, not by the simulator's nearest airport: a
report is filed into the two-degree cell the reporter is in and into every
other cell within 40 NM of it, so the picture of the cell an aircraft is in
holds every reporter within reach of it. A controller sees the sky around its
aircraft, not the traffic that happens to share a nearest field.

## `internal/weather`

Observations come from X-Plane's weather service, and from the simulator's own
weather that each plugin sends.

- [`service_reader.go`](../../internal/weather/service_reader.go) —
  `ServiceReader` fetches the service's newest METAR file, as described below.
- [`metar.go`](../../internal/weather/metar.go) — `ParseBundle` reads the
  whole real-weather file; `ParseReport` reads one METAR into a
  `contract.Observation`. Anything it cannot parse is left unset rather than
  guessed.
- [`worker.go`](../../internal/weather/worker.go) — `Worker` reads
  `plugin-weather` and records the newest observation per station. The store
  fences on observation time, so repeats from many aircraft are harmless.

Weather comes from X-Plane's weather service (`weather.ServiceReader`, #1226):
every fifteen minutes a live console asks the manifest the simulator itself
reads for the newest METAR file, downloads it when its checksum changes, and
records every station, so a field nobody is flying near still has its weather.
The client's own copy, sent every ten minutes, and the conditions at the
aircraft every telemetry tick are still read, and observations are fenced on
observation time, so whichever report is newer stands. A replay does not fetch.
`-weather-service=false` leaves only the clients' files. What a station did not
report is left unset rather than guessed.

## `internal/runwayinuse`

Which runway a field is using, as one answer every role reads.

- [`select.go`](../../internal/runwayinuse/select.go) — `Select` chooses a
  runway from one observation: the airport's authored flows first, then wind
  against the runways when no flow applies.
- [`settle.go`](../../internal/runwayinuse/settle.go) — `Settle` weighs that
  choice against the field's recorded decision, so a field turns only when the
  wind has convincingly moved.
- [`runwayinuse.go`](../../internal/runwayinuse/runwayinuse.go) — `Fields`
  implements `contract.Configuration`, recording the decision in Redis so every
  console reads the same one.
- [`pick.go`](../../internal/runwayinuse/pick.go) — which runway of that
  configuration an aircraft is given, and its departure frequency.
- [`side.go`](../../internal/runwayinuse/side.go) — which of several parallels an
  arrival is given, by the side it comes from.
- [`departure_side.go`](../../internal/runwayinuse/departure_side.go) — and a
  departure, by the side its SID turns to, or by which is used least
  ([`departure_spread.go`](../../internal/runwayinuse/departure_spread.go)), or
  shared out where it filed none
  ([`departure_share.go`](../../internal/runwayinuse/departure_share.go)).
- [`blocked.go`](../../internal/runwayinuse/blocked.go) — a runway an aircraft has
  stopped on, and which arrivals are given another.
- [`preferences.yaml`](../../internal/runwayinuse/preferences.yaml) — the calm
  wind runway of a field whose files would choose another, the runways a hub
  lands on and departs from where its flows give nearly every flight one, and the
  crosswind it uses a flow up to ([`wind_limits.go`](../../internal/runwayinuse/wind_limits.go)).
  The file has two sections. `airports` is typed by hand. `published` is written
  under it by `scripts/fetch-faa-preferences.sh` from the FAA's NASR subscription
  and never edited: which part of a field each Ground frequency works (`FRQ.csv`),
  and the calm wind runway of some 275 fields, nearly all small (`APT_RMK.csv`). A
  remark that names two ends, or one to land on and another to depart from, is
  printed by the script and not read. An entry in `airports` wins key by key.
  `ground.go` reads the `ground` and `ground_split` keys for routing.
- [`change.go`](../../internal/runwayinuse/change.go) — a field turning round,
  published on `field-runway-changed`.

### Why one recorded answer

The runway in use is a facility fact, not a controller's opinion:
`contract.Configuration` answers it from the airport's own authored flows and
its own reported weather, and Ground and Tower read the same answer. It also
carries the departure frequency the flow publishes for departures — apt.dat
writes one on every runway use, Montreal 124.65 off 06 and 120.425 off 24 —
which is the one a clearance names; Tower hands a departure to the frequency on
its strip, so the two never disagree. The answer is per aircraft
(`contract.RunwayQuery`, #1066): a flow publishes several runways for an
operation — Toronto's north-east flow departs 05 and 06L and lands 05 and 06R —
and of the uses for what the aircraft is doing, those its class may make and its
procedure serves, the one its filed plan names where the flow uses it
(SimBrief's planned runway, a timetable flight's recorded one), and otherwise
the nearest for a departure and for an arrival one spread by its flight ID, so
it stays put as it moves. On parallels an arrival is spread over the half of them
on the side it comes from (`side.go`, #1518), so that streams from two sides do not
cross in front of the field; a middle runway takes some of each side. The side is
the gate of the STAR it filed, or its origin where it filed none, never where it
is. One from within 30° of the runways' line is from neither side and is spread
over them all. What it could as well have been given is in the answer
(`RunwayInUse.Others`), and the fleet files one of those for an arrival whose own
runway is full. Every role asks with the filed plan
(`contract.FiledQuery`), so they agree. Which configuration the field works is
decided once and recorded (`internal/runwayinuse`, `redis.RunwayDecisionStore`,
#1230): the first console to ask after a new observation weighs it
(`runwayinuse.Settle`), and the field turns only when two observations in a row
favour the other configuration, or at once with more than five knots behind the
runway in use (FAA JO 7110.65 3-5-1) or the flow's hours over. Each report on its own turned a field on
the boundary between flows round and back inside an hour. Which runway of that
configuration an aircraft gets is still computed for the aircraft, so every role
and console asking about one aircraft agrees; a role keeps a runway it has
already given in its own state. A turn is published on `field-runway-changed`,
and activation puts it in front of every role whose last facility for an
aircraft is that field, as a world change of kind `runway_changed` carrying the
world, so each rechecks what it gave at once rather than at the next report; the
ATIS letter follows the runway. On each channel one aircraft tuned there is
marked (`WorldEvent.Announce`), and Ground, Tower or Approach says "attention
all aircraft, runway change, runway … now in use" to it, which everybody on the
frequency hears (#1237). A field with more to name hears "landing runways … and …,
departing runway …" instead (`contract.FieldRunways`, #1704): the ends the flow gives
jets, so that Dallas does not read out its light-aircraft runways. The ATIS names the
same ones, and its letter changes with any of them. That announcement is the one transmission allowed to
name no aircraft: `CategoryBroadcast`, which the runtime refuses if it wants a
readback or instructs anything. A field that publishes neither gets the
question, because there is nothing to send anybody to.

A flow is used only when the observation meets all its rules (#1501): any of its
winds, or any wind where it names none; its least ceiling and visibility (rows
1002 and 1003, feet and statute miles); and any of its hours (row 1004, UTC). The
time is the observation's, so a replay chooses as the flight did, and a field
turns on the first report after a flow's hours end rather than on the minute. A
report of ten kilometres or more meets any visibility, and one that gives none
rules nothing out. A rule may name another field's report; the field's own is
used.

The winds of a flow are directions, whatever the strength, and Denver's north flow ends
at 300 degrees. In kden/4, 290 at 14 knots turned it to its west flow, which lands on one
runway and departs from another, for the busiest hour. The FAA's page for Denver goes
west only for more than 25 knots across the north and south runways. So
`preferences.yaml` can give flows a crosswind limit (`wind_limits.go`), and Denver's
north and south have the lower one of FAA Order 8400.9: 20 knots with gusts, 15 in rain.
They are then used in any wind within it that is not behind any of their runways, by the
true course. Past the limit, and in snow, ice, a thunderstorm or less than a mile, the
flow's own directions decide, as at every field without limits. The surface is read from
the present weather alone: a report does not say that a runway is still wet after the
rain. The flow in use is kept up to the limit, and another is taken up only three knots
inside it, because a wind on the limit would otherwise turn the field at every second
report. Over the day of that flight's weather Denver turns twice instead of seven times.

A field's runway uses name a departure frequency each, and the runway in use
carries the departure frequency of its flow: Montreal departs 06 on 124.65 and
24 on 120.425. Delivery clears with it and Tower hands a departure to the
frequency on its strip, so the pilot hears one departure frequency, the one the
field publishes for the runway.

A flow divides its runways by class of aircraft, and at a hub nearly everything is
a jet: Atlanta's gave every jet 08R to depart and 10 to land (#1507). For such a
field `preferences.yaml` lists the ends it lands on and departs from, from the
FAA's Airport Capacity Profile. They replace what each flow says of those ends,
for every class, and the choice between them is made as at any other field. An
end not listed keeps its flow's row, and frequencies stay the flow's.

The FAA publishes a profile for 34 airports. `scripts/review-capacity-profiles.sh`
reads them all and prints, for each, what a person needs before typing an entry
(#1859): the ends each configuration lands on and departs from, what apt.dat's flows
say of the same ends, a departure runway that a landing runway's final or missed
approach crosses, and what the entry would change for a jet in each flow, with any
flow it would leave with nothing. It proposes the ends a flow uses in every weather
and writes nothing: a profile of 2014 describes one configuration, some predate a
runway or a renumbering, and an end the table names is used that way in every flow
that has it, so Kennedy's entry as the profile reads would leave a flow with no
runway to land on.

Read that way on 30 December 2026, two fields gained an entry. Los Angeles lands on
24R and 25L and departs from 24L and 25R, where apt.dat gave a jet 24R and 24L alone.
Phoenix lands on 25L and 26 and departs from 25R, where apt.dat landed a jet on 25R
and named nothing for it to depart from. Neither has been flown. At the others the
flows already say what the profile does, or author no flow, or the entry would not
be safe.

At Denver every arrival of a simulated three hours (kden/3, 28 December 2026) was
given 34L, or 26 in a west wind, and 57 of 97 were never flown for want of a gap on it.
Its entry lands on two runways and departs from two: 35L and 35R, 34L and 34R in the
north flow, 16L and 16R, 17L and 17R in the south. It leaves out two of the departure
runways the profile lists, 08 and 25. The table cannot add an end to a flow, and neither
the north nor the south one names them. Missed approaches cross them too: 35L's and 35R's
cross 08, 16L's and 16R's cross 25. A departure has to wait for those (FAA JO 7110.65
3-9-9), and Tower only does that where the runways themselves cross. The profile also
lands on 34R and 17R. They are given to departures, which would otherwise have one runway
between them.

A departure off parallels leaves from the side its SID turns to, as an arrival lands on
the side it comes from (`departure_side.go`). In kden/3 the eastbound had recorded 34L
and the westbound were given 34R as the nearest, so that of the pairs off the two runways
nine in ten would have crossed, and Tower holds the second of each. The runway the flight
filed gives way to this. It keeps it where the SID goes within 25 degrees of straight
ahead for eight miles or has nothing to tell by, and where the other runway cannot be
reached without crossing one. Off parallels at the fields flown so far, SIDs turned less
than 15 degrees or more than 30.

One whose SID has no side gets the parallel that the turning ones use least
(`departure_spread.go`). "Least" is counted over every day in the timetable file, because
the runway has to stay the same while the aircraft taxis, after a restart and on every
console: so every console needs the same file. It is not moved where its path would cross
that of a departure off another parallel, as at Atlanta, where the busiest runway would be
no less busy for it, as at Denver going south, or at a field the timetable has no
departures from. At Denver going north it gives 34L 381 of the day's 661 departures and
34R 280, where it was 251 and 410. What a field's procedures and taxiways say is worked
out once and kept (`departures.go`): Ground asks on every report.

A departure that filed no SID the field publishes, and planned no runway the flow departs
from, is shared out by its flight ID (`departure_share.go`). It used to get the nearest,
which changes as it taxis, and Ground calls that a runway change. At O'Hare, which
publishes no SID, that sent 29 departures from 27L to 28R in the three hours of kord/23
and 7 in kord/24, with the field unchanged. The shares bring the runways level over the days
in the timetable file, counting first the flights recorded off a runway of the flow. On
the recorded positions of those two flights nobody's runway changes on the way out any
more, where it did for 35 of 201 and 8 of 129 departures. First given, they are 75 off 27L,
75 off 22L and 51 off 28R in kord/23, where the nearest gave 112, 68 and 21. The runway given
is 170 metres farther from the gate in a straight line, on average. Only runways it can
reach without crossing one are shared; an aircraft that reaches none that way still gets
the nearest. This was worked out on the recordings and not flown.

Miami has no entry. Its flows land on 08L and 09 and depart from 08R and 12, which
is what the FAA's 2014 capacity profile lists. The FAA's 2020 boards also land on
12, but 12 crosses 09, and landing on both needs Approach to alternate the two
streams, which it does not do. An entry that did it was on `main` for part of
27 December 2026 (#1626) and was never flown.

Runways that converge are shared out by side too, by where their finals are ten
miles out (`side.go`): landing west at Miami, 26R from the north and 30 from the
south.

### A runway an aircraft has stopped on

On 25 December 2026 (O'Hare, run 19) UAL2465 landed on 27C, stopped behind another
aircraft with its tail on the runway, and stayed for the last 85 minutes. The field
went on giving 27C to new arrivals, Tower sent 28 approaches around for it, and
nobody else landed there.

`Fields` now looks at the area's traffic picture, at most once in ten seconds for a
field however many ask, and keeps what it saw in the field's recorded decision
(`Decision.Pavement`), so every console and role reads one answer.

- **What blocks a runway.** An aircraft seen at 60 knots or more on it, which has
  since stood still on it for three minutes without leaving. So it landed there or
  gave up its take-off. One lined up and waiting, or crossing, was never at speed on
  it. "On it" is Tower's own measure of a stopped aircraft: within 20 metres of the
  edge of the pavement. One that has stopped reporting blocks nothing new.
- **Who is given another.** An arrival whose runway it is, if the flow lands on
  another its class may use. Every other arrival keeps the runway it had. An
  arrival turned in to the blocked runway keeps it: within 25 NM, five miles of the
  final and heading for it or across to it. It is Tower's to send around, and once
  past the threshold it is given another.
- **What pilots hear.** Nothing new. Approach says the "runway change" it says when
  the field turns, to an arrival it had already told what to expect.
- **When it ends.** When the aircraft has left the runway, not when it moves. New
  arrivals get the runway at once. One in the air by then keeps what it was given,
  so nobody is moved twice.
- **What stays.** The flow, the runway the ATIS names, the ends Approach staggers its
  levels by (`RunwayInUse.Arrivals`), and departures. No recorded flight had a
  departure runway blocked, and moving one means new taxi routes and SIDs for
  everybody in its queue.

Replayed over the 44 recorded runs at O'Hare, Los Angeles and Ottawa it fires twice,
rightly both times: UAL2465, and EJA469 on 24R at Los Angeles (run 5), for which
Tower sent five arrivals around in the last quarter of an hour. The longest wait
lined up in runs 16 to 19 was seven and a half minutes, and it does not count.

## `internal/atis`

- [`atis.go`](../../internal/atis/atis.go) — `Service.Current(airport)`
  assembles the broadcast from the field's observation and runway
  configuration. The package maintains the information letter: `Material` is a
  fingerprint of the categorised conditions, and the letter advances only when
  that fingerprint changes, not on every new METAR. Letters are stored in
  Redis so every console says the same one.

A field that publishes no ATIS frequency has no broadcast, and `Current`
reports that as "not found" rather than as an error.

## `internal/flightplan`

- [`flightplan.go`](../../internal/flightplan/flightplan.go) — `Plan`
  (callsign, origin, destination, cruise altitude, aircraft type, route
  string, navlog fixes), `Store` and `Fetcher`.
- [`simbrief.go`](../../internal/flightplan/simbrief.go) — `SimBrief.Fetch`
  retrieves the pilot's latest OFP using the SimBrief ID from the plugin's
  hello. `-flight-plans=false` turns it off.

The `panel` worker fetches and stores a plan when the pilot's panel asks.
Controllers read it through `contract.FlightPlans`, adapted in
`cmd/console/controllers.go`.

`internal/flightplan` fetches the pilot's SimBrief OFP — one of two outbound
calls this console makes, beside the weather service, off with
`-flight-plans=false`. `contract.FlightPlans` carries the destination, cruise,
type and route string to a controller, and the planner's navlog points in order
so a vector ends toward the next point the aircraft has not passed rather than
one behind it. Delivery stops asking a pilot who already filed where they are
going and how high.

## `internal/aircraft` and `internal/airline`

Embedded published tables, regenerated by scripts rather than edited by hand.

- `aircraft.Doc8643()` — wake turbulence category per ICAO type designator
  (ICAO Doc 8643). Regenerate with `scripts/fetch-doc8643.sh`.
- `aircraft.FAACharacteristics()` — wingspan and length per type, from the FAA Aircraft
  Characteristics Database. Regenerate with `scripts/fetch-faa-acd.sh`.
- `airline.Designators()` — radio telephony name per three-letter operator
  designator, from FAA JO 7340.2. Regenerate with `scripts/fetch-7340-2.sh`.
  This is why DAL141 is spoken as "Delta one forty-one".
