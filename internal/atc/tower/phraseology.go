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

// windWords is the surface wind as it is issued with a clearance.
//
// Calm and variable are their own reports rather than a direction of zero,
// because they are what the station actually said: every runway is into a calm
// wind, and a variable wind names no direction at all.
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
	if initial.Right {
		direction = line("direction_right")
	}
	return line("turn_heading", "direction", direction, "heading", digits(fmt.Sprintf("%03d", initial.HeadingDeg)))
}

// landingWords is the arrival's clearance, which is not always to land: a pilot
// who asked for the option or a touch and go is cleared for what they asked
// for, because the words decide what they are allowed to do on the pavement.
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

// holdShortWords stops a departure that cannot have the runway, and says why.
// A pilot told to wait with no reason has nothing to plan around.
func holdShortWords(callsign, runway string, reason contract.Words) contract.Words {
	return address(callsign, then(joined(", ", line("hold_short", "runway", spokenRunway(runway)), reason), "."))
}

// continueWords is the arrival's answer when the landing clearance cannot be
// issued yet. It is not a clearance and never becomes one by itself.
func continueWords(callsign, runway string, reason contract.Words) contract.Words {
	return address(callsign, then(joined(", ", line("continue", "runway", spokenRunway(runway)), reason), "."))
}

// goAroundWords is the one transmission on this frequency that cannot wait.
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
	// The correction is the whole clearance again. A pilot who read back the
	// wrong runway needs the clearance, not an argument about which part of it
	// they got wrong.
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
// told. A runway held for something this controller does not recognise is
// simply busy, which is still true.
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
// place. Neither is "say again", which is the point: the words arrived.

// sayYourRequestWords is the floor — what a pilot gets when this console does
// not know what they wanted, and when there was nothing to be asked about. It
// asks for the request rather than for the words, because the words were heard.
func sayYourRequestWords(callsign string) contract.Words {
	return address(callsign, line("say_request"))
}

// notMyFactWords answers a request this position understood and holds nothing
// for. It names nobody else: this is for a question no position in this console
// can answer, and sending a pilot somewhere else for it would be sending them
// to somebody with no more of an answer.
func notMyFactWords(callsign string) contract.Words {
	return address(callsign, line("no_information"))
}

// crossWords puts an aircraft over a runway this position owns.
//
// It names the runway because that is the whole of what the clearance
// authorizes, and nothing else: where the aircraft goes afterwards is Ground's
// taxi, and repeating it here would be this position issuing a route it did
// not plan.
func crossWords(callsign, runway string) contract.Words {
	return address(callsign, then(line("cross_runway", "runway", spokenRunway(runway)), "."))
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
// that is not free.
//
// The reason is said because the pilot is deciding whether to wait, and
// "hold short" with no cause is the instruction they already have.
func crossingUnavailableWords(callsign, runway string, reason contract.Words) contract.Words {
	return holdShortWords(callsign, runway, reason)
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

// handOnWords is the transfer to the next position: "contact Ground one two
// one point niner", or, where that position is on this frequency because one
// controller works both, "remain this frequency" (FAA JO 7110.65 2-1-17). A
// pilot who has landed expects a frequency change, and at a field that
// publishes no Ground the controller working both does not want one. Into
// Hanoi, "Air Canada twenty-one, contact Ground." named no number because
// there was none to name (T38).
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
