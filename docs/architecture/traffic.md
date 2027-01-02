# Traffic the console flies: real airline flights, flown by pilots it controls

Status: **design**, written 26 November 2026. Nothing here is built except
what "Where we start" lists. It changes both repositories: this console and
`~/git/zoal-atc`.

## The problem

Until now the only aircraft besides our pilots were the ones some other
traffic plugin put into the simulator (LiveTraffic, X-Plane's own AI). The
cockpit read them off TCAS, surveillance fused them, and every controller
treated them as **non-participants**: aircraft nobody on this console flies and
nobody on this console can talk to. That is right for real traffic in the real
world. It is wrong here:

- At a busy field the picture is full of aircraft the controllers cannot move,
  so they can only warn about them. Approach keeps them 1.5 NM or 500 ft away
  (A62), Center and Departure call them as traffic, and a pilot into CYYZ hears
  a stream of traffic advisories and safety alerts about aircraft that will
  never be sequenced, cleared or handed off.
- Their behaviour is the other plugin's. They taxi through hold lines, take
  off without a clearance and land on a runway the authority gave to our
  pilot. Nothing in the console can stop it.
- Half of `internal/surveillance` exists to make sense of them: multiplayer
  addresses that are not addresses, a pilot's own aircraft drawn late behind
  itself, broken TCAS feeds, coasting returns.

## The idea in one paragraph

The console makes its own traffic, and that traffic is made of **pilots**. Each
AI aircraft is a flight exactly like a real one, with telemetry, a tuned
radio, a callsign, a filed plan and a session. Its cockpit is a console
component instead of a socket. It calls on the frequency by pressing the
same menu a real pilot presses. It hears the controller's transmission on the
same egress stream, reads it back the same way and flies what it was told. The
controllers cannot tell it from a real pilot, and they are not allowed to try.
Which flights exist, and when, comes from a real day of ADS-B data
(`internal/timetable/build`). Only the sky within 30 NM of a real pilot is
flown. The aircraft's next two seconds are computed ahead of time, so a cockpit
draws it from known future positions and never has to guess. Real pilots' own
telemetry is relayed as it arrives, and their cockpits smooth it.

## Decisions

Each of these is argued in the section named.

| # | Decision | Section |
|---|---|---|
| D1 | An AI aircraft is a flight and a participant. No controller may branch on whether a pilot is AI. | [The AI flight](#the-ai-flight) |
| D2 | AI pilots talk only through the pilot menu: `Source: menu`, a key, no model. | [The AI pilot](#the-ai-pilot) |
| D3 | A transmission carries what it instructed as structured **uplink elements**, closed vocabulary, produced by the same phraseology call as the words. | [Uplink elements](#uplink-elements) |
| D4 | A role marks the menu item a normally flown flight would press now (`MenuItem.Expected`). The AI pilot presses it. The role owns when it appears. | [The AI pilot](#the-ai-pilot) |
| D5 | Which flights exist is the real traffic of the recorded day with today's weekday, shifted to today at the same UTC time of day. Its route comes from what was flown, and its clearance from our controllers. | [Where the flights come from](#where-the-flights-come-from) |
| D6 | Aircraft within 30 NM of a connected real pilot are flown and drawn; they spawn at 30 NM and despawn past 35 NM. One that has landed stays at its stand and flies its next flight. Beyond that, an aircraft on a real pilot's channel is flown, not drawn, out to 80 NM (85 to despawn). At most 12 to a channel, and arrivals to a runway two minutes apart. | [The bubble](#the-bubble) |
| D7 | The AI simulation runs 2 s ahead of the wall clock. A pilot's reaction delay is never shorter than that lead, so no sample is ever retracted. | [Time](#time) |
| D8 | Real pilots' telemetry is relayed to other cockpits the moment it arrives, unchanged. The cockpit smooths it. | [Drawing](#drawing) |
| D9 | The cockpit stops reporting TCAS traffic. Surveillance stays a picture of every aircraft, AI and real, built from what each one actually does and never from what it was told, so controllers can catch a pilot of either kind not complying. Fusion is deleted. | [Surveillance](#surveillance-every-aircraft-watched) |
| D10 | Only one voice transmits on a frequency at a time: AI pilots wait for it to be quiet, and real pilots hear AI pilots speak. | [The frequency](#the-frequency) |

## Shape

```text
 internal/timetable/build                    console (any instance, against one Redis)
 ┌───────────────────┐   timetable.sqlite   ┌──────────────────────────────────────────────────────────┐
 │ adsb.lol day  ──► │ ───────────────────► │ timetable ──► traffic: bubble + spawner                   │
 │ flights, routes,  │   (exported, versioned│                  │ spawn / despawn                        │
 │ types, tracks     │    content hash)      │                  ▼                                       │
 └───────────────────┘                       │   pilot (virtual cockpit, one per AI flight)             │
                                             │     presence + telemetry ─► plugin-telemetry ─► flight   │
                                             │     menu press ─► stt.completed (Source: menu) ─► routing│
                                             │     ◄─ egress (atc_reply + uplink) ◄─ transmission       │
                                             │     speak_ack ─► delivery result                         │
                                             │     autopilot targets ─► traffic: motion (2 s ahead)     │
                                             │                                 │ samples                │
                                             │ controllers ◄─ surveillance = participants (real + AI)  │
                                             │ traffic publisher: AI samples + real telemetry, 30 NM ───┼──► zoal-atc
                                             └──────────────────────────────────────────────────────────┘    XPMP2
```

Everything right of `routing` is unchanged: controllers, runtime,
activation, transmission and conversation never learn that a pilot is AI.

## The AI flight

An AI aircraft's flight ID is `ai:tt:<timetable flight id>:<UTC date it takes
off>`: one name for one day's flying of a flight, on every console and after
every restart. Before boarding one, a console claims that name in Redis
(`traffic-flown`, set if absent), so two consoles never fly one flight and a
restarted console does not fly the bubble again beside what the last one left.
A flight that parked, or left the bubble on the ground, keeps its claim for the
day; one whose console stopped or died is given back and flown again (#1079). One
that left the bubble in the air may come back (see [The bubble](#the-bubble)). Its cockpit
is `internal/aipilot`, which does for the flight what the gateway and the plugin
do for a real one:

- It holds the flight's **ownership lease** (`flight.Ownership`) with a fencing
  epoch, as a gateway does for a socket. Connectedness is still read from the
  lease, so a console that dies drops its AI flights the way it drops sockets.
  The AI flights move to another instance when the lease is reclaimed.
- It publishes **presence** (hello: callsign, type, Mode S, language English)
  and **telemetry** on `plugin-telemetry`, as `gateway.TelemetryReport`.
  Position, pressure altitude, both COM radios, transponder and the cockpit
  readings (selected altitude, heading, speed, baro) come from its autopilot.
  `internal/flight` projects it like any other aircraft. AI telemetry is sent
  every 2 s rather than every tick. Controllers throttle world changes to one
  window per flight anyway, and drawing does not go through this stream (see
  [Drawing](#drawing)).
- It reads its flight's **egress stream**, as the gateway does for a socket.
  For an `atc_reply` it waits the time the voice takes to say the sentence
  (`contract`'s speech-duration function) and publishes the same delivery
  result a `speak_ack` produces. The frequency gate in `internal/transmission`
  applies unchanged: an AI pilot that has retuned does not hear the reply, and
  the role is told so.
- It has a **filed plan**. `contract.FlightPlans` gains a second source beside
  SimBrief: the timetable's origin, destination, type, cruise and route.
  Delivery then clears an AI flight "as filed", exactly as it clears a pilot
  with an OFP. The route is a string in the timetable, so when the flight
  files, each place in it is looked up in navdata, nearest the point before
  it, and filed as the plan's fixes, the way a SimBrief navlog's are. A
  SID or STAR is drawn only between the runway and the fix the route names
  beside it: a route may leave a SID short of its end or join a STAR past its
  start, and drawn whole it would turn the aircraft back. The
  dashboard draws it fix by fix. With nothing assigned, the aircraft's own
  navigation flies those fixes in order, joining at the leg it is abeam, and
  only then turns for the destination. Before this, the AI flew the great
  circle to the destination.

The flight is a **participant**. The surveillance picture carries it with the
same `contract.Track` fields as a real pilot. `Track` gains one field, used only
by the dashboard for its ink: `Simulated bool`. An architecture test fails if
any package under `internal/atc/` reads it (D1). A controller that treated AI
pilots differently would be tested against a pilot nobody flies.

Leaving ends the session, and every role forgets the flight and gives back
what it holds: the cockpit publishes `flight.session_ended` before the
disconnect, as a real pilot pressing "new flight" does. A disconnect alone is a
real pilot's redial, which every position sits through. A console that is
killed never leaves, so every cockpit also sweeps the flight records: an `ai:`
flight no lease holds, silent for 30 s, has its session ended by whichever
console claims the end first (`ai-session-ended`), once (#1079). The sweep
leaves alone a flight the fleet still keeps: that one is flown on, not ended.

**The fleet moves between consoles** (`internal/fleet/holder.go`). One console
at a time holds the fleet lease (`simulator:fleet`, an ownership lease with a
fencing epoch), and only it spawns. Consoles that share the fleet hold a lease for
each group of pilots in its place ([Sharing the fleet](#sharing-the-fleet)), and
what follows is then true of each group. Every 2 s it saves each aircraft it flies
to `ai-aircraft` in Redis, fenced on that epoch: the motion state
(`motion.Snapshot`, every guidance and taxi, push and final as data), the AI
pilot's memory (`aipilot.MindSnapshot`: what it heard and still owes, the menus
it has seen, what it last pressed, when it is to make its first call), the
radios, and the spawner's record of it. Whoever holds the lease adopts every
saved aircraft nobody flies, as soon as its flight lease is free, and flies it
on under the same flight ID: its clock is the moment it was saved, so the next
steps compute the seconds nobody flew it and nothing drawn is taken back.

- A console that stops hands over: it stops every pilot and radio, saves each
  aircraft as it then is, lets each go with a disconnect and no session end,
  and releases every lease, so the next console adopts the fleet at once.
  The console waits up to 8 s for that, and for its other components
  (`supervisor.wait`), before it closes Redis and exits. Until 1 January 2027 it did
  not: of 184 consoles that stopped with a fleet, 51 exited first, and their aircraft
  stood in the air until the leases lapsed.
- The fleet lease is renewed on a loop of its own (`holder.keepLease`), apart from
  the tick that spawns, adopts and saves, so a tick that outlasts the lease does
  not lose the fleet. In the load run of 30 December 2026 (500 aircraft asked
  for at ten fields, four consoles) one tick did: a second console claimed the
  lapsed lease 22 s after the first, the fleet changed hands 14 times in seven
  minutes, and one field had 113 aircraft against an allowance of 50.
- Each aircraft's lease is renewed on the cockpit's loop and nothing else runs
  on it (`aipilot.Cockpit.Run`). The sweep for abandoned flights used to: it
  reads every flight and asks Redis about each ended one, with no limit on its
  time. In a load run of 30 December 2026 the machine slowed for about twenty
  seconds with 467 aircraft aboard, and every one of their leases lapsed in the
  same renewal, though no renewal had failed. The sweep now runs beside the
  renewals and is given up at the next one.
- A console that takes the fleet flies nothing new while the last holder still
  flies aircraft of its own: saved within a lease's lifetime, with their own
  leases held. It cannot count those, and would fly a second fleet beside them.
- A console that finds a lease lost, the fleet's or one aircraft's, does the
  same. Usually nobody took it: the console was too slow to renew, and so too
  slow to save. It saves an aircraft only if no other console has flown it
  since, which the flight's epoch shows: claiming the lapsed lease again gives
  the very next number. In the simulated O'Hare flight of 25 December (kord/20)
  such a console let its fleet go unsaved. It flew each aircraft on from a save
  36 s old (the median of 1,930 resumes), so aircraft jumped back and 112
  flights forgot something they had heard or said.
- Every save also writes where the aircraft is to one hash (`whereabouts.go`), which
  a console reads whole in one trip each second. It reads the whole of an aircraft
  only when it is to fly it on. It used to read every one of them, one trip each,
  every second.
- What was saved is read again once the aircraft's lease is held, because the
  last console saves just before releasing it.
- **Aircraft taken over are flown on together** (`sky.expect`, `sky.flyTo`).
  Boarding a fleet of 150 takes two to ten seconds. Each aircraft used to be
  flown through all the seconds it had missed as soon as it was boarded, among
  only those boarded before it. At minute 96 of kord/21 (25 December) SKW5402
  was boarded 2.4 s before UAL2771, which stood 65 m ahead at 27L's hold line,
  and was flown through it. All 19 pairs that stood within 25 m of each other
  for over a minute in kord/20 and kord/21 first did so as the fleet was taken
  over. Now every aircraft kept is put in the sky before the first is
  boarded, and the missed seconds are flown a step at a time by all of them,
  the ones furthest behind first. Each ends where it would have been without a
  handover. The real pilots on the ground are read first, since a console that
  has just taken the fleet has seen none.
- **A neighbour another console still flies is seen too.** Until this console
  holds an aircraft's lease the aircraft is unclaimed: in the sky for the others
  to stop behind, flown on from its newest save (at most about 2 s old while
  its console is well), and neither reported nor drawn here. An aircraft whose
  own lease lapsed is unclaimed until it is boarded again. One no longer kept
  leaves the sky, so nothing waits for an aircraft that has gone. One that
  cannot be read or flown on is given up, and costs the others nothing.
- A console that is killed hands over nothing. Its leases lapse in 15 s and
  the next holder adopts from the last save.
- The first report of an aircraft flown on is of where it is now (`holder.adopt`
  flies it there first). It used to be of where it was saved, which put one saved
  16 s before a mile back for two seconds.
- A save older than 5 minutes is not flown on. Its record is dropped, and the
  sweep ends its session.
- A transmission the last console had taken off an aircraft's egress stream and
  not finished saying stays unacknowledged. The next console reports it not
  played, and the controller says it again. A handover used to acknowledge it
  unheard: UAL436 lost its take-off clearance that way in the same flight, and
  shut 27L until the end.

AI flights are not recorded under `-recordings`. That directory keeps five
sessions, and AI sessions would push the real ones out. A real pilot's
recording does record the AI flights around it as traffic, so a replay has the
same sky (milestone 9).

## The AI pilot

The pilot is a small deterministic machine. It is tested by
`exploration.Run` (below), and it never calls a model.

**What it knows**:
- its own flight: phase, position, autopilot targets, what it is cleared to do;
- the uplink elements of every transmission it heard (delivered `ok`);
- the menu of the position it is tuned to, from `controller-menu`;
- whether the frequency is busy ([The frequency](#the-frequency)).

**What it does**, in this order, each time any of those changes:

1. A transmission it heard that requires a readback: after a reaction delay
   (1.5–4 s, drawn from the transmission ID so a replay reproduces it), press
   the menu's `Readback` item. The readback item's key is the instruction's
   fingerprint, so `readback.Check` answers `correct` with no model. A
   readback it has given is not given again until a transmission addressed
   to it has played since, however often the menu still offers it: a pilot
   does not read back twice into silence. A position that takes a readback
   without a word and keeps the item is a role bug, and the pilot logs a
   warning instead of looping on it (#1080: Ground's "hold position" at
   CYYZ, read back every four and a half seconds).
2. At the same moment it **acts** on the elements: it sets autopilot targets,
   starts a taxi, lines up, sets the squawk, or tunes the next frequency.
   Acting is a `traffic.Command` with `EffectiveAt`, never before the
   simulation lead ([Time](#time)).
3. After tuning a frequency it was told to contact: press the new position's
   `Expected` item (the check-in).
4. Otherwise, when the tuned position's menu has an `Expected` item it has not
   pressed since the menu last changed: press it after a dwell (3–12 s, seeded).
   A call the position has answered and still asks for is made twice more and
   then not again. The count is each position's own and starts again on another
   channel: RPA4768, answered "radar contact" by three Centers in turn, took its
   check-in with the next position for an echo and never called O'Hare Approach.
5. Never press a question, a radio check or an option that is not the role's
   first.

**`MenuItem.Expected`** (D4) is the one contract addition the pilot needs on
the calling side. It is a flag like `Readback`: the role marks the call a
pilot flying a normal flight would make now. The role owns its meaning and its
timing. Delivery marks "request IFR clearance" for a flight at a stand with
none. Ground marks "ready to taxi" once the clearance is read back. Center
marks "request descent" only within a few miles of the top of descent it would
plan itself. A role that marks nothing leaves the AI pilot silent, which is
right for a pilot with nothing to say. The property that makes this safe is
already checked by the explorer: **a flight pressing only `Readback` and
`Expected` finishes every leg**. That becomes an exploration of its own (one
path, so it is cheap and runs in the gate) for every explored flight.

**Its own airmanship**, not ATC's job and not optional:
- "Hold position" and "line up and wait" end a takeoff clearance it has not
  used. Short of the hold line it is back on its taxi and stops there; past
  the line it stops where it is, on the runway or not. Lined up, it waits as
  it did. On its takeoff roll it goes. It moves onto the runway or takes off
  again only when it is told to.
- It waits for its crossing though the hold line is behind it. An arrival off
  one of two close parallels can stop between them, past the line of the second:
  15 aircraft taxied over Miami's 08R so, uncleared (kmia/1, 27 December 2026). It
  stands where it is until it is cleared to cross, line up or take off. One on
  the runway, or too near to stop short of it, goes on until it is clear, though it
  is told to hold position (`motion/runway_ahead.go`). Only a runway Ground named to
  hold short of is waited for.
- A route said again on the way is held short of only where it is still ahead. After a
  crossing Ground says the whole route again and names the runways left. At
  Springfield, over 32, 20 and 32 again, the last 32 was taken for the one just
  crossed, and SKW5250 stood at 20 for an hour, cleared over it thirteen times
  (kord/24, 29 December 2026; `holdsAhead` in `motion/obey.go`).
- A crossing cancelled with "hold short of" the same runway is taken back,
  and the same crossing said twice lets it past one hold short, not two.
- It does not take off without a takeoff clearance. Without a landing
  clearance it goes around at 200 ft above the field and presses the
  go-around call if the menu offers it.
- It stops on a taxiway when another aircraft is within 80 m ahead on its
  path, and moves on when the way is clear. One past the place its own route
  turns off is not on its path (`noseM`). A real pilot is one of them
  wherever they are, and is waited for whichever way they face: the fleet
  reads where every real pilot on the ground is once a second. At
  Minneapolis on 10 December FFT2166, shown only the fleet's own aircraft,
  taxied into DAL506 waiting at the 30L hold line.
- It stops the same way short of an aircraft that stands in its lane facing some
  other way (`motion/standoff.go`). At the simulated Denver (28 Dec) one after
  another taxied through arrivals standing across Mike and Papa. Of two nose to
  nose, one goes on after ten minutes and the other lets it, if Ground has not
  found one of them another way by then. Not flown yet.
- A takeoff or line-up clearance said again on the way to the runway keeps the
  taxi route, its hold shorts and the traffic it waits for. A takeoff
  clearance said again during the roll changes nothing.
- Landing, it rolls past an exit another aircraft stands in to the next, where it
  can make that one, it is no more than 1,000 m on and nobody is near it
  (`motion/exit_taken.go`). Otherwise it turns off where it would have.
- It turns to a heading the way it was told, however far round, and the short way
  where no way was. More than 60 degrees past the heading counts as told: nearer
  than that it has turned through it, and turns back.
- A speed assigned is an airspeed, as a controller means it (FAA JO 7110.65 5-7-1),
  and so is the airspeed it reports. Until 29 December 2026 both were its groundspeed:
  "maintain 250 knots" at 17,000 feet was flown at 195 on the airspeed indicator.
- An approach clearance that turns it is flown on that heading, at the level it
  has, until it is time to turn onto the final. A heading that will not meet the
  final 5 to 40 miles out is let go, and it joins as with none.
- "Maintain 10,000 until established" is a level assigned like any other. On the
  final, below the glide path, it goes on down to the last level it was given,
  from the clearance or after it, and meets the path from there. On the path or
  above it, it flies the path, whatever level it is told. Until 29 December 2026 it
  stayed at the level it joined at, and UAL2853 at Denver was 1,000 feet above the
  one it had been told twice.
- One cleared for takeoff that has not moved for a minute is logged once, with
  what it waits for and the flight in its way (`takeoff_watch.go`). AAL1445
  stood at Miami that way on 27 December, with every departure behind it.
- It leaves a pile-up (`motion/pileup.go`). Two aircraft within 20 m of each
  other, centre to centre, are on top of each other: a taxi stops 50 m and more
  behind another, so only a fault puts them there. Keeping their distance then
  holds them there. The one behind waits for the one in front, which waits for a
  clearance the one behind is to get first; UAL2771 stood an hour that way.
  After a minute in one, an aircraft no longer waits for the others in it that
  stand still, and goes when its own clearance lets it. It still holds short,
  and still waits for every aircraft outside the pile-up, for one in it that
  moves, and for a real pilot wherever they are: a person can taxi clear, and
  must not be driven through. Two that could both leave go one at a time.
- It gives way where Ground tells it to (`motion/giveway.go`): it stops 50 m
  short of the junction while traffic is at it or coming to it. Two simulated
  aircraft that each stand giving way at one junction are waiting for each
  other, so one goes: the one with the lower flight ID, unless the other stands
  within 45 m of its way on. Where each stands in the other's way both stay.
  AAL2419 and AAL947 stood 88 minutes that way at O'Hare. A real pilot at the
  junction is always waited for.
- It flies the missed approach published for the approach it was cleared for.
- An approach clearance it cannot fly from where it is, it does not fly: too high for the
  miles left, or with the join behind it on a final it is already beside. It goes on as it
  was, and its pilot says "unable the approach" in place of the readback
  (`docs/approach.md` A158).
- A pilot with no progress for ten minutes (no new state, no press, no
  movement) is **stalled**. So is a flight in the air more than 50 NM from
  its destination and getting further from it: movement is not progress, and
  on 26 November an AI arrival cleared a visual approach from the wrong side
  of the field flew the runway course away for fifty minutes (#1054). An
  event is recorded with its signature in the explorer's form, and the flight
  despawns. A stall is a dead end the explorer missed, and it is filed and
  fixed like one.

An arrival does not turn off toward another runway where it can help it (#1717). The way off is drawn to
100 metres past the hold line, and at Northwest Arkansas (KXNA) that is the centreline of the next runway:
16L and 16R are 180 metres apart, with 22 metres between their hold lines. ENY3453 and SKW5434 were on 16R
that way before anybody had spoken to them (kord/23, 27 December 2026). Now an exit that leads to another
runway's hold line counts as a kilometre farther on, so the same taxiway on the other side is taken, or the
next one. Where there is no other, the way off ends 25 metres short of that line
(`Places.Exit`, `exit_beside_runway_test.go`). Not flown yet.

Off the runway it stops with its tail 5 metres past the hold line, where going on would end in the way on another
taxiway and there is room to stop before it: 26 metres from that taxiway's centreline to its nose and wingtips
(`navdata/exit_stop.go`). FAA AIM 4-3-21: "Once all parts of the aircraft have crossed the runway holding position
markings, the pilot must hold unless further instructions have been issued by ATC." Without the room it goes on as far as
before, for clear of the runway comes first. At the simulated Denver (28 Dec) arrivals stopped on Mike and Papa, and
others were taxied through them. Not flown yet.

## Uplink elements

The AI pilot has to know what it was told. Parsing our own English back out of
`Transmission.Text` would be seven roles of phraseology times four national
standards, and every wording change would silently break the pilots. The
explorer does this today with regular expressions (`exploration.Flag.Said`), and
it is the most brittle part of it.

So a transmission carries its content as data (D3), in the shape of CPDLC
uplink message elements (ICAO Doc 4444, Annex 5). That is a closed list in
which each element is one instruction with its values. A controller's sentence
is a sequence of them. The English stays what pilots hear, and the elements
are what a machine reads.

### What it looks like

Three transmissions the roles say today, with the elements they would carry:

```text
Ground:  "Air Canada four fifty one, runway one four, taxi via charlie alpha,
          hold short of runway one four."
         taxi       {Runway: "14", Route: [p1 … p9], Taxiways: ["C","A"], HoldShort: ["14"]}

Tower:   "Air Canada four fifty one, wind zero seven zero at eight,
          runway zero seven, cleared for takeoff."
         cleared_takeoff {Runway: "07"}
         (the wind is information: no element)

Center:  "Air Canada four fifty one, descend and maintain one one thousand,
          contact Toronto Center one three two decimal eight."
         descend    {Altitude: {Feet: 11000}}
         contact    {Station: "CZYZ_CTR", Frequency: 132800000}
```

So the AI pilot that heard the third one sets its selected altitude to 11,000,
starts down, reads it back, and tunes 132.8. None of that comes from reading
words. If Center later rewords that sentence, or says it under CAP 413 ("descend
flight level one one zero"), the elements do not change and the pilot keeps
working.

### The draft

```go
// contract/uplink.go
type Element struct {
    Kind      ElementKind    // closed enum, below
    Altitude  *Altitude      // {Feet int, FlightLevel bool}: "FL110" and "11,000 ft" are different instructions
    Heading   *int           // degrees magnetic, as spoken
    Turn      Turn           // left, right, or "" for the shorter way
    SpeedKts  *int
    Fix       string         // direct to, cross, hold at
    Runway    string         // the end, as spoken: "24R"
    Route     []Point        // a taxi path, resolved over the diagram by Ground
    Taxiways  []string       // the names said, for the readback and the dashboard
    Procedure string         // SID, STAR or approach name; its legs come from navdata
    HoldShort []string       // runways to stop before, in order along Route
    Squawk    string
    Frequency FrequencyHz
    Station   string         // the published position the frequency belongs to
    Condition *Condition     // "after the landing A320, line up and wait": nil for none
}
```

| Group | Kinds | Values |
|---|---|---|
| clearance | `cleared_as_filed` | limit, procedure, initial altitude, squawk, departure frequency |
| surface | `pushback` | stand, the way pushed, the direction the nose ends facing |
| surface | `taxi` | runway or stand, route, taxiways, hold shorts |
| | `hold_short`, `cross_runway`, `hold_position`, `line_up_and_wait`, `cleared_takeoff`, `vacate` | runway |
| air | `climb`, `descend`, `maintain`, `expect_altitude` | altitude |
| | `fly_heading`, `three_sixty` | heading, turn |
| | `speed`, `resume_speed` | speed |
| | `direct_to`, `resume_navigation` | fix |
| | `cleared_approach`, `cleared_visual`, `cancel_approach`, `cleared_land`, `go_around`, `hold` | procedure, runway, fix |
| transfer | `contact`, `monitor` | station, frequency |
| | `squawk` | code |
| no action | `identified`, `traffic_information`, `standby`, `say_again`, `unable` | none |

### What a pilot does with each

The AI pilot's contract with the table is one sentence per kind. For example:
`climb` sets the selected altitude and starts the climb, and `taxi` follows the
route and stops at the first hold short. `contact` tunes the frequency after
the readback, and a no-action kind changes nothing. A kind the pilot has no
sentence for is a test failure in T4, not a silent ignore. Adding a kind is
therefore a decision made in two places, the role that says it and the pilot
that flies it.

### Why it belongs in `contract`

It passes the test `atc/contract` holds itself to. It has no role's
vocabulary: an altitude, a runway and a frequency are already contract types,
and each element is a thing any position may instruct. It authorizes nothing,
because it only describes a transmission the role already decided. And the
role owns what happens after it.

### How it is kept true

It must not drift from the words, so it is produced by the same phraseology
call that produces `Text` (`contract.Words` gains `Elements`). A role test
checks that every element's values appear in the English text, so a level in
the elements that was never said fails. Real pilots never see elements. They do
not go on the wire to a socket, so the shipped client is untouched.

They are also the groundwork for CPDLC later, either in the cockpit or through
Hoppie's ACARS network. Each element is already a CPDLC uplink message
element, so a datalink clearance would be an encoding of the list, not a
second phraseology. That is **out of scope** for this design and is recorded
here only so the element shape keeps it possible.

### What to review in it

The table is the first draft of a contract all seven roles will write to and
every AI pilot will fly. These are the choices in it that are hard to change
later:

1. **Granularity.** One element per instruction, and a sentence is a list of
   them, never one element per sentence. "Descend and maintain 11,000, contact
   Toronto Center" is two elements, so the pilot can act on each.
2. **Instruction versus information.** Only what a pilot must *do* is an
   element. Wind, altimeter, ATIS and traffic positions are not, except as
   the bare `traffic_information` marker. Information the AI pilot needs
   arrives the way a real pilot's does: the altimeter through its own
   weather, and traffic through the picture.
3. **Altitude.** Is a flight level a distinct value (`FlightLevel bool`), as
   proposed? The alternative is feet with the transition altitude implied.
4. **Taxi as resolved points.** Ground already resolves the route over the
   diagram, so the element carries the points and the pilot never routes for
   itself. The cost is that the element is large, about 20 points.
5. **Procedures by name.** A SID, STAR or approach is named, and the pilot
   reads its legs from navdata, the same dataset the role cleared it from.
6. **Conditional clearances** ("behind the landing A320, line up and wait").
   They are proposed as a `Condition` on the element and are not used in T1,
   because no role says one yet.
7. **Expect versus instruct.** `expect_altitude` is its own kind, so a pilot
   never climbs on an expectation.

The explorer then drops its regular expressions. `Flag`s become a function of
elements heard, and the first milestone proves that by passing every existing
exploration unchanged.

## Where the flights come from

The console flies a **timetable**: real flights from days of adsb.lol ADS-B
history (ODbL 1.0), with callsign, operator, type, registration, origin,
destination, take-off time, filed route and the recorded track.
`internal/timetable` reads it. `cmd/timetable` (`make timetable`) makes it,
offline, with `internal/timetable/build`; the console never does. It needs an
X-Plane installation, whose navdata the routes are read from: a cycle installed
in `Custom Data` wins over X-Plane's own, file by file, and the tool says which
it used. The navdata cannot be redistributed, so CI cannot make a timetable.

A build streams each day's archive, some 3.5 GB, without keeping it, and
replaces the file a day at a time. A day takes the place of its weekday and
leaves the others. A running console flies the new file once it is restarted. A
flight's ID is its aircraft and take-off minute, so it is the same in every
build. Measured on 12 December 2026 (3 of 12 processors, archive already on
disk): 89 seconds, 330 MB of memory, 39,315 flights, 37,782 of them routed.

The research repository (`~/git/flight-data-research`) is where this was worked
out, in Python, and its exports are the same schema and still read.

```text
timetable.sqlite
  meta(schema, source_days, built_at, content_sha256)
  flights(id, callsign, operator, icao_type, registration, origin, destination,
          takeoff_at,                        -- the actual take-off, Unix seconds
          takeoff_s, duration_s, source_day, -- its UTC time of day and date
          cruise_ft, sid, route, star, runway_dep, runway_arr)
  tracks(flight_id, points_zjson)            -- thinned to one point per 20 s airborne
  profiles(icao_type, phase, alt_band_ft, gs_kts, vs_fpm)   -- per-type climb/descent, from tracks
```

- **Time** (D5): a flight exists today at the same UTC time of day it flew on
  its source day, and only when its source day is the one recorded on today's
  UTC weekday (`timetable.DayFor`). A file holding a week flies Tuesday's
  traffic on a Tuesday rather than seven days stacked on one clock, and a
  flight that left on Tuesday evening is still airborne after midnight on
  Wednesday. Of two recordings of a weekday the later is flown; a weekday
  with none is flown from the nearest recorded one before it, so a file of
  one day still flies every day. Where: a departure is one from a field near
  a pilot, due off in the next 5 to 50 minutes; an aircraft caught aloft is
  one whose recorded track puts it in a cell near a pilot at this moment. The
  console logs which day each weekday is flown from when it opens the file.
- **What comes from the data and what does not**. Who, what type, from where,
  to where and when come from the data. So do the filed route and how fast
  that type climbs. The runway, the SID, the levels and every vector come from
  our controllers. A flight that departed 07 on its source day departs the
  runway in use today, because Delivery and Ground say so.
- **Recorded procedures** (`internal/fleet/recorded_procedures.go`): the SID and
  STAR in a recorded route were flown off the runway the field used that day.
  The flight files the runways it was recorded on, and every controller asks
  for an aircraft's runway with the plan it filed
  (`contract.RunwayQuery.Filed`): where the flow uses the planned runway for
  what the aircraft is doing, that is its runway. So Toronto departing 05 and
  06L keeps a departure recorded off 06L on 06L, at Delivery, Ground and Tower
  alike. Only its SID moves it to another parallel: one that turns to that side, or one
  with no side where that parallel is used less. When the spawner files the flight it asks the same question. Where
  the answer is the recorded runway, the recorded SID or STAR is filed and
  flown. A SID published for the runway given instead is filed with that one.
  Otherwise the procedure and its runway are taken out of the plan, as if none had
  been filed, and Delivery chooses a SID off the runway in use and Center an
  arrival serving the landing runway, as they do for any flight that filed
  none. A field with no runway in use keeps the recording, because then
  nobody would choose one. A flight caught aloft has already flown its
  departure, so only its arrival is checked. The approach is not recorded,
  and Approach gives the one for the runway it lands the aircraft on.
- **An arrival is joined where the aircraft is** (`motion.FlyArrival`). A flight
  caught aloft is often cleared via an arrival it is on already. It flies the
  legs still ahead, and past the last fix the heading the arrival ends on. One
  that has not come to the arrival flies all of it.
- **An arrival is joined where the filed route joins it** (`motion.JoinArrival`). A
  route that ends "AVATR HLYWD1" comes onto the HLYWD1 at its third fix. The clearance
  names the arrival alone, and the aircraft used to turn for the first fix, which was
  never on its route. Of the arrivals in the recorded day at Los Angeles, 121 file it
  so. An aircraft sent direct to a fix on the arrival joins it at that fix. One
  cleared via another arrival than it filed flies all of that one.
- **A fix too near to turn to is flown on from first** (`insideTurn`,
  `internal/aipilot/motion/legs.go`). An aircraft turning at its steepest flies a
  circle, eleven miles across at 420 knots, and would go round a fix inside it for
  ever. It flies straight on until there is room, and then turns back over the fix.
  No fix is left out. At a simulated Los Angeles (klax/10, 1 January 2027) three
  arrivals flew round HLYWD at FL290 to FL320, for 40 minutes, 65 minutes and until
  the end. The price is one turn back, about 260 degrees and four to five minutes
  there.
- The timetable is hashed like a navdata source and loaded under `-timetable`.
  A missing timetable means no traffic, with a warning, and nothing else
  changes.
- Coverage today is the BFS from CYOW, depth 3, of one day, and the next
  research round is a global export of the day. A field with no flights in
  the timetable gets no traffic. That is honest, and the fix is a
  bigger export, not invented flights.

## The bubble

"Within 30 NM of a real pilot" (D6) is a set the traffic component computes
every 5 s from the connected participants: the union of 30 NM discs around
them, with no ceiling.

A pilot who disconnects is still counted for a minute, where they last were
and on the channel they were listening to (`reconnectGrace`, #1399). A rollout
closes every socket, and at KLAX one pilot's six seconds away let all 27
aircraft around them go. The traffic around a pilot who really left flies on
for that minute.

A cockpit that is connected and has sent no report for three minutes is not
counted (`silentGrace`). A simulator paused, or a client stalled, keeps its socket
and reports nothing. On 30 December 2026 a cockpit ten miles from Los Angeles had
been silent for ten minutes and held 59 aircraft; a pilot connected at Miami,
reporting every second, had none. The traffic comes back when the reports do, and
a taxiing aircraft still stops behind a silent cockpit on the ground.

**Each pilot has an allowance** (`allowance.go`). The fleet was one budget of 50,
given to whichever flights were nearest any pilot, so the pilot at the busier
field held it. Now up to 50 (`fleetCap`) are flown around each pilot. Pilots
within 60 NM of each other (`sharedNM`, two bubbles that touch) share one
allowance, because the same runways and channels work the traffic of both, and
so do a pilot and the field they are descending to. Every aircraft flying counts
against the pilot it is nearest, however far. All that one console flies stay
under a ceiling, 300 unless `-fleet-ceiling` says otherwise; past it each group gets
an equal part, so none is left with nothing for coming last. The 60 that rest are
still one number for each console.

The ceiling is what one process flies. Consoles that share the fleet fly that many
each; where they do not, one console holds the fleet lease and flies every aircraft,
whatever number run, and the others share only the controllers' work. It was 150
until the
fleet was measured past 60 flying, on 30 and 31 December: one run each, on one
machine of 12 cores with a stub model. Redis fills first, not the console flying
the fleet. With 287 flying at six fields on two consoles, Redis used half of its
one thread; with 469 at ten fields on four, four fifths, and the console flying
them one core where each other console used four fifths of one. No lease was
lost in either. 300 leaves Redis about half. A deployment whose Redis is slower
than that machine's sets `-fleet-ceiling` lower.

- **The hearing ring** (#1277): beyond 30 NM, an airborne flight is flown
  while it would be tuned to the channel a real pilot is listening on and is
  within 80 NM of them (`hearNM` in `internal/fleet`, despawned past 85). It is not drawn:
  it is heard, and a cockpit that declared `traffic_far_v1` is sent it for its
  TCAS ([Drawing](#drawing)). Its channel is the
  one it would be caught on (`captureStation`), worked out at most once a
  minute before boarding; one that boarding's refit puts on another channel
  is not flown. At most 12 flights are flown on one channel
  (`traffic.ChannelCap`), nearest the pilot first, because a centre here
  works its whole facility on one channel. One held out by a full channel is
  logged once (`traffic flight left out`, `channel_full`). One handed off the
  channel, or past 85 NM on it, goes: it goes quiet, and a pilot hears nothing of that.
  `TestMeasureHearingRing` is the measurement, over 26 cruises in the US,
  Europe and Canada, per hour:

  | Rule | Heard | Check-ins | On the channel | Nobody on it | Flown |
  |---|---|---|---|---|---|
  | 30 NM | 25 | 67% | 1.8 | 31% | 2.2 |
  | 80 NM disc | 100 | 57% | 10.2 | 6% | 14.0 |
  | 30 NM + on the channel to 80 NM | 111 | 56% | 10.1 | 6% | 10.5 |

  Ten aircraft on the channel is a real en-route sector's population. A
  flight already inside the ring when it is first flown, because the pilot
  loaded in or changed channel, checks in like any other; the channel cap
  bounds the burst. Where the timetable has no flights, Canada's west and
  the Gulf of Alaska, no ring fills the frequency.
- **A flight let go in the air can come back** (`internal/fleet/left_aloft.go`).
  In the simulated O'Hare flight of 26 December (kord/22), 13 arrivals were
  caught 178 to 360 NM out by the hearing ring, let go 71 to 320 NM out as a
  channel changed or the pilot fell behind, and never seen again, because each
  had been flown that day. Now such a flight is flown again, under the same
  flight ID, where the timetable has it, when that place is inside 30 NM of a
  pilot or of their destination. Three things keep it from jumping or going in
  and out: it stays away five minutes (`awayFor`); the place has to be nearer
  its destination than where it was let go, and no further than 600 knots would
  have taken it; and the hearing ring, which let it go, never brings it back.
  Its claim for the day is replaced by one that lapses after the same five
  minutes, so a console that takes the fleet over meanwhile leaves it away too.
  That console does not know where it was let go, so only the wait holds there.
  It counts toward the fleet's limit, the channel's and the spacing of arrivals
  like any other.
- **An arrival inside 15 NM is not put in the air** (`tooLateNM`). It is on its
  final and has never called Approach, so it is cleared for nothing. At a simulated
  O'Hare four put there five miles out flew over the field at 2,000 feet, across the
  other finals, and landed 20 to 31 minutes later.
- **Nobody is put in the air beside somebody else** (`internal/fleet/entry_clear.go`).
  With another aircraft in the air within 5 NM and 1,500 feet of it, a flight is left
  out and asked about again after fifteen seconds. Real pilots count, and so does what
  another console flies. It holds in the bubble and in the hearing ring. An aircraft an
  operator boards goes where the operator says. The gap below is only to arrivals for
  one runway, so it let UAL1424 in 2.2 NM beside UAL631, on the final of the other
  parallel, at a simulated Denver (kden/13, 31 December). They came within 1.03 NM at
  one level. Of 251 flights put in the air there in two runs, 6 had somebody that near.
  Where the traffic near it cannot be read, a flight waits as well.
- **Arrivals are metered** (Approach A86). Into Washington on 13 December five
  arrivals for National were caught aloft inside one second, on every side of
  the field, and Approach's channel never recovered. A flight within 200 NM of
  its destination is put in the air only where it has two minutes more or
  fewer to go than every other arrival to that runway, real pilots included
  (`roomToLand`, `internal/fleet/metering.go`). Until #1518 it was five miles,
  within 60 NM: at 300 knots that is one minute, so a runway was sent twice what
  it can land. The runway is the one the field gives the flight, because the
  recorded one is often not in use. One that comes from neither side of the
  parallels, and has no gap on the runway it is given, takes another it could as
  well have been given (`contract.RunwayInUse.Others`) where that has one, and
  files it. One with no gap is asked about again every fifteen seconds. The cap of 12 on a channel counts inside the
  30 NM disc as well.
- **The destination** is a second centre from the pilot's top of descent
  (#1187): once a pilot in the air is within three miles for every thousand
  feet to lose of the field their plan files to, and ten more to slow down,
  the 30 NM disc around that field joins the bubble, until they are on the
  ground. Its stands fill and its sky has traffic in it by the time the pilot
  joins it, rather than starting thirty miles out. Once reached it is kept,
  so a pilot held level below the profile does not take the field's traffic
  away again. A pilot with no filed destination has no second centre.
- **Airborne flights** are positioned by their recorded track at today's time.
  A flight whose track enters the bubble is **captured**. It spawns there at
  the track's position, altitude, speed and heading. Its remaining plan is the
  rest of its route, and it calls the position its own pilot would be on at
  that point of that flight (`captureStation`, #1181) as a pilot handed off
  from outside would: tune, then the `Expected` check-in. Which end of the
  flight it is working toward is its vertical speed, and level, the end it is
  nearer along the route it filed. Climbing out of its origin's terminal area
  it is on that field's Departure; coming down into its destination's, that
  field's Approach, or inside the destination's tower zone, the tower;
  anywhere else, a third field's terminal area included, the centre or
  oceanic position over it. Another tower's zone is not caught (#1184), and
  only where no centre's sky is published is the smallest volume taken. Over
  a day of the routed timetable this moved 47 of 1,102 airborne captures from
  an approach to their origin's Departure and 25 overflights to the centre,
  and cold calls that reached a different role from the one tuned fell from
  98 to 76; the rest are routing's (`TestMeasureAloftCaptures`). It squawks a discrete code from the pool
  Delivery clears from (`contract.BeaconCodes`, under its flight ID), since
  it was cleared somewhere before it reached us and nobody here will clear
  it; the cockpit gives the code back when the session ends. For the same
  reason it carries the clearance it was given then: the level its crew had
  set on the autopilot when it was recorded (the selected altitude ADS-B
  downlinks, which the timetable keeps on every track point) or its filed
  cruise where none was heard, and it flies toward that level rather than
  holding the one it was caught at. One coming down with none heard is cleared
  to the thousand feet below it, and its strip names no cruise to climb it to.
  One climbing, or level above 10,000 feet, keeps its own speed from there
  rather than the one it was recorded at. One coming down keeps the airspeed it was
  recorded at, which over the ground is less further down. That clearance goes on the board as its
  strip (`contract.Strips`, cleared from its origin, the filed cruise above the
  level), because Departure and Center climb a check-in to the strip's level
  and say only "radar contact" to an aircraft without one; the cockpit takes
  it down when the session ends: out of Toronto RPA3500 was caught at 2,500
  feet filed for FL240, heard "radar contact" from Arrival and then Center,
  and was never climbed. Its filed route is flown fix by fix, its SID and STAR included,
  each from the runway it used, and a procedure revised since the timetable
  was recorded is the one revision the simulator publishes. Its first call
  is the cold check-in every airborne seat already takes from an aircraft
  nobody handed over, which `make explore` covers for Departure, Center,
  Approach and Oceanic (`…CalledColdOn…HasNoDeadEnds`). Outside the bubble a flight is only a row and
  a track: nothing is simulated, nothing is published.
- **Departures from a field inside the bubble** spawn at a stand
  (`contract.Stands`, the authority Ground already uses) 50 minutes before
  their takeoff time, and stand there until their own call for the
  clearance, 25 minutes before it. A pilot who loads in at a field finds
  every departure of the next 5 to 50 minutes already parked. They call
  Delivery, as every departure does.
- **Overdue departures call one at a time** (`internal/fleet/first_calls.go`).
  When a field's stands fill at once, because a pilot loads in or a destination
  joins the bubble, every departure of the next 25 minutes is past its call time.
  They all used to call at once: 18 in the first minute at a simulated Denver
  (kden/5, 28 December 2026), and Ground's channel was then 87 to 92% busy for
  ten minutes. In the next two flights calls to Ground waited up to 97 and 145 seconds
  to be said in the first quarter of an hour. Now they call three minutes apart at
  each field, the earliest take-off first (`overdueGap`). A departure took 46 seconds
  of Ground's airtime in kden/5, its push, its taxi and the readbacks of both (the
  mean of 91), and a ground channel worked well up to 54% busy (`traffic-flow.md`,
  4). The overdue ones get half of that, 46 seconds in every 170. Delivery needs
  35 seconds for a clearance read out by voice, a fifth of its channel.
  - A departure that is not overdue keeps its own time and is not counted. Kept clear
    of those too, the last overdue one at Denver would call after an hour and three
    quarters.
  - So this bounds only what a field filling at once adds. The timetable's own
    departures at Denver from 16Z to 19Z would by themselves fill one ground channel,
    and at a field without datalink one Delivery channel.
  - The price is that they leave late: 21 overdue at Denver at 16Z take an hour to
    call, the last an hour behind its schedule, 41 minutes on average.
  - Each aircraft's call is saved with it, so a console that takes the fleet over
    keeps every call where it was. A call whose time passed while nobody flew the
    aircraft is given a new one in the same way (`callsResumed`).

  First calls at Denver after a pilot loads in, by the timetable alone
  (`TestMeasureFirstCalls`):

  | Loaded in at | Minute 1, before | now | Minutes 1 to 10, before | now | Last overdue call |
  |---|---|---|---|---|---|
  | 15:00Z | 12 | 3 | 20 | 14 | minute 36 |
  | 16:00Z | 18 | 3 | 19 | 7 | minute 60 |
  | 17:00Z | 18 | 3 | 28 | 16 | minute 57 |
  | 18:00Z | 15 | 2 | 27 | 17 | minute 54 |
- **Arrivals into a field inside the bubble** are captured on their way in,
  land and taxi to a stand. Their flight ends 2 minutes after parking at it, and the
  aircraft stays ([Between two flights](#between-two-flights)). One that
  stands anywhere else, waiting for its taxi or for traffic, goes after 30.
- **Despawn** happens when a flight is more than 35 NM from every real pilot
  (the 5 NM is hysteresis), or is stalled. A flight leaving the
  bubble mid-conversation has its session ended, as a pilot pressing "new
  flight" would. The controllers forget it.
- **A cap**: at most 50 AI flights per console, nearest-to-a-pilot first. Aircraft
  resting between two flights are not counted; they have a limit of their own.
  It counts the console's own fleet, so more consoles against one Redis fly
  more, each claiming its own flights; a traffic frame carries the nearest
  120 aircraft, other pilots included. When the cap binds, the
  flights left out are the ones that never spawned, never ones already
  talking.

Busy fields stay busy. A real CYYZ hour has around fifty movements, and most
of them are inside 30 NM of a pilot at the field.

### Sharing the fleet

The consoles divide the flying between them, unless `-fleet-by-group=false`
(`internal/fleet/groups.go`, `sharing.go`, `holder_shared.go`). A group is what the
allowance already goes by: pilots within 60 NM of each other, each with the field
they are descending to. One console flies everything around one group.

It is by group because what ties aircraft together inside one process is all at one
field or around one group: the distance between taxis, arrivals spaced to a runway,
stands taken, and the allowance. Letting any console fly any aircraft would move all
of that to Redis and read it at every step, and Redis is what fills first.

- **Every console works the groups out for itself**, every 5 s, from the same pilots
  and from what each console says it holds (`redis.FleetConsoleStore`). A group is
  named for the first of its pilots by flight ID. It keeps its name while any of them is
  left, or one pilot going home would move fifty aircraft, and groups that join go by
  the name of the one with the most pilots, or one pilot flying in would. Two pilots
  join at 60 NM and part at 70.
- **The leases decide.** Each group has one, `simulator:fleet:<name>`. Two consoles
  that disagree about the groups for a moment delay a claim; they do not fly one
  group twice.
- **A console that has said nothing for 5 s is given no group.** Just killed, it looks the
  emptiest as its leases run out: both consoles left gave one up to it in that run.
- **A group nobody holds goes to the console least full**, counting its aircraft, and
  ten more for each group, against how many fifties its ceiling holds. When all are full
  the least full still takes it, and its groups share its ceiling.
- **A console gives one up where that clearly evens two out**, at most every 30 s, so a
  console that joins gets its share: of the groups worth moving, the one that leaves the
  fuller console least full. One is worth moving where the other console would have
  less with it than this one has now, by half the group or more, and only to a console
  that has answered for 30 s: one still starting is slow to fly the aircraft on. Until 1 January 2027
  this went by the number of groups: a console started again was given three pilots
  passing through, with 5 aircraft, and the other kept both fields, with 116.
- **An aircraft is in the group whose pilot it is nearest**, and changes once another's
  is 5 NM nearer. On the ground it goes by its field, and a field stays with the group
  that has aircraft there: two consoles flying the taxis of one field would drive them
  through each other. One whose group another console holds is let go and flown on
  there, as in a rollout. One whose group nobody holds is flown on where it is.
- **What is left between groups is read from the saves** (`others.go`): arrivals to
  one field, aircraft on a channel heard nearby, callsigns, airframes and addresses.
- **Nothing new is flown in a group while another console still flies aircraft there.**
  The rest of what the console holds is not held up.
- **A console that says nothing for 15 s takes no more groups and keeps the ones it has
  the leases of**, under the same names. Its leases are renewed apart from its tick, and
  a group given a second name would be flown twice.
- **Each aircraft has an epoch of its own.** A group's lease counts its own, and an
  aircraft that moves to a group with a lower one could not be saved there. So each
  console that flies one on counts one further than the save it read.
- **It can be turned on and off while consoles run.** While any console holds
  `simulator:fleet` it flies the whole fleet, and those that share let go and wait. So
  a rollout that changes the setting is flown by the last console that does not share
  until it goes.
- **An operator's request** waits in one line for the console that flies the field, or
  the aircraft.

In the load run of 1 January 2027, 369 aircraft were flown at eight fields by three
consoles of one machine with a stub model, once shared and once not, and one console
was killed at minute 8:

| | Shared | One console flies all |
|---|---|---|
| Busiest console, all three up | 96% of a core | 117% |
| All three together | 251% | 229% |
| Redis | 39% of its thread | 37% |
| Callsigns flown twice | none | none |

The console killed had three groups and 81 aircraft. The other two flew all 81 on, 17 s
after their last report (the median; 18 s at most), which is a lease's lifetime and
what a killed fleet holder costs as well. The console killed in the other run flew no
aircraft, so the two are not compared on that.

It does nothing for Redis, and it needs the consoles' clocks to agree within a few
seconds. A console with no timetable does not share.

### Between two flights

An aircraft that lands does not disappear (`internal/fleet/resting.go`). It stays at
its stand while a pilot is near, and flies out as the next flight the timetable has for
the same aircraft: same stand, type and address, a new callsign, flight ID and plan.

- **Which flight is next** is never guessed (`timetable.NextFlight`). It is the first
  flight after the recorded landing, today or tomorrow, by the same address, or by the
  same registration where no address was read. It counts only if it leaves the field the
  aircraft landed at. Of 584 landings in the Denver recording 361 next leave Denver the
  same day and 8 leave another field, which means a flight between was not recorded.
  An aircraft with no next flight from here stays parked.
- **At the stand it rests.** Its flight ends 2 minutes after it parked, exactly as
  before, so every controller lets that flight go. The aircraft is then flown as
  `ai:stand:<flight>`, unattended (`aipilot.Aircraft.Unattended`): no radio, pilot or
  plan. Ground sees it on surveillance and keeps others off its stand. It is put on the
  stand's published place and heading, because the push-back is worked out from there;
  one that taxied in crooked is seen to straighten once.
- **50 minutes before take-off the next flight is boarded** in its place and calls when
  the timetable has it call. The new flight is aboard before the resting aircraft
  leaves, so a failure in between never loses the aircraft; the next tick, on this
  console or another, lets the older one go.
- **An aircraft is flown once.** No departure is put at a stand, and no flight in the
  air, while its aircraft is in the fleet as another flight.
- **A late arrival leaves late.** It does not go off blocks less than 44 minutes after it
  parked (`turnround`): the full servicing turn round of an A320 in Airbus's "Aircraft
  Characteristics - Airport and Maintenance Planning", figure 5-2-0-991-006-A01, July
  2026. Its call is then spaced like any overdue one. The same figure is used for every
  type, though a wide-body needs longer.
- **A stand that is needed is given up** (`internal/fleet/stand_needed.go`). Aircraft
  with no next flight go first, the longest parked first; then those with one, the last
  to leave first, and that flight is an ordinary departure again. It happens
  - for an arrival within 30 NM, or landed and not parked, when no gate it fits is free.
    Free means what it means to Ground: nobody within 40 metres. Real pilots past their
    top of descent count too;
  - for a departure with no stand. If it has one that is not an airline gate, only an
    aircraft with no next flight goes;
  - for a real pilot who loads in on that stand.
- **At most 60 rest** (`restingCap`), beside the 50 that fly. A traffic frame carries the
  nearest 120 aircraft, which leaves ten for other pilots.
- **They cost little.** A resting aircraft reports every 6 seconds rather than 2 and is
  saved every 30 seconds rather than 2, and no pilot is run for it. The reports cannot
  be rarer: surveillance and the cockpits take an aircraft for gone after 15 seconds.
  Measured for a minute with the console's own settings (`TestMeasureRestingAircraft`,
  28 December 2026):

  | 60 aircraft parked | Console | Redis | Redis commands | Position reports |
  |---|---|---|---|---|
  | none | 0.0% of a core | 0.6% | 2 a second | 0 a second |
  | resting | 1.0% | 1.1% | 343 | 9 |
  | with a pilot aboard, as a departure has | 2.0% | 1.4% | 603 | 29 |

  That is the fleet alone. Everything that reads position reports reads these too: 9 a
  second beside the 25 of fifty aircraft flying.
- **Gates are left.** Denver publishes 143 airline gates. With 60 aircraft at gates chosen
  at random, 66 have nobody within 40 metres.

What it does not do: an aircraft that landed before the pilot came is not there until 50
minutes before its next flight; and one whose next recorded flight leaves from another
field holds back the later flights of the same aircraft here until it goes.

## Time

The AI simulation steps at 4 Hz, and its clock runs **2 s ahead** of the wall
clock (D7). At wall time *t* the newest sample of every AI aircraft is for
*t + 2 s*. This depends on one fact, which the user stated and the protocol
makes structural: **nobody reacts in zero time**. An AI pilot's action is a
`Command` with `EffectiveAt ≥ t + lead`. An instruction issued at *t* can
therefore change the aircraft no earlier than the first sample not yet
computed. The two seconds already published are final, and no sample is ever
retracted or corrected.

- What ATC sees is the present. AI telemetry on `plugin-telemetry` is the
  trajectory interpolated at the wall clock, never a future sample. Freshness
  fences and staleness keep meaning what they mean.
- What a cockpit draws is the future, up to 2 s of it. That is the "lazy
  loading" buffer: a late or lost frame is absorbed, because the next 2 s are
  already in the cockpit.
- A real pilot reacting to the same transmission is no faster. A 1–2 s
  delay from instruction to motion is what they would see from a real crew.

The trajectory of every AI aircraft is kept in Redis as its last 3 s and next
2 s of samples (`traffic:trajectory:<id>`, fenced on sample time). The
simulator holds a lease, so one instance steps the fleet, and any other takes
it over where it was left ([The AI flight](#the-ai-flight)). It is
sharded by region when a metric says one instance cannot keep up, and not
before.

**Flying** is `internal/aipilot/motion`'s motion model, grown from today's kinematic
`Step`:
- per-type performance from the timetable's `profiles`, falling back to
  today's `PerformanceFor` table;
- CIFP legs for the procedures it is cleared for: `IF TF CF DF FA FC FM CA VA
  VM VI CI RF AF HM HF HA`. Other legs are flown as `TF` to their fix. Navdata
  already decodes these. A heading to an intercept (`VI`, `CI`) ends in time to
  turn onto the course of the leg after it, or at once where it will not meet
  that course. A leg to a distance or a radial of a navaid (`VD CD VR CR`) ends
  there, or at once where the navaid is not known or the leg does not lead to it.
  A leg out from a fix to a distance (`FC FD`) is flown along its course from the
  fix, and as `TF` where the distance or the course is not known;
- an ILS or RNAV final from the approach's legs, with a 3° path to the
  threshold, flare, rollout and the first exit it can make;
- taxi along the `Route` points of a `taxi` element at 15 kt, 8 kt in turns,
  stopping at each hold short;
- the autopilot targets the pilot sets: level, heading or track, speed, direct
  to.

Every rate the model changes, it changes continuously (#1126). A cockpit's
smoother interpolates between the samples it is sent, so a step in a sample
is a jerk on the screen that no smoothing there can remove. The vertical
speed changes at most 250 fpm a second, about an eighth of a g. A climb
builds over eight seconds after lift-off. A level is captured over its last
130 feet rather than set within 50 of it. The final is flown down to the
pavement and captured the same way, arriving at 150 fpm: that is the flare,
about 20 feet up at 140 knots. Before, the last 50 feet of every landing
went in one step at 740 fpm. A turn rolls in and out at the rate a 5°/s
roll gives: five seconds into a 25° bank at 250 knots. It is limited to
what 25° of bank gives: standard rate on an approach, about 2°/s at 250
knots. On the ground the nosewheel still steers at once.
`TestAFlightIsFlownWithoutSteps` holds a whole flight, sampled at the fleet's
step, to no more than 200 fpm or 0.6°/s of change in one sample.

The flight also says how it looks (`motion/attitude.go`, #1127), because
only it knows its phase. Each of these moves at its own rate and is drawn
as the motion state carries it:
- Bank is the one its turn rate needs, tan φ = Vω/g.
- Pitch is the flight-path angle plus an angle of attack that grows with
  the flaps: about 3° nose up on the glide path, more in the flare, and a
  rotation of about three seconds.
- The gear comes up climbing through 400 feet and goes down on the final
  below 2,500, travelling over eight seconds.
- With no speed assigned a jet flies 280 knots indicated above 10,000 feet, up to
  its cruise (`ownSpeedKts`), and slows for the 250-knot limit before it goes down
  through it. The model has no wind, so that is 331 over the ground at 11,000 feet and
  418 at 25,000: the medians of 4,818 flights recorded on 9 December 2026 are within
  25 knots of it, climbing and descending. Until 29 December 2026 it flew its cruise
  speed, or the groundspeed it was taken over at, all the way down to 10,000 feet.
  Aircraft crossed 25 miles from Denver at a median of 353 knots, and in the recorded
  day at 256. SWA4578 came at 442, went through the final to 35L
  and onto 35R's (kden/7).
- The flaps go by speed: take-off setting taxiing out, clean 70 knots above
  the approach speed, full at it, up taxiing in.
- Thrust is take-off thrust to 1,500 feet, then climb, cruise, descent and
  approach; it comes back in the flare.
- The spoilers come out on the rollout.

`TestAFlightLooksLikeItFlies` holds a whole flight to those rates.

## Drawing

The traffic publisher sends each `traffic_v1` cockpit the aircraft within
30 NM of it (down from 80), at most 120, nearest first, never itself.

A cockpit that also declares `traffic_far_v1` is sent them out to 85 NM
(`FarRangeNM`), which is where a flight in the hearing ring is let go, so it
holds every aircraft flown around it. That cockpit draws only the ones near it
(20 NM in zoal-atc) and keeps the rest on its TCAS and in its traffic list, so
an aircraft heard on the channel is one the pilot can find. The range is by
capability because a cockpit without it draws whatever it is sent, and three
times the radius drawn would be its frame rate. Whatever the range, two kinds,
two rules:

- **AI aircraft** (D7): their newest trajectory sample, at `t_ms = now + 2 s`,
  as often as what the aircraft is doing needs (#1128, #1141): once a second
  moving, twice a second pushed back, every five seconds standing still. A frame goes out to each pilot twice a second and carries only the
  samples that pilot has not had. Each target carries a new additive field,
  `render_delay_ms: 0`, which tells the cockpit to draw the target at its own
  "now" by interpolating between samples it already holds. It never
  extrapolates.
- **Real pilots** (D8): relayed the moment their telemetry arrives, at most
  once each 0.45 s (#1128), as a
  partial frame holding that one target with its own report time, and
  `render_delay_ms: 1500`. The protocol already allows partial frames ("a
  target merely absent from Targets is not removed"). The console does no
  smoothing. The cockpit draws them in the recent past with its Hermite
  smoother, as it does today.
  The report's time is when it was true, not when the gateway read it
  (#1129). The gateway maps the simulator's own clock (`now_secs`) onto the
  console's, per connection, from every frame the socket delivers
  (`gateway/simclock.go`): the smallest arrival-minus-sample offset over
  10 s, slewed at 10 ms a second, and started again on a pause, a reload or
  ten seconds of silence. Read times jitter by ±60 ms on the ground and
  arrive in bursts, which a cockpit drew as jumps. On the recorded flights,
  successive stamps now agree with the simulator to within ±2 ms at 5 Hz and
  ±10 ms at 1 Hz, where read times were ±40 to 375 ms off. `SampledAt`
  carries it; freshness, fences and surveillance stay on `ObservedAt`.

A cockpit that predates `render_delay_ms` ignores it and draws everything
1.5 s late. AI traffic is still smooth, just late, so no new capability is
needed and the wire change is additive. The frame budget is 60 targets of
about 450 bytes, 27 KB, against the client's 1 MiB read.

### Where an aircraft is, and where it stops

The position a cockpit is sent is the one a simulator reports for its own
aircraft: the centre of gravity, just ahead of the main gear. A model is drawn
with its origin there. A stand's point is where the nose wheel stands, and a
hold line is one the nose stops at, so the two are a wheelbase apart on a long
aircraft: 28 metres on a 777-300ER.

The AI pilot first brought its position to both. Every aircraft then stood that
far forward of where it belonged, into the terminal at a gate and over the line
at a runway, which a pilot in the next stand saw at once (reported from the
plugin, 30 December 2026).

What it measures against a place to stop at is now its nose gear
(`motion/nose.go`). That is nine tenths of the wheelbase ahead of the position,
the nose gear carrying about a tenth of the weight, and the wheelbase is the
FAA's published one (`internal/aircraft`), so a type the FAA does not list
stops as before. An aircraft put on a stand is put back from its point by the
same distance, and its push starts from there. Nothing about a turn changed:
the position already moves as the main gear does, with the nose swinging round
it.

Ground measures the other way. It already allows a parked aircraft 40 metres
from its stand (`atStandMeters`), because a pilot's own aircraft reports itself
as far back. `onStandMeters`, 15, was measured on AI aircraft that stood on the
point, so it is now taken from the nose gear too: at the aircraft's heading
where Ground has one, and as that much more reach for a stopped track, which
has none.

### One ledger for every console (#1334)

Every console reads the telemetry stream in one consumer group, so a
pilot's reports land on each console in turn. What a cockpit has been sent
— when its last frame went, which sample of each AI aircraft and which
pilots it holds, the frame sequence, and when each pilot was last relayed —
is therefore kept in Redis (`redis.TrafficLedgerStore`), claimed atomically per
frame, never in a console's memory. Kept per console, two consoles sent a
cockpit at Toronto 42,470 repeats among 89,580 AI targets in 48 minutes,
and a frame twice each interval: adding a console added load to every
cockpit. Shared, any number of consoles send what one would.

### Keeping up

The publisher and the panel's projector each read every aircraft's telemetry.
Both once handled one report at a time, and neither caught up again once it was
behind: in the load tests of 31 December 2026 the publisher stood 20,000 reports
behind, which is all the stream keeps, with 113 pilots at Denver, and both did
with 469 AI aircraft and 80 pilots at ten fields. A cockpit that far behind is
sent where everybody was.

- **Flights side by side, newest report only.** Both read the stream as
  surveillance does (`event.Subscription.FollowByFlight`). What waited for a
  flight becomes one relay, one frame, one set of tiles.
- **One read of the picture serves a quarter of a second**
  (`PublisherConfig.PictureFor`). The picture is every aircraft, and a pilot on
  the ground then reported five times a second, so a read for each report grew
  with the pilots times the aircraft. AI samples are two seconds ahead of the clock,
  so a cockpit is not shown one late for it.
- **A relay is two trips to Redis,** however many cockpits it goes to: one to
  record it for all of them and one to send it (`Streams.PublishEach`). What each
  client asked for is remembered for five seconds. It was several trips for each
  cockpit, and a trip costs Redis more than the command it carries
  (`docs/development/foundations.md`).
- **No tiles for AI aircraft.** Nobody looks at their panel. In that
  second run they were 469 of the 549 aircraft it drew for.

Both say in the log when what they handle has waited more than five seconds.

### How often: measured (#1128)

`make measure-traffic` feeds two kinds of truth to the plugin's own
`TrackSmoother` at several rates. It renders them at 60 Hz the way the
cockpit's registry does, and reports per phase how far the drawing is from
the reference and how hard it accelerates from frame to frame.

The truths:
- **AI:** the motion model at a 0.05 s step: a pushback and taxi, a
  departure, 90° and 180° turns with climbs and descents at 250 knots, and an
  arrival to the rollout. This is about 25 minutes of flight.
- **Real pilots:** every real pilot's recorded flight, about 5.9 hours from
  two installations, split where the pilot repositioned.

An airliner's real accelerations are a few m/s²; the reference's largest are
the jolts of touchdown and rotation, 30–60 m/s² over one frame. Measured
27 November 2026. Worst case over every truth:

**AI aircraft**, drawn at delay 0, each sample 2 s ahead of the clock:

| sent every | phase | position p95 / max | heading max | roll max | drawn accel p99 |
|---|---|---|---|---|---|
| 0.5 s (today) | ground | 0.0 / 0.1 m | 2.1° | 0.1° | 16 m/s² |
| 1 s | ground | 0.1 / 0.2 m | 3.7° | 0.2° | 8 m/s² |
| 2 s | ground | 0.2 / 0.5 m | 8.2° | 0.2° | 4 m/s² |
| 0.5 s (today) | below 1,500 ft | 0.0 / 0.0 m | 0.8° | 0.7° | 6 m/s² |
| 1 s | below 1,500 ft | 0.0 / 0.1 m | 0.4° | 1.3° | 5 m/s² |
| 0.5 s (today) | above | 0.0 / 0.0 m | 0.0° | 0.0° | 2 m/s² |
| 1 s | above | 0.0 / 0.0 m | 0.0° | 0.0° | 1 m/s² |
| 2 s | above | 0.0 / 0.1 m | 0.0° | 0.0° | 0.4 m/s² |

Position holds at every rate, because the smoother's curve follows the
velocities each sample carries. What a slower rate costs is heading in a
taxi corner: the smoother blends the heading in a straight line between
samples, so a nosewheel turning at 15°/s lags by up to the angle turned in
one interval. In the air, 1 Hz and even 2 s cost nothing measurable.

**Real pilots**, drawn at the 1.5 s participant delay. The reference is every
report, placed on the simulator's own clock (`now_secs`). The simulator's
clock drifts against the wall: 18 s over one flight, at up to 7 ms a second
either way. It is mapped onto the console's clock with the smallest
arrival-minus-sample offset over 10 s, slewed at 10 ms a second.

| feed | phase | position p95 | heading max | roll max | drawn accel p99 |
|---|---|---|---|---|---|
| every report, arrival stamp (today) | ground | 26 m | 7.5° | 0.7° | 1,084 m/s² |
| 2 Hz cap, arrival stamp | ground | 27 m | 7.7° | 1.0° | 117 m/s² |
| every report, simulator clock | ground | 0.0 m | 0.0° | 0.0° | 24 m/s² |
| 2 Hz cap, simulator clock | ground | 0.1 m | 0.8° | 1.1° | 12 m/s² |
| 1 Hz cap, simulator clock | ground | 0.2 m | 2.6° | 3.0° | 7 m/s² |
| every report, arrival stamp (today) | below 1,500 ft | 39 m | 0.4° | 2.0° | 182 m/s² |
| 2 Hz cap, simulator clock | below 1,500 ft | 0.0 m | 0.2° | 0.8° | 46 m/s² |
| 1 Hz cap, simulator clock | below 1,500 ft | 0.3 m | 0.5° | 3.5° | 23 m/s² |
| every report, arrival stamp (today) | above | 221 m | 0.8° | 2.0° | 153 m/s² |
| 2 Hz cap, simulator clock | above | 0.2 m | 0.4° | 1.3° | 23 m/s² |
| 1 Hz cap, simulator clock | above | 0.7 m | 0.9° | 3.6° | 19 m/s² |

The real pilots' problem is the clock, not the rate (#1129). A report is
stamped when the gateway reads it, and reports arrive in bursts: several
with one stamp a few metres apart, about ±60 ms of jitter on the ground,
seconds in a stall. The smoother draws each burst as a jump, which is the
1,084 m/s² on the ground today. On the simulator's clock the same reports
draw at the reference's own accelerations. Capping the relay at 2 Hz then
costs nothing measurable, and 1 Hz costs a few degrees of roll and heading.
A 2 Hz cap on today's stamps halves the judder only because it drops most of
each burst; it leaves the drawing tens of metres off.

What remains on the simulator's clock is a network stall longer than the
render delay. The drawing extrapolates through it and is corrected when the
late report lands: that is the maximum, not the 99th percentile.

Also seen: the AI pushback stops from 3 knots in one step, which is the
truth's own 31 m/s².

**Applied** (#1129, #1140, #1141): real pilots stamped on the simulator's
clock and the relay capped at 2 Hz; AI targets at 1 Hz while they move.

AI targets at first stayed at 2 Hz on the ground because the nosewheel turned
at its full fifteen degrees a second from the first step of a turn, and no
sampled curve can know where between two samples that happened. The turn is
now eased in over a second, as a tiller is turned (#1141). The corners are
taken where they were, because the turn begins half the easing earlier: the
furthest an aircraft gets from the two centrelines is 1.8 / 4.6 / 6.0 m
through 45° / 90° / 135°, where it was 2.0 / 4.2 / 6.1 m. Measured again
through the plugin's smoother as it now is (x-z7a/zoal-atc#56), on the ground:

| sent every | heading max, before → eased | heading-rate step max |
|---|---|---|
| 0.5 s | 1.8° → 0.5° | 15.2 → 5.7 °/s |
| 1 s | 3.0° → 1.4° | 15.1 → 8.7 °/s |
| 2 s | 7.1° → 4.5° | 15.0 → 14.6 °/s |

The truth itself now changes its heading rate by no more than the easing
allows. The step that remained at 1 s was the smoother's: where a turn
stopped or reversed within one interval, the curve's monotone limit scaled
or zeroed a rate that continuity had already fixed. Without the limit the
heading-rate step at 1 s falls from 8.7 to 0.8 °/s, for 0.2° more heading
error at worst (x-z7a/zoal-atc#58, #59). The pushback, which a tug still
turns at once, is sent twice a second.

## The frequency

D10 is what makes the frequency feel busy instead of broken.

- **One voice at a time.** A frequency is busy from the start of a
  transmission to its estimated end, plus a 1 s gap. That includes a
  controller's reply, an AI pilot's call and a real pilot's push-to-talk
  (`audio_start` to `transcript`). It is kept in Redis
  (`frequency:busy:<hz>`). Each claim says where it is made, the aircraft's
  position (`frequency.Site`), and one out of VHF range is not in the way: a
  channel is reused all over the world, and a call at Memphis does not hold
  up Ottawa (#1384). What is owed on a channel, and its load and waits, are
  read the same way. A station always waits for its own voice, however far
  apart its aircraft are. An AI pilot presses only on a quiet frequency, and
  it waits up to 20 s before giving up on that press and trying again 30 to
  90 s later. It gives up once: after that it listens until the call is made.
  One in the air never gives up, and calls before any on the ground; next comes one
  that has landed and asks for its taxi in, because the next to land stops behind it
  (`precedence`). At a simulated Denver one waited 16 minutes on the exit, and the
  runway behind it was blocked.
  Once either has waited 30 s (`HeldAfter`), the channel is held for it:
  the controller's routine calls to the console's own aircraft wait, and
  instructions to real pilots and for separation do not. At a simulated O'Hare
  arrivals waited up to 22 minutes to check in behind those calls.
  Of the pilots listening in range, the one who first tried longest ago calls
  first. Before that a pilot came back behind every newcomer, and at a
  simulated Atlanta one asked for taxi for over fourteen minutes, stopped
  where others had to pass.
- **Busy until it has been heard (#1138).** The estimate is when the console
  stopped talking, not when the cockpits did, and a queue fed faster than a
  cockpit speaks is how a real pilot's speech fell behind the text (#1135). So
  a frequency is busy, too, while anything said on it is still owed by a
  cockpit tuned there (`frequency.Heard`): a real addressee owes its own
  transmission until its `speak_ack`, and every other real pilot whose
  cockpit declared `heard_ack_v1` owes what it overheard until its
  `heard_id` ack. Everybody waits for that, the controller included: a
  station's drain leaves a routine transmission in line while the channel is
  claimed or owed, and the next lap (a second at most) looks again, so
  nothing piles up in a cockpit in the first place. A safety alert or an
  emergency does not wait. An AI pilot keys up on the same rule. A pilot who
  disconnects or retunes owes nothing from then on, and no hearing outlasts
  `frequency.LongestHearing`. A real pilot keys up on the same rule, judged in
  their own cockpit (zoal-atc): while it is still saying something on the
  channel they transmit on, the button does not open the microphone. The
  HUD shows it as a COM radio does, with no message: RX lit while a voice is
  on the channel, TX only while the microphone is open, and a button still
  held when the voice stops opens the microphone then, as a pilot keys up
  the instant it does (#1143). A real radio does not refuse the button,
  but nobody presses it over a voice they can hear, and a pilot whose
  cockpit is behind the console would otherwise answer what they have not
  yet heard. Their push-to-talk then holds the channel against everybody
  else (#1102).
- **A button or typed call is keying up (#1143).** A real pilot's pressed or
  typed call follows the push-to-talk rule in the cockpit: the call buttons
  and Send are shut while RX is lit, a typed line stays in its box until it
  can go, and an automatic readback waits for the same thing. The
  panel then claims the channel for the pilot while the cockpit says the
  call, the time it takes to start plus `SayingFor` the sentence, so the
  controller answers it once it has been said and no AI pilot keys up over
  it. A datalink press is not on the air and claims nothing.
- **The readback is the next voice (#1143).** Once an aircraft has heard an
  instruction that asks for a readback (its delivery result, which for an AI
  aircraft comes once the real pilots have heard it too), the channel is left
  to it for `frequency.ReadbackWindow`, 6 s: the slowest AI pilot's reaction,
  the gap and a margin. It is a claim (`frequency.ReadbackHolder`) that
  everybody else waits out, the controller's routine transmissions included,
  as a controller listens for the readback before going on. The aircraft
  itself is never held up by it (`QuietFrom`'s `except`), and keying up, by
  push-to-talk, button or AI press, ends it. A real pilot slower than the
  window is reminded, as on a real frequency.
  An AI pilot with nothing to read back gives the window back. In a simulated
  O'Hare of 25 December, 3,319 of 5,864 windows were never used: every "contact"
  and pushback, most holds and most "continue taxi" offer no readback button,
  and the silence was a quarter of the time calls waited on Ground and
  Departure. The pilot decides on the menu that follows the delivery result,
  which the console marks with the generation just heard (`MenuEvent.Heard`,
  `Egress.Heard`) and sends even when unchanged. An earlier menu says nothing
  about those words. If that menu does not come, the window runs out as
  before. An aircraft that leaves gives it back too, but one handed to another
  console does not. Nothing outside the pilot's own side knows which kind of
  pilot it is, and a real pilot always has the full window.
- **A real pilot's instruction is next (#1211).** Into Chicago on 28
  November Approach's "make left three-sixty" for ACA252 waited 56 seconds
  on a channel the AI traffic kept busy, and was flown from where the
  aircraft had got to by then, through the final. Now the station's queue
  ranks a routine transmission to an aircraft the console flies
  (`transmission.DutySimulated`) after every routine one to a real pilot.
  An instruction to a real pilot that finds the channel busy holds it with a
  claim of its own (`frequency.NextUpHolder`, one per station), renewed for
  `frequency.NextUpWindow` (3 s) every time the queue looks again and released
  once said. AI pilots' calls and the controller's transmissions to AI
  aircraft wait it out. Instructions to real pilots, including the one it
  holds the channel for, do not, so two positions on one channel never wait on
  each other. An AI pilot reading back what it was just told does not wait
  either, because the answer to the last instruction comes before the next.
  Nothing is cut off: a voice already on the air finishes, and a real pilot
  whose reports have stopped (paused) holds nothing.
- **An instruction for separation is ahead of both.** At a simulated O'Hare on
  25 December, 94 of 183 climbs and descents for traffic went out of date behind
  routine calls and were never said. An ordinary instruction that keeps two
  aircraft apart now goes ahead of every routine one, whoever is flying either
  (`transmission.DutySeparation`). It still waits for a clear channel and for
  readbacks, holds the channel as above, and only a safety alert talks over
  anybody. A real pilot's routine instruction can so wait behind one to an
  aircraft the console flies, and never behind more than four in a row.
- **Real pilots hear AI pilots.** Today other pilots are read and not heard,
  because the client can only speak text. An AI pilot's call *is* text (the
  menu item's `Sentence`), so `internal/transmission` speaks it to every real
  pilot tuned there, overheard and with no generation, so nobody acknowledges
  it. It goes out as an `atc_reply` with an additive `speaker: "pilot"`, which
  tells the cockpit to use a pilot voice, a slightly different radio effect,
  and no station label. The voice comes from the operator's country the way a
  station's comes from its place (`transmission.AccentOf`): JO 7340.2
  publishes the country each designator's company is registered in, kept in
  `internal/airline` as ISO alpha-3. A callsign that names no operator (a
  registration, AC21) or an operator published with no country takes the
  accent of the field the aircraft is at or nearest. The controller's
  transmissions to AI pilots already reach tuned real pilots as overheard
  lines, so both halves of the exchange are heard.
- A real pilot's call is text too. The same mechanism lets the other real
  pilots hear it. That is a free consequence, behind a setting
  (`-pilots-hear-pilots`, `ZOAL_ATC_PILOTS_HEAR_PILOTS`, on by default).
- **Nothing an AI aircraft hears or says counts until the real pilots on the
  channel have heard it (#1135).** The console decides in milliseconds and a
  cockpit speaks one transmission after another, so on a busy channel a real
  pilot's speech fell tens of seconds behind the words on the panel: an AI
  aircraft started moving on a clearance the pilot listening had not yet heard
  given, and a controller answered AI calls the pilot had not yet heard made.
  `frequency.Hearings` (`frequency:hearing:<id>` in Redis) is who still owes
  one thing said. Before an AI aircraft is sent a transmission, the
  transmission worker records every real pilot tuned there whose hello
  declared `heard_ack_v1`, and sends each of them the overheard `atc_reply`
  with an additive `heard_id`; that cockpit answers with a `speak_ack` of
  generation zero carrying the same `heard_id` once it has played, failed or
  been dropped, and the acknowledgement worker settles it. The AI cockpit
  waits out the words and then the hearing before it acknowledges and acts.
  An AI pilot's call goes the other way: its cockpit says it to the real
  pilots first (`transmission.Calls.Announce`), waits the same way, and only
  then presses, so the call reaches routing and the controller after it was
  heard; the relay no longer says AI calls itself. A pilot who disconnects or
  retunes is owed nothing from then on, a cockpit without the capability is
  never waited on, and no wait outlasts `frequency.LongestHearing` (two
  minutes), so one cockpit that stops answering holds nobody up for longer.
  A call with no real pilot listening is made at once, as before.

## Surveillance: every aircraft watched

There are no non-participants, but a controller still cannot trust a pilot to
do what it was told. A real pilot misreads, mistunes or busts a level, and an AI
pilot has bugs. So surveillance stays a picture of every aircraft, and the
rule that makes it worth having is about where its facts come from:

- **The picture is what the aircraft does.** For a real pilot that is their
  telemetry. For an AI pilot it is its trajectory at the wall clock (the
  "now" sample, [Time](#time)). It is never the AI pilot's autopilot targets,
  plan or elements. A controller reading an AI aircraft's intent instead of its
  track would be watching the instruction rather than the aircraft, and could
  never catch it disobeying.
- **A track is where the aircraft went, not where it points.** No client
  sends a ground track, so the world store derives each airborne
  participant's from its own reports a sweep (≥ 4 s) apart, as a radar does.
  The ownship's is derived the same way in the flight record (#1112). Until a
  sweep has passed, after a 30 s gap, or under 0.01 NM moved, the track is
  the reported heading. On the surface it is always the heading, which is
  the same fact there and is known at once for an aircraft standing still
  (#1116).
- **Conformance monitoring is the controllers', unchanged.** Level busts,
  runway incursions, wrong-runway lineups, a missed hold short, a heading not
  flown and an aircraft leaving its cleared route are each the role's own
  watch on the picture. They apply to AI and real pilots alike, and the
  existing ones keep working because an AI aircraft is just another track.
- **Separation is between every pair.** `contract.Levels`, the runway
  authority and the safety alerts already decide over all tracks. With no
  non-participants, every pair gets participant minima.
- **What is kept from today**: area cells (two degrees, 40 NM reach),
  staleness for an aircraft that stops reporting, and the Redis fences on
  revision. A real pilot's telemetry pausing is still "stale", not "gone".
- **Testing it.** An AI pilot never deliberately gets anything wrong (decided
  26 November; deliberate deviation is out of scope). Conformance monitoring
  is exercised by the roles' own scenario tests, which already put a track
  where it was not told to be, and by real pilots.

## What is deleted

- **TCAS reporting** (D9). zoal-atc stops reading the TCAS arrays and stops
  sending `telemetry.traffic`. `src/telemetry/traffic.cpp` and its tests go.
  The console ignores the field from any client. XPMP2 holds TCAS, so another
  traffic plugin cannot inject aircraft, and aircraft that are invisible to
  ATC no longer exist.
- **Fusion**: report fusion, reporter impairment and carried returns,
  coasting, the multiplayer-address rules, the invented-return fold, and echo
  suppression of the AI Mode S block. That is most of `internal/surveillance`'s
  2,166 lines. What surveillance still does is in
  [Surveillance](#surveillance-every-aircraft-watched).
- **Non-participant policy.** There will be no non-participants (decided
  26 November). The rules that exist only for aircraft nobody here routes go:
  Approach's 1.5 NM / 500 ft minimum (A62), and the non-participant branches in
  Departure and Center. Every aircraft gets the participant minima. Separation
  and conformance monitoring stay, and they apply to all of them.
- **The mock fleet.** `traffic.MockSchedule`, `cmd/console`'s mock CYOW–CYYZ
  routes, and the operator command endpoint's role as the only way to move an
  aircraft. The endpoint stays for debugging, on the same `Command` stream the
  pilots use.

## Where we start

Built in PR #1039 and zoal-atc PR #44, both merged:
- the `traffic` frame and `traffic_v1` capability, XPMP2 rendering with CSL
  models, the Hermite smoother, clock sync, ground fit, the Traffic tab and
  traffic tags;
- `internal/traffic`: a kinematic model, a leased 1 Hz simulator, the
  `traffic-ai-commands` stream, and a publisher (1 Hz, 80 NM, 60 targets);
- render fields on telemetry, so real pilots are drawn with gear, flaps and
  lights.

Not built: AI aircraft in the surveillance picture, AI aircraft talking,
real data, lookahead and the bubble.

## Milestones

Each milestone is one PR in this repo, plus one in zoal-atc where noted, and
each leaves the console working. The **Offload** column follows
`.claude/skills/qwen-offload`. Claude writes the contracts, skeletons, tests
first and everything concurrent. qwen fills files whose contract fits on a
page. A unit marked *qwen* has its signatures and a failing test on disk
before it is dispatched, and the test is its check command.

### T1. Uplink elements (console)

The groundwork, and useful alone: the explorer stops reading English.

| Unit | Owner | Notes |
|---|---|---|
| `contract/uplink.go`: `Element`, `ElementKind`, validation | Claude | the vocabulary; the review point of the whole design |
| `contract.Words.Elements`, `Transmission.Elements` | Claude | plus an outcome-schema test that the field is additive |
| each role's phraseology emits elements (7 roles) | Claude, one role per commit | judgment about each sentence; the role tests are the check |
| per-role test "every element's values appear in Text" | qwen, one file per role | a table test over the role's existing scenario outputs |
| explorer `Flag`s from elements, regex removed | Claude | every existing exploration passes unchanged |

### T2. The timetable (flight-data-research, console)

| Unit | Owner | Notes |
|---|---|---|
| `tools/export_timetable.py`: research DB to `timetable.sqlite` | qwen | schema above; `flights_clean` only; thinned tracks; check: `pytest tests/test_export_timetable.py`, written first |
| `tools/type_profiles.py`: per-type climb/descent from tracks | qwen | median gs/vs per 2,000 ft band and phase |
| canonical routes (procedure + airway fixes, not every fix passed) | Claude spec, qwen code | the known weakness in `findings/verified.md` |
| `internal/timetable`: reader, `Flights(window)`, `Track(id).At(t)` | Claude interface, qwen body | modernc sqlite is already a dependency; check: `go test ./internal/timetable` |

### T3. The AI flight (console)

One AI flight at a stand, appearing to every controller as a participant,
saying nothing yet.

| Unit | Owner | Notes |
|---|---|---|
| `internal/aipilot` cockpit: lease, presence, telemetry, egress reader, delivery result | Claude | leases, fencing and streams are the risk in this design |
| AI source for `contract.FlightPlans` | qwen | adapter from `timetable.Flight` |
| `Track.Simulated` and the architecture test that forbids `internal/atc/` reading it | Claude | |
| dashboard ink for simulated tracks | qwen | dashboard-only, straight to main per the dashboard rule |
| egress sidecar carrying `Elements` to a virtual cockpit, never encoded | Claude | `gateway.Egress` gains a field the socket pump never writes |

### T4. The AI pilot (console)

| Unit | Owner | Notes |
|---|---|---|
| `MenuItem.Expected`, and each role marking it | Claude, one role per commit | role-owned timing; each with a scenario test |
| `aipilot.Decide(View) []Action`: pure | Claude skeleton + tests, qwen body | the five rules above; table-driven tests first |
| reaction and dwell delays seeded by ID | qwen | small, pure |
| `exploration`: one pressing only `Readback` and `Expected` | Claude | one path per flight; in the gate |
| stall detector and its event | qwen | |

### T5. Flying (console)

| Unit | Owner | Notes |
|---|---|---|
| CIFP leg flier, one file per leg family (`TF/CF/DF/IF`, `CA/VA/FA/VM/FM`, `RF/AF`, holds) | qwen, four files | each against a recorded leg from navdata and an expected path; Claude writes the test fixtures |
| approach and landing (path, flare, rollout, exit) | qwen | against CYOW 25 and CYYZ 24R fixtures |
| taxi follower with hold shorts and the 60 m stop | qwen | over a real diagram from `navdata` |
| element to autopilot target mapping | Claude | the seam between pilot and motion |

### T6. Lookahead and the bubble (console)

| Unit | Owner | Notes |
|---|---|---|
| trajectory ring and Redis store, fenced on sample time | Claude interface, qwen body | check: a `redistest` test written first |
| simulator at 4 Hz, 2 s ahead; `Command.EffectiveAt` | Claude | the timing invariant: a test that no published sample changes |
| bubble union, hysteresis, cap | qwen | pure geometry, table tests |
| spawner: capture from track, stands for departures, despawn | Claude | session lifecycle |
| delete the mock fleet | Claude | |

### T7. Drawing (console + zoal-atc)

| Unit | Owner | Notes |
|---|---|---|
| publisher: 30 NM, AI samples at 2 Hz, participants relayed on arrival | Claude | fan-out per socket |
| `render_delay_ms` in `wire.TrafficAircraft`; `make test-plugin` | qwen | one field, wire order respected |
| zoal-atc `TrackSmoother`: render at `now − render_delay_ms`, interpolate-only mode | qwen, with Claude's tests in `tests/` | C++, SDK-free core; the existing smoother tests stay |
| zoal-atc: stop reading TCAS, delete `telemetry/traffic.cpp` | qwen | plus the console ignoring `telemetry.traffic` |

### T8. The frequency (console + zoal-atc)

| Unit | Owner | Notes |
|---|---|---|
| `frequency:busy` record from transmissions, AI calls and PTT | Claude | crosses gateway, transmission and pilot |
| AI pilot waits for a quiet frequency | qwen | inside `pilot`, against the record's port |
| AI calls spoken to tuned real pilots, `speaker: "pilot"`, pilot voices | Claude console, qwen zoal-atc | the zoal-atc side is a voice choice and an audio filter |

### T9. Simplify and measure

| Unit | Owner | Notes |
|---|---|---|
| surveillance: every aircraft from what it does; fusion deleted | Claude | contract unchanged; most tests deleted with the code |
| non-participant policy deleted (A62, Departure, Center branches) | Claude, one role per commit | decided 26 November; separation and conformance stay |
| `make test-load`: 60 AI flights around CYYZ, one real pilot | qwen harness, Claude reads | queue depth, lag, controller latency per turn |
| AI traffic recorded into the real pilot's session for replay | Claude | |

T1 and T2 are independent and can run at once. T3 needs T1 for the egress
sidecar. T7's zoal-atc half needs only the field name, so it can start after
T1. T8 needs T4.

## Decided

Decided by the user on 26 November 2026:

1. **Time base**: the source day replayed at the same UTC time of day.
2. **Non-participants**: there will be none, and their policy goes. Surveillance
   keeps watching every aircraft, so controllers catch a pilot, AI or real,
   who does not comply.
3. **Hearing other pilots**: AI pilots are spoken to real pilots by default,
   and real pilots to each other behind a setting.
4. **Data scope**: the next research round is a global export of the day. The
   timetable reader assumes a global table from the start, indexed by time
   and by area cell, so nothing in the console is regional.
5. **Deliberate deviation**: none. AI pilots always comply.

## Open questions for the user

1. **The element vocabulary** ([What to review in it](#what-to-review-in-it)),
   before T1 starts.

## Out of scope

- An AI pilot deliberately not complying.
- CPDLC, in the cockpit or through Hoppie ([How it is kept true](#how-it-is-kept-true)).

## Risks

- **Menus that do not finish.** The explorer has proven CYOW flights, an
  arrival and an oceanic crossing. A busy field we have not explored may have
  a state where `Expected` is never marked. That AI pilot stalls, is reported
  and despawns. The stall report is the work list.
- **Load.** Sixty AI flights are sixty flights to every hop: controller lanes,
  activation timers, conversation records and stream entries. `StreamCap`
  budgets entries by weight, and AI telemetry every 2 s across 60 flights is
  30 entries a second on `plugin-telemetry`, inside its 20,000 cap at about
  11 minutes. T9 measures before anything is sharded.
- **Surface traffic.** The runway authority keeps aircraft off each other's
  runway. This design has not checked whether anything in Ground keeps them
  off each other's taxiway, and T4 checks it first. The AI pilot's 60 m
  stop prevents collisions, but two aircraft can meet nose to nose on one
  taxiway. If that happens in flight tests it is Ground's finding, recorded in
  `docs/ground.md` and not patched in the pilot.
- **The 2 s promise.** If any path applies a command sooner than the lead (an
  operator command, a despawn), drawn aircraft jump. The simulator owns the
  invariant, and a test asserts it.
