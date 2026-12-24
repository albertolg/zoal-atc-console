package oceanic

import (
	"fmt"
	"math"
	"strconv"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Oceanic actually says. There is no radar out here, so nothing in
// this file says "radar contact": what this position acknowledges is a report.

// spokenLevel is a level as it is said out here, which is almost always a
// flight level: oceanic traffic is above the transition everywhere it flies.
func spokenLevel(feet int) contract.Words {
	if feet >= 18000 {
		return line("flight_level", "digits", digits(fmt.Sprintf("%03d", feet/100)))
	}
	return contract.SaidThousands(feet,
		func(count contract.Words) contract.Words { return line("thousands", "digits", count) },
		func(count int) contract.Words { return line("hundreds_" + strconv.Itoa(count)) })
}

// spokenPosition is the name a position is called on the radio
// (contract.StationView.SpokenName).
func spokenPosition(station contract.StationView) string {
	return station.SpokenName(roleWord(station.Role))
}

func roleWord(role contract.Role) string {
	switch role {
	case contract.RoleOceanic:
		return "Oceanic"
	case contract.RoleCenter:
		return "Center"
	case contract.RoleApproach:
		return "Approach"
	default:
		return ""
	}
}

func radioCheckWords(callsign string) contract.Words {
	return address(callsign, line("readability_five"))
}
func sayAgainWords(callsign string) contract.Words { return address(callsign, line("say_again")) }
func sayLevelWords(callsign string) contract.Words { return address(callsign, line("say_level")) }

// reportAcknowledgedWords is what a procedural controller says to a position
// report, which is the whole of the conversation out here most of the time.
func reportAcknowledgedWords(callsign, nextFix string) contract.Words {
	if nextFix == "" {
		return address(callsign, line("report_received"))
	}
	return address(callsign, line("report_received_next", "fix", nextFix))
}

// verifyLevelWords asks about a level that does not match what the aircraft is
// actually at. It is the one thing this position can check that a real oceanic
// controller cannot: the simulator says where the aircraft is.
func verifyLevelWords(callsign string, observedFt int) contract.Words {
	return address(callsign, line("verify_level", "level", spokenLevel(roundLevel(observedFt))))
}

func roundLevel(feet int) int {
	return int(math.Round(float64(feet)/100) * 100)
}

func levelWords(callsign string, feet int, climbing bool, standard contract.Standard) contract.Words {
	verb := "descend"
	if climbing {
		verb = "climb"
	}
	return address(callsign, then(assignWords(verb, feet, standard), "."))
}

// assignWords is a level assignment as the state providing this area's service
// says it (docs/national-standards.md, NAT-O2): New York's and Anchorage's
// "climb and maintain", Santa Maria's and Reykjavik's ICAO "climb to", and
// Shanwick's "climb flight level three six zero", with no "to" before a flight
// level (CAP 413). Verb is "climb", "descend" or "maintain".
func assignWords(verb string, feet int, standard contract.Standard) contract.Words {
	level := spokenLevel(feet)
	flightLevel := feet >= 18000
	if standard.ICAOFamily() && !flightLevel {
		if standard == contract.StandardUK {
			level = line("level_altitude_feet", "level", level)
		} else {
			level = line("level_feet", "level", level)
		}
	}
	switch {
	case verb == "maintain":
		return line("maintain", "level", level)
	case standard == contract.StandardICAO, standard == contract.StandardUK && !flightLevel:
		return line(verb+"_to", "level", level)
	case standard == contract.StandardUK:
		return line(verb+"_bare", "level", level)
	}
	return line(verb+"_maintain", "level", level)
}

func unableLevelWords(callsign, next string) contract.Words {
	if next != "" {
		return address(callsign, line("unable_expect", "position", next))
	}
	return address(callsign, line("unable"))
}

func contactWords(callsign, position string, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("contact_on", "position", position, "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("contact", "position", position))
}

func correctionWords(callsign string, instruction contract.Words) contract.Words {
	return address(callsign, line("negative", "instruction", contract.Unaddressed(callsign, instruction)))
}

func verifyReadbackWords(callsign string, instruction contract.Words) contract.Words {
	return address(callsign, line("verify_readback", "instruction", contract.Unaddressed(callsign, instruction)))
}

// The two sentences for a transmission this controller heard and could not
// place. Neither is "say again", which is the point: the words arrived.

func standByWords(callsign string) contract.Words { return address(callsign, line("stand_by")) }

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
