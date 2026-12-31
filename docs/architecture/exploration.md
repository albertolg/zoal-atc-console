# Exploring the console: every state a flight can reach by button

Status: **built** (`test/exploration`), written 20 November 2026
after the pilot menu made the language model optional.

## The question

With no model a controller is a deterministic machine. A pilot can press only
what the position's menu offers, and the menu is a projection of the role's
state. Everything else that reaches a role is from a short list:
- its own timers;
- the cockpit saying whether a transmission played;
- coordination from another position;
- the aircraft reporting where it is;
- the pilot tuning the frequency they were given.

So the console as a whole has a reachable state space, and a scripted scenario
walks one path through it. The question no scenario can answer is the one a
pilot flying by button actually depends on: **from every state the flight can
be in, can it still finish?** A state that cannot is a dead end: the pilot is
stuck with nothing to press that leads anywhere.

## What it runs

`exploration.Run` drives the production modules through the production
runner, wired the way `cmd/console` wires them (`roles.Modules`). It carries
every coordination between positions at once, as the activation carrier does
in milliseconds. From each state it takes every enabled event:

- **a press** of every call the tuned position offers, its readback and
  "say again" included;
- **a delivery result**, played or not, for each transmission, before anything
  else happens. The pilot learns what a transmission says only if it played;
- **the earliest deadline**, which fires before the pilot can act once it is
  due;
- **an answer** from a position outside the console, where one is addressed;
- **a position report**, from where the aircraft is or from the next place,
  once it has been told to go there (taxi, cross, takeoff, climb, descend);
- **a tune** to the frequency the menu offers, and with it a position report to
  every position that has worked the flight. The aircraft reports many times a
  minute, and the console passes one on every two seconds, so each of them sees
  the new frequency within moments.

Two things are not searched because of that report. A pilot who calls on the new
frequency in the moment before it arrives is one: the report then comes just after
the call instead. A pilot who tunes and is never reported again is the other. That
is a lost connection, not a way to fly, and a flight stuck after one is not among
the dead ends this finds. What the positions do about it is for their own scenario
tests, and `Console.Ending` covers a flight that goes away for good.

Shared authorities — runway, stands, surface, beacon codes, strips, levels and
the conversation record — are held in memory (`exploration.Shared`) and are part
of each state. The search is breadth first, one depth at a time, across one
worker per core, each with its own modules and stores.

When no new state appears, it walks the transition graph backwards from the
finished states. Whatever is left is a dead end, reported with the shortest
path to it, so a finding can be written down as a scenario test and fixed.

## What makes it finite

A state's identity is everything that decides what happens next, with these
abstractions, each written down where it is made:

| Abstraction | Why it is safe |
|---|---|
| Clock times are kept as the policy window they fall in (20 s, 30 s, 45 s, 90 s, 2, 3, 5, 8, 10, 15 min) | policies compare times against these windows; add a window if one is missed |
| A time only one policy compares is kept as whether its one window has passed (`fineWindows` in `key.go`), such as Ground's `standHeldAt` (10 min) and `standLostAt` (15 s) | that policy asks nothing else of it; a second policy that reads the time, or a changed window, has to change the entry |
| Turn ordinals are kept as how far behind the current turn they are, at most three | the runtime and roles compare turns, never count them |
| Input and transmission IDs are numbered by order of appearance | identity, not content |
| `pilotTurns` is forgotten; declared counters (`Counts`) are kept as none, one or several | only zero or not decides anything |
| the departure's `lastIntent` and `lastDeliveryFailure` are forgotten (`Forget`) | no policy reads the second, and the first goes only into Ground's prompt, which a pressed button never reaches; a rule that comes to read either must take it off the list |
| Of the conversation, each position's last transmission is kept | that is what "say again" repeats |
| One position report in a row (`idle`) | a second one only ages the clock; a deadline it would reach fires as a timer |
| A choice's likeliest option and its last (`Options: 2`) | which of eight levels a pilot picks does not decide whether the flight can finish |
| Radio checks are not pressed (`Skip`) | answered on the spot, they change nothing a later state depends on |
| The beacon pool gives the lowest free code | any free code will do, and a reissued clearance would otherwise prefer another |

None of these is about a role's policy. Each one is about what the explorer
treats as the same state, and a dead end found under them is real: it has a
concrete path, played against the production code.

## Legs

A whole flight is the product of every position's memory: what Center
remembers about the levels it gave is still there, still receiving position
reports, while Arrival works the approach. That product is finite, and it is
large. An arrival into Ottawa passed 2.5 million states at depth 31 and was
still growing.

So a flight is explored a leg at a time (`flown` in
`console_test.go`). Each leg starts where the leg before it finished
the plain way: the shortest path that read the instruction back and was where
it was told to be (`Console.Prefix`, `Console.Prefer`). From there it covers
every state to the next handover. Within a leg the coverage is complete. What
a leg does not cover is every other way the previous leg could have handed the
aircraft over; those ways are the previous leg's own finished states. The
whole-flight searches (`make explore-whole`, below) cover them, at the cost of
hours.

| Flight | Legs |
|---|---|
| departure, Ottawa gate to Montreal Center | clearance, taxi, crossing 14, to 25, takeoff, climb |
| arrival, Montreal Center to the Ottawa gate | centre, approach, landing, taxi in; and from a go-around: missed approach, landing again |
| oceanic crossing, Gander to Shanwick | one |
| Delivery on its own | one |

A go-around is a handover too: Tower gives the aircraft back to Arrival. The
landing leg ends there as it ends at Ground, and the missed approach and the
second landing are legs of their own, from the plain go-around. A flight that
goes around on every lap is allowed: it is a circle, not a dead end. Searched
as one leg, though, each lap left a different mix of what every position
remembered of the laps before it, and the landing passed two million states
at depth 54 without closing (#1048). No field grew without bound; the mixes
multiplied.

## Running it

Two levels, both under the `explore` build tag, so neither is in `make gate`
except Delivery's own exploration.

**Leg by leg**, about forty minutes on twelve cores: every leg of the
departure and the arrival, the oceanic crossing, and Delivery.

```sh
make explore EXPLORE_DIR=/Volumes/storage/tmp/atc-explore/spill
```

**Whole flights**, each one search from the first call to the last with no leg
boundaries: the coverage the legs leave out, which is every way each
handover could have been reached. This is hours and tens of gigabytes. It is
written to `EXPLORE_DIR`, so point that at a disk with room, never the
internal one, and keep Go's own scratch space off it too:

```sh
mkdir -p /Volumes/storage/tmp/atc-explore/{spill,gotmp,gocache}
TMPDIR=/Volumes/storage/tmp/atc-explore/gotmp \
GOTMPDIR=/Volumes/storage/tmp/atc-explore/gotmp \
GOCACHE=/Volumes/storage/tmp/atc-explore/gocache \
GOMEMLIMIT=40GiB \
make explore-whole EXPLORE_DIR=/Volumes/storage/tmp/atc-explore/spill \
  > /Volumes/storage/tmp/atc-explore/whole.txt 2>&1
```

Run it in a terminal of its own rather than through an agent's shell, which
may be cut off long before it ends. It explores the arrival and then the
departure (`-run TestConsoleWholeArrival` or `TestConsoleWholeDeparture`
for one). Progress is one line per depth:

```sh
grep "explore: depth" /Volumes/storage/tmp/atc-explore/whole.txt | tail -1
```

and the result, short enough to hand to whoever fixes what it finds:

```sh
grep -E "states, .*complete|DEAD END|--- (PASS|FAIL)|Messages|panic|fatal" \
  /Volumes/storage/tmp/atc-explore/whole.txt | head -40
grep -A25 "DEAD END" /Volumes/storage/tmp/atc-explore/whole.txt | head -120
```

A search that passes its bound says so (`complete=false`, and where its states
crowded) instead of passing.

The first whole-flight run, on 22 November, did not close. Neither search
found a failure, but at 60 million states both were still growing:

| Flight | States | Depth | Frontier growth per depth | Hours |
|---|---|---|---|---|
| arrival | 66,986,706 | 43 | 1.31 | 1.8 |
| departure | 61,366,853 | 41 | 1.24 | 2.2 |

The states were spread across the whole flight rather than piled up in one
place: it is a product, not a leak. What each position remembers about how
its part went, such as which level was picked, which transmission did not play
and which reminder fired, multiplies everything after it.

Most of that is the cockpit's radio failing. Every transmission branches into
played and not played, and with `ZOAL_ATC_EXPLORE_ALWAYS_PLAYS=1`, the flight
with the radio working, the whole arrival was 3.7 million states at depth 44
against 49.6 million at depth 42. Its growth comes in waves, one per phase of
the flight, between 1.17 and 1.34 per depth, and had not settled by depth 44.
The legs cover the radio failing at every step, so the two together are the
coverage the whole-flight searches can reach:

```sh
ZOAL_ATC_EXPLORE_ALWAYS_PLAYS=1 make explore-whole EXPLORE_DIR=/Volumes/storage/tmp/atc-explore/spill
``` `ZOAL_ATC_EXPLORE_EVERY_PRESS=1` presses every
option of every choice and every radio check, which the explorations
otherwise leave to two options and none. With it, Delivery is 4,393 states
and the oceanic crossing 634,746, both with no dead end.

Memory holds each state's digest, edges and whether it finished, about a
hundred bytes. Its record, its summary and the states waiting at each depth
are on disk (`spill.go`) and read back a chunk at a time. Held in memory, the
whole arrival had reached 27 GB at 4.3 million states, still growing, and
stopped there.

## Ending

An AI flight leaves when the real pilots fly more than 35 NM from it, at
whatever moment of its flight that happens, and a pilot can press "new
flight" at any moment too. `Console.Ending` asks, of every state the search
expands, what is left when the session ends there: the end is delivered to
every position holding a record of the flight, and everything still pending
is run out — every deadline however far off, every transmission's delivery
result as not heard, every outside position's first answer. The report's
`Leftovers` are what is said to the flight after its end, what is still
pending 64 steps later (a position waiting for ever), and any runway, stand,
surface zone, code or strip still held once nothing is pending, each with a
shortest path to it. A level is not checked: it is read only for an aircraft
in the picture.

`TestADepartureLeftBehindLeavesNothingWaiting`,
`TestAnArrivalLeftBehindLeavesNothingWaiting`,
`TestAnAircraftCaughtColdAndLeftBehindLeavesNothingWaiting` and
`TestAnOceanicCrossingLeftBehindLeavesNothingWaiting` run it over the AI
pilot's flights. The first run found Ground keeping an arrival's gate for the
hold's thirty minutes after the session ended.

## Reading a report

```
DEAD END (453 states) CYOW_GND @gate menu=readback:…,say_again,… pending=timer:…
   1. press CYOW_DEL clearance_ifr
        CYOW_DEL: TEST123, cleared to Toronto Pearson airport, …
   …
```

The signature is the tuned position, the place, what the menu offers and what
the console is waiting for; the count is how many states share it. The trace
is the shortest path there. `ZOAL_ATC_EXPLORE_MAX` bounds a search to look at
one quickly. `ZOAL_ATC_EXPLORE_PROGRESS` prints each depth.
`ZOAL_ATC_EXPLORE_PATH` (`TestDebugPath`, with `ZOAL_ATC_EXPLORE_OUT`)
replays a path of trace labels and writes every position's memory and the
menu at its end. `ZOAL_ATC_EXPLORE_DUMP` writes every tenth state's identity,
which is how a space that will not close is read: the field that varies most
among states at one place is the one growing without bound.

`make explore` runs every exploration below, in about forty minutes on
twelve cores (14 December 2026). Delivery's runs in the gate.

| Exploration | States | Seconds |
|---|---|---|
| departure, six legs | 1,271,070 | 707 |
| arrival, four legs landed and five gone around | 4,365,440 | 1,955 |
| a normal pilot's departure | 223,837 | 54 |
| a normal pilot's arrival | 76,845 | 17 |
| oceanic crossing | 46,700 | 16 |
| Delivery | 837 | 0.6 |

The fixture is a model of a pilot and an airfield, and most of what an
exploration first reports is the model being wrong: an aircraft crossing a
runway nobody cleared it across, climbing through the altitude it was cleared
to, landing on a clearance a go-around ended, or acting on a transmission
that never played. The arrival's downwind was one fixed point on the wrong side
of the final, so the aircraft never came to where its base is given, and every
vectored visual read as a dead end in Approach (#1425). Each of those was fixed in the fixture before anything was
fixed in a role.

## Findings

| | Role | Dead end | Fix |
|---|---|---|---|
| D-1 | Delivery | "Contact Ground" not played after a correct readback: "say again" recited it as an advisory, so the record kept the aircraft at Delivery and the cockpit was never offered Ground's channel | "say again" of an unheard handoff is the handoff (Pilot/Controller Glossary, SAY AGAIN; ICAO Annex 10 Vol II 5.2.1.5) |
| G-1 | Ground | lent to Tower for a crossing, "contact Tower" offered no channel to tune | `NextFrequencyHz` is the channel the position told the pilot to contact, for a crossing as for a departure |
| T-1 | Tower | after crossing an aircraft and sending it to Ground, Tower kept the hand-back on record when Ground sent the aircraft back to depart, and never offered "ready for departure" | taking an aircraft back is working it again (FAA JO 7110.65 2-1-14) |
| T-2 | Tower | a takeoff, landing or crossing clearance that did not play was withdrawn and its runway given back, and "say again" then recited it from the conversation: the pilot heard "cleared for takeoff" with the runway held for nobody | "say again" for an unheard runway clearance is the request again, decided afresh with the runway re-held (FAA JO 7110.65 3-9-6, 3-10-3) |
| G-2 | Ground | once a taxi to a stand was in force Ground never offered a taxi again, even with the aircraft parked on it, so a pilot who pressed "taxi to the gate" could never ask for a runway | no published rule; decided 20 November: a taxi to anywhere but a runway ends when the aircraft is stopped where it was sent |
| G-3 | Ground | a taxi instruction that did not play was withdrawn with its pavement, and "say again" recited it: the pilot taxied with nothing reserved and nobody watching the hold short | "say again" for an unheard taxi is the request again, decided afresh |
| A-1 | Approach | at a field publishing no instrument approach, an arrival told "report the field in sight" thirty-two miles out heard nothing more: no instrument final to vector it for, and too far out for the field to be the call expected (#1109) | vectors for the visual approach (FAA JO 7110.65 7-4-2), the field pointed out (7-4-3), and the field report expected once it has been asked for |
| A-2 | Approach | given back by Tower after a go-around, Approach still offered Tower's channel, and a pilot who tuned it reached a Tower that had handed them back (#1048) | the channel a handoff named goes with the handoff when the approach is missed |
| A-3 | Approach | a base turn that did not play stayed on record as given, and the aircraft flew on down its downwind (#1433) | an instruction nobody heard was never given: it is put back, and the next report decides it again, twice before something has to play (A88) |
