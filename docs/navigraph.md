# Navigraph's Little Navmap database against what navdata imports

`Custom Data/little_navmap_db/little_navmap_navigraph.sqlite` is Little
Navmap's compile of Navigraph's Jeppesen data. On this installation it is
AIRAC 2611, and so is everything else in `Custom Data`: `earth_*.dat`, `CIFP/`
and `airspaces/airspace.txt` are Navigraph's own X-Plane export of the same
cycle (each file's header says "Copyright (c) 2026 Navigraph, Datasource
Jeppesen"), and so is `1200 atc data/Earth nav data/atc.dat`: the FMS Data
Manager's manifest for its "X-Plane 12" entry lists it. The database is therefore a second encoding of data the console
already reads, and the question is which copy is better for each kind of fact.
The exception is apt.dat, which is X-Plane scenery.

Without a cycle installed, the same files come from the copies X-Plane ships:
`Resources/default data`, and `Resources/default scenery/1200 atc data` for
atc.dat. Until 13 December 2026 the shipped atc.dat and airspace.txt were not
read, and a stock X-Plane had no centre and no terminal area anywhere: 8
facilities, the built-in oceanic ones, against 7,638 with them.

## What we import, and whether the database has it

| Fact | Imported from | Database | Verdict |
|---|---|---|---|
| Airport frequencies | apt.dat | `com` | Database adds services apt.dat lacks (#907). Kept. |
| SIDs, STARs, approaches and legs | CIFP | `approach`, `approach_leg`, `transition`, `transition_leg` | **Database first, CIFP per field where it has none.** On 16 large fields 1,278 of 1,282 procedures read identically in everything a controller asks; the 4 that differ are KJFK's S approaches, which the database types VOR/DME, which is what ARINC's S means. The database has approaches at about 150 fields CIFP has none for (CYBN, CYED, many NZ and YM fields) plus about 690 US copter procedures; CIFP has 39 fields the database lacks (KPBI among them, which the database has as KDJT: a field the cycle renamed takes its new identifier and so its procedures, and the old CIFP file finds no airport, #1302). |
| Waypoints | earth_fix | `waypoint` | **Files kept.** `waypoint.airport_ident` is empty in every row, so the database loses which airport 167,174 terminal waypoints belong to. By ident and region the two agree to within 7 entries. |
| Holds | earth_hold | `holding` | **Files kept.** About 6,200 holds in earth_hold (for example 32DWI) are not in the database; it has 84 the file lacks. |
| Airways | earth_awy | `airway` | Equal: 76,011 against 76,023 distinct segments. Files kept, since the database adds nothing. |
| VOR, NDB, DME | earth_nav | `vor`, `ndb` | Equal to within 29 entries. Files kept. |
| ILS, localiser, glideslope | earth_nav (types 4–6) | `ils` | Both have them (the database has 11,869 at 9,435 runway ends). Neither is read by a controller yet. |
| MSA | earth_msa | `airport_msa` | Same data; the database stores it as an undocumented geometry blob. Files kept. |
| MORA | earth_mora | `mora_grid` | Same; database stores one blob. Files kept. |
| Transition altitude and level | earth_aptmeta | `airport.transition_altitude/level` | Same values (CYOW 18000/FL180, ZPPP 17720/FL197). Files kept. |
| Terminal airspace, restricted and danger areas | airspace.txt | `boundary` | Same Navigraph data in OpenAir. Files kept. |
| Runways, taxiways, gates, flows | apt.dat | `runway`, `parking`, `start` | **apt.dat for the pavement, the database for a runway's number.** apt.dat stays, by decision, but the database's runways are not compiled from it: they carry the cycle's designators, and apt.dat's are whatever the scenery was drawn with. Tuxtla (MMTG) is 14/32 in apt.dat and 15/33 in the database, on the charts and in CIFP, and its procedures and localizer, found by name, matched no runway. A runway is renumbered when both thresholds are on the same pavement (300 m along, 45 m across) and both ends moved by one in the same direction (`navdata/renumbers.go`): 799 runways at 747 airports on cycle 2612, after which 125 localizers have no runway at their field where 440 had none. With no database the CIFP runway rows say the same. |
| Centre and terminal positions, their channels and boundaries | atc.dat | `boundary` FIR/UIR | See below. |

## What the database added, and what it turned out not to

Taken in the order the first version of this document recommended:

1. **Magnetic variation — done.** `magdecl` is a one-degree world grid
   (360 columns from 0°E, 181 rows from 90°S, big-endian float32 after a
   count). navdata reads it, `contract.Declination` answers it anywhere, and
   it agrees with the export's own per-airport `mag_var` to 0.1° on average
   and 0.6° at worst over 400 fields. `contract.Airport`'s variation now comes
   from it rather than from the field's painted runway numbers (about five
   degrees), so Tower's and Departure's headings improve unchanged; Center
   decides 7110.65 4-5-2 on magnetic course instead of declining near north
   and south.
2. **Speed limits, fix roles, the missed approach — done.** Every
   `contract.ProcedureLeg` carries `SpeedKts`/`SpeedRule`, `Role` (IAF, IF,
   final approach course fix, FAF, MAP, hold) and `Missed`, from the export's
   typed columns and from the same ARINC fields in CIFP. A path through an
   approach ends at the missed approach point, `Procedure.MissedApproach` is
   what follows, and Approach's missed-approach altitude is read from it.
   Speed limits and fix roles are carried but no controller phrases them
   yet: "descend via" already includes the published speeds, and Approach's
   intercept altitude was deliberately left on the first altitude published
   on final, which is the conservative one. Both are for the next Approach
   and Center hardening passes.
3. **Localizers — done.** `contract.Airport.Localizers` carries every ILS,
   localizer and LDA: runway end, ident, frequency, true course, antenna and
   glidepath angle. 177 runway ends have a localizer more than five degrees
   off the centreline (Washington National's LDA to 19 at 136° against a
   175° runway); Approach now flies those finals on the localizer's course.
4. **FIR and UIR outlines — partly.** atc.dat's domestic centres are already
   drawn on these lines to the same points (Kunming 311 points against 311,
   Hanoi 160 against 160), so replacing them changes nothing, and the
   Guangzhou–Hanoi handoff that was missed was not a boundary error. The
   oceanic areas were in no file and were rectangles; all eight now take the
   published outlines and keep their HF channels. A region with a published
   frequency that no centre works gets a centre built from the export; on
   this cycle there is none, because atc.dat files Gander Centre as GANDER
   OCEANIC with sixty VHF channels over Newfoundland.
5. **Airport facts — not used.** The export's `country` is Navigraph's area
   code (VVNB is "PAC", ZPPP is "EEU"), and `city` is filled at 3,694 of
   22,342 fields. apt.dat names the country and city almost everywhere, and
   remains the source.

Not taken up: DME-arc transitions (7,803) and vertical path angles (47,991
legs) are in the export and in CIFP, but nothing decides "established" from
them yet.
