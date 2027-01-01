## A20 — no speed control behind a B738 on final

Into Toronto, 27 October 01:28Z. AC21, an A319 at 260 knots indicated, was
turned onto the 33L final 22 miles out. AC976, a B738, was 8.2 miles out on
the same final, so AC21 was 13.8 miles behind and closing. Neither the vectors
nor the clearance carried a speed. A17's two checks both missed:
- **The final speed.** It was held only within eight miles of the aircraft
  ahead.
- **The downwind speed.** It was considered only on the first vector, at
  01:19, when the B738 was still 30 miles east and not yet on the final.

What changed:
- **A wider window.** The 170 knots to five miles is now given within 15 miles
  behind the aircraft ahead: far enough that a turbojet at approach speed is
  still closing on one slowing to land.
- **Asked again on later vectors.** Every later heading on vectors (the
  correction, the base, an extension) asks again whether there is now an
  arrival on the final, and adds "reduce speed to two one zero" once.

Both stay within A17's rules: only turbojets, only with traffic ahead, and never
to an aircraft already at the speed.

## A19 — climbed for traffic, then held there in silence

Into Toronto, 27 October 01:23Z. AC21 was on vectors for the ILS 33L,
descending to 3,100. Approach called a B738 converging at 4,000 and then
alerted: "advise you climb and maintain six thousand immediately". Three
minutes later AC21 was level at 6,000 with the B738 (AC976) 0.4 NM away on
nearly the same track at 3,168 feet. The level AC21 was owed was the B738's
own, so the encounter could not end while the two flew on together, and the
owed level waited, rightly. Nothing else happened. The aircraft sat 2,800 feet
above the traffic, and the pilot heard nothing.

While an encounter is still open, Approach now gives the separated part of the
descent: the nearest level below that keeps 1,000 feet from every other
aircraft, with "expect lower" (FAA JO 7110.65 5-5-4). It does so only once the
aircraft has reached the alert's level, and only with nothing waiting to be
read back. The rest comes when the encounter is over, as before.

Recorded and left: in the same minute, "turn left heading zero niner five" was
read back as "0905" and then "09R5" (the cockpit transcriber's renderings), and
each was answered "negative" and the heading again. Whether a heading
mis-transcribed this way counts as read back is the shared readback check's
question, outside this role.

## A18 — turned onto the localizer two thousand feet over the glideslope

Into Cincinnati, 26 October 17:52Z. AC21 came off the TIGRR4 high and was given
vectors 26 NM northeast at 11,120 feet. It was then turned onto the ILS 18L
17.5 NM out at 8,812 feet: "turn left heading two one five, maintain four
thousand until established on the localizer, cleared ILS runway one eight left
approach". The 3° glideslope there is about 6,500 feet, and BAIRE (4,000 feet)
was six miles ahead. Approach's only test for the turn-on was where the
aircraft was and which way it pointed; altitude never entered into it.

The final approach course is intercepted at an altitude that lets the aircraft
join the glideslope from below (FAA JO 7110.65 5-9-1). Approach now holds the
turn-on, and the vector straight to final, until the aircraft would meet the
course no more than 300 feet over a 3° glidepath. It allows for the 2 NM the
turn takes, and measures from the field's elevation.

An aircraft too high for that:
- **Is sent out to come down.** It gets a heading away from the field on its
  own side of the final course, 20° off the reciprocal, at most twice.
- **Gets its base when it can make the glidepath.** The base waits until the
  aircraft can make the glidepath from there, or until 22 NM out, whichever
  comes first.
- **Is turned in after two extensions anyway.** That bounds it.

An aircraft at or below the altitude the approach is joined at is never too
high.

## A16 — "descend and maintain one thousand four hundred" twenty-five miles out

Into Ottawa, 26 October 14:25Z. AC21 was about 25 NM southeast at 8,900 feet and
was told "turn right heading zero two zero, descend and maintain one thousand
four hundred, vectors RNAV runway two five approach". The field is at 374 feet,
and its published minimum sector altitude is 2,900 feet out to 25 miles.

There were three causes:
- **The wrong approach.** Ottawa publishes two RNAV approaches to 25, listed Y
  then Z. The Y is an RNP AR approach: it joins on radius-to-fix legs at ILEBU,
  the final approach fix, 3.1 miles out at 1,400 feet. The Z has a straight
  final from TEFLY at 3,000 feet to VIVAX at 2,000. The console took the Y
  because it was listed first.
- **No floor.** The descent was to the first altitude on the final segment,
  with no floor under it.
- **A misread file.** navdata read `earth_msa.dat` with radius and altitude
  swapped, so Ottawa's sector read as 2,500 feet out to 29 miles. No controller
  used it, so this went unseen.

A radar controller vectors at or above the minimum vectoring altitude. An
arrival is cleared to join at an altitude it holds until it is established on
a published segment (FAA JO 7110.65 5-6-1, 5-9-1). Nothing publishes a minimum
vectoring altitude chart to this console, but the field's minimum sector
altitude is published: a thousand feet over every obstacle within 25 miles, by
sector. It is the conservative stand-in.

What changed:
- **The data.** The file is read in its real order: bearing, altitude, radius.
  Each record's centre is resolved (the airport, a navaid, or a runway
  threshold), and the sectors reach controllers as `contract.Airport.SafeAltitudes`.
  `SafeAltitudeAt` answers for a point by the bearing to the centre. Outside
  every circle it answers with the highest sector the field publishes.
- **The vectors.** The descent on the vector to the downwind and the altitude
  held until established are now the approach's own intercept altitude, or the
  sector altitude where that is higher. So is the descent given for "request
  lower", before or after the clearance.
- **The approach choice.** An approach with a radius-to-fix leg anywhere in it
  is RNP AR. It is chosen only when the pilot asks for it by kind and nothing
  else of that kind is published.

At Ottawa that is now "descend and maintain three thousand, vectors RNAV runway
two five approach" (the Z, joined at TEFLY).

## A17 — speed control, only for spacing

The checkpoint listed speed control as not built. A controller adjusts speed to
achieve or keep spacing, keeps adjustments to the minimum, and leaves an
aircraft clean as long as circumstances permit (FAA JO 7110.65 5-7-1). An
arrival with nobody ahead on its final is given no speed.

A turbojet with an arrival ahead on the same final gets two speeds, both at the
5-7-3 floors for below 10,000 feet:
- **On the vector to the downwind:** "reduce speed to two one zero", after the
  descent, because a jet is told which comes first (5-7-2).
- **With the approach clearance:** "maintain one seven zero knots until five
  mile final", once it is within eight miles of that arrival. It is said after
  the clearance, because the clearance cancels any speed said before it, and
  it ends at five miles, inside which none may be assigned (5-7-1).

Propeller aircraft are not slowed. A jet already within five knots of the speed
is not told to fly it. Which aircraft are turbojets comes from the FAA aircraft
characteristics database (`contract.AircraftSizes`). The 250-knot limit below
10,000 feet (14 CFR 91.117, CAR 602.32) is the pilot's and is not assigned.

## A14 — cleared for an intercept while flying away from the field

Into Miami at 22:09 AC21 was 7.9 miles out on the 09 centreline at three
thousand feet, heading 248 — away from the field — and asked to be turned for
final. Approach counted the aircraft positioned to join because it was inside
the window beside final, and cleared it: "turn left heading one two two,
maintain three thousand until established on the localizer, cleared ILS runway
zero niner approach". That is an intercept from the north; a left turn from 248
rolls out south of the localizer, from where 122 leads away from it. Which way
the aircraft was pointing was never asked.

An aircraft is now positioned to join only when its heading is within 120° of
the final course — on a base or converging, never flying away. One flying away
is vectored to the point it turns in at; at the end of the downwind, still
flying away, it is turned onto a base square to final toward the centreline
("turn left heading one seven five"), once, and the intercept and the clearance
follow when it is pointed at final.

## A15 — the downwind never corrected

The same arrival: "turn right heading two five three" was aimed at a point
twelve miles out and four beside final from where the aircraft was at 22:04.
It rolled onto the heading a minute and a half later, tracked south of that
point, and arrived a mile off the centreline instead of four. A downwind is now
kept on its way: when the heading to the turn-in point differs from the one the
aircraft is flying by more than 15° and the last heading has been read back, it
is given a new one, up to three times per downwind.

# Approach hardening

Findings from flying the Approach role, with their evidence, and what closed
them. The first came from AC21 into Vancouver on CANUC7, 5 October 2026.

## A1 — the check-in to the position Center named reached nobody

Center handed AC21 to Vancouver's 133.1 at fifty miles. "Vancouver Approach,
AC21 with you, descending niner thousand via one two thousand" was keyed up
thirty-four miles out at 13,266 feet, and routing logged `nobody is staffing the
channel the pilot called` (nearest airport CBQ2). A call on a field's channel
reached that field only within twenty miles, or inside the published terminal
volume — and at 13,266 feet the aircraft was above it. The radio check two
minutes later, at 11,800 feet, got through.

Fixed in `internal/routing` (asked for by the pilot): a call on a field's
approach or departure channel reaches it from sixty miles, past where Center
hands an arrival over. A tower or ground channel still reaches twenty.

## A2 — a first call read as a request was refused as one

With the check-in lost, "Vancouver Approach, AC21, descend niner thousand via
one zero thousand" — the pilot reporting the descent they had — was read as
`descent_request` at 0.98 and answered "unable lower", by a controller that had
never identified the aircraft. A descent request or a readback from an aircraft
this position has not identified is now the check-in, which is the rule
Departure learned on the same misreading, and the prompt says that "descending
X via Y" in a first call is a report.

## A3 — "which runway are we expecting?" had no answer at Approach

It was stood by and answered "unable, Approach has no information on that". The
runway is this position's to give, and the only runway it knew was one the
pilot had asked for. Approach now reads the facility's runway in use
(`contract.Configuration`), and the landing-runway fact answers "expect ILS
runway two six left" — the approach this position would run them onto, the ILS
where the runway has one — until a runway has been asked for or cleared.

## A4 — "Standby, AC21" was answered "say again"

The pilot's words reached the model only inside the JSON facts block, and the
model replied that "the actual pilot transmission is missing from your prompt";
a failed judgement is "say again". Departure had found the same on three of four
turns of a departure and fixed it by repeating the transmission last, on its own
`Pilot:` line. Every other role's judge prompt now does the same (delivery v12,
ground v14, tower v5, approach v4, center v6, oceanic v3). Approach also has an
`acknowledgement` intent — "standby", "roger", "wilco" — which is not answered.

## A5 — "request lower" before an approach clearance was always "unable lower"

The only way down Approach offered before a clearance was "report the field in
sight". It now brings an arrival down to the altitude its approach is joined at
— read from the final segment of the approach it would run them onto, for the
runway they asked for or the one in use — or to the altitude they asked for
where that is higher. Where nothing of that is published the old answer stands.

## A6 — the ILS clearance carried no heading and no altitude

"Cleared ILS runway zero eight right approach" went to an aircraft ten miles
northeast of a final that lies to the west. A request for an instrument approach
is now answered from the final course itself (FAA JO 7110.65 5-9-4, 5-9-1):

- Six to twenty-five miles out on the final side and within eight of the
  centreline, the turn onto final and the clearance are one transmission: "turn
  left heading zero five three, maintain three thousand until established on
  the localizer, cleared ILS runway zero eight right approach". The intercept is
  thirty degrees, toward the centreline.
- Anywhere else, vectors first: "fly heading two six three, descend and maintain
  three thousand, vectors ILS runway zero eight right approach", toward a point
  on a downwind twelve miles out and four beside final. The radar turns the
  aircraft in and clears it when it gets there.

The runway is where the airport diagram draws it; the final course and the
intercept altitude come from the approach's own final segment; headings are
said in magnetic, using the variation between the two. A field whose diagram
does not draw the runway is cleared as before.

## A7 — Tower was named in the same second as the clearance

An instrument arrival is now handed to Tower once it is established — inside ten
miles, within a mile of the centreline and pointing within thirty degrees of the
course — rather than as soon as it is cleared and inside ten miles. A visual
approach, which has no course to be established on, keeps the distance rule.

## A8 — arrivals separated by altitude, alerted when they converge

The same multi-pilot flights showed no radar position separating anybody. Approach
now records every altitude it assigns in the shared record (`contract.Levels`),
gives a descent only where it keeps the aircraft three miles (FAA JO 7110.65
5-5-4) or a thousand feet (4-5-1) from every other aircraft along both tracks,
gives the nearest separated altitude with "expect lower" where it does not and
the rest when the traffic is clear, and turns a loss predicted inside two
minutes into a safety alert (2-1-6).

The alert's resolution is only ever up. This position already refuses to give a
descent it cannot justify, because nothing in the console holds a minimum
vectoring altitude and the terrain file is not decoded; an alert is no reason to
guess one. With traffic above, the alert is given without an altitude.

## A9 — an arrival was asked for the field instead of being given an approach

Flown live into CYYZ on 22 October, descending via IMEBA9 with Toronto in its
NW flow (33L and 33R landing, both with an ILS) and the field reporting 15SM
SKC. At check-in, 46 miles northeast at 15,000 feet, Toronto Arrival said
"radar contact, four six miles northeast of Toronto Lester B Pearson Intl.
Report Toronto Lester B Pearson Intl in sight" and nothing else. There was no
runway and no approach for the pilot to brief, and the visual was the only
approach this position offered unprompted. The pilot's "airport in sight" came
through the transcriber as "Portland Airport Inside" and was answered "roger".

The check-in now gives the approach to expect (FAA JO 7110.65 4-7-10): the
runway the pilot named, or else the runway in use, and the ILS where that runway
publishes one, otherwise the first published approach — "expect ILS runway three
three left approach". Inside 25 miles of the field, an arrival not yet cleared,
not on vectors and not working a visual is run onto that approach unasked, using
A6's vectoring: a turn toward a downwind with the descent to the intercept
altitude, then the turn on and the clearance (5-9-1, 5-9-4). Where nothing is
published for the runway, the visual remains the approach and the check-in still
asks for the field. A pilot who reports the field in sight without naming a
runway is cleared to the runway in use instead of being asked which.

Not changed: the transcription of "airport in sight". That is the transcriber,
and the judge saw words it could not place.

## A10 — Approach's record belonged to one airport and said nothing about which

Found with Tower's T16 (CYOW to CYYZ, 22 October). Approach's record of one arrival (its runway, its clearance, the vectors it was on) would meet the same aircraft arriving somewhere else. No record said which airport it was about, and a flight keeps one ID for its whole journey. The record now says which field it belongs to. An input on this position's frequency at another field starts from nothing, the way "new flight" does. Off the frequency nothing changes, because position reports are filed under whichever airport is nearest and passing one is not working it. A record written before this change is stamped with the next field it hears from, and not cleared.

## A11 — the expected approach said back was answered "say again"

Flown live into CYUL on 22 October. Approach's check-in said "radar contact,
four seven miles southwest of Montreal Trudeau Intl. Expect ILS runway zero six
left approach." (A9). The pilot said it back: "Expect ILS runway 06L approach,
Air Canada 21". The model read that correctly as a readback of runway 06L and
the ILS. An expectation is information rather than an instruction, so nothing
was outstanding to read back, and the readback path answered "say again". That
tells a pilot their words did not arrive.

A readback that repeats the runway this position told the aircraft to expect,
with no altitude or heading in it and nothing outstanding, now acknowledges the
expectation and is not answered. Anything else with nothing outstanding is
still "say again", in every role. Silence to a clearance nobody issued, such as
a squawk or another aircraft's instruction heard on the party line, would read
as confirming it. Delivery's and Departure's tests already require that.

## A12 — after a safety alert, the aircraft left at the alert's level

A safety alert's resolution is for one encounter, and every role that alerts
made it the aircraft's level for good. The alert replaced the assigned level and
wrote down nothing about the one it replaced, and the step that gives a level
back once traffic is clear (`owedLevel`) was only ever fed by a request this
position had refused — never by an alert. So after any alert the aircraft sat at
the resolution until the pilot asked: into Miami at FL330 for four minutes, out
of Montreal below a climb it had been given. FAA JO 7110.65 2-1-6 resolves the
encounter; the clearance the aircraft had still stands once it is over, and the
controller gives it back unasked. The level a resolution replaces is now owed,
and given back the moment it is separated from everybody again.

The encounter itself was remembered for the rest of the flight: one alert per
track rather than one per encounter, so the same aircraft converging again an
hour later was never alerted on. An encounter now ends when the other aircraft
has left the picture or is no longer predicted to lose separation over twice
the alert horizon, and a later one is alerted like the first.

Recorded, not fixed: an alert to an aircraft already cleared for its approach
climbs it (Approach resolves only upward) and leaves the approach clearance
standing. A real controller would cancel the approach clearance and re-vector;
here the owed level brings the aircraft back down to the altitude it was
cleared at and the approach carries on, which is not stuck but is not the
phraseology either. And the handoff to Tower is decided before separation, so a
handoff and a predicted loss on the same tick hand off first.

## A13 — "turn right heading two five three"

Into Miami for the ILS 09 the downwind vector was "turn right heading two five
three, descend and maintain three thousand, vectors ILS runway zero niner
approach". Headings are assigned in five-degree steps; a three-digit heading
ending in anything else is the console reading out its own arithmetic, and
Departure has rounded its vectors since P5. Approach now does too: the downwind
vector to the nearest five, and the intercept heading toward the final course,
because the intercept is already the thirty degrees FAA JO 7110.65 5-9-2 allows
and rounding away from the course would exceed it — 053 onto an 083 final is
055, a twenty-eight degree intercept, never 050.

## A21–A27 — Chicago, 27 October: the request ignored, five instructions in eighteen seconds

AC21 was handed to Chicago Approach at FL245 fifty miles out at 325 knots
indicated, asked for the ILS to 10C, and was vectored for 27R. Four minutes
later Approach said, in eighteen seconds: a safety alert with "descend and
maintain one one thousand", "descend and maintain four thousand", "turn left
heading zero seven five" twice, and "turn right heading two four five ...
cleared ILS runway two seven right approach" — at 13,000 feet seventeen miles
out, where the glideslope is near 5,800. Its readback, cut off by the
transcriber, was told "stand by", and four "verify readback" reminders followed
in ten seconds. The aircraft flew the terminal area at 330 knots and passed
10,000 feet at 330.

**A21 — a runway request.** The transcriber wrote "request iOS 10 Central
Approach" and the judge kept the ILS and dropped the runway, so Approach used
the runway it had planned without answering the request. The judge now reads
center, centre and central as C, left as L and right as R, and fills the runway
whenever one is named. The policy is FAA JO 7110.65 3-5-1 and AIM 4-3-6: a
runway the pilot asks for is honoured when operationally practicable, and the
controller states the runway in use (3-5-1b) and the wind (3-5-3). A runway in
the same direction as the flow is given. One against it meets every other
arrival head on, and opposite direction operations need facility cutoff points
(JO 7210.3) this console does not hold, so it is given only when no other
aircraft is airborne below 10,000 feet within twenty-five miles, and otherwise
refused: "unable runway one zero center, traffic, runway in use two seven
right, expect ILS runway two seven right approach."

**A22 — one instruction at a time.** Every world tick, two seconds apart,
re-decided from an aircraft that had not yet heard the last instruction. The
extension for being too high was given twice before the aircraft turned, the
two extensions were spent, and it was turned on. Now nothing but a safety alert
is said while the last instruction is unread back (up to thirty seconds) or the
aircraft has not turned to the heading it was given (up to ninety).

**A24 — reminders of a replaced instruction.** Each superseded instruction kept
its readback deadline, and each fired as "verify readback" of the newest
clearance. A reminder now fires only for the transmission it was set for.

**A25 — an alert over in four seconds.** The encounter was judged over against
the level owed the moment after the alert, and the descent it stopped was given
straight back before the pilot had heard the alert. A resolution now stands for
a minute.

**A26 — high and fast with nobody ahead.** Speed was only ever assigned for
spacing behind an arrival on the same final. A turbojet more than 2,000 feet
above a three-degree path over the track miles it still has to fly is now
slowed — two five zero above 10,000 feet (5-7-3's floor there), two one zero
below — and one faster than 260 below 10,000 feet is given two five zero
(14 CFR 91.117). The approach clearance holds one seven zero to five miles for
an arrival still faster than its downwind speed, as well as behind traffic.

**A27 — a garbled readback stood by.** "Send and maintain force out of the--"
was judged unknown and stood by. With an instruction waiting to be read back,
an unplaced transmission now goes to the readback check, whose doubt is "say
again".

**A23 — still too high after the extensions.** An arrival extended twice and
still too high was turned in anyway. The extension stays the first answer: it
is how a controller gives an aircraft the miles to come down in, and it runs to
the end of the vectoring area. When it has been spent and the aircraft still
cannot make the glidepath, it is given "make left three-sixty" or "right",
turning away from the final course (FAA JO 7110.65 3-8-2), once. It is flown only
when nobody else is within five miles and 1,500 feet of where the circle would
be, and nothing else is said until the turn is done. With traffic there the
aircraft is turned in as before. "Expedite descent" is never the answer: it is
not always possible or safe for the aircraft, and 4-5-7 says it is not to be
used in lieu of giving it the room.

Center's share is C52 in docs/center.md: the descent planned to the handoff and
said as a crossing restriction.

## A28–A29 — Chicago, 27 October: the missed approach and the mayday

**A28 — a missed approach answered with the approach just missed.** "Declare
missed approach" and "missed approach, request vectors for runway two seven
right" were each answered with the ILS clearance the aircraft had just flown,
and "go around" with "stand by" and then "Approach has no information on that".
Approach had no act for a missed approach. An approach clearance already
authorises the published missed approach and "once an aircraft commences a
missed approach, it may be radar vectored" (FAA JO 7110.65 4-8-9). Now a pilot
reporting one is answered "roger, turn … heading …, climb and maintain …,
vectors ILS runway … approach": the old clearance and its readback timers are
gone, the altitude is the highest the missed approach publishes after the runway
and never below the altitude the approach is joined at, and the heading is back
toward the downwind. Tower hands an arrival that went around back to Approach
(T30), and the pilot's call that follows is worked as the missed approach.

**A29 — a mayday stood by.** "Mayday, Mayday, Air Canada 21, emergency" was told
"stand by" and then "Approach has no information on that", as was every call
after it; the pilot took it to the tower. Approach had no act for an emergency.
Now distress and urgency are their own acts. Assistance starts with what
10-2-1 needs and the position does not have — "roger mayday, say nature of
emergency and intentions", or "say intentions" when the nature was said — and a
runway or approach in the call is acted on at once. An aircraft in distress has
priority (2-1-4): the runway it asks for is given against the flow and with
traffic on the field, with no "unable". Nothing it says afterwards is stood by;
what is not an act is answered "roger, say intentions". A transponder showing
7700 is asked about once (10-2-5e).

Recorded, not done: Departure, Center and Oceanic have no emergency act either,
and a mayday to any of them is still stood by.

## A30 — flown through the final on its own base

Into Chicago, after one extension, the base was given twenty-one miles out with
the aircraft still flying away: "turn right heading one eight five". By the time
it had rolled out it was twenty-five and a half miles out, half a mile outside
the twenty-five-mile window a turn-in is given in, and this position went
silent and watched it cross the 27R final course at four thousand feet and 210
knots and carry on south. The base is this position's own vector; the turn in
is the rest of it. An aircraft on the base it was given is now turned in from
up to eight miles beyond the window — the ILS 27R's own transition runs far
past it — and an aircraft that has crossed the course is given the intercept
from the side it is on.

## A31 — "on localizer" answered with the clearance again

Into Chicago, established on the 27R localizer nine miles out and handed to
Tower that same second, the pilot reported "on localizer for runway 27R". It
was read as the approach being asked for, and because the aircraft already had
that approach, the clearance was said again word for word — "turn right heading
three zero zero, maintain four thousand until established", the intercept
given four minutes earlier six miles south of the course. A clearance already
read back is not repeated to a pilot naming its runway: one handed to Tower
hears the Tower frequency again, one established is handed off now, and anyone
else gets "roger". A clearance not yet read back is still said again.

## A32 — Seoul Approach for Incheon answered as Gimpo

Into Incheon on 29 October, Incheon Control handed AC21 to "Seoul Approach one
one niner point seven five". That is RKSI_APP_2, Incheon's listing of Seoul
Approach. Gimpo (RKSS) publishes the same "SEOUL APP" on 119.75, and the sim's
nearest airport for the aircraft was Wonju (RKRN) and then RK52, neither of
which publishes it. Two things went wrong, neither of them in this package:

- **The handoff reached Wonju.** Activation looked for the named position at
  the handing centre's facility (RKRR) and at the nearest airport (RKRN), never
  at Incheon. It fell back to resolving the role at the nearest airport, which
  gave RKRN_APP.
- **The check-in reached Gimpo.** Routing honours the position a pilot was
  handed to only for centres and oceanic positions. For an airport's position
  it resolved 119.75 by distance, and Gimpo was nearer. Gimpo's approach said
  "radar contact, three three miles southeast of Gimpo. Expect ILS runway three
  two right" and refused "ILS 16L" as having no approach at Gimpo.

Fixed: a station ID carries the facility it was published by
(`contract.StationFacility`), so activation looks for the named position there
first. Routing's `Directory.HandedAtField` sends a call on the channel the
pilot was handed on to that position while the aircraft is within its reach:
the terminal area's 60 NM for an approach or departure position, 20 NM
otherwise.

## A33 — turned onto final where the localizer is joined above the glideslope

Into Incheon on 29 October, Seoul Approach turned AC21 in at 00:34:08 with
"turn left heading one eight zero, maintain two thousand six hundred until
established on the localizer, cleared ILS runway one six left approach". The
aircraft was 12.3 NM out, 3.8 NM beside final, at 3,200 feet, which is below
the glideslope there (3,930 feet). A thirty-degree intercept from 3.8 NM beside
final meets it 6.6 NM further in. The localizer was joined about 7 NM out,
where the glideslope is at about 2,300 feet. The aircraft was level on it at
7.9 NM and 600 feet above it at 6 NM.

Two things were wrong, both in this package:

- **The join point.** Turn-on and the too-high check both took the course
  to be met 2 NM inside the aircraft's distance (`interceptLeadNM`). The join
  is the lateral offset over tan 30° inside, 6.6 NM here.
- **No gate.** Nothing required the join to be at least 2 NM outside the
  approach gate, a mile outside the final approach fix (FAA JO 7110.65 5-9-1),
  nor at an altitude that meets the glideslope from below. RUMRI, the FAF, is at
  1,600 feet and about 5 NM; held at 2,600 by the sector-altitude floor, the
  join had to be outside about 8.1 NM.

Fixed:

- `final.joinNM` is where the intercept actually meets final.
  `earliestJoinNM` is the larger of the approach gate plus 2 NM and the point
  where the glidepath climbs through the altitude held. The FAF is taken where
  the approach's published intercept altitude meets the glidepath, which is
  where an ILS puts it.
- On a base, the turn waits while waiting moves the join outward. An aircraft
  already converging at the intercept angle is cleared, because waiting would
  only fly it through the localizer uncleared.
- The too-high check uses the real join point for a converging aircraft.
- The downwind turns in at the earliest join plus the run-in from 2 NM
  beside final, never less than 12 NM. A fixed 12 NM out, 4 NM beside final,
  joins at about 5 NM.

Not done: 5-9-1 lets a controller join at the approach gate itself, not 2 NM
outside it, when the ceiling is 500 feet above the minimum vectoring altitude
and the visibility is 3 miles. That needs the field's weather in the final
geometry, and the stricter rule is used throughout. Many existing tests had
turned aircraft in from 12 NM and 3–4 NM beside final; they were moved to 15 NM
and 2 NM, which is where the rule puts them.

## A34 — a departure handed here is sequenced for landing

Gimpo's approach position was handed AC21, climbing out of Incheon, by Seoul
Departure (P45). On check-in it said "radar contact, two eight miles west of
Gimpo. Expect ILS runway one four left approach". Approach has no departure
handling at all: no climbs, no handoff to the centre. Every aircraft it is
handed is taken for an arrival to its field. With P45 this flight's case no
longer happens.

But a terminal facility that really is a different controller from the
departure position, publishing approach and not departure, would still receive
departures. Recorded rather than half-built. Handling it needs a
departure's-eye view in this role: recognise a handoff from Departure, do not
sequence it, climb it within its airspace, and hand it to the centre.

**It happened (1 November 2026).** AC21 departed Incheon 15L for Chengdu and
was climbing to FL180. At 9,650 feet, 26 NM west of Osan, Seoul Departure handed
it to Osan Approach. The installed `atc.dat` draws Osan's terminal sky from the
ground to 14,500 feet, reaching west to 125.8°E over the Yellow Sea, so the
handoff followed the published boundary. Osan answered "radar contact, two six
miles west of Osan AB. Expect ILS runway zero niner left approach."

**Fixed.** Approach now decides whether an aircraft is passing through rather
than arriving, from three facts in this order:

1. The strip Delivery posted, which is the clearance the aircraft is flying
   (a local VFR strip is nobody's transit).
2. The plan the pilot filed.
3. A handoff from a departure position, which hands on nothing but departures.

A destination that is neither this field nor a satellite within 40 NM of it
makes the aircraft a transit at this facility. That fact survives the record
reset when the pilot first calls on this position's frequency.

A transit is worked the way 7110.65 5-4-5 asks:

- identified with "radar contact" and no approach to expect;
- called traffic and kept separated;
- never vectored, slowed or descended for the field;
- handed to whoever owns the sky it is entering, looked for one minute ahead
  along its track and 1,000 feet above it while its assigned level is higher.

Approach does not amend the level it was handed with. Approach still has
nothing for a transit pilot's own requests (a climb, a direct).

## A35 — vectored round a 360 instead of cleared from the arrival

Into Chengdu on 30 October, AC21 was on AKDK2E. At check-in it was between CDX
and UU935, 38 NM north of the field at 10,200 feet. Approach turned it onto
heading 205 to descend to 7,300 feet, the sector altitude it floors vectors at.
Twenty-five miles out and 5.4 NM beside the 20R final at 8,820 feet (below a 3°
path there), it judged the aircraft too high to join final at 7,300 ft below
the glideslope. It turned the aircraft away to heading 005, then back on a base,
heading 115: a 360.

AKDK2E's runway 20R branch ends at UU923 at 3,940 feet. The ILS 20R (I20RZ)
publishes a transition that begins at UU923 and runs UU925, UU515, UU514 and
UU513 to the final approach fix at 3,940 feet. The arrival flows into the
approach on a published path, and an aircraft on it is cleared for the
approach from it, with an altitude to hold until a segment publishes one (FAA
JO 7110.65 4-8-1). This position did not know which arrival an aircraft was on,
so it vectored all of them.

Fixed:

- **Ports.** Approach takes `Plans` and `Fixes`.
- **When it applies.** Where the filed route ends on a STAR this field
  publishes, the STAR's branch for the runway in use ends at a fix where an
  approach of the chosen kind publishes a transition, and the aircraft is
  within 5 NM of the STAR's path and short of its end, the approach is cleared
  from the arrival.
- **The words.** "maintain (altitude) until (the first fix ahead publishing
  one), cleared ILS runway (runway) approach". The altitude is the higher of
  that fix's altitude and the sector floor here, and never a climb.
- **Fix names.** Fixes with digits are spelled: "Uniform Uniform niner two
  two".

Off the arrival, filed on none, or on an arrival that does not join an approach,
it is vectors as before. For this flight it would have been "maintain seven
thousand three hundred until Uniform Uniform niner two two, cleared ILS runway
two zero right approach".

## A36 — "established on the localizer" answered "negative" and the clearance

Into Chengdu on 30 October, AC21 read back "turn right heading one seven five,
maintain seven thousand three hundred until established on the localizer,
cleared ILS runway two zero right approach, maintain one seven zero knots until
five mile final", and the readback was checked correct. Two and a half minutes
later the pilot reported "established on the localizer 20R". The model judged
that a readback. It was checked against the clearance already read back, found
missing the heading, the altitude and the speed, and answered "negative" with
the whole clearance again.

A31 kept a localizer report from being answered with the clearance when it was
judged an approach request. This is the same report judged a readback. With
the approach clearance read back and no other instruction outstanding, there is
nothing to read back, so the turn is a report and is answered as one: Tower
where the aircraft is established, a roger otherwise. An altitude or heading
still awaiting readback is still checked first.

## A37 — left, right, left: extended and turned back at the missed approach altitude

Into Chengdu on 30 October, after the go-around (T35), Approach re-sequenced
AC21 at the ILS 20R missed approach's 5,910 feet. It then gave heading 005
(16:24:08), 115 as a base (16:25:16) and 005 again as an extension (16:26:02).
At the extension the aircraft was 16.8 NM out, 3.6 NM beside final, at 5,954
feet: below a 3° path at that distance, but turned in from there it would join
final about 10.6 NM out, where the glideslope is 5,050 feet. Held at 5,910 it
would be 900 feet above it, so every base was too high to turn in from and
earned an extension, and every extension came back to a base. No heading ever
came with a descent. The first sequence descends with the initial vectors, and
the go-around path started from the missed approach altitude and never came
down.

Fixed: a heading on vectors given to an aircraft assigned, or with nothing
assigned flying, more than 100 feet above the altitude its approach is joined
at (the published intercept altitude, or the sector floor where that is
higher) carries "descend and maintain (that altitude)" with it. The extension
is where the height is lost, which is what A18 meant it for.

## A38 — a climb "immediately" on the approach for traffic passing three miles abeam

Into Chengdu on 30 October, AC21 was cleared for the ILS 20R and turning on at
heading 228, 14.3 NM out and 0.7 NM west of final, at 5,933 feet. MU5470, an
A321 level at 5,115 feet, was coming the other way about 2.7 NM east of the
final, 15 NM ahead. Approach said "traffic alert, one two o'clock, one five
miles, five thousand one hundred, A321, advise you climb and maintain seven
thousand immediately". AC21 joined the localizer and passed MU5470 3.4 NM
apart.

The conflict was predicted with AC21 flying straight on along its intercept
heading. That heading points across the final toward MU5470's side, and gave a
closest point of 2.97 NM with 820 feet between them, just inside the 3 NM /
1,000 ft minimum. An aircraft cleared for the approach and intercepting turns
onto the final course; it does not fly through it.

The pilot asked whether a speed reduction would have resolved it. It would not
have: speed spaces aircraft going the same way on the same final, which this
position already does (A15/#62). MU5470 was coming the other way, and slowing
down only changes when the two pass, not how far apart.

Fixed: an aircraft cleared for an approach, converging on that approach's final
and within the intercept area, has its conflicts predicted from the point on
final abeam it, along the final course. The alert's clock position and distance
still come from where it actually is. Anything not cleared is predicted along
its heading as before. Traffic genuinely inside the minimum beside the final is
still alerted.

## A39 — an aircraft passing through handed to an overlapping neighbour

The A34 replay had Osan identify AC21 passing through, then send it to "Seoul
Approach one one niner point zero five" twenty seconds later, still inside
Osan's own volume. Seoul's overlapping volume had become the smaller of the two
at that point.

Departure's P46 rule applies here too: airspace is delegated to one controller
at a time, and an aircraft is handed off before it enters the next one's (FAA
JO 7110.65 2-1-14, 5-4-5).

An aircraft passing through is now handed on only at a probe where none of the
positions covering it is this one's own. "Its own" means one of these:

- this position;
- its facility's terminal positions;
- a terminal volume filed under a field publishing its channel.

There are three probes: where the aircraft is now, one minute ahead, and 1,000
feet above while it is still climbing. The receiver is still the smallest owner
there.

## A40 — the arrival read from the filed route, not the one the centre cleared

Center now assigns the arrival that serves the runway in use (C61). Into
Chengdu, the filed AKDK6K serves 02, so Center would clear AKDK2E for 20L.
Approach read the arrival from the filed route. When it asked whether an
arrival joins its approach (A35), it would ask about AKDK6K, which the
aircraft is not flying.

Center's handoff carries the arrival it cleared (#893). Approach records it
as `approach.arrival_handed`, keyed to the facility it was handed to. The
record survives the reset that happens when the pilot first calls on this
facility's frequency, as the transit flag already does. Approach prefers it
to the filed route when deciding whether the arrival joins the approach. With
no handed arrival, the filed route decides, as before.

## A41 — a US field in visual conditions expects the visual approach

Asked whether RNAV is always preferred over ILS in good weather: it is not.
Which approach an arrival expects is the field's decision, advertised on
its ATIS, and not a rule about approach types.

- **US, visual conditions:** the visual approach. Controllers use visuals
  whenever the weather allows because they move traffic (FAA JO 7110.65
  7-4-2). The ATIS says "expect visual approach runway 25L", and the pilot
  is cleared when they report the airport in sight (7-4-3).
- **Below visual conditions:** the ILS where the runway has one.
- **RNAV:** expected where the runway has no ILS, where the field
  advertises it for noise or track, or where the pilot asks for it.
- **Elsewhere:** ICAO countries still generally expect the instrument
  approach, and a visual is asked for rather than advertised.

Approach told every arrival to expect the ILS, whatever the weather. Now, at
a field the dataset places in the United States reporting visual conditions
on a fresh observation (a ceiling of at least 1,000 feet and 3 miles,
7-4-3), the identification is followed by "expect visual approach runway
two five left, report the airport in sight". The same goes for "which
runway are we expecting?" and the runway-in-use answer to a request for
another runway. Vectors still go to that runway's instrument final, so a
pilot who never sees the field is cleared for the approach they would have
been cleared for anyway. A pilot reporting the field in sight is cleared
for the visual as before. Below visual conditions, and outside the United
States, nothing changes.

Not done: what a field advertises for its own reasons, such as an RNAV for
noise. Nothing published says it, short of the field's ATIS.

## A42 — asked for the RNAV, vectored for it, cleared for the ILS

Auckland Approach, 5 November 2026, 03:03Z. AC21 asked "request RNAV 05R"
and was told "fly heading zero six zero, descend and maintain three
thousand four hundred, vectors RNAV runway zero five right approach". The
vectoring record carried R05RE. Four minutes later the pilot read back a
heading, "left heading 250, Air Canada 21". The judge called it a check-in
and filled the runway slot with 05R. An identified aircraft's call with a
runway in it goes to `instrument` as a request to land there, and with no
approach kind named `pick` chose the ILS, as it does for a fresh request.
The turn-on and the ILS clearance went out on the spot: "cleared ILS runway
zero five right approach".

Fixed: with no kind named, the approach this position already has agreed
for that runway stands, the one it cleared or the one it is vectoring for.
A pilot naming a different kind, or another runway, is still a new request.

Recorded, not fixed: the heading read back as a check-in carrying a
runway. A readback of an outstanding vector is not a request, and the
judge's reading of it is the next thing to look at.

## A43–A47 — vectored too high, round a circle, at 170 behind nobody

From the pilot, 7 November 2026, across several flights rather than one
recording: Approach "almost never follows the published approach" and takes a
short cut instead; there were "a few times we had RA"; it "always asks 170
until five miles"; and the vectors "almost always get me too high and then a
strange circle". None of the five sessions in `~/atc-flights` at the time
reached an approach, so the evidence here is the report and the code, not a
replay. Every fix was checked against FAA JO 7110.65 before it was written,
and two of the proposed fixes were dropped for having no basis there. The
text was read from a mirror of the order last updated October 2018, because
faa.gov refuses automated reads. The paragraph numbers are stable, but the
wording should be confirmed against the current edition.

### A43 — the descent waited for twenty-five miles

An arrival was identified and told what to expect, and heard nothing about its
altitude until it was inside 25 NM of the field, where the vectors began
(`vectorsStartNM`). Handed over at eleven thousand feet, it then had about
twenty track miles to lose eight thousand in. Nothing in 7110.65 asks an
approach control to wait. It takes the arrival at the altitude the centre hands
over at and brings it down.

Fixed: the identification carries the descent. "Radar contact, four zero miles
west of Ottawa. Descend and maintain three thousand. Expect ILS runway zero
eight right approach." It goes to the altitude the approach is joined at,
never below the published sector altitude. Where traffic is in the way it
goes to the nearest separated level with "expect lower", and the rest is owed
(5-5-4). The descent alone is what is read back. The vector that follows does
not say it again.

### A44 — the downwind was twelve miles whatever the altitude

The turn-in point was always the least gate, 12 NM out or wherever the
approach gate put it. How high the aircraft was only came up at the turn in.
Too high there earned an extension, then a base, then the three-sixty (A23).
That was the circle.

Fixed: the downwind runs out until the height still to lose fits the track
miles to the join at a normal descent. 4-8-1 puts a normal descent at 150 to
300 feet a mile, and this uses 300. The point comes back in as the aircraft
descends, so a pilot who comes down promptly is turned in sooner. An aircraft
already converging on final keeps the least gate, because a longer downwind
cannot help it, and it is extended as before. The extension and the
three-sixty remain as the fallbacks they were meant to be.

### A45 — one seven zero to five miles, behind nobody

`finalSpeed` held every jet still faster than 205 knots at the turn on to one
seven zero, whether or not anybody was ahead. Since nothing slowed a jet
earlier unless somebody was ahead, almost every jet heard it. A26 also slowed
any jet more than 2,000 feet above a three-degree profile, and told one faster
than 260 knots below 10,000 feet to fly 250.

5-7-1 is speed for spacing: "keep speed adjustments to the minimum necessary
to achieve or maintain required or desired spacing", terminate them when they
are no longer needed, and leave aircraft clean as long as circumstances
permit. None of the three is spacing. The 250-knot limit is the pilot's own
regulation (14 CFR 91.117), not something to assign.

Fixed: two one zero on vectors and one seven zero with the clearance are given
only behind an arrival on the same final (A17, A20). A26's two speeds are
removed. A descent and a speed given together now say which comes first,
"descend and maintain …, then reduce speed to …" (5-7-2), on a later vector as
well as the first.

Considered and dropped: slowing an arrival because its track miles are tight.
That is speed for profile rather than spacing, and 5-7-1 does not give it.

### A46 — vectors were never checked against traffic along the new heading

The descent with the first vector had no separation check at all. A heading on
vectors had none either. Conflict prediction (`lossWith`) projects the
aircraft along the heading it is flying, so even where a descent was checked
it was checked along the old heading.

Fixed: every descent on vectors, with the first vector and with every later
heading, is the nearest separated level along the heading being given (5-5-4,
4-5-1). The rest is owed and given when the traffic clears (A19). The direct
clearance (A47) is checked the same way along the course to the fix.

Not changed: level-off resolution advisories, where an aircraft descending
fast toward a level 1,000 feet from another trips TCAS although it is
separated. FAA guidance (AC 120-55) asks the pilot to reduce to 1,500 fpm or
less in the last 1,000 to 2,000 feet before the level. Nothing in 7110.65 asks
the controller for more than the minimum, so no buffer was invented. The
traffic advisory (APP-TRAFFIC-001) is the controller's part.

### A47 — off a joining arrival, always vectors

The published approach was flown only where the filed or cleared STAR's runway
branch ends at the fix an approach transition begins at (A35). Everything else
was vectored, and the vector was a straight line to a point beside final. A
short cut is legal and ordinary (5-9-1 only asks that final be joined at least
2 NM outside the approach gate); the trouble was arriving on it too high, which
A43 and A44 address. But there is a second way onto an approach that a radar
controller uses all the time.

Fixed: an arrival can be cleared direct to a fix on the approach (4-8-1,
5-9-4): "one five miles from WESTI, cleared direct WESTI, cross WESTI at or
above four thousand, cleared ILS runway zero eight right approach". Each of
4-8-1's bounds is kept:

- To the initial approach fix. To the intermediate fix only where no IAF is
  published, because a pilot cleared to an IF where an IAF exists must have
  been told to expect it at least five miles before, and this position gives
  no such notice.
- Never to the final approach fix, and never to a fix that begins or lies
  within an RF leg.
- At an intercept of ninety degrees or less to the course leaving the fix.
- At an altitude that permits a normal descent to the final approach fix
  (300 ft/NM, as A44).
- "Straight-in" where the chart has a procedure turn or a hold in lieu of one
  at the fix.

On top of those, it is never a climb, never below the sector altitude where
the aircraft or the fix is, and only where separated along the way (A46). The
aircraft must be between 5 and 30 NM from the fix. A positioned aircraft is
still turned straight on, and anything else is vectors as before.

Assumed: that the aircraft can fly direct to a fix. Nothing in the console
says what an aircraft is equipped with.

### For Center: the handover altitude

Some of "too high" begins before Approach has the aircraft. A real centre hands
an arrival to the terminal at an altitude agreed between the two facilities, low
enough that the approach control can sequence it. What altitude Center hands
over at is Center's to decide, and this pass did not change it. Recorded here so
the next Center pass inherits it.

### Found on the way: an emergency stood behind a readback

With the descent now given at the identification, an instruction is often
waiting to be read back. A pilot in an emergency whose next words were not a
procedural call ("we need to get down soon") went to the readback check and
got no answer. The emergency answer, "roger, say intentions" (A29), now comes
before the readback check.

## A48 — turned onto the intercept 1.7 miles beside the localizer

Sydney, 10 November 2026, 18:29–18:37Z, ANZ1551, ILS 34L (348 true, 335
magnetic). From the recording:

| Time | Approach said | The aircraft |
|---|---|---|
| 18:29:50 | "turn left heading two two zero, vectors ILS runway three four left approach" | 7 nm out, 24 nm east of the centreline, 263 kt |
| 18:30–18:33 | nothing | flying 233 true, crossing toward final at 115 degrees, descending to 3,000 |
| 18:33:50 | "turn right heading three zero five, maintain three thousand until established on the localizer, cleared ILS runway three four left approach" | 15.8 nm out, **1.7 nm** east, 266 kt |
| 18:34:20 | nothing | through the localizer |
| 18:35:00 | nothing | 2.1 nm west, the furthest out |
| 18:36:50 | nothing | on the localizer, 8 nm out |

The heading was a correct thirty-degree intercept (FAA JO 7110.65 5-9-2). It
came too late to fly. The turn onto final was judged from where the aircraft
was, as if it rolled onto the intercept heading where it stood. Approach waited
on the base while turning now would join final inside the approach gate
(5-9-1, A33). Measured that way the join point first came outside the gate at
18:33:50, 12.9 nm against an earliest join of 12.4.

That ignores two things. The instruction took seven seconds to say, and the
pilot then has to set the heading. An 85-degree turn at 266 kt and 25 degrees
of bank has a radius over two miles. From 1.7 miles beside the localizer at
115 degrees, the aircraft was always going to fly through it.

**Fixed.** The turn in is judged from where the aircraft rolls out (`final.rolledOut`):

- twelve seconds straight ahead for the instruction, the response and the next
  position report;
- then a 25-degree-bank arc at its own groundspeed onto the intercept heading.

Two holds now release on that point rather than the current position:

- "the join moves out if the turn waits" (`betterLater`);
- "still short of the downwind's turn-in point" (`leastGate`).

An aircraft that would already be on or across the localizer by the time it
rolled out is turned now (`throughFinal`), because waiting only carries it
further through. On the recorded track the turn is now given at 18:33:10,
4.4 nm beside final. The aircraft rolls out 0.7 nm short of the localizer on
its own side and joins at 12.6 nm, outside the gate. That is forty seconds
earlier than it came live.

**Not changed: the speed.** The aircraft was at 266 kt at 3,000 feet. A17 and
A45 deliberately leave the 250-knot limit below 10,000 feet to the pilot
(14 CFR 91.117 in the US; Australia sets its limits by airspace class, which
is also a rule for the pilot rather than an instruction). Approach assigns
speed only for spacing behind traffic. The turn now leads for whatever speed
the aircraft is actually flying.

**Not this role's:** at 18:32:35 the telemetry moves 3.5 nm and 2,000 feet in
seven seconds, which is simulator time acceleration. Every controller sees
the picture skip. Nothing here can or should correct for it.

## A49 — no arrival filed, and no route until twenty-five miles

Sydney to Sanya, 11 November 2026: CCA858 filed a route ending
"LENKO DCT", with no arrival. Center handed the aircraft over fifty miles
out, flying straight at the airport. Approach identified it, descended it
and told it to expect the ILS. Then it said nothing about where to fly until
the aircraft was inside twenty-five miles, because that is where
`startVectors` begins whether or not the aircraft has a route.

For an arrival on a STAR that is right: the STAR is its route until the
terminal turns it in. For an aircraft with no STAR, those twenty-five miles
were flown pointed at the middle of the field. That is the wrong way for a
downwind to either runway, and too close to set one up by the time vectors
came.

The radar controller is the route from the moment it has an aircraft with
none (FAA JO 7110.65 5-6-1, 5-9-1, 4-8-1).

**Fixed.** An identified arrival that is flying no published arrival into the
field is given its way to final within sixty miles: on the first observation
after the identification, once the identification's own readback has
settled. Sixty is the centre's handoff ring with a margin. The way to final
is a turn on where the aircraft is positioned, direct to a fix on the
approach where 4-8-1 allows (A47), or a heading toward the downwind.

"Flying no arrival" means:

- no arrival was handed over by the centre for this field;
- the filed route names none of the field's arrivals.

An aircraft on a STAR keeps flying it to twenty-five miles, as before.

Center now assigns an arrival to most aircraft that filed none (C75), so
this is what happens where it could not: no runway in use known, every entry
point a long way round, or no centre in the chain.

## A50 — "cleared RNAV runway one eight approach", and two of them

Into Winnipeg, 15 November 2026: ACA4418 was told "expect RNAV runway one
eight approach", then "two five miles from EBLUN, cleared direct EBLUN, cross
EBLUN at or above three thousand five hundred, cleared RNAV runway one eight
approach". CYWG publishes two RNAV (GNSS) approaches to 18: Y from BEVEX,
EMPAP or EPNID, and Z from EBLUN or IKLOS. The pilot had to work out which
from the fix. 7110.65 4-8-1 clears "(specific procedure to be flown)", and the
letter is part of the procedure's name.

**Fixed.** An approach is named with its multiple-approach letter in the
phonetic alphabet wherever Approach names one: the clearance, the approach to
expect, and the ones it offers when refusing another ("RNAV Zulu runway one
eight"). The letter is the CIFP identifier's character after the runway: R18-Z
is Z, R05RE is E, I05R has none.

## A51 — descended into a B738 nobody was vectoring, then turned in 2 miles behind it

Toronto, 15 November 2026, 22:46–23:03Z. AC122, an A319 on the IMEBA9 into
33L, was worked by Toronto Arrival with WS640, a B738 that was not a
participant, level at 3,170 feet and turning onto the same final.

- **22:46:05** "Descend and maintain three thousand one hundred": WS640's own
  altitude, thirty miles away.
- **22:53:14** The safety alert worked: "traffic alert, two o'clock, niner
  miles, three thousand one hundred, B738, advise you descend and maintain
  five thousand immediately".
- **22:54:54** "Turn right heading two three five, descend and maintain three
  thousand one hundred", with WS640 four miles away at 3,172 feet. At
  22:55:45 they were 0.4 miles and 432 feet apart. AC122 got a TCAS resolution
  advisory and WS640 climbed to 4,136.
- **22:55:34** "Cleared ILS runway three three left approach", with WS640
  turning onto the same final two miles away. The two flew the approach 2.2
  to 3.2 miles apart. WS640 landed and crawled down 33L at ten knots. At a mile
  out, with the runway still occupied, Tower sent AC122 around, correctly by
  its own rules (3-10-3, 3-10-6).

Two causes, both in this position:

- **A straight line for an aircraft that was turning.** Separation projected
  every other aircraft along its present track. WS640 was turning left at
  three degrees a second, 134, 092, 032, 333, 295. Projected along 136 it was
  going away to the southeast, so three thousand one hundred passed. The same
  projection had already ended the safety alert.
- **No gap before the turn-on.** Speed control knew about an aircraft ahead
  only once it was established on the course (`leaderOnFinal`). WS640 was
  still turning onto it, so it was nobody's leader, and nothing else checked
  the gap before the turn.

**Fixed.**

- A non-participant within ten miles is projected on the headings a turn
  could put it on, as well as its own track. A participant is projected along
  its track as before, by the user's decision: its pilot is flying what a
  position here told them, so where it is going is this console's own
  knowledge. The first version also fanned a participant nobody had assigned
  a level. The headings are 45 and 90 degrees either way, which
  a standard-rate turn reaches in fifteen and thirty seconds, and a level is
  separated only from all of them. This is the conservative answer for
  traffic of unknown intent: you are not descended to its altitude until you
  are clear of it.
- Nobody is turned onto the final, cleared direct to a fix on it, or cleared
  onto it from an arrival while an aircraft on or turning onto that final is
  within four miles of where they would join. That is the three-mile radar
  minimum (5-5-4) plus a mile for the runway to clear. The arrival is extended,
  or orbited once, and turned in when the gap is there. An aircraft
  established on a parallel final, a mile or more beside it and aligned, is
  another runway's.

`unknown_intent_internal_test.go` replays both moments from the recording.
The straight-line projection is shown to have answered "separated". No
existing Approach test moved.

**Open.**

- Departure and Center project traffic the same straight way. Center's
  minimum is five miles, at levels where turns are rarer, so the evidence is
  one role deep and they were not changed.
- Tower's landing clearance at 23:01:54 was issued in anticipation, with
  WS640 at the threshold three miles ahead. That is allowed by 3-10-6, and the
  go-around was the right call. A wider gap on final is the fix, not a
  different Tower rule.
- The aircraft's connection redialled nine seconds after "go around", at
  23:03:05. Whether the transmission played in the cockpit is not recorded.

## A52 — "expect visual approach runway one six center", then "vectors ILS"

Seattle, 17 November 2026, 00:55–00:58Z. N225SB, CYVR to KSEA on the MARNR8,
handed to Seattle Approach by Seattle Center. KSEA was landing south in visual
conditions.

- **00:56:12** "Approach, N225SB, Bravo, ways you" (the transcriber's "with
  you") was heard as a radio check and answered "readability five". No radar
  contact.
- **00:56:29** "Which approach are we expecting?" came back `approach_request`
  and was answered "say landing runway". The position had not identified the
  aircraft, and the runway in use, 16C, was known.
- **00:56:41** "Landing runway 16R" came back `off_procedure`. The pilot was
  stood by, and the reasoning pass answered from the `landing_runway` fact:
  "expect visual approach runway one six center". The 16R request was dropped
  without a word. A same-direction parallel is granted by `runwayRequest`
  (3-5-1), but it never ran.
- **00:57:31** Radar contact at last, on the pilot's readback, with "expect
  visual approach runway one six center, report Seattle Tacoma Intl in sight".
- **00:58:10** "Request a vector for runway 16C": "turn left heading one one
  zero, vectors ILS runway one six center approach". With no approach type
  named, `pick` takes the ILS, and the pilot just told to expect the visual
  had their approach changed with no reason given.

What the order says (JO 7110.65BB Chg 3, read from a mirror):

- 4-7-10: approach information — "approach clearance or type approach to be
  expected" — is given "on initial contact or as soon as possible thereafter".
  The type of approach to expect is this position's to say, not the pilot's.
- 7-4-2: "TURN RIGHT/LEFT HEADING (degrees) VECTOR FOR VISUAL APPROACH TO
  (airport name)". A pilot expecting the visual is vectored for the visual.
- 7-4-3 a: a visual may be cleared "even when an aircraft is being vectored
  for an instrument approach", which is why the final the vectors are flown to
  can still be the ILS's.

**Fixed.**

- An unidentified aircraft's `approach_request` is a first call, like
  `descent_request` and `readback` already were. The identification carries
  the approach to expect, which answers "which approach are we expecting?".
- An `approach_request` naming neither a runway nor an approach type gets the
  approach to expect ("expect visual approach runway one six center"), and
  starts no vectors. A request naming a type and no runway takes the runway in
  use rather than "say landing runway", the same way a field-in-sight report
  already did.
- The prompt (v7) says a runway on its own ("landing runway 16R") and "which
  approach to expect" are `approach_request`. Probed against qwen4:35b-a3b-q4_K_M,
  the live turns now reach the runway policy with the runway extracted.
- At a field whose arrivals expect the visual, vectors with no instrument
  approach named say "vector for visual approach runway (runway)", whether
  asked for or started by this position. The book's form names the airport;
  at a towered field with parallels the runway is what 7-4-3 clears to, so the
  runway is named. The final is still drawn off the instrument approach, and a
  pilot who never reports the field is still cleared for that at the turn-on.
  An instrument approach asked for by name is vectored for by name.
- "Vectors for the visual" was matched against the published procedures,
  found none (a visual is not a procedure), and would have been refused. It is
  now vectors to the visual in visual conditions, and refused with the weather
  otherwise.

**Recorded, not fixed.** "Ways you" was a check-in misheard as a radio check,
from an aircraft the centre had just handed over. A radio check answered
before identification is still correct for a pilot who asked for one, and
telling the two apart belongs to the transcription and the prompt rather than
to a rule here.

## A53 — Miami: vectors only when asked, "vectors ILS" after "expect visual", and a mayday turned away

Miami, 18 November 2026, 00:29–00:41Z. ACA255 (A339), CYOW to KMIA on a STAR,
working Miami Approach on 120.5. KMIA was landing 09 in visual conditions.
Flight `7a90cf648896d57d`, recording `~/atc-flights/2026-11-18-002836-7a90cf`.

- **00:29:03** Radar contact 32 NM northeast, "expect visual approach runway
  zero niner". Correct.
- **00:30:07** "I was expecting a vector to the final fix" came back
  `off_procedure`. It was stood by, and the vectors came 35 seconds later from
  the answer desk. Unasked vectors start at 25 NM on a STAR, so nothing had
  come at 32.
- **00:31:24** "Turn right heading two four five" was said again 14 seconds
  after the pilot read it back. The aircraft was within 20° of the heading, so
  no longer settling, but more than 15° off the downwind heading recomputed
  from its new position. That rounded to the same 245, and `towardGate` gave
  it again.
- **00:36:35** "Request vectors to final", with no type named, was answered
  "vectors ILS runway zero niner". `agreedApproach` found the ILS ident the
  visual vectors were drawn on, so `standing` was true, and the visual check
  ran only when it was not. The pilot was switched from the visual without a
  word.
- **00:38:07** Mayday. At 00:39:02 the pilot asked to land 09 immediately.
  The aircraft was 13.9 NM out, 1.4 NM beside the localizer, on a 57° base, at
  3,100 feet. The join point (11.4 NM) was inside the normal earliest join
  (12.4 NM: two miles outside the gate), and `betterLater` held, so
  `vectorToFinal` fell to the extension: "turn right heading two niner zero",
  away from the field.
- **00:39:15–00:40:29** Everything the pilot said in the emergency was
  answered "roger, say intentions": "heading one two zero", "unable" and
  "request frequency change to Miami Tower", from a pilot who had already said
  they wanted 09. "Established localizer" was judged an approach request for a
  localizer approach and refused, "unable localizer". "Established ILS runway
  09" was judged a readback, checked against heading 290 and answered
  "negative".
- **00:40:58** The ILS clearance was followed two seconds later by "contact
  Tower", before any readback. The pilot's "118.3, good day" was answered
  "roger, say intentions".
- **00:41:25** Tower got a handoff naming the runway and the ILS, but nothing
  about the emergency. The pilot's call was transcribed "Miami Tower, Air
  Canada 255, Wazeu" and judged `off_procedure`. Tower answered "stand by" and
  then "say your request", with no landing clearance (T44, below).

What the order says (JO 7110.65):

- 5-9-1: final is joined at least 2 miles outside the approach gate. When the
  pilot asks, it may be joined inside the gate, but never inside the final
  approach fix.
- 10-2-1, 2-1-4: an aircraft in distress has priority. Once its intentions
  are known, the controller acts on them.
- 7-4-2: a pilot expecting the visual is vectored for the visual.
- 2-1-17 (radio communications transfer): the transfer follows the
  clearance, which is read back first.

**Fixed.**

- `Vectoring.Visual` records that the vectors were for the visual. A later
  request naming no type keeps the visual rather than reading the ILS ident
  the final is drawn on.
- In an emergency, an aircraft placed to join outside the final approach fix
  (`latestJoinNM`) is turned in and cleared, not taken round for a join two
  miles further out. The Miami position now gets "roger mayday, turn left
  heading one two zero, maintain three thousand until established on the
  localizer, cleared ILS runway zero niner approach", checked against the
  console's own KMIA dataset.
- `towardGate` does not give the heading the aircraft was already given.
- Judge prompt v8:
  - Asking for vectors, or saying vectors were expected, is
    `approach_request`.
  - A report of being established is `approach_request` with
    `established: yes`, never a readback.
  - `frequency_change` is an intent.
  - Probed against qwen4:35b-a3b-q4_K_M: all seven Miami transmissions classified
    as intended, twice (`model_probe_test.go`, `-tags model`).
- An established report with no clearance yet is cleared where the radar
  agrees ("cleared ILS runway zero niner approach", no heading).
  "Established localizer" at a field whose localizer is the ILS's is the ILS.
  An established report after a clearance is the report (`establishedReport`),
  whether or not the readback arrived.
- In an emergency whose runway is known, a call on no procedural list gets the
  next thing to do from where the aircraft is, rather than "say intentions"
  again.
- `frequency_change` hands a cleared, read-back arrival to Tower now. It
  repeats the handoff if one was already given, and says "remain this
  frequency" otherwise.
- A transmission saying back the frequency the aircraft was handed to is owed
  nothing.
- The handoff to Tower waits for the approach clearance to be read back. An
  approach clearance now supersedes a descent not yet read back. Before this,
  the descent took the clearance's readback as its own, and the clearance was
  never read back.
- The handoff carries `emergency` ("distress" or "urgency") and `problem`.
  The field is additive, and Tower ignores it today.

**Not fixed, left for others.**

- **T44, for Tower.** Tower does not read the emergency from the handoff. It
  also answers an airborne arrival's first call that it could not place with
  "stand by" and the answer desk, rather than the landing clearance the
  handoff told it to expect. The fix would be one field on Tower's state, and
  one check before its intent switch: a first call from a handed, airborne,
  uncleared arrival is the arrival. It is written down and not made, because
  it is outside the role under test.
- Radar contact on a STAR does not say "expect vectors". Unasked vectors still
  start at 25 NM on a STAR, and a pilot who wants them earlier now gets them
  by asking.
- The safety alert at 00:33:16 said "advise you descend and maintain five
  thousand immediately" to an aircraft at 6,300 feet, which is a descent, not
  an escape. It is worth its own look.

## A54 — handoffs within one terminal facility

A single Approach position works the arrival to the Tower handoff. The
simulator and Navigraph sources provide no boundaries tied to separate
feeder and final positions within the same terminal facility.

## A55 — headings only, and an arrival's speeds cancelled without a word

Into Ottawa, 19 November 2026 (`~/atc-flights/2026-11-19-173107-7a90cf`).
ACA252, an A319, was handed over on DEANS4 for runway 14 and vectored for
the RNAV Z 14. In twenty-six minutes on the frequency it heard one speed: the
"maintain one seven zero knots until five mile final" with the approach
clearance, because a DH8D was on the same final.

| Time (Z) | Altitude / IAS | Approach |
|---|---|---|
| 21:57 | 13,600 ft / 339 kt | radar contact, descend and maintain 3,500 |
| 21:58 | 9,891 ft / 345 kt | nothing |
| 22:01–22:08 | 3,500 ft / about 250, then 188, then 210 (the pilot's own) | three headings |
| 22:23 | 3,500 ft / 210 kt | the clearance, and one seven zero to five miles |

The pilot's report was that Approach "almost never" gives a speed between the
arrival and the approach. That is a fair reading of the code. Two things
were missing.

**The sequence was only counted once an aircraft was on the final.** A17 and
A20 gave a speed only to a jet with another arrival already established on the
same final course. Arrivals converging from different corners, on a downwind or
on a base, were nobody's leader, and that is where a sequence is built. 5-7-1
gives speed for "required **or desired** spacing", which covers building it,
not only keeping a gap that already exists.

**The arrival's own speeds were invisible.** Navdata decodes every leg's
published speed (`ProcedureLeg.SpeedKts`, `SpeedRule`), and DEANS4's runway
14 branch holds 250 or less at CYRIL and 210 at APMUP. No controller read
them. Under FAA JO 7110.65 4-5-7, "descend and maintain" cancels an arrival's
published altitudes and leaves its speeds in force. A vector off the arrival
cancels the speeds too (5-7-1, 5-6-2), and 5-6-2's phraseology puts the
speed to fly instead with the heading, "if necessary". The 22:02 vector off
DEANS4 cancelled them without a word.

Fixed:

- **The sequence is measured in flying miles to the threshold.** That is down
  the final for an aircraft on it, down the intercept for one converging on
  it, and by way of the downwind otherwise (`final.flyingMiles`). An arrival
  ahead is any airborne track within 45 NM and below 15,000 feet that is on
  the final, converging on it, on the downwind, or tracking toward the field.
  A track within five miles of the threshold that is not on the final is
  taken for a departure or a go-around (`final.arriving`). The leader is the
  nearest of those with fewer miles to go (`sequenceLeader`).
- **A turbojet within twenty flying miles of the one ahead is slowed in
  steps.** The steps are 5-7-3's floors: two five zero above 10,000 feet, two
  one zero below, and one eight zero inside twenty flying miles of the
  threshold. The steps are said with a heading on vectors, or on their own
  (`slowDown`). That now includes an identified arrival still on its arrival,
  before the vectors start. A new speed is only ever lower than the last,
  because 5-7-1 says to avoid speeding an aircraft up and slowing it again.
  The one seven zero to five miles with the clearance is now measured from
  the arrival ahead in the sequence rather than the one on the final, within
  15 miles as before.
- **The speed ends when it is no longer needed** (5-7-4). An aircraft that
  has fallen thirty flying miles behind, or has nobody ahead any more, and is
  still outside twenty miles of the threshold hears "resume normal speed".
  On an arrival that publishes speeds it hears "resume published speed". The
  gap between twenty and thirty miles is there so that a gap hovering around
  one line does not slow an aircraft, release it and slow it again.
- **While still on its arrival, the published speed comes first.** A sequence
  speed is not given where the arrival already holds the aircraft lower: the
  last speed it passed, which a pilot keeps until it is changed, or the next
  one ahead (`publishedSpeed`).
- **The vector off an arrival restates its speed where somebody is ahead.**
  "Turn left heading two six five, maintain two one zero knots, vectors ILS"
  (`speedOffArrival`). It says "or less" where the arrival publishes a limit,
  and gives the sequence speed instead where that is lower. With nobody ahead
  the vector cancels the speeds and nothing is said, since no speed is
  necessary. A published speed is never restated to an aircraft ten knots or
  more below it, because that would speed the aircraft up.
- **The speed in force is one field** (`State.SpeedKts`). It is set by any
  speed, cleared by "resume", and replaced by the speed the approach clearance
  restates, because the clearance cancels every speed said before it.

Unchanged: no speed to an arrival with nobody ahead, none for being high, and
none to a propeller aircraft (that last since closed, see the open items). The 250-knot limit below 10,000 feet is still
the pilot's (A26, A45). ACA252's 345 knots at 9,891 feet is a pilot breaking
14 CFR 91.117 and CAR 602.32, not an assignment this position missed.

Tests (`sequence_test.go`, `speed_test.go`):
- an arrival on its base, not yet on the final, slows the jet behind it;
- a jet twenty-odd flying miles behind gets no speed;
- a high arrival on its arrival gets two five zero on its own, then "resume
  normal speed" once the one ahead has gone;
- an arrival publishing a lower speed than the sequence wants is left to it;
- the vector off an arrival restates its two one zero behind traffic, and
  says nothing with nobody ahead.

### A55, checked against each state's order

The first version followed FAA JO 7110.65 only. It was then checked against
the three texts this console's standards come from, and four things changed.

The texts read:
- FAA JO 7110.65BB Change 3 (effective 9 July 2026), as mirrored by
  pointsixtyfive.com, because faa.gov refuses automated reads.
- ICAO Doc 4444, 16th edition (10 November 2016) with Amendments 1–7-A.
- The TC AIM 2026-2 RAC (1 October 2026), which describes NAV CANADA's
  controller directives for pilots. ATC MANOPS itself was not available.
- The UK's CAP 493 and CAP 413 were not read (see Open).

| Rule | FAA | Canada (TC AIM) | ICAO (Doc 4444) | Here |
|---|---|---|---|---|
| Purpose, minimum necessary, avoid alternate increases and decreases | 5-7-1 | 9.7.3 "to assist with vectoring" | 4.6.1.4 | sequence speed only, only ever lower |
| Slow the last aircraft first | — | — | 4.6.2.1 | the follower is the one slowed |
| Turbojet floors high / low | 250 above 10,000; 210 below (5-7-3) | 250 at or above 10,000; 210 below, at 20 NM or more | 220 below FL 150, the clean minimum (4.6.3.5) | **changed:** 250 / 210 FAA and Canada, 250 / 220 below FL 150 under ICAO; the UK 210 below FL 150 (see the open items) |
| Near the runway | 170 within 20 flying miles | 160 within 20 NM | minor ±20 kt on intermediate and final (4.6.3.6) | 180 inside twenty flying miles, then 170 with the clearance |
| No speed inside | 5 NM (5-7-1) | not stated in the AIM | 4 NM (4.6.3.7) | "until five mile final", which ends before both |
| Units, multiples | knots optional; tens | tens of KIAS | "REDUCE SPEED TO (n) KNOTS"; tens below FL 250 (4.6.1.6, 12.4.1.6) | **changed:** "knots" said under ICAO and the UK |
| Approach clearance cancels speeds | 5-7-1 | 9.7.3 "normally cancels", restated if required | 4.6.1.2 (until cancelled or amended) | the 170 restated after the clearance |
| Ending an assigned speed | "resume normal speed"; "resume published speed" where one is published (5-7-4) | "resume normal speed", which leaves the procedure's speeds ahead in force (9.7.3) | RESUME NORMAL / PUBLISHED SPEED (12.4.1.6 h, k) | **changed:** Canada says "resume normal speed" on an arrival too |
| Altitude-only clearance on an arrival | cancels its altitudes, keeps its speeds (4-5-7) | descends on its profile; restrictions above stay mandatory; speeds stay (9.2.3.5–6) | must say whether restrictions stand: DESCEND VIA STAR TO (level)[, CANCEL LEVEL RESTRICTION(S)] (6.5.2.4.1) | **changed:** ICAO says "descend via STAR to (level), cancel level restrictions", or "descend via STAR to (level)" with only speeds ahead |
| Vector off an arrival | cancels its altitudes and speeds; assign an altitude and, if necessary, a speed (5-7-1, 5-6-2) | not stated in the AIM | cancels all its speeds and levels; reiterate the cleared level, give speeds as necessary (6.5.2.4.5) | **changed:** the level is said again with the vector; the speed when somebody is ahead |

ICAO gives the 220-knot floor below FL 150 and nothing numeric below it.
4.6.3.6 allows only minor adjustments on intermediate and final approach. So
under ICAO this position steps 220 on the downwind to 180 on the base, a
forty-knot reduction at the start of the intermediate segment, and then to
170 with the clearance. The 180 is the FAA and Canadian figure, kept because
ICAO publishes none.

The restated level on a vector is the level last assigned here. Where none
was assigned, it is the level the approach is joined at. A vector reaches
an aircraft only once it is down near that level, because otherwise it
carries a descent.

The descent wording applies to the identification, a pilot's request for
lower, and a level owed once traffic clears. A safety alert's resolution and
"unable due traffic" keep their plain form: the alert is not the place to
talk about the arrival.

Tests: `TestUnderICAOAJetBelowFL150IsSlowedToTwoTwoZeroKnots`,
`TestResumingOnAnArrivalIsSaidTheStatesWay` (FAA, Germany, Canada), and
`TestUnderICAOTheDescentOnASTARSaysWhatOfItStands`. The two vector-off tests
now assert the restated level.

### A55, the open items closed

Three of the items first left open were closed in the same pull request.

**A climbing aircraft is nobody's leader.** Who is an arrival was inferred
from the radar alone, so a departure turning crosswind could be counted as
one ahead. The shared level record (`contract.Levels`) settles it for every
participant: an aircraft assigned a level more than 500 feet above it, or
assigned one by Departure, is climbing and is left out of the sequence
(`Module.sequenceLeader`). A non-participant has no record and is still
judged by the radar.

**A propeller aircraft is slowed at its own floors.** It was never slowed.
The one slowed is always the one behind, so slowing a propeller aircraft
opens the gap ahead of it and closes none. The floors:

| | FAA (5-7-3) | Canada (RAC 9.7.3) | UK (CAP 493 1.12 2.4) | ICAO | Here |
|---|---|---|---|---|---|
| Outside 20 miles | 200 | 210, every aircraft | 200 below FL 150 | none published | 200, Canada 210 |
| Inside 20 miles | 150 | 120 | 150–180 | none published | 160 |
| With the clearance | | | | | 150 to five miles |

One already slower than the step is told nothing, which is most of them on
most approaches. Canada's 210 is its one floor for every aircraft 20 NM or
more out, with a slower one asked only to match the aircraft ahead.

**The UK was read.** CAP 493 Edition 12 (31 October 2025) and CAP 413
Edition 24 (1 July 2026), taken from the CAA's PDFs:
- Below FL 150 an arrival is "not … allocated a speed of less than 210 kt
  (200 kt for propeller aircraft) unless within 20 track nautical miles of
  the runway threshold, at which point the speed may be reduced to between
  150 and 180 kt" (CAP 493 Section 1 Chapter 12 2.4). So the UK is not ICAO's
  220: a jet is slowed to 210 below FL 150, then 180 and 170.
- No speed control after 4 NM from the threshold (2.5). The five miles here
  ends before it.
- Multiples of 10 kt below FL 280 (1.3), and pilots "shall be advised when a
  speed control restriction is no longer required" (1.1).
- CAP 413 says the unit: "reduce speed to 210 knots" (6.24). It has no
  "resume normal speed" or "resume published speed"; the release it
  publishes is "no ATC speed restriction" (6.3), and cancelling a speed
  leaves the airspace's own limits in force (the note after 6.5). So the UK
  now says "no ATC speed restriction".
- CAP 413 has no "descend via STAR" phrasing, so the UK keeps the plain
  "descend to (level) feet".

Tests: `TestATurbopropBehindAnArrivalIsSlowedAtItsOwnFloor`,
`TestATurbopropAlreadySlowIsNotSlowed`,
`TestTheUKSlowsAJetToTwoOneZeroKnotsBelowFL150`,
`TestAClimbingDepartureIsNobodysLeader`.

**Open.**
- A non-participant has no level record, so a departure that is not a
  participant is still judged by the radar alone.
- NAV CANADA's ATC MANOPS is not public and was not read. The TC AIM does
  not say whether a vector cancels an arrival's speeds in Canada, or how
  close to the runway a speed may be held. The FAA's answers are used: the
  vector cancels them, and no speed is held inside five miles.
- CAP 413 says nothing on what vectoring off a STAR does to its
  restrictions. Doc 4444 6.5.2.4.5 is used: the level is restated.
- ICAO 4.6.3.3 asks the crew's concurrence before slowing a turbojet below
  250 knots during its initial descent from cruise. This position slows an
  aircraft below 250 only below FL 150, which is past that initial descent.

## A56 — a repeated readback answered "say again"

Out of Ottawa on 20 November 2026 Departure went round a loop with AC42: a
readback accepted in silence, the same readback again answered "say again",
and again (Departure P54). Approach had the same branch. With no approach
clearance yet, a readback of an altitude or vector that had already been read
back found nothing outstanding and was answered "say again", which asks for
the readback a third time.

A pilot reading back what they already read back is asking whether it was
heard. It is now checked against the assignment (`repeatedReadback`).
After the approach clearance, a readback of the clearance is still a report
(A36).

The rule, the same as Departure's (P54 in `docs/departure.md`):
- **Correct:** "readback correct", an advisory that wants no readback, so
  the exchange ends.
- **A different value:** a correction, waiting for its own readback.
- **Only something left out:** silence. The whole of it already came back.
- **The check can't say:** silence. Asking a third time is not an answer.

Tests (`repeated_readback_test.go`).

## A57 — Montreal: three small turns in twenty seconds before the base

Into Montreal on 22 November 2026 (`2026-11-23-015818-7a90cf`) ACA4096, an
A319, was vectored onto a right downwind for the ILS 24R at 3,000 feet with
"turn left heading zero six zero". The pilot flew 060 exactly, in still air
(the telemetry reports wind 0/0), and the downwind came out 4.8 miles beside
final rather than the planned 4: a heading rounded to five degrees and given
twenty miles earlier lands about that far off. Three miles before the turn-in
point:

| Time | Said | Where (out / beside) |
|---|---|---|
| 02:20:12 | turn right heading 075 | 13.1 / 4.8 |
| 02:20:18 | turn right heading 080 | still flying 046 true |
| 02:20:24 | turn right heading 085 | |
| 02:20:32 | turn right heading 145 (base) | 14.5 |

The downwind was kept on the bearing to the turn-in point (15.5 miles out,
4 beside), corrected whenever the heading was more than fifteen degrees off
it. A bearing to a point swings faster the closer the point is: 0.8 mile wide
is fifteen degrees at three miles, twenty-two at two, twenty-eight at one and
a half. And each new heading was judged against the heading the aircraft was
still turning from. `settling` lets a heading within twenty degrees of the
one assigned count as flown, so a fifteen-degree correction was never
settling, and every readback was followed by another correction until the
three corrections were spent.

A controller keeps a downwind on its line, not on a point, and says nothing
about a few tenths of a mile before the base, which is flown square to final
from wherever the downwind ends. Now (`towardGate`):
- **The line, not the point.** A downwind is corrected only when the heading
  it is flying would arrive abeam the turn-in point more than 1.5 miles off
  the downwind line (`downwindMiss`).
- **Nothing in the last five miles.** Inside five miles of the turn-in point
  the next instruction is the base.
- **A heading just given is judged by where it goes.** For the turning window
  after a heading was assigned, that heading is what is projected, not the
  one the aircraft is turning from (`flownHeading`).
- **Not on the downwind yet.** An aircraft still more than sixty degrees off
  the downwind direction keeps the old rule: a new heading once it is fifteen
  degrees off the way to the point.

Miami's A15 (a mile off the centreline instead of four) is still corrected.

Tests (`montreal_test.go`): the 4.8-mile downwind flown to one heading, the
base; a correction not corrected again while the aircraft turns to it.

## A58 — Montreal: a departure taken for the arrival ahead, and "resume normal speed" forty seconds later

On the same downwind, ACA4096 heard "reduce speed to two one zero" at
02:19:00 and "resume normal speed" at 02:19:40. Nobody was landing ahead of
it. The aircraft it was slowed for was AC1978, an AI A319 that left Montreal
at 02:16 and climbed out at 2,000 feet a minute. At 02:18:58 it was at 5,659
feet, 16.7 miles out and 1.5 beside the extended centreline, flying away.

`arriving` took it for an arrival on a downwind: anything flying the
reciprocal of final 1.5 to 8 miles beside it. Measured by a downwind turning
in at the gate, it had 24 flying miles to go to ACA4096's 29, so it was 4.7
miles ahead, and ACA4096 was slowed. It kept flying away. Forty seconds
later its flying miles were more than ACA4096's, nobody was ahead, and the
speed was ended. The thirty-mile `resumeNM` hysteresis exists so a speed is
not given and taken back, but a leader leaving the picture bypassed it. At
02:20:50 PB852, a DH8D climbing through 9,700 feet, was taken for an arrival
on the same rule; it was never close enough ahead to matter.

The levels record (`sequenceLeader`) excludes only participants a position
assigned a climb. AI traffic has no assigned level, and the radar track
carried no climb rate, although every client already reports
`vertical_speed_fpm` for every traffic target.

Now:
- **The climb rate is on the track.** Surveillance carries
  `vertical_speed_fpm` into `contract.Track.VerticalSpeedFpm`, own and
  observed (`TestClimbRatesReachTheStoredPicture`). A target climbing at 500
  feet a minute or more is departing or going round, and is nobody's
  arrival ahead.
- **A downwind is flown beside final.** One flying away less than 2.5 miles
  beside the extended centreline is not on a downwind.
- **A speed stands two minutes.** A speed given for the sequence is not
  ended until it has stood that long, whatever the picture says (FAA JO
  7110.65 5-7-1: avoid adjustments that alternately slow and speed an
  aircraft up). `State.SpeedAt` records when it was given.

Not a finding: with nobody ahead, no speed is given on final, which is
A55's design ("an arrival with nobody ahead in the sequence is given no speed
at all"). "Maintain one seven zero until five mile final" comes only with an
arrival within fifteen flying miles ahead.

Tests (`montreal_test.go`): a climbing departure and one flying away on the
centreline are not the arrival ahead; a sequence speed is not ended at forty
seconds and is at two minutes forty.

## A59 — a part-way descent given at the aircraft

Checked after Center C89 (ACA252 into Punta Cana, 24 November 2026), where
Center gave a descending arrival a level it had already gone through. Approach
has no weather-deviation request and no altitude check, so the rest of C89
cannot happen here. Its part-way level could, though. `clearLevel` gave the
separated level nearest the one wanted, up to anything below the aircraft.
Descending through 4,300 with traffic at 2,800, that was "descend and maintain
four thousand", which the aircraft is through before it hears it. A part-way
level now has to be at least 1,000 feet beyond the aircraft
(`partWayMarginFt`). Inside that, the descent is owed and given when the
traffic is clear (A19's path). As in Departure P55, the margin is a distance and
not a rate, because the console has no vertical rate.

Test: `TestAPartWayLevelTheAircraftIsAlmostAtIsNotGiven` (`step_down_test.go`).

## A60 — an arrival past the downwind sent back in, then out, then in

Into Punta Cana on 24 November 2026, Santo Domingo Center handed ACA252 to
Punta Cana Approach off the POKE2B. It started vectors twenty-one miles out
along the extended final and thirteen north of it, converging at 33°, at
10,800 feet. Approach said "turn right heading one five zero, maintain three
thousand eight hundred feet, vectors VOR DME runway zero niner approach". A
minute and a half later it said "turn right heading two niner zero", a 140°
turn back out.

- **Sent in toward the downwind.** `downwindHeading` aims at the point the
  downwind turns in at, twelve miles out and four beside final. For an
  aircraft already further out than that point, the heading points back in
  toward the field. It cut the track miles the aircraft needed to come down
  in. It made the aircraft "positioned" eight miles beside final while still
  too high, and that earned the extension back out. An aircraft past the
  downwind (`pastDownwind`) is now given a base, square to final. It is first
  sent out on its own side only where a base from there cannot come down to
  the join altitude and an extension has the room to make up the difference
  (`extendFirst`).
- **Extension, base, extension.** Simulated from the same geometry, the
  aircraft was extended at 22 miles, found at the last base a mile later,
  turned in again too high, and extended again every thirty seconds. It was
  cleared at four thousand feet twenty-seven miles out. An extension that
  cannot lose the excess before the last base (`extensionCovers`: out and back
  at 300 feet a mile) is now not given, and the three-sixty takes the height
  instead.

The geometry was reproduced on the CYOW 08R fixture, with the aircraft flown
on what it was told (`flyVectors`). From where ACA252 started vectors it now
hears "turn right heading one seven five", then "make left three-sixty",
then a short extension and the turn in.

Not done: `tooHigh` judges the altitude now against the glidepath at the
join, and gives no credit for the descent on the way there. That is why a
three-sixty at 10,000 feet is still followed by a short extension. It is a
change to every turn-in, and is left for its own pass.

Tests: `TestAnArrivalPastTheDownwindIsGivenABaseNotSentIn`,
`TestNoExtensionWithoutTheRoomToComeDownIn` (`past_downwind_test.go`).

## A61 — Minneapolis: a visual nobody pointed out, and a clearance never sent

Minneapolis, 24 November 2026, 19:20–19:43Z. BSC24 (B463, telemetry callsign
N956OV), on the TORGY4 into KMSP landing 17 in visual conditions, working
Minneapolis Approach on 119.3. Flight `fd1deb9b2529b195`, recordings
`~/atc-flights/2026-11-24-183720-fd1deb` and `2026-11-24-193654-fd1deb`.

- **19:24:54** "Turn left heading zero three zero, maintain four thousand,
  vector for visual approach runway one seven". The pilot never reported the
  field, and was never told where it was.
- **19:34:08** "Turn right heading one four zero, maintain four thousand until
  established on the localizer, cleared localizer runway one seven approach".
  The pilot had been told to expect the visual and was cleared for the
  localizer with nothing between. A52 left this deliberately: "a pilot who
  never reports the field is still cleared for that at the turn-on".
- **19:40:11** (second session, nine miles north) The pilot pressed "field in
  sight", and Approach decided "cleared visual approach runway one seven".
  It was never sent. The telemetry had stopped from 19:40:01 to 19:40:18. The
  delivery worker judged the aircraft not on 119.3, because its last report was
  more than ten seconds old. The press it was answering had been made on
  119.3, with the cockpit's own radio reading, a twentieth of a second
  earlier. The worker logged the drop and told nobody. Approach re-armed
  "clearance not yet heard" every twenty seconds until the aircraft had
  landed. The handoff to Tower waits for the clearance's readback, so it never
  came.

What the order says (JO 7110.65BB, as quoted in A52):

- 7-4-3: the visual is cleared when the pilot reports the airport in sight.
  The controller helps them find it by clock position and distance.
- 4-7-10: the approach to expect is this position's to say, so a change in it
  is said.

**Fixed.**

- On vectors for the visual, a pilot who has not reported the field is told
  where it is, once, within 20 NM: "Minneapolis Saint Paul Intl, twelve
  o'clock, one two miles, report it in sight" (`pointOutField`).
- Still without the field at the base turn, the base carries the change:
  "expect localizer runway one seven approach, turn right heading zero eight
  zero". An arrival whose vectors began on a base is told on its own, half a
  minute after the point-out. Only where neither happened before the turn-on
  (the field more than 20 NM away until then) does the change preface the
  clearance itself.
- A visual clearance that never reached the cockpit is withdrawn as before.
  The pilot's report of the field stands, so the clearance is said again, at
  most twice (`resayVisual`).
- A clearance the cockpit has said nothing about a minute after it was decided
  is taken never to have played (`unheard`), so a lost result no longer leaves
  it waiting for ever.
- Outside this package, with the user's agreement: `internal/transmission`
  now reports a transmission it would not send to the role as a failed
  delivery (`aircraft_not_listening_on_frequency`). Every role already
  withdraws on that and says nothing. `flight.Record.Addressable` counts the
  pilot's own call, using the radio the cockpit read at the button
  (`KeyedHz`, `KeyedAt`), for as long as no newer telemetry says otherwise.

**Recorded, not fixed.** In the second session Approach gave five safety
alerts with "climb immediately" to an arrival inside ten miles. The tracks
were traffic at and around KMSP: a B753 at 800 feet, a C172 and a P28A in
the pattern, a CRJ2 at 2,900. They were alerted on vertical and lateral
geometry alone, without regard to Tower's traffic, departures or visual
separation (7-2-1). Which traffic this position should alert an arrival
about near the field is its own pass.

Tests: `TestAPilotWhoNeverSeesTheFieldIsShownItThenToldOfTheChange`,
`TestAPilotWhoReportsTheFieldIsNotPointedAtIt`,
`TestAVisualClearanceThatNeverReachedTheCockpitIsSaidAgain`,
`TestAVisualClearanceIsSaidAgainOnlyTwice`,
`TestAClearanceNothingIsEverHeardAboutIsTakenBack` (`visual_flow_test.go`);
`TestAPilotsOwnCallMakesThemAddressableOnItsChannel`,
`TestTheNewestKeyedRadioIsKept` (`internal/flight`);
`TestPilotWhoLeftTheFrequencyIsNotAnswered` (`internal/transmission`).

## A62 — Kennedy: eighteen safety alerts in twenty-five minutes, and no altimeter

> **Superseded in part, 26 November 2026.** The 1.5 NM / 500 ft minimum below,
> for an aircraft whose route the facility does not control, is deleted: there
> are no non-participants (`docs/architecture/traffic.md`). Every aircraft near
> a pilot is another pilot or one the console flies, so the injected traffic
> behind these alerts is no longer on the picture, and every pair gets the
> terminal minima. The planned stop short of traffic a minute or two away, and
> the altimeter, stand.

Kennedy, 25 November 2026, 19:30–19:56Z. BSC16 was inbound for the ILS 31L
and worked by New York Approach from 16,600 feet to the handoff to Tower.
Recording: `2026-11-25-155945-fd1deb`.

Approach issued eighteen safety alerts (`approach.safety_alert`). Every one
was about an aircraft no pilot here was flying: Kennedy's own arrivals and
departures, mostly level at 250 knots, ten to twenty miles out. With them it
assigned eighteen levels: 3,000, 15,000, 3,000, 10,000, 3,000, 7,000, 9,000,
6,000, 8,000, 3,000, 8,000, 3,000, 4,000, 3,000, 4,000, 3,000, 4,000, 3,000.
The pilot read back a climb to eight thousand at 19:39:10 and was told to
descend to three thousand six seconds later. Eight of the alerts carried no
level at all ("traffic alert, one
o'clock, one one miles, five thousand, CRJ7"), because Approach resolves only
upward.

The alerts' own events state the geometry. Seventeen of the eighteen predicted
the two aircraft at their closest 2.2 to 3.0 miles apart: just inside the
three-mile terminal minimum. The eighteenth, at 19:49:28, was an A332 level at
3,991 feet with BSC16 level at 2,907 and assigned three thousand. That is
1,084 feet of vertical separation, but 991 feet between the level assigned and
the traffic's reported altitude.

**What was wrong.**

- **The wrong minimum.** Five miles, three miles and a thousand feet are the
  minima between two IFR aircraft a facility is separating, both of them on
  its clearances. A non-participant is on nobody's clearance here. Its route
  is somebody else's, and the only side of the pair this position can move is
  its own. Holding the sim pilot three miles from every one of Kennedy's
  arrivals makes them give way to the whole of New York. The order has a
  minimum for exactly this pair in the airspace this position works. In Class
  B, an IFR aircraft and one whose route the facility does not control are
  kept a mile and a half or five hundred feet apart (FAA JO 7110.65 7-9-4).
- **Everything inside two minutes was an alert.** 2-1-6's safety alert is for
  an aircraft the controller sees in unsafe proximity, and it interrupts
  everything. A controller seeing a conflict two minutes away does what they
  do with any level that is not separated. They stop the descent short of the
  traffic, say why, and give the rest when it is clear (5-5-4). "Traffic
  alert, advise you descend and maintain one five thousand immediately" was
  said about a B712 four miles away and 3,100 feet below.
- **A level reversed for every new target.** Each new track was its own
  encounter, so each one gave a resolution and took the owed level back once
  it passed, and the next one took it away again.
- **No altimeter, ever.** BSC16 was descended from 16,600 feet, vectored and
  cleared for the ILS without hearing one. Approach issues the altimeter on
  initial contact or as soon as possible after (FAA JO 7110.65 2-7-1, 4-7-10).
  Under ICAO it is the QNH with the first clearance to an altitude (Doc 4444
  6.5.2, CAP 413).

**Fixed.**

- A non-participant is kept 1.5 NM or 500 feet away (`lossOfProximity`). Where
  it is within ten miles it is still projected on the turns it might make
  (A51). Participants keep 3 NM and 1,000 feet, projected along their tracks,
  as before. This covers the levels given as well as the alerts, so a descent
  is no longer refused because of an arrival two miles away and seven hundred
  feet below.
- A non-participant's projection no longer takes the moment of passing for
  two aircraft moving apart. Descending through its level head-on, the gap
  grows after the crossing. The old test exempted any growing gap, and at the
  tighter minimum that hid a pass of 0.3 miles and 333 feet.
- A safety alert ("traffic alert … immediately", with a resolution where there
  is one) is only for a loss predicted inside a minute (`imminentHorizon`).
  A loss one to two minutes away is planned around (`plannedStop`):
  - Climbing or descending, the level stops short of the traffic, said as an
    ordinary instruction with the traffic it is for: "traffic, one two
    o'clock, one zero miles, four thousand, B738, descend and maintain five
    thousand, expect lower". The rest is owed, as before.
  - Level, or with nothing short of the traffic separated, the traffic is
    called once.
  - Neither reverses the aircraft through the level it is at. Only an alert
    does that.

  An encounter worked that way may still be alerted once, if it comes inside
  a minute (`UrgentTracks`).
- The altimeter is the field's own observation, in the unit it reported in
  (`altimeter.go`). Under the FAA and in Canada it goes with the
  identification ("radar contact, four niner miles northwest of John F
  Kennedy Intl, altimeter three zero one two"), and is not part of what is read
  back. Under ICAO and in the UK it is the QNH with the descent to an altitude,
  which is read back (Doc 4444 4.5.7.5.1). Where there was no fresh
  observation at the identification, it is given on its own the first time
  there is one, on a tick with nothing more pressing. It is given once.

- A clock position is the hour: "twelve o'clock", never "one two o'clock"
  (2-1-21). Approach, Departure and Center each say it from their own
  catalogue at the user's request: "a las doce" and "a la una" in Spanish,
  "à douze heures" and "à une heure" in French.

**Replayed.** `make replay` of the recording through this branch: five "traffic
alert"s where the flight had eighteen, and seven levels from Approach where it
had eighteen. The five that remain are real proximity: an E190 two hundred
feet below at five miles, a B739 at the same altitude two miles away. The
replay feeds back the recorded readbacks and track, so the pilot never flies
the new instructions. It counts what the position says, not what follows.

Tests: `kennedy_internal_test.go` replays nine of the recorded moments. None
is a loss inside a minute at the new minimum, and the two level ones are no
loss at all. `TestDescendingThroughTrafficIsStillALoss` covers the crossing.
`planned_stop_test.go` covers the stop short and the single traffic call.
`altimeter_test.go` covers the FAA altimeter, the ICAO QNH and the later
altimeter.

Three existing tests moved, each because its geometry was inside 3 NM and
1,000 feet but outside 1.5 NM and 500 feet:

- `TestTheIdentificationDescentStopsAboveTraffic`: its DH8D is now a mile
  ahead, not two.
- `TestAClearedAircraftIsPredictedAlongItsFinal`: its closing A321 is a mile
  beside the final and 400 feet below, not 1.5 miles and 800 feet. Fourteen
  miles away it is now traffic called, not an alert.
- `TestAfterAnAlertTheSeparatedPartOfTheDescentIsGiven`: the step-down level
  is five hundred feet over the traffic, not a thousand.

`clock_internal_test.go` covers the hour in all three languages. Expectations
in the three roles' tests changed from "one two o'clock" to "twelve o'clock".

The A51 test, a level refused into a B738 that might turn, passes unchanged.

**Open.**

- Departure and Center still hold non-participants to the IFR minima and alert
  at two minutes. The evidence is one role deep, so they were not changed.
  Center's five miles at cruise levels, with fewer non-participants, is the
  smaller problem. Departure out of a busy field will show the same thing.
- A61's five alerts near KMSP, about pattern traffic and a B753 at 800 feet,
  are fewer now but not decided. Traffic Tower is working near the field is
  Tower's, and whether this position should say anything about it is still
  its own pass.
- The altimeter is not repeated when it changes after it was given, and is
  not left out when the pilot reports the ATIS. Approach does not track the
  ATIS letter.
- 500 feet from traffic is a TCAS traffic advisory in many geometries. That
  is legal and normal into New York, but a pilot will hear "traffic, traffic"
  more often than a resolution advisory.

## A63 — Kennedy: told to expect the visual, cleared for the ILS

Kennedy, 25 November 2026, the same flight as A62. BSC16 was identified with
"expect visual approach runway three one left, report John F Kennedy Intl in
sight" at 19:30, and Center's "expect visual" was Approach's own answer on the
landline. At 19:39 the field was pointed out ("one o'clock, two zero miles,
report it in sight"). The pilot never reported it. At 19:53 the next mention of
any other approach was "expect ILS runway three one left approach, turn left
heading three four zero, maintain three thousand until established on the
localizer, cleared ILS runway three one left approach".

Changing to the ILS was right. 7-4-3 clears a visual only when the pilot has
the field, or the aircraft to follow, in sight, and nothing else here can stand
in for that. Traffic had nothing to do with it. What was wrong is how a pilot
gets to a visual at all, and what happens around the change.

**What was wrong.**

- **The field was the only way in.** At a busy field the arrival ahead is in
  the pilot's windscreen long before the runway is. A controller calls it as
  the traffic to follow and "report it in sight", then "follow the A320,
  cleared visual approach runway three one left" (FAA JO 7110.65 7-4-3 b),
  with "caution wake turbulence" behind a heavy (2-1-20). Here "traffic in
  sight" was answered "roger" and nothing else, and APP-VISUAL-004 was marked
  not built because a fused track carries no intention.
- **The change was said with the clearance.** A61 put "expect ILS" on the base
  turn, or on its own thirty seconds after the field was pointed out to an
  aircraft already on its base. BSC16 was turned in without a base, so the
  only place left was in front of the clearance. Fourteen minutes passed
  between pointing out the field and the ILS. The recording was pruned by the
  keep-five rule before this was written, so why the base was skipped is not
  established.
- **A field in sight after the ILS clearance repeated the ILS clearance.**
  `visual` answered any report for the runway already cleared by saying the
  standing clearance again and arming its readback. For an aircraft
  established on the localizer that is a whole clearance to read back again.
  For one still on the intercept heading it threw away a visual the pilot
  could fly.
- **A field in sight far out was cleared at once.** Thirty miles out on
  vectors, a visual clearance ends the vectors (`approachCleared` drops
  `Vectoring`) and leaves the aircraft navigating itself through the rest of
  the sequence.

Tower is not part of this. It never clears an approach. Approach clears it,
and Tower already knows a visual has no published missed approach.

**Fixed.**

- **The traffic to follow** (`pointOutLeader`). An arrival vectored for the
  visual, with the field already pointed out and not reported, has the
  arrival ahead called once. That is the sequence leader (`sequenceLeader`,
  which already excludes anything climbing or assigned by Departure), within
  twelve miles: "traffic to follow, eleven o'clock, six miles, two thousand
  two hundred, B77W, report it in sight." It is called before the field is
  given up on, and the three-minute wait below counts from it. The menu
  offers "Traffic in sight" once it has been called.
- **Following it** (`leaderInSight`). "Traffic in sight" with that arrival
  still in the picture is cleared to follow it, against the same weather
  check as the field: "follow the B77W, cleared visual approach runway zero
  eight right, caution wake turbulence." `Clearance.Following` records the
  type. The caution is said behind a heavy or a super, except to a super.
  Traffic in sight with nothing called is still "roger".
- **The change of approach is said on its own**:
  - thirty seconds after the field (or the traffic) was pointed out, to an
    aircraft on its base or already headed in toward final without one;
  - three minutes after, wherever the aircraft is (`expectGiveUp`).

  The fallback in front of the clearance stays for an aircraft turned in
  sooner than either.
- **Field in sight while cleared for the instrument approach**:
  - Established on its final, the clearance stands and the answer is
    "roger".
  - Not yet established, in VFR, it is cleared for the visual instead.
  - Below VFR it is "roger".

  A standing visual is still said again, as before.
- **Field in sight more than twenty miles out on vectors** is "roger, expect
  visual approach runway …". The report is kept (`FieldInSight`), and the
  visual is cleared on the first tick inside twenty miles
  (`clearVisualWhenClose`). Not on vectors, it is cleared at once, as before.

**Never into bad weather.** Every visual still goes through 7-4-3's check:
a ceiling of 1,000 feet and three statute miles. A pilot who asks is
refused with the field's weather, and with no report at all is cleared with
"weather not available", as 7-4-3 allows. The three visuals this position now
starts itself need a fresh report saying VFR (`reportedVisual`):
- the ILS is not traded for a visual, and the answer is "roger";
- no traffic to follow is called;
- a field reported far out is not cleared once the aircraft is close, and the
  vectors carry on to the ILS. Without the check, a refusal would have been
  said again on every tick.

**Tests.** `visual_follow_test.go`:

- the arrival ahead called and the visual cleared behind it, with the wake
  caution;
- traffic in sight with nothing called;
- the field in sight on the localizer, and before it;
- the field reported thirty miles out and cleared at fifteen;
- the instrument approach to expect, said on its own three minutes after the
  field was pointed out;
- in weather that went below VFR or was never reported: the ILS kept, no
  traffic to follow, and no visual for the far-out report.

A61's tests pass unchanged.

**Open.**

- **The wake caution is not wired.** `Dependencies.Wake` is new and
  optional. Giving it `contract.WakeCategories` in production is a line in
  `internal/atc/roles`, which is outside this package, so it is left for the
  user to decide. Until it is wired no caution is said.
- **Center's "expect visual" is not withdrawn when Approach changes to the
  ILS.** By then the aircraft is Approach's, and the change is said there.
- **Spacing behind the aircraft being followed.** After the visual clearance
  the pilot keeps their own spacing, and this position stops assigning
  speeds, as it does for any visual.

## A64 — vectors for the visual after the weather went down

**What was wrong.** Whether an arrival is vectored for the visual is decided
once, when the vectors begin, from the field's weather then. A63 made every
visual this position starts itself wait for a fresh VFR report, but the
point-out before it did not: with the field gone below VFR the pilot could
still be told "airport, one o'clock, eight miles, report it in sight", and an
aircraft already pointed out waited the full three minutes before hearing the
ILS to expect. No visual was cleared either way, because the clearance is
checked, but the pilot was asked to look for a visual that was not there and
was told about the instrument approach late.

**What changed.** `pointOutField` reads the field's report on every sweep
while the aircraft is on vectors for the visual:
- if a fresh report says the field is below VFR, the instrument approach to
  expect is said at once, once, whether or not the field was pointed out yet
  (FAA JO 7110.65 4-7-10, 7-4-3);
- the field is pointed out only on a fresh report saying VFR. On a report gone
  stale nothing is pointed out and the vectors carry on to the ILS.

**Tests.** `visual_follow_test.go`: the field going below VFR after the
point-out is the ILS to expect on the next sweep, and below VFR before it is
never pointed out. Both fail with the change taken out.

## A65 — Toronto: a base from two miles beside final, through the localizer

Into Toronto on 26 November 2026 (#1052) ACA252 was vectored for the ILS 05
from forty-six miles northeast, beyond the far end of the runway, onto a right
downwind: "fly heading two four zero" at 13,300 feet, "fly heading two three
five", "turn left heading two three zero" at 4,900, then the base, "turn right
heading three two five", at 3,000, and forty-two seconds later "turn right
heading zero three zero ... cleared ILS runway zero five approach". The
recording was lost to the AI flights rotating the last five sessions out
(#1064), so the geometry comes from the dashboard screenshot, scaled on
DULPA–KERPU (5.3 miles): the downwind ran 2.0 to 2.3 miles beside final, not
the planned four, the base began about 13.7 miles out, and the aircraft went
about a mile through the localizer to the northwest.

**What was wrong.** The downwind is planned four miles beside final, but a
downwind already flying is corrected only when it is headed more than a mile
and a half off its line, and not at all in its last five miles (A57). The
base was then given square to final from wherever the downwind ended, with
nothing asking whether there was room to turn. A turn from a downwind onto
a thirty-degree intercept is 150 degrees of heading. At 250 knots and
twenty-five degrees of bank the radius is about two miles, and the turn moves
the aircraft about three and a half miles across. From two miles it cannot
be done. The turn in is judged with the turn's own geometry (A48), but by
then the base had already used up the room.

Flown in simulation with an airliner's turn and an eight-second response, with
a wind across final carrying the downwind in (the controller works from the
heading and cannot see drift), the base from 2.6 to 3.4 miles went 0.8 to 1.6
miles through final. In still air a four-mile downwind joins within 0.2.

**What changed.** A base is given only where the turn onto the intercept,
flown in one piece from where the aircraft is at its groundspeed after the
seconds it takes to hear it, still leaves it at least half a mile short of
final (`roomForBase`). Inside that, the downwind is widened first: the
reciprocal of final turned twenty degrees out on the aircraft's own side, as
an extension is. The base follows once the turn has the room, or at the last
base (`lastBaseNM`) whatever the room. In the same simulation the worst
case is now 0.8 miles through, at a thirty-knot crosswind.

**Not done, and asked rather than decided:**
- **Speed** (#1111): decided and done in A66.
- **Wind** (#1112): decided and done in A67. The aircraft reports its wind (`Cockpit.WindDirectionDeg`,
  `WindSpeedKts`). The downwind projections (`downwindMiss`, `rolledOut`)
  still project the heading, not the track over the ground.

Tests (`base_room_test.go`): the Toronto geometry flown from thirty miles
beyond the field in still air and at 15, 20 and 30 knots across, never more
than a mile through final; a downwind two miles beside final at 250 knots is
widened, and one four miles beside at 210 is given its base. The crosswind
cases and the widening fail with the change taken out.

## A66 — slowed for the turn, not only for the one ahead (#1111)

**What was wrong.** A55 slows an arrival only for an arrival ahead of it in the
sequence, and A58 ends that speed once nobody is ahead and the speed has stood
two minutes. Into Toronto ACA252 was slowed to 210 at 10,000 feet for an
arrival ahead. It heard "resume normal speed" at 5,000 feet on the downwind
once that arrival had pulled away, and turned its base and final at about 250
knots (A65). At 250 knots and twenty-five degrees of bank, the 150° turn from
a downwind onto the intercept moves an airliner about 3.6 miles across. At
210 it is about 2.6. The downwind is flown four miles beside final.

**Decided** (#1111, option 2): a controller slows an arrival on the downwind
for the turn, whether or not anybody is ahead, and does not end the speed on
the downwind.

**What changed.**
- **The speed for the turn** (`turnSpeed`). On vectors, before the base, on
  a downwind, at or below the altitude where a jet may be slowed below 250
  (5-7-3; FL 150 under ICAO and the UK), an arrival whose groundspeed makes
  the turn move it more than the downwind leaves room for (`tooFastToTurn`:
  across plus `baseMarginNM` beyond `downwindOffsetNM`) is given the
  sequence's downwind speed: 210 for a jet under the FAA and in Canada, 220
  under ICAO, 200 for a propeller. A type with no published engine class is
  slowed as a jet. One already that slow by its airspeed is not told.
- **Not ended on vectors.** A speed this position assigned is not ended
  while the arrival is on vectors. The approach clearance ends it, as before
  (5-7-1, A55's table), or restates the final speed when somebody is close
  ahead.
- **"Reduce" or "maintain" without an airspeed.** With no indicated airspeed
  reported, the groundspeed decides whether a speed is a reduction or a
  speed to keep.

A65's widening stays as the backstop where the speed is not enough: a
tailwind on the downwind, or a pilot slow to slow down.

In the Toronto simulation (`base_room_test.go`) the 250-knot arrivals now
hear "reduce speed to two one zero" at 10,000 feet. The worst case goes 0.42
miles through final at a twenty-knot crosswind, against 0.78 with A65 alone.

Tests (`downwind_speed_test.go`): a downwind at 250 knots and 5,000 feet with
nobody ahead is slowed to 210; one at 210 is not; one at 12,000 feet is not;
the speed for the turn stands for nine minutes on the downwind. Changed:
`TestASequenceSpeedIsNotEndedTheMomentItWasGiven` now holds the speed on
vectors after two minutes as well (A58's two-minute rule still governs a
speed given before vectors); `TestAnArrivalPastTheDownwindIsGivenABaseNotSentIn`
allows the sixth transmission, the speed at 320 knots.

## A67 — vectored by the track over the ground, not the nose (#1112)

**What was wrong.** Every projection Approach made flew the aircraft along its
heading: where a downwind arrives at the turn-in point (`downwindMiss`), the
heading toward that point (`downwindHeading`), and where a turn rolls out
(`rolledOut`, `turnedToward`). A wind across final carries an aircraft
sideways, and nothing here could see it. The client sends a heading and no
track. Surveillance copied each pilot's heading into the track it shows other
roles. In the Toronto simulation (A65), a crosswind toward final carried the
downwind in. It was corrected two or three times and still ran 2.6 to 3.4
miles beside final. At thirty knots it crossed to the other side of final and
was flown as a downwind there.

**Decided** (#1112: "do what real ATC does"; ownship only, from the options
offered). A radar controller reads the track the radar derives from
successive returns and gives headings with the drift taken off.

**What changed.**
- **The ownship's track** (`internal/redis/flight.go`, the script that
  already fences each report). From where the aircraft was a sweep ago to
  where it is now, a sweep being at least four seconds, the time of a
  terminal radar's rotation. It carries no track after thirty seconds without
  a report, or where the aircraft moved less than 0.01 miles in a sweep. It
  reaches every controller as `contract.AircraftState.GroundTrackDeg` and
  `GroundTrackKnown`. These are additive fields; nothing changes on the wire.
- **Approach projects with the drift.** `drift` is the track at the
  groundspeed less the heading at the same speed, which takes the groundspeed
  for the airspeed. That is close enough for the few degrees a wind sets an
  airliner. `downwindMiss`, `rolledOut` and `turnedToward` carry the aircraft
  with it.
- **Headings make good a track.** `downwindHeading`, which starts the
  vectors, corrects a downwind and sends a missed approach round, gives the
  bearing less the drift angle (A87 replaced this with the wind).
- Where the radar has no track, everything is as before.

Traffic tracks are unchanged: surveillance still shows each pilot's heading
as the track (#1116).

In the Toronto simulation with the radar track, at fifteen to forty knots
across, the downwind stays on its own side and the worst case goes 0.25 miles
through final. Without it, at fifteen to thirty knots, the worst was 0.42 and
the thirty-knot downwind crossed final.

Tests:
- `internal/flight/track_test.go`, against Redis: an aircraft heading west and
  drifting south has a track south of west once a sweep has passed. A gap
  loses the track, and an aircraft standing still has none.
- `drift_test.go`: an aircraft set ten degrees left by the wind is given a
  heading ten degrees further right. A downwind on its line by heading but
  carried in by the wind is corrected outward, and without the track it is
  not. Both fail with the change taken out.
- `base_room_test.go` flies the crosswind cases with the track as well.

## A68 — a visual handed to Tower on the way to its final

Into Santa Ana (KSNA) on 28 November 2026 Approach vectored SKW3911 north
for the visual to 20R and cleared it from seventeen miles west-southwest,
field in sight. The AI pilot turned for its join point eight miles out on the
final, heading 061 true, which took it across the north side of the field. At
03:29:14 it was ten miles west of the field, short of the threshold and nine
miles off the extended centreline, and Approach handed it to Tower. Tower
cleared it to land from nine miles out (T47).

An instrument approach was already handed over only once the aircraft was
established on it, after the Vancouver finding. A visual is published
nowhere, so `clearedFinal` drew nothing for it, and the only test left was
ten miles from the field.

Now a visual is handed over on the runway's own final (`visualFinal`, the
extended centreline of the runway it was cleared to) once the aircraft is on
it or turning onto it (`final.joining`). That means ahead of the threshold
inside ten miles, within three miles of the centreline, and heading in toward
it, at less than 120° to the final course. Inside four miles of the field it
is Tower's however it is flying, because it is in the tower's own airspace. A
field whose diagram does not draw the runway keeps the ten-mile rule.

Replaying SKW3911's track against 20R, it is not handed over at 03:29:14,
03:29:42 or anywhere up to 03:30:19, when a console restart ended the flight.

Test: `TestAVisualArrivalIsHandedToTowerOnItsFinalNotOnTheWayThere`
(`visual_handoff_test.go`): beside the field and short of the threshold, no;
on base turning in, yes; on final, yes. The first fails with the change taken
out.

## A69 — an arrival on its final turned away from it

Into Chicago O'Hare (KORD) on 28 November 2026, ACA252 checked in at 22:18:32
at 2,000 feet, 4.9 miles east of the field on 27R's centreline and tracking
269 true. Approach said radar contact, expect the visual to 27R, and report
O'Hare in sight. Five seconds later, on a position report, it said "turn right
heading zero seven five, vector for visual approach runway two seven right":
a half turn away from the runway the aircraft was already lined up on.

The pilot reported the field at 22:18:56 and the visual was cleared. On a busy
channel the heading did not play until 22:19:07, and the clearance queued
behind it. The pilot went to Tower at 22:19:17 having heard neither, so the
clearance was undelivered and withdrawn. With no clearance read back, there
was no handoff to Tower.

`startVectors` sent every identified arrival inside the terminal area to
`vectorToFinal`. That function turns an aircraft in only when it is
`positioned`, between the intercept distances. Inside them, nothing matched,
and the default was the downwind heading. An aircraft already established
was cleared with no heading only when the pilot asked for the approach
(`clearEstablished`), never when Approach started the vectors itself.

Now an arrival that is on the final it is expecting, or turning onto it
(`final.joining`), with nobody too close ahead, gets no vector. Expecting the
visual, it is left to report the field, as it was told to, and the visual is
cleared from that report. Expecting an instrument approach and established on
it, it is cleared for the approach with no heading (FAA JO 7110.65 5-9-4).
Still turning in, it is left to finish the turn. A field with no instrument
approach (`vectorsForVisual`) applies the same rule.

Tests (`checkin_on_final_test.go`):
- `TestAnArrivalOnFinalExpectingTheVisualIsNotVectoredAway`: check-in four
  miles out on the centreline, three position reports with no heading, then
  the field reported, the visual cleared and read back, and "contact Tower".
- `TestAnArrivalEstablishedOnTheExpectedILSIsClearedWithoutAVector`.

Both fail with the change taken out ("turn left heading two eight five").

The busy channel's share of this belongs to the frequency, not this position.
Six arrivals were on 119.0 because routing never split O'Hare's Approach by
arrival gate. Its four channels are all labelled "APP", but one is spoken
"O'hare Approach" and the rest "Chicago Approach", and the split compared the
spoken names. Staffing opened KORD_APP_2, _3 and _4 between 22:03 and 22:14
and nobody was sent to any of them, while 119.0 waited 1 min 14 s at p95. The
split now compares the published labels
(`TestArrivalsAreSplitByGateWhenOnlyTheSpokenPlaceDiffers`, `internal/routing`).

## A70 — Toronto: the speed for the turn never said, and the localizer flown through

**What was wrong.** Into Toronto on 28 November ACA252 was vectored for the
ILS 23 at 250 knots indicated. At 16:22:59 it heard "turn right heading zero
seven five", the downwind. At 16:24:29, 2.9 miles beside final and 270 knots
over the ground, it heard "turn left heading three two five", the base. At
16:25:34, 2.1 miles beside final, it was turned onto the intercept. It swung
through the localizer to 1.4 miles the far side. It was never slowed.

A66's `turnSpeed` had the speed. Nothing said it, because `slowDown` speaks
only once the last heading has been read back and flown. A downwind that is a
turn from start to finish is never flown. Between the base and the intercept
the position was silent for 65 seconds (`approach_last_instruction_settling`):
the aircraft was still more than 20° off the base heading. At 270 knots and
25° of bank the radius is 2.3 miles. The turn from the downwind onto the
intercept then moves an airliner about 4.2 miles across, so from 2.9 miles
beside final no timing of the intercept could have kept it on this side.

**What a controller does.** The speed goes with the heading it is for: "turn
left heading three two five, reduce speed to two one zero" (FAA JO 7110.65
5-7-1, 5-7-2). That is 210 for a jet below 10,000 feet outside twenty flying
miles (5-7-3), and 180 on a base inside them.

**What changed.** `speedForTheTurn` is `turnSpeed`'s judgement without its
vectoring state. It is said with the first vector (`vectorToFinal`) and with
every heading on vectors before the base, the base included
(`assignHeading`). The base is said at the base speed once the aircraft is
inside twenty flying miles. Nothing is said to an aircraft already converging
on final, one already that slow, or one above 10,000 feet (FL 150 under ICAO
and the UK). `slowDown` stays for a heading that stands.

Tests (`downwind_speed_test.go`): the downwind vector says "reduce speed to
two one zero"; so does the base given to an arrival at the end of its
downwind at 250 knots ("turn left heading two four five, reduce speed to two
one zero"). `TestTheSpeedForTheTurnIsNotEndedOnTheDownwind` now takes the
speed from the vector. All three fail with the change taken out.

**Left open.** The 65-second silence while the aircraft turns onto its base
also holds the intercept, so the turn in is given only once the aircraft is
within 20° of the base heading. At 210 knots that leaves about a third of a
mile to spare. #1208.

## A71 — Chicago: a three-sixty for an arrival still on its way to the downwind

**What was wrong.** Into Chicago on 28 November ACA252 checked in at FL351, 49
miles from O'Hare (the reasons are Center's, below). At 22:04:11 it was told
"turn left heading one six five", toward the far end of a downwind for 27R 22
miles out. At 22:06:38 it was 8 miles north of final, 15 miles out and at 14,000
feet, still on that heading and flying away from the field. It was told "make
left three-sixty". The channel was busy with AI traffic and the three-sixty aired
at 22:07:34. By then the aircraft was 1.3 miles from the centreline, and the
orbit at 310 knots over the ground carried it through final.

`turnOntoFinal` sent an aircraft to the downwind (`towardGate`) only when it was
not `converging`. Converging allows 120° off the final course, so an aircraft
closing a downwind line at 110° counted as joining final. It was `positioned`
(inside 25 miles, within 8 beside), too high, out of extensions that would cover
the height, and so given the three-sixty.

**What changed.** `headingForDownwind`: an aircraft on vectors not yet given its
base, short of where its downwind turns in, more than a mile beside final and
more than 105° off the final course (`outboundDeg`) is on its way to its
downwind. It is kept there by `towardGate`, and the height is dealt with at the
downwind's end as before. 105° leaves a base with the wind taken off, a few
degrees past 90, as a base. In the test the aircraft is now given the downwind
line, "turn left heading two niner zero", in place of the three-sixty.

Test: `TestAnArrivalHeadingForItsDownwindIsNotTakenForOneOnItsBase`
(`downwind_not_base_test.go`). It fails with the change taken out ("make left
three-sixty").

**Not this position's, recorded here.**
- A minute between deciding the three-sixty and saying it, behind AI traffic on
  the channel, and nothing checked it again before it aired. That is the
  transmission path's: #1211.
- The height. At 21:18:35 Toronto Centre said "contact Cleveland Center one one
  eight point six two five". It played in the cockpit, and the pilot neither
  read it back nor changed frequency for 38 minutes. Toronto never said it
  again. Cleveland heard the aircraft at FL379, 63 miles from O'Hare, and handed
  it to Chicago Center without a descent. Chicago Center gave "cross WYNDE at and
  maintain one zero thousand", 28,000 feet in about 18 miles, which no aircraft
  can fly. These are Center's (docs/center.md).

## A72 — Toronto: the intercept held until the base turn was finished (#1208)

**What was wrong.** A70's ACA252 was given its base, "turn left heading three
two five", at 16:24:29. Until 16:25:32 every report was held as
`approach_last_instruction_settling`, because the aircraft was more than 20°
off the base heading. The intercept came on the first report after, 2.1 miles
beside the localizer. At 210 knots the same wait leaves about a third of a mile
to spare.

**What a controller does.** A controller holds corrections while an aircraft
turns (A22). The turn onto final is different: it is timed by where the
aircraft is going, and is said in the turn when the geometry calls for it
("turn left heading two five five, maintain three thousand until established,
cleared ILS runway two three").

**What changed.** While the settling holds, `interceptInTheTurn` lets one
instruction through: the intercept. It does so only when all of these hold:
- the base has been read back;
- the heading given points at final from where a base goes;
- the aircraft is not too high;
- there is no gap to wait for behind the traffic ahead;
- `waitingOvershoots` finds that waiting would carry the aircraft within half a
  mile of final, or through it. It flies the rest of the base turn to within
  20°, then the twelve seconds it takes to hear the intercept, then the turn
  onto it.

An extension, a three-sixty and every other correction still wait for the
aircraft to turn.

Tests (`intercept_in_turn_test.go`): 2.2 miles beside final and still turning
onto its base, the arrival is cleared in the turn; four miles beside, it is
left to settle. The first fails with the change taken out. In
`TestADownwindSetInTowardFinalIsNotTurnedThroughIt` the crosswind cases'
intercept now comes on the next report after the base rather than about 48
seconds later. The worst overshoot falls from 0.42 to 0.18 miles, and every
case stays within 0.27.

## A73 — vectored on to the runway the field stopped using

29 November 2026 (#1230, following #1225). The runway in use is the field's,
decided from its flows and its weather, and a new METAR, now read every five
minutes (#1226), can turn the field round while an arrival is on its way in.
Approach kept the runway it had told the arrival to expect in its own state,
and went on vectoring it to the old final until it was cleared.

**Fixed.** The state records when the runway was the field's choice rather
than the pilot's (`State.FieldRunway`): at the check-in, when nobody named one,
and when vectors start for an arrival that named none. When that runway is no
longer the field's and the arrival is not yet cleared for an approach, Approach
says "runway change. Expect ILS runway two six left approach." (or the visual,
where the field's arrivals expect it). It also ends the vectors to the old
final, and the next report starts them to the new one from wherever the
aircraft has got to. It waits for an outstanding readback and for the last
instruction to settle. A runway the pilot asked for stays theirs. An arrival
already cleared, or handed to Tower, keeps its runway.

Tests: `runway_change_test.go`.

## A74 — a runway change said to every aircraft one at a time

29 November 2026 (#1237). When the field turned round, Approach told each
aircraft it was working on its own ("runway change, …"), and an aircraft with
nothing to change heard nothing about it at all. A real approach controller says it once to
the frequency: "attention all aircraft, runway change, runway zero seven now in
use".

**Fixed.** Activation marks one aircraft per channel, tuned to it, to tell the
frequency through (`WorldEvent.Announce`). Every aircraft on the channel hears
what is said to that one. Approach says "attention all aircraft, runway change,
runway … now in use", in the pilot's language, with the runway the field names
for a broadcast. When it has something to say to that aircraft, the
announcement comes first in the same transmission, which still names the
aircraft and still wants its readback. When it has nothing, the announcement
goes out alone as a `broadcast`. The runtime lets a broadcast through without
a callsign only while it asks for no readback and carries no instruction.

Tests: `announce_test.go`.

## A75 — a departure's check-in taken on Departure's channel, and a transit held under the ceiling

Live flight, 30 November 2026: MML101, E135, LEZL to GCTS, cleared to FL240,
expecting FL350. Seville publishes two approach channels and no departure, so
routing binds Departure beside Approach on 128.5.

| time (UTC) | |
|---|---|
| 16:44:14 | Tower: "contact Departure one two eight decimal five". `LEZL_DEP_2` records it is expecting the aircraft. |
| 16:44:28 | The pilot presses "Check in". The button is Approach's (`selection_role: approach`): "Seville Approach, … 200 feet". |
| 16:44:34 | `LEZL_APP_2`: "identified, one miles west of Sevilla San Pablo", and the flight is recorded as passing through to GCTS. |
| 16:55 | Level at FL240, a hundred feet under the top of the Seville TMA (TSEV, 14,500 to 24,500). Nothing said. |
| 16:57:36 | The pilot retunes to 124.73 without a call. Neither position can address the aircraft again. |
| 17:02:45 | Out of the TMA's south side into Madrid's sky, on nobody's frequency. |

Departure logged "has not identified this aircraft" 618 times.

Two faults, both Approach's:

1. The cockpit draws every role on a channel as one menu with one button per
   label, the most recently updated role's first. Approach and Departure both
   offered "Check in", so the button belonged to whichever menu arrived last.
2. Working the aircraft as passing through, Approach climbs nobody. It looked
   at the level above only when it had assigned one itself, so an aircraft
   level at its clearance under the ceiling, filed for higher, was never the
   next controller's.

**Fixed.**

- `departures.go`: an unidentified aircraft that departed this field for
  somewhere else, on a channel a departure seat shares, is offered nothing by
  Approach. The tower has handed it to Departure. Approach takes it identified
  from Departure later. Where Approach works its channel alone, it is still the
  departure controller and still offers the check-in. Origin and destination
  come from the strip, or from the filed plan when there is no strip.
- `transit.go`, `wantedLevel`: the level above is probed whenever the aircraft
  wants higher. That is the strip's or plan's cruise, or the altitude window's
  setting. When the level above is another controller's sky, the aircraft is
  handed on.

Departure's half is P57.

Still open:

- #1256: the cockpit merges two roles' menus on one channel by label, most
  recent first. Any other label two roles share can still reach the wrong
  one.
- #1257: an aircraft passing through below the top of this sky is still never
  climbed.

Tests: `shared_channel_test.go`.

## A76 — a transit below the top of this sky is climbed to it

#1257, from the same flight as A75. Approach worked MML101 as passing through
and gave it no climb at all. A75 hands such an aircraft on once it is level at
the top of this sky and wants higher. An aircraft passing through lower down
was still held at whatever level it arrived with, until it flew out of the
side: P10 and P56's trap, in Approach.

A terminal controller assigns any altitude inside the airspace delegated to it
and none outside it, and transfers the aircraft before it leaves (FAA JO
7110.65 2-1-14, 5-4-5; ICAO Doc 4444 Chapter 10). A transit through a TMA is
climbed by the TMA and then handed to the area controller above. The other two
options in the issue were rejected for that reason:

- handing the transit to whoever owns its filed level as soon as it is
  identified leaves the centre unable to climb it through sky that is not its
  own;
- refusing transits leaves an overflight like A34's with nobody.

**Fixed.** `transit_climb.go`, `climbThrough`, is Departure's `climbOn` (P56)
for an aircraft passing through. It needs three facts:

- the aircraft is within 300 feet of the level standing for it (this
  position's, the shared board's, or the strip's);
- the strip's cruise, or the filed plan's, is higher;
- the levels above it are positively this position's sky (`ownSkyAt`).

It is climbed to the highest such thousand feet, up to the filed cruise, with
"expect higher from" the position above where there is more to go. A level
that traffic blocks is lowered to the nearest separated one, and the climb
waits if none is above the present level. The altitude window's setting climbs
nobody, because nobody gave or filed it. At the top, A75's `onward` hands the
aircraft on.

Tests: `transit_climb_test.go`. A transit at 10,000 under a 24,500 ceiling,
filed for FL350, is climbed to FL240 with "expect higher from Montreal
Center". Filed for 16,000, it is climbed to 16,000 and nobody is named.
Still climbing to its level, it is left alone. At the top, it is handed on.
Disabling the climb fails the first two.

## A77 — a transit descending for a field under this sky

30 November 2026. MML101 (30893), inbound to Tenerife South, was handed off
by Casablanca (C95), tuned Gran Canaria Approach itself and checked in at
FL336, fifty miles from its destination. atc.dat files Gran Canaria's terminal
area from 1,000 feet to FL460 over Tenerife South too, so the aircraft was
passing through (`Transit` GCLP) and A76 climbed it toward its filed FL350:
"climb to flight level three five zero", read back. Nothing would ever have
handed it on, because the sky to the runway was all Gran Canaria's.

**Fixed.** A transit inside the distance it needs to descend from the level it
is going to (three miles to the thousand feet) is coming down: A76 does not
climb it. Inside fifty miles of its destination, the ring Center hands arrivals
at, it is handed to that field's own approach (FAA JO 7110.65 5-4-5), offered
first like any other handoff, before the airspace is asked who owns the sky
ahead.

Tests: `transit_arrival_test.go`.

## A78 — an arrival handed over far too high comes down at its own rate

#1263, from the same flight as A77. Casablanca never planned MML101's descent
(C95), so it reached Approach at FL290 fifty miles from Tenerife South. With
A77 it was taken and given "descend and maintain" to its join altitude, and
nothing more: eighty miles of descent at three miles to the thousand feet, with
fifty left to fly, and the aircraft coming down at whatever rate it chose. That
is not the normal flow; it is the case FAA JO 7110.65 4-5-7 keeps "expedite"
for, where prompt compliance is needed because nobody planned the aircraft down.

**Fixed.** The descent given with the identification says "expedite descent"
when the straight-line distance to the field is shorter than the height to
lose at three miles to the thousand feet (`lateForProfile`). The straight line
is the shortest the descent can be flown in, so an aircraft on the profile is
never hurried by it. Only a descent all the way to the join altitude is
expedited: one stopped short by traffic below is not hurried toward it. Every
later altitude is restated without the word, which cancels it (4-5-7 e). The
three-sixty and the extensions (A18, A43) are unchanged; "expedite" is never
used there in place of the room.

Tests: `expedite_test.go`.

## A79 — San Diego: two arrivals cleared for the visual side by side, five times

**What was wrong.** Into San Diego on 30 November, 21:00–21:32Z, SWA352 (B38M)
and UAL1940 (A21N), both console-flown, were worked by SoCal Approach onto 27.
SWA352 was sent round at 21:12:15 ("traffic on the runway"). From then on:

- **21:12:36** SWA352, seven seconds into the missed approach at 300 feet over
  the runway, reported the field and was cleared for the visual on the spot.
- **21:21:14–21:22:31** each was cleared for the visual on its own report or
  on the report it had made before its missed approach, with the other one
  mile away and 700 feet apart ("traffic alert, twelve o'clock, one miles,
  seven hundred, A21N"). They flew the final side by side, 0.1 NM apart at
  2,600 feet (the pilot's screenshot), and Tower sent one or the other round.
- **21:30–21:32** the same again: both missed, both given heading 085 and
  5,400, both cleared for the visual within eight seconds of each other a
  minute later without a new report.

Five go-arounds in twenty minutes. Two causes, both this position's:

- **A visual cleared on the field alone, with nobody looking at the arrival
  ahead.** `visual` and `clearVisualWhenClose` cleared whenever the pilot had
  the field and the weather was VFR. A pilot cleared for the visual on the
  field, with no traffic to follow, flies to the runway the shortest way and
  the controller keeps the separation from the arrival ahead (FAA JO 7110.65
  7-4-3 c, 7-4-4). The 4-mile gap the turn onto final waits for (A51) was
  never asked about.
- **The field in sight outlived the approach it was reported for.** A missed
  approach cleared the approach, the vectors and the assignment, and kept
  `FieldInSight`, so `clearVisualWhenClose` cleared the next visual a minute
  into the climb-out without anybody reporting anything.

**What changed.**

- `visualHeld`: a visual is not cleared while the aircraft's straight line to
  the threshold is within `finalGapNM` (the 3-mile minimum and a mile for the
  runway) of another arrival's flying miles in the runway's sequence, while an
  aircraft on or turning onto the final is that close to where it would join
  (`gapAhead`), or while it is inside `departingNM` of the threshold and not
  on the final, which is climbing out of a missed approach. The report is
  answered "roger, expect visual approach", or "roger" where an instrument
  approach is already cleared, and kept.
- `clearVisualWhenClose` clears a held report once the gap is there, on
  vectors or not.
- A missed approach clears `FieldInSight`.

Tests: `visual_spacing_test.go`. The first and third fail with the change
taken out.

**Open.**

- `leaderInSight` still clears "follow the …" at any distance. That is the
  pilot taking the separation, which is right for a person and fiction for
  an aircraft the console flies, which does not space itself on the one
  ahead. Whether the console's own pilots should say they have traffic in
  sight at all is the pilot's (`internal/aipilot`), not this position's.
- Both missed approaches were given the same heading and altitude a mile
  apart (21:21:14, 21:21:36; 21:30:07, 21:30:16). The separation check let it
  through; why is not yet known.
- "traffic alert, twelve o'clock, three miles, zero, B39M, advise you climb
  and maintain two thousand immediately" at 21:12:37: a safety alert against
  a target at zero feet at the field, which is an aircraft on the runway.
- The first go-around, 21:12:15, "traffic on the runway", is Tower's
  (docs/tower.md).
- Not this position's: the runtime refused "United nineteen forty, one zero
  miles from LYNDI, …" as not naming UAL1940, because the callsign check reads
  "forty, one" across the comma as 41; the refusal restarted the whole
  Approach component with backoff for forty seconds, every position with it.
  Filed as #1270 rather than fixed here.

## A80 — Toronto and St-Hubert: vectored, then never spoken to again (#1292)

**What was wrong.** Two console-flown arrivals on 1 December were vectored
and then left on their last heading, with position reports still arriving:

- **ROU2003 (CYFC→CYYZ)**: radar contact 27 NM northeast at 18:22:24, "turn
  left heading zero seven five, vectors ILS runway two four left" at 18:22:53,
  and at 18:26:35, at the end of an extension, "turn left heading three two
  five, reduce speed to two one zero". Nothing after. `base` turns square to
  final wherever the downwind ends, and this one ended beyond the window final
  is joined in (`interceptMaxNM` and the `baseOvershootNM` past it). Square
  from there, the aircraft crossed the centreline where `onItsBase` no longer
  holds, so the turn onto final never came, and `base` is once per vectoring,
  so nothing turned it back. It flew 325 out of the terminal area.
- **POE2535 into St-Hubert**: "turn right heading zero eight zero, vector for
  visual approach runway two four left" at 19:40:09, then nothing. CYHU
  publishes no instrument approach to 24L (I24R, R24R and R06L only), and
  `vectoredApproach` drew a final only from a procedure, so with none every
  step after the first vector (the downwind's end, the base, the turn) was
  skipped. The point-out of the field (7-4-3) comes only within `pointOutNM`,
  and the downwind took the aircraft away from it.

**What changed.**

- A base given beyond `lastBaseNM` is aimed back at the centreline
  `lastBaseNM` out (`windowHeading`), not square to final, so the aircraft
  rolls toward the window and is turned in from inside it.
- An aircraft on a base beyond the window, flying more than
  `windowCorrectionDeg` off the way back into it, is given that heading again
  (`towardWindow`) once its last heading is read back.
- A visual to a runway with no instrument approach is vectored to the
  runway's own centreline, with the field's own magnetic variation. It gets
  the downwind and the base, and nothing that belongs to an instrument
  approach: no glidepath to be too high for, no "expect" of an approach that
  does not exist, and no turn-in clearance. The visual is cleared on the
  pilot's report of the field, as before.

Tests: `TestABaseBeyondTheWindowTurnsBackIntoIt`,
`TestAnAircraftOnABaseBeyondTheWindowIsNotLeftToFlyOn`,
`TestAVisualWithNoInstrumentApproachIsGivenItsBase`.

## A81 — two things in one breath, and Approach heard one of them

Delivery and Ground read a transmission as up to three acts and answer the one
their own priority puts first. Approach read exactly one, so whichever act the
model happened to choose made the others disappear. Measured against
`qwen4:35b-a3b-q4_K_M` with `approach-corpus-v1` (`make test-model`), three passes:

| Prompt | Heard |
| --- | --- |
| `approach-judge-v8`, one act | 21 of 33 |
| `approach-judge-v9`, acts in `also` | 33 of 33 |

Every miss under the old prompt was a compound call:
- "field in sight, request the visual runway two five" was cleared for the visual, and the request with it was lost.
- "request lower, and pan pan, we have a sick passenger" was answered as the pan-pan, and the request for lower was lost.
- "cleared visual approach runway two five … going around" was answered as the go-around, and the readback was lost.
- "one five miles northeast at eight thousand, field in sight" was heard as field in sight and the check-in was lost. It is still answered as field in sight (the visual, or "say landing runway" when no runway was named), with the check-in now recorded
- answering both at once is #1317.

No single-act call regressed.

What changed:
- **Several acts.** The judge may name up to two more acts under `also`, and
  a fourth act fails the reading.
- **Approach decides the order.** `intent.priority` ranks the acts. A mayday comes first, then the go-around, a pan-pan, a readback, field in sight, the check-in, an approach request, traffic in sight, a descent request, the frequency change, the radio check, an acknowledgement, and off-procedure. Field in sight is above the check-in because ranked under it "field in sight" on a check-in was told to report the field in sight.
- **Doubt.** A mumbled first act with a confident emergency behind it is the
  emergency, never "say again"; `hearing.doubted` is decided after the acts
  are ordered.
- **A broken `also` tail** keeps the first act, unless the tail names an
  emergency.
- **Recorded, not dropped.** The acts not answered are on the turn's event and
  in `State.AlsoHeard`.

Tests: `hearing_test.go`, `hearing_internal_test.go`, `acceptance_test.go`
(`-tags model`).

## A82 — Minneapolis: cleared for the visual on the downwind, then nothing

On 2 December ACA252 (A319, CYYZ–KMSP) was handed from Minneapolis Center to
Minneapolis Approach on 119.3, with KMSP landing 12R in visual conditions.

- **22:19:34** Radar contact 46 NM east, "expect visual approach runway one two
  right".
- **22:21:10** "turn right heading two seven five, maintain four thousand,
  vector for visual approach runway one two right", followed by "heading two
  eight zero" and then "heading two seven five".
- **22:22:14** The field was called at eleven o'clock, twenty miles.
- **22:23:25** The pilot reported the field in sight 12 NM north-east of the
  field, heading 275 at 4,000 ft. Approach answered "cleared visual approach
  runway one two right" at once, and the pilot read it back at 22:23:38.
- After that, neither Approach nor Tower said anything. The aircraft flew the
  downwind heading north of the field until the pilot ended the session at
  22:24:01.

The visual clearance ends the vectors, because `approachCleared` drops
`Vectoring` (A63). A visual is handed to Tower only once the aircraft is on
its final or turning onto it (A68). An aircraft cleared on the downwind was
therefore turned toward the final by nobody and handed to Tower by nobody. The
pilot was waiting for the vectors they had been promised.

- 7-4-2: "vector for visual approach" means the aircraft is vectored to the
  final, and 5-9-1 says where that turn-on happens.
- 7-4-3: the visual is cleared when the pilot has the field, and the
  controller still chooses the moment to clear it.

**Fixed.**

- A pilot who reports the field on vectors to a drawn final is answered "roger,
  expect visual approach runway …". The report is kept (`FieldInSight`).
  The downwind and the base go on as before (`visualWaitsForVectors`).
- The visual is cleared with the turn onto final: "turn left heading one five
  zero, cleared visual approach runway one two right"
  (`turnOntoVectoredFinal`). If the weather has gone down since the report, or
  the gap behind the arrival ahead is not there yet (A79), the turn-on carries
  the instrument approach as before.
- A runway with no instrument approach has no turn-on to give, so its visual is
  cleared once the aircraft is on its base and headed in.
- Unchanged: an aircraft that reports the field off vectors is cleared at once.
  It is handed to Tower on its final as before.

Tests: `visual_vectors_test.go`,
`TestAFieldReportedFarOutIsClearedOnceTheAircraftIsCloser`.

## A83 — Bermuda and Atlanta: vectors read back and not flown, and an extension for 48 feet

**What was wrong.** Two arrivals of the same installation on 4 December read
back every vector by button and flew their flight plan instead.

- **DAL584 into Bermuda (TXKF), ILS Y 30.**
  - 18:04:30: given its base, "turn right heading two zero five", 13.3 miles
    out and 3.9 north of final. That was the right base. The aircraft turned
    *left* onto 055 true and flew away from final.
  - It levelled at 3,000 feet, ZASER's altitude on the approach transition,
    with 2,000 assigned.
  - For two and a half minutes every report was "nothing worth calling". A
    base is given once (`base` returns once `Vectoring.Base` is set), and an
    aircraft flying away from final with its base given matched nothing else.
  - 18:06:58: when the aircraft turned back on its own it was judged too high
    and extended ("turn left heading zero niner five").
  - 18:08:28: converging 16.6 miles out and 4.8 beside final, it was extended
    again, "turn right heading zero niner five", for being **48 feet** over
    what `tooHigh` allows.
- **DAL1237 into Atlanta (KATL), ILS 10.** It read back 295 and flew 200, and
  was given a three-sixty for the height it never lost on the heading it never
  flew.

In both flights the autopilot's selected heading tracked the aircraft's own
heading, which is what a heading bug does while the aircraft flies its route.
The plugin streams that reading (`Cockpit.SelectedHeadingDeg`).

Three things here made it worse:

1. **Nothing compared the aircraft with what it had been told.** Center checks
   a level (`altitude_check.go`). Approach had no check of either a heading or
   an altitude.
2. **`tooHigh` judged the height at the join from where the aircraft stood.**
   It ignored the miles of intercept still to fly. At 3,000 feet with ten
   miles to the join, a normal descent (300 feet a mile, FAA JO 7110.65
   4-8-1) takes 3,000 feet off. `extendFirst` and `gate` already planned
   with that descent; `tooHigh` did not.
3. **The approach gate was measured from the wrong fix.** `earliestJoinNM`
   took the first altitude on the final segment, which at Bermuda is CF30, the
   intermediate fix, at 2,000 feet. The final approach fix is FF30 at 1,500.
   5-9-1 puts the gate a mile outside the final approach fix, so the join had
   been held 1.6 miles further out than the rule asks.

**Fixed.**

- **Heading and altitude checks** (`deviation.go`). An arrival on vectors
  that has read back an instruction is checked once `turningWindow` has
  passed:
  - flying more than 30 degrees off its heading, it is told "check heading,
    turn right heading two zero five";
  - holding one level for 45 seconds, 300 feet or more above its assigned
    altitude, it is told "check altitude, descend and maintain two thousand"
    (`State.LevelHeld`).

  Either check is said once per instruction (`Assignment.Check`). The words
  are the controller's own instruction again, with nothing the model wrote.
  Neither check runs once the aircraft is cleared for the approach.
- **`tooHigh` and `excessFt` judge the height the aircraft will still have at
  the join** (`heightAtJoinFt`). That is the current altitude less a normal
  descent over the miles to the join, never lower than the altitude the
  aircraft is held at until established.
- **The gate is measured from the final approach fix's own altitude**
  (`finalFixAltitude`, the leg the cycle marks `FixFinalApproach`). Where no
  leg is marked, it is measured from the join altitude as before. The aircraft
  is still held at the join altitude (2,000 at Bermuda) until established.

**Tests changed.**

- `TestVectorsAfterAMissedApproachDescendToTheJoinAltitude` now starts its
  base at 7,000 feet. From 5,000 feet, 2,000 over seven miles of intercept is
  a normal descent, and it is turned in.
- `TestNoExtensionWithoutTheRoomToComeDownIn` now allows one extension, never
  two. One of its two starts now fits a single extension where it used to get
  a three-sixty.

Tests: `TestAHeadingReadBackAndNotFlownIsSaidAgain`,
`TestAHeadingFlownIsNotChecked`, `TestALevelOffAboveTheAssignmentIsSaidAgain`,
`TestADescentToTheAssignmentIsNotChecked`,
`TestTheGateIsMeasuredFromTheFinalApproachFix`,
`TestHeightStillToLoseOnTheInterceptIsNotTooHigh`.

Not verified in the simulator. The recorded flights cannot be replayed to show
the new turns, because the aircraft did not fly the vectors.

## A84 — Los Angeles: two arrivals onto one final, 4,800 feet apart

**What was wrong.** Into KLAX on 8 December SKW5390 (E75L, 7,800 feet) was
cleared for the visual to 06L at 16:51:15, and DAL996 (A21N, 3,000 feet) for
the ILS 06L at 16:52:03. Both were about 27 miles out. They joined the final
within half a mile of each other, flew it at the same 170 knots 0.4 miles
apart as SKW5390 came down, and crossed the threshold together, where Tower
sent DAL996 around.

`gapAhead`, the check both clearances wait for, left out any aircraft more than
2,000 feet above or below. That keeps an overflight from holding an arrival,
but two arrivals to one runway end at the same height whatever they start at.

**What changed.** Beyond 2,000 feet a track still counts when it is landing
here (`descendingTo`): an arrival by its position, track and vertical speed,
and no more than 2,000 feet above a three-degree path from where it is. Test:
`TestHeightIsNoGapBetweenTwoArrivalsToOneRunway`.

**Open.** At 16:57 each was told to climb immediately for the other. Both read
it back, neither climbed, and both stayed cleared for the approach (A85).
Tower's part is T55 (docs/tower.md).

## A85 — Los Angeles: "climb immediately" to an aircraft still cleared down the approach (#1403)

**What was wrong.** On 8 December DAL996 and SKW5390, 0.4 miles apart on the
06L final, were each given a traffic alert and a level to climb to. Both read it
back and flew on down. The climb left the approach clearance standing, so the
instruction said up and down at once, and nothing would have sequenced an
aircraft that did climb. An aircraft the console flies also takes no level
while it is on a final.

**What changed.** An alert that gives a level to an aircraft cleared for an
approach ends it: "traffic alert, …, advise you climb and maintain five thousand
immediately, cancel approach clearance". The transmission carries
`cancel_approach`, which takes an AI aircraft off the final on its present
heading. Nothing else is given until it reaches the level, or for ninety
seconds (`breakingOff`). Then the ordinary vectors bring it round, or clear it
again where the gap ahead is there. An aircraft in an emergency keeps its
approach and is told of the traffic with no level (FAA JO 7110.65 2-1-4).
Tests: `break_off_test.go`, `TestACancelledApproachIsLeftForTheLevelGiven`.

**Left open.** A loss one to two minutes away still stops the descent of an
aircraft cleared for an approach with a level of its own (`plannedStop`), which
an AI aircraft on the final does not fly. The alert follows if the two keep
converging.

## A86 — Washington: nobody turned onto the final, and a channel of alerts

DAL855, CYOW to KDCA, 14 December 01:55 to 02:20 UTC on Potomac's 119.85. In
those 25 minutes the channel carried 129 controller transmissions: 30 were
traffic alerts, 26 of them with no instruction, and 30 were traffic calls.
Nearly half of what was said (47% of the playback) was traffic. Waits for the
channel grew from 29 to 394 seconds. Of 16 alerts checked against the tracks,
seven pairs did lose 3 NM and 1,000 feet, and none came closer than 1.7 NM. No
aircraft the console flies reached Tower.

**What was wrong.**

1. **The headings were 35° out.** An approach's course is published in magnetic
   and a runway's is known in true, and the difference was taken as the field's
   variation. That holds only for an approach straight down the runway. National's
   RNAV to 19 comes in on 150° magnetic against a runway of 173° true, so the
   variation came out 24° east instead of 11° west. Every arrival was turned
   onto a heading that missed the final, and flew on. In the current cycle 2,390
   approaches at 1,421 fields have a first final course more than 10° off their
   runway.
2. **Every loss predicted inside a minute was an alert**, along straight lines,
   to both aircraft, and again when the picture changed. 2-1-6 is for "unsafe
   proximity", which is the controller's judgement. Keeping three miles is
   separation, and is done with a turn, a level or a speed.
3. **Both bases came down to one altitude.** 5-9-1 asks for 1,000 feet between
   aircraft on opposite bases.
4. **What was decided was said however late.** A turn worked out for where an
   aircraft was six minutes ago, and traffic long gone.
5. **Five arrivals were put in the air inside one second**, on every side of the
   field (`docs/architecture/traffic.md`, "The bubble").

**What changed.**

- `variationFor` uses the field's own variation where the approach is not
  aligned, and the final is drawn along the published course and turns onto the
  runway where the published one does (`published_final.go`). The console's
  aircraft fly it the same way (`motion/offset_final.go`).
- "Traffic alert … immediately" is for `contract.TerminalProximity`: inside 1.5 NM
  and 500 feet and closing, within forty seconds, or alongside inside half a
  mile. **The order gives no figures; these are this console's.** Any other loss
  is prevented: the descent stops short, or the aircraft is climbed over, and
  one of the pair is worked, not both. Traffic is called once, and only where it
  is coming inside 3 NM.
- Losses are predicted along the way each aircraft is going to be flown, so one
  on a base is not expected to fly on through the final (`planned_path.go`).
- The one behind on the opposite base is kept 1,000 feet up with "expect lower",
  and where both are already down its base waits (`opposite_base.go`). An
  arrival whose vectors no longer lead to the final is turned again.
- The gap to the arrival ahead is also measured in miles still to fly. An
  aircraft running out on its downwind was cleared 4.6 miles along the final
  from one already coming in, and joined a mile in front of it. It also leaves
  its gap to one already on the final (`gapAhead`, `turnsInClose`).
- A vector, level, speed or traffic call decided from the radar carries the
  moment it stops being true (45 seconds for traffic, 60 for a heading, 90 for a level or speed). Past it, it is
  dropped, the record is put back as it was, and the next report decides again
  in the first one's place in line (`stale_decisions.go`).

**Tests.** `washington_flow_internal_test.go` flies arrivals into National with
this controller, the console's own flight model and a channel that takes as long
as the words. On the code before this change two of six spaced arrivals, and
three of five put in the air at once, reached Tower; the others flew away at
2,700 feet. Now all of them do, with no alert. The five at once still wait up to
106 seconds for the channel. It does not reproduce the flood of alerts: that
took a channel shared with other traffic.

Also `published_final_internal_test.go`, `arrival_flow_test.go`,
`contract/separation_test.go`.

**Open.**

- An aircraft extended past one on the final still came within 2.0 miles and
  760 feet of it for some seconds in that test: short of the 3 NM minimum.
- Center and Departure still call a predicted loss an alert the old way.
- Not verified in the simulator. The recording of the flight holds none of the
  other aircraft, so it cannot be replayed to show this.

## A87 — In a wind the downwind missed its base turn, and the base began with a turn away

**What happened.** Reported by the pilot on #1425: "because of wind, we almost
never fly towards calc base turn then atc does strange vector after passing".
No recording here holds a vectored arrival, so it was reproduced in simulation:
an airliner from four places, in no wind and in 25, 45 and 60 knots from four
sides, 52 flights, with the wind backing and falling off as it descends and the
radar's track trailing each turn. Five of the 52 were turned *away* from the
field where their base was due and back half a minute later. From abeam on the
right with 60 knots behind final, the aircraft was 14.0 miles out and 2.4 beside
final, heard "turn left heading two four five", and at 16.1 out "turn right
heading three five five". Another passed the point 2.1 miles to the side.

**Why.**

1. **The drift was taken from the heading being left.** A downwind's heading was
   its bearing less the drift on the present heading. Turned ninety degrees a
   headwind is all crosswind, so the first heading was wrong by the wind and had
   to be corrected.
2. **The drift was measured in turns.** The radar's track is drawn between two
   sweeps and trails the nose, which looks like a wind.
3. **It was aimed from where the turn starts.** At 250 knots a right-angle turn
   ends two miles from there.
4. **The turn from the downwind was assumed to fit in four miles.** A wind
   toward final carries the aircraft a mile across in that turn. `base` found no
   room at the point and widened with a heading away from the field: that is the
   strange vector.

**What changed.**

- The wind is measured as a wind, from ten seconds on one heading, and kept in
  the arrival's state (`wind.go`). Headings to the downwind, along it and for
  the base are the ones that make good their track in it. The aircraft's own
  wind is used instead where it reports one.
- A downwind's heading is aimed from where the turn onto it ends.
- The downwind is flown wider than four miles, up to six, where the turn from it
  needs the room (`downwindOffset`). The plan on the dashboard shows the same
  point.
- A downwind is corrected for a miss of a tenth of the distance still to go,
  between 1.0 and 1.5 miles, and a miss inside the line counts double. No
  heading is corrected while the aircraft is still turning onto it (A57).

**Result.** In the same 52 flights none is turned away, the furthest passes
within 1.2 miles of the point, and the headings given fall from 230 to 203.
`TestADownwindInTheWindIsFlownToTheBaseTurn` is those flights.

**Open.**

- `TestAMeteredStreamIntoWashingtonAllReachTower` now has one traffic alert and
  had none, and allows one. That none was luck: 72 streams like it, with the
  gaps and the directions varied, had 163 alerts before this change and 157
  after, in 51 and 46 of them. The alerts themselves are not looked into here.
- The shipped plugin reports no wind: it reads datarefs that answer zero. Until
  it is fixed the wind is always the measured one.
- Not verified in the simulator.

## A88 — A turn the cockpit did not play was never given again (#1433)

**What happened.** Found by the arrival exploration once its map had a place at
the end of the downwind. Approach gave the base, the cockpit reported that it
did not play, and nothing more was said: the aircraft flew on down its downwind.
"Check heading" (A83) did not help, because it is for a heading that was read
back. Not seen in a recorded flight.

**Why.** A86 put the record back only for an instruction dropped as out of date.
One that failed for any other reason stayed on record as given, and a base is
given once. The turn onto final had two faults of its own. Not played, its
clearance was withdrawn but not the turn, and the aircraft on its base was sent
out on new vectors. Dropped as out of date, it was not put back at all: that
clearance ends the heading on record, the put-back took the missing heading for
something newer, and the aircraft stayed cleared for an approach it had not been
told of.

**What changed** (`stale_decisions.go`).

- A heading, level, speed or turn onto final the aircraft did not hear, for
  whatever reason, is put back, and the next report decides it again from where
  the aircraft is.
- After two in a row not heard, this position gives no more vectors, levels or
  clearances of its own accord until something has played in that cockpit: the
  answer to the pilot's next call, or a traffic call. Safety alerts, traffic
  calls and answers are not held back.
- A safety alert that did not play is treated as before: the next report looks
  at the traffic afresh.

**Tests.** `TestABaseTheCockpitDidNotPlayIsGivenAgain`,
`TestATurnOntoFinalNobodyHeardIsGivenAgain`,
`TestACockpitThatPlaysNothingIsNotVectoredForEver`.

**Open.** A vector given in answer to the pilot's own request and not heard still
waits for the pilot to ask again. Not verified in the simulator.

## A89 — Into Queenstown it was vectored as at a flat field, to an approach it had not asked for

**What happened.** On 15 December ANZ115, an A319 from Auckland, flew the UBDA6B
to Queenstown's runway 23. Center cleared it to descend via the arrival, and from
then on this position:

- at 49 miles gave "descend to one one thousand four hundred feet … expedite
  descent, expect RNAV Yankee runway two three approach", off the levels the
  arrival publishes;
- answered "RNAV Zulu approach runway 23, please" with "turn left heading one
  three zero, vectors RNAV Yankee";
- gave 9,800 feet inside one published sector with 11,400 published in the next;
- turned it onto a final 44 degrees off the runway, with a climb back to 11,400.

It landed safely. Measured against the simulator's own ground afterwards, 9,800
feet cleared everything within three miles of the way it was pointed by more than
3,000 feet. Nothing here knew that.

**Why.**

- Every approach to runway 23 turns all the way down: radius-to-fix legs between
  the mountains to half a mile from the threshold. The arrival ends at UGPED,
  where a transition of both begins, and clearing an arrival from there (A35)
  passes over an approach with those legs.
- With no connection it vectored to a final, and drew one down the first straight
  leg it found, which is not a final approach course.
- Only the kind of approach was read from the pilot's call, and only the kind and
  runway from the button, so any RNAV was the first one listed.

Navigraph cycle 2612 has 14,872 runway ends with a published approach. At 86 of
them every approach has a curved final, Queenstown's two and Aspen's 33 among
them. At the rest nothing below applies.

**The rules.**

- An approach begins at an initial approach fix, or the intermediate fix where
  there is none. Where an arrival and an approach meet at one, the clearance is
  given at least three miles before it and names it: "At TNTOE, cleared RNAV Z
  runway 3 approach". Nobody is cleared direct to a fix a radius-to-fix leg begins
  at, and the turn at the fix is ninety degrees or less (FAA JO 7110.65 4-8-1).
- A vector to final is to a final approach course (7110.65 5-9-1; Doc 4444
  8.9.3.6). These approaches publish none.
- A descent on an arrival says whether its levels are kept: "descend via STAR to
  (level)" (Doc 4444 6.5.2.4), "descend via the (arrival), except after (fix)
  maintain (altitude)" (7110.65 4-5-7).
- The clearance for an approach is also one for its published missed approach
  (7110.65 4-8-9).
- RNP AR approaches need an authorisation the pilot may not have (AIM 5-4-18). The
  letter only tells apart approaches of one kind (AIM 5-4-5). Choosing the Zulu
  unasked is this console's choice and no rule; it applies only where every
  approach to the runway needs the authorisation and has a curved final.

**What changed** (`curved.go`, `requested.go`).

- An approach with a curved final is never vectored to. From an arrival ending at
  one of its starting fixes: "at UGPED, cleared RNAV Zulu runway two three
  approach", keeping the levels the arrival publishes. The clearance waits while
  another arrival is within four miles ahead on the same path, and while a level
  it carries would not be separated.
- With no such arrival it is cleared direct to a starting fix (A47), or given a
  heading to a point ten miles outside one until it can be. On the way it is not
  brought below the highest sector altitude the field publishes.
- The approach asked for by letter, spoken or by button, is the one given, at
  every field. One that is not published is refused with the ones that are.
- A pilot who says they are not approved for it, or presses "Unable RNP AR", is
  offered another approach to the runway, the visual in weather for it, or
  another runway's approach, and otherwise asked their intentions.
- After a missed approach: "roger, fly the published missed approach, climb to
  …", and nothing else until it is above the highest sector altitude.
- It goes to Tower ten miles from the runway measured along the approach. UGPED
  is seven miles from the field with about thirty left to fly.

**Tests.** `queenstown_test.go` flies cycle 2612's procedures. The tests of
vectoring at other fields are unchanged. `make test-model` with
`approach-corpus-v2` and `approach-judge-v10`, which asks for the letter and for
"not approved": 60 of 60 in three passes. The ATIS letter is one of the cases:
"with information Zulu" asks for no approach.

**Open.**

- A vector to a starting fix is held at the highest published sector altitude,
  also beyond the 25 miles it is published for. Real minimum vectoring altitudes
  need the terrain, which is a design of its own.
- At nine of the 86 runway ends, Aspen's 33 among them, every starting fix begins
  a turn. An aircraft on no arrival to one is offered something else.
- Circling approaches are not given.
- No speeds are given for spacing on these approaches.
- Not verified in the simulator.

## A90 — "Cleared direct" depended on the runway's number (#1444)

**What happened.** Found while working on A89. "Cleared direct WESTI … cleared ILS"
(A47) needs every leg of the approach placed, and the last is the runway, written
as a fix: "RW18". It was looked up by name among the world's fixes, nearest first.
Winnipeg's RW18 was found at Chambery in France, and the clearance went ahead
(A50), because nothing after the final approach fix is used. RW08R is in no file,
and there it was never given. Of 13,504 approach runway ends in cycle 2612, 5,724
have a name that is found somewhere.

**Decided** by the user: at every runway, and only when the pilot asks or the
aircraft is on no arrival.

**What changed** (`direct.go`, `vectors.go`).

- The runway is its own threshold.
- An aircraft with an arrival into the field to fly is vectored, as it already
  was at most runways. "Request direct WESTI for the ILS" or the button "Direct
  WESTI" gives it the fix where 4-8-1 allows, and otherwise "unable direct WESTI"
  with the vectors. Asking for the approach alone is not asking to go direct.
- One on no arrival is cleared direct unasked, as before, but not while it is
  expecting the visual, which it was told to (A52).
- The clearance carries the fix and the altitude to cross it at, and the aircraft
  this console flies follow the approach's legs from there, turns included (#1445,
  `internal/aipilot/motion/approach_path.go`).

**Tests.** `TestOnAnArrivalDirectIsForAPilotWhoAsks`,
`TestDirectIsAButtonOnAnArrival`; the fixture in `planned_test.go` no longer has
the runway as a fix. `make test-model` with `approach-corpus-v3` and
`approach-judge-v11`: every sentence read, 68 of 68, and the one case whose
setup call the provider dropped 3 of 3 again. Against the installed cycle 2612,
an arrival on DEANS4 into Ottawa's 25 is vectored, the same one pressing "Direct
TEFLY" is cleared direct, and one on no arrival is cleared direct unasked. Flown
from where ANZ115 checked in, an aircraft is cleared "at UGPED" and flies the
turns to the runway.

**Open.** An aircraft this console flies that is cleared from an arrival joining a
straight-in approach (A35) still leaves the arrival for the final at once. Not
verified in the simulator.

## A91: a heading and a level were given with no idea of the ground under them

**What happened.** ANZ115 into Queenstown, from the recording, at the moments
Approach gave it a heading or a level (`docs/architecture/terrain.md`):

| Time (UTC) | Instruction in force | Aircraft at | Highest ground within 5 NM | Minimum, 2,000 ft above it |
| --- | --- | --- | --- | --- |
| 20:10:11 | descend to 11,400 | 30,300 | 8,241 | 10,300 |
| 20:12:14 | 11,400, heading changed to 125 | 26,000 | 9,908 | **12,000** |
| 20:14:42 | descend to 9,800 | 20,800 | 6,466 | 8,500 |
| 20:17:10 | 9,800, speed 220 | 14,900 | 6,414 | 8,500 |
| 20:20:08 | maintain 11,400 until established | 9,900 | 5,472 | 7,500 |

At 20:12 it was 37 NM out and turned beside a 9,908 ft summit with 11,400
assigned. It was still at 26,000 feet, so nothing came of it.

**Why.** The only minimum this position read was the published sector altitude.
Outside the circle that is drawn for, it took the field's highest sector, which
says nothing about the ground there.

**The rules.** While an IFR aircraft is vectored, the controller keeps it clear
of the ground (Doc 4444 8.6.5.2; FAA JO 7110.65 5-6-1). It is held on the last
altitude until established (5-9-1).

**What changed** (`terrain.go`; each place that gives a heading or a level asks
it). `contract.Terrain` answers the lowest level over a path. The path is the turn
and the heading, until the next instruction is due.

- The level it has is enough: the heading, as before.
- The ground is higher on the way: no lower than that now, and the rest once it
  is past, with nothing said about traffic.
- The ground is above the aircraft: the downwind carried on or a heading further
  out on its own side where that is clear, otherwise the heading with the climb.
- The climb does not clear it either: no heading. It is cleared from its arrival
  or direct to a fix the approach begins at, and otherwise keeps what it has and
  is looked at with the next report. A pilot who asked is told which approach to
  expect.
- Where final is joined is judged by the ground there, not by what is crossed on
  the way to it.
- A level already given is raised when the ground comes into reach further on. A
  climb is never refused for falling short of it: any of it is higher than none.
- A flight level is raised by what low pressure takes off it
  (`AircraftState.AboveSeaFt`).
- A missed approach whose turn is into rising ground flies the published one.
- Direct to a fix is crossed no lower than the ground on the way there needs.

It only raises a level or refuses a heading. A field's one grid altitude for a
degree square is ignored inside a published circle and used outside them all.
Published arrivals and approaches are not looked at; "descend and maintain" to an
aircraft on an arrival is, because it cancels the arrival's altitudes. With no
terrain source, or no answer, every decision is the one made before.

**Tests.** `terrain_test.go`. At a flat field a whole arrival, from three sides,
is told exactly what it is told with no terrain source. ANZ115's case is held at
12,000 and then given the rest. No test of another finding was altered.

**Open.**

- Nothing lower than before is given here. Going below a sector altitude where the
  ground allows it is A96.
- New Zealand's "radar terrain" with an altitude, and any other words a state
  has for a level given for the ground, are not said.
- What tells an aircraft already too low is A92.
- Not looked at: a visual approach, and the turn that clears one. The pilot
  keeps clear by sight.
- Around a summit with no plateau the level can be raised more than once in a
  minute, as each report brings more of it into reach.
- Not verified in the simulator.

## A92: nothing told an arrival it was about to hit the ground

**What was wrong.** A91 keeps what this position gives above the ground. An
arrival that sank below that, or was too low when it arrived, heard nothing. FAA
JO 7110.65 2-1-6 makes the alert a first priority (2-1-2), and Doc 4444 15.7.4
asks it of any radar position.

**What changed** (`terrain_alert.go`), on `contract.TerrainWatch`, which holds the
figures and why, and the same way as Tower (T57) and Center (C105):

- Every position report of an aircraft on the frequency is looked at first, and an
  alert is said alone. Traffic due an alert on the same report is called on the
  next one.
- It is said once, until the aircraft is clear of the ground, and once more where
  the cockpit never played it.
- What the pilot says within a minute is the answer, and gets silence. For that
  minute, or until it is clear, no descent is given, no turn and no approach, and
  traffic does not stop the climb short.
- An aircraft sent on to a position on this same channel is that position's to
  warn.

**Two forms** (Doc 4444 15.7.4.2). An aircraft going where this position pointed it
is told to climb: on a heading, on the turn onto final, or direct to a fix. The
level is the minimum over the way it is going and the sector it is in, and never
one below the aircraft. It is the assigned level, read back and corrected as one;
the heading stays, and a descent it stopped is owed. Any other is told of the
warning and to check its altitude: on the approach, on a published arrival, on a
visual. So is an aircraft in an emergency, which may have no engines to climb with.

| | Any other | Where this position pointed it |
|---|---|---|
| FAA 2-1-6 | low altitude alert, check your altitude immediately | …, the minimum vectoring altitude in your area is (altitude), climb and maintain (level) |
| NAV CANADA | low altitude alert, verify your altitude immediately, (city) altimeter (setting) | terrain warning, immediate safe altitude (level) |
| ICAO 12.6.1 | low altitude warning, check your altitude immediately, QNH is (setting) | terrain alert, climb to (level), QNH (setting) |
| UK, CAP 413 5.10 | terrain alert, check your altitude, QNH (setting) | terrain alert, climb to (level), QNH (setting) |

The FAA's words hold no climb, so the level is added as an instruction. The setting
is the field's own from a fresh report, and is left out at the flight levels.

A climb on the turn onto final ends the approach, as it does for traffic (A85), and
says "cancel approach clearance". Where the cockpit never played it the approach is
put back, because the pilot is still flying it. It was not put back before, for
traffic either.

**What is expected close to the ground.** An aircraft cleared for an approach, or
on the final of the one it is expecting, is looked at as landing on that runway.
One in a turn is looked at round the turn, and one descending stops at its level.
Beside another field, its own destination or the nearest within 5 NM, an aircraft
this position is not vectoring is taken to be landing there. **The 5 NM is this
console's.** A field with no airport diagram is not watched near.

**Queenstown.** Its RNAV Zulu curves between mountains two miles off the
centreline. ANZ115's whole recorded approach, 2,535 reports over the installed
mesh, raises nothing, and neither does the procedure flown at its published minimum
altitudes from either end. With no runway given to the contract 168 of the 2,535
would have: what keeps it quiet is the landing margins, and inside three miles the
200 feet a mile.

**Over real ground.** `real_ground_live_test.go` (build tag `xplane`) flies whole
arrivals with this module, the installed cycle and the installed mesh, each with
the ground and without. The aircraft is `internal/aipilot/motion`'s, with no wind and no
traffic, from ANZ115's check-in and from three sides each of Kelowna, Salzburg,
Aspen, Ottawa, Minneapolis and Toronto. Nineteen arrivals, no alert in any.

- Ottawa 25, Minneapolis 30L, Toronto 05: every word the same, nine of nine. So
  are ANZ115, Kelowna's three and Aspen's other two.
- Salzburg 15, two of three: 4,100 feet before the localizer and not 4,000. The
  minimum over the join is 4,100.
- Aspen 15 from the southeast: 16,300 feet for the first six minutes and not
  15,700, which was 600 under the minimum on that heading and 2,258 feet over the
  ground. What follows moves by up to a minute.
- Told to keep sinking on a heading, the arrival at Aspen is warned at 14,263 feet
  and levels 730 feet over the highest ground in its cell. At Kelowna it is warned
  at 7,363 and levels 1,119 feet over.

**Tests.** `terrain_alert_test.go`, and `contract/terrain_alert_test.go` for the
figures. The ground check on the intercept given in the base turn (A91), which had
none, is `TestTheInterceptInTheBaseTurnIsNotIntoTheGround`.

**Open.**

- An aircraft cleared for a visual is never told to climb, only to check its
  altitude.
- "Make right three-sixty" carries no element, so an aircraft this console flies
  flies straight on, and this position does not turn it in afterwards: in the
  first live runs two flown without the ground were never turned in again. The
  test now flies the circle. Nothing to do with the ground, and not changed here.
- Aspen's approach was flown at three degrees, which is all `internal/aipilot/motion`
  flies, and not at its published steeper path.
- The level climbed to is not compared with traffic. The traffic alert on the next
  report does that, and does not stop it below the ground's minimum.
- The Spanish, French and Italian words are translations of Doc 4444's. No state's
  own phraseology was read for them.
- Not verified in the simulator.

## A93: it went on vectoring an aircraft that had landed (#1459)

**What happened.** Into Tuxtla on 16 December N508SB was on vectors for the visual
to runway 32, never reported the field in sight, and landed from this position's
frequency at 02:45:17. On the ground it was given five more headings, and at
02:48:01 "request taxi to gate 5" was answered "negative. turn right heading one
four five".

**Why.** The vectors end with the approach clearance, and there was none. Nothing
in what this position does with a position report asked whether the aircraft was
flying. The call was understood as one this position has no act for, but a heading
was still owed its readback, so it was taken for that readback, gone wrong.

Tuxtla has one channel, 118.6, on which one controller is every position. There
was no other frequency to send the pilot to: the call was for Ground, and the
record of who had the aircraft said Approach.

**What changed** (`landed.go`).

- On the ground, nothing is said of this position's own accord but two things it
  always said: the squawk of an emergency asked about, and an approach cleared and
  read back handed to Tower.
- At 30 knots or less the arrival is over, and its vectors, clearance, levels and
  reminders go with it. Faster, it may be touching and going. **The 30 knots is
  this console's.**
- Where Ground is on this channel, the aircraft is passed to it then, without a
  word, and the pilot's next call is Ground's.
- Where Ground is on another, a pilot who calls is told "contact Ground" and its
  frequency, whatever they asked for. So is one who was never an arrival here.
- A mayday, a radio check and an acknowledgement are answered as before, and a
  runway named in a mayday from the ground is not taken for one to be vectored to.
- With no tower there is no Ground. A question is looked into as before, anything
  else is "roger", and nobody parked is given a heading, a level or an approach.
  The same goes for a field within the terminal area other than this one, further
  than 3 NM from this field's reference point.
- The buttons for an approach go, and "Request taxi" is the one expected where
  Ground is on another channel.
- Back in the air the aircraft is worked again from its next call.

**Tests.** `landed_test.go`. The end of N508SB's recording was also replayed
through the whole console, with the aircraft in this position's hands as it was on
the day: nothing is said after touchdown, and the taxi request reaches Ground,
which asks for the callsign because the transcript has it as "5, 08, CRO Bravo".

**Open.**

- For two minutes after an instruction that wants a readback, routing brings a
  call on a shared channel back to the seat that gave it. Closed by A94.
- An instruction already on its way to the cockpit at touchdown is still heard.
- Not verified in the simulator.

## A94: the call is given to Ground, not sent back to the pilot (#1460)

On a channel shared with Ground, a pilot who called this position after landing was
told "remain this frequency" and had to ask again, which could happen until the two
minutes were up. They had already asked. The call is now given to Ground with the
pilot's words, as Tower does (T58), and Ground answers it (G91). Nothing is said
here, and that silence ends the wait.

A call in doubt goes to Ground too, which judges it for itself, and so does a
request behind a readback of the last heading. A readback alone is still met with
silence. Where Ground has a channel of its own the pilot is told to contact it, as
in A93.

Tests: `landed_test.go`.

## A95: a level said with a heading was in feet over the transition altitude

Flown into Zurich over the simulator's ground (#1458): "fly heading three one zero,
descend and maintain one one thousand six hundred", for FL116. The level an
extension carries (A37), and the one said again to an aircraft that stopped above it
(A83), were said in feet and in the FAA's words at every field. They are said now as
every other level is: a flight level above the transition altitude, and "descend to"
where the state says that.

Tests: `level_words_test.go`. `test/scenario` also took "flight level zero niner
two" for a level that was not said, which stopped every flown arrival at a field with
a transition altitude under 10,000 feet.

## A96: in mountains every arrival was held at the sector altitude (#1458)

**What was wrong.** A sector altitude is one number for a slice of a 25-mile
circle, and in mountains it is the number of the highest of them. Into Kelowna it
held an arrival at 9,700 feet down a valley whose ground allows 6,800. That is
above the glidepath where final is joined, so it was turned in a circle to lose
the height, or taken further out.

**What changed** (`terrain.go`, from `belowSectors`). Step 5 of
`docs/architecture/terrain.md`. At a field in mountains an arrival being vectored
is kept over the ground along its way instead of at the sector altitude.

- **Which fields.** One with published sector altitudes and ground that changes by
  more than 3,000 feet within 10 NM, somewhere within 25 NM of it, in the
  simulator's mesh. The United Kingdom and Australia have one height and no
  mountainous figure, so it is never done there.
- **How low.** All of the ground there counts as mountainous and is kept 2,000 feet
  under, the plain beside the mountain too, because the mesh has no masts. Never
  higher than the sector altitude unless the ground itself asks for that (A91).
  Where the mesh does not answer, the sector altitude stands.
- **Only where this position points the aircraft.** One flying its arrival has that
  arrival's altitudes, and a lower level cancels them. The first version did it,
  and into Salzburg on NUBR3R passed 370 feet over a mountain.
- **The base is looked at from the downwind.** Into Kelowna an arrival brought down
  to 8,100 feet had to be climbed to 8,700 for its base.
- **A level is for the whole of a heading.** It is lowered only over as long as the
  heading may be flown (six minutes, or 30 seconds past the final course) and for a
  base from anywhere in the next five miles, and one that has to be raised is raised
  for all of that at once. Not lowered during a three-sixty. Before this, two
  arrivals into Eagle and one into Innsbruck were 550 to 650 feet under the minimum
  while they climbed back to it.
- **Steps worth saying.** The next level is given within 500 feet of the last, and
  one that does not reach where final is joined only when it is far enough down.
  Salzburg had five in a minute. **These figures are this console's.**
- The alert for an aircraft too low (A92) uses the same minimum there.

**Flown** by an aircraft that does as it is told, over the simulator's ground, on
main and with this and A97: 165 arrivals into 55 fields. 81 hear the same words,
among them every one at the 14 fields with no mountains near that were looked for
(Miami, Chicago, Amsterdam, Singapore and so on) and all in the United Kingdom and
Australia. The other 84:

| | Main | With A96 and A97 |
| --- | --- | --- |
| Under its state's minimum on a heading, by more than 100 feet | 0 | 0 |
| Joined final more than 300 feet over three degrees | 10 | 3 |
| More than 1,000 feet over | 7 | 0 |

They reach Tower 2 minutes 28 seconds sooner on average, 51 of them by more than a
minute, and 13 more than a minute later. Each hears one more transmission. Some of
those are aircraft main cleared straight onto the final too high, such as SPANE8
into Salt Lake City, 1,357 feet over.

**Tests.** `below_sector_test.go`. `TestArrivalsOverTheRealGround` flies 38 of them
and fails on one under the minimum on a heading.

**Open.**

- An approach that turns all the way down (A89) still begins at the sector
  altitude: ANZ115 into Queenstown is given 11,400, as before.
- A mast is not in the mesh, and takes what it is tall off the 2,000 feet.
- Into Eagle's 25 from the north-east it took 33 minutes where it had taken 16,
  because its ILS comes down at 3.8 degrees and was taken for three. At the
  published angle (A97, #1465) it takes 11, in four transmissions.
- Not verified in the simulator.

## A97: every final was taken for three degrees (#1458)

**What was wrong.** Where final is joined depends on where the glidepath is at the
altitude held until established (FAA JO 7110.65 5-9-1). The localizer to Aspen's
15 comes down at 4.55 degrees, and was taken for three, so an arrival at 13,600
feet was sent five miles further up the valley than the approach asks.

**What changed** (`steep_final.go`). Step 6 of `docs/architecture/terrain.md`. A
final published at more than 3.7 degrees is worked at that descent, drawn back from
the altitude at the runway or the missed approach point. Everything else keeps
three. In cycle 2612 that is 628 of 31,442 approaches, 56 of them ILS or GLS.

**The angle is the published one** (#1465). CIFP and the Navigraph export both give
it on the leg, and navdata decodes it as `ProcedureLeg.DescentDeg`; three approaches
in the cycle publish none. At first it was worked out from the altitudes at the final
approach fix and the runway, which cannot be done for an ILS or a GLS: the altitude
at its fix is where the glidepath is met from, not a point on it, and 317 of 6,332
would have read steep that are not, every ILS into Toronto among them.

**The design's other half was not done.** An aircraft at or below the altitude it
joins at is still never "too high" (`excessFt`). Taking that out was tried: it added
turns away or a three-sixty to nine of the 26 arrivals flown, six of them at flat
fields, to lose height the procedure itself publishes. In mountains A96 takes away
most of the reason for it, because the altitude joined at is lower.

**Tests.** `steep_final_test.go`.

**Open.**

- Not verified in the simulator.

## A98: "verify your altitude" over the threshold of a parallel

**What happened.** Replayed on 16 December, AC21 was told "low altitude alert, verify
your altitude immediately" 90 feet up, crossing the threshold of Montreal's 06L on a
normal landing that nobody here had cleared.

**Why.** Two faults in which runway the alert (A92) measures an aircraft against.

- Any final within a mile of it counted as the one it was on, and the nearest
  threshold ahead won. 06R is 0.8 miles from 06L and begins further on, so from 06L's
  threshold it was 06R's final, more than a mile short and 90 feet up. An arrival
  expecting 06R and landing on 06L was warned from 250 feet.
- With no clearance, an aircraft stopped being one that is landing at the threshold,
  and the last of its descent was flown on for 40 seconds, past the end of a short
  runway and into the ground.

**What changed** (`terrain_alert.go`, `contract.TerrainRunway.Lined`). With no runway
named it is the one whose centreline the aircraft is nearest, until its far end. One
too low for the runway it was given is looked at again on that one. Lined up with a
runway of this field and within five miles of it, it is landing, cleared or not. Tower
had the first fault too (T60), and Center, at 17 of those landings, now one.

**Flown** through this position's own code over the simulator's ground, three degrees
to the wheels touching, at 1,052 runways with a published glideslope:

| | Warned before | Warned now |
| --- | --- | --- |
| Cleared to the runway it lands on | 0 | 0 |
| Not cleared, that runway expected | 159 | 0 |
| Not cleared, another expected | 224 | 1 |
| Cleared to another | 127 | 0 |

The same down to 200 feet and round again: 0, 1, 76 and 123 before, and 0, 0, 1 and
0 now. The one left is Beijing Daxing's 29R, with another runway expected.

**Tests.** `TestALandingOnOneOfTwoParallelsIsNotAlerted`,
`TestTouchingDownUnclearedIsNotAlerted`.

**Open.** Not verified in the simulator.

## A99: an answer that never went out stood as given

**What happened.** Flying the timetable at Los Angeles on 24 December, CPA2090 went
around, called, and was answered "turn right heading zero seven zero, climb and maintain
three thousand six hundred, vectors ILS runway two five left approach". Its reports had
stalled when the channel came free 104 seconds later, so the answer was not sent. Nothing
more was said to it. It was still flying level away from the field fifteen minutes later.

**Why.** What this position says of its own accord is taken back when nobody hears it
(`stale_decisions.go`). An answer to a pilot was not, so the heading and the vectors stood
on record, and every report after it found an aircraft already on vectors.

**What changed** (`answered`). An answer with a heading, a level or a speed in it records
the state before it (`approach.answered`), and goes back to it when the answer is not
delivered. A missed approach reported in the same call is kept: the approach is over
whether or not the pilot heard the reply. An answer still has no lifetime, and nothing
waits on one that it did not wait on before.

**Tests.** `TestAnAnswerThePilotNeverGotIsGivenAgain`. Not verified in the simulator.

## A100: two bases toward each other, each arrival thinking itself first

**What happened.** Flying the timetable at Los Angeles on 25 December, SKW5426 was
turned base from north of 24R's final and, 57 seconds later, SWA2536 from the south,
both at 4,000 feet. They met 1.4 NM apart. Both were sent out again and turned back in
together, into two more arrivals. Four pairs came inside 1.5 NM in six minutes, the
closest 0.2.

**Why.** Two things, both in the sequence `baseWaits` asks.

1. SKW5426 was flying in to its downwind at a slant, 38° off it. The sequence knew an
   arrival only on the final, converging on it, within 30° of the downwind, or pointing
   at the field, so this one was in nobody's sequence.
2. The two were abreast: 20.7 and 20.1 miles to go. Who was ahead was read off those
   miles, and every turn changes them. By the second decision the order had turned
   round, so each was first when it was asked about.

**What changed.** An aircraft the shared record says Approach is working is in the
sequence anywhere it is vectored onto this final, whatever way it points
(`speed.go`, `inPattern`). Of two arrivals from the two sides within five miles of each
other, the one with the lower flight ID is ahead, whoever has the fewer miles
(`opposite_base.go`, `oppositeAhead`). The other is kept a thousand feet up, or its base
waits, as before (A86).

**Tests.** `TestTwoArrivalsAbreastOnOppositeSidesAgreeWhoTurnsFirst`, with the positions
from the flight.

**Open.** Two from the same side still take their order from the miles. Not verified in
the simulator.

## A101: two arrivals turned onto one final together, 33 miles out

**What happened.** Simulated Los Angeles, 25 December 2026. AAL774 from the south of 24R's
final and UAL2808 from the north were cleared for the ILS fifteen seconds apart, both at
4,000 feet, on two Approach positions. They joined within 0.2 NM and flew the whole final
on top of each other, until Tower sent both around.

**Why.** Past the last base, `baseWaits` lets a base be given whoever is opposite. The turn
onto final then asked only for traffic within four miles beside the final, and AAL774 was
farther. UAL2808 was nearer, but flying along the final's course three miles beside it,
which reads as an arrival to a parallel.

**What changed** (`turnOnWaits`). The turn onto final also waits for the arrival that is
ahead from the other side (A100), at the same altitude and within four flying miles,
however far beside the final it is. The one that waits is extended or orbited, as for any
other traffic on the final.

**Tests.** `TestTwoArrivalsLevelOnOppositeSidesAreNotBothTurnedOn`, with the positions from
the flight. Not verified in the simulator.

## A102: a clearance taken back, then heard

**What happened.** Simulated O'Hare, 25 December 2026, some twenty arrivals on each Approach
channel. AAL3155's visual clearance waited 82 to 90 seconds to be said, three times over.
Each time Approach had taken it back at 60 seconds as never heard. The pilot heard them and
flew the approach. Approach had no clearance on record, so it never handed the aircraft to
Tower. With no landing clearance it went around, and flew the runway heading for the next
two hours. At least a dozen others show the same clearances, taken back and then said.

**What changed** (`coordination.go`, `heardAfterAll`). A clearance that is heard after it was
taken back stands again, and its readback is waited for as usual. Not where the aircraft has
been cleared again or put on vectors since, because those are said after it.

**Left as it is.** The channel is overloaded: see issue #1518. An arrival that goes around
while still with Approach is not sequenced again until its pilot says so.

**Tests.** `TestAClearanceSaidAfterItWasTakenBackStands`. Not verified in the simulator.

## A103: arrivals to different parallels all at one altitude (#1518)

**What happened.** Simulated O'Hare, 25 December 2026, landing 27R, 27C and 28C. Every
arrival was vectored at 4,000 feet until established, whichever runway it was for. Where
two streams crossed there was nothing between them: of 59 pairs that came inside 3 miles
and 1,000 feet, more than half were bound for different parallels.

**What changed** (`parallel.go`, `riseFor`). Aircraft turning on to parallel approaches are
a thousand feet apart until established (7110.65 5-9-7). Of the parallels the field's
configuration lands on, every other one from the left is joined a thousand feet higher.
The join moves out with it, to where the glidepath is at that altitude. The runway in use
now says every end its configuration lands on (`contract.RunwayInUse.Arrivals`).

**With it** (outside this package). An arrival is given a parallel on the side it comes
from (`internal/runwayinuse/side.go`), and the console's own arrivals are put in the air
two minutes apart per runway, not five miles (`internal/fleet/metering.go`).

**Left as it is.** With three parallels the two outer ones share an altitude. A field with
no authored configuration names no other runway, so nothing is raised there. A direct
clearance to a published fix keeps the published altitude, and a visual gives none.

**Tests.** `TestEveryOtherParallelBeingLandedOnIsJoinedAThousandFeetHigher`,
`TestTheEndsAFlowLandsOnAreNamed`. Not verified in the simulator.

## A104: a turn onto final said a minute after it was decided

**What happened.** Simulated Los Angeles, 25 December 2026. FFT3303 was flying away from the field,
ahead of UAL2434, and was cleared for the approach with the gap there. The channel was busy, and
the clearance was heard about a minute later. FFT3303 had flown out to where UAL2434 was turning in,
and the two flew the 24R final 0.1 miles apart for nearly six minutes. Clearances there waited 46
seconds or less nine times in ten; at O'Hare, 98.

**What changed** (`turnedOnFor`). A turn onto final still waiting for the channel after 30 seconds
is dropped and decided again, where a heading has 60. It keeps its place in line.

**Tried and taken out.** Holding the turn wherever a minute's delay would lose the gap. In
`TestFiveArrivalsAtOnceIntoWashingtonAllReachTower` that sent arrivals back out across each other:
the closest two came was 0.4 miles, against 3.4 without it.

**Test.** `TestATurnOntoFinalIsNotSaidHalfAMinuteLate`. Not verified in the simulator.

## A105: a visual cleared to an aircraft flying past the field

**What happened.** Simulated O'Hare, 25 December 2026, two runs. DAL1147 called late, abeam the field at
18,000 feet. It reported the field and was cleared for the visual. The clearance was slow to be said, and
was given again 7 and 15 miles past the field, still flying away. A visual ends the vectors, so nothing
turned the aircraft round. Other arrivals did the same.

**What changed.** A visual is held (`pastJoining`) for an aircraft too high to come down in the miles it
has left, or flying away from the runway and not beside it on a downwind. One that was never heard is said
again only if it could still be given. An arrival that has reported the field and cannot be cleared for the
visual is now vectored (`startVectors`). Before, the report alone stopped the vectors, so one held back for
the arrival ahead was not turned either.

The visual given with the turn onto final does not ask which way the aircraft was flying. On a base the
runway is often a few degrees behind the wing, and in a trial flight seven such arrivals were given the
instrument approach instead.

**Tests.** `TestNoVisualIsClearedToAnAircraftFlyingPastTheField`,
`TestALostVisualIsNotSaidAgainPastTheField`, `TestTheVisualComesWithTheTurnFromABaseLeadingAway`, `TestAVisualIsClearedOnTheDownwind`. Not verified in the
simulator.

## A106: turned in, sent back out, and turned in again (#1518)

**What happened.** Two simulated flights of O'Hare, 25 December 2026, landing 27R, 27C and 28C. Of 64
arrivals that came within 40 miles in the second, 36 were never cleared for an approach in 75 minutes. They
were given a base, sent back out for want of a gap on the final, and given a base again, on a channel in use
four fifths of the time. Of the turns back out, 26 of 105 in one flight and 37 of 109 in the other had only
aircraft for another runway in the way.

**Why.** Two things, both in how the gap is judged.

1. An aircraft turning on to a parallel a mile away was taken for one joining this final.
2. A base looked for the gap only among aircraft within four miles beside the final. One just turned in
   farther out was not seen until the base had been given.

**What changed** (`final_gap.go`). An aircraft the field gives another runway does not hold the gap, where that
runway is a parallel at least 4,300 feet away and the two are a thousand feet apart (`gapFor`, 7110.65 5-9-7).
At the same altitude it still does, and so does one whose runway is not known. A base also waits for an arrival
to this runway already turned in from the same side that will reach it less than four miles ahead
(`followsClose`).

**What it is worth.** Asked again about the decisions in those two flights, the first rule frees 17 of 105 and
25 of 109 of the turns back out. The second holds 28 bases that ended in one, and 5 that led to a clearance.

**Left as it is.** Most turns back out are for an arrival to the same runway. Traffic alerts take up to a third
of the channel, nearly all with no instruction, because two aircraft level at 4,000 feet are offered only a
descent.

**Tests.** `TestAnArrivalToAnotherParallelDoesNotHoldTheTurnOntoFinal`,
`TestABaseWaitsForTheArrivalJustAheadFromTheSameSide`. Not flown, and not verified in the simulator.

## A107: two arrivals level with each other, and no level to give either (#1518)

**What happened.** Simulated O'Hare, 25 December 2026, the first 101 minutes. Of 235 pairs of arrivals that came
inside 3 miles and 1,000 feet, Approach foresaw 192, typically over a minute ahead, and gave a level in nine. 198
pairs were level with each other. SKW5674 and RPA3565, both at 4,000 feet, were each told of the other 65 seconds
ahead, and met half a mile apart.

**Why.** A level aircraft has no climb or descent to stop short of the traffic. The way out was looked for below it,
unless the traffic was more than 100 feet lower (`resolution`), and a descent is never given (`mayResolveTo`).

**What changed** (`level_climb.go`). One of the two is climbed to the next thousand feet, 1,000 above the traffic
(7110.65 4-5-1), as an ordinary instruction with the traffic it is for. If the first word is a safety alert, the climb
goes with it. Its own level is owed, and comes back as any other does (A12).

- **Which one.** The one with the higher flight ID, whoever works the two. Nothing else on both sides' record is the
  same for both: distance changes between two reports, and 144 of the 235 pairs were on two positions. If that one may
  not climb, neither does.
- **Never** one cleared for its approach, established or turning on, in distress, passing through, already owed a lower
  level, with an instruction still waiting for the channel, or climbed for this in the last five minutes.
- **The level is free.** Nobody at it, or climbing or descending toward it, within six miles now, and no loss predicted
  there until three minutes after it is reached, on the present heading, on the last one given, and down the final.
- **It is this position's airspace**, where the aircraft is and two minutes ahead. Where that is not known, no climb.
- **It can come down again.** After eight more miles at the higher level there are still three miles for each
  thousand feet down to where the approach is joined.
- It is dropped if not said within 45 seconds, not 90, because someone else may have come to the level.

**With it** (`turnAgain`). A level said after a heading leaves no heading on the record, and an arrival with none was
not turned again however far it flew. The climb and the descent after it made that more common: in the streams below, 20 of 600
arrivals never reached Tower, against 10 without the climb. It is now turned like any other, and 9 of 600 do not.

**With the climb to the join** (A109). One climbed from below the join is owed the join, not the level it left, or it
would be brought down and sent up again. And an arrival below the join is not climbed to it while the other of a level
pair is the one to climb (`otherIsClimbed`), or both could go up together. In three of the recorded pairs, where that
other one could not be climbed, this keeps the first one low until the traffic is past.

**What it is worth.** Asked again about the recorded pairs, it climbs one aircraft in 43 of 235. In 21 of them the higher
level is inside the airspace published for O'Hare's Approach, and only those are given. In 3 of the 21 another aircraft
came inside 3 miles at the new level within two minutes (6 if the climb is heard 45 seconds late). Left where they were,
10 of the 21 met a third aircraft as well as the traffic. The six miles
is a trade, measured before the airspace was asked: at five 8 of 56 met somebody, at six 3 of 45, at eight 1 of 24.

In 75 generated streams of eight arrivals into Washington, on the flight model of
`washington_flow_internal_test.go`, safety alerts fell from 779 to 425, and streams in which two aircraft came
inside a mile from 64 to 41.

**Left as it is.**

- Most of the pairs. Someone is already at the next thousand feet in 70 of them, the one to climb is cleared in 21, and
  40 are not foreseen by that one. The climb is no substitute for spacing.
- Many arrivals were 30 miles out, beyond the published airspace, where no climb is given.
- Two aircraft in two different pairs, decided in the same instant, can be climbed to one level. Each is on the shared
  record a moment later, and the next report sees it.

**Tests.** `TestOneOfTwoLevelArrivalsIsClimbed`, `TestTwoPositionsNeverBothClimbTheirs`,
`TestAClimbForLevelTrafficThatIsNotGiven`, `TestAnArrivalClimbedAndBroughtDownIsStillTurnedAgain`,
`TestAnArrivalBelowTheJoinWaitsWhileTheOtherIsClimbed`, `TestAnArrivalClimbedFromBelowTheJoinComesDownToTheJoin`. The Washington
flights now know their airspace, so they are flown with the climb. Not flown at O'Hare, and not verified in the simulator.

## A109: below the altitude its final is joined at, and never climbed to it

**What happened.** Simulated O'Hare, 25 December 2026, landing 27R, 27C and 28C. 27C is joined at 5,000 feet
and the two beside it at 4,000 (A103). SKW4707 and UAL2414 went around from 27C with Tower and came back to
Approach climbing to 4,000. Each was told "turn right heading zero niner five, vector for visual approach
runway two seven center", with no altitude, and was still at 4,000 some fifteen minutes later, among the
arrivals to 27R and 28C. Twelve more vectors in that flight left an arrival low the same way.

**Why.** The first vector gave an altitude only to an aircraft above the join. Only a pilot who reported the
missed approach to Approach was climbed (`missed.go`). Every later heading then kept the altitude never given.

**What changed** (`climb_to_join.go`). An arrival put on vectors 300 feet or more below the join is climbed to
it with the heading, after the check a descent gets along that heading, and no lower than the ground there
allows. Where traffic is in the way it goes as far up as is separated. Where that is no higher than it is
already going, it gets the heading alone. While it is on vectors and not cleared, every report looks again
(`climbToJoin`), so the climb comes once it is clear. That also catches an arrival left low by a change of
runway, or by the field starting to land on a parallel.

**Why this way.** The climb is not recorded as a level owed: that outlives the vectors, and an aircraft cleared
for its approach must not be told to climb. A heading is never held back for the climb, because the aircraft
would fly on with nobody turning it. It waits a minute after a traffic alert. It is not given on a base so close
in that the aircraft would meet the final above the glidepath, nor to an aircraft in distress.

**Left as it is.** The altitude given to a pilot who reports the missed approach (`missed.go`) is not checked
against traffic. Vectors to a runway with no instrument approach have no altitude to join at, so none is given.

**Tests.** `climb_to_join_test.go`. Not flown, and not verified in the simulator.

## A108: two arrivals turned in side by side onto one runway

**What happened.** Simulated O'Hare, 25 December 2026. SKW5414 was cleared for the ILS to 27R. Forty-five
seconds later SKW6204, a mile and a half beside it and a thousand feet below, was cleared for the same one.
They flew the final together, at the end within 0.1 miles and 100 feet of each other.

**Why.** An aircraft flying along the final's course three quarters of a mile or more beside it was taken for
one established on a parallel (`joinsWith`). SKW5414 was, though the field had given it 27R.

**What changed** (`final_gap.go`). That aircraft is in the gap when it is known to be landing on this runway: it
is in this runway's sequence, and the field gives it this runway (`gapFor`, `landingHere`). One landing on a
parallel holds nobody from there, as before, and A106's rule for parallels is unchanged. One whose runway is not
known is still taken for a parallel's while it flies along the course beside the final, and for this runway's when
it is turning toward it.

**What it is worth.** Asked again about the first 101 minutes of that flight, the rule holds 13 of the 67 turns onto
final it had passed, and one base of 229. All 14 were for an arrival to the same runway within four miles. In two of
the turns the other aircraft was already cleared: SKW5414, and one that came within 3.2 miles of the aircraft turned
in. In the other 11 it was not. Three of the 13 turns ended with two aircraft on the final inside three miles (the
two of this pair, and RPA3454 with SKW6198, 1.2 miles). Five clearances were never heard.

**Left as it is.** Two arrivals neither of which is cleared now both wait in this case too, as they already did in
every other. Who should go first is a separate question. Of the turns that still pass, most of those with such
traffic near have it flying away on a downwind, or more than four miles beside the final. Whether one flying away
will be turned in ahead cannot be told from where it is, so holding for it would hold turns for nothing. Holding the
turn as a base is held (`followsClose`) was tried on the same flight and left out: it held only three more turns, too
few to show that it helps.

**Tests.** `TestAnArrivalToThisRunwayBesideTheFinalHoldsTheTurn`, with the positions from the flight. Not flown, and
not verified in the simulator.

## A111: a clearance out of date before its turn on the channel

**What happened.** Simulated O'Hare, 25 December 2026, the first 170 minutes. 62 of 165 approach clearances were never
heard. Every one was dropped, still in line for the channel, at the end of its 30 seconds (A104). None was withdrawn by
a rule, refused, or sent to an aircraft off the frequency. SKW5674's, at minute 24, was behind three older instructions.
SKW5680's was decided five times in three minutes, from minute 79, before it was heard.

| | Heard (103) | Never heard (62) |
| --- | --- | --- |
| Nobody ahead in line when it was decided | 74 | 6 |
| Three or more ahead | 6 | 39 |
| Channel in use, the five minutes before, median | 65% | 74% |
| Decided to first word, median and 90% | 11 s, 27 s | |

45 of the 62 were on one channel, KORD_APP, which lost 45 of its 79.

**Why.** Instructions are said in the order they were decided, and one worked out again keeps the first one's place. A
heading may wait 60 seconds and a level 90. The turn onto final may wait 30, and joined the back of the same line. On a
full channel it was the first to be out of date.

**What changed** (`stale_decisions.go`, `turnOnAhead`). The turn onto final takes a place in line two minutes earlier
than it was decided, ahead of the headings, levels and answers waiting. It lives 30 seconds as before, and one out of date
is still dropped and decided again. So it is said sooner after it was decided, never later. Safety alerts still go first.
It stays at the back while the aircraft has an instruction still to hear or read back (`nothingOutstanding`), which
would be flown after the turn. That was so for 4 of the 62.

**What it is worth.** In 55 of the 62, an instruction it would now go ahead of was said within the 30 seconds; with one
minute instead of two, 32. In 200 generated streams of fourteen arrivals into Washington on one channel, on the flight
model of `washington_flow_internal_test.go`, clearances never heard fell from 2,149 of 4,816 to 347 of 3,210, pairs
inside 3 miles from 4,367 to 3,679, and arrivals that reached Tower rose from 2,530 to 2,705 of 2,800. In 600 streams on
quieter channels fewer clearances were lost, and separation did not change.

**Left as it is.**

- The channel is still full. What waits longer now is headings, levels and answers, by one clearance each.
- One that is out of date is noticed only when the line reaches it: in a quarter of the 62 more than 30 seconds later,
  with nobody turning the aircraft meanwhile. That is in `internal/transmission`.
- The flight ran at three times real speed. Words take as long either way, so the line is the same at real speed, but
  the pauses between them are shorter there. With no real pilot on the channel nothing waits for it, at any speed.

**Tests.** `turn_on_place_internal_test.go`, with SKW5674's position from the flight. Not flown at O'Hare, and not
verified in the simulator.

## A112: an arrival never worked again after its three-sixty

**What happened.** Simulated O'Hare, 25 December 2026. In run 16, up to minute 101, five arrivals were told nothing more
after a circle, or for a long time after one, and flew on. Three different things stopped them.

| | Reports to Approach after the circle | What stopped the next instruction |
| --- | --- | --- |
| SKW6228 | 943 | `turnAgain` passed over it because its last instruction was a circle |
| SKW4739 | 201 | the same, once it had waited for traffic and crossed the final |
| GJS4554, SKW5976 | none to five in two minutes, where the aircraft sent 60 | reports lost before Approach. The few that came were passed over because a level had replaced the heading, which A109 has mended |
| DAL1147 | one in 23 minutes | reports lost before Approach, after the circle and a turn back out |

In run 17 five arrivals went five minutes or more. Three (UAL2465, RPA4649, SKW5105) were passed over in the same way, until
a new level replaced the circle on the record, and had reports lost too. The other two (RPA4388, SKW5997) were mostly
waiting for traffic on the final.

**Why.** `turnAgain` takes up an arrival whose vectors no longer lead to final. It left out one whose last instruction was
a circle, so as not to turn it in the middle of one, and did so for ever.

**What changed** (`circling`, `turnAgain`). The circle holds it back only until the aircraft is on the heading it left, or
four minutes after it was told, which is time for a slow one. After that it is given a downwind or a base like any other,
whether it flew the circle or not. A circle is no longer taken for the heading it was given on: an aircraft that
rolled out on another and needs that one is told it. An arrival is given one circle at most each time it is vectored, as before.

**What it is worth.** In 1,200 generated streams into Washington, not used to choose the change, 240 of 11,200 arrivals ended
more than 40 miles away without reaching Tower, 211 of them after a circle. With it 30 did, none after a circle. Those that
reached Tower rose from 10,959 to 11,170. The arrivals brought back are in the traffic again, so there are more close
pairs: inside 3 miles 9,570 and 9,718, inside 1.5 miles 4,429 and 4,521, inside 1 mile 2,863 and 2,938. For each arrival that
reached Tower the number is the same. In the five recorded cases the turn would have come 2 to 17 minutes sooner, and met
nobody inside 3 miles and 1,000 feet in the next four minutes, with the others where they flew.

**Left as it is.** The other 30 in the streams were cleared for their approach, and never worked again. A113 has why. A
heading said twice and not flown is not said a third time.

**Tests.** `next_step_internal_test.go`. One flies an arrival straight on after each kind of instruction, from 160 places and
headings, with the final free and never free, and asks for another within 15 minutes. Not verified in the simulator.

## A110: which of two uncleared arrivals is turned on first (nothing changed)

**What was measured.** Two simulated flights of O'Hare, 25 December 2026, landing 27R, 27C and 28C: run 16, minutes 0 to
101, and run 17, to minute 170. Over the same 101 minutes they had the same rate of close pairs, 20.0 and 20.3 in ten
flight hours. Close pairs follow the number of low arrivals not yet cleared (r = 0.93 and 0.88). In run 17, 165 turns
onto final became a turn back out, 155 of them for another aircraft. In 89 every aircraft in the way was itself not
cleared, and in 72 of those the two were each waiting for the other. In run 16 it was 101, 99, 57 and 41.

**Tried and taken out.** Of two arrivals to one runway, neither cleared, one goes first: by flight ID, as in A100, or by
miles to go with a margin of four. The other does not hold its turn if the two are predicted to stay 3 miles or 1,000
feet apart for 90 seconds.

- It changed 7 of the 155 turns, and 1 of the 99. In all 8 another aircraft came inside 3 miles and 1,000 feet of the
  path the turn would have flown. In 2 that was the one told to wait, once at 1.5 miles.
- In 2 of the 8 the aircraft passed over had already been cleared, 27 and 62 seconds before.
- In 300 generated streams of each of three kinds into Washington, arrivals reaching Tower went from 3,483 to 3,521 of
  3,600, 2,377 to 2,377 of 2,400, and 2,360 to 2,379 of 2,400. Pairs inside 1.5 miles went from 1,929 to 1,879, 500 to
  506, and 967 to 945. That is too little to set against the turns above.

**Why it was left out.** A position cannot see that another aircraft has been cleared. What the positions share holds
levels only, so "not cleared" is a guess from where an aircraft is and how it flies, and the guess was wrong in a
quarter of the turns it changed. Even with that known, the one that waits is too often already in the way: with flight
ID choosing, it came inside 3 miles and 1,000 feet in 53% of the turns freed.

**What a later attempt needs.** "Cleared for the approach, to this runway" as a shared fact, written when the clearance
is given and taken back with it. That is outside this package. It also needs the one that waits to be sent clear first,
not only held.

**The bases given far out, measured with it.** A base 20 miles out or more waits for nobody (`baseWaits`). In run 17, 327
of 414 bases were given there, and in run 16, 184 of 228. It is a loop: of the 327, 109 were given to an aircraft sent
back out from its turn and 88 to one already that far out after an earlier base; 65 had been carried on past 20 miles
for traffic. Three were too high. 170 of the 327 would have waited nearer in. In run 17 those had 16 close pairs in 100
minutes flown on them, and the far bases with nothing in the way 11. The bases nearer in had 12 to 16, so being far out
is not by itself the cause.

**Tried and taken out.** The downwind carried on to 28 miles for that traffic, only while it stays in this position's
own airspace, clear of the ground, and clear of everybody for two minutes.

- That can seldom be done at O'Hare. Of 163 bases in run 17 that would have waited with a limit of 33 miles, 63 had two
  minutes of Approach's airspace left ahead. With all three conditions 18 bases of run 17 and 10 of run 16 waited, some
  20 seconds each. Projected on, they met 50 aircraft inside 3 miles and 1,000 feet, against 54 turned in at once.
- Without the look at the traffic ahead, 25 bases of run 16 waited and met 74 aircraft, against 64.
- In the 300 streams it was chosen on, it helped a little. In 500 new ones of each kind it did not: pairs inside 1.5
  miles went from 3,320 to 3,267, 863 to 857, and 1,515 to 1,490, none of them more than chance. On the busiest kind 173
  streams were better and 174 worse, and arrivals reaching Tower went from 5,835 to 5,823 of 6,000.

An aircraft that far out has nowhere to wait. The loop has to be broken before it, by fewer turns back out.

**Tests.** None: no code changed. Not flown, and not verified in the simulator.

## A113: cleared for the approach, and never worked again

**What happened.** Simulated O'Hare, runs 16 and 17 of 25 December 2026. Four arrivals were cleared, did not land, and flew
on. All four had seemed to be pilots who did not join. None was.

| | Heard its clearance | What stopped the next instruction |
| --- | --- | --- |
| CAO3107 (16) | no | The readback clock withdrew it 40 seconds before word came that it was never said. Its vectors were not put back. It flew 250 miles south, and 1,179 reports |
| AAL1460 (17) | no | A level was given 16 seconds behind the clearance. The clearance went out of date in the line and stayed on record |
| UAL2771 (16) | no | It was taken back correctly. Few reports arrived, and the rules of that day gave it no heading. Today's do |
| GJS4554 (17) | yes, and flew the ILS | No report reached Approach for seven minutes, so it was never sent to Tower. It went around by itself, and was still on record as cleared an hour later |

In 1,200 generated streams 30 of 11,200 arrivals were lost, all of them cleared. For 14 it was as for AAL1460. For 15 the pilot
read back the heading before while the clearance waited, and was told "negative" and cleared again, in words that carried no
clearance to the cockpit (`Elements`). For one, a level taken back put back the clearance as it was before it was heard,
so it was never sent to Tower.

**Why.** An arrival with a clearance on record is given nothing more. So it matters that a clearance nobody heard comes off
the record, and that its vectors go back on it. Both depended on nothing else having happened since (`unsay`).

**What changed.**

- A clearance never heard comes off the record whatever was said after it, and the aircraft is back on its vectors
  (`unclear`). So it is when the readback clock withdraws it.
- Putting back a level or a heading no longer changes a clearance that has been heard since.
- While a turn onto final waits for the channel, no level, speed or heading is given behind it (`clearanceWaiting`). Traffic
  alerts and traffic calls still are.
- A readback that does not match a clearance still waiting to be said is of something earlier, and is not answered.
  When a clearance is corrected, the correction carries it to the cockpit.
- An aircraft that heard its turn onto final and is plainly flying away has its clearance cancelled and is given a heading:
  "GJS4554, cancel approach clearance, turn right heading one zero zero" (`not_joining.go`). It has to be 2 miles or more
  from the final and further away in each of four positions over 90 seconds, none more than 10 seconds old. It never
  happens to one established, climbing, with Tower, on a missed approach, in an emergency, or on a visual, a curved or a
  published route, and at most twice to one arrival.

**What it is worth.** In 1,200 other streams 25 of 11,200 arrivals were lost before, and none after: all 11,200 reached
Tower. Close pairs are as they were: inside 3 miles 9,802 and 9,835, inside 1.5 miles 4,570 and 4,578, inside 1 mile 3,033 and
3,042. In the two runs 151 turns onto final were heard. The cancellation would have been said once, to GJS4554, 11.6 miles
west of the field. The nearest any other came to it was 32 seconds of the 90. In 1,791 clearances of the streams it was
never said: with the record right, it is there for a flight like GJS4554's.

**Left as it is.** A correction of a level or a heading, here and at the other positions, still carries nothing to the
cockpit. It matters only to an aircraft the console flies, and those read back by pressing a button, which is never
corrected. Reports lost before Approach are not Approach's to mend.

**Tests.** `not_joining_internal_test.go`, and the case of an approach not flown in `next_step_internal_test.go`. Not verified in
the simulator.

## A115: a climb or descent for traffic, never said

**What happened.** Simulated O'Hare, run 19 of 25 December 2026. Of 183 climbs and descents given to keep an arrival apart
from traffic, 94 were never said. Each is right for 45 to 90 seconds, and went out of date in the line behind headings,
speeds and traffic calls. Those that were said had waited 24 seconds at the median. The 491 safety alerts went out at once.

**Why.** Only a safety alert had a place of its own in the line. A climb said as an ordinary instruction (a planned
stop, a climb over the traffic) ranked with every other call to an aircraft the console flies.

**What changed.** Such an instruction is marked (`contract.Separating`) and goes ahead of routine calls and advisories. It
still waits for the channel to be clear. The rule is the transmission package's, for any position that marks one: Departure
and Center do as well (`docs/development/routing-and-delivery.md`). Two things come with it:

- An earlier heading, speed or level the same arrival has not heard goes up the line with it and is said first. In the run
  that was so for 85 of 192. Left behind, "descend and maintain five" would have followed "climb and maintain seven".
- After four of them in a row a routine call is next.

One that still goes out of date goes back to Approach at once, wherever it is in line. Approach puts the record back and
decides again on the next report.

**What it is worth.** The moments the channel was free in the recording, given out again in the new order. Of 98 Approach
instructions with a separation event that were dropped, 83 are said, at a median of 17 seconds and 54 at the 95th percentile.
13 are not needed, because the one before was said. 2 still go out of date. What routine calls lose: 64 more of 2,358 routine
instructions go out of date and are decided again, and 11 more of 193 approach clearances (53 for 42). All 143 handoffs are said,
at 175 seconds for 129 at the 95th percentile. With four times as many separation instructions, all 143 still are.

**Left as it is.** A correction or a reminder of one of these is routine. A spacing turn or speed for the sequence is not
separation, and keeps its place.

**Tests.** `planned_stop_test.go`, `level_climb_internal_test.go`; `separation_test.go` and `stale_test.go` in
`internal/transmission`; `airtime_test.go` in `internal/redis`. Not verified in the simulator.

## A114: arrivals waiting for their base, level with the ones turning in

**What happened.** Simulated O'Hare, run 19 of 25 December 2026, the first with controllers seeing current positions. 219
pairs of arrivals to one runway came inside 3 miles and 1,000 feet for 12 seconds or more, 186 of them to 27C. 188 pairs were
level with each other, 144 of them at the 5,000 feet where 27C is joined.

**Why.** Each pair was put down to the first of these that fits, from its last three minutes. "On time" means heard ten seconds
after it was decided, and flown from there with the other aircraft where it was. Flown with what was heard, when it was heard,
the same model gives the loss in 147 of the 219. Among those 147 the shares are much the same.

| | All 219 | The 147 |
| --- | --- | --- |
| A turn, a level or a clearance decided 20 seconds or more before, said late or never, would have kept them apart | 141 (64%) | 89 (61%) |
| Level with each other, called as traffic, no way out given | 50 (23%) | 41 (28%) |
| Level with each other, and not called | 13 (6%) | 7 (5%) |
| Not level | 12 (5%) | 7 (5%) |
| An instruction heard and not flown | 3 (1%) | 3 (2%) |

- **The channel is the largest cause.** In 132 of the 141 one instruction was enough, and in 101 of those it was never said.
  But in 72 of the 132 it would have brought the aircraft within 3 miles of another arrival. So with a free channel some
  60 to 70 pairs go, not 141.
- **27C was shut from minute 95 to the end.** UAL2465 landed and stopped 99 feet from the centreline, behind SKW4991, which
  Ground had told to hold. 28 approaches were sent around for it, nobody else landed on 27C, and it was still being given to new
  arrivals. 133 of the 219 pairs came after that. For each flight hour the rate was the same before.
- **Cleared side by side.** 9 of 157 clearances were given with another arrival already cleared, level and within four miles
  to go. GJS4402 and SKW5976 were, 25 seconds apart, on two positions. It takes the shared fact A110 asks for.

**What changed** (`waiting_level.go`). An arrival that has not been given its base waits a thousand feet above where its final
is joined while another to its runway is down there within six miles. The rest of the descent comes with the base, or as soon
as the other has gone. It takes no more transmissions.

- One established on the final keeps nobody up. Nor does one the field gives another runway.
- An aircraft in distress does not wait. Nor does one less than a thousand feet above the waiting level, or on a curved approach.
- Not where a parallel is joined a thousand feet higher (A103): at O'Hare that leaves out 27R and 28C, whose arrivals would wait
  level with the ones turning in to 27C.

**What it is worth.** 1,500 generated streams into Washington, none used to choose the change:

| | Before | With it |
| --- | --- | --- |
| Pairs inside 3 miles | 31,167 | 29,697 |
| Inside 1.5 miles | 16,406 | 15,741 |
| Inside 1 mile | 11,125 | 10,673 |
| Safety alerts | 46,650 | 45,061 |
| Arrivals that reached Tower, of 19,800 | 19,794 | 19,795 |

All five kinds of stream had fewer pairs at each distance. In the quietest the difference is no more than chance.

On run 19 it is worth little: with the recorded tracks and the higher level, 6 pairs to one runway go and 1 comes. Most there
had been given their base, were sent back out at 5,000 feet, or had gone around.

**Tried and taken out.** Every arrival kept up until its base, whoever is near: on the busiest kind fewer reached Tower, 1,202 of
1,440 in the hour against 1,300. Counting one on the final as well took more pairs off, but the arrival then stayed high beside
aircraft that were no threat to it.

**Left as it is.** One sent back out from its turn stays at the altitude of the join. Alerts that give no instruction took 15% of
the time spoken on O'Hare's Approach channels, and advisories 14% (#1518).

**Tests.** `waiting_level_test.go`. Not flown at O'Hare, and not verified in the simulator.

## A116: no way out for two arrivals but a level

**What happened.** Simulated O'Hare, run 20 of 25 December 2026, before minute 96. Of 160 pairs of arrivals that came close,
41 were seen 15 seconds or more ahead and nobody was given anything to do. 28 of those came inside 1.5 miles and 500 feet.
192 of the 213 safety alerts heard told the pilot of the traffic and no more. RPA3448 and UAL1113, for 28C, were called to
each other, then alerted, and passed 0.18 miles apart at 4,000 feet.

**Why.** Approach could only give a level. Where the level above was taken, or the one to climb had been climbed already, the
traffic was called and the two flew on.

**What changed** (`traffic_turn.go`). Where no level is given for a loss less than a minute away, one of the two is turned,
by 30, 45, 60 or 90 degrees, away from the traffic first: "N102, traffic, eleven o'clock, six miles, four thousand, E75L,
turn right heading zero five zero". It goes ahead of routine calls (`contract.Separating`), and is not said more than 45
seconds late.

- **The heading** keeps the arrival 3 miles or a thousand feet from everybody for two and a half minutes, whether they fly on
  or join the final. It does not come within a mile of a final, its own or a parallel's, or cross one. The ground allows it
  at the level the arrival has. If there is none, the traffic is called as before.
- **One of the two, never both.** Two positions see the same two aircraft and nothing of each other's decision. So it is the
  one with the higher flight ID (A107), except that nobody is turned off a final: if that one is flying down a final, it is
  the other. If the one to turn may not be, neither is. What counts as on a final is wider for an arrival's own controller
  than for the other's, and lasts two minutes after it leaves one, so their pictures may be some seconds apart.
- **Not turned:** one cleared for its approach, on a final or about to be, in distress, on a missed approach, in a
  three-sixty, on a curved approach, or with an instruction still to be said. Nor one whose traffic is not Approach's:
  Departure turns its own.
- **The way back.** It is held on the heading for 40 seconds, and then until the way back is clear of that traffic for a
  minute, two minutes at the most. Then it is given the downwind or the base from where it is, as an arrival sent back out
  is. It is turned for traffic once in three minutes, and three times at the most.

No alert or level waits for a turn. One already owed for any other aircraft is said first.

**What it is worth.** 800 generated streams, 100 of each kind, none used to choose the change:

| | Washington before | with it | O'Hare before | with it |
| --- | --- | --- | --- | --- |
| Pairs inside 3 miles and 1,000 feet | 9,602 | 7,807 | 13,528 | 11,970 |
| Inside 1.5 miles | 5,050 | 3,752 | 6,826 | 5,959 |
| Inside 1.5 miles and 500 feet | 4,436 | 3,214 | 6,273 | 5,448 |
| Safety alerts | 14,539 | 11,352 | 20,236 | 18,065 |
| Arrivals that reached Tower | 6,600 of 6,600 | 6,600 | 8,400 of 8,400 | 8,400 |
| Lost | 0 | 0 | 0 | 0 |
| Minutes to reach Tower, each | 20.0 | 20.2 | 17.0 | 17.5 |

All eight kinds of stream had fewer close and severe pairs; in the quietest O'Hare one the severe ones are no more than
chance. 8,590 turns were given. No pair was ever turned for each other.

On the recording, asked again with the tracks as they were flown: 26 turns, which bear on 45 of the 139 pairs that were not a
matter of the recording itself. Heard 8 seconds after they were decided, they keep 42 of the 45 apart, 23 of the 25 severe
ones among them. The arrivals turned lose separation 15 times, for 112 as flown. Heard after 35 seconds it is 26 of the 45.

**Left as it is.**

- RPA3448 is not turned: no heading was clear for two and a half minutes. Allowing one clear for 90 seconds turns it, and
  keeps 48 of 50 apart on the recording, but the streams then had 4% more severe pairs.
- SKW5997 and UAL763, the same day, are not either. UAL763 was cleared, and the loss was first seen 40 seconds ahead, when it
  is a safety alert. Turning an arrival within the alert was tried. Hardly any heading is clear by then, and nothing was
  gained.
- Two arrivals both cleared still have only a level. So does a pair whose higher flight ID is cleared and not yet on the
  final: the other's controller cannot see that it is cleared. It takes the shared fact A110 asks for.

**Tests.** `traffic_turn_internal_test.go`, `next_step_internal_test.go`. Not flown at O'Hare, and not verified in the
simulator.

## A117: traffic calls that made an instruction forgotten

**What happened.** Simulated O'Hare, run 20 of 25 December 2026, before the channel was slow. UAL1005 was cleared for 28C at
minute 48.2 and called four aircraft in the fifteen seconds after. The clearance was out of date in the line half a minute
later. It was taken back, but the heading and the vectors before it were not put back.

**Why.** Approach remembers the last four things it said and has no word of, to go back to what the aircraft had if one is
never said. The fifth pushed out the oldest, whatever it was. Four traffic calls are enough. In run 20 three instructions never said
had been pushed out before minute 72, and in run 21 six. In the rest of run 21, on full channels, it was 106.

**What changed** (`stale_decisions.go`, `decided`). Four instructions and four calls are remembered, each apart. A call makes
room only for another call. Nothing remembered before is now forgotten.

**What pilots hear.** Nothing new. An arrival whose clearance or heading was never said is worked from what it had, and the next
one keeps its place in line.

**What it is worth.** Generated arrivals at Washington and O'Hare, the same 1,440 streams of 27,000 arrivals before and after, 640 of
them with every call taking twice as long. 26,990 landed before and 26,997 after, and 37,634 pairs came within three miles against
37,389. No harm, and no gain that chance could not give.

**Test.** `TestTrafficCallsDoNotMakeAClearanceForgotten`.

## A118: a turn onto final with no vectors on record never went out of date

**What happened.** The turn onto final is dropped if it is not said within 30 seconds (A104). Some were not dropped at all.

| | Turn decided | Heard after | Where it was then |
| --- | --- | --- | --- |
| UAL1005, run 20 | "turn left heading three zero zero", three miles south of 28C's final | 98 s | flying north, 4 miles past the final |
| | "turn right heading two four five", twice | 93 and 189 s | the second when it was on the final |
| UAL2488, run 21 | cleared ten times from minute 80.9 to 92.0 | the last three 926 to 998 s | 13 to 22 miles past the field |

Up to minute 72 of the two runs this was so for ten turns, and two of them were heard more than 90 seconds late. After it, in run
21, for 14, all heard more than two minutes late. How late they were is the channel. That they were said at all is not.

**Why.** Only an arrival with vectors on record was taken to be told a turn. Two others are: one with none that is placed to join,
and one whose clearance was taken back by the readback clock after 60 seconds in line. For an instrument approach the vectors went back
on record, and for a visual they did not. The visual was then said again as it was, with the heading from where the aircraft had been.

**What changed** (`Clearance.HeadingDeg`, `lifeOf`, `state.go`). A clearance with a heading in it is right for 30 seconds, whatever
is on record. A visual with a turn in it that is taken back is not said again as it was. The next report decides from where the aircraft is:
the visual with no heading if it can fly it from there, or a turn, or vectors round again.

**What happens when the 30 seconds run out.** The record is as it was before the turn, and the next report decides again,
in the place in line the first one had. So the second is among the first to be said. Within ten miles on its final, an aircraft with no vectors on
record is cleared with no heading, and that never goes out of date. In a line longer than a minute the clock takes the clearance back
before the line has reached it. The next one then stands where the first did (`lastInstructed`). At the back of the line each would be taken back
in its turn, and none ever said. If the aircraft was told something else since, the next one waits behind that.

**What pilots hear.** A turn onto final from where they are, or none. A visual with a heading in it that was not heard comes again as the visual
alone, or with another heading.

**What it is worth.** The same 1,440 streams, over A117. Turns onto final heard more than 31 seconds after they were decided went from 823
of 29,012 to 2 of 28,705. 26,997 landed both times, and 37,389 pairs within three miles became 37,193, which is chance.

**Left as it is.** A clearance given in answer to a pilot is said however late, a turn in it or not. So is "cleared direct" to a
fix, and a visual with no heading.

**Tests.** `turn_on_again_internal_test.go`.

## A119: "contact Tower" heard at the runway

**What happened.** Simulated O'Hare, run 21 of 25 December 2026, before the channel was slow. UAL1857, UAL2164 and UAL1113 were on their finals,
cleared, and sent to Tower ten miles out. They heard it 173, 201 and 182 seconds later, less than a mile from the runway. Tower had no
time to clear them to land and sent all three around.

**Why.** The words are decided ten miles out, three and a half minutes from the runway at 170 knots. They joined the back of the line, behind
every heading, speed and level already waiting. In run 20 eight waited over two minutes and just landed.

**What changed** (`handoff.go`, `contactPlace`). "Contact Tower" takes a place in line 90 seconds earlier than it was decided.

- **After the aircraft's own.** If it has been told something it has not heard, "contact Tower" goes just behind that. On Tower's frequency it
  would never hear it.
- **What it can delay.** Each heading, speed, level or answer decided in the 90 seconds before it, by one call: 5 seconds as spoken at O'Hare, 6 at the
  longest. Each arrival is sent to Tower once.
- **What it cannot.** Safety alerts and instructions for separation go first, whenever they were decided. A turn onto final has a place two minutes early
  (A111). It is behind "contact Tower" only if it was decided more than half a minute after it.

**What pilots hear.** "Contact Tower" sooner on a busy channel, and the same words.

**What it is worth on the recordings.** The calls as they were said, with "contact Tower" given the earlier place, first 72 minutes:

| | Run 20 (37) | with it | Run 21 (37) | with it |
| --- | --- | --- | --- | --- |
| Waited, median | 59 s | 12 s | 31 s | 8 s |
| Longest | 172 s | 97 s | 201 s | 97 s |
| Over 90 seconds | 12 | 1 | 6 | 1 |
| Over two minutes | 8 | none | 3 | none |

**What it is worth on generated arrivals.** 1,377 streams of 24,762 arrivals, 640 of them with every call taking twice as long. The time "contact
Tower" waited fell by 44%, and arrivals that heard it within three miles of the runway from 224 to 68. Landings were 24,759 and 24,753.
Pairs under a mile and a half and 500 feet, by field:

| | Before A117 | With A118 | With A119 |
| --- | --- | --- | --- |
| Washington | 6,128 | 6,224 | 5,872 |
| O'Hare | 8,517 | 8,058 | 8,556 |

The rise at O'Hare against A118 alone (z 3.5) did not repeat. On 240 O'Hare streams not used before, with an arrival every thirty seconds and
pairs counted until one of the two lands, there were 8,132 before and 8,128 after. A rise of more than 4% is ruled out.

**A side effect.** On a slow channel in visual weather, an aircraft that has just reported the field in sight can hear "contact Tower" without the
"roger" first: calls dropped because it had already left went from 24 to 356 over 80 streams. Of 72 looked at, 66 were a plain "roger" and 6
traffic calls. None was an instruction.

**Left as it is.** It is still said only once. An aircraft that comes to the runway with no word from Tower goes around, as before. The other handoffs, to
Center and Departure, keep their place.

**Tests.** `tower_place_internal_test.go`.

## A120: "verify readback" said after the readback

**What happened.** Simulated O'Hare, 25 December 2026, two flights together:

| | O'Hare before minute 72 | after it, when calls reached the cockpit late |
| --- | --- | --- |
| Reminders said | 27 | 106 |
| After the pilot had read back | 21 | 85 |

Those 106 took 1,202 seconds of the channel. AAL2999 was reminded at minutes 75.9 and 76.4, read its clearance back at 78.6, and
heard both reminders more than ten minutes after that.

**Why.** A reminder waited in line like any other call, and nothing looked again when it was reached. The second was decided
while the first was still in line.

**What changed** (`reminder.go`). What Departure does since P63, without its marker:
- A reminder may be said for ten seconds after it was decided. One reached later is dropped, and Approach looks again at
  once. A pilot who has read back hears nothing. Nor does one whose instruction was replaced, withdrawn or handed on. One who has not
  is reminded, from the first reminder's place in line.
- One in line at a time. The next window opens when it has been said, and one that was dropped does not count toward the
  two.
- A pilot who is answering just then is waited for, as before.
- With no word of a reminder for four minutes, the next is decided without it.

**When things happen**, from the pilot hearing the words (H), with a reminder that takes five seconds to say:

| | Free channel, before and now | Calls wait 60 s, before | Calls wait 60 s, now |
| --- | --- | --- | --- |
| First reminder decided | H + 20 s | H + 20 s | H + 20 s |
| First reminder said | H + 20 s | H + 80 s, read back or not | from H + 80 s, if still owed |
| Second reminder decided | H + 45 s | H + 45 s | from H + 105 s |
| Second reminder said | H + 45 s | H + 105 s, read back or not | from H + 165 s, if still owed |

Nothing waits for a reminder here. After two the clearance stands, and the handoff to Tower was never held for them.

**Checked against the recordings.** Of the 106 said after the readback, 104 were reached more than ten seconds after they were
decided, and would not have been said.

**Left as it is.** A readback made within the ten seconds, or in the moments the reminder is on its way to the cockpit, can
still be followed by it.

**Tests.** `reminder_test.go`. Not verified in the simulator.

## A123: a turn back out heard too late

**What happened.** Simulated O'Hare, run 22 of 26 December 2026, minutes 24 to 96. An arrival that cannot join its final yet is sent
back out. 91 such turns were heard, a median 24 seconds after they were decided and 45 of them more than 25, and 16 were never said.
EVA608's was decided at minute 44.81 and heard 57 seconds later, JIA5221's at 45.33 and heard 45 seconds later. They came within 0.22
miles at 5,000 feet. Of 29 severe pairs put down to an instruction said late, 15 of the late ones were this turn.

**Why.** Only the turn onto final goes up the line (A111). The turn back out joined the back of it, and until it is heard the arrival
flies on at the final it cannot join.

**What changed** (`stale_decisions.go`, `placeInLine`). It takes a place two minutes earlier than it was decided, as the turn onto final
does. It is right for 60 seconds, as before.

- **What goes first.** Safety alerts and instructions for separation, whenever they were decided.
- **Never ahead of the aircraft's own.** With an instruction still to hear or read back it stays at the back. With traffic called to it and not
  yet heard it stands just behind that call.
- **The base keeps its place.** Said on time it would have kept 2 of 12 severe pairs apart, and this turn 12 of 14.

**What pilots hear.** The turn back out sooner on a busy channel, and the same words.

**What it is worth on the recording.** The moments the channels were free, given out again in the new order, minutes 24 to 96:

| | Before | With it |
| --- | --- | --- |
| Turns back out heard, and dropped | 87, 20 | 96, 11 |
| Waited, median and 90% | 20 s, 50 s | 10 s, 36 s |
| More than 25 seconds | 37 | 20 |
| Clearances heard, and dropped | 85, 36 | 81, 40 |

"Before" is the same model with the old order, which is why it is not quite what was flown. EVA608 hears its turn 10 seconds sooner.
JIA5221 gains nothing: it had been called traffic six seconds before.

**What it is worth on generated arrivals.** 1,280 streams of 24,000 arrivals at Washington and O'Hare, none used before, 800 of them with
every call taking twice as long:

| | Before | With it |
| --- | --- | --- |
| Pairs inside 3 miles and 1,000 feet | 33,027 | 31,838 |
| Inside 1.5 miles | 16,437 | 15,552 |
| Inside 1.5 miles and 500 feet | 14,690 | 13,865 |
| Safety alerts | 47,185 | 45,504 |
| Turns back out never said | 7,019 | 4,693 |
| Turns onto final dropped | 6,929 | 7,039 |
| "Contact Tower" waited, each | 15.3 s | 15.9 s |
| Landed | 23,989 | 23,992 |

The severe pairs are down by 6% (z 4.6). The rise in turns onto final dropped is no more than chance (z 0.8).

**Left as it is.** Going ahead of traffic already called as well, the same streams had 13,343 severe pairs, and JIA5221 would have heard
its turn after 14 seconds. The line says traffic calls to an aircraft the console flies after every instruction in any case. For a real
pilot the call would come after the turn, with a clock position from before it. An answer that gives no instruction, such as "roger", is
not on Approach's record, so the turn can go ahead of one.

**Tests.** `back_out_place_internal_test.go`, with JIA5221's position from the flight. Not flown at O'Hare, and not verified in the
simulator.

## A124: nobody could say why a pair was not turned

**What happened.** Simulated O'Hare, run 22 of 26 December 2026. In 22 severe pairs both flew on and no way out was given. In 12 of
them a moment to turn one (A116) looked open, and for 8 of the 12 nobody could say why nobody was turned. The recording holds what was
decided and not what was left alone.

**What changed** (`not_turned.go`). An aircraft foreseen to lose separation within two minutes, and not turned for it, has the reason in
the outcome: `approach.not_turned`, with the other's track, the seconds and miles to the loss, and one of these:

| Reason | |
| --- | --- |
| `safety_alert_given`, `level_given`, `other_traffic_first` | Something else was said. An aircraft is not turned after an urgent alert for the same traffic |
| `more_than_a_minute_away` | A turn is given within a minute of the loss |
| `not_on_vectors`, `cleared_for_approach`, `on_a_final`, `just_left_a_final`, `circling` | What it is flying |
| `in_distress`, `missed_or_broken_off`, `instruction_still_to_be_said`, `turned_lately`, `turned_often_enough` | |
| `final_not_drawn`, `final_curves` | |
| `other_not_with_approach`, `other_is_the_one_to_turn` | Whose turn it is |
| `no_heading_clear` | With how many of the eight headings came to a final, to traffic, or to ground |

- **When.** Once for each reason: when it changes, and when the pair is over. A pair is over when it is turned, gone, or not foreseen to
  lose separation within four minutes. The counts are from when the reason was first given.
- **How much.** The record holds the reason and the track for at most eight pairs, and drops them when they are over. A ninth is not
  written down until one is.
- **Not covered.** Reports in which the aircraft is not looked at for traffic: off the frequency, handed on, or being told of the ground.

**What it changes for pilots.** Nothing, and no decision either: 192 generated streams of 3,600 arrivals came out the same in every
number, with and without it. They had 89,430 of these events in 1,193,651 reports, 25 for each arrival.

**Tests.** `not_turned_internal_test.go`. Not flown at O'Hare.

## A122: an arrival that checked in past the field, and was left to fly away

**What happened.** Simulated O'Hare, run 22 of 26 December 2026. RPA3454 and SKW4739 came in on the WATSN4, which ends 42 miles east of the
field on heading 270 until told otherwise. They waited 681 and 596 seconds for a quiet channel to check in, and by then were 24
and 14 miles past the field at 18,000 feet. When they had read back what came with "radar contact" both were 34 miles out. They were given
speeds, and no heading. SKW4739 was still flying west two hours later, 800 miles away.

**Why.** An aircraft with a published arrival is given its way to final only within 25 miles of the field, because until then it flies
the arrival. That held as well for one with no arrival left to fly.

**What changed** (`past_arrival.go`, `startNM`). An arrival past the end of its published arrival and flying away is given vectors from as far as
one with no arrival has always been, 60 miles. They are the same vectors, with the same checks of the ground, the traffic and the room on the
final. An approach with a curved final is begun from as far too. It counts as past the end when all of these are so:

- the field and the last fix of the arrival are behind it;
- it is more than five miles from every part of the arrival, and headed for no fix on it (45 degrees either side);
- it has flown straight for two minutes since it was identified, longer than a leg of a hold is flown.

Not one climbing, on the published missed approach, handed back by Tower, or bound for another field. An arrival that cannot be
drawn is taken to be still flown, as before.

**What pilots hear.** "Turn right heading zero eight five, descend and maintain four thousand, vectors ILS runway two eight center approach", where
there was silence. The words are not new.

**What it is worth on the recording.** From where they were when they had read back, flying on as they did: SKW4739 is given its heading within 10 seconds,
35 miles out, and RPA3454 after 40, at 39 miles.

**What it is worth on generated arrivals.** 360 O'Hare streams with one to three arrivals each on the WATSN4, first heard 11 to 38 miles
past the field:

| | Before | With it |
| --- | --- | --- |
| Late arrivals that landed, of 720 | 351 | 720 |
| All arrivals that landed, of 5,040 | 4,671 | 5,040 |
| Pairs inside 3 miles and 1,000 feet | 2,476 | 2,599 |
| Inside 1.5 miles | 1,062 | 1,122 |
| Inside 1.5 miles and 500 feet | 905 | 967 |

There are more close pairs because 369 more aircraft come back and land. For each landing there are as many as before: 0.53 and 0.52
inside 3 miles, 0.19 and 0.19 of the closest. Without a late arrival nothing changes.

**Left as it is.**

- One first heard more than about 45 miles past the field can be beyond 60 before it is given a heading, and is still left. So is one that has not
  checked in: Approach gives nothing to an aircraft it has not identified.
- The downwind is on the side of the final the aircraft is on, as for any other. One coming back south of the field to the northern parallel
  crosses the finals of the others on its base.
- In the same run AAL423, JIA5221, AAL2644, UAL2414, UAL2465 and ENY3413 were put in the air near the end of the WATSN4 and flew back 50 miles or
  more to its beginning. They were headed for a fix of their arrival, so they are not turned. That is the simulation's to mend.

**Tests.** `past_arrival_internal_test.go`. Not verified in the simulator.

## A127: the direction of a turn was said and not sent

ABX583 at Miami on 27 December (kmia/1, minute 145.9) was told "turn right heading zero seven five", and 12 seconds later "turn right heading
zero six five, maintain four thousand until established on the localizer, cleared ILS runway zero niner approach". It turned left through
south, toward AAL2955. An aircraft the console flies acts on what is sent with the words (`contract/uplink.go`), and that had no direction in the
first and no heading at all in the second.

**What was found.** In kmia/1 and kord/22 every turn Approach gave was sent without its direction, and every clearance with a turn onto final,
59 and 193 of them, without its heading. The other 55 messages of kord/22 that say a turn and send no heading are all "verify readback": those
clearances said a second time.

**What changed.** The direction is worked out once, kept with the assignment or the clearance (`Turn`), and both the words and the element are
made from it. A clearance sends its heading before the approach, in the order it is said. A turn to the same heading as before is sent too.

**What pilots hear.** The same words. The elements never leave the console: a real pilot's client is not sent them.

**What it is worth on the recording.**

| | kmia/1 | kord/22 |
| --- | --- | --- |
| Headings flown 90 degrees or more the other way than told | 8 of 267 | 20 of 1,276 |
| Clearances whose heading is now flown to the final | 57 of 57 | 163 of 179 |

The other 16 do not meet their final 5 to 40 miles out, and join as they did. The second row counts a heading once for each aircraft it
was given to.

**Left as it is.** "Verify readback" and "negative" send nothing for a heading, as for every other instruction: they are about one already sent.

**Tests.** `test/scenario/elements.go` holds every transmission of every scenario to it: the direction sent is the one said, and a heading said
beside other elements is sent. Not verified in the simulator.

## A140: a clearance taken back while it was still in line (#1640)

**What happened.** A clearance with no word of it was taken back after a minute. On a jammed channel it was often still in line. A102
puts it back when it is heard, but not if the aircraft was cleared again or turned in between, and then it heard two. The recorded O'Hare
flights hold 145 log entries of such a clearance in kord/21, 16 in kord/20 and none in kord/22. About half are doubles.

**What changed** (`result_missing.go`). What the other positions do since #1602. After a minute without word a marker goes in line behind
the clearance: a reminder already out of date, which is never said. Word that it was dropped means the line has got past the clearance.
If there is still no result one readback window and the length of the clearance later, it was lost, and is taken back as before. With no
word of the marker for ten minutes it is taken back without it.

- A turn onto final has no marker. It is not said once it is 30 seconds old, so after a minute it is not coming, and it is taken back then.
- Nor does a pilot on another channel, who is not going to hear it.
- A clearance is not taken back from a pilot who is transmitting just then: the result may be what was lost.

**What it costs.** A clearance that really was lost is given again when the line has got past it and about half a minute more, not after a
minute. On a free channel that is about half a minute later than before.

**What pilots hear.** Nothing new, and no second clearance for one still to be said.

**Tests.** `result_missing_test.go`. Not verified in the simulator.

## A141: a turn onto final beside one another position had cleared (#1607, #1632)

**What happened.** Simulated O'Hare, kord/22, 26 December 2026. 13 of 147 approach clearances were given with another arrival to the
runway already cleared and less than 4 miles between the two to go. For 8 of the 13 another position had cleared it. Seven go-arounds came
of such pairs.

**Why.** The gap is judged from tracks. A track does not say that an aircraft has been cleared, and one flying away from the field or
still high counts as landing ahead of nobody.

**What changed** (`beside_cleared.go`). A field has a landing order, which every position of Approach reads and writes
(`contract.LandingOrder`, `redis.LandingOrderStore`). In this first step it holds one thing: who is cleared, to which runway.

- A turn onto final waits while another arrival cleared to the runway has less than 4 miles more or less to go, whichever way it is
  flying. The one cleared waits for nobody, so two cannot wait for each other. One in distress waits for nobody either.
- The position working an arrival writes its line before the clearance is said, again every 30 seconds, and takes it out when the
  clearance no longer stands. After the handoff to Tower the line stands for up to ten minutes. One left behind holds nobody: an
  aircraft on the ground, past the threshold or gone is not asked about.
- Two positions can decide at one moment. The second to write is refused, looks again, and does not give a turn beside the first.
- With no order to read, everything is as before.

**In the arrivals model** (`ohare_flow_internal_test.go`), the same streams without it and with it. The first row is ten streams of
kord/22's arrivals. The others are forty each.

| Stream | Cleared beside another | Go-arounds for another arrival | Severe pairs | Turned back out | Minutes for each arrival |
| --- | --- | --- | --- | --- | --- |
| kord/22's arrivals | 74 to 17 | 42 to 17 | 563 to 567 | 1339 to 1310 | 23.3 to 22.8 |
| 18 arrivals, one every 60 s | 31 to 4 | 14 to 4 | 145 to 153 | 391 to 436 | 19.9 to 19.7 |
| 30 arrivals, one every 40 s | 85 to 12 | 36 to 19 | 743 to 715 | 1324 to 1366 | 24.4 to 24.2 |
| 36 arrivals, one every 30 s | 122 to 23 | 39 to 11 | 1490 to 1454 | 1904 to 1903 | 28.3 to 28.1 |

As many arrivals reach Tower, within four in a thousand. More are turned back out in the quietest stream.

Those streams were flown before A127. Ten of each kind flown again with it, forty in all: cleared beside another 118 to 21, go-arounds for
another arrival 51 to 24, severe pairs 1,127 to 1,115, reached Tower 1,891 to 1,892, landed 1,836 to 1,834, turned back out 2,106 to 2,161.

**What it does not do.** It does not end the crowd on 27C: as many wait, as long. That needs places in the order and levels to wait at,
which are the next steps. The model shows that crowd only in part (a median 9 minutes from the first call to the clearance, where kord/22 had 22),
so it can judge those steps only once it shows it better. Nothing here is about a converging pair that is not landing on one runway
(#1607), nor yet about runways that cross (#1632).

**What pilots hear.** Now and then a later turn in.

**Tests.** `beside_cleared_internal_test.go`, `landing_order_test.go`. Not verified in the simulator.

## A142: waiting arrivals level with each other, and a base given into one of them (#1518, #1632)

**What happened.** Simulated O'Hare, kord/23, 27 December 2026. Of 315 close pairs of arrivals, 96 were two not cleared yet and level with
each other. A level a thousand feet up or down was free a minute before in 92 of them. RPA4768 was brought down to 5,000 feet, where SKW5105
already was, on another position: they passed 0.07 miles apart. And 133 of 374 bases led into somebody within 90 seconds. SKW5105 was given
one across the final in front of UAL1617, level and already cleared: 0.08 miles.

**Why.** A114 keeps one that waits a thousand feet above another to the same runway that is already down. Two that both wait, or that land on
different runways, were brought down to the same level. A base was held for the arrivals to its own runway, and not for anybody else it
would meet.

**What changed** (`waiting_level.go`).

- An arrival with no base yet is brought down to the lowest level that Approach has given to nobody within 10 miles, whichever position and
  runway, and at most 3,000 feet above the one it is due (`freeOfWaiting`). It gets the rest when that is free, or with its base. Nobody is
  climbed for this, and where no level is free it comes down as before.
- A base waits while the path of it comes inside 3 miles and 1,000 feet of anybody in the next 90 seconds (`baseLeadsInto`). As for the other
  reasons to wait, not past the last base, and not for one in distress.

**Corrected by A146.** The model below gave no speeds: it had no engine classes, so Approach slowed nobody. With them, this change alone
did not meet its bar on 120 new streams: -5.2% (-11.9 to +1.5). It stays because it does with A146. A141's numbers were made without speeds
too, and have not been measured again.

**In the arrivals model.** Chosen on 32 streams. Then flown on 120 others, 30 of each kind, against a bar set before: severe pairs down with
the 95% interval below zero, and landings not down more than 1%.

| Stream | Severe pairs | Change, with its 95% interval | Landed |
| --- | --- | --- | --- |
| All | 3,454 to 3,151 | -8.8% (-15.5 to -2.0) | 5,535 to 5,515, -0.4% (-0.7 to 0.0) |
| kord/22's arrivals | 1,587 to 1,556 | -2.0% (-13.2 to 9.3) | 3,018 to 2,996, -0.7% (-1.4 to -0.1) |
| 36 arrivals, one every 30 s | 1,169 to 983 | -15.9% (-25.6 to -6.2) | 1,077 to 1,079 |
| 30 arrivals, one every 40 s | 593 to 517 | -12.8% (-27.4 to 1.8) | 900 to 900 |
| 18 arrivals, one every 60 s | 105 to 95 | -9.5% (-35.0 to 16.0) | 540 to 540 |

Minutes for each arrival and turns back out did not change measurably.

**What did not help, and is not here.** The levels alone: -5.1% (-13.0 to 2.7). The base alone, on the first 32 streams: more severe pairs in
three kinds of four. Places in the landing order 120 seconds apart, with one behind not holding one ahead, and with the base waiting for its
place: no fewer severe pairs, and more on kord/22's arrivals (323 to 357 in 6 streams).

**What it does not do.** On kord/22's own arrivals the gain is small enough to be chance. It does not end the crowd on 27C.

**What pilots hear.** Some wait a thousand feet or more higher, and get the rest of the descent later. Some fly a longer downwind.

**Tests.** `waiting_apart_internal_test.go`. Not verified in the simulator.

## A143: an instruction dropped under a newer one stayed on record

**What happened.** Simulated Denver, kden/3, 28 December 2026. 153 of the 1,024 instructions Approach gave arrivals went out of date in
line and were never said. SWA2896 was given its base, 10,000 feet and 210 knots in one call at minute 70. It was dropped, and the speed was
never given again: it flew at 450 knots for 37 minutes. SKW5455 did for 77.

**Why.** Approach is told of every drop, and puts its record back (A86, A88), but only where nothing newer has been given. A dropped call is
found out only when the line reaches it, so a newer one was often on top. Then nothing was put back. An assignment carries on the level it does
not change, the speed is a record of its own, and so are the vectors, so the dropped parts stood as given. A later call dropped in its turn
went back to them as well.

Over the flight the record held a speed nobody had heard for 91 minutes, on 9 arrivals, and a wrong level for 26 minutes, on 12.

**What changed** (`stale_decisions.go`, `takenFrom`). What is on record only because of a dropped call is taken back under a newer one: its
speed, its level where the newer one did not say a level, and its heading and vectors where the newer one gave no heading. It is taken out of
what the calls still in line go back to as well. The next report decides from what the aircraft has heard. The dropped words are never
repeated.

- What a newer call said itself stands. An assignment now marks a level it only carries on (`LevelKept`). One not marked is taken as said, and
  its level is left as it is.
- A clearance taken back under a newer call is as it was (`unclear`).

**What it is worth.** The recorded events through the new record: the 91 minutes become less than one, and the 26 become 10. This does not fly
the arrivals again. It shows what the record would have been, not where they would have gone.

**What pilots hear.** Now and then a speed, a level or a base that was lost before.

**Left as it is.** Five times a safety alert climbed an arrival, and an older "descend and maintain" still in line was said after it. VOI760
was told to climb to 10,000 and 25 seconds later to descend to 9,000. That is the order of the line, not the record: the line now drops
the older one (`docs/development/routing-and-delivery.md`, "Sending").

**Tests.** `denver_dropped_internal_test.go`, with the calls of SWA2896 and UAL1450. Not verified in the simulator.

**A level said and not sent.** The data sent with a call left out a level equal to the one on record, though the words said it: "turn left
heading zero zero five, descend and maintain one zero thousand" went to SWA2896 as a heading alone, because a call still waiting had assigned
10,000 first. That one was dropped, and the simulated pilot, which flies the data, stayed at 11,000. Eight calls that were heard lacked their
level. The level is now sent whenever it is said (`assignmentElements`), and only then. The words do not change. Test:
`level_said_again_internal_test.go`.

**Vectors ended by a change of runway.** SKW5109 was on its downwind for 26, 28 miles out and flying away, when the field changed to 34L at
minute 120. It heard the new runway, and nothing turned it: it flew 266 miles away. The change ends the vectors, and an arrival with a
published arrival is given new ones only within 25 miles, unless it has flown on past the arrival (A122). SKW5109 had a fix of the CLASH5
within 45 degrees of its nose, so it counted as on its way there. Vectors had taken it off the CLASH5 long before. SKW5634 waited 266 seconds
the same way. An arrival whose vectors a change of runway ended is now marked (`OffArrival`) and is given vectors to the new one from as far
as one with no arrival, 60 miles. One still flying its arrival goes on flying it. Test: `runway_change_vectors_internal_test.go`.

## A145: a heading said again was not sent as data

**What happened.** The arrivals model, once it gave speeds. "N122, fly heading zero niner five, reduce speed to one eight zero", to an
arrival already given 095, carried the speed alone. A simulated pilot flies what is sent, so one that had not heard the first call would
not turn. It is A143's fault with a level, for a heading that needs no "left" or "right".

**What changed.** An assignment that only carries a heading on from the one before says so (`HeadingKept`), as it does for a level. Every
other heading is sent (`assignmentElements`).

**How often.** Not once in kord/23 or kden/3. What pilots hear does not change.

**Tests.** `heading_said_again_internal_test.go`. Not verified in the simulator.

## A146: waiting arrivals farther apart than 10 miles were level with each other (#1518)

**What happened.** A142 keeps a waiting arrival off the level of any other within 10 miles. At O'Hare two of them ten miles apart and closing
meet in a minute or so, and each had been given its level before the other was near.

**What changed** (`freeOfWaiting`). It looks 20 miles out (`waitsApartNM`). Where every level up to 3,000 feet above the one due is
somebody's, it is given the one whose holder is farthest away, and not the lowest.

**In the arrivals model.** The model now has the published engine classes, so arrivals are slowed as they are in the console. 10, 20 and 40
miles were tried on 32 streams, and 20 was chosen. On 120 new streams without speeds it missed its bar against A142: -6.6% (-14.7 to +1.5).
On 120 with speeds it met it: -13.4% (-21.1 to -5.6). So one more run was made to decide, on new streams, with the bar set before it: A142
and this together against neither, severe pairs down with the 95% interval below zero, and landings not down more than 1%.

| Stream | Severe pairs | Change, with its 95% interval | Landed |
| --- | --- | --- | --- |
| All | 5,192 to 4,141 | -20.2% (-26.6 to -13.9) | 7,248 to 7,255 |
| kord/22's arrivals | 2,493 to 2,038 | -18.3% (-28.5 to -8.0) | 3,894 to 3,901 |
| 36 arrivals, one every 30 s | 1,699 to 1,313 | -22.7% (-31.3 to -14.2) | 1,435 to 1,434 |
| 30 arrivals, one every 40 s | 845 to 689 | -18.5% (-32.6 to -4.4) | 1,199 to 1,200 |
| 18 arrivals, one every 60 s | 155 to 101 | -34.8% (-52.8 to -16.9) | 720 to 720 |

That is 159 pairs of streams of 160: one stopped, without either change, on the fault A145 closes. In the same run this change alone, against
A142, was -14.2% (-20.3 to -8.1), and on kord/22's own arrivals -6.4% (-16.6 to +3.9), which can be chance.

**What pilots hear.** More of them wait a thousand feet or more higher, and get the rest of the descent later.

**Tests.** `waiting_apart_internal_test.go`. Not verified in the simulator.

## A147: a field with several runways was said to have one (#1704)

**What was found** (#1704). A pilot heard one runway, the first of the field's configuration: "Denver information Charlie, runway three four
left in use", and "runway change, runway three four left now in use". At Denver to the north nobody lands on 34L. At Atlanta the one named
is for landings only, and at Dallas to the south no jet uses it. The runway each aircraft was given itself was right.

**The rule.** An ATIS gives the "landing and departure runway(s) in use" (FAA JO 7110.65 2-9-3).

**What changed.** The field's configuration says which ends jets land on and depart from (`contract.FieldRunways`), and the runway-change call says
"landing runways three five left and three five right, departing runways three four left and three four right". A field that does everything
on one runway, or publishes no configuration, is said as before. Four languages.

**Tests.** The sentence is tested in Tower, and the choice of runways in `contract` and `runwayinuse`. Not verified in the simulator.

## A128: an arrival sent out of its base was brought down to a level taken

**What happened.** Simulated Denver, kden/4, 28 December 2026. A142 keeps an arrival with no base off the level of any other that waits. One
sent out of its base again, with a descent in the same call, was still counted as on it: SWA2124 went from 11,000 feet, which nobody else had,
to 9,000 with UAL1424 there, 9 miles away. Eight arrivals were told both in one call. For three of them another level was free.

**What changed** (`withBase`, `vectorsAmended.stillOnBase`). The descent said with a heading goes by the vectors the heading leaves it on. Only
a base, or a correction of one, is brought all the way down.

**What pilots hear.** "Turn right heading one niner five", and the descent later, when the level is free or with the next base.

**Tests.** `denver_waiting_internal_test.go`. Not verified in the simulator.

## A129: a level raised over the ground was not kept off the others

**What happened.** The same flight. The level an arrival is due was kept off the others' (A142), and only then raised to what the ground on the
way allows. UAL1378 was due 9,000, which was free, and was given 10,200: 800 feet under SKW4741, 9 miles away. 11 levels were given so,
and 14 in kden/3.

**What changed** (`stepped`, `owedLevel`, `stepTowardOwed`). The level is raised first, and what comes out is kept off the others.

**What pilots hear.** Some wait a thousand feet or more higher over high ground while another is near.

**Tests.** `denver_waiting_internal_test.go`. Not verified in the simulator.

## A130: an arrival whose first vectors after a runway change were never heard was forgotten

**What happened.** The same flight. The runway changed while UAL1311 was on vectors, so it had no arrival left to fly and was turned to the new
runway from where it was, 21 miles out (`OffArrival`). It heard neither that turn nor the next: the channel was full, and both were dropped. They
were taken back, and the mark was not put back with them. By then it was 34 miles out and flying away, and an arrival still on its published
route is not vectored beyond 25. It left on its old heading, 108 miles out, never cleared.

**What changed** (`unsay`). An arrival left with no vectors by a call nobody heard is off its arrival again if it was before that call.

**What pilots hear.** The turn, given again.

**Tests.** `denver_waiting_internal_test.go`. Not verified in the simulator.

## A132: a level given for traffic was one somebody else was at

**What happened.** Four recorded flights, Denver (kden/3 and 4) and O'Hare (kord/22 and 23). A climb or a stop for traffic is given at the nearest
level that is separated from everybody, each flying straight on. Arrivals turn. SKW5634 was climbed to 10,000 with UAL1716 there, and met it at 0.15
miles; VOI760 and SWA3967 were climbed to 10,000 half a minute apart, and met at 0.23; UAL1311 was stopped at 10,000 with SKW420X there, and met it at 0.16.
Another level was nobody's each time.

**What changed** (`level_taken.go`). Of the separated levels, the nearest that nobody else is at, or was given, comes first: within 10 miles for a climb
(`resolution`, `climbFromLevel`), and 20 for a descent stopped short (`plannedStop`). Where every one is somebody's, the nearest separated
one is given, as before. No alert waits for it or is left out. One already given to the aircraft stays its own.

**In the recordings.** 608 levels for traffic were heard. With the new one put in, and every aircraft flown as it was, 211 differ: 37 would have passed
others farther off, 16 nearer and the rest about the same. Pairs inside the minima fall by 23, and those inside 1.5 miles by 10. In kden/4 alone
it is one pair and none. It says nothing of what would have been said next.

**What does not change.** UAL330, at 11,100 feet, is still stopped at SWA1182's 10,000, 6 miles away: no level between them is short enough of
where it was. They stayed 3.6 miles apart.

**What pilots hear.** The same words, sometimes with a level one or two thousand feet higher.

**Tests.** `level_taken_internal_test.go`. Not verified in the simulator.

## A133: an arrival whose cockpit played nothing twice was never spoken to again

**What happened.** Simulated Denver, kden/5, 28 December 2026. The machine stalled at minute 104, and SWA1365 heard neither the base it was given after
its go-around nor the one after that. Both were taken back, as they should be. After two in a row not played, A88 gives nothing more until something has
played there. A pilot who does not know that also says nothing, so nothing ever did. It flew on at 9,000 feet for 19 minutes, 88 miles out, with 557 reports looked at and
nothing said. The only case in five recorded flights, but a real cockpit that drops out for a moment would be left the same way.

**What changed** (`stale_decisions.go`, `leftAlone`). A cockpit that played neither of the last two is tried again a minute later, and every minute
after that, with whatever the aircraft needs from where it is by then. It has to be identified and on the frequency, as for every call. The try takes its place at the
back of the line of its own kind: a turn onto final does not go ahead there. Something played ends it, as before.

**Why A88 still holds.** Such a cockpit is not sent the same turn on every report: one call a minute is the most. A handoff, traffic calls, answers and alerts
never waited for it, and still do not.

**What pilots hear.** After a drop-out, the next instruction within a minute, with no need to call.

**Tests.** `silent_cockpit_internal_test.go`, `TestASilentCockpitIsAlertedToTheGroundAtOnce`. Not verified in the simulator.

## A134: a base given beyond the last one was square to the final

**What happened.** Found while flying SWA1365 on with A133. Past the last base, 22 miles out, the turn in leads back to where the final can be
joined. An arrival vectored for the visual that is told at its base to expect the instrument approach instead was given its heading before that was worked out: 280
at 14 miles, and still 280 at 40. It would have reached the final far outside where it can be joined, and needed another turn there.

**What changed** (`base`). The heading is worked out first, for both.

**What pilots hear.** A heading back toward the field, where the base is given late.

**Tests.** `TestATurnBeyondTheLastBaseLeadsBack`. Not verified in the simulator.

## A135: an urgent traffic alert that did not play was not given again

**What happened.** Found by reading, after A133, and shown by a test: not in a flight. All 1,167 alerts sent in five recorded flights played. A88 says that one that did
not play is looked at afresh on the next report. It was not. The traffic stayed on record as alerted urgently, so nothing more was said of it while the
encounter lasted, and a climb nobody heard stayed on record as given.

**What changed** (`alert_again.go`). The climb is taken back, and the next report decides the alert again from where both aircraft are. After a second that does not play
it is every 30 seconds, while the two are still in unsafe proximity (7110.65 2-1-6). The words take 5 seconds in the recordings and 12 at most.

A safety alert skips the line and does not wait for a clear channel. One given again does neither: it is said as an ordinary instruction, or as advice where it has
no level, behind everybody already waiting. A cockpit that plays nothing cannot hold up those that hear. It is dropped after 45 seconds in line, as the first is.
The first alert for any other traffic is a safety alert as before, and one that played is not given again.

**What does not change.** An ordinary climb, stop or turn for traffic that did not play (`alertClimbed`, `alertStopped`, `alertTurned`) is still not taken back.

**What pilots hear.** The traffic alert again, with the present clock position and distance.

**Tests.** `alert_again_internal_test.go`. Not verified in the simulator.

## A136: a terrain alert that did not play twice was not given again

**What happened.** Found by reading, after A133; no terrain alert has failed to play in a recorded flight. One that did not play was sent once more (A92), and then
nothing until the aircraft was clear of the ground, however long it flew on towards it.

**Why there were two.** A cockpit that cannot speak would be sent one on every report, and each goes ahead of everybody. That is kept: the first two are
safety alerts on the next report, and no more are.

**What changed** (`terrainAlert`). After those, one that has still not played is decided again every 30 seconds while the ground is still ahead (`alertedAgainAfter`,
A135), with the level for where the aircraft is then. 7110.65 2-1-6 has the alert given while the aircraft is in unsafe proximity, and the ground is looked at 40 seconds ahead, so
one falls inside that. It is said in turn like the traffic alert, and ahead of nobody. One that played is said once, as before.

**What does not change.** For a minute after each of them no turn, descent or approach is given (A92), so while the ground is ahead a cockpit that plays
nothing gets the alert alone, and not the calls of A133. Tower, Departure and Center still stop after two.

**What pilots hear.** The terrain alert again, once their radio works.

**Tests.** `TestATerrainAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead`. Not verified in the simulator.

## A148: a level was given while the aircraft at it had not left it (#1740)

**What was found.** Simulated Denver, 28 December 2026 (kden/4). UAL1047 was stopped at 12,000 ft with UAL1607 level there, and they met
0.41 miles apart. UAL1607 was on record for 11,000, in a call that was never said because the channel was full. The shared record counts a
level from when it is decided.

**The rule.** "Assign an altitude to an aircraft after the aircraft previously at that altitude has been issued a climb/descent clearance and
is observed (valid Mode C), or reports leaving the altitude" (FAA JO 7110.65 5-5-5).

**What changed** (`contract.Separation.AtLevel`, which Approach, Departure and Center all ask before they give a level). An aircraft given
another level counts at the one it is flying as well, until it is within 300 ft of the new one or seen going to it at 300 feet a minute or
more. So it no longer matters whether the call was heard, or how long the pilot takes.

**Left as it is.** The rule is for giving a level. Whether two aircraft are in conflict is still judged by the levels they were given, or a
pair that has just been separated would be separated again. `waitingLevel` still reads the levels given alone.

**Measured** in the arrivals model, with the limits set first: severe pairs up by at most 5% at the upper end of the 95% interval,
and landings down by at most 1%.

| | Streams | Severe pairs | Landings | |
| --- | --- | --- | --- | --- |
| First | 160 | +1.8% (-3.1 to +6.7) | -0.6% (-1.0 to -0.2) | missed |
| Second and last, all new, judged alone | 480 | -2.2% (-5.4 to +1.1) | +0.1% (-0.1 to +0.3) | met |

It does no harm there. It is not shown to be an improvement: the interval holds zero. The model has full channels, and a call that
waits too long in one is dropped, as UAL1607's was. A pilot there hears every call that is said, and does it at once.

**Tests.** `TestALevelIsTakenUntilTheAircraftAtItIsSeenLeavingIt`. Not verified in the simulator.

## A137: on a full channel the same aircraft were never spoken to

**What happened.** Simulated Denver, 28 December 2026 (kden/6). UAL1475 was given its base ten times in 20 minutes and heard none of them. It flew
its downwind for 88 miles, and out of the area. FFT2350 heard no instruction for 16 minutes and UAL1597 for 14. Approach's channel was full from
minute 20 to minute 100: 89 calls in every 20 minutes were not said, and 91 were.

**Why it was always the same ones.** A call that waits too long is dropped, and the next keeps its place in line (`State.OwedSince`). But it is
reported dropped only when it reaches the front of the line, and this position decides again 15 seconds after the call has gone out of date. On a line longer
than 75 seconds the next was decided first, knew of no place to keep, and went to the back. It was out of date in its turn before it was reached, and so
was each one after it. 90 instructions lost their place like that, and 17 of them were heard. In kden/5, with a shorter line, 4 did.

**What changed** (`lastGivenUpOn`). An instruction decided while an older one, more than a minute old, is still in line takes its place just behind that
one. It is never said before an older instruction to the same aircraft. How long it is right for does not change, alerts and separation still go first, and
a cockpit that plays nothing still waits behind everybody (A133).

**What it does not do.** It makes no room on the channel. The time lost by the few is shared by all.

**Measured** in the arrivals model, with the limits set first: severe pairs up by at most 5% at the upper end of the 95% interval, and landings down by at
most 1%. On 480 new streams severe pairs were +0.1% (-2.9 to +3.1) and landings 0.0% (-0.2 to +0.2). 40 streams before that had settled nothing (+6.1%, -4.7
to +16.8). It does no harm there, and is not shown to be an improvement.

**What pilots hear.** On a busy channel, the turn or level they are waiting for sooner, and nobody left out.

**Tests.** `TestAnInstructionKeepsThePlaceOfOneStillInLine`, at the recorded times. Not verified in the simulator.

## A138: a missed approach nobody reported, on an approach the aircraft flew itself

**What happened.** Simulated Denver, 28 December 2026 (kden/6). UAL1047 was cleared for the ILS to 35R from the end of its arrival, "until PURRL", and was too
high for it (A139). It flew over the runway at 10,000 ft and was told to climb for traffic seven miles beyond it. It then flew the published missed approach to
its hold and told nobody. It was still there two hours and twenty minutes later, on record as cleared, and was given nothing more to do.

**Why.** An arrival plainly not flying the approach it was cleared for has its clearance cancelled and is vectored again (`not_joining.go`), but only one
cleared on a turn onto final. The way to the final along an arrival, or from a fix, is the pilot's own navigation.

**What changed** (`ownWay`, `pastRunwayNM`). That is left to the pilot only until five miles past the runway. There, flying further away for 90 seconds in four
positions, the aircraft counts like any other, climbing or not. It is not turned until it has climbed to where the missed approach goes, or to where the final is
joined if that is lower. Five miles is further than an aircraft circles to land, and a procedure turn is on the other side of the runway. One still on the path
of its arrival is left alone.

**What does not change.** A missed approach the pilot or Tower reported, an aircraft with Tower, an emergency, a visual and a curved approach are left alone. Not
more than two clearances are cancelled this way.

**What pilots hear.** "Cancel approach clearance, turn right heading ...", once they have climbed, five miles or more past the runway with nothing said.

**Tests.** `TestAnApproachTheAircraftFlewItselfIsOverPastItsRunway`, on the recorded track, and `TestAnApproachTheAircraftFliesItselfIsLeftToThePilot`. Not verified in
the simulator.

## A139: cleared for the approach from its arrival, far too high for it

**What happened.** Simulated Denver, 28 December 2026 (kden/6). UAL1047 was cleared for the ILS to 35R from its arrival at 15,285 ft, 19 miles of track from the
final approach fix. It had been held up there for traffic, at 13,900 and then 15,000 ft. It crossed the runway at 10,000 ft (A138).

**Why.** An approach begun at a fix is not given where a normal descent does not reach the final approach fix (`directTo`). One joined from the arrival was not
checked for height at all (`clearFromArrival`).

**What changed** (`tooHighToJoin`). The same check, along what is left of the arrival and the approach: 300 feet a mile, the top of what 7110.65 4-8-1 calls a normal
descent. An aircraft above that is vectored as one with no approach to join, and comes down on the way. One whose way cannot be measured is
cleared as before. Of 10 aircraft cleared this way at Denver in three flights UAL1047 is the only one it stops; the others were at 12,000 ft or below.

**Left open.** Speed is not looked at. UAL1047 had 450 knots, but so had others that landed.

**What pilots hear.** A heading and a descent in place of the approach clearance, when they are too high for it.

**Tests.** `TestAnArrivalTooHighForTheApproachIsNotClearedFromItsRoute`. Not verified in the simulator.

## A149: cleared for the approach on final, far too high for it

**What happened.** The arrivals model, 28 December 2026. Three aircraft lined up on the final were cleared for the ILS to 27C with thousands of feet to lose. They
crossed the runway at over 10,000 ft and were still coming down 9 to 13 miles beyond it. No recorded flight at Denver shows it.

**Why.** An arrival is not turned onto the final above the glidepath (`tooHigh`), nor cleared from its arrival too high for it (A139). One already on the final was
cleared with no look at its height (`clearEstablished`).

**What changed** (`tooHighOnFinal`). An aircraft on the final is not cleared yet if it is more than 300 ft above the glidepath and would need more than 300 feet a mile to
be at the altitude the final is joined at where the glidepath is. It is vectored like any other arrival too high to turn in: out and back, or a
three-sixty where that is not enough. One below that altitude is cleared as before, and so are one in an emergency and one the ground leaves no vector for.

**It does not go round for ever.** The limits are those of every vectored arrival, two extensions and one three-sixty. Then it is turned in and cleared, whatever its
height. A pilot who never comes down gets there too, in five instructions at most in the test.

**What does not change.** A visual, and an approach with a curved final.

**What pilots hear.** On final and far too high, a heading out and "vectors ILS runway ..." in place of the clearance, which comes with the turn back in.

**Tests.** `high_on_final_test.go`, `TestAnAircraftTooHighOnFinalIsClearedWhereItCannotBeVectored`. Not measured in the arrivals model yet, and not verified in the
simulator.

## A150: the level to keep until established was through somebody else

**What happened.** Simulated Denver, 29 December 2026 (kden/4). UAL1666 was held at 11,000 ft over SKW4741 at 9,000 and VOI760 at 10,000, both within 4 NM. It was
turned onto the final to 26 with "maintain niner thousand until established". A pilot goes down at once, through both. In four such flights 89 of 239 clearances gave a
level below the one the aircraft had, and in 40 of them somebody was within 5 NM in between. No flight showed the loss, because the simulated aircraft stayed where they
were (A144). A real pilot flies it.

**Why.** That level was looked at against the ground (`interceptOver`) and never against traffic. The same held for the altitude until a fix in a clearance
from the arrival, and for a lower one a pilot asked for after the clearance.

**What changed** (`until_level.go`).

- Turned onto the final, whatever the way there: the altitude the final is joined at where it is free, else the next thousand feet that is.
- **Where none is free, the aircraft is cleared and keeps the level it has.** It is never sent down through somebody.
- Cleared from its arrival, the altitude until the fix is found the same way. If that leaves it too high to come down after the fix, it is vectored instead.
- A pilot who asks for lower after the clearance gets the nearest level that is free, or is told it cannot be had because of traffic.
- The level in a clearance is put on the shared record of levels, so nobody else is given it.

First vectors, a clearance direct to a fix and one for a curved final were checked already.

**Parallel finals.** Two aircraft each on its own final are lawfully side by side (FAA JO 7110.65 5-9-7). One already on a final is looked at only until this aircraft
joins its own.

**Tried and left out.** To hold back the clearance while traffic keeps the aircraft over the glidepath. In the arrivals model more were sent back out, and close pairs
were more frequent, in each of the three forms tried.

**Left open.** An aircraft that keeps its level can meet the final above the glidepath. It has to come down from there, or be given a lower level once one is free. A
clearance that sends an aircraft up to the altitude the final is joined at is not looked at for traffic.

**Measured** in the arrivals model, 480 new streams against the same without it, limits written first (severe pairs at most +5%, landings at least -1%). Severe
pairs -2.1% [-6.0, +1.8], landings 0.0% [-0.2, +0.2]. With the level sent as data (A144) and the simulated pilot flying it: severe -3.0% [-6.7, +0.8], close pairs
-3.6% [-6.3, -1.0], landings the same. A144 and the pilot without this check were +24.8%.

**What pilots hear.** The same words, sometimes with a higher level: "maintain one one thousand until established".

**Tests.** `until_level_internal_test.go`. Not verified in the simulator.

## A144: the level to keep until established was said and not sent

**What happened.** Simulated Denver, 29 December 2026 (kden/7). UAL2853 was at 11,000 ft, turned onto the final to 35R with "maintain one zero thousand until
established on the localizer", and stayed at 11,000. UAL2273, at 11,000 as well, turned through it 0.60 NM away. UAL2814 did the same five minutes later, 0.86 NM
from UAL2273. In that flight 11 of 50 clearances with such a level were joined above it, and never flown down to it.

**Why.** An instruction goes to an aircraft the console flies as data beside the words. An approach clearance carried a level only with a fix to begin at, so the
level until established was in the words alone.

**What changed** (`Clearance.elements`). The cleared approach carries that level, and the one an arrival keeps until its fix, as feet or a flight level as it is
said. It is the element's altitude field, which already existed, and is empty where there is no level. The simulated pilot's half is in
`docs/architecture/traffic.md`.

**What does not change.** The elements are not part of the frame a cockpit is sent (`gateway.Egress.Uplink`), so a plugin receives what it did before.

**What pilots hear.** Nothing new.

**Tests.** `TestAnArrivalPositionedToJoinIsTurnedOnAndCleared` and the arrival's in `arrival_test.go`. Not verified in the simulator.

## A153: cleared for the approach with "maintain flight level two niner zero until established"

**What happened.** Simulated Denver, 29 December 2026 (kden/8). AAL1414, level at 9,800 ft 15 NM from the field, was told that with its clearance for the ILS to 35L.
It climbed at 2,000 ft a minute, and went around.

**Why.** Where no level below is free, the clearance keeps the level the aircraft has (A150). Approach had given it none, so that was read from the shared board, which
still held its cruise. With nothing on the board it was taken to be zero, and the traffic was not looked at.

**What changed.** The level kept is never above the altitude flown (`levelToKeep`). Where the final is joined higher, it is that altitude, as before. The altitude until
a fix in a clearance from the arrival is found the same way. A level on the board below the altitude flown still counts: the aircraft is going down to it.

**The same in a vector.** An aircraft vectored off its arrival is told its level again. One below the altitude its final is joined at, with traffic in the way up and no
level given here, was told the one on the board. It is told the altitude it flies (`levelNow`). That was so before A150.

**Left open.** An aircraft that this position is climbing for traffic, turned in before it is up, keeps the altitude it has reached.

**Tests.** `TestTheLevelUntilEstablishedIsNeverAClimbToTheCruise`, `TestAVectorDoesNotSayTheCruiseOnTheBoard`. Not verified in the simulator.

## A154: of two arrivals, one cleared and one on vectors, each left the turn to the other

**What happened.** Simulated Denver, 29 December 2026 (kden/8). UAL1770 on vectors and SWA1755 flew at each other, both at 10,000 ft, and passed 1.1 miles apart. SWA1755
had been cleared for its approach 90 seconds before. Neither was turned, only alerted. The same happened to FFT2818 with NASH47, UAL323 with UAL2493 and with UAL1849,
SWA4580 with SWA3874, and UAL1765 with SWA3259: six of the flight's 18 closest pairs.

**Why.** One of a pair is turned for traffic, and which one is read from the flight IDs. An arrival cleared for its approach is never turned (`mayNotTurnAway`), and the
other did not know that it was cleared (`notTheOneToTurn`).

**What changed.** An arrival on vectors is the one to turn where the other has an approach clearance standing in the field's landing order (A141), whatever the IDs. Every
position reads that order, so both still answer alike.

**What does not change.** When an arrival may be turned, and where to: never across a final, and only where the new heading is clear of everybody.

**What pilots hear.** "Traffic, eleven o'clock, eight miles, one zero thousand, turn right heading ...", where there was only the alert before.

**Measured** in the arrivals model on 480 new streams: severe pairs -4.5% [-8.1, -0.8], landings 0.0% [-0.2, +0.2], sent back out -1.2% [-2.7, +0.4].

**Tried and left out.** Where no level is free, the one kept until established (A150) is not looked at itself: SWA3259 kept 10,000 with UAL1765 at 10,000. To take the level
where the aircraft meets somebody last gave more severe pairs, +3.0% [+0.1, +6.0] on the same 480 streams.

**Tests.** `TestAnArrivalIsTurnedForOneClearedForItsApproach`. Not verified in the simulator.

## A151: a level owed from before the clearance was given against it

**What happened.** Simulated Denver, 29 December 2026. A level that traffic keeps an aircraft from is owed to it, and given once it is free. In four flights 39 levels
were given after an approach clearance, and 11 were higher than the one in the clearance: cleared to maintain 9,000 until established, and then given 10,900.

**Why.** The level in a clearance was in its words alone. The aircraft was still taken to be going to the level given before it, and what was owed stood.

**What changed.** The level in a clearance is the last one given (`assignedLevel`), until another is. A level owed that is not lower than it is dropped with the
clearance. A lower one is still owed.

**What pilots hear.** One instruction fewer, where it contradicted the clearance.

**Measured** in the arrivals model on 480 streams: severe pairs -2.3% [-5.6, +0.9], landings +0.1% [-0.1, +0.3], traffic alerts -5.1%, calls -1.5%.

**Tests.** `TestALevelOwedIsNotGivenAgainstTheClearance`. Not verified in the simulator.

## A152: a downwind was given one heading, the next, and the first again

**What happened.** The arrivals model, 28 December 2026, one arrival at a time with nobody else in the sky. On one downwind it was given 045, 040 and 045.

**Why.** Headings are given in steps of five degrees. The way to the turn-in point hovered about the middle of two of them, so the nearest changed back and forth
(`towardGate`).

**What changed.** A downwind is not given the heading next to the one it has. One ten degrees off or more is given as before, and so are the base, the turn onto the
final and every heading for traffic.

**What pilots hear.** Fewer headings on the downwind.

**Measured** in the arrivals model on 480 new streams: severe pairs -1.6% [-5.6, +2.4], landings +0.1% [-0.1, +0.3], calls -1.2%. To give the next heading once it was
four degrees off was tried as well, and saved no calls.

**Tests.** `TestADownwindIsNotGivenTheNextHeading`. Not verified in the simulator.

## A156: an approach clearance with no turn in it was said however late

**What happened.** Simulated Denver, 29 December 2026 (kden/8). AAL2357 reported the field in sight 8.1 miles out on the final to 35L, at 9,000 ft. Its "cleared visual
approach" waited two minutes for the channel. By then it was 1.5 miles from the threshold and still at 9,000 ft. In six flights at Denver six such clearances were heard
more than a minute late: SWA2079 heard its visual at 12,000 ft over the field.

**Why.** A clearance with a turn in it is dropped after 30 seconds. One with no turn was taken to be true wherever the aircraft is, and an answer to a pilot was never
given a life at all.

**What changed** (`clearance_life.go`). A clearance with no turn is true while the aircraft, flying on as it is, can still fly it: until it is too high for the miles left,
or past the field (`pastJoining`), or at the fix the clearance names. That is never under 30 seconds nor over two minutes. One dropped is decided again by the next report,
from the first one's place in line: said again where it can be flown, and otherwise the aircraft is brought round.

**What pilots hear.** Nothing for a clearance too old to fly, and then the same clearance or vectors.

**Left open.** The channel is as long as it was. An answer still waits its turn.

**Tests.** `clearance_life_internal_test.go`. Not verified in the simulator.

## A157: cleared for the ILS over the runway, at the altitude the final is joined at

**What happened.** The recorded AAL2357 (A156), with its visual dropped, was next cleared for the ILS to 35L: 1.5 miles from the threshold at 9,000 ft. Found in the test.

**Why.** An aircraft at or below the altitude its final is joined at is never too high to be cleared (`tooHighOnFinal`, A149). That is 9,000 ft there, however near the
runway it is.

**What changed.** One on the final that cannot come down to the runway at the steepest a visual is cleared for (`pastJoining`, 477 ft a mile) is vectored round, as one
above that altitude is. A149's own test had one cleared 5 miles out at 3,000 ft, 600 ft a mile. It is at 8 miles now.

**Tests.** `TestAnAircraftOverTheRunwayAtItsJoiningAltitudeIsNotCleared`. Not verified in the simulator.

## A158: a pilot had no way to say it could not fly the approach

**What happened.** AAL2357 (A156) heard its visual 1.5 miles from the threshold at 9,000 ft and read it back. The simulated aircraft joins a final it is past eight miles out,
so it turned and flew south down the final to 35L, at the arrivals on it: 0.8 miles from AAL1610, with Tower clearing it to land.

**What changed.**

- A simulated aircraft does not fly an approach it cannot land from: too high for the miles left, or with its way to the join back out along a final it is within 2.5
  miles of. It keeps its heading and level, and its pilot says so.
- Approach offers "Unable approach" by button from the clearance until its readback, to every pilot. It cancels the clearance and turns the aircraft round
  (`unableApproach`). The heading is looked at for the ground. Where none can be given it says "roger", and the next report decides.

**What pilots hear.** "Cancel approach clearance, turn left heading one niner five."

**Left open.** Only the button is understood. "Unable" spoken is read by the model as before, and no prompt was changed.

**Tests.** `unable_approach_internal_test.go`, `motion/unable_test.go`, `TestAPilotSaysItIsUnableInPlaceOfTheReadback`. Not verified in the simulator.

## A160: with Auto readback on, "Unable approach" was gone before it could be pressed

**What happened.** The plugin reads a clearance back as soon as it has finished playing, and the button of A158 was only there until the readback. Such a pilot never saw it.
Found by reading the code, not on a flight.

**What changed.**

- The button stays for a minute after the readback (`unableAfter`), beside "Missed approach". A minute is long enough to look at what was cleared, and three miles at 180
  knots, less than there is between the turn onto final and the glideslope.
- It goes earlier once the approach is being flown (`stillUnable`): on the final and descending, below 1,500 feet over the field, or sent to Tower, which offers "Going
  around". A curved approach does not have it after the readback, because it is left by its missed approach.
- After the readback the aircraft may have left its level, and "cancel approach clearance, turn left heading" gave it none. The heading now comes with a level that is
  separated along it (`levelledOff`). Where no level is, it is told "roger", and the next report decides. Before the readback nothing changed.
- `Clearance.ReadBackAt` is new, and additive. A clearance kept without it does not offer the button after its readback.

**What pilots hear.** "Cancel approach clearance, turn left heading one niner five, climb and maintain niner thousand."

**Left open.** An aircraft already on the final when its clearance is read back is sent to Tower at the next report, two seconds later, and the button goes with that. A
press that arrives after the button has gone is read as words.

**Tests.** `TestUnableIsOfferedForAMinuteAfterTheReadback`, `TestUnableEndsWhenTheApproachIsFlown`, `TestUnableAfterTheReadbackIsGivenALevel`,
`TestUnableAfterTheReadbackIsNotSentIntoTraffic`. Not verified in the simulator.

## A164: the turn off an approach the pilot is unable to fly was not looked at for traffic

**What happened.** "Cancel approach clearance, turn left heading" (A158, A160) was checked against the ground, and after the readback its level against traffic. The heading
itself was given whoever was in the way. Found in review.

**What changed.** The way back to the final is given only where it is clear of everybody for two and a half minutes (`wayOut`, `clearOf`). Otherwise the arrival is given
the smallest turn that is clear and off every final, as one turned for traffic is (`headingClear`), and is brought back once the other has gone. Where there is none it is
told "roger", and the next report decides.

**Measured** on the recorded kden/8: the button pressed 8 seconds after each of 78 clearances for 35L and 35R was heard, and the others flown as they did fly. Answers that led
within 1.5 miles of another at its level went from 8 to 2, and within 3 miles from 24 to 10. 15 of the 78 are answered with "roger". Half a minute after the readback, 6 within 3 miles
became 4.

**What pilots hear.** "Cancel approach clearance, turn right heading zero two five, maintain one zero thousand", or "roger".

**Left open.** The others are taken to fly on as they are or to turn onto the final. One given a turn of its own just after can still come close, as SWA668 did.

**Tests.** `TestUnableIsNotTurnedIntoTraffic`, `TestUnableIsTurnedClearOfTraffic`. Not verified in the simulator.

## A163: a base was given, and a heading back out of it within the minute

**What happened.** Three simulated flights, 29 December 2026 (kden/7, kden/8, kord/24). Of 365 bases 61 were followed by a heading back out less than a minute after they were
heard: two calls that undo each other, and the arrival further out for it. SKW5402 was given its base 21 miles out, and 53 seconds later was sent back out for UAL529.

**Why.** The two decisions measured the gap in different ways. The turn onto final waits for another within four miles, along the final or in flying miles, and for one cleared
beside it (`turnOnWaits`). The base looked at flying miles only, and from 20 miles out at nothing (`baseWaits`). At 40 of the 58 that could be placed again, the turn onto final would
have waited already when the base was given. 30 of them were given 20 miles out or more.

**What changed.** The base asks the turn's own question, of where everybody will be 40 seconds later (`wouldBeTakenBack`). While the answer is no the downwind is carried on, which
opens the same gap with no words. It is carried to 25 miles, where the final can last be joined, and was to 20. The other reasons a base waits still end at 20 miles.

**What pilots hear.** A longer downwind now and then, and fewer turns in and out again.

**Measured.** In the arrivals model at O'Hare, 480 new streams against the same streams without the change: bases taken back 27% fewer (24 to 30), severe pairs 15% fewer (12 to
19), calls 5% fewer (4 to 6), landings the same (0.0 to +0.3%). The limit written before the run was half of the bases taken back, and that was not reached.

**Left open.** Most bases taken back still are. In the model about half of those that are left were given at the last place a base can wait to, with the gap still not there, or the
others flew on in another way than was foreseen.

**Tests.** `TestABaseTheTurnOntoFinalWouldNotFollowIsHeld`, `TestABaseWaitsWhereItLeadsIntoAnotherArrival`. Not verified in the simulator.

## A165: headings on vectors were given with no look at traffic

**What happened.** Simulated O'Hare, 30 December 2026 (kord/25). In 28 of the 43 severe pairs a heading given in the last seven minutes already led to a loss within 150 seconds.
AAL2476 was on 291 at 5,000 ft, clear of everybody, was given the way back on 045, and met SKW5559 coming south at the same level.

**Why.** `assignHeading` looked at the ground and at nobody. Only the base was looked at for traffic (`baseLeadsInto`).

**What changed.** An extension, a correction of the downwind and the way back are looked along for two minutes (`headingInstead`). Where one leads into somebody:

- The heading it has is kept while that is clear, and nothing is said. The next report asks again.
- Where that is not clear either, the heading comes with a free level above, in this position's own airspace, with the miles left to come down from it (`climbAlong`). The level
  it left is owed to it, and it is not climbed again until it has that back.
- Where no level is free it is given another heading, by the rules of a turn for traffic: one of a pair, never across a final, three times at most. One turned lately may be,
  because it is being given a heading anyway.
- Where there is none of these it is given the heading that was wanted, as before.

**Never left without an instruction.** A heading is kept for three minutes from when it was given at most (`keptFor`). One that leads to the final, or out along the downwind, is
kept as long as it does, which ends 25 miles out and 45 seconds short of any final (`keptShortOf`). The way back has the three minutes alone. An emergency waits for nobody.

**What pilots hear.** "Turn right heading one zero zero, climb and maintain five thousand", or nothing for a little longer.

**On the recording.** Of 319 such headings 47 change: 26 kept, 18 with a level, 3 another heading. With the others where they flew, 23 go from under three miles to clear and 3 from
clear to under three. Of the 20 severe pairs with such a heading before them 8 get another instruction. 41 headings still lead into somebody, with no way out found.

**Measured.** In the arrivals model at O'Hare, 480 new streams against the same without the change: severe pairs 15% fewer (12 to 19), landings the same (-0.2 to +0.2%), calls 1%
fewer (0 to 2). The limits written before the run were landings no more than 1% fewer, severe pairs fewer at the upper end, and calls no more than 5% up.

**Left open.** A base is not asked this (see A167), and 13 of the severe pairs had a base before them. From 20 miles out it is only looked at for the turn onto final after it (A163).

**Tests.** `TestAHeadingIntoAnotherIsNotGivenWhileThePresentOneIsClear`, `TestAnArrivalIsNotKeptOnAHeadingForGood`, `TestAnArrivalIsNotKeptUpToAFinal`,
`TestAHeadingComesWithALevelWhereBothLeadIntoAnother`. Not verified in the simulator.

## A166: the first vector was given with no look at traffic

**What happened.** The recorded clearances of kden/8 with "Unable approach" pressed (A164). After "roger" the next report decides, and gave AAL2357 "turn right heading one eight zero"
with nothing asked about traffic. That heading was clear when it was looked at. The first vectors of kord/25 are given in the same place: UAL1811 was turned to 070 with SKW3902 coming
down across it, two miles away.

**Why.** `vectorToFinal` looked at the ground only.

**What changed.** A first vector nobody asked for is looked at as in A165 (`firstInstead`), without the climb. While the present heading is clear it waits for the next report, and an
arrival down its final, or a parallel's, is left on it no nearer the runway than the final can be joined. The bounds are those of A165. Otherwise another clear heading is given, and
where there is none the one that was wanted. A pilot who asked is answered at once.

**On the recording.** Of 172 first vectors 5 wait: 2 go from under three miles to clear, none gets worse. 10 still lead into somebody. The 36 answers of "roger" at Denver are followed
by the same words as before.

**Measured.** The same 480 streams, with A165 and this against neither: severe pairs 18% fewer (15 to 22), landings the same (-0.2 to +0.2%), calls 1% fewer (0 to 2). This alone, on
top of A165: severe pairs 3% fewer (0 to 7). The model never presses "Unable approach", so that is its other first vectors.

**Left open.** SWA1241, unable to fly its approach, was cleared for the same one two seconds later. That is the turn onto final and not a heading.

**Tests.** `TestAFirstVectorIntoAnotherWaitsForTheNextReport`, `TestAnArrivalDownItsFinalIsLeftOnItWhileATurnLeadsIntoAnother`. Not verified in the simulator.

## A167: a base far out was given with no look at traffic

**What happened.** The same simulated O'Hare flight (kord/25). GJS4183 and UAL467 were both going out beyond the last base for 28C at 4,000 ft. GJS4183 was turned back in across
UAL467, and they came within two miles.

**Why.** The look before a base (`baseLeadsInto`) ends 20 miles out, and from 25 miles nothing is asked at all, because a downwind is not carried on past there.

**What changed.** Every base is given through the look of A165, two minutes along it (`headingInstead`). Where it leads into somebody:

- The downwind is carried on while that is clear, and nothing is said.
- Otherwise the base comes with a free level above, or another heading is given, by the rules of A165.
- Where there is none of these the base is given as before.

**Never left without a base.** The bounds are those of A165: a downwind that goes on out is kept to 25 miles, and past that for three minutes from its last heading. An emergency waits
for nobody.

**What pilots hear.** The base a little later, or "turn left heading three zero five, climb and maintain five thousand".

**On the recording.** Of 234 bases 105 wait already. Of the other 129, 21 change: 14 wait, 6 come with a level, 1 is another heading. With the others where they flew, 9 go from under
three miles to clear and none from clear to under three; one goes from 1.7 miles to 1.5. Of the 13 severe pairs with a base before them 9 had one that waits since A163, and this holds a
base in none of the other 4: they were not foreseen within two minutes, or had no way out.

**Measured.** In the arrivals model at O'Hare, 480 new streams against the same with A165 and A166 only: severe pairs 6% fewer (3 to 10), landings the same (-0.3 to +0.1%), calls the
same (-0.9 to +0.9%). Each arrival is in the air 1% longer. The limits written before the run were those of A165.

**Tests.** `TestABaseIntoAnotherWaitsOnAClearDownwind`, `TestABaseIntoAnotherComesWithALevel`. Not verified in the simulator.

## A171: the first vector after a go-around said no altitude

**What happened.** Simulated O'Hare, 29 December 2026 (kord/25). GJS4528 went around from 28C. Its first vector was a heading alone, because somebody was at 4,000 ft.
It climbed to the 4,000 its missed approach publishes, and flew there for 26 minutes. In 11 of the 43 closest pairs of that flight one of the two had gone around so.

**Why.** Tower's go-around ends the approach and with it the level Approach has for the aircraft (`eventMissedApproach`). A vector says a level only where one is separated
from everybody. Given none, the aircraft is nobody's to climb (`climbFromLevel`), it is at its level already and so gets none later (`climbToJoin`), and the shared record
keeps the level from before its approach. The others read that one, and took it to be leaving 4,000.

**What changed** (`levelAfterMissed`, `recordMissedLevel`).

- An aircraft vectored off a published procedure is told the altitude to keep (FAA JO 7110.65 5-6-2). The first vector says the altitude its approach is joined at or the
  missed approach climbs to, whichever is higher, or the next thousand feet up to 3,000 above that is separated and nobody's. Where all of those are somebody's it is
  the nearest separated one, and where none is separated it is the published one, where the aircraft is going anyway. It is never below what the position may assign over the
  ground.
- From Tower's go-around until that vector, and again where the vector was never heard, the shared record has the published altitude. That is what Tower told it to fly.

**Measured.** This is a rule put right, and no gain in separation is shown. Replayed on the recorded states of that flight, 9 of its 11 first vectors after a go-around now say
an altitude (the other two had one), and 10 of the 43 closest pairs get a different level. Most pass clear. The worse case is GJS4528: at 5,000 ft it misses UAL1448, and 83
seconds after the old closest point passes RPA3565, descending there in the recording, at 0.45 miles. The arrivals model does not reach this rule: its pilot calls first, and
that answer always had an altitude. With the model changed so that a report comes first, on 480 new streams: severe pairs +0.9% [-1.8, +3.6], landings 0.0% [-0.2, +0.2].

**What does not change.** A level is written down when it is decided, as every level is, a few seconds before it is heard. A field that publishes no missed approach has
nothing put on record.

**What pilots hear.** "Turn right heading zero niner zero, climb and maintain five thousand, vectors ILS runway two eight center approach."

**Tests.** `after_missed_level_internal_test.go`. Not verified in the simulator.

## A175: every arrival was told where it was

**What happened.** On 30 December, in the simulated run at O'Hare, all 125 identifications gave
the position ("radar contact, one eight miles east of Chicago O Hare Intl"). It takes about three
seconds of a channel that was full: 548 calls of Approach were never said. Center had handed over
116 of the 125, each on its own code.

**Why.** Approach gave the position with every identification.

FAA JO 7110.65 5-3-7 has "radar contact (position if required)". 5-3-6 requires it for an
identification by transponder (5-3-3) or by turns. It does not for one by the aircraft's own
position report (5-3-2). An identification is transferred in the handoff (5-4-3), and the receiving
controller confirms it by the discrete code (5-4-6).

**What changed.** In FAA states the position is left out where

- Center, Departure or another Approach handed the aircraft to this field, and it squawks a
  discrete code, the one on its strip where that names one; or
- the pilot reported a distance and a direction, and both matched the radar.

It stays for a first call with no handoff, for no code, 1200 or a code ending in 00, and for a code
that is not the strip's. It stays in every other state: only the FAA's order was read.

**What pilots hear.** "Air Canada five zero one, radar contact, altimeter three zero zero six."

**Measured.** In the arrivals model at O'Hare, 480 new streams against the same without it: calls to
act on that went unsaid 22% fewer (17 to 27), severe pairs 3% fewer (-7 to +2%), landings the same
(0 to +0.3%). The limits written before the run were landings no more than 1% fewer, severe pairs no
more than 2% up at the upper end, and no more calls to act on unsaid.

**Left open.** NAV CANADA, CAP 493 and Doc 4444 were not read for arrivals.

**Tests.** `position_in_contact_test.go`.

Not verified in the simulator.

## A177: behind a stream every arrival was told to look for the field, and flew the ILS

**What happened.** On 30 December, in the simulated run at O'Hare, 109 of 125 arrivals were told
to expect the visual and to report the field. They reported it 106 times, and 7 were cleared for
the visual. The other clearances were 133 for the ILS. The field, the traffic to follow, "roger, expect
visual approach" and the change back to the ILS took 1,792 seconds of the channels.

**Why.** At a US field in visual conditions the visual is what an arrival is told to expect. It is
not cleared within 4 NM of another arrival to the runway (`visualHeld`), and behind a stream there
always is one.

**What changed.** An arrival is told to expect the ILS where all of this holds:

- the field lands on its runway and on a parallel to it, by the configuration in use;
- the runway has an ILS;
- at least three arrivals the field gives that runway have fewer miles to it (`streamAhead`). In
  kord/25 and kord/26 together 2 of the 111 arrivals with that many ahead at their first call were
  cleared for the visual, and 13 of the 142 with fewer. It is 62 of 124 arrivals in kord/25 and 49
  of 129 in kord/26.

No airport is named. What an arrival was told is recorded with the runway
(`approach.approach_briefed`) and stands while the stream grows or shrinks, until its runway
changes or it goes around. FAA JO 7110.65 4-7-10 only wants the pilot told which to expect.

A pilot who reports the field, or asks for the visual, gets it under the same rules as before.

**What pilots hear.** "Expect ILS runway two seven right approach", and no "report Chicago O Hare
Intl in sight".

**Measured.** The same 480 streams, on top of A175: calls to act on that went unsaid 16% fewer (11 to
22), severe pairs 2% fewer (-6 to +1.5%), landings the same (-0.2 to +0.2%). With A175 against neither:
35% fewer (29 to 41), severe pairs 5% fewer (1 to 9), and bases taken back 6% more (3 to 9). The
limits were those of A175.

**Left open.** Two arrivals a minute apart can be told different things, the one ahead with two in
front of it and the next with three. The ATIS names the runways and no approach, so nothing there
says otherwise.

**Tests.** `landing_stream_test.go`.

Not verified in the simulator.

## A178: two were cleared onto one final side by side, the first from beyond 25 miles

**What happened.** Simulated O'Hare, 30 December 2026 (kord/26), 27C. SKW5213 was cleared 28 miles out by one position, and RPA4443 45 seconds later by another, from the other side of
the final with as far to go. They flew down the final 0.04 miles and 14 feet apart from eleven miles out, until Tower sent SKW5213 around. RPA4768 and SKW5105 did the same half a
mile apart ten minutes before, and UAL1660 and SKW5783 on 27R in the flight before (kord/25).

**Why.** A turn waits where one already cleared has as far to go within four miles (`clearedBeside`, A141). `flyingMiles` counts an aircraft straight in only from 25 miles, where a turn
onto the final is still given. Further out it is counted by a downwind, about five miles more, though one cleared there is turning in. SKW5213 came to 33.1 miles and RPA4443 to
28.8: 4.3 apart, where turned in it was 0.1.

**What changed.** The one cleared and the one asking are also compared as turned in from where they are (`turnedInMiles`), and as near by either count is waited for (`asFarToGo`).
`flyingMiles` is the same, so the order of the arrivals, their speeds and their spacing are too.

**What pilots hear.** Nothing new. The second is told its turn later, or keeps its downwind.

**On the recordings.** Of 281 turns onto final in kord/25 and kord/26, 7 wait. Three are the pairs above. The other four (SKW4991, AAL1460, UAL2677, RPA4541) wait 8 to 60 seconds, and
came no nearer than 2.9 miles without it.

**Measured** in the arrivals model on 480 new streams: pairs cleared to one runway inside 2.5 miles and 1,000 feet 42% fewer (34 to 50), those inside 1.5 miles and 500 feet 54% fewer
(40 to 68), landings the same (-0.2 to +0.1%). All severe pairs -0.3% [-3.2, +2.6], which misses the limit of +2% written before the run. Sent back out +3.1% [+1.6, +4.7].

**Tried and left out.** The turned-in count alone, in place of the other: pairs on one final 22% fewer (13 to 31), and severe pairs +0.4% [-2.7, +3.5]. Taking everybody cleared as turned
in whatever its heading, or the same in `oppositeAhead`, gave more severe pairs on an earlier model.

**Left open.** Tower had both pairs of kord/26 side by side for a minute and a half, told both to continue, and sent one around under six miles out. One caught up from behind on the final is another fault (UAL609 and UAL1008).

**Tests.** `TestATurnWaitsForOneClearedFurtherOutThanTheInterceptWindow`, `TestOneAsFarToGoByEitherCountIsWaitedFor`. Not verified in the simulator.


## A184: an arrival in its turn was turned away from traffic its heading would have cleared

**What happened.** Simulated Denver, 30 December 2026 (kden/10 and kden/12). 31 arrivals were turned away from another, 9 of them in the middle of a turn. In 5 of the 9 the heading
they were turning onto kept about four miles or more. SWA264 was coming round onto 270 when it was turned off it, and came within 0.4 miles of UAL2772, not 3.9.

**Why.** An arrival was foreseen along where its nose pointed. In a turn that is nowhere it is going.

**What changed.** An arrival still turning onto a heading it has heard is foreseen round the turn and on along that heading (`turningOnto`, `throughTurn`). It is for a minute and a half after the
heading was given and while the track is more than 20 degrees off it. Then it is foreseen along its nose again, so one that does not turn is seen.

**Why it is safe.** The question of a safety alert (`unsafe`) still takes the aircraft as it points, and is asked first. The minima are the same.

**What pilots hear.** Fewer turns away in the middle of a turn.

**Measured** in the arrivals model on 480 new streams: all severe pairs 6.1% fewer (1.9 to 10.4), instructions to act on that went unsaid 8% fewer (2 to 14), landings the same (-0.2 to
+0.2%). It is inside the limits written before the run: landings no more than 1% fewer, severe pairs no more than 2% up.

**Left open.** Another's track does not say that it is turning, so the other of a pair is still foreseen along its nose. UAL2412 (0.88 miles from UAL302) and DAL1317
(1.24 from FFT2350) were given a base toward one cleared that was still turning in, and this does not stop that.

**Tests.** `heading_read_back_internal_test.go`, from the recorded positions. Not verified in the simulator.


## A181: a turn was given beside one cleared that was still coming round

**What happened.** Simulated Denver, 30 December 2026, 35R. SKW4710 was cleared in the turn from its downwind, and UAL2853 was cleared 18 seconds later by another position with as far
to go (kden/10). They were on one final for six minutes, 1.2 miles and 370 feet apart at the nearest. ATN3391 was cleared 16 seconds after SWA4569 in the same way (kden/12).

**Why.** The rest of A178. A cleared aircraft pointed more than 120 degrees off the final was counted by a downwind, about five miles more than it had to fly. In a turn from a
downwind it points that way for the first half minute after its clearance.

**What changed.** One cleared, 6 to 25 miles out and within eight of the final, is also counted as turned in from where it is, whichever way it points (`clearedMiles`). Only the
one cleared is: the one asking may still be on its downwind. `flyingMiles` is the same, so the order, the speeds and the spacing are too.

**What pilots hear.** Nothing new. The second is told its turn later, or keeps its downwind.

**Measured** in the arrivals model on 480 new streams: pairs cleared to one runway inside 2.5 miles and 1,000 feet 32% fewer (20 to 44), those inside 1.5 miles and 500 feet 83 to 27,
all severe pairs -2.3% [-4.7, +0.1], landings the same (-0.2 to +0.1%). It is inside the limits written before the run.

**Left open.** Further out than 25 miles one cleared still counts so only while it points toward the final. Counting it at any distance gave more severe pairs on an earlier model.

**Tests.** `TestATurnWaitsForOneClearedThatIsStillTurning`, from the recorded positions. Not verified in the simulator.


## A179: the turn onto final came after the final was crossed, on the way back from a turn

**What happened.** Simulated Denver, 30 December 2026 (kden/12), 35R. SKW5348 was turned for traffic and given 305 as its way back. It was cleared 110 seconds later, 0.4 miles from the
final at 269 knots. It crossed the final and 35L's beside it, and passed 900 feet over SKW5634 there.

**Why.** An arrival in a turn is left to finish it, except where waiting for the roll-out would carry it through the final (`interceptInTheTurn`). That exception was for a base only. A
way back that is flown as a downwind can cross the final too, and is no base on record. Its turn ended 26 miles out, where only one on its base is turned in.

**What changed.** The exception holds for any heading read back that leads onto the final, except a turn for traffic and a downwind still short of its end. Where the heading is no base,
the final also has to be joined in time from there. Everything else that keeps a turn onto final waiting still does.

**What pilots hear.** "Turn right heading three two two, ... cleared ILS runway three five right approach" in the turn, half a minute earlier.

**Measured** in the arrivals model on 480 new streams, nothing moves: all severe pairs +0.1% [-1.1, +1.3], landings the same (-0.1 to +0.1%). It is inside the limits, and rare.

**Left open.** At least 9 arrivals in the two flights crossed their final by more than half a mile, not all of them from this. UAL2412 heard its clearance only on the final.

**Tests.** `way_back_turn_internal_test.go`, from the recorded positions. Not verified in the simulator.


## A182: arrivals waited at 10,900, 11,900 and 12,900 beside others at 10,000 and 11,000

**What happened.** Simulated Denver, 30 December 2026 (kden/12). Approach gave 164 levels that were no whole thousand and 173 that were, 10,900 the most often (37 times). 12 of the
36 pairs too close to each other were 880 to 999 feet apart, and 8 of 34 in the flight before (kden/10).

**Why.** An arrival comes down to where its approach is joined, 9,000 feet there, or to the lowest level the ground on its way allows where that is higher. The ground is known in
hundreds of feet: 10,900 on most ways in. A level somebody else has is stepped over a thousand feet at a time from there (`freeOfWaiting`), so the next were 11,900 and 12,900.

**What changed.** Where the ground raises the level, and another arrival of Approach's is within 20 miles, the level is the next whole thousand up (`overGroundInThousands`). It is not
for one on its base, one cleared or an emergency, and nobody is climbed for it. With nobody near an arrival comes down as far as the ground allows, as before.

**What pilots hear.** "Descend and maintain one one thousand", not "one zero thousand niner hundred".

**Measured.** The arrivals model has no ground. On 120 streams its counts are the same with and without this.

**Had no effect at Denver.** The rule compared the level the ground raises an arrival to with the level it is due, and that has the 10,900 in it already. See A188.

**Left open.** On its base an arrival still goes down to the ground's hundred.

**Tests.** `TestALevelRaisedOverTheGroundIsAWholeThousandWhereOthersWait`. Not verified in the simulator.


## A185: an arrival was turned in ahead of one cleared, and the miles its turn takes were not counted

**What happened.** Simulated Denver, 30 December 2026 (kden/12), 35R. UAL2412 was cleared by one position, and UAL1758 62 seconds later by another, ahead of it. They flew the final 2.3
miles apart at one speed for five minutes. Tower sent UAL2412 around, with UAL1758 still on the runway.

**Why.** A turn waits where one cleared has as far to go within four miles (A141, A178). UAL1758 had 4.2 miles less. But it was in its turn from the downwind, which took about a minute
and brought it hardly nearer the runway, while UAL2412 flew three miles. After a clearance Approach gives no more speeds, so what was left stood.

**What changed.** The two are also compared as they will be once this arrival has rolled out on its intercept (`asFarOnceTurned`), and under four miles then is waited for. It is another
reason to wait, and none of the others is dropped.

**What pilots hear.** Nothing new. The second is told its turn later, or is sent out again.

**Measured** in the arrivals model on 480 new streams: pairs cleared to one runway inside 2.5 miles and 1,000 feet 71% fewer (57 to 84), those inside 1.5 miles and 500 feet 83 to 13,
landings the same (-0.1 to +0.3%). All severe pairs +0.8% [-2.2, +3.8], which misses the limit of +2% written before the run. With A179, A181, A182 and A184 as well they are 6.5%
fewer (2.3 to 10.7).

**Left open.** A pair already under three miles on one final is still left to Tower.

**Tests.** `TestATurnWaitsWhereOneClearedWillBeTooCloseOnceItIsFlown`, from the recorded positions. Not verified in the simulator.


## A186: past the last base a base was given with no room for the turn

**What happened.** Simulated O'Hare, 31 December 2026 (kord/30). UAL1005, ENY4088, GJS4528 and SKW5406 were 0.7 to 1.4 miles beside their final, flying away from the field, when they
were given their base. The turn took them 1.1 to 2.2 miles through the final, and each came within 1.4 miles of another arrival.

**Why.** An arrival too near the final to turn in is first sent out on its own side. That was only done up to 22 miles out. Beyond, the base was given whatever the room.

**What changed.** It is sent out for the room up to 30 miles (`widenedNM`). Beyond that the base is given as before, so nobody is sent out without end.

**What pilots hear.** One more heading, 20 degrees off the downwind, before the base. In all no more instructions than before.

**Measured** in the arrivals model on 480 new streams: arrivals through their final 29.7% fewer (25.6 to 33.9), severe pairs 6.8% fewer (2.5 to 11.1), bases taken back 14.4% fewer, landings
the same (-0.3 to 0.0%), instructions the same (-1.1 to +0.7%). An arrival is 1.3% longer in the air. Pairs cleared beside each other 77 to 95, which could be chance.

**Left open.** An arrival that hears its base late still goes through: GJS4528 heard it 16 seconds after it was given and SKW5406 25.

**Tests.** `TestABasePastTheLastBaseWaitsForTheRoomToTurn`, from the recorded positions. Not verified in the simulator.


## A187: an arrival was held on its base for one not cleared, and flew through its final

**What happened.** Simulated O'Hare, 31 December 2026 (kord/30). UAL1349 was on its base for 27R at 4,000 feet. Its turn onto the final was held for 38 seconds and it crossed 27R. It
was cleared 14 seconds later, heard it 30 seconds after that, and was by then on the final of 28C, 0.29 miles beside UAL1928 at the same height.

**Why.** The turn waited for UAL2347, also for 27R and within four miles in distance to go. UAL2347 was not cleared, and was itself being sent out again. It counted until its track had
turned away from the final.

**What changed.** An arrival on its base that would go through its final if it turned any later is no longer held for others that are neither cleared to that runway nor on its final
(`lastTurnBeforeFinal`).

**Why it is safe.** It still waits for one cleared to its runway, one on the final, one the console has no flight for, and for one cleared to the runway beside. Going through the final
leads to the next runway's arrivals. The one not cleared can still be sent out, but the two may be close until it is: UAL2347 was 2.7 miles away at the same height.

**What pilots hear.** Nothing new. The clearance comes before the final is crossed.

**Measured** in the arrivals model on 480 new streams: arrivals through their final 15.4% fewer (12.1 to 18.8), severe pairs -3.0% [-6.3, +0.3], bases taken back 6.6% fewer, landings the
same (0.0 to +0.3%), instructions 1.6% fewer. With A186 as well: through the final 36.6% fewer (32.4 to 40.8), severe pairs 8.3% fewer (4.2 to 12.5), landings the same.

**Left open.** A pilot who hears the clearance late still goes through.

**Tests.** `TestAnArrivalIsNotHeldThroughItsFinalForOneNotCleared`, from the recorded positions. Not verified in the simulator.


## A188: the whole thousands of A182 were never given at Denver

**What happened.** Simulated Denver, 31 December 2026 (kden/13), the first flight with A182 (#1891). 10,900 was given 35 times, 37 times in the flight before. About 60 levels that were no
whole thousand went to an arrival with another of Approach's within 20 miles. FFT3156 at 10,900 and DAL1113 at 10,000 came within 0.65 miles as they joined, 900 feet apart.

**Why.** A182 rounded a level up only where the ground raised it above the level the arrival was due. The level due (`interceptAltitude`) has the sector altitude in it already, so
10,900 was compared with 10,900 and nothing looked raised. The test of A182 gave the published 9,000 by hand and did not see it, and the arrivals model has no sectors.

**What changed.** `overGroundInThousands` measures from the altitude the approach is published to be joined at, and an owed level goes through it too (`waitingLevel`). One waiting at the
whole thousand is not told the last hundred feet down when the others have gone.

**What pilots hear.** "Descend and maintain one one thousand", not "one zero thousand niner hundred". Alone, on its base or cleared, an arrival still comes down to the hundred.

**Measured.** Counted roughly on the recordings, 52 of the 119 levels given in kden/13 that were no whole thousand would have been one, and 67 of 139 in kden/12. The arrivals model has no
sector altitude: on 120 streams every count is the same with the change and without.

**Left open.** Arrivals near others wait up to 900 feet higher, so they have more height to lose from the base on.

**Tests.** `sector_level_internal_test.go`, through the first descent and the owed one, from the recorded positions of SWA668 and FFT3156. Not verified in the simulator.


## A189: an arrival given its base thirty miles from the final went down to a level already taken

**What happened.** Simulated Denver, 31 December 2026 (kden/13). ATN3391 called in 16 to 20 miles beside the finals at 14,600 feet and was brought down to 10,000 with its first vector.
AAL2762 and SWA4569 were at 10,000 there. It came within 0.25 miles of SWA4569. SWA1755, first vectored 33 miles beside the final at 20,000 feet, met UAL1475 at 10,000 in the same way: 1.26 miles.

**Why.** An arrival that calls in already past where the downwind turns is given its base with the first vector. From then on it was on its base, and an arrival on its base goes down to
the altitude it joins at, whoever waits there: it is meant to turn in within a minute or two. These had ten minutes to fly. Nine arrivals of that flight began so.

**What changed.** A base counts for the level (`comesDownOnBase`) only within `interceptLateralNM`, eight miles, of the final. Farther out the arrival is kept off the levels of the
others that wait, a thousand feet above one low and near, and on a whole thousand over the ground. The rest of the descent is owed to it and comes on the way in.

**What pilots hear.** "Descend and maintain one one thousand" with the first vector, and the last thousand feet later, in a call of its own.

**Measured** in the arrivals model, 480 new streams: arrivals crossed their own final 4.2% less before their clearance [-7.1, -1.4]. Severe pairs 6,074 to 6,030, -0.7% [-4.1, +2.7]: no proof
of an effect, and the upper end is over the limit of +2% set before the run. Landings +0.1% [-0.1, +0.3].

**Left open.** Only these two of the 13 pairs of waiting arrivals that shared a level were traced.

**Tests.** `TestABaseGivenFarFromTheFinalWaitsAtALevelOfItsOwn`, from the recorded positions. Not verified in the simulator.


## A190: an arrival was cleared down through the one it had to cross to reach a parallel final

**What happened.** The same flight, 18:13:19. UAL1450 was on its base for 35L at 11,000 feet, east of the final of 35R. AAL2762 was cleared for 35R and joining at 10,000, 3.5 miles away.
UAL1450 was cleared to "maintain niner thousand until established": across that final and through that level. They passed at 0.27 miles.

**Why.** The level kept until established (`levelUntilJoined`) looks for somebody in the way. AAL2762 was not on its final yet, so it was flown straight on, and UAL1450 as if it already
had its new heading. Both then pointed the same way, 3.4 miles apart for good. In fact one had its turn to fly toward the other, and the other was about to turn up its final.

**What changed.** `meetsAcross` looks at every arrival cleared for a parallel whose final lies between this one and its own. This one is flown round its turn and the other onto the final it
was cleared for, until this one has joined. Where they would lose three miles and a thousand feet, the next thousand feet up is tried, as for anybody else in the way.

**Why it is safe.** It only ever keeps an arrival higher, never above the level it has. Two established on parallel finals are still beside each other as published (5-9-7).

**What pilots hear.** "Maintain one one thousand until established on the localizer" for one of the arrivals that cross.

**Measured** in the arrivals model, 480 new streams, against A189: severe pairs 6,030 to 6,005, -0.4% [-2.7, +1.9], landings -0.2% [-0.3, 0.0], both within the limits set before. Cleared
pairs beside each other 79 to 91 [-2.7, +33.0], which can be chance. The model shows no gain; the case for it is the recorded one.

**Left open.** Where the level it has is no thousand feet away either, it is still cleared.

**Tests.** `crosses_parallel_internal_test.go`, from the recorded positions. Not verified in the simulator.


## A191: an arrival sent back out from its base crossed its own final, and had no room for the next one

**What happened.** Simulated Denver, 31 December 2026 (kden/13). 12 arrivals were sent back out while they were on their base, for traffic or for their height, and 8 crossed their final in
that turn. Then they were a mile or three beside it, 30 to 35 miles out, and were given a base again. UAL1607, SWA1732, UAL1302, SKW5866, UAL631 and ATN3391 went through the final a second time.

**Why.** Two faults. The turn from a base back out leads through the outbound course, three miles toward the final at 245 knots, and nothing looked whether they were there. And A186 widened an
arrival with no room for its base only as far as 30 miles out: farther out it was given its base whatever the room.

**What changed.** An arrival on its base is sent back out only where the turn stays half a mile on its own side (`turnsOutBeside`). Otherwise it goes round a three-sixty, away from the final,
and only where that is not possible either is it sent out as before (`outOrRound`). A base with no room for its turn now waits as far as 38 miles out: until then the arrival keeps its
heading away from the final and its level. At 245 knots that gains 1.4 miles a minute, and four are enough. The bound is there for a pilot who hears nothing.

**What pilots hear.** "Make a right three-sixty" in place of a heading back out, from close to the final.

**Measured** in the arrivals model, 480 new streams, against A190: severe pairs 6,005 to 5,523, -8.0% [-11.7, -4.4], arrivals across their own final before their clearance -9.4%
[-12.8, -6.0], landings +0.1% [-0.1, +0.3], minutes to land the same. The count of crossings is new: the old one missed an arrival that crosses in its turn back out. With A189 and A190,
against main: severe pairs -9.1% [-12.9, -5.3], crossings -12.2% [-15.9, -8.5], landings +0.1% [-0.1, +0.3].

**Left open.** The model flies O'Hare. One with the finals, the ground and the arrivals of Denver is later work. A base heard half a minute late still goes through.

**Tests.** `TestAnArrivalOnItsBaseIsSentOutOnlyWhereTheTurnStaysBeside`, from the recorded positions, and `TestABasePastTheLastBaseWaitsForTheRoomToTurn`. Not verified in the simulator.


## A192: an arrival was cleared for its approach from where it could not come down

**What happened.** Simulated Denver, 31 December 2026 (kden/13, 18:45:12). UAL631 was on the final of 35R when a traffic alert took it back up to 10,000 feet and cancelled its clearance.
50 seconds later it was cleared again: nine miles out at 9,755 feet, 1,500 feet above the glidepath. Tower cleared it to land and it went around 860 feet above the threshold.

**Why.** An arrival is never too high for its turn in where it is at or below the altitude it joins at (`excessFt`). That altitude has the sector altitude in it, 10,900 feet at Denver, so
9,755 was low enough nine miles out. It is the mistake of A188 in another place.

**What changed.** One already on its final, within a mile of it and pointing along it, is measured against the glidepath where it is, unless it is at or below the altitude the approach is
published to be joined at. Too high, it is sent out or round as any other. Where neither can be given it is not cleared, and the next report asks again.

**What pilots hear.** A heading back out in place of an approach clearance that cannot be flown.

**Measured.** Of the 171 approach clearances of two simulated Denver flights (kden/12 and kden/13) it would have stopped one, UAL631's. The arrivals model has no
sector altitude, and on 120 streams every count is the same with the change and without.

**Left open.** The turn back out crosses the final it is on.

**Tests.** `TestOneOnItsFinalAboveTheGlidepathIsNotCleared`, from the recorded position. Not verified in the simulator.


## A197: a descent into traffic the pilot had been told about was never stopped

**What happened.** Simulated Denver, 31 December 2026 (kden/14). UAL1302 was given 10,000 feet at 18:19:20, and SKW5866, 1.2 miles from it, 11,000 five seconds later. Both were turned to 200. UAL1302
came down through SKW5866's level at about one mile (18:24:40). Two minutes before that 12,000 was free, and nobody gave it.

**Why.** Each descent was looked at while the other still flew straight on, and looked clear. The loss that it led to was foreseen later, but the encounter between the two was already open: UAL1302 had
been told about SKW5866 before either had the descent. Traffic in an open encounter was only climbed over in the last minute, or turned from (`safetyAlert`), and no heading was clear.
On nearly one track an encounter does not end.

**What changed.** An aircraft only told about the traffic is stopped short of it when it has since been given a climb or descent that leads into it, and a level is free (`stopLater`). It is the
ordinary stop (`plannedStop`). It waits a minute after the last word about traffic, and until the level it has is read back.

**What pilots hear.** "Traffic, two o'clock, one mile, one one thousand, CRJ7, descend and maintain one two thousand, expect lower."

**Measured** in the arrivals model, 480 new streams against main: severe pairs 5,630 and 5,630, 0.0% [-0.6, +0.6], landings 0.0% [-0.1, +0.1], both within the limits set before (no more than 1%
fewer landings, no more than 2% more severe pairs). Pairs closer than radar separation -0.3% [-0.6, 0.0]. It acts seldom there: 24 of the 480 streams differ at all. The model shows no harm
and no gain; the case for it is the recorded one.

**Left open.** Two that are with one position are worked through the one farther from the field (`theirsToWork`). Where the one that descends is the nearer, it is not stopped. UAL1302 was
the farther one until 18:23:15, a minute after the loss was first foreseen.

**Tests.** `stop_later_internal_test.go`. Not verified in the simulator.
