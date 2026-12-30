# The shared questions

`internal/atc/readback` and `internal/atc/answer` are the two questions all seven
controllers ask through one package. Both are asked about texts rather than
decided about aircraft, and a role owns everything after the answer. The files
are listed in [Controllers](controllers.md#internalatcreadback); this page is the
reasons and the limits. The design of lookups and the open tier is
[`../architecture/lookups.md`](../architecture/lookups.md).

## Was it read back

The first is whether a pilot read an instruction back. `internal/atc/readback`
is given the words the controller transmitted and the words that came back, and
answers correct, incorrect or unverified. It is shared because that question has
no role in it, unlike intent, which is different for every seat. Everything
after the answer stays in the role's own `readback.go` — the correction, the
reissue, the timer, the event, and what the facility requires back whatever the
words say. Nothing the check returns is ever spoken: a role corrects a pilot
with its own instruction.

The readback check is the one shared prompt, and it is shared for the reason the
intent prompt cannot be: it is asked two texts and returns a verdict about them,
with no role vocabulary, no slots to fill and nothing to authorize. Its own
failure behavior is a third answer rather than a guess — a provider that failed,
timed out or came back below the confidence gate is `unverified`, which is not
`incorrect`. That distinction is the point. Treating a slow provider as a wrong
readback reissues clearances at pilots who already have them, and treating it as
a right one confirms a clearance nobody checked; every role turns `unverified`
into "say again" and leaves its readback timer running.

## What the readback check decides without the model

`internal/atc/readback` has one too, and it is the only corpus that is not a
role's. It has to exist: the comparison it covers used to be seven packages of
string handling with deterministic tests in the gate, and those tests would now
be asserting a stub's opinion. Every rule they protected was paid for by a live
finding — 07/25 is one runway, a code inside a frequency was never said as a
code, an abbreviated route is still a readback, a procedure name bent by the
transcriber or spelled in phonetics is still that procedure — so each is a case
there, against the model that will actually decide it. Names are the one place
the check second-guesses the model toward "correct": a name spelled in
phonetics is handed to the model as the name, and an "incorrect" that differs
only in a spoken name's letters — five letters or more, same first letter and
number, within two edits — is the same name. An airport identifier is spelled
rather than spoken and gets no such allowance, and a number that differs never
does. A hold short is the one place it second-guesses the model toward
"incorrect": a "correct" for an instruction that said "hold short of runway"
becomes incorrect, hold short missing, when the pilot's words hold neither
"hold" nor "short" (FAA JO 7110.65 3-7-2 b). The model called two such
readbacks correct on its own corpus. Only the words' absence is decided there;
a hold short read back with the wrong runway is still the model's to judge.
The transponder code and the procedure get the same treatment in the same
direction. A "correct" for "squawk 4776" is incorrect, squawk missing, when the
pilot's words carry neither the word nor the four digits outside a frequency:
"128.4776" is not the code said back. A "correct" is incorrect when the pilot
names a different arrival or departure plainly, as a name, a number and the
kind, and that name is not the controller's under the names allowance: MERIT
four for DEANS four. The model called the first correct three runs in three
and the second two in three. A level gets it too (Doc 4444 4.5.7.5.1): a
"correct" for "climb and maintain 13000" is incorrect, altitude missing, when
the pilot's words carry no "level", "thousand" or "hundred", no climb, descent
or "maintain" with a number after it, and not the level's own number whole.
Out of Ottawa "fly heading 055 vectors to TACO" was accepted for a climb and a
heading. A speed after "maintain" and a level to "expect" are not levels. The controller's own words go to the model with their digits as
numerals, the form the transcriber writes the pilot's in — at FL380 the model
read "flight level three eight zero" as 3800 and rejected "flight level 380" —
and an "incorrect" whose expected value is a number the controller never said
becomes "unverified", never "correct".

## Which fact did they want

The second is what a pilot wanted when a seat understood them perfectly and
their request is on no intent list — which is most of what a real frequency
carries between the procedural exchanges. `internal/atc/answer` is given an
enumeration of facts the position holds and the transmission, and returns which
of those keys were asked about, or an honest none. It is shared on the same
argument and passes the same test: it never learns what a key means, and a key
is all it can return, so it authorizes nothing. What each role owns is which
facts go on its sheet, what each one sounds like, whether to ask at all, and the
value itself — the role looks that up by key, so nothing the model wrote reaches
a radio. It is the one task in this console allowed to reason, which is measured
rather than assumed and costs tens of seconds, so a role stands the pilot by and
answers on a later activation rather than holding the frequency open. Every way
of not knowing — a failed provider, an answer below the gate, one the provider
did not finish, one naming no fact — is one branch, and it asks the pilot for
their request rather than for their words. A reading the model was unsure of is
not one of these: that is a transmission in doubt, and it is still "say again".

Every role answers a pilot it understood and has no procedural act for. A
confident `off_procedure` or `unknown` stands them by and a second activation
reports whichever fact they wanted, chosen from the role's own enumeration by
`internal/atc/answer` and looked up again by the role, so no value the model
wrote reaches a radio. Two transmissions because that call is the one allowed to
reason and takes tens of seconds; a pilot whose newer transmission reaches the
same position is answered about the newer thing instead, and one whose newer
transmission went somewhere else is still answered — the answer waits once for
it and then goes out, because "stand by" is a promise. The three doubts keep
"say again": a failed provider, a reading below the gate, and audio the
transcriber could barely read. A seat with nothing on its sheet answers on the
spot, which is Oceanic before its first position report.

A request the answer places on no fact the seat holds is "unable", and
"unable" alone leaves the pilot where they were. So the same package asks once
more, in the same shape: `answer.Explain` is given the role's enumeration of
next steps — who handles it, what to ask for instead, nobody has it — with the
aircraft's telemetry, its filed plan and the last three exchanges before the
question, across every position, from `contract.Exchanges`. It returns a key
and the role says its own sentence for it, with values it looks up itself, so
nothing the model wrote reaches a radio here either. It is decoded as a
judgement rather than reasoned, and every way of not explaining is the
sentence the seat said before.

The first question is shown those three exchanges too, and nothing else of the
situation, because that is what measured best. A pilot's "what was their
frequency" or "confirm the last two digits" points at an exchange, and with the
exchanges the shared corpus went from 16 of 20 to 60 of 60 over three runs;
adding the telemetry and the plan made the model call "after alpha where do we
go", asked at the gate, nobody's fact three times out of three. The situation
is gathered once when the answer is prepared and handed to both questions.
`TestMeasureAnswerContext` (`ZOAL_ATC_MEASURE_CONTEXT=1`) is the measurement;
`docs/design.md` has the table.

### The stand-by and the desk

The bookkeeping around that question is shared with it, because all seven
seats kept it identically: `answer.Desk` holds the question a pilot was stood
by for, the timer that brings it back, the one wait for a newer transmission
and the answer held back one activation, and reduces its own events onto the
role's state under the role's own event names. It returns a verdict —
stand by, say again, say it now, work it out — and the role speaks.

## Lookups: facts a seat can find out

Beside the facts a seat holds, it may offer **lookups**: facts it can find
out, each a key taking arguments from a closed domain the role declares (an
enumeration, or a value its own `Accept` recognises, such as an ICAO
identifier navdata knows). The model names one with the arguments filled in,
for example `field_weather:CYUL`. `answer` drops any argument outside its
domain, as it drops an invented key, and the role reads the value through its
own ports and says it. The model never sees the value. Center is the first
seat with lookups: another field's weather, ATIS, frequencies and elevation,
and the distance to any airport or fix. `docs/architecture/lookups.md` is the
design, including the open second tier, which is not built yet.

A lookup can also be the **landline**: Center phoning the destination's
approach position (`ask_position:destination_approach:<topic>`). The call is
a coordination of kind `contract.CoordinationInquiry`, with a closed
`InquiryTopic`, addressed to one position. The answer, `InquiryAnswer`, is
facts addressed back to the position that asked, never a sentence. The
answering role decides them from its own policy, so Approach tells Center
exactly what it would tell the pilot, and answering takes nothing on. The
asking seat's `Desk` holds the question while it waits, and says its own words
when the reply comes, or after twenty seconds without one. The carrier
addresses inquiries by position, as it does handoff offers, because the
position phoned is usually nowhere near the aircraft.

The aircraft's own readings are a lookup too. Center reads
`aircraft_reading:<item>` (selected altitude, baro setting, selected heading,
transponder mode and code, indicated airspeed) from `AircraftState.Cockpit`.
The client streams these in every telemetry frame, the way Mode S Enhanced
Surveillance downlinks them, so they are read on the spot, not fetched. Each
is nil where the client did not report it, and an item with nothing behind it
is never offered.

## The open tier

**The open tier is the one place the model's words reach a radio, and only
under this check.** A question the catalogue placed on nothing goes there
only when both of these hold:

- the explanation chose `answer.LookItUp`, which is offered only for an
  information question;
- the tier is on (`contract.SettingOpenLookups`, `-open-lookups` /
  `ZOAL_ATC_OPEN_LOOKUPS`), which it is unless the console is started with it
  off.

A role's tools are sources of data, never questions: one tool per source
(an airport, a station's weather, a place, the airspace, the aircraft, the
traffic, the flight, the position's own record, the conversation, an
operator). Each returns the whole record, decoded and labelled, and the
model works the answer out of it. Center's `OpenReads` names the port each
tool reads, and a test fails the gate when a port in `roles.Dependencies` holds
data that no tool reaches. Tools drawn around questions left "how long is Boston's
longest runway?" with nothing to call.

There, `answer.Open` gives the model the role's read-only `answer.Tool`s in a
tool-calling conversation (`ModelTaskLookup`, `/api/chat`, reasoning on, each
assistant turn sent back with its thinking). The limits are three rounds, a
repeated call answered from its first result, a last round with no tools, and
90 seconds for the whole loop. The model writes one sentence. It is spoken only
if `answer.Grounded` passes it:

- a tool found something in that conversation, so a sentence from the model's
  own memory is not said even when it holds no number (#1411);
- every number in it came back from a tool in that conversation, which is why
  tools return decoded text, not coded reports;
- it has no number written in words;
- it has no instruction or clearance word;
- it names no aircraft;
- it is at most 25 words.

A sentence that fails is not repaired, and the pilot hears the "unable" they
would have heard anyway. The role reads the numbers in its own voice. Every
question that reaches the tier is recorded as an event, said or refused, with
the tools it called, because each one is something the catalogue should have
covered. With the tier off, the explanation is not offered
`look_it_up`, and the console is what it was before the tier existed.

### Tools that answer later

A tool whose answer comes later, another position's or the aircraft's, is
`Async`. Calling one stops the conversation, which the role keeps with the
question as plain data (`answer.OpenState`, `Desk.Wait`). The role sends the
call and carries the conversation on when the reply arrives, or with "no
answer" after 45 seconds. Center's `ask_position` phones the destination's
approach position with a question in words. Approach answers through its own
answer desk and returns the facts it chose as values, so the sentence Center's
model writes is still checked against numbers that came from a position. Center's `read_dataref(path)` asks
the aircraft: the query rides `Outcome.Queries` to the client's own
`telemetry_query`, and the transmission worker returns the
`telemetry_query_result` to the asking position as an `InputAircraftReading`.
Reading only: no frame here can write a dataref.
