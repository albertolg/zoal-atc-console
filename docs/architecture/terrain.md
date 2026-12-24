# Terrain: what a radar position may descend to

Status: steps 1 to 4 are built, as of 16 December 2026. Steps 5 and 6 are built
too, as findings A96 and A97 in `docs/approach.md`, with the comparison under "Who uses
it". The decisions at the end are taken as recommended.

It follows finding A89 in `docs/approach.md`, which stops vectors at runways
whose approaches turn all the way down, and covers everywhere else that this
console gives an altitude or a heading without knowing the ground.

## What happened

ANZ115 flew into Queenstown on 15 December and landed safely. The instructions
it was given, with the highest ground around it read afterwards from the
simulator's own mesh:

| Time (UTC) | Instruction in force | Aircraft at | Highest ground within 5 NM | Minimum, 2,000 ft above it |
| --- | --- | --- | --- | --- |
| 20:10:11 | descend to 11,400 | 30,300 | 8,241 | 10,300 |
| 20:12:14 | 11,400, heading changed to 125 | 26,000 | 9,908 | **12,000** |
| 20:14:42 | descend to 9,800 | 20,800 | 6,466 | 8,500 |
| 20:17:10 | 9,800, speed 220 | 14,900 | 6,414 | 8,500 |
| 20:20:08 | maintain 11,400 until established | 9,900 | 5,472 | 7,500 |

Two things are wrong, in opposite directions:

- **Too low.** Beside the 9,908-foot summit, 37 miles out and outside every
  published circle, 11,400 feet is 600 below the minimum if that ground is
  designated mountainous (the designation was not checked). It was harmless only
  because the aircraft was still at 26,000.
- **Too high.** At the turn onto final 7,500 would have done, and it was told to
  climb to 11,400.

Both come from the same place: the only minimum any position reads is the
published sector altitude, one number for a half circle of 25 miles.

## What each position knows today

| Position | What it checks |
| --- | --- |
| Approach | `Airport.SafeAltitudeAt`. Inside a published circle, the highest sector over the point. Outside every circle, the field's highest sector, which says nothing about the ground there |
| Departure | Nothing |
| Center | Nothing |
| Tower, missed approach | Nothing |
| Any | No alert for an aircraft descending toward the ground |

`earth_mora.dat`, one minimum per degree square, is parsed into the dataset and no
controller reads it. The obstacle file is hashed and not decoded.

## What the rules say

Read in the documents themselves on 15 December, except where the row says so.

| State | Distance | Height above | Source |
| --- | --- | --- | --- |
| United States | 3 NM; 5 NM at 40 NM or more from the radar, or with several radars combined | 1,000 ft; 2,000 in designated mountainous areas | Distances: FAA JO 7210.3 3-8-1. Heights: Order 8260.3G 11-3-3 |
| Canada | 3 NM; 5 NM beyond 60 NM from the radar, or where such a radar may be used | 1,000 ft; 1,500 or 2,000 in designated mountainous areas | TP 308 Annex B, the 2011 edition; 9.1 is current and was not readable |
| United Kingdom | 5 NM, and 15 NM ahead within 20 degrees of the track; 3 and 10 within 15 NM of the radar, where a chart is published | 1,000 ft, no mountainous figure | CAP 493 12th edition, 1-6 14A; CAP 777 |
| Australia | 3 NM on a display range of 50 NM or less, otherwise 5 | 1,000 ft, no mountainous figure | MOS Part 172 10.2.9 |
| New Zealand | 5 NM | 1,000 ft; 2,000 mountainous; 3,000 in volcanic zones | AIP ENR 1.6 5.12 (a copy dated March 2019) |
| ICAO, where the state says nothing else | 3 NM; 5 NM beyond 20 NM from the radar | 300 m, no mountainous figure | Doc 8168 Vol II, II-2-6, 6.2.3; Doc 4444 8.6.8.2 |

What the console uses where a row leaves a choice:

- **Canada**: 2,000 feet wherever the ground is mountainous. The east is allowed
  1,500, by areas the Designated Airspace Handbook draws and nothing here reads.
- **United Kingdom and Australia**: 5 NM. The smaller distance needs a published
  chart or the range the controller's display is set to.
- **Anywhere else**: 5 NM, 1,000 feet, and 2,000 where mountainous (decision 1),
  which is more than ICAO asks and what European rules ask of a flight with no
  published minimum (SERA.5015(b)).

Also used below:

- The controller, not the pilot, keeps an IFR aircraft on a vector clear of the
  ground, and one cleared direct off its route (Doc 4444 8.6.5.2; 7110.65 5-6-1,
  5-6-3).
- A departure may be vectored below the minimum while it climbs clear of what is
  ahead (7110.65 5-6-3). Every departure is taken to climb at least 200 feet a
  mile (AIM 5-2-9).
- Mountainous ground is ground that changes by more than 3,000 feet within 10 NM
  (Doc 8168, Part I, definitions).
- Within 25 miles New Zealand also allows the published sector altitude, which is
  what Approach uses now.
- New Zealand adds "radar terrain" to the first such clearance, and has "maintain
  terrain clearance visually".
- Minimum safe altitude warning: New Zealand looks 40 seconds ahead, and 15 on
  the approach path, and says "terrain alert". The FAA's words are "low altitude
  alert, check your altitude immediately" (7110.65 2-1-6). Doc 4444 15.7.4 leaves
  the figures to the state, and has a vectored aircraft told to climb and any
  other told to check its level.

## The data

X-Plane's global scenery has an elevation raster in every one-degree tile: 1,201
by 1,201 points in metres, about 90 metres apart. It is the ground the pilot
flies over, unless they have other scenery.

- **Checked.** Against ANZ115's own altitude less its height above ground, 427
  samples: median error 43 feet, 95th percentile 204, worst 492.
- **Size.** 18,197 tiles, 59 GB. Each is a 7z archive, 3 MB on average and up to
  10 MB near cities. Extracting one took 0.02 to 0.42 seconds here.
- **Not in it.** Masts and buildings. `DOF.DAT` has them for the United States
  only.

**Proposed shape.** A package `internal/terrain` reduces a tile to its highest
point per half-minute cell: 120 by 120, 29 KB. It reads a tile the first time an
aircraft is near it and keeps the reduced copy on disk, keyed by the tile's size
and modification time. An aircraft needs the tiles within about 60 NM, usually
six to nine. Reducing the whole world first would read 59 GB and make 524 MB, to
use a few dozen tiles. A cell keeps its highest point, so it is wrong only toward
too high, by at most half a mile of position.

Controllers see one port, in `contract/terrain.go`:

```go
type Terrain interface {
	// Minimum is the lowest altitude for the whole path: the highest any point
	// of it needs.
	Minimum(ctx context.Context, query TerrainQuery) (TerrainMinimum, error)
	// Ground is the highest ground directly under a path, for the alert.
	Ground(ctx context.Context, path []Point) (feet float64, found bool, err error)
}
```

The query carries the path, the country of the position asking, and where its
radar is, because the distances depend on both. The answer says where on the path
the altitude is needed and what it was read from (`TerrainBasis`): the mesh, the
grid minimum where a tile is missing, or nothing. The states' distances and
heights live in `internal/terrain` as one table, each row with its source, because
they are a published fact and not a position's opinion. Nothing known is its own
answer: a position that gets it keeps what it does today.

The grid is one number for a degree square, so it never overrides an altitude
published for the place itself, such as a sector altitude.

## Checking a whole vector

A minimum at the aircraft is not enough: the ground that matters is where it will
be. A heading is checked along the path to be flown:

1. From the aircraft, the turn at its speed and standard rate, with a few seconds
   before it starts.
2. Then the heading, until the next instruction is due: the base, the turn onto
   final, or the fix. Where nothing is planned, three minutes.
3. The minimum for that path is the highest along it.

What to do with it, in order:

- The assigned altitude is at or above the minimum: give the vector.
- The minimum rises only further on: give the descent to the minimum of the whole
  path now, and the rest once past the high ground. This is the step-down
  `owedLevel` already does for traffic.
- The minimum is above the aircraft: give a heading that keeps clear if there is
  one, otherwise the climb with the heading.
- Neither works: no vector. The aircraft stays on its published route and is
  cleared from there, as A89 does.

A published route or procedure needs no check. Its own altitudes are the
minimum.

## The profile to final

Approach has two assumptions that only hold at a flat field:

- **Every final descends at three degrees** (318 feet a mile,
  `glidepathFtPerNM`). Aspen's is much steeper. A final published at more than 3.7
  degrees is now worked at that, from the angle the procedure publishes (A97,
  #1465).
- **An aircraft at or below the altitude it joins at is never too high**
  (`excessFt`). Where the sector altitude is high, that altitude is itself above
  the glidepath: at Queenstown 11,400 counted as not too high where three degrees
  is about 5,000.

The second was tried and left as it was. It decides when the base is turned, and
without it nine of 26 arrivals flown were turned away or round once more, six of
them at flat fields. In mountains step 5 lowers the altitude joined at, which
takes away most of the reason for it.

## Who uses it

| Step | What | Can it change a flat field? |
| --- | --- | --- |
| 1 | `internal/terrain`, the port, the container's access, and a log line where an assignment is below the minimum. Nothing said differently | No |
| 2 | Approach raises an altitude or refuses a vector the minimum does not allow | Only where today's altitude is unsafe |
| 3 | Departure's and Center's vectors, direct routings and descents; a missed approach given a heading | Same |
| 4 | The terrain alert, for every position with the aircraft on its frequency | Only for an aircraft about to hit the ground |
| 5 | Approach goes below the published sector altitude where the terrain allows, at fields in mountains, for an aircraft on its vectors | Only one within 25 NM of mountains |
| 6 | The profile to final | Only where a final is published steeper than 3.7 degrees |

Step 5 is kept to mountains (decision 3) because the terrain minimum is much lower than the published one
at flat fields too. With the United States' distances and heights:

| Field | Published sector altitudes | Terrain minimum within 15 NM |
| --- | --- | --- |
| Ottawa | 2,900 to 3,000 | 1,400 to 1,900 |
| Minneapolis | 2,700 to 3,500 | 2,000 to 2,200 |

Everywhere, it would bring arrivals down 1,000 feet lower and change where they
turn in. It would also drop below masts the mesh does not have.

**The gate for steps 5 and 6** is that nothing is said differently at a flat field.
It is shown two ways, because each misses something:

- **Recorded flights**, replayed before and after and compared line by line. A
  replayed aircraft flies what it flew and not what it is now told, so this shows
  changed words and never a changed path. Six are set aside in
  `~/atc-flight-captures`, where `-recordings-keep` does not reach them: `flat`
  holds NWK2741 into Perth, ACA112 into Toronto and AC21 from Toronto to Montreal,
  and `mountain` N508SB into Tuxtla and ANZ115 into Queenstown twice.
- **Whole arrivals that do as they are told**, `TestArrivalsOverTheRealGround` in
  `make test-xplane`: 38 of them, 12 at flat fields. Each must stay above its
  state's own minimum on a heading, within 100 feet.

On 16 December, before and after:

- NWK2741 and ACA112 were told the same words by Approach. The other four had not
  been compared when this was merged; #1458 has them.
- All 12 flown arrivals at flat fields heard the same words. So did those at the 14
  flat fields of a wider sweep of 165 arrivals, whose figures are in finding A96.
- Neither has been flown in the simulator.

## The container

`docker-compose.yml` mounts the X-Plane folder at `/xplane`. Its global scenery
there is a symlink to another volume, so inside the container it points at
nothing. The Makefile follows the link, and the folder it leads to is mounted
read-only at `/scenery`, given by the setting `ZOAL_ATC_SCENERY`; empty means the
folder under `-xplane`. X-Plane ships Hawaii, Portland and Juneau in a second
folder, "X-Plane 12 Demo Areas", which is read as well. The reduced tiles are
kept in `ZOAL_ATC_TERRAIN_CACHE`, a host folder the replicas share, so a rollout
does not read them again.

A console without the scenery, such as a standalone one on a machine with no
X-Plane, uses the grid minimum.

## Decisions

Taken as recommended, 15 December:

1. **Where a state's figures are not known**: 5 NM, with 2,000 feet only where the
   ground counts as mountainous.
2. **What counts as mountainous**: ICAO's own measure, worked out from the mesh.
   Two states publish their areas, the United States in 14 CFR 95 subpart B and
   Canada in its Designated Airspace Handbook. No file here has either.
3. **Step 5**: only where the ground is mountainous, so flat fields keep the
   published altitudes and today's vectoring, and the masts stay covered.
4. **Reading 7z in Go**: `github.com/bodgit/sevenzip`, BSD-3, no C. Three tiles
   around Queenstown took 0.24 to 0.56 seconds each.
5. **Pilots with other scenery**: their ground is not used. `terrain.Watch` logs
   where it is more than 500 feet from this one.

## Not covered

- Obstacles outside the United States; no source is known here.
- Cold-temperature corrections to minimum altitudes.
- Real minimum vectoring charts. The FAA publishes its own, and using them where
  they exist is a separate piece of work.

## Sources

- FAA JO 7110.65: <https://www.faa.gov/air_traffic/publications/atpubs/atc_html/>
- FAA JO 7210.3 3-8: <https://www.faa.gov/air_traffic/publications/atpubs/foa_html/chap3_section_8.html>
- ICAO Doc 4444, 16th edition: <https://b737mrg.net/mrg_download/ICAO-PANS-ATM-DOC4444-16th_edition_2016.pdf>
- New Zealand AIP ENR 1.6, a third party's copy: <https://www.readkong.com/page/enr-1-6-ats-surveillance-services-and-procedures-aip-new-8694583>
- Transport Canada TP 308 / GPH 209, Annex B, 2011 edition (9.1 is current and was not read)
- UK CAP 493, 12th edition, section 1 chapter 6, 14A; CAP 777; CAP 413 5.10
- Australia, Part 172 Manual of Standards 10.2.9.1
- ICAO Doc 8168 volumes I and II: what is mountainous, and the surveillance minimum altitude
- FAA Order 8260.3G (TERPS) 11-3-3; AIM 5-2-9
