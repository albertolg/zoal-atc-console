# Handoffs are accepted before the pilot moves

Status: **built** for the radar positions (Departure, Approach, Center, Oceanic),
written 13 November 2026 at the user's request after ACA122 was bounced between
Toronto Center and Billy Bishop Approach six times in two minutes. Tower,
Ground and Delivery keep their own coordination, and the follow-ups at the end
are not built.

## The problem

A handoff used to be one-sided. The position handing an aircraft on made three
changes in one committed outcome: it recorded that it had handed the aircraft
on, it told the next role, and it told the pilot "contact X". The next position
then decided for itself, by its own rules, whether the aircraft was its own.
`docs/design.md` listed the missing piece among the things not built: "A handoff
the receiving controller has accepted… accepting a handoff is a decision no
role has been given."

Both sides answer "who owns this aircraft" from the same lookup, the smallest
published volume containing a point (`contract.Airspace`). Each side then
applies exceptions of its own. Nothing makes the sender's "it is yours" and the
receiver's "it is mine" agree. Published airspace overlaps, ties, has satellite
shelves and changes owner a minute along the track. Wherever the two answers
disagree, the pilot is sent straight back:

| Finding | Loop | Patched with |
|---|---|---|
| C13 | Departure → Center → Departure | `handedUpToHere` (Center) |
| C14 | Departure → Center → Tower | `departingFrom` (Center) |
| C23 | Montreal → Toronto → Montreal | `handedHereEarly`, `entering` (Center) |
| C63 | Incheon → Shanghai → Incheon | recorded, not fixed |
| C64 | Chengdu Departure → Kunming → Chengdu Approach | `climbingOut` (Center) |
| C72 | Auckland → Gisborne Approach at FL390 | `notThisArrivals`, terminal reach (navdata) |
| departure.md | Seoul Departure → Osan → Seoul | `ownSkyAt` (Departure, Approach) |
| 13 Nov | Montreal → Toronto → Montreal on the check-in | `backInOwnSky` (Center), named handoff delivery (activation) |
| 13 Nov | Toronto Center ↔ Billy Bishop Approach, six times | one owner per terminal volume (navdata) |

Each patch is right on its own terms. Together they are seven special cases in
Center and none in Departure or Approach, so the next loop always turned up in
another pair. Fixing the data cannot end this: real published airspace
overlaps. The design was missing a step, the receiver agreeing before the pilot
is moved.

## The model

This is how a transfer of radar identification works (FAA JO 7110.65 2-1-14,
5-4-3, 5-4-5). The transferring controller initiates it, the receiving
controller accepts it, and only then are communications transferred.

1. **Offer.** The position that would hand an aircraft on to a radar position
   records an offer and sends `handoff.offer` to that *position*. The offer
   names the channel the pilot would be sent to. Nothing is said to the pilot,
   and an answer timer starts (`contract.HandoffAnswerWindow`, 8 seconds).
2. **Answer.** The receiving position runs its own handoff decision as a dry
   run: what would it do with this aircraft if it had it now? It refuses only if
   the answer is "hand it to the position offering it". Anything else is
   accepted, whether that is keeping the aircraft or passing it on to a third
   position, because either is progress. The answer (`handoff.accepted` or
   `handoff.refused`) goes back to the offering position.
3. **Transfer.** On accept, the offering position makes the handoff exactly as
   before: the `<role>.handoff` coordination, the record and "contact X".
   Activation's custody and handed-channel records happen at this step, when
   the pilot is actually told.
   An answer to a position report from the position they left, still in line, does
   not take the aircraft back once the pilot is on the new channel
   (`docs/development/routing-and-delivery.md`, "Custody, not geography").
4. **Refused.** The offering position keeps the aircraft and works it. It does
   not offer it to the same position again for `contract.HandoffRefusalHold`
   (two minutes), because the aircraft keeps moving and the answer can change.
5. **No answer.** When the timer fires with the offer still outstanding, the
   aircraft is transferred anyway. A position that cannot be reached must not
   strand an aircraft with one that is about to lose it. Ground's offer to
   Tower already worked this way.

A loop now needs the receiver to accept an aircraft it would immediately send
back. That is the one thing its answer refuses, so the bounce cannot happen.

### The check-in

A pilot whose first call reaches a position whose sky they are not in used to
be told "contact X" at once. That was the Toronto → Montreal loop. Center now
says "stand by", offers the aircraft to X, and answers when X answers:
- accepted: "contact X";
- refused: "radar contact", because the aircraft is this position's;
- unanswered: "contact X" once the timer fires.

## Who owns what

| Piece | Where | What it owns |
|---|---|---|
| Kinds, envelope, `HandoffOffers` bookkeeping | `internal/atc/contract/handoff.go` | the vocabulary every radar role speaks to every other, and the offer/accept/refuse/hold state machine as a pure value type |
| `FromStation`, `Offer` on `CoordinationEvent`; `Offer`, `ChannelHz` on `CoordinationEffect` | `contract` | the sending position and the offer's identity, stamped by the carrier |
| Placing an offer at the named position and an answer back at the offering one | `internal/activation` (`facts.position`) | which position an input is for; the carrier still reads no payload |
| When to offer, the refusal rule, what a refusal means, the words | each role's `handoff_offer.go` | everything after the answer, the same split as the readback check |
| A receiver for tests | `test/scenario` (`Receiving`) | accepts by default, so a scenario about a handoff is still about the one the next position takes; `ReceiverRefuses` and `ReceiverSilent` exercise the rest |

The refusal rule is each role's own handoff decision run as a dry run, so it
can never disagree with what the role would actually do:

- **Center:** `nextOwner`, which the radar uses, run with the offering position
  recorded as the one that handed the aircraft over (so `handedHereEarly`
  applies) and, from Departure, `handedUpToHere`.
- **Departure:** `nextPosition`, which covers the lateral boundary and the top
  of climb.
- **Approach:** an arrival for its own field, or for a satellite under its
  terminal area, is always accepted. An aircraft passing through is refused
  only if `onward`, the transit handoff's own probe, names the offering position.
- **Oceanic:** refused only if the sky the aircraft is in is still the offering
  position's.

A position matches the offering one by ID, or by the same role at the same
facility, which a pilot hears as the same controller.

## What is deliberately not in it

- **Emergencies** are handed on unilaterally. Departure's and Center's
  emergency landing handoffs do not wait 8 seconds for an answer.
- **Tower, Ground and Delivery** keep their coordination. Approach → Tower is
  the end of an arrival and Tower never hands one back to Approach's radar.
  Ground ↔ Tower already has offer/accept with a runway as its subject.
- **A refusal is never spoken.** The pilot hears nothing of the coordination.
  On the check-in they hear "stand by" and then the outcome.

## Follow-ups

1. **Flight-aware terminal ownership.** A terminal volume belongs to a flight
   only if the flight departs or lands at that terminal's airport. A transit
   would get the centre. With acceptance in place this is no longer needed to
   stop loops, because the terminal position refuses. It would still save the
   wasted offer and the 8-second wait, and it belongs in
   `routing`/`contract.Airspace` so every role gets the same answer.
2. **Retire the guards.** `handedHereEarly`, `handedUpToHere`, `climbingOut`,
   `departingFrom`, `notThisArrivals`, `keptAt` and `backInOwnSky` now feed the
   refusal rule rather than standing alone. Each should be tested for whether
   the protocol makes it redundant, one finding at a time, with the live flight
   that produced it as the test.
3. **Lost transfers on reconnect.** A transmission queued just before the
   aircraft reconnects can get no delivery result at all (departure.md, 13 Nov).
   That belongs to the transmission layer, and every role's "not yet heard" wait
   depends on it.
