# Languages

A pilot chooses, in the cockpit, the language the controllers answer them in.
Spanish, French and Italian are written; German waits for a voice, because Kokoro v1.0
has no German speaker. Only what the console says changes: the pilot still
speaks and types in English, the cockpit still transcribes with the English
whisper model, and the panel says so beside the choice.

## Where the choice travels

- The plugin sends it on the hello as an additive `language` (ISO 639-1). A
  client that predates it sends none, which is English. Changing it reconnects,
  so the next hello carries the new one.
- The gateway copies it onto `Connected`, the flight projection keeps it on
  the flight record (`flight.Record.Language`), and every input built from that
  record carries it on `contract.FlightView.Language`.
- `contract.LanguageOf` reads the client's code; anything this console has no
  words for is English, so a pilot who asks for German is answered in English
  rather than not at all.

The choice is the pilot's and applies everywhere, JFK included. It is a fact
about the person in the seat, not about the station, so it is on the flight and
never on the station.

## What a role says

A role keeps its sentences in `messages/<language>.txt` beside its code
(`contract.Messages`): a key, the words, and placeholders for the values the
role decided. English is canonical and holds every key; a translation may hold
only English's keys, each with exactly English's placeholders, which is checked
when the files are read. A role speaks a language only when every sentence
is written in it (`Messages.Speaks`), and each role's test requires that of the
languages it ships.

Phraseology builds `contract.Words`, a function from language to text, so one
decision is said twice:

- `Transmission.Text` is English, always. It is what the readback check, the
  runtime's callsign check, the phrasebook and every exchange handed to a model
  read, because the pilot answers in English and every prompt is English.
- `Transmission.Spoken` and `Transmission.Language` are the same words in the
  pilot's language. They are what the cockpit says (`atc_reply` carries `text`
  as `Said()` and an additive `language`) and what the chat window shows.
  `conversation.Entry.English` keeps the English beside it for the exchanges.

What every seat says identically in a language lives in `contract`: digits
(`Language.Digits`), a frequency with "decimal"/"décimal"
(`Language.Frequency`), and a callsign, whose telephony and ICAO alphabet are
the same everywhere and whose flight number is said a digit at a time outside
English (`Language.Callsign`, applied by `OnTheRadio` to both renderings).

A clearance is kept with every language's rendering (`Clearance.Said`), so a
repeat is the clearance as it went out in whichever language the pilot hears.
The answer desk keeps the pilot's rendering with a prepared reply
(`answer.Reply.Speaking`).

### Italian

The Italian is ENAC's own: circular ATM-08B, "Fraseologia aeronautica" (3
February 2022), whose appendix sets every ICAO phrase beside its Italian. The
circular was repealed in December 2022 when its contents moved into the "Regole
dell'aria Italia" regulation, updated to EASA's ED Decision 2021/014/R; it is
the text these sentences were written from. What it settles that a translation
would have got wrong:

- The crew is spoken to in the plural: "autorizzati al decollo", "riattaccate".
- The frequency separator is "decimali".
- "Hold short of runway" is "attendete in prossimità della pista", and "unable"
  is "impossibilitati".
- "Pushback", "stand by", "squawk" and "touch and go" stay English.
- An altitude is said as a whole number, "dodicimila piedi", where English says
  the thousands a digit at a time. `Language.Thousands` is that difference, so
  Italian's `thousands` sentence is its placeholder and nothing else.

Delivery and Ground are called "Delivery" and "Ground". Sentences ICAO has no
phrase for, which are most of the `fact_` and `instead_` ones, are this
console's own and have not been read by an Italian controller.

## Voices

A transmission in another language is said by a speaker of it: the station's
own voice where it already is one, and otherwise one of that language's voices
chosen by the station, so a position keeps one voice (`transmission.voiceIn`).
The plugin reads it with that language's espeak pronunciation.

Kokoro has two Italian speakers, a woman and a man, so the plugin blends eight
more from them: ten voices, 36, 37, 64-66 and 73-77. The last five need
`voice_catalogue_3`; a cockpit without it hears one of the first five.

## What is done and what is not

- All seven roles speak English, Spanish, French and Italian. Each role's messages
  test requires every sentence in every language, and each role's existing
  tests prove its English unchanged by the move.
- Instructions a role keeps in its state and says again (a clearance, a taxi
  route, a level, a handoff) are kept as a `contract.Phrase`: the English
  `Text` with the same JSON as before, and `Said`, the same words in every
  other language. A pending handoff offer keeps its instruction the same way.
- "Say again" pressed from the menu repeats the last transmission in the
  language the pilot heard it in: an exchange carries `Spoken` beside the
  English `Controller`.
- Center's arrival transition ("landing west", "expect runway zero six left")
  travels to the next centre in English, as it did, and is said again in the
  pilot's language by reading those three forms back (`center.landingSaid`).
- What still comes out in English: the open lookup tier's sentence, which is
  the model's own English checked by `answer.Grounded`; Ground's callsign as
  the pilot said it; published names (positions, airports, fixes, stands);
  and approach kinds, which are acronyms (ILS, RNAV) in every language here.
- German needs a voice first (a Piper model through sherpa-onnx is the likely
  one) and then a messages file per role.
