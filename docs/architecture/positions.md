# Positions own their memory

Status: **under way**, written 2 November 2026 at the user's request. Step 1,
the runtime, is built and live — `cmd/console` switched every role over at once
on 12 November 2026 — and the per-role steps continue one at a time, each its
own PR; see Progress below.

## The problem

A controller's memory of a flight is stored per role. `runtime.StateRef` is
`{FlightID, Role}`, and the Redis aggregate is `controller:{center:<flight>}`,
holding the state, the inbox and the outbox. So Wuhan Center, Lanzhou Center
and Kunming Center all read and write one "Center" record about AC21. When
Wuhan hands the aircraft to Kunming, Kunming wakes up already knowing whatever
Wuhan knew, and believing whatever Wuhan believed.

Real air traffic control is not shaped like that. A position is a person with
a frequency, a piece of airspace and a strip bay. They know about an aircraft
from the moment it is coordinated to them: an estimate, a handoff, the pilot
checking in. They stop knowing about it when it has gone. Two centres working
the same aircraft one after the other are two people who have never shared a
notepad.

The role-keyed record has been patched one symptom at a time:

| Patch                                                              | Where             | What it works around                                                                                      |
|--------------------------------------------------------------------|-------------------|-----------------------------------------------------------------------------------------------------------|
| `State.Facility` reset when a different field's position is worked | Approach `handle` | Approach at the next airport inheriting the last one's runway and clearance                               |
| `State.Transit` preserved across that reset                        | Approach (A34)    | the reset wiping a fact the next field had just been handed                                               |
| `handedOnBy(station)`, `HandedFrom`, `handedHereEarly`             | Center            | the receiving centre reading the handing centre's "I handed this on" as its own                           |
| session end delivered to every role                                | activation (D62)  | Delivery still holding yesterday's clearance, because a role's record outlived the interest that named it |
| "a frequency-change readback is not a new call"                    | every role        | the old position and the new one being the same record                                                    |

Each patch is correct on its own terms. Together they are one design fault:
identity lives in the role and not in the position.

## The model

- **The role is the code.** `internal/atc/center` is how any centre works:
  identification, levels, separation, handoffs. One module per role, as now.
- **The position is the identity.** `ZPKM_CTR` and `ZHWH_CTR` are two
  instances of that code. Each has its own memory of each flight it works.
  "Position" means the staffed station routing and activation already resolve:
  `contract.StationView.ID`.
- **Shared facts stay shared.** What every position may read about a flight is
  already outside controller state and stays there:
    - strips (`contract.Strips`);
    - assigned levels (`contract.Levels`);
    - runway, beacon code and stand authorities;
    - custody (activation's handed and worked records);
    - the surveillance picture.

  These are flight-scoped or world-scoped facts, not anybody's private memory.

## The change

### State, inbox and outbox are per position

```text
runtime.StateRef{FlightID, Role, Station}
controller:{<role>:<station>:<flight>}:state | :inbox | :outbox
```

The hash tag keeps one position's aggregate in one Redis Cluster slot, as the
role's does now. Compare-and-set, input deduplication, the outbox and
recovery are unchanged; they operate on a smaller aggregate.

A **combined position** is one station bound to several roles: one person
working Ground and Tower. Because the key still carries the role, it is still
two independent aggregates at one station. Nothing about combined positions
changes.

### Which position an input belongs to

Every input already carries `Input.Station`, resolved by routing (a pilot's
transcript) or by activation (timers, coordination, world changes). The runtime
keys the aggregate on `Station.ID`. Three cases need rules:

1. **An input with no station.** Today this is a session end. It is delivered
   to every position that holds a record for the flight in that role. The
   runtime keeps a small per-flight index of those positions,
   `controller-positions:{<flight>}`, a set of `role:station`. It is written
   when a position first commits for the flight and cleared on forget.
2. **A timer.** It fires at the position that armed it, which the timer now
   records. When this note was first written it said that was already so. It
   was not: a timer stored flight and role, and on firing activation resolved
   the station by custody, so a reminder set by one position reached whoever
   held the flight by then. Step 1 records the arming position and fires
   there. A position that can no longer be found is still that position, on
   no channel: it keeps its record and says nothing to an aircraft it cannot
   reach.
3. **A world change** for a role. Activation already resolves custody first,
   so it reaches the position working the flight. It does not reach every
   position of that role.

### A position starts empty and is told things

A position's first input for a flight is one of:

- **a handoff coordination**, which carries what a real handoff carries;
- **the pilot calling it**, which is a cold call: the position knows only
  what the shared facts say;
- **an estimate**, if positions ever pass estimates ahead of a handoff. They do
  not today.

Each role's handoff payload is the contract between positions, and it is the
role's to define, as its coordination payloads already are. For example:

| From → to                   | Payload carries                                                                      |
|---|---|
| Center → Center             | callsign, assigned level, route or direct, "climbing/descending to", any restriction |
| Center → Approach           | the above, plus the arrival and the runway expected                                  |
| Departure → Center/Approach | callsign, level, heading or direct, "passing through"                                |
| Approach → Tower            | runway, approach cleared (already sent)                                              |
| Ground → Tower              | runway, purpose, intersection (already sent)                                         |

Anything else the receiving position knows, it learns from the pilot or from
its own radar, as a real one does. That is the point. Kunming not knowing
Wuhan's private reminders, refusals and timers is correct.

### When a position forgets a flight

A position's record for a flight is retired by facts about **that flight**,
never by where some other aircraft is:

1. **The flight session ends.** The pilot pressed "new flight": every
   position in the index forgets it, as now.
2. **It handed the flight on, and the handoff took.** The pilot checked in
   with the receiver, or the receiver accepted. The record keeps a short tail
   (a few minutes) so a late readback on the old frequency is still answered.
   Then it is deleted.
3. **Nothing has happened to it for a long time.** An idle TTL, for example
   two hours from the last commit, like the interest record. This catches a
   console that died mid-handoff or a pilot who closed the sim.

There is deliberately no rule of the form "the aircraft is far away, so drop
the position". Several pilots fly at once in different parts of the world: one
on Kunming Center, one on Toronto Tower, one over the Atlantic on Gander
Oceanic. A position is not a running thing that occupies a place. It is the
records it holds, one per flight it is working. Kunming's record for a pilot
in China is untouched by a pilot landing in Toronto, and nothing is killed
because of where anybody else is.

### Workers stay per role

The proposal does **not** start or stop a worker per position, such as
spawning a "Kunming worker" when an aircraft approaches and killing it when it
leaves. The things that are per position are identity, frequency, airspace and
memory. All of those live in data. The runtime already gives:

- **Isolation:** each position's aggregate commits on its own.
- **Ordering:** one flight's inputs to one position are decided in order.
- **Scale and failover:** consumer groups scale and fail over with no
  per-position lifecycle.

A process per position would add start-up latency, model warm-up, leases and
orphaned workers, and would fix nothing that per-position state does not. If
one region ever needs its own capacity, consumer groups can be partitioned by
facility later without changing any of this.

Ordering is per flight per position. Wuhan's last transmission and Kunming's
first can be decided side by side, which is what two people on two
frequencies do.

### Observability

The dashboard and `/v1/trace` label every outcome with its position, and the
journal can be filtered by position, so "what does Kunming believe about
AC21" has an answer.

## Migration

Existing `{role:flight}` aggregates are not converted. A flight in progress
at deploy time starts every position fresh. Each position then learns from
the next handoff or check-in, the way a relieved controller does. The old
keys expire through the idle TTL, or are deleted in the same deploy. That is
one controller call answered "say again" or "radar contact" at worst, once.

## Steps

Each step is a PR, gated and replayed against recorded flights, in this order:

1. **Runtime.** `StateRef` gains `Station`. Keys, the per-flight position
   index, session-end fan-out, the idle TTL, and the post-handoff tail.
   Behind a flag, so a role can move one at a time.
2. **Center.** It suffers most from the shared record. Remove `handedOnBy`,
   `HandedFrom` and `handedHereEarly`; define the Center → Center and
   Center → Approach payloads.
3. **Approach and Departure.** Remove the `Facility` reset and the `Transit`
   carry. Transit becomes a fact the handoff states.
4. **Tower, Ground, Delivery.** Same airport, but parallel Ground or Tower
   positions (Toronto's Ground South, North and Centre) become distinct
   people.
5. **Oceanic.**
6. **Remove the flag.** Delete the patches listed above, and update
   CLAUDE.md and the controller docs.

## Decisions

Taken by the user on 2 November 2026, all three as proposed:

1. **The tail after a handoff:** a few minutes. Five minutes is the working
   value. It is applied per role, in that role's step, because only the role
   knows when its handoff has taken. Ground lends an aircraft to Tower to
   cross a runway and expects it back, so a blanket timer on every handoff
   would erase Ground's memory mid-crossing.
2. **The idle TTL:** two hours from the last commit.
3. **In-flight migration:** start positions fresh at deploy.

## Progress

- **Step 1, the runtime — built.** These pieces landed:
    - `StateRef.Station` and the `{role:station:flight}` aggregate;
    - the two-hour idle TTL on a position's record, refreshed by every commit;
    - the per-flight position index `controller-positions:{flight}`;
    - "new flight" fanned out to every indexed position and the role-wide
      record;
    - timers fired at the position that set them;
    - `ZOAL_ATC_REPLAY_POSITIONAL` for `make replay`.

  On 12 November 2026 `-positional-roles` was removed and `cmd/console`
  switched every role over at once, ahead of the per-role steps below.
- **Step 2, Center — handoff contents built; the old machinery not yet
  removed.** A centre's handoff carries everything the next centre needs:
    - who is sending it (`fromStation`);
    - the level;
    - the arrival, and whether it was cleared to descend via it, with its
      bottom and landing;
    - the direct, the vector and any emergency.

  The receiving centre records all of it as `center.handoff_received`, so it
  does not clear the arrival or the level again, and the sender its loop guard
  reads comes from that handoff rather than from a shared record: the reducer
  sets `HandedFrom` from the payload's `From`. The switch is live for every
  role — `cmd/console` passes `Positional: contract.Roles` for all of them
  since 12 November — so nothing waits on a per-role cutover. What remains of
  step 2 is the removal itself: `handedOnBy`, `HandedFrom` and
  `handedHereEarly` are still Center's state, set when it hands an aircraft on
  and when a handoff arrives, and the guards across its observation, arrival,
  descent, deviation and direct paths still consult them. Taking them out is
  its own change, gated on a replay of a recorded Center flight with
  `ZOAL_ATC_REPLAY_POSITIONAL=center`.
