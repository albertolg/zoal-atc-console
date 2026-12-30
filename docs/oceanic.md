# Oceanic hardening

Findings from flying Oceanic, with their evidence and what closed them.

## Not built

- **An oceanic clearance**: the track, the level and the Mach number. The
  organised tracks are published daily and nothing here reads them, so no
  clearance onto one is issued.
- **Procedural separation** (FAA JO 7110.65 Chapter 8): time in trail from
  position-report estimates, and lateral separation by track.
- **The direction rule for levels.** Organised tracks are one-way, an exception
  to 4-5-2, and without knowing whether an aircraft is on one the rule would
  refuse levels that are correct.
- **The reported position checked against the aircraft's own.** The next fix is
  kept as the words the pilot used.

## O1 — two things in one breath, and Oceanic heard one of them

Delivery and Ground read a transmission as up to three acts and answer the one
their own priority puts first. Oceanic read exactly one, so whichever act the
model happened to choose made the others disappear. Measured against
`qwen4:35b-a3b-q4_K_M` with `oceanic-corpus-v1` (`make test-model`), three passes:

| Prompt | Heard |
| --- | --- |
| `oceanic-judge-v4`, one act | 21 of 33 |
| `oceanic-judge-v5`, acts in `also` | 33 of 33 |

Every miss under the old prompt was a compound call:
- "how do you read, and request flight level three seven zero" came back unknown, and was stood by.
- "position … request flight level three seven zero" was answered as the position report, and the level request was lost. It was then answered as the report, with the request recorded; since O5 both are answered.
- "flight level three five zero, next DOGAL, and pan pan, we have a sick passenger" was answered as the pan-pan, and the report was lost.
- "climb and maintain flight level three seven zero … mayday, engine failure" was answered as the mayday, and the readback was lost.

No single-act call regressed.

What changed:
- **Several acts.** The judge may name up to two more acts under `also`, and
  a fourth act fails the reading.
- **Oceanic decides the order.** `intent.priority` ranks the acts. A mayday comes first, then a pan-pan, a readback, a diversion, the position report, a level request, the radio check, and off-procedure. The report comes before a level asked with it, because a level is given against the level the aircraft reports.
- **Doubt.** A mumbled first act with a confident emergency behind it is the
  emergency, never "say again"; `hearing.doubted` is decided after the acts
  are ordered.
- **A broken `also` tail** keeps the first act, unless the tail names an
  emergency.
- **Recorded, not dropped.** The acts not answered are on the turn's event and
  in `State.AlsoHeard`.

Tests: `hearing_test.go`, `hearing_internal_test.go`, `acceptance_test.go`
(`-tags model`).

## O2 — an emergency stopped at the edge of the ocean

Found on 14 December by a review of unused code, not by a flight. Oceanic's
handoff had fields for an emergency and nothing filled them in, so an aircraft
that had declared a mayday to Gander arrived at Shanwick, or at a centre, as
ordinary traffic. The other way round was lost too: Center, Departure and
Oceanic send an emergency with the aircraft, and Oceanic recorded the message
and dropped what it said.

An aircraft in distress has priority over every other (FAA JO 7110.65 2-1-4),
and the position taking it needs to know that before the pilot calls.

What changed:
- **Handing on.** The handoff carries "distress" or "urgency" and what the
  pilot said is wrong.
- **Taking over.** An emergency in a handoff is this position's emergency from
  then on, and the pilot is asked their intentions rather than to declare again.

Tests: `emergency_test.go`.

## O3 — "verify readback" said after the readback

Found on 25 December 2026 at the other positions, in two simulated O'Hare flights with jammed channels (A120, T84, G115,
C109). No recorded flight has reached an ocean on a busy channel, but the clock here was the same: a reminder waited in line
with nothing looking again when it was reached, and the second was decided while the first was still in line.

What changed (`reminder.go`), as at Departure since P63:
- A reminder may be said for ten seconds after it was decided. One reached later is dropped, and Oceanic looks again at once:
  a pilot who has read back hears nothing, and one who has not is reminded from the first reminder's place in line.
- One in line at a time. The next window opens when it has been said, and one that was dropped does not count toward the two.
- With no word of a reminder for four minutes, the next is decided without it.

On a free channel nothing changes: a reminder 30 seconds after the pilot heard the level, and another 30 seconds after the
first has been said. Where calls wait 60 seconds, the first is said from 90 seconds on if still owed, and the second is decided
30 seconds after that one, not while it is in line.

Tests: `reminder_test.go`.

## O4 — waiting for ever for word of a level

Issue #1602, from two overloaded O'Hare flights in which a taxi waited 25 minutes and a climb 58 for a result. Oceanic's
clock was the same: with no delivery result it set itself again every 30 seconds and did nothing else. No recorded flight has
reached an ocean, so this is by reading the code.

What changed (`reminder.go`), as at Departure since P63. After 90 seconds without a result a marker goes in line: a reminder
already out of date, which is never said. Word that it was dropped means the line has got past the level. If there is still no
result one window and the length of the call later, the level is said again as "verify readback", with its elements, from the
marker's place in line. With no word of the marker for ten minutes it is said again without it.

- The level counts as heard only when one of the two has played. A late "not played" for the first does not withdraw it once
  the second is decided.
- Two at most, then it is left, neither heard nor withdrawn. An aircraft handed on is not told. One off the channel is told
  when it is back.
- A pilot who had heard it hears the same level again.

Tests: `result_missing_test.go`. Not verified in the simulator.

## O5 — a position report that asked for a level was answered as the report alone

Issue #1317, from `oceanic-corpus-v1` on 2 December 2026; read in the code again on 30 December. "Position … flight level three five
zero, next five two north four zero west, request flight level three seven zero" is heard as the report with the request beside it.
The report was acknowledged and the request only recorded, so the pilot had to ask again. No recorded flight has reached an ocean.

What changed (`reportAsking`). Where the request names its level, the report is recorded and acknowledged and the level answered in
one transmission: "roger, position report received, climb and maintain flight level three seven zero". Whatever the request is
answered with comes after the acknowledgement, a refusal included.

- A reported level that does not match the altitude the simulator reports is asked about first, as before, and nothing is given.
- A request that names no level leaves the report acknowledged alone, as before.
- The level said again later is the level alone.

Tests: `TestAReportAskingForALevelIsAnsweredWithBoth`, `TestAReportWithARequestNamingNoLevelIsAcknowledgedAlone`. Not verified in the
simulator.
