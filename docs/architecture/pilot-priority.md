# Real pilots first

Status: parts 1 and 2 built, 7 December 2026 (#1396); part 3 is not. Follows `traffic-flow.md`.
"Today" and "now" below are the console before it.

## The rule

Work for a real pilot never waits behind work for an aircraft the console flies. "Work" is anything the console
does about that flight: a request, a readback, a position report, a timer, a coordination, a delivery result.

Which kind a flight is comes from its ID (`flight.Simulated`, prefix `ai:`). It never changes during a flight.

## What was measured

The console logs of 30 November to 7 December: 1,242 spoken transmissions to 6 real pilots and 45,997 to AI
aircraft. Times are from the input reaching the console to the transmission being sent, in the log's own hops.

| Reply to | n | decide p50 / p90 / p95 | waiting for the channel p50 / p90 / p95 |
|---|---|---|---|
| a button press | 500 | 0.01 / 0.09 / 8.8 s | 6.4 / 12.7 / 21.6 s |
| a typed call | 52 | 7.1 / 49.5 / 55.0 s | 0.03 / 6.4 / 9.9 s |
| a spoken call | 100 | 7.9 / 55.0 / 59.5 s | 0.03 / 12.9 / 21.2 s |

**The channel queue already puts real pilots first.** Since #1211 a reply to a real pilot goes ahead of every
routine one to an AI aircraft and holds the channel while it waits. An AI transmission went out on the same
station ahead of a waiting reply in 2 of 1,242 cases. The median wait is also about 5 s on a station with no AI
traffic at all. A pressed call holds the channel while the cockpit says it, which accounts for at least part of
that.

**The decision queue does not.** Each role has one input stream, read in arrival order. A console holds at most 64
unfinished inputs per role and reads no more until one finishes. If AI flights hold all 64, a real pilot's input
is not even read.

That happened on 6 December:

- The model server was timing out, at 55 s a call.
- The console kept asking the model which Ground position works an aircraft at Atlanta (the `sector` question).
  Nearly all of those calls failed, and a failure is not remembered, so the next aircraft asked again: 293 failures
  between 17:50 and 18:30. The log does not name the asker. Tower asks it when it hands an arrival to Ground, and
  Tower is the role that fell behind.
- Tower fell about ten minutes behind for the whole console.
- At 18:10:31 a real pilot at **Bristol** pressed "ready for departure". Routing assigned it in 8 ms. Tower decided
  it **588 s** later. A press the menu still offers needs no model call.

New York Center on 2 December shows the same shape: 70 to 95 s to decide for the real pilot, beside AI inputs that
took up to 168 s.

**The model queue does not either.** It is first come, first served, two calls at a time per console.

- 2,189 of 2,691 calls (81%) were `sector` questions. Their IDs do not say whose flight they were for; AI aircraft
  took 97% of transmissions.
- 15 of a real pilot's 254 calls waited over a second for a slot, the worst 50 s. `sector` or AI calls ran ahead of
  every one.
- Consoles also compete at the provider. A real pilot's judgement ran 6.8 s at the median alone and 13.4 s with
  three or more of those calls overlapping it. That is only 15 calls, partly from the bad day.

## Design

### 1. A separate input stream for real pilots

Each role gets a second stream and its own worker:

```text
routing, activation,           controller-input-tower-pilot  -> Tower worker, 64 inputs, real pilots
transmission  -- by flight -->
                               controller-input-tower        -> Tower worker, 64 inputs, AI aircraft
```

- **One function picks the stream**, `runtime.InputStreamFor(role, flightID)`, and replaces
  `ControllerInputStream(role)` at all six places that publish an input.
- **The two workers share nothing that fills up**: separate stream, consumer group, claim and lanes. However far
  behind the AI worker is, the pilot worker reads its next input at once.
- **Per-flight order is unchanged.** Every input about a flight goes to one stream, so `lanes`, `inTurn`, reclaim
  and release work as they do now, once per stream.
- **Controllers are unchanged.** Both workers call the same `Host`. Runways, levels, codes and taxi reservations
  are already shared through Redis, and two consoles already decide different flights side by side.
- **AI traffic is not starved.** It keeps the 64 places it has today.

This is stronger than a priority queue, because nothing has to be reordered. The alternatives:

| Alternative | Why not |
|---|---|
| Sort inputs inside the console | The pilot's input is still unread in Redis behind the backlog. This is what failed at Bristol. |
| A Redis sorted set instead of a stream | Loses consumer groups: acknowledgement, reclaim, release and cross-console order would all be rewritten. |
| Raise the 64 limit | Moves the point where it fails, and one console then hoards more work. |
| Reserve some of the 64 for real pilots | Same problem as sorting: one stream is read in order, so the reserve cannot skip ahead. |

**Memory.** `TestStreamCapsFitTheMemoryBudget` stood at 892 of 1,024 MB. The caps are 2,000 entries for a
pilot stream and 3,000 for an AI one (4,000 before), about 987 MB in all.

### 2. Real pilots first at the model

`internal/llm` gets two classes of call.

- **Who is asking** travels in the context. The runtime marks the context of each decision with whether it is for a
  real pilot, and `llm.Service` reads it. No role, prompt or `ModelRequest` changes, and a `sector` question gets the
  class of the flight it was asked for. An unmarked call counts as a real pilot's.
- **A slot is kept free.** AI calls may use all but one of a console's slots: one of two, at the default. With a
  concurrency of 1 nothing can be reserved, and only the next rule applies.
- **Waiting calls are ordered**: real pilots first, then arrival order. A call already running is not cancelled.
- **A failed `sector` question is remembered for a minute.** Until then the same question gets the answer a failure
  gives today, normally the first published position, without a call. Each console remembers its own. Without this,
  halving the AI's slots would make an AI backlog like Atlanta's worse, and a real pilot can be stuck on a taxiway
  behind it.

This reverses a written decision. `llm.Service.wait` says there is no priority because "every call is a pilot who has
keyed up and is waiting to be answered". That was true before the console flew aircraft itself. The comment changed
with the code.

It does not fix a slow provider. With Ollama timing out, a spoken call still ends in "say again" after 55 s. A button
press that needs no model call is no longer affected.

### 3. Hold the channel while a real pilot's call is being decided (not built)

Today the channel is held once the reply exists. A spoken call takes about 8 s to decide, and an AI pilot can key up
in that time. Then the reply waits for that call to finish. It happened on 13 of 100 spoken calls, 5 of 52 typed and
11 of 500 pressed.

- Routing claims the channel for the pilot when it assigns the call, for at most 10 s.
- New AI calls and routine transmissions to AI aircraft wait. AI readbacks and safety alerts do not.
- The claim ends when the decision is made, whether or not it says anything.

The cost is up to 10 s of silence on a busy frequency after each spoken call.

## What does not change

- **Safety alerts and emergencies go first**, including one to an AI aircraft (FAA JO 7110.65 2-1-2). So, after them,
  does an ordinary instruction that keeps two aircraft apart (`transmission.DutySeparation`). It waits for a clear channel.
- **Who goes first on the airport.** Runway order, taxi reservations and arrival sequence stay as they are. A real
  pilot eighth in line for departure is answered sooner and is still eighth.
- **Order among real pilots.** They are served in the order they called.
- **Routing.** It is shared and in order, but quick: 4 ms at the median and 16 ms at p95 from a press to a role. About
  1 in 100 took some 30 s, which matches the claim window of a stopped console; the cause was not confirmed.

## Rollout

Both halves ship in one release. Consoles are replaced one at a time, and only a new console publishes to a pilot
stream, so something is always reading it. A new console also finishes what was left for real pilots on the old one.

While old and new consoles run together they publish one pilot's inputs to different streams, and order between the
two is not checked. Compare-and-set and deduplication still hold, so nothing is lost or applied twice, but a readback
and its reminder could be decided in the wrong order for the minutes a rollout takes. Two releases would not avoid
that: old and new publishers overlap in either.

Rolling back leaves unread whatever is on the pilot streams when the last new console stops. Roll back with no real
pilot connected.

## How we will know

Tests, against real Redis:

- 64 AI inputs blocked in a decision and 500 more unread; a real pilot's press is decided in under a second.
- One real flight's inputs stay in order across two consoles, and are recovered when one is killed.
- With AI calls filling every slot they may use, a real pilot's call starts at once. With every slot busy, it is the
  next to start.
- A `sector` question that failed is not asked again within the minute.

Live, from the log lines used above:

- `decide_ms` for a button press: p95 under 1 s (8.8 s now), and no longer rising with the AI backlog.
- `waited_ms` on a real pilot's model calls: zero unless real pilots fill every slot themselves.

A load run at Toronto with a provider that hangs would reproduce 6 December before and after.

## Not explained by priority

- **Toronto Center, 7 December, 15:38.** One pilot's transmissions waited up to 127 s behind *their own*: Center decided
  ten for that pilot in under 30 s. Priority cannot help, and it needs its own look.
- **Four spoken calls took 16 to 32 minutes to decide** (San Diego, Toronto, Atlanta, Zurich). At San Diego and Toronto
  other aircraft on the same role were being decided in milliseconds. The cause is not known.

## Decided, 7 December 2026

1. **Part 3, the channel hold, is not built.** Measure parts 1 and 2 first: it costs silence and affects about 4% of
   calls.
2. **A real pilot's reply does not cut in between an AI aircraft's instruction and its readback.** It waits about 7 s
   at most before the AI aircraft keys up, then the readback itself. On a real frequency nobody speaks there.
3. **Real pilots do not go first on the airport** (pushback, taxi, departure order). That is each controller's policy,
   and a separate design if a faster answer is not enough.
