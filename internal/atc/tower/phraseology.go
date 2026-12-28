package tower

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Tower actually says.
//
// Every value spoken on the radio is built here, from facts the deterministic
// policy already validated. Nothing in this file decides anything, and nothing
// outside this package writes Tower's phraseology.
//
// The clearances follow FAA JO 7110.65: "RUNWAY (number), WIND (direction and
// velocity), CLEARED FOR TAKEOFF" and "RUNWAY (number), WIND (direction and
// velocity), CLEARED TO LAND", with CONTINUE as the answer to an arrival whose
// landing clearance cannot be issued yet.

// spokenRunway is "07L" said as "zero seven left".
func spokenRunway(ident string) contract.Words {
	if runway, at, found := strings.Cut(ident, " at "); found {
		// An intersection departure: "one five left at Kilo".
		return line("runway_at", "runway", spokenRunway(runway), "taxiway", spokenTaxiway(at))
	}
	return contract.SaidRunway(ident, line("runway_left"), line("runway_right"), line("runway_center"))
}

// windWords is the surface wind as it is issued with a clearance. Calm and
// variable are reports of their own, not a direction of zero.
func windWords(wind contract.Wind, standard contract.Standard) contract.Words {
	// North America says "wind two seven zero at one five"; ICAO and the UK
	// say the units, "wind two seven zero degrees one five knots" (Doc 4444,
	// CAP 413), and gusts and variable winds the same way.
	lines := contract.WindLines{Calm: "wind_calm", Variable: "wind_variable_at", Steady: "wind_at", Gusting: "gusting"}
	if standard.ICAOFamily() {
		lines.Variable, lines.Steady, lines.Unit = "wind_variable", "wind_degrees", "knots"
	}
	return messages.Wind(wind, lines)
}

func radioCheckWords(callsign string) contract.Words {
	return address(callsign, line("readability_five"))
}
func sayAgainWords(callsign string) contract.Words { return address(callsign, line("say_again")) }
func goAheadWords(callsign string) contract.Words  { return address(callsign, line("go_ahead")) }
func standByWords(callsign string) contract.Words  { return address(callsign, line("stand_by")) }
func rogerWords(callsign string) contract.Words    { return address(callsign, line("roger")) }

// readbackCorrectWords answers a pilot repeating a readback already accepted,
// who is asking whether it was heard.
func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}
func sayRunwayWords(callsign string) contract.Words { return address(callsign, line("say_runway")) }

// withWind puts the surface wind where the phraseology puts it: after the
// runway and before the clearance itself.
func withWind(runway string, wind, clearance contract.Words) contract.Words {
	return then(joined(", ", line("runway", "runway", spokenRunway(runway)), wind, clearance), ".")
}

// takeoffWords is the takeoff clearance, with the initial heading where one is
// assigned (FAA JO 7110.65 5-8-2): "runway two four left, wind ..., turn left
// heading two zero zero, cleared for takeoff."
func takeoffWords(callsign, runway string, wind contract.Words, initial initialHeading) contract.Words {
	clearance := line("cleared_for_takeoff")
	if initial.HeadingDeg > 0 {
		clearance = joined(", ", turnWords(initial), clearance)
	}
	return address(callsign, withWind(runway, wind, clearance))
}

// turnWords is an initial heading said with the direction of the turn off the
// runway heading: "turn left heading two zero zero".
func turnWords(initial initialHeading) contract.Words {
	direction := line("direction_left")
	if initial.turn() == contract.TurnRight {
		direction = line("direction_right")
	}
	return line("turn_heading", "direction", direction, "heading", digits(fmt.Sprintf("%03d", initial.HeadingDeg)))
}

// landingWords is the arrival's clearance. A pilot who asked for the option or
// a touch and go is cleared for that, because the words decide what they may do
// on the runway.
func landingWords(callsign, runway string, wind contract.Words, kind ClearanceKind) contract.Words {
	clearance := line("cleared_to_land")
	switch kind {
	case ClearanceOption:
		clearance = line("cleared_option")
	case ClearanceTouchAndGo:
		clearance = line("cleared_touch_and_go")
	}
	return address(callsign, withWind(runway, wind, clearance))
}

// holdShortWords stops a departure that cannot have the runway, and says why,
// so the pilot can plan around it.
func holdShortWords(callsign, runway string, reason contract.Words) contract.Words {
	return address(callsign, then(joined(", ", line("hold_short", "runway", spokenRunway(runway)), reason), "."))
}

// continueWords is the arrival's answer when the landing clearance cannot be
// issued yet. It is not a clearance and never becomes one by itself.
func continueWords(callsign, runway string, reason contract.Words) contract.Words {
	return address(callsign, then(joined(", ", line("continue", "runway", spokenRunway(runway)), reason), "."))
}

// goAroundWords sends an arrival around, with the instruction said twice.
func goAroundWords(callsign string, reason contract.Words) contract.Words {
	return address(callsign, joined(" ", then(joined(", ", line("go_around"), reason), "."), line("go_around_again")))
}

func contactWords(callsign string, position contract.Words, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("contact_on", "position", position, "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("contact", "position", position))
}

func correctionWords(callsign string, clearance contract.Words) contract.Words {
	// The correction is the whole clearance again, not only the part that was
	// read back wrong.
	return address(callsign, line("negative", "instruction", contract.Unaddressed(callsign, clearance)))
}

func verifyReadbackWords(callsign string, clearance contract.Words) contract.Words {
	return address(callsign, line("verify_readback", "instruction", contract.Unaddressed(callsign, clearance)))
}

// Reasons Tower gives on the radio for a runway it will not give away. They are
// phrases rather than the internal reason codes, because a pilot hears these.
var (
	reasonTrafficOnRunway  = line("reason_traffic_on_runway")
	reasonTrafficDeparting = line("reason_traffic_departing")
	reasonTrafficLanding   = line("reason_landing_traffic")
	reasonTrafficCrossing  = line("reason_traffic_crossing")
	reasonTrafficBeyond    = line("reason_traffic_beyond")
)

// spokenReason turns the purpose a runway is held for into what a pilot is
// told. An unrecognised purpose is reported as traffic on the runway.
func spokenReason(purpose string) contract.Words {
	switch purpose {
	case purposeDeparture, purposeLineUp:
		return reasonTrafficDeparting
	case purposeArrival:
		return reasonTrafficLanding
	case purposeCrossing:
		return reasonTrafficCrossing
	default:
		return reasonTrafficOnRunway
	}
}

// The two sentences for a transmission this controller heard and could not
// place. Neither is "say again", because the words arrived.

// sayYourRequestWords is what a pilot gets when this console does not know what
// they wanted, or has nothing to report. It asks for the request rather than
// for the words.
func sayYourRequestWords(callsign string) contract.Words {
	return address(callsign, line("say_request"))
}

// notMyFactWords answers a request this position understood and holds nothing
// for. It names no other position, because none in this console can answer it
// either.
func notMyFactWords(callsign string) contract.Words {
	return address(callsign, line("no_information"))
}

// crossWords puts an aircraft over a runway this position owns. It names only
// the runway: where the aircraft goes afterwards is Ground's taxi.
func crossWords(callsign, runway string) contract.Words {
	return address(callsign, then(line("cross_runway", "runway", spokenRunway(runway)), "."))
}

// passWords sends an aircraft on past the hold line of a runway it does not cross.
func passWords(callsign, runway string) contract.Words {
	return address(callsign, then(line("proceed_past", "runway", spokenRunway(runway)), "."))
}

// cancelPassingWords takes that back.
func cancelPassingWords(callsign, runway string) contract.Words {
	return address(callsign, then(joined(", ", line("hold_position"),
		line("hold_short", "runway", spokenRunway(runway))), "."))
}

// notThatRunwayWords corrects a pilot who named a runway they are not at.
func notThatRunwayWords(callsign, actual, said string) contract.Words {
	return address(callsign, then(line("not_that_runway",
		"runway", spokenRunway(actual), "said", spokenRunway(said)), "."))
}

// correctedWords puts the correction in front of the instruction it comes
// with: "negative, you are holding short of runway three three left, cross
// runway three three left, hold short of runway three three right".
func correctedWords(callsign, actual string, instruction contract.Words) contract.Words {
	return address(callsign, joined(", ", line("holding_short_of", "runway", spokenRunway(actual)),
		contract.Unaddressed(callsign, instruction)))
}

// crossHoldShortWords puts an aircraft over a runway and stops it at the next
// one, which is where it is departing from: "cross runway three three left,
// hold short of runway three three right" (FAA JO 7110.65 3-7-2). The next
// runway is this position's too, so naming it is not issuing Ground's taxi.
func crossHoldShortWords(callsign, runway, next string) contract.Words {
	return address(callsign, then(joined(", ", line("cross_runway", "runway", spokenRunway(runway)),
		line("hold_short", "runway", spokenRunway(next))), "."))
}

// crossingUnavailableWords holds an aircraft that came here to cross a runway
// that is not free. The reason is said so the pilot can judge the wait.
func crossingUnavailableWords(callsign, runway string, reason contract.Words) contract.Words {
	return holdShortWords(callsign, runway, reason)
}

// cancelCrossingWords takes a crossing back from an aircraft that has not
// started: "cancel crossing clearance, hold position, hold short of runway one
// four." FAA JO 7110.65 has no phrase of its own for it; this is "cancel takeoff
// clearance" (3-9-11) with the hold instructions of 3-7-2.
func cancelCrossingWords(callsign, runway string) contract.Words {
	return address(callsign, line("cancel_crossing", "runway", spokenRunway(runway)))
}

// finalWords is the traffic a departure or a crossing is held for: "traffic
// one mile final", said in whole miles and never less than one.
func finalWords(meters float64) contract.Words {
	miles := max(int(math.Round(meters/1852)), 1)
	return line("traffic_final", "distance", digits(strconv.Itoa(miles)))
}

// lineUpWords is line up and wait: "AC21, runway one four, line up and wait."
func lineUpWords(callsign, runway string) contract.Words {
	return address(callsign, line("line_up_and_wait", "runway", spokenRunway(runway)))
}

// spokenTaxiway is a taxiway as it is said: "C5" is "Charlie five".
func spokenTaxiway(ident string) contract.Words {
	return func(language contract.Language) string {
		var words []string
		for _, char := range strings.ToUpper(strings.TrimSpace(ident)) {
			switch {
			case char >= 'A' && char <= 'Z':
				words = append(words, contract.SpellOut(string(char)))
			case char >= '0' && char <= '9':
				words = append(words, language.DigitWord(char))
			}
		}
		return strings.Join(words, " ")
	}
}

// handOnWords is the transfer to the next position: "contact Ground one two one
// point niner", or, where that position is on this frequency because one
// controller works both, "remain this frequency" (FAA JO 7110.65 2-1-17).
func handOnWords(callsign string, position contract.Words, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 && channel == own {
		return remainWords(callsign)
	}
	return contactWords(callsign, position, channel, standard)
}

func remainWords(callsign string) contract.Words {
	return address(callsign, line("remain_this_frequency"))
}

// holdForReleaseWords is FAA JO 7110.65 4-3-4's "hold for release", with the
// runway the aircraft is holding short of.
func holdForReleaseWords(callsign, runway string) contract.Words {
	return address(callsign, line("hold_for_release", "runway", spokenRunway(runway)))
}
