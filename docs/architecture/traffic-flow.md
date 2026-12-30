# A busy field: how the talking is spread out

Status: proposal, 26 November 2026. Follows `traffic.md`. Items 1–3 were built in #1088 and item 4 in #1094.

## Why

The load test (`scripts/load_traffic.py`) put sixty AI aircraft at Toronto: forty at stands, all on Clearance
Delivery 121.3, and twenty inbound, all on Arrival 132.8. The console kept up (34 ms median to decide a turn)
and the frequencies did not. A clearance exchange is about thirty-five seconds of airtime (call, clearance,
readback, "readback correct"), so forty departures on one channel need about twenty-three minutes.

Real facilities never put that on one voice frequency. They do four things, roughly in order of how much they
take off the air:

1. **Clearances are not spoken.** Airline departures at Toronto and the US hubs get a pre-departure clearance
   (PDC) by ACARS datalink; Europe uses CPDLC departure clearance (DCL). The crew checks in with Ground
   "with the PDC". Delivery's voice frequency is GA and exceptions.
2. **Demand is spread before it reaches a radio.** A flight calls when it is ready against its schedule;
   airports with collaborative decision making issue start-up slots (TOBT/TSAT). Arrivals are metered upstream.
3. **The work is split into sectors.** Ground by area, Tower by runway complex, Departure by runway or
   direction, Arrival by feeder sector per arrival gate plus a final. Toronto publishes three Ground, two Tower,
   two Departure and four Arrival frequencies.
4. **Positions are combined and split with the traffic.** One controller works several sectors on one
   frequency when it is quiet; another opens when it is busy, and aircraft are moved.

## What the console has

| | Data | Built |
|---|---|---|
| Uplink elements (D3, CPDLC-shaped) | every transmission | Delivery's clearance is `cleared_as_filed` plus its elements |
| Schedule | timetable: off-block and take-off times | spawner parks a departure 5–20 min before take-off |
| Named sector positions | apt.dat + Navigraph names (Ground South/North/Center, Tower South/North) | `contract.Sectors` chooses by name and position |
| Departure frequency per runway in use | apt.dat runway uses | Delivery clears with it, Tower hands off to it |
| Four Arrival frequencies | Navigraph | all reach the Approach role; nothing chooses among them |
| How busy a channel is | `frequency.Occupancy` (T8) | recorded, read only by AI pilots |

## 1. Pre-departure clearance by datalink

**What changes for a pilot.** An AI departure asks Delivery for its clearance by datalink, receives it as
elements with no airtime, acknowledges it by datalink (the WILCO), and calls Ground "with the PDC". A real
pilot's voice clearance is unchanged; Hoppie/CPDLC for real pilots later uses the same path.

**The path, reusing what exists:**

- A **datalink turn** enters where a menu press does: `stt.completed` with a new `Source: datalink`, the
  menu key on `Selection`, an ordinal, and the radio fact of the frequency it is addressed to (so routing
  sends it to Delivery exactly as today). It is not on the air: no occupancy, no party line, not relayed to
  other pilots.
- `contract.Transcript` carries it (`Datalink bool`, alongside `Typed`), so the role knows the channel the
  request came by. The role answers on the channel it was asked on: Delivery marks its clearance
  `Transmission.Datalink`.
- `internal/transmission` sends a datalink transmission as its elements and text with **no speech**: an
  egress envelope with the uplink and a datalink frame (for a real cockpit later, the Hoppie bridge), no
  occupancy, no party line, and the delivery result reported as soon as the aircraft has it.
- The **WILCO is the readback.** The AI pilot answers by datalink with the readback item (key = the
  instruction's fingerprint), which `readback.Check` already answers `correct` with no model. Delivery's own
  readback policy is unchanged: correct, then the strip goes up and the handoff is to Ground. The difference
  is that "readback correct" is not spoken, because a WILCO is not answered by voice.
- **Ground's check-in** carries "with the PDC" from the pilot's menu sentence when the strip is up; Ground's
  behaviour is unchanged because it already reads the strip.

**Who decides PDC.** Whether a field issues PDCs is a fact about the field. Canada and the US do at airline
airports; most of Europe uses DCL where equipped. Proposal: a role-level rule in Delivery, under its national
standard (`contract.StandardOf`): offer datalink where the standard is `faa` or `canada` and the field has a
published Delivery position; AI pilots of airline callsigns use it there.

**Touches:** `turn` (source), `contract` (Transcript.Datalink, Transmission.Datalink), `internal/panel`
(a datalink press), `internal/transmission` (no speech), `internal/panel/conversation` (recorded as datalink),
Delivery (answer on the channel asked, no "readback correct" by voice), the AI pilot (presses by datalink
where offered). Routing and the runtime unchanged.

## 2. Calls paced by the schedule

The spawner already parks a departure 5–20 minutes before its take-off. Today its pilot calls the moment it
is aboard. Proposed: a departure's pilot calls for its clearance at **off-block − 10 min** (or at once if
that has passed) and asks to push at **off-block**, both seeded so a bank does not call on one second. The
timetable carries off-block; the pilot is told it at boarding. The load test then boards from the timetable
for a busy hour at CYYZ rather than sixty at once.

As built, a departure whose call time has passed when it is put at its stand does not call at once: those of
one field call three minutes apart (`traffic.md`, "The bubble").

**Touches:** the spawner and `aipilot.Aircraft` (a schedule), `aipilot.Decide` (a call not before its time),
`scripts/load_traffic.py` (board from the timetable). No controller.

## 3. Arrival sectors

Toronto's four Arrival frequencies all reach the Approach role; every arrival is told to contact the first.
Proposed: Approach's handoff target, and Center's handoff to Approach, choose **one of the published
Arrival positions by where the aircraft comes from**: the arrival gate of its STAR where it is on one, and
otherwise its quadrant from the field. Navdata names some positions ("North", "South"); where names say
nothing, the published order is split into quadrants by bearing. Final (the position the aircraft is on
for the approach) is the same position unless the field names a Final.

**Open decision:** the split is Approach's policy and not a published fact. Quadrant by bearing is
defensible and arbitrary; STAR-by-gate is better where CIFP gives the gate. This needs your call before it
is built, and it changes `contract.Sectors` (or a sibling), Center's handoff and Approach's.

## 4. Combine and split by load

Built (#1094). A role's published positions at one field are **combined** on the first published when quiet
and **split** when busy. `routing.Staffing` is the record, one per field and role in Redis, fenced by a
revision so every console names the same positions (`redis.StaffingStore`, expiring two hours after the last
check, so a field nobody asks about goes back to combined). `Directory.Working` reads it before choosing a
sector, and names only the open positions; combined, it names the first published wherever the aircraft is.

- **Load** is the union of every claim on the channel over a window (`frequency.Load`), kept 15 minutes
  beside the live claims by `redis.OccupancyStore`. Load and wait count only what was said in radio range of
  the field (#1384).
- **Wait** is how long each spoken transmission waited for its channel before it went out, behind the voice
  before it (#1142). The transmission worker records it per channel (`frequency.Waits`), kept 15 minutes
  like the load. Datalink waits for nobody and records nothing.
- **Split:** an open channel whose transmissions waited more than 10 s at p95 over the last 5 minutes opens
  the next published position, once the newest open one has had 5 minutes. It takes at least 10 waits, so
  one slow reply on a quiet channel opens nothing. It was a load over 60% until #1103: at Toronto's busiest
  hour Ground ran at 54% and split nothing, while a pilot on it waited 17 s at p95 to hear a reply. The wait
  is the thing a pilot feels.
- **Combine:** every open channel under 20% for 10 minutes closes the newest open position, once it has been
  open 10 minutes.
- At most one step per check, and a field and role are checked at most every 30 seconds, by whichever
  console asks first.
- **Who moves:** nobody already working a position. Routing still sends a call by the frequency it was made
  on, so an aircraft on a position that closes keeps talking to it; only the next aircraft named into the
  sector hears the change.
- **Which position** the next aircraft is named: the one its STAR gate or the published names say (item 3).
  Where neither answers, it is the open one whose channel was held least over the last 5 minutes
  (`Directory.quietest`): positions published under one label, no model, or an aircraft more than 9 km from
  the field, as every arrival handed to Approach is. Until 25 December 2026 it was the first published, so
  a split moved nobody. In a simulated Los Angeles all three Approach positions opened and 124.5 kept every
  arrival, with up to 100 instructions in ten minutes going out of date before they could be said.
- **Arrivals split by gate** are shared by load as well, at the first handoff only
  (#1574): `docs/development/routing-and-delivery.md`, "Sharing arrivals by load".
- **Real pilots** are named the same positions as AI aircraft.
- A record or a load that cannot be read names every published position, which is what a controller named
  before this existed.

Every voice is counted: a controller's transmission, an AI pilot's call, and a real pilot's push-to-talk,
which the gateway claims on `audio_start` on the channel it stamps and gives back on the transcript, the
cancel or the socket dropping (#1102).

**Measured (#1103, 27 November 2026).** Two 40-minute runs at CYYZ on the real day's traffic, 06:48–07:28 and
07:33–08:13 local, with no model. A run flies the hour it is started in unless the console is given
`-timetable-at`. Later runs use `-timetable-at 11:45`, so they fly the same morning bank, 12–13Z, Toronto's
busiest two hours. Each staffing change is logged as `staffing changed`, with the busy
fractions it read; `scripts/load_traffic.py` lists them.

- With PDC (item 1), Clearance 121.3 was 0–16% busy. Arrival 132.8 peaked at 22% and Tower 118.35 at 51%,
  so neither split. Ground 121.9 ran at about 30% in run 5.
- Every split in both runs followed a stuck exchange, not traffic. In run 5 CYTZ Tower opened its second
  position at 64% while one departure looped ready/readback (#1123). In run 6 CYYZ Ground opened all
  three positions, at 64% and then 86%, while one aircraft drew 154 of the 250 transmissions on 121.9
  (#1122). Neither run had a flap, and neither stayed under 20% long enough to combine.
- **A split moved nobody.** Without a model, `Working` cannot choose among open positions by name, and it
  names the first published one, so the next aircraft still went to the busy channel. Ground North's 121.65
  read 0% when the third position opened. Only Approach chooses by STAR gate without a model. A load run
  says whether a split helps only when it runs with the sector model.
- The 30-second check ran often enough: each record's `checkedAt` kept within a minute of the run.

**Measured again, with #1122, #1123 and #1135 in (27 November 2026).** Two 40-minute runs at `-timetable-at
11:45`, run 8 with the model and run 9 without. The hour repeats: each boarded 50 aircraft and made 324 and
327 transmissions.

- **Nothing split.** Toronto Ground 121.9 peaked at 53% and 54% busy, Arrival 132.8 at 35% and 40%, Tower
  and Departure at 31–35%. With the stuck exchanges fixed, the busiest morning hour stays under 60%. So the
  question the model was meant to answer, whether a split moves aircraft, did not come up. Run 8 made one
  model call, because the AI fleet calls by button and the sector question is asked only once a position
  splits.
- **The cost moved to the wait.** One voice at a time (#1142) queues each transmission until the channel is
  quiet. Deciding a turn still takes 35 ms at p50. From input to the channel, a turn took 4.1 s at p50, 13–16 s
  at p95 and 30 s at worst, against 42 ms, 97 ms and 154 ms before #1135. On Ground 121.9 the wait was
  5.3 s at p50 and 14–17 s at p95; on Arrival 132.8 it was 25 s at p95. Datalink clearances waited nothing.
- At 54% busy, a pilot on Toronto Ground waits five seconds on average to hear a reply, and seventeen at p95.
  So whether 60% is the right point to split is now a question about those waits (#1103).

**Opening by head count: measured, not built (30 December 2026).** The question was whether a Ground
position should also open when enough aircraft are tuned to Ground, before the wait says so. Four recorded
three-hour runs (kden/10, kord/26, katl/2, kmia/1, all before item 5) were read for the aircraft tuned to
each Ground channel, from the telemetry every ten seconds, averaged over five minutes.

- **The wait already opens a position at a handful of aircraft.** The second Ground position opened with
  about 5 aircraft tuned to Ground at Denver (minute 14), 7 at O'Hare (minute 4), 4 to 7 at Miami and 14 at
  Atlanta (minute 3). O'Hare's third opened at 12 (minute 9), Atlanta's at about 20 (minute 8).
- **So a head count would open nothing sooner.** At 8 to 12 aircraft per open position it would have opened
  Atlanta's second position three minutes earlier, which had 13 aircraft when the run began, and no other.
- **The wait does not follow the head count.** Over 150 five-minute windows with ten transmissions or more, a
  channel's p95 wait was over 10 s in about two thirds of them whether 3 aircraft were tuned to it or 40
  (the wait taken from the log, as the time from queued to heard less the airtime).
  With ten waits the 95th percentile is the longest one, so one reply held behind one long transmission
  opens a position.
- **Miami opened and closed its second position eight times** in three hours, each time on 10 to 12 waits
  with a p95 of 22 to 30 s, and never had more than 9 aircraft on Ground.

Nothing was changed. If Miami's flapping matters, the head count is better used the other way, as a floor:
no second position below some ten aircraft per open one. That would have opened Denver's second position
at about minute 17 and O'Hare's third at about minute 21.

## 5. Ground by area

Built 30 December 2026. Until then a Ground position was chosen by a model reading the published names, or
by load where the names were alike, as they are at 45 of the 136 fields that publish several Ground
frequencies (Denver, O'Hare, Schiphol, Haneda). Load balanced them (Denver 50/50, O'Hare 34/33/33 in kden/10
and kord/26), with neighbours at one junction on different frequencies. Atlanta, whose names carry a split,
ran 79/21/0 in katl/2.

`routing.Directory.byArea` now answers first for Ground, with no model. A field's areas are the first of:

1. **The preferences table** (`runwayinuse.Ground`). Each position has a side of the field or the runways it
   serves. The `published` section of `preferences.yaml` is generated from the FAA's NASR `FRQ.csv`, whose
   sectorization column gives 11 US fields by side (Denver EAST and WEST) and 8 by runway (Atlanta). Its
   `airports` section is typed from a chart and wins.
2. **The published names**, where each carries a compass word or a pair of runway ends: about 49 fields.
3. **Strips along the main runways**, one per position, each holding as many stands as the next.

One position may be left unsaid and takes what the others leave. The table and the dataset are not always of
one cycle: apt.dat gives Denver 121.85 and 127.5, the FAA 121.85 EAST and 121.35 WEST, so 127.5 is west.

**Not divided:** a field the table marks `divider: none`, because the FAA lists one primary and a secondary
or metering frequency (Kennedy, San Francisco, 13 fields) or divides by something else (O'Hare: inbound and
outbound); and a field with a position named as an apron, ramp, planner or metering. Those keep the names
and the load.

**Why along the runways.** On the ground tracks of four recorded flights, strips along the runways were
crossed by 36% of aircraft at Denver, 42% at O'Hare, 27% at Atlanta and 22% at Miami; across them by 42, 47,
37 and 47%. Equal wedges round the terminal made 26% of O'Hare's aircraft cross twice or more. All seven
two-way compass splits the FAA publishes run along the main runways.

**Assigned once.** An aircraft keeps the position it is first named, as before (#1328). On the same tracks
that leaves 4 to 20% of Ground's calls going to an aircraft that has taxied into the next area, and costs no
handoff.

**Fewer open than published:** the areas are of every published position, and an aircraft whose own is
closed goes to the open one whose area is nearest. Two positions published for one side (Dallas, east) share
it by load.

**What it does not change.** Denver's two channels were each about 60% busy when balanced. An area moves
the same words between the same channels.

## Order

1 and 2 take most of the talking off the air and are built first. 3 needs the split decided. 4 waits for 3
and for flights at a busy field to say whether it is needed at all.
