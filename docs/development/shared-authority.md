# Facts more than one aircraft shares

A controller decides about one flight, from that flight's private state. The
facts on this page cannot be answered that way: whether a runway, a level or a
code has been given to somebody else, what another position is called, who owns
the sky. Each is a port in `internal/atc/contract`, listed in
[Controllers](controllers.md#ports), and this page says why it works as it does.

## The runway

A runway is a shared resource and `contract.Runways` is the only way to get one.
Two questions decide every runway decision and they are different questions:
surveillance says what is on the pavement, and the authority says whether it has
already been given away. A runway can be visibly clear and belong to an aircraft
cleared onto it seconds ago, because the console's own clearance never appears
in its own traffic picture (FAA JO 7110.65 3-9-6, 3-10-3). The hold is taken
before the clearance is spoken, keyed on the whole pavement so 07 and 25 are one
runway — and parallels are never one: each end keeps its letter, so 15L/33R and
15R/33L are two holds — extendable only by its holder, and carries an expiry so
a dead console does not keep a field's runway. The place a departure lines up
and waits in is held the same way, under its own key (`contract.LineUpSpot`),
because the aircraft waiting and the one rolling share the pavement but only one
can wait (#1229).
So is the place where two runways cross (FAA JO 7110.65
3-9-8, 3-10-4): a departure takes it with its runway and an arrival at three
miles, and each gives it back once it is through or turning off
(`internal/atc/tower/crossing_runways.go`).
A departure is also noted there from its takeoff clearance until a minute after
it is in the air, with the heading it was given, so that one off another runway
whose course crosses its own can wait for it (5-8-3,
`internal/atc/tower/departure_paths.go`).

## Separation, and the level each aircraft was given

Separation is a decision about two aircraft at once, and every controller
decides for one, so what it needs is shared: the runway authority on the
surface, and `contract.Levels` in the air — the level every aircraft has been
assigned, recorded by whoever assigned it, the way a runway hold is. Center
gives a level only where it keeps the aircraft 5 NM or 1,000 feet (2,000 above
FL410) from every other along both tracks (FAA JO 7110.65 5-5-4, 4-5-1), gives
the nearest separated level and "expect higher" where it does not and the rest
when the traffic clears, and turns a loss predicted inside two minutes into a
safety alert with a resolution (2-1-6). Departure and Approach do the same with
the terminal minimum of 3 NM and any thousand feet, and Approach resolves an
alert only upward because nothing here holds a minimum vectoring altitude: the
published minimum sector altitude floors its vectors and descents, or at a field
in mountains the ground along the way (A96, `docs/architecture/terrain.md`), and
neither is enough to descend anybody out of a conflict on. A level an
aircraft has been told to leave stays taken until it is seen leaving it, heard or
not (5-5-5, A148 in `docs/approach.md`). Every aircraft is a
participant and gets those minima. "Traffic alert … immediately" is for unsafe
proximity (2-1-6): `contract.Proximity`, 1.5 NM and 500 feet within 40 seconds
at Departure and Approach, 2.5 NM and half the vertical minimum within 75 at
Center, and closing. The order gives no figures, so these are this console's.
Any other loss inside two minutes is prevented with an ordinary instruction to
one of the pair that says what it is for, or the traffic is called once (A62,
#1423). Approach predicts it along the way each aircraft will be flown, and
keeps 1,000 feet between opposite bases (5-9-1, A86). A field's variation is its
own and is never read off an approach that is not aligned with its runway. What
Approach decides from the radar carries `Transmission.StaleAt`: still waiting
for the channel then, it is dropped rather than said late, and the role puts its
record back and decides again. Arrivals the console flies are started only where
the runway has room for them (`fleet.roomToLand`). Oceanic separation is
procedural (Chapter 8) and not built. Each implemented role judges language with
its own structured LLM prompt and reading rules; failures and low confidence produce a safe
say-again, and the model authorizes nothing.

## Transponder codes

A transponder code is a shared resource and `contract.BeaconCodes` is the only
way to get one. Whether a code is free is a question about every other aircraft,
so it cannot be answered from one flight's private state — the same shape of
question as whether a runway has been given away, and the same shape of answer.
The pool is console-wide rather than per airport, because a code must be unique
among the aircraft one radar can see and two aircraft at adjacent fields are on
the same screen. It is leased, so a console that dies holding one does not keep
it; codes come back where a clearance stops standing and not on an amendment,
which changes the level rather than the aircraft's identity to radar. A pool
that cannot be reached falls back to deriving the code and says so; one with
nothing left to assign stands the pilot by.

## A clearance, element by element

A clearance is issued element by element, and every element comes from
somewhere. The limit is the destination the pilot identified, the route is "as
filed" because nothing files a plan with this console, the altitude is the one
the pilot asked for said against the field's published transition altitude, the
departure frequency and Ground channel are published positions, and the
altimeter is the field's own observation. A beacon code is derived taken from
that pool, starting from a code derived from the flight so two consoles do not
contend on one candidate.

## The strip

A clearance is also a record, not only a sentence. `contract.Strip` is the one
the positions after Delivery work from — the code, the level, the procedure, the
route — and `contract.Strips` is how they reach it: one strip per flight,
written by the role that issues clearances and read by anybody. It goes up when
the aircraft has the clearance rather than when it was spoken, because a
clearance nobody received was never issued; an amendment replaces it, and a
cancellation, an emergency, a failed delivery and a flight session that ended
all take it down. It is fenced on the moment the clearance was issued, so an
overtaken console cannot put a superseded one back. It carries what the aircraft
is cleared to do and nothing about how the conversation went: what a controller
asked, refused or reminded somebody about stays private, and a controller
reading another's state remains the coupling this architecture exists to
prevent.

## Another controller's channel, and which sector

A controller names another controller's channel through `contract.Stations`,
which `routing.Directory` implements, so a published fact has one answer. A
field publishing several positions for one role is a large field that has split
it, and `contract.Sectors` answers which of them works an aircraft where it is —
by reading the names the field published them under, because that is where the
split is written: Toronto's Ground South, Ground North and Ground Center. It is
a facility fact in the shape `Airspace` and `Configuration` already have, so the
model call lives in `routing` and not in seven roles, and a question is asked
per corner of a field rather than per transmission. Reading names is a language
question and may fail; a role that gets no answer names the first published
position rather than no number at all. Saying a number a pilot can act on is the
point: routing assigns a transcript by the frequency the pilot keyed up on, so
every published frequency for a role reaches that role, and there is no wrong
one to be sent to — only a pilot left to find it on a chart the simulator does
not put in the cockpit. Only the positions open now are named: a field's
positions for a role are combined on the first published while quiet, and opened
one at a time when pilots on their channels wait too long to be answered (over
10 s at p95), in a fenced Redis record every console shares (`routing.Staffing`,
`docs/architecture/traffic-flow.md` item 4). Nobody already on a position is
moved.

## Who owns the sky

Airspace is published too, and `contract.Airspace` answers who owns the sky at a
point with the smallest volume containing it. A radar controller uses it for the
two decisions that are otherwise guesses: whether a climb is its to give, and
when an aircraft has left its airspace. Nothing reads phase of flight or
distance from the field to decide either. The published files overlap where real
airspace never does — it is delegated to one controller at a time, and an
aircraft is handed off before it enters the next one's (FAA JO 7110.65 2-1-14,
5-4-5) — so `contract.Jurisdictions` lists every position whose volume contains
a point, and a position hands an aircraft on only once none of them is its own —
Departure, Approach, Center and Oceanic alike, except that a terminal area under
a centre is delegated out of it and stays the terminal's. Out of Incheon the
smallest of Seoul's and Osan's overlapping volumes flipped twice in a minute,
and AC21 was handed to Osan and back.
