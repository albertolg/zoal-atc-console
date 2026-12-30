# Where published facts come from

What `internal/navdata` reads, which file it believes for what, and the flights
that taught it. How the dataset is built and read is in
[Published facts and the world picture](world-facts.md#internalnavdata).

## The dataset

`internal/navdata` builds the dataset from the simulator's own folder. It takes
nothing over the wire: the plugin offers no navdata, and an old one that does is
answered with silence. Sources are discovered custom-before-global and
cycle-before-shipped, hashed into
`dataset_id = SHA-256(schema + parser + cycle + sources)` before anything is
parsed, built once under a lease into immutable
per-airport chunks, and activated by switching one pointer with the previous
dataset left to roll back to. apt.dat, atc.dat and every earth_*.dat file are
parsed; CIFP procedures are decoded with their legs — per runway, common and
enroute segment, each leg's fix, path terminator, published course and altitude,
and the distance or radial it ends at (`contract.LegEnd`)
— so a vector off a SID is the heading its vector leg publishes toward the fix
after it, never the console's own course to the far end of the route. Obstacles
are discovered, hashed and versioned but not yet decoded.

Nothing hand-types aviation data and there is no staffing file, with two
exceptions: `navdata.terminalReachExempt`, described under TRACONs, and
`internal/runwayinuse/preferences.yaml`, which names a field's calm wind runway
where its files would choose another (San Diego's only ILS is to 09, and 27 is
its runway), and the runways a hub lands on and departs from where its flows are
too coarse (Atlanta, Dallas/Fort Worth, Denver). A field's own flows still come first, and below five knots the calm
wind runway is otherwise the end of the longest runway its approaches recommend
most, never the end the light wind happens to favour (#1172). Each entry says
where it comes from. A facility exists where a pilot is: routing resolves a
channel against the positions published for the airport an aircraft is at, then
against the airspace it is in. A field with no diagram gets "stand by", never an
invented route.

## Courses published true

46 fields write every procedure course true, not magnetic, by the T in their CIFP
files: 41 in northern Canada, Thule, and four in the Antarctic. The Navigraph export
has the same numbers and never says so (`is_true_course` is 0 on all 543,183 legs),
so a field's CIFP file is asked even where the export has its procedures. Such a
course is kept as `TrueCourseDeg` and a simulated pilot flies it. `CourseDeg` is
then zero, so no controller says it as a heading (#1652).

## Airport frequencies

Airport frequencies come from apt.dat and, where the installation has it, from
Navigraph's Jeppesen communications table as Little Navmap exports it, kept at
`Custom Data/little_navmap_db/little_navmap_navigraph.sqlite`. It only adds: a
field gains a service apt.dat does not publish at all (Hanoi Noi Bai's Ground on
121.65 and 121.9), and a field that publishes one keeps its own named positions.
The export stores a 25 kHz channel without its last digit (126570 for 126.575),
which the reader puts back. It is hashed into the dataset like any other source,
so a new cycle rebuilds.

Ground at a field in the contiguous United States is then corrected from the FAA's
28-day NASR subscription (`navdata/faa_ground.go`, #1848). apt.dat is not part of a
cycle: it gave Denver Ground 121.85 and 127.5 when the FAA and Navigraph both listed
121.85 and 121.35. `faa_ground.tsv` holds every VHF frequency `FRQ.csv` lists as
`GND/P` or `GND/S`, 694 at 648 fields in the cycle of 24 December 2026, written by
`scripts/fetch-faa-ground.sh`. A field it lists gets exactly those as its Ground
frequencies:

- One the field already had keeps its entry and its place, so the first published,
  which is the position always open, stays the first. A new one takes the label the
  field's Ground goes by.
- Primaries come before secondaries. Kennedy ships its spare first.
- A frequency the field publishes for another service is not made Ground. Metering
  is not Ground: Houston's 119.95 goes.
- Scenery an operator installed is left as its author wrote it.

Against the installed apt.dat that changed 60 fields: 23 with another frequency
(Denver, San Francisco, Salt Lake City, Midway), 14 given a Ground they did not have,
10 given more (O'Hare three to five, Boston one to two), 3 fewer, and the rest
reordered. The table's hash is part of the dataset ID, so a new cycle's table builds
a new dataset. Run `scripts/fetch-faa-preferences.sh` for the same cycle, so the
areas in `preferences.yaml` are given to frequencies the field has.

## Fields the cycle renamed

A field the cycle renamed takes the cycle's identifier (`navdata/renames.go`,
#1302). apt.dat is not part of a cycle: Palm Beach is KPBI there and KDJT in the
cycle, its atc.dat, the weather and the timetable, and joined on the identifier
the TRACON on 123.625 had no airport and asked DAL2912 to say position 215
times. A scenery airport is the cycle's when the two reference points are within
half a mile, neither identifier is known to the other source, neither has
another candidate, the scenery field has a runway and the cycle's identifier is
four letters (Jiayuguan is ZLJQ in apt.dat and ZL02 in the export, and stays
ZLJQ). The old identifier is kept as `Former`: `Dataset.Airport` and
`PublishedStations` answer to it, and the flight projection files the
simulator's KPBI as KDJT, so every comparison is between two of the same. The
taxi diagram keeps the scenery's, because the cockpit finds the scenery to light
by it.

## Runways the cycle renumbered

A runway the cycle renumbered takes the cycle's number (`navdata/renumbers.go`),
for the same reason: Tuxtla (MMTG) is 14/32 in apt.dat and 15/33 in the cycle,
so N508SB was cleared for takeoff on "runway three two" and the ILS, published
for 33, belonged to no runway. It is matched by pavement, never by name, and
changed only where both ends moved by one number in the same direction with the
same letter, neither name is on another runway in either source, and every
parallel moves too; anything else is a disagreement and keeps the scenery's.
Runway ends, hold lines, runway taxi segments and flows change together. The old
number is `contract.RunwayEnd.Former`: never said, and understood from a pilot
reading it off the simulator's sign, which each role translates once, where it
reads the judgement (`Surface.CurrentRunway`).

## What a position is called

A position is called by a name navdata builds, never by apt.dat's label, which
is whatever a scenery author typed: Ottawa's are DLV, GND and ARR, and a pilot
pressing the button was heard to say "DLV". The name is a place, a service and a
qualifier (`navdata/spoken.go`). The place is Navigraph's call name for the
channel, which is the unit's and not always the city's (KJFK's tower is Kennedy,
KSFO's approach NorCal), then the call name for the same service there, a place
the label writes, the city and the airport's name. The service is the
frequency's classification in the words of the field's standard: delivery is
"Clearance" under the FAA and in Canada and "Delivery" under ICAO and CAP 413,
and a label naming a variant (Arrival, Terminal, Director, Radar) keeps it. The
qualifier is the label's ("South", "2", "VFR North"), because nothing else says
which position it is. `PublishedStation.Name` carries it, and `Label` the
source's text. `DEL` is a service only with no other service word after it,
because it is also the "del" of Del Rio, whose approach was classified as a
delivery position.

## Centres and oceanic control

`atc.dat` is where enroute control comes from: it names every tower, terminal
and centre controller and draws the airspace each owns. Oceanic control is in no
file at all, so its positions and HF channels are a built-in table fingerprinted
by its own version, drawn on the oceanic FIR outlines the Navigraph export
publishes where the installation has one. It lists a centre's channels and names
none of them — Toronto's block is twenty-eight bare `FREQ` lines over one
boundary — so which one a controller says came down to the first in the file,
and at Toronto that is the terminal's. The names are in the other file: a
channel a field inside a facility's airspace publishes under a name identifying
a different position is that position's, and `Facility.Channel` skips it. Read
the name rather than count the collision, because it cuts both ways — a field
publishing a centre's channel as "CTR Toronto" is the centre confirming itself,
and VHF is reused worldwide so a collision in Finland says nothing about
Ontario.

## A centre's sectors

A centre's sectors are its fields' (`navdata/sector.go`). Nothing published
draws a sector, but the Navigraph export lists at each field the centre
frequency to call there (`com` type CTR: Hayden, Denver Center 120.475), which
is the low sector over it. Each such channel a field under a centre publishes is
a sector position of its own, `KZDV_CTR_120475`: its own memory, its own voice,
and a handoff with offer and check-in to the next sector, as between two
centres. Below FL180 the sky is the sector of the nearest field publishing one,
within 60 NM; above it, and beyond, it is the centre's own `KZDV_CTR` on the
channels no field names. A centre whose fields name none is one position, as
before. The nearest field's centre frequency is the field's own 77% of the time
in the US and 73% in Canada, so a boundary is approximate and costs a frequency
change a few miles early or late. Two sectors of one centre are two people
(`mine`, `StationView.Is`), and a sector keeps an aircraft that has crossed into
the next one, or into another centre's, while the pilot is still on its channel,
until it hands it on (`activation`'s `stillOnRadio`). They are still one centre for a level: a
sector climbs an aircraft into the centre's own sky above and hands it up on the
way, rather than saying "expect higher" from itself. A centre filed as two
blocks, below FL180 and above, is over the same fields in both
(`Facility.Over`), and its own channel is never one a field under it uses for a
recorded broadcast (`Facility.Broadcast`): Minneapolis above FL180 named 118.05,
Roscommon's ASOS. Within a terminal facility nothing hands an aircraft from one
of its positions to another yet (#1328).

## Terminal areas

The terminal area comes from the published airspace file instead, because
`atc.dat` names no TRACON over Canada at all: at Ottawa the only volumes over
the field are the tower's zone to 3,000 feet and a centre's from the ground to
60,000, so the departure position a pilot is handed to owned no sky and could
justify neither a climb nor keeping the aircraft. `airspaces/airspace.txt` was
already discovered and hashed into the dataset id and never read; it holds
26,077 published volumes, and Ottawa's terminal area is Class C to 12,500 feet.
The join is one-directional and adds no position: the field's own published
frequency still says which role works the volume, because a boundary is a fact
about the sky and a position is a fact about a facility. Which volumes are the
terminal area is decided by whether the column reaches the ground rather than by
its class letter — US Class B rises from the surface and is exactly the terminal
area, while Canadian Class B is 12,500 to 18,000 and is a centre's. A field with
a published terminal position and no volume over it gets nothing rather than
somebody else's sky. No volume reaching more than 100 NM from the field is part
of its terminal area: the files also publish control areas over whole countries,
and AUCKLAND CTA/C, 1,500 feet to FL600 over 380 miles, stacked onto Gisborne's
tower zone and made Gisborne Approach the owner of the sky 200 miles out of
Auckland. 427 of 1,578 terminal areas reached past 100 NM that way, Frankfurt's
to 361. The volume is the primary airport's alone: Class C is designated around
an airport with an operating tower served by a radar approach control, which
works every satellite under it (AIM 3-2-4). An untowered field publishing the
terminal's frequencies — Gatineau lists Ottawa Terminal's 128.175 and 127.7 — is
a satellite, gets no terminal airspace, and a call on those channels near it
reaches the primary airport's position.

## Towers stop at their zone

A tower's `atc.dat` volume is the tower's only up to its zone: the control zone
published over the field, never more than 5,000 feet above it
(`navdata.SplitTowers`, #1203). atc.dat files whole TMAs under towers — Mexico
City's runs to 29,500 feet and AMX949 at FL232 was the tower's. Above the zone
the sky is the field's own approach and departure positions', where apt.dat
publishes them, within 100 NM and never above a terminal area the field already
has; otherwise it is nobody's and the centre answers. A "tower" with no airport
whose volume reaches past 100 NM is a centre sector (ALGIERS CENTER SECTOR,
France's LTA) and keeps nothing.

## TRACONs stop at 100 NM

An atc.dat TRACON keeps only the volumes within 100 NM of its field, or of their
own middle under no field (`navdata.BoundTerminals`, #1261). Gran Canaria's ran
from 1,000 feet to FL460 over the whole Canaries centre, and MML101 at FL340 was
never handed from Casablanca to Canaries; Europe's free-route areas are filed as
TRACONs too. A field the rule would leave with no terminal sky whose volumes are
still a terminal area — FL245 at most, 125 NM at most — is kept whole by name
(`terminalReachExempt`): Montevideo, Barbados, Cayman and nine more. The bound
is lateral; volumes inside it that rise to FL460 and above (Athens, Tripoli) are
#1265.

## Holding positions

Holding positions are derived, not read: apt.dat says which taxi segments lie in
a runway's protected zone, and the hold line is where that zone begins. A
controller role is decided by a frequency's published name, never by its row
code, because X-Plane types tower, arrival, departure and advisory services
alike and v1 sent a pilot to the wrong controller because of it.

### Lines the network leaves out

Some ways onto a runway have no zone, or one that ends where another runway's goes
on, and so have no hold line (#1589). `navdata/hold_lines.go` adds one, from the
first of these that gives a place, and says which in `SurfaceNode.HoldSource`:

| Source | Where the line is | Lines | From |
| --- | --- | --- | --- |
| `painted` | where a painted runway hold line crosses the taxiway | 107 | apt.dat line types 4 and 54; the runway is on the left of the string |
| `zone` | where the runway's zone ends and another runway's goes on | 13 | the taxi network itself |
| `published_distance` | at the standard's distance from the centreline | 91 | FAA AC 150/5300-13B Change 1, tables G-1 to G-12; elsewhere ICAO Annex 14 Volume I, table 3-2 and 3.12.7 |

That is 211 lines at 99 fields, on the simulator's global apt.dat in December 2026
(`make test-xplane` counts them). The network itself gives 42,000. A runway's design
group is in no file, so the distance is the greatest the table has for its width or
length: 280 feet for a runway 150 feet wide, and a foot more for each 100 feet of
elevation; 90 metres under ICAO from 1,200 metres of length, and 60 below.

Most ways without a line keep none. One is left out where it would do harm:

- **Departures would go to it.** Ground takes a departure to the lines nearest the
  end of the runway. With the four lines Miami could have, every departure from 30
  would be sent over 27, and those from 12 to a line beyond 8R. So a line has to be
  farther from both ends than Ground looks. Miami gets none.
- **It is beyond a junction.** An aircraft taxiing past the runway would be stopped.
- **Another runway is in the way**, the place is inside the other's holding
  distance, or Tower would not yet take an aircraft there to be off the other one.
  It would wait for the second clearance before the first crossing was over.
- **The network draws nothing for the runway.** Montreal's 10/28 is in apt.dat and not
  in the cycle. It is closed, and taxiway C runs along it.
- **The way is one way, off the runway**, for the published distance.

None is put on runway pavement either. An aircraft that taxies along a runway to where
another crosses it would be stopped on the first. Where two runways cross each other,
one hold line covers both and is named for one: Sioux Falls's C2 and A2 are held short
of 27, and Tower's crossing of 27 takes the aircraft over 15/33 as well. That needs a
clearance over both, which is Ground's and Tower's, not a line.
