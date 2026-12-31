# The pilot menu: a call made by pressing a button

Status:
1. **Built (console):** the contract (`contract.Menus`, `Menu`, `MenuItem`,
   `Transcript.Selection`, `InputMenuWanted`, `AbsentModel`), the readback
   key, the runtime's menu stream, routing's menu requests, the panel's
   `pilot_call` and `pilot_menu` actions and the `pilot_menu` push. All seven
   roles have a menu, and a test flies each by button with no model.
2. **Built (console):** `-llm-url=none` starts a console with no model.
3. **Built (plugin, x-z7a/zoal-atc#32):** the HUD's flight number when
   expanded, the scrolling call strip, "my voice", the
   next-frequency button and auto readback. Not yet flown in the sim.

## The problem

Pilots flying with the console reported three things on 19 November:

1. The HUD drops the flight number when it is expanded.
2. Changing to the frequency they were just given is a trip to the radio
   panel, when the console already knows the number.
3. Pilots who are not native English speakers fail readbacks they said
   correctly. The words reach the console through whisper in the cockpit. An
   accent it was not trained on comes back as a different number, a missing
   "hold short" or a runway nobody said. The readback check is then right to
   call it incorrect: it judges the words it was given.

The third is the one that changes the design. Better recognition would help,
but it would not fix the problem. A pilot who knows exactly what they want to
say still has no way to say it that the console can be sure of.

## What this adds, and what it leaves alone

This adds a third way into a turn beside speaking and typing: **pressing a
button the controller offered**. Speaking and typing are unchanged and stay
available on every console. A pilot may speak one call, type the next and
press a button for the readback. Every role's judge, the readback check, the
answer desk and the open tier work on spoken and typed turns exactly as they
did before.

## There is no mode

A pilot can always speak and can always press. Nothing switches between them,
and nothing reads whether a model is configured to decide which a pilot may
use. Three consoles work:

| Console | Speak (PTT) or type | Press |
|---|---|---|
| model, client without the menu | as before | not drawn |
| model, client with the menu | as before | yes |
| no model (`-llm-url=none`) | answered as a provider that is not there | yes |

A console with no model is the same console, with every model call answering
`contract.ErrModelAbsent`. Every role already answers that the way it answers
a failed provider: a spoken or typed call is "say again", a readback it
cannot check is unverified, a question it cannot place gets the sentence the
seat says when it does not know, and sector naming in `routing` falls back to
the first published position. The menu is what keeps that console usable. A
model that is configured but not ready is still fatal at startup, because
somebody asked for it.

## The shape

### A role offers its own menu

The buttons come from the controller working the aircraft, not from the
plugin and not from a shared list. A list kept in the plugin or in a shared
package would be the global intent registry CLAUDE.md refuses, and it would
fall out of step with every role the first time a role added an intent.

This is the shape `answer` already has, turned towards the pilot. `answer`
asks the model which of a role's enumerated keys a pilot asked about. The menu
asks the pilot instead. A role implements `contract.Menus`:

```go
Menu(ctx context.Context, turn contract.Turn) (contract.Menu, error)
```

Each item is a key the role chose, a short label for the button, the sentence
the pilot is heard to say, and whether it is the readback. `Menu` also carries
`NextFrequencyHz`, the channel the position told the pilot to contact, where
it has.

A menu is a **projection of the role's state**, the way its private state is a
projection of its events. `Menu` reads the state and the input and may read
the role's ports, and decides nothing: no events, no transmission, no
reservation. Nothing commits it. The runtime asks for it:

- after every turn it commits for the flight (`Worker.Process`), after the
  outcome is published, so the cockpit is never offered a call about a state
  whose transmission it has not been sent;
- when the cockpit asks, which is an `InputMenuWanted` the runtime answers
  without running the role's policy.

It goes on its own stream, `controller-menu` (`runtime.MenuEvent`), never on
the outcome stream. Activation learns which roles hold state about a flight
from the outcomes it reads, and a menu request is not a role working the
flight. A runtime test holds this.

The carrier (`panel.MenuCarrier`) sends the cockpit fewer than that. Its fence
(`redis.MenuFenceStore`) keeps, for each slot the cockpit holds a menu in
(flight, role and channel), when the last menu sent there was decided and what
it offered. A menu decided earlier is out of date and dropped, because two
consoles carry menus side by side (#1349). A menu offering what the slot was
last sent is withheld unless the cockpit asked for it
(`MenuEvent.Fingerprint`, taken before the pilot's words are varied, and
`MenuEvent.Wanted`) or it is the menu decided as the pilot finished hearing a
transmission (`MenuEvent.Heard`), which says whether those words are to be
read back. A cruising aircraft's every position report is a turn,
and on 5 December the same Shannon Control menu went to one cockpit every
second and a half, 1,466 times in 36 minutes. The cockpit asks again on every
retune, on reconnecting, and every two seconds while it has no buttons, so a
withheld menu never leaves it without one.

Each role ranks its own items. The ranking is the role's own deterministic
policy, with no model and no statistics, because the role already knows what
it is waiting for: an outstanding readback comes first, then the call the
procedure expects next, then a radio check. A role offers only what it would
accept in the state it is in.

| Role | Offers |
|---|---|
| Delivery | readback; IFR clearance (to the filed destination); VFR departure |
| Ground | readback; holding short (of the hold short, or the destination runway); request taxi (runway in use); pushback; taxi to the gate |
| Tower | readback (clearance, crossing, hold short); ready for departure; inbound for landing; clear of the runway; going around |
| Departure | readback; check-in (passing, and climbing to the level set in the cockpit); climb to the filed or selected level |
| Approach | readback; check-in (altitude); ILS, RNAV, field in sight; descent to the selected level; missed approach; unable the approach, until a minute after it is read back |
| Center | readback; check-in (level); climb or descent to the selected or filed level; a deviation around weather, then back on course or rejoining the arrival it left |
| Oceanic | readback; position report (level and the next filed fix ahead); the filed level |

Every role also offers a radio check. Ground gives an arrival that asks for
"the gate" without naming one a gate the aircraft fits, rather than asking
which (G76), so "Taxi to the gate" works by button. Where a call needs a runway and nothing
says which one is in use, Tower and Approach offer one button per published
end instead, because a call answered "say runway" cannot be answered by
button.

### A press enters where a typed turn enters

A press is the panel action `pilot_call` with the item's key and sentence.
`internal/panel` turns it into one `stt.completed` with `Source: menu` and
`Selection` set to the key, handled like a typed turn:

- it takes the same per-flight ordinal;
- the radio fact uses the COM and channel the pilot actually selected, with the gateway's telemetry stamp as a fallback;
- the text is the item's sentence.

Routing copies the key onto `contract.Transcript.Selection`. The frequency
gate, the release order, `TurnsCaptured`, the conversation record and the
overheard lines are unchanged. Other aircraft on the frequency read the
sentence, the same as any call.

Each role's judge starts by asking its own menu, as it stands now, whether it
still offers the key. If it does, the key is the act, with confidence 1 and
the slots the role put behind it, and no model is asked. If it does not (a
button the cockpit still drew after the position moved on), the transcript is
judged by its words, as a typed turn is. On a console with no model that is
"say again", and the next menu replaces the stale button.

### Choices: the pilot picks the value

Some calls carry a value the pilot chooses: the level, the runway, the
procedure. Those are one item with options (`MenuItem.Options`, at most
`contract.MaxOptions`, one level deep). Pressing the item opens its options,
and pressing one makes that call. Each option is a whole item, with its own
key and sentence, so nothing downstream knows the difference: `Menu.Offered`
finds an option by its key, and an item with options is never a call itself.
Each role ranks its own options, likeliest first, and offers only values it
would consider. Picking one is still a request, and the role can still answer
"unable".

| Item | Role | Options |
|---|---|---|
| Altitude | Center | the cockpit's selected level and the filed cruise, then each level either side right for the direction of flight, nearest first |
| Altitude | Departure | the selected and filed levels, then each thousand feet above the cleared altitude |
| Altitude | Oceanic | the filed level, then each thousand feet either side of the one flown |
| Weather deviation | Center | left of course, right of course, or either side |
| Other runway | Ground | the field's runway ends other than the one in use (which keeps its own button) |
| Inbound for landing | Tower | the field's runway ends, where nothing says which is in use |
| Approach | Approach | the published approaches, the runway in use's first |
| Departure | Delivery | the SIDs off the runway in use, and "No SID" |

Not built: an Arrival choice for Center, because no Center act takes a STAR
the pilot asks for; Center assigns the arrival itself.

### Questions by button

Beside the calls, each role offers questions about the facts on its own answer
sheet, the same sheet the answer desk reads for a spoken question. Each is keyed
`ask:` plus the fact's key (`contract.AskKey`), with the pilot's words for it
(each role's `answer.Askable` list, offered by `answer.Questions`):
"Delivery, AC21, confirm squawk". Only facts the sheet holds now are offered,
so "Squawk?" appears once there is a clearance. "Say again" is offered where the
conversation record (`contract.Exchanges`) shows the role said something, and
repeats it (`contract.LastSaid`).

A pressed question is answered before the role's judge runs, with the role's
own `report` for that one fact, as an advisory: no model, no "stand by", and
nothing else in the role's state changes, so a readback still owed is still
owed afterwards. A fact no longer on the sheet falls through to the ordinary
path for a call the role has no procedure for.

| Role | Questions |
|---|---|
| Delivery | squawk, cleared altitude, departure frequency, ATIS, altimeter, Ground's frequency |
| Ground | runway in use, taxi route, hold short, Tower's frequency |
| Tower | runway in use, wind, departure frequency, Ground's frequency |
| Departure | cleared altitude (the read-back climb, else the strip's), heading |
| Approach | landing runway, ceiling, Tower's frequency |
| Center | assigned level, destination weather, expected arrival, landing runway |
| Oceanic | assigned level, next fix |

A question with an argument the pilot chooses (another field's weather) and
the open tier stay spoken: the first needs a value no button carries, and the
second exists for questions nobody listed.

### Readback by button

The readback item reads back exactly the instruction the role's readback check
compares against: Delivery's `owedReadback`, Departure's `outstanding`, and
the same dispatch order in every other role. Its sentence preserves the clearance details and uses the pilot's wording
(`readback.Sentence`). Controller advisories such as the ATIS prompt and
surface wind are omitted. The runtime selects among vetted pilot phrasebook
variants for readbacks and requests using the menu event ID, so retrying an
event gives the same menu. Pilot calls use the spoken station name.
A role writes a runway as it is published ("runway 15L"); the runtime says its
side as a word in the pilot's language ("runway 15 left", `runwaysSaid`),
because the cockpit speaks the sentence as it is written. The label keeps the
identifier.

Its key is the instruction's own fingerprint (`readback.Key`). The readback
check (`readback.Check`) answers a press of the key of the instruction it was
given `correct` without asking a model, and a press of the key of any other
instruction `unverified`. That second case is a readback of a clearance since
amended or corrected, and it is never taken as a readback of the new one.
This lives in the shared check because it is a fact about two texts and holds
no role vocabulary. Everything after the verdict stays in the role's own
`readback.go`, unchanged.

**Auto readback** is a plugin setting, off by default. Where it is on, the
plugin presses the readback item itself, and only after the transmission's
`speak_ack` came back `ok`, so the readback means at least that the audio
played. The console cannot tell it from a press.

### Next frequency

Each role records the frequency its handoff named: Delivery's `GroundHz`,
Ground's Tower channel, and `HandedToHz`/`HandedFrequencyHz` in the others.
The menu carries it as `NextFrequencyHz`. The cockpit shows it as a button,
and pressing it tunes the radio. The pilot's press tunes the pilot's radio.
No console frame writes a dataref, which stays true.

### On the wire

Two panel actions go up, and one event comes down:

- `pilot_menu` asks for the menu of whoever is on the channel the HUD read
  on tuning. The HUD includes `transmit_com` and `frequency_hz` in its
  requests, and older clients use the gateway's telemetry stamp. The panel publishes a `routing.MenuRequest`.
  Routing puts it in front of `Directory.Calling`'s answer for that channel,
  the same answer a transcript on it gets, and of every other role combined
  onto the same channel at that field (`Directory.Sharing`), as an
  `InputMenuWanted` each.
- `pilot_call` (`{"key", "sentence", "role", "transmit_com", "frequency_hz"}`):
  a press, naming the role
  whose menu drew the button. On a channel two roles share, routing sends the
  press to that role (`Directory.Pressed`) rather than to whichever of the two
  the call would otherwise reach, because the key is that role's alone. A role
  not working the same channel at the same field changes nothing, so a press
  can never reach a position the pilot is not tuned to.

  The exception is a call both roles offered under one label. The cockpit
  draws one button for the pair, so which menu it came from says nothing
  about whom the pilot was calling. Such a press goes where the same words
  spoken would (`Directory.Calling`): the seat waiting for a readback, then
  the seat the aircraft was handed to. It carries that seat's own key
  (`routing.SameCall`, #1256). This is how a frequency works:
  - a pilot calls the controller they were told to contact (AIM 4-2-3);
  - control of the aircraft is with whoever it was transferred to (FAA JO
    7110.65 2-1-17, 5-4-5; ICAO Doc 4444 10.1, 10.4);
  - on a combined position, one person answers whichever name was said.

  Out of Seville, Tower handed MML101 to Departure on the 128.5 Approach
  shares, and the one "Check in" button reached Approach because its menu
  arrived last. Routing reads which labels each seat offered from the menu
  the runtime last published for it (`redis.OfferedMenuStore`, kept per
  flight and position for half an hour, fenced on the role's state version).
  Without that record, the press reaches the button's seat as before.
- `gui_event` `pilot_menu`, pushed after every menu:

  ```json
  {"frequencyHz":121900000,"role":"ground","station":"CYOW_GND",
   "stationName":"Ottawa Ground","revision":4,"nextFrequencyHz":118800000,
   "items":[{"key":"readback:9f…","label":"Read back",
             "sentence":"taxi to runway one four via Charlie, TEST123",
             "readback":true}]}
  ```

The menu is a list, and only `gui_` frames may nest under the plugin's parser,
so it travels as a `gui_event`. The client keeps the latest menu for each
frequency and role, and shows the radio's channel's menus merged: every
role's readback first, then the most recently updated role's calls. A client that does
not draw the menu ignores the event, as it ignores any event it has no
listener for, so no capability negotiation is needed for the console to send
it. The client asks with `pilot_menu` when it connects and whenever its
active frequency changes.

### "My voice"

A call made by button is spoken in the cockpit, so the pilot hears themselves
call, as they would on a real radio. The voice is a plugin setting, "my
voice", kept with the SimBrief ID because it belongs to the person in the
cockpit. The plugin speaks it with Kokoro, which it already runs. Where the
chosen voice is the one the station on that channel speaks in, the plugin
uses the next one, so a pilot never sounds like their controller. Other
pilots read the call, as they read every call, because relaying voice is
still a negotiated protocol change this design does not make.

## What remains

- A console with no model answers a spoken call "say again". A panel notice
  saying the console takes calls by button would be kinder, and needs a
  notice event the plugin draws.
- Which questions earn a button is a first list. `make catalog-candidates`
  reads what pilots asked that the catalogue did not cover, which is where
  the next ones come from.
