package delivery

import (
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Delivery says.
//
// Every value spoken on the radio is built here from facts the policy has
// already validated. Nothing in this file decides anything, and nothing outside
// this package writes Delivery's phraseology.
//
// The sentences are in messages/, one file per language. What is built here is
// contract.Words: the same decision in English, which the console checks, and
// in the pilot's language, which they hear.

// spokenLetter is an information code said as its phonetic word, in any
// language: information B is "information Bravo".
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

// spokenAltitude is an altitude as a controller says it: a flight level or
// feet. Which one follows from the field's transition altitude, and the caller
// decides it.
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

// spokenPressure is the altimeter setting in the unit the station published it
// in. A converted value would be one nobody reported.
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
		// The report carried no pressure, so none is said.
		return nil
	}
}

// address prefixes a transmission with who it is for. Without a callsign the
// words are still spoken, because the connection reaches exactly one aircraft.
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

// readdress puts the aircraft's callsign in front of words that lack it.
//
// A clearance issued before the simulator reported a callsign is stored without
// one. A repeat has to carry it once known, because the runtime refuses a
// transmission that names nobody.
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

// radioCheckWords answers a radio check with whether the words were readable.
// It gives no number, because the readability scale of one to five is a claim
// about signal that nothing here measures.
func radioCheckWords(callsign string, readable bool) contract.Words {
	if !readable {
		return address(callsign, line("unreadable"))
	}
	return address(callsign, line("readable"))
}

// verifyCallsignWords asks a pilot to settle who they are. It says the callsign
// the console holds, because repeating the claimed one would sound like
// confirming it. With none held, only the claimed one is available.
func verifyCallsignWords(callsign, claimed string) contract.Words {
	if strings.TrimSpace(callsign) == "" {
		return address(claimed, line("say_again_callsign"))
	}
	return address(callsign, line("verify_callsign"))
}

// notReadableWords refuses a transmission the transcriber could barely read. It
// says the audio was the problem, which "say again" alone does not.
func notReadableWords(callsign string) contract.Words {
	return address(callsign, line("unreadable_say_again"))
}

func sayAgainWords(callsign string) contract.Words {
	return address(callsign, line("say_again"))
}

// sayWhichRulesWords asks a pilot who requested both an IFR and a VFR departure
// which one they want.
func sayWhichRulesWords(callsign string) contract.Words {
	return address(callsign, line("say_which_rules"))
}

// emergencyWords acknowledges somebody in trouble and asks for their
// intentions.
//
// 7110.65BB 10-2-1 a lists the minimum: identification and type, the nature of
// the emergency, and the pilot's desires. The first two are already known. The
// declaration is read back so the pilot knows it was heard, and "mayday" and
// "pan pan" are the same in every language.
func emergencyWords(callsign string, distress bool) contract.Words {
	declaration := "pan pan"
	if distress {
		declaration = "mayday"
	}
	return address(callsign, line("emergency", "declaration", declaration))
}

// The answers to a question about a clearance already issued. They repeat what
// this controller said and decide nothing, so they are advisories and need no
// readback.

// cancellationReceivedWords acknowledges a pilot cancelling IFR (7110.65BB
// 4-2-10 b). It is not an approval, because cancelling is the pilot's decision
// (2-1-4 note).
func cancellationReceivedWords(callsign string) contract.Words {
	return address(callsign, line("ifr_cancellation_received"))
}

// nothingToCancelWords answers a pilot cancelling something they do not hold.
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

// noDepartureFrequencyWords answers a question about a departure frequency the
// clearance did not carry.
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

// clearanceAgainWords repeats the whole clearance in the words it went out in,
// rather than building it again from state that may have changed.
func clearanceAgainWords(callsign string, clearance Clearance) contract.Words {
	return address(callsign, unaddressed(callsign, clearance.words()))
}

// nothingIssuedWords answers a question about a clearance that does not exist.
func nothingIssuedWords(callsign string) contract.Words {
	return address(callsign, line("nothing_issued"))
}

// redirectWords names who can grant what this position cannot. It approves
// nothing and is not a clearance to move.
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

// airborneWords sends an airborne request to the departure controller, who
// handles IFR pickups and VFR flight following. Where no channel is known the
// pilot only gets the refusal.
func airborneWords(callsign string, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("unable_contact_departure", "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("unable_departures_only"))
}

// notAtThisFieldWords tells an aircraft on the ground elsewhere that it is not
// seen at this field. It names no other position, because the console does not
// know which airport the aircraft is at.
func notAtThisFieldWords(callsign string, field contract.Airport) contract.Words {
	var where = contract.Literal(strings.TrimSpace(field.Name))
	if strings.TrimSpace(field.Name) == "" {
		where = spokenIdentifier(field.ICAO)
	}
	return address(callsign, line("not_at_field", "place", where))
}

// specialVFRWords refuses special VFR and names Tower, which owns the control
// zone. A field with no published Tower gets the refusal without a channel.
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

// sayDestinationWords asks for the airport identifier, because a name may be
// shared by several fields.
func sayDestinationWords(callsign string) contract.Words {
	return address(callsign, line("say_destination"))
}

func unknownDestinationWords(callsign, spoken string) contract.Words {
	return address(callsign, line("unknown_destination", "identifier", spokenIdentifier(spoken)))
}

func sayAltitudeWords(callsign string) contract.Words {
	return address(callsign, line("say_altitude"))
}

// spokenProcedure says a procedure's name with its revision number as a word,
// "Ancol five", in the language asked for.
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

// sayDepartureWords asks which departure a pilot wants: the name of one, or
// none (4-3-2 c).
func sayDepartureWords(callsign string) contract.Words {
	return address(callsign, line("say_departure"))
}

// unableDepartureWords is "unable (requested operation)" and the reason
// (2-1-18), without the callsign or the full stop. A procedure this field does
// not publish is said as "that departure", because its only spelling is the
// model's.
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
// The word "airport" is required when the limit is one (4-2-1 b.1, 4-3-2
// b.1(a)). It distinguishes the airport from a NAVAID or a waypoint of the same
// name.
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
// Ten is the conventional value, because the dataset does not say what a
// facility uses. It matters under lost communications, when it is the time at
// which the pilot may climb.
const expectMinutes = "10"

// spokenTime is a clock time as it is said on the radio: four digits of UTC,
// each spoken.
func spokenTime(at time.Time) contract.Words {
	return digits(at.UTC().Format("1504"))
}

// voidWords is the departure restriction a clearance carries at a field with
// nobody to release it: when the clearance becomes void, and by when the pilot
// has to report their intentions if they have not left.
func voidWords(voidAt time.Time) contract.Words {
	return line("void", "time", spokenTime(voidAt), "advise", spokenTime(voidAt.Add(intentionsWindow)))
}

// voidExpiredWords tells an aircraft still on the ground that its void time has
// passed and asks for its intentions.
func voidExpiredWords(callsign string, by time.Time) contract.Words {
	return address(callsign, line("void_expired", "time", spokenTime(by)))
}

// clearanceWords is the IFR clearance itself. Every value in it was resolved
// before it got here.
func clearanceWords(callsign string, clearance Clearance, flightLevel bool, pressure contract.Words) contract.Words {
	var parts []contract.Words
	if clearance.Amended {
		// Said first, so the pilot knows this replaces the clearance they wrote
		// down.
		parts = append(parts, line("amended_clearance"))
	}
	limit := clearedLimitWords(clearance)
	if clearance.Departure != "" {
		// Third item, before the route and the altitude (4-2-1 c).
		parts = append(parts, limit, line("named_departure", "name", spokenProcedure(clearance.Departure)))
		if clearance.DepartureTransition != "" {
			parts = append(parts, line("named_transition", "name", spokenProcedure(clearance.DepartureTransition)))
		}
	} else {
		parts = append(parts, limit)
	}
	if clearance.Route != "" {
		// "As filed" is said only when this console has read a filed route. 4-3-3
		// allows the abbreviated form when the filed route is unchanged and the
		// facilities concerned have it.
		//
		// Under the FAA order a SID is never part of "as filed" (4-3-3 note 1),
		// so it is "(SID) departure, (transition) transition; then, as filed".
		// Otherwise the pilot could take the SID they filed for the one assigned.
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
		// A Canadian SID includes its published climb and altitude. Naming a
		// level here would amend it and make that level a required readback item.
	case clearance.ClimbVia:
		// 4-3-2 e.4. The chart gives the altitudes and this controller assigns
		// none, so the level asked for is only one to expect.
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
		// to expect the rest. Each is said in feet or as a flight level on its
		// own terms.
		parts = append(parts, climbWords(clearance.InitialFt, clearance.InitialFlightLevel, clearance.Standard))
		if clearance.AltitudeFt > clearance.InitialFt {
			// This wording separates the level from the minutes, because "flight
			// level three four zero one zero minutes" is easily heard as one
			// number.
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
		// 2-9-2: the pilot is told which information is current and asked to have
		// it. It follows the elements they have to write down.
		parts = append(parts, line("advise_information", "letter", spokenLetter(clearance.Information)))
	}
	words := joined(", ", parts...)
	if !clearance.VoidAt.IsZero() {
		// Last, because the pilot acts on it soonest.
		words = joined(". ", words, voidWords(clearance.VoidAt))
	}
	return address(callsign, then(words, "."))
}

// vfrWords is what a VFR departure gets: a code, a channel and the pressure. It
// does not authorize takeoff, which is Tower's to give.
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

// correctionWords says only the element the pilot got wrong, as in "Negative,
// squawk one five four one". Repeating the whole clearance would be longer and
// would put the rest of it in doubt.
func correctionWords(callsign string, said contract.Words) contract.Words {
	return address(callsign, line("negative", "words", said))
}

// readBackWords asks for the part of a clearance a readback left out. It is not
// a correction, because nothing was said wrongly.
func readBackWords(callsign string, want element) contract.Words {
	return address(callsign, line("read_back", "element", line("element_"+string(want))))
}

func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}

func verifyReadbackWords(callsign string, clearance Clearance) contract.Words {
	return address(callsign, line("verify_readback", "clearance", unaddressed(callsign, clearance.words())))
}

// handoffWords sends the pilot to Ground, on its channel where one is known.
func handoffWords(callsign, ground string, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 && channel == own {
		// One controller works both positions, so the pilot stays on this
		// frequency to ask for taxi (FAA JO 7110.65 2-1-17).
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
// place. Neither is "say again", because the words did arrive.

// sayYourRequestWords is the fallback when this console does not know what the
// pilot wanted: the model gave no usable answer, or there was no fact to offer
// it. It asks for the request rather than for the same words again.
func sayYourRequestWords(callsign string) contract.Words {
	return address(callsign, line("say_request"))
}

// notMyFactWords answers a request this position understood and holds nothing
// for. It names no other position, because no controller here is known to have
// the answer.
func notMyFactWords(callsign string) contract.Words {
	return address(callsign, line("no_information"))
}

// levelWords is a level as this state says it (docs/national-standards.md):
// bare in North America ("one two thousand"), with its unit under ICAO ("five
// thousand feet") and named as an altitude in the UK ("altitude five thousand
// feet", CAP 413). A flight level is said the same way everywhere.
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
