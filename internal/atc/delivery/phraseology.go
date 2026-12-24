package delivery

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Delivery actually says.
//
// Every value spoken on the radio is built here, from facts the deterministic
// policy already validated. Nothing in this file decides anything, and nothing
// outside this package writes Delivery's phraseology.
//
// The sentences are in messages/, one file per language, and
// what is built here is contract.Words: the same decision said in English,
// which is what the console checks, and in the pilot's language, which is
// what they hear.

// spokenLetter is an information code said as the word it is: information B is
// "information Bravo", which is the only way anybody says it, in any language.
func spokenLetter(letter string) string {
	for _, char := range strings.ToUpper(strings.TrimSpace(letter)) {
		if word := contract.LetterWord(char); word != "" {
			return word
		}
	}
	return ""
}

// spokenIdentifier is an airport identifier spelled out: CYYZ is "Charlie
// Yankee Yankee Zulu". The alphabet is the same in every language; a digit is
// said in the language asked for.
func spokenIdentifier(icao string) contract.Words {
	return func(language contract.Language) string {
		var words []string
		for _, char := range strings.ToUpper(strings.TrimSpace(icao)) {
			switch {
			case contract.LetterWord(char) != "":
				words = append(words, contract.LetterWord(char))
			case language.DigitWord(char) != "":
				words = append(words, language.DigitWord(char))
			}
		}
		return strings.Join(words, " ")
	}
}

// spokenAltitude is the assigned altitude as a controller says it. Above the
// field's own transition altitude it is a flight level, and below it is feet;
// which one is a published fact about the field rather than a choice made here.
func spokenAltitude(feet int, flightLevel bool) contract.Words {
	if flightLevel {
		return line("flight_level", "digits", digits(fmt.Sprintf("%03d", feet/100)))
	}
	// Thousands are said digit by digit either way, so twelve thousand is "one
	// two thousand" and five thousand is "five thousand".
	return contract.SaidThousands(feet,
		func(count contract.Words) contract.Words { return line("thousands", "digits", count) },
		func(count int) contract.Words { return line("hundreds_" + strconv.Itoa(count)) })
}

// spokenPressure reads back the altimeter setting in the convention the station
// published it in. A field reporting Q1013 gives a QNH; converting it to inches
// and saying that instead is a pilot setting a pressure nobody reported.
func spokenPressure(observation contract.Observation) contract.Words {
	switch observation.AltimeterUnit {
	case contract.PressureInHg:
		if observation.AltimeterInHg <= 0 {
			return nil
		}
		return line("altimeter", "digits", digits(fmt.Sprintf("%04d", int(math.Round(observation.AltimeterInHg*100)))))
	case contract.PressureHPa:
		if observation.AltimeterHPa <= 0 {
			return nil
		}
		return line("qnh", "digits", digits(strconv.Itoa(int(math.Round(observation.AltimeterHPa)))))
	default:
		// A report that carried no pressure at all. Saying nothing is the whole
		// of the correct behavior here.
		return nil
	}
}

// address prefixes a transmission with who it is for. A transmission with no
// callsign is still spoken: it is going to exactly one aircraft over a fenced
// connection, and dropping the words would be worse than dropping the name.
func address(callsign string, words contract.Words) contract.Words {
	callsign = strings.TrimSpace(callsign)
	return func(language contract.Language) string {
		said := words.In(language)
		if callsign == "" {
			return contract.Capitalised(said)
		}
		return callsign + ", " + said
	}
}

// readdress puts the aircraft's callsign in front of words said before it was
// known.
//
// A clearance issued in the first seconds of a session can go out before the
// simulator has reported a callsign, and is stored as it was said: "Cleared to
// Montreal...". Repeated later, when the callsign is known, it has to carry it —
// the runtime refuses a transmission that names nobody, and replaying a CYYZ
// flight did exactly that, every time the worker restarted on the same turn.
func readdress(callsign string, words contract.Words) contract.Words {
	callsign = strings.TrimSpace(callsign)
	return func(language contract.Language) string {
		said := words.In(language)
		if callsign == "" || said == "" ||
			strings.Contains(strings.ToUpper(said), strings.ToUpper(callsign)) {
			return said
		}
		return callsign + ", " + contract.Uncapitalised(said)
	}
}

// unaddressed is words with the callsign they were said to taken off the
// front, so they can be said again to the same aircraft.
func unaddressed(callsign string, words contract.Words) contract.Words {
	return func(language contract.Language) string {
		return strings.TrimSpace(strings.TrimPrefix(words.In(language), callsign+", "))
	}
}

// radioCheckWords answers a radio check with what this console can defend.
//
// The readability scale runs one to five and every value on it is a claim about
// signal and noise that nothing here measures. Five was being said on every
// radio check, from nothing but the model having classified the words as one.
// What the transcriber reports is whether there were words it could read, so
// that is what is said.
func radioCheckWords(callsign string, readable bool) contract.Words {
	if !readable {
		return address(callsign, line("unreadable"))
	}
	return address(callsign, line("readable"))
}

// verifyCallsignWords asks a pilot to settle who they are.
//
// It names what the console holds rather than repeating what the voice claimed.
// Reading the claimed callsign back would be this controller adopting it, and a
// name a controller repeats is a name a pilot hears confirmed.
func verifyCallsignWords(callsign, claimed string) contract.Words {
	if strings.TrimSpace(callsign) == "" {
		return address(claimed, line("say_again_callsign"))
	}
	return address(callsign, line("verify_callsign"))
}

// notReadableWords refuses a transmission the transcriber could barely read. It
// says which of the two doubts this is, because "say again" alone leaves a pilot
// repeating words that were understood rather than speaking up.
func notReadableWords(callsign string) contract.Words {
	return address(callsign, line("unreadable_say_again"))
}

func sayAgainWords(callsign string) contract.Words {
	return address(callsign, line("say_again"))
}

// sayWhichRulesWords is what a controller asks when one transmission wanted two
// departures. Which rules a flight leaves under is the pilot's to say.
func sayWhichRulesWords(callsign string) contract.Words {
	return address(callsign, line("say_which_rules"))
}

// emergencyWords acknowledges somebody in trouble and asks the one thing this
// controller needs before it can help: what they intend to do.
//
// 7110.65BB 10-2-1 a lists the minimum — identification and type, the nature of
// the emergency, and the pilot's desires. The first is already on the strip and
// the second has just been said, so the third is the whole of the question.
// Reading the declaration back to them is deliberate: it is how a pilot knows
// the right kind of thing was heard, and it costs one word. "Mayday" and "pan
// pan" are the same words in every language.
func emergencyWords(callsign string, distress bool) contract.Words {
	declaration := "pan pan"
	if distress {
		declaration = "mayday"
	}
	return address(callsign, line("emergency", "declaration", declaration))
}

// The answers to a question about a clearance already issued. Every one of
// these reads back something this controller said; none of them decides
// anything, which is why they are advisories and need no readback.

// cancellationReceivedWords is 7110.65BB 4-2-10 b, which is the whole of what a
// controller says to a pilot cancelling. Cancelling is theirs to do (2-1-4's
// note), so nothing here approves it and nothing argues with it.
func cancellationReceivedWords(callsign string) contract.Words {
	return address(callsign, line("ifr_cancellation_received"))
}

// nothingToCancelWords answers a pilot cancelling something they do not hold.
// Not "say again": the words arrived perfectly well.
func nothingToCancelWords(callsign string) contract.Words {
	return address(callsign, line("nothing_to_cancel"))
}

// sayWhatIsUnableWords asks which part of a clearance a pilot cannot take, when
// they said they could not take it without saying which.
func sayWhatIsUnableWords(callsign string) contract.Words {
	return address(callsign, line("say_what_unable"))
}

func departureFrequencyWords(callsign string, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	return address(callsign, then(line("departure_frequency", "frequency", frequency(channel, standard)), "."))
}

// noDepartureFrequencyWords is the honest answer to the question the pilot in
// the live transcript actually asked. This field publishes more than one
// departure position and nothing in the data says which is theirs, so the
// clearance carried no frequency and neither does this.
func noDepartureFrequencyWords(callsign string) contract.Words {
	return address(callsign, line("no_departure_frequency"))
}

func assignedAltitudeWords(callsign string, feet int, flightLevel bool, standard contract.Standard) contract.Words {
	return address(callsign, then(climbWords(feet, flightLevel, standard), "."))
}

// squawkWords is the code element: "squawk one two three four".
func squawkWords(code string) contract.Words {
	return line("squawk", "code", digits(code))
}

func assignedSquawkWords(callsign, code string) contract.Words {
	return address(callsign, then(squawkWords(code), "."))
}

// clearedLimitWords is the clearance limit element: "cleared to Toronto airport".
func clearedLimitWords(clearance Clearance) contract.Words {
	return line("cleared_to", "destination", destinationWords(clearance))
}

func clearedToWords(callsign string, clearance Clearance) contract.Words {
	return address(callsign, then(clearedLimitWords(clearance), "."))
}

// clearanceAgainWords reads the whole clearance back, in the words it went out
// in. A clearance repeated is the same clearance rather than a second one built
// from state that has moved, which is why the text was kept.
func clearanceAgainWords(callsign string, clearance Clearance) contract.Words {
	return address(callsign, unaddressed(callsign, clearance.words()))
}

// nothingIssuedWords answers a question about a clearance that does not exist.
// It is not "say again": the words arrived perfectly well.
func nothingIssuedWords(callsign string) contract.Words {
	return address(callsign, line("nothing_issued"))
}

// redirectWords names who can grant what this position cannot. It approves
// nothing: pushback, taxi and the runway are not Delivery's under any
// circumstances, and naming Ground is not a clearance to move.
func redirectWords(callsign, ground string, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	words := line("unable_contact", "position", ground)
	if channel != 0 && channel == own {
		words = line("unable_taxi_here")
		channel = 0
	}
	if channel != 0 {
		words = joined(" ", words, frequency(channel, standard))
	}
	return address(callsign, then(words, "."))
}

// airborneWords sends an airborne request to the position that can answer it.
//
// An IFR pickup and VFR flight following are both the radar controller's. What
// Delivery has to give is a departure off this field, and this aircraft has
// already left it. A field working several departure sectors gets the refusal
// with no number, for the same reason every other handoff here does.
func airborneWords(callsign string, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("unable_contact_departure", "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("unable_departures_only"))
}

// notAtThisFieldWords is an aircraft on the ground somewhere that is not here.
//
// It names no other position, because the console cannot say which airport the
// aircraft is at — only that it is not at this one. What it can do is say what
// it sees and let the pilot answer, which is what a controller does with a call
// that does not fit the picture.
func notAtThisFieldWords(callsign string, field contract.Airport) contract.Words {
	var where = contract.Literal(strings.TrimSpace(field.Name))
	if strings.TrimSpace(field.Name) == "" {
		where = spokenIdentifier(field.ICAO)
	}
	return address(callsign, line("not_at_field", "place", where))
}

// specialVFRWords refuses special VFR and names the position that owns the
// control zone. A field with no published Tower gets the refusal without a
// channel rather than a channel that does not exist.
func specialVFRWords(callsign string, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("special_vfr_contact_tower", "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("special_vfr_not_ours"))
}

func onlyDeliveryWords(callsign string) contract.Words {
	return address(callsign, line("delivery_only"))
}

func goAheadWords(callsign string) contract.Words {
	return address(callsign, line("go_ahead"))
}

func standByWords(callsign string) contract.Words {
	return address(callsign, line("stand_by"))
}

// sayDestinationWords asks for the identifier rather than the name. Delivery
// resolves a destination against the dataset, and three fields are called
// Toronto; the identifier is the one thing that names exactly one of them.
func sayDestinationWords(callsign string) contract.Words {
	return address(callsign, line("say_destination"))
}

func unknownDestinationWords(callsign, spoken string) contract.Words {
	return address(callsign, line("unknown_destination", "identifier", spokenIdentifier(spoken)))
}

func sayAltitudeWords(callsign string) contract.Words {
	return address(callsign, line("say_altitude"))
}

// spokenProcedure says a procedure's name the way a controller does. The
// identifier ends in the revision number and that is said as a word — "Ancol
// five", not "Ancol 5" — so the digits are split off and spelled, in the
// language asked for.
func spokenProcedure(ident string) contract.Words {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	cut := len(ident)
	for cut > 0 && ident[cut-1] >= '0' && ident[cut-1] <= '9' {
		cut--
	}
	name, revision := ident[:cut], ident[cut:]
	if name == "" || revision == "" {
		return contract.Literal(ident)
	}
	return joined(" ", contract.Literal(name), digits(revision))
}

// sayDepartureWords asks which departure a pilot wants, which is what they
// were about to tell us: the name of one, or that they want none (4-3-2 c).
func sayDepartureWords(callsign string) contract.Words {
	return address(callsign, line("say_departure"))
}

// unableDepartureWords is "unable (requested operation)" and the reason
// (2-1-18), without the callsign or the full stop. Only a published identifier
// is ever named: a procedure this field does not publish is said as "that
// departure", because the only spelling of it is the model's.
func unableDepartureWords(refusal, ident, runway string) contract.Words {
	named := line("that_departure")
	if ident != "" {
		named = line("named_departure", "name", spokenProcedure(ident))
	}
	switch refusal {
	case refusedNotPublished:
		return line("unable_departure_not_published")
	case refusedNotOffRunway:
		if runway != "" {
			return line("unable_departure_runway", "departure", named, "runway", spokenRunway(runway))
		}
		return line("unable_departure_runway_in_use", "departure", named)
	case refusedNoSuchTransit:
		return line("unable_departure_transition", "departure", named)
	case refusedDoesNotJoin:
		return line("unable_departure_not_joining", "departure", named)
	case refusedNotIFRClearance:
		return line("unable_departure_not_ifr")
	default:
		return line("unable_departure_now", "departure", named)
	}
}

// spokenRunway is "10L" said as "one zero left".
func spokenRunway(ident string) contract.Words {
	return contract.SaidRunway(ident, line("runway_left"), line("runway_right"), line("runway_center"))
}

// destinationWords is the clearance limit as it is said: the field's published
// name when it has one, and its identifier spelled out when it does not.
//
// The word "airport" follows either, because 4-2-1 b.1 and 4-3-2 b.1(a) both
// require it when the limit is an airport. It is not decoration: it is what
// separates an airport limit from a NAVAID or a waypoint of the same name, and
// a pilot flies towards whichever they heard.
func destinationWords(clearance Clearance) contract.Words {
	if name := strings.TrimSpace(clearance.Destination); name != "" {
		return line("airport", "name", name)
	}
	return line("airport", "name", spokenIdentifier(clearance.DestinationICAO))
}

// departureWords is how this departure is said: an IFR clearance, or the code
// and channel a VFR departure gets.
func departureWords(callsign string, clearance Clearance, flightLevel bool, pressure contract.Words) contract.Words {
	if clearance.Rules == RulesIFR {
		return clearanceWords(callsign, clearance, flightLevel, pressure)
	}
	return vfrWords(callsign, clearance, pressure)
}

// expectMinutes is how long after departure a pilot is told to expect the level
// they asked for.
//
// Ten is the conventional value and it is a convention rather than a published
// fact: nothing in the dataset says what a facility uses, and this console has
// no traffic picture to derive one from. It is said because the element matters
// beyond politeness — under lost communications it is when the pilot may climb
// — and saying a conventional number is better than leaving a pilot who has
// just been cleared via a SID with no idea whether their filed level was
// accepted at all.
const expectMinutes = "10"

// spokenTime is a clock time as it is said on the radio: four digits of
// coordinated universal time, each one spoken. "one three four five", never
// "quarter to two".
func spokenTime(at time.Time) contract.Words {
	return digits(at.UTC().Format("1504"))
}

// voidWords is the departure restriction a clearance carries at a field with
// nobody to release it.
//
// Both halves are said, because they do different jobs. The first is when the
// clearance stops being one. The second is how a facility that has held
// airspace for an aircraft finds out it is not coming, which is the half a
// pilot sitting at an uncontrolled field with a dead radio never gets to.
func voidWords(voidAt time.Time) contract.Words {
	return line("void", "time", spokenTime(voidAt), "advise", spokenTime(voidAt.Add(intentionsWindow)))
}

// voidExpiredWords is the time having arrived with the aircraft still on the
// ground. It withdraws nothing the pilot wrote down and asks the question the
// clearance said it would ask.
func voidExpiredWords(callsign string, by time.Time) contract.Words {
	return address(callsign, line("void_expired", "time", spokenTime(by)))
}

// clearanceWords is the IFR clearance itself.
//
// The route element is "as filed", which is real phraseology and now means what
// it says: when a plan was read, this clearance defers to a route the console
// has actually seen. When none was filed it defers to one nobody has read,
// which is the same words covering a different situation — and is why the
// clearance records which of the two it was rather than letting the transcript
// imply the stronger one. Every other element is a value this controller
// resolved before it got here.
func clearanceWords(callsign string, clearance Clearance, flightLevel bool, pressure contract.Words) contract.Words {
	var parts []contract.Words
	if clearance.Amended {
		// Said first, because a pilot who has already written a clearance down
		// needs to know before the words start that this one replaces it.
		parts = append(parts, line("amended_clearance"))
	}
	limit := clearedLimitWords(clearance)
	if clearance.Departure != "" {
		// Third item, before the route and the altitude (4-2-1 c). The
		// descriptive text a procedure carries in parentheses is not spoken,
		// which is why only the identifier is here.
		parts = append(parts, limit, line("named_departure", "name", spokenProcedure(clearance.Departure)))
		if clearance.DepartureTransition != "" {
			parts = append(parts, line("named_transition", "name", spokenProcedure(clearance.DepartureTransition)))
		}
	} else {
		parts = append(parts, limit)
	}
	if clearance.Route != "" {
		// Real phraseology for deferring to a route both parties already have,
		// and said only when this console has actually read one. 4-3-3 allows
		// the abbreviated form when the filed route is unchanged and the
		// facilities concerned have it; with nothing filed, neither holds, and
		// the words would be deferring to a route nobody has seen.
		//
		// Under the FAA order a SID is never part of "as filed": 4-3-3 says
		// "(SID name and number) departure, (transition) transition; then, as
		// filed", and its Note 1 that SIDs are excluded from "cleared as filed".
		// Out of San Francisco the filed SFO5 was replaced by SAHEY4 and the
		// clearance said "SAHEY four departure as filed", which tells the pilot
		// the procedure they filed is the one they have (D66).
		if clearance.Departure != "" && clearance.Standard == contract.StandardFAA {
			parts = append(parts, line("then_as_filed"))
		} else {
			last := len(parts) - 1
			parts[last] = joined(" ", parts[last], line("as_filed"))
		}
	}
	minutes := digits(expectMinutes)
	switch {
	case clearance.PublishedClimb:
		// Canadian SID assignment incorporates the published altitude. Silence
		// here is meaningful: naming a level would amend it and make that level a
		// required readback item. The pilot flies the runway-specific initial
		// climb and top altitude printed on the assigned SID.
	case clearance.ClimbVia:
		// 4-3-2 e.4. The altitudes are on the chart and the pilot flies them;
		// this controller assigns none, which is the whole point of the
		// sentence. What the level they asked for becomes is something to
		// expect rather than something they have.
		parts = append(parts, line("climb_via_sid"))
		if clearance.AltitudeFt > 0 {
			parts = append(parts, line("expect_after_departure",
				"level", levelWords(clearance.AltitudeFt, flightLevel, clearance.Standard), "minutes", minutes))
		}
	case clearance.ClimbViaTo:
		// ICAO: the SID's restrictions to the level this position assigns,
		// and the rest of the climb to expect (Doc 4444 12.3.3, 12.3.1.2).
		parts = append(parts, line("climb_via_sid_to",
			"level", levelWords(clearance.InitialFt, clearance.InitialFlightLevel, clearance.Standard)))
		if clearance.AltitudeFt > clearance.InitialFt {
			parts = append(parts, line("expect_then_after_departure",
				"level", levelWords(clearance.AltitudeFt, flightLevel, clearance.Standard), "minutes", minutes))
		}
	case clearance.InitialFt > 0:
		// 4-3-2 e.3: a level as near as possible to the one requested, and when
		// to expect the rest. The initial is said the field's way — feet below
		// the transition altitude — while the level being expected keeps the
		// clearance's own reading, because that is the number the pilot filed
		// and wrote down.
		parts = append(parts, climbWords(clearance.InitialFt, clearance.InitialFlightLevel, clearance.Standard))
		if clearance.AltitudeFt > clearance.InitialFt {
			// The comma is load-bearing. "Flight level three four zero one zero
			// minutes after departure" ran together in the transcriber and came
			// back as "flight level 34010", which the readback check then read
			// as a level the pilot had invented.
			parts = append(parts, line("expect_then_after_departure",
				"level", levelWords(clearance.AltitudeFt, flightLevel, clearance.Standard), "minutes", minutes))
		}
	case clearance.AltitudeFt > 0:
		parts = append(parts, climbWords(clearance.AltitudeFt, flightLevel, clearance.Standard))
	}
	if clearance.DepartureFrequencyHz != 0 {
		parts = append(parts, line("departure_frequency", "frequency",
			frequency(clearance.DepartureFrequencyHz, clearance.Standard)))
	}
	parts = append(parts, squawkWords(clearance.Squawk))
	if pressure != nil {
		parts = append(parts, pressure)
	}
	if clearance.AdviseInformation && clearance.Information != "" {
		// 2-9-2: the pilot is told which information is current and asked to
		// have it. Said after the clearance elements, because it is the one
		// thing in the transmission they do not have to write down.
		parts = append(parts, line("advise_information", "letter", spokenLetter(clearance.Information)))
	}
	words := joined(", ", parts...)
	if !clearance.VoidAt.IsZero() {
		// Last, and after the altimeter, because it is the thing the pilot acts
		// on soonest and the thing they most need to still be holding a pen for.
		words = joined(". ", words, voidWords(clearance.VoidAt))
	}
	return address(callsign, then(words, "."))
}

// vfrWords is what a VFR departure gets: a code, a channel and the pressure.
//
// It approves nothing. Leaving the ground is a runway, and the runway is not
// Delivery's to give away, so nothing in this sentence says a pilot may go.
func vfrWords(callsign string, clearance Clearance, pressure contract.Words) contract.Words {
	var parts []contract.Words
	if clearance.Amended {
		parts = append(parts, line("amended_clearance"))
	}
	parts = append(parts, squawkWords(clearance.Squawk))
	if clearance.DepartureFrequencyHz != 0 {
		parts = append(parts, line("departure_frequency", "frequency",
			frequency(clearance.DepartureFrequencyHz, clearance.Standard)))
	}
	if pressure != nil {
		parts = append(parts, pressure)
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// correctionWords says back the one element the pilot got wrong.
//
// "Negative, squawk one five four one" is what a controller says. It used to be
// negative and the entire clearance, which is longer, likelier to be misheard
// again, and tells a pilot who transposed two digits that everything they wrote
// down is in doubt.
func correctionWords(callsign string, said contract.Words) contract.Words {
	return address(callsign, line("negative", "words", said))
}

// readBackWords asks for the part of a clearance a readback left out. It is not
// a correction: the pilot has not said anything wrong, they have not finished.
func readBackWords(callsign string, want element) contract.Words {
	return address(callsign, line("read_back", "element", line("element_"+string(want))))
}

func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}

func verifyReadbackWords(callsign string, clearance Clearance) contract.Words {
	return address(callsign, line("verify_readback", "clearance", unaddressed(callsign, clearance.words())))
}

// handoffWords sends the pilot to Ground, on the channel the field publishes
// for it when it publishes exactly one. A field working three Ground positions
// gets the role and no number, because naming the wrong one of them is worse
// than naming none.
func handoffWords(callsign, ground string, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 && channel == own {
		// One controller works both: the clearance is read back and the
		// taxi is asked for here (FAA JO 7110.65 2-1-17).
		return address(callsign, line("readback_correct_remain"))
	}
	if channel != 0 {
		return address(callsign, line("readback_correct_contact_on",
			"position", ground, "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("readback_correct_contact", "position", ground))
}

func verifySquawkWords(callsign, code string) contract.Words {
	return address(callsign, line("verify_squawk", "code", digits(code)))
}

func squawkCorrectionWords(callsign, code string) contract.Words {
	return correctionWords(callsign, squawkWords(code))
}

// rogerWords acknowledges something Delivery has heard and is not acting on.
func rogerWords(callsign string) contract.Words {
	return address(callsign, line("roger"))
}

// The two sentences for a transmission this controller heard and could not
// place. Neither is "say again", which is the whole point: the words arrived,
// and telling a pilot otherwise sends them round the loop that D49 is about.

// sayYourRequestWords is the floor.
//
// It is what a pilot gets when this console does not know what they wanted —
// the provider failed, the answer was below the gate or unfinished, or it named
// no fact — and when there was nothing on the sheet to ask about in the first
// place. It asks for the request rather than for the words, because the words
// were heard. A pilot who hears "say again" repeats themselves louder; a pilot
// who hears this says what they want.
func sayYourRequestWords(callsign string) contract.Words {
	return address(callsign, line("say_request"))
}

// notMyFactWords answers a request this position understood and holds nothing
// for.
//
// It names no other position, unlike the wrong-role redirect: that one is for a
// request this controller can place with somebody — taxi is Ground's — and this
// one is for a question nobody in this console can answer, like an expected
// delay. Naming a position to ask instead would be sending a pilot to somebody
// who has no more of an answer.
func notMyFactWords(callsign string) contract.Words {
	return address(callsign, line("no_information"))
}

// levelWords is a level as this state says it where it is not a flight level
// (docs/national-standards.md, NAT-D1): bare in North America ("one two
// thousand"), with its unit under ICAO ("five thousand feet") and named as an
// altitude in the UK ("altitude five thousand feet", CAP 413). A flight level
// is said the same way everywhere.
func levelWords(feet int, flightLevel bool, standard contract.Standard) contract.Words {
	level := spokenAltitude(feet, flightLevel)
	if flightLevel {
		return level
	}
	switch standard {
	case contract.StandardICAO:
		return line("level_feet", "level", level)
	case contract.StandardUK:
		return line("level_altitude_feet", "level", level)
	}
	return level
}

// climbWords is a climb as this state says it: "climb and maintain" in North
// America, "climb to" under ICAO (Doc 4444), and in the UK "climb" with no "to"
// before a flight level, because "to" is "two" on a radio (CAP 413).
func climbWords(feet int, flightLevel bool, standard contract.Standard) contract.Words {
	level := levelWords(feet, flightLevel, standard)
	switch standard {
	case contract.StandardICAO:
		return line("climb_to", "level", level)
	case contract.StandardUK:
		if flightLevel {
			return line("climb_bare", "level", level)
		}
		return line("climb_to", "level", level)
	}
	return line("climb_maintain", "level", level)
}
