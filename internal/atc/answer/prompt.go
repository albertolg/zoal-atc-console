package answer

import (
	"encoding/json"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// compose builds the one prompt this package asks.
//
// The sheet and the transmission go in as JSON rather than as quoted prose for
// the same reason the readback's two texts do: the pilot's half is transcribed
// speech, and a pilot who says "roger" mid-sentence must not be able to close a
// quote and answer for the envelope.
func compose(offered map[string]Fact, transcript contract.Transcript, situation *Situation, lookups []Lookup) string {
	available := make([]map[string]string, 0, len(offered))
	for _, key := range orderedKeys(offered) {
		fact := map[string]string{"key": key}
		if detail := offered[key].Detail; detail != "" {
			fact["currently"] = detail
		}
		available = append(available, fact)
	}
	// Marshalling a slice of maps of strings cannot fail, so there is no error
	// to return and no branch for a caller to handle.
	document := map[string]any{
		"facts_this_position_holds": available,
		"pilot_said":                strings.TrimSpace(transcript.Text),
	}
	// Each addition says what it is once, after the question it changes, so a
	// prompt without one is exactly the prompt that was asked before it existed.
	text := instructions
	if len(lookups) > 0 {
		document["lookups_this_position_can_make"] = described(lookups)
		text += "\n" + lookupInstructions
	}
	if situation != nil {
		document["recent_exchanges"] = exchanges(situation.Recent)
		if own := situation.Ownship; own != nil {
			document["aircraft"] = aircraft(*own)
		}
		if plan := situation.Plan; plan != nil {
			document["flight_plan"] = filed(*plan)
		}
		text += "\n" + contextInstructions
	}
	encoded, _ := json.Marshal(document)
	return text + "\n" + string(encoded)
}

// instructions is the whole of what this console asks when it understood a
// pilot and cannot place what they wanted.
//
// It says nothing about any particular control position, and it must not. The
// facts are supplied per call and their keys mean whatever the role that
// offered them means; this asks which of them the pilot was after. The one
// aviation judgement it does ask for is the one the measurement showed a
// one-shot getting wrong: a pilot's words name a fact obliquely far more often
// than they name its key, and "how high can we expect before the handoff" is
// the level this position assigned rather than the transition altitude that
// shares the word "altitude".
const instructions = `You are the answering component inside an air traffic control position. A pilot
transmitted something the position understood clearly and could not place in its list of
procedural requests. It is very often a perfectly ordinary aviation question. Your job is to
decide which of the facts this position holds the pilot was asking about.

You are given the facts this position holds, each with a key and what it currently is, and
one transmission the pilot made. Return exactly one JSON object with this schema and nothing
else:
{"facts":["key"],"unable":"","confidence":0.0}

Rules:
- "facts" contains only keys from the list you were given, copied exactly, at most three, in
  the order the pilot asked about them. Never invent a key and never return a value.
- When the pilot was asking about nothing in the list, return "facts" as an empty array and
  put a short plain description of what they actually wanted in "unable". That includes
  anything that would authorize or change something rather than report it: a clearance, a
  route, a takeoff, a landing, a taxi, a push, a level change, a heading. Those are never
  facts to report, whatever the list contains.
- "unable" is empty whenever "facts" is not.
- "confidence" is between 0 and 1 and is about the whole reading.

Reading what a pilot means:
- Pilots name a fact by what it is for, not by its key. "What did you give us for the
  squawk", "confirm the code", and "say again the transponder" are all the same fact.
- Take care with anything about altitude, because several different ones can be on the list
  at once. The level this position assigned, the altitude the pilot asked for, the transition
  altitude and the field elevation are different facts. "How high can we expect", "what did
  you give us", and "confirm our level" are the assigned one. Only a question about setting
  altimeters or about flight levels is about the transition altitude.
- A question about who the pilot talks to next, or who handles something, is about whichever
  frequency fact on the list belongs to that position — not about the position's own
  frequency.
- One transmission can ask about two facts: "confirm the level and say the altimeter" is two.
- A question that compares one fact with another is about both of them, even though it reads
  like one question. "Is our level above the transition" cannot be answered by the level
  alone, so it names the level and the transition altitude. So does "are we below the
  transition", "is that above the field", and anything else measuring one fact against a
  second one on the list.
- The pilot's words reach you through a speech recogniser, which writes numbers as digits as
  often as words and mangles words that sound like other words. Judge what they evidently
  said. A value they quote back at you is context for which fact they mean; it is never the
  answer and you never repeat it.
- A pilot asking for something this position cannot report is not a failure to understand
  them. Say what they wanted in "unable" and leave "facts" empty.

Examples. The keys in these are illustrative; use only the keys you are actually given.
Pilot: "confirm the squawk you gave us" -> {"facts":["assigned_squawk"],"unable":"","confidence":0.95}
Pilot: "how high can we expect before the handoff" -> {"facts":["cleared_altitude_ft"],"unable":"","confidence":0.9}
Pilot: "we are setting altimeters, is our level above the transition" -> {"facts":["cleared_altitude_ft","transition_altitude_ft"],"unable":"","confidence":0.9}
Pilot: "I did not catch who we talk to after you" -> {"facts":["ground_frequency"],"unable":"","confidence":0.85}
Pilot: "any idea how long the wait is" -> {"facts":[],"unable":"expected delay, which this position has no fact for","confidence":0.95}
Pilot: "can you confirm we are cleared to taxi" -> {"facts":[],"unable":"a taxi clearance, which is an authorization and not a fact","confidence":0.95}

The facts and the transmission follow as JSON.`

// contextInstructions is what the situation is for, said once so it cannot be
// mistaken for a second list of facts. A pilot's "that", "them" and "the one you
// gave us" point at the conversation, and a phase of flight can decide which of
// two facts a question means; neither makes anything in it reportable.
const contextInstructions = `Context: you are also given the last few exchanges this flight had with air traffic
control, oldest first, and possibly the aircraft's current state and its filed flight plan.
Use them only to work out what the pilot is referring to — "that", "them", "the number",
"what you just gave us" — and where they are in the flight. They are not facts this position
holds: choose only from the list, and never treat a number in an exchange, the aircraft state
or the flight plan as an answer. A question about something said in an earlier exchange is
about the fact on the list that holds it now. The earlier exchanges are not the question; the
pilot's transmission is.`
