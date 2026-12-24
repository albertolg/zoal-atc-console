package ground

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Ground actually says.
//
// Every value spoken on the radio is built here, from facts the deterministic
// policy already validated. Nothing in this file decides anything, and nothing
// outside this package writes Ground's phraseology.

// spokenTaxiway turns a charted taxiway identifier into what a controller says.
// "A" is Alpha, "A1" is Alpha One, and a taxiway with a real name keeps it.
func spokenTaxiway(ident string) contract.Words {
	ident = strings.TrimSpace(ident)
	return func(language contract.Language) string {
		var words []string
		for _, char := range strings.ToUpper(ident) {
			switch {
			case contract.LetterWord(char) != "":
				words = append(words, contract.LetterWord(char))
			case language.DigitWord(char) != "":
				words = append(words, language.DigitWord(char))
			default:
				// Anything that is not a letter or a digit is a name rather than an
				// identifier. Saying it letter by letter would be worse than saying
				// it as written.
				return ident
			}
		}
		return strings.Join(words, " ")
	}
}

// spokenRunway is "07L" said as "zero seven left".
func spokenRunway(ident string) contract.Words {
	return contract.SaidRunway(ident, line("runway_left"), line("runway_right"), line("runway_center"))
}

// spokenRoute is the route said leg by leg: a taxiway by its letters, and a
// leg along a runway as that runway, "runway three two".
func spokenRoute(taxiways []string, alongRunways ...string) contract.Words {
	runways := make(map[string]bool, len(alongRunways))
	for _, runway := range alongRunways {
		runways[runway] = true
	}
	words := make([]contract.Words, 0, len(taxiways))
	for _, taxiway := range taxiways {
		switch {
		case strings.TrimSpace(taxiway) == "":
		case runways[taxiway]:
			words = append(words, line("runway", "runway", spokenRunway(taxiway)))
		default:
			words = append(words, spokenTaxiway(taxiway))
		}
	}
	return joined(", ", words...)
}

// place is a destination the deterministic policy already resolved on the
// field, held as the charted name plus what kind of thing it is. Ground decides
// which place; this file decides how it is said.
type place struct {
	Label  string
	Runway bool
	// At is the taxiway of an intersection departure the pilot asked for,
	// said with the runway: "runway one five left at Kilo".
	At string
}

func (p *place) spoken() contract.Words {
	if p.Runway {
		if p.At != "" {
			return line("runway_at", "runway", spokenRunway(p.Label), "taxiway", spokenTaxiway(p.At))
		}
		return line("runway", "runway", spokenRunway(p.Label))
	}
	return literal(p.Label)
}

func radioCheckWords(callsign string, readable bool) contract.Words {
	if !readable {
		return address(callsign, line("unreadable"))
	}
	return address(callsign, line("readable"))
}

func sayAgainWords(callsign string) contract.Words {
	return address(callsign, line("say_again"))
}

func notReadableWords(callsign string) contract.Words {
	return address(callsign, line("unreadable_say_again"))
}

// pushbackApprovedWords approves a push, with the way the tail goes: "push
// back approved, tail south".
func pushbackApprovedWords(callsign, tail string) contract.Words {
	return address(callsign, line("pushback_approved_"+tail))
}

// pushbackHeldWords holds a push for traffic, and says it will come.
func pushbackHeldWords(callsign, where string) contract.Words {
	if where == "" {
		return address(callsign, line("pushback_expect"))
	}
	return address(callsign, line("pushback_expect_on", "taxiway", spokenTaxiway(where)))
}

// pushbackNotNeededWords answers a push asked for where there is none to
// give, and names what Ground can do next.
func pushbackNotNeededWords(callsign string) contract.Words {
	return address(callsign, line("pushback_not_needed"))
}

// readBackHoldShortWords asks for the hold short a readback left out (FAA JO
// 7110.65 3-7-2 b).
func readBackHoldShortWords(callsign string) contract.Words {
	return address(callsign, line("read_back_hold_short"))
}

func verifyCallsignWords(callsign, claimed string) contract.Words {
	if strings.TrimSpace(callsign) == "" {
		return address(claimed, line("say_again_callsign"))
	}
	return address(callsign, line("verify_callsign"))
}

func emergencyWords(callsign string, distress bool) contract.Words {
	priority := "pan pan"
	if distress {
		priority = "mayday"
	}
	return address(callsign, line("emergency", "declaration", priority))
}

func goAheadWords(callsign string) contract.Words {
	return address(callsign, line("go_ahead"))
}

func standByWords(callsign string) contract.Words {
	return address(callsign, line("stand_by"))
}

// noGateWords is an arrival this position can find no free gate for.
func noGateWords(callsign string) contract.Words {
	return address(callsign, line("no_gate"))
}

// gateRefusalWords is why the gate a pilot named is not where they are going.
func gateRefusalWords(stand, why string) contract.Words {
	switch why {
	case "too small":
		return line("gate_too_small", "stand", stand)
	case "not for your aircraft":
		return line("gate_not_for_you", "stand", stand)
	}
	return line("gate_occupied", "stand", stand)
}

// runwayChangeWords is why a taxiing aircraft is given a new route it did
// not ask for: the field is now departing another runway.
func runwayChangeWords() contract.Words { return line("runway_change") }

// routeAmendedWords is why an aircraft is given a route it did not ask for when
// the one it had is blocked by an aircraft that is not going to move.
func routeAmendedWords() contract.Words { return line("route_amended") }

// deviationWords is why an aircraft is given a route it did not ask for when it
// is not on the one it had. Nothing is published to say (FAA JO 7110.65 3-7-2
// gives the new route and no phrase for the wrong turn), so it is short and
// names the taxiway, which is what the pilot needs to see where they are. Off
// the named taxiways there is none to name.
func deviationWords(why, taxiway string) contract.Words {
	switch {
	case taxiway == "":
		return line("off_route")
	case why == deviationWrongWay:
		return line("wrong_way_on", "taxiway", spokenTaxiway(taxiway))
	default:
		return line("off_route_on", "taxiway", spokenTaxiway(taxiway))
	}
}

// because puts a reason after the callsign and before what is said, in both of
// the languages it is said in. No reason leaves the words alone.
func because(callsign string, reason, words contract.Words) contract.Words {
	if reason == nil {
		return words
	}
	return func(language contract.Language) string {
		return strings.Replace(words.In(language), callsign+", ", callsign+", "+reason.In(language)+", ", 1)
	}
}

// gateUnknownWords is a gate or stand the pilot named that the field does not
// publish, said the way the pilot said it.
func gateUnknownWords(said string) contract.Words {
	return line("gate_unknown", "stand", strings.TrimSpace(said))
}

func sayDestinationWords(callsign string) contract.Words {
	return address(callsign, line("say_destination"))
}

func sayPositionWords(callsign string) contract.Words {
	return address(callsign, line("say_position"))
}

func unableWords(callsign string, destination place) contract.Words {
	return address(callsign, line("unable_taxi_to", "place", destination.spoken()))
}

func unableAcknowledgedWords(callsign string) contract.Words {
	return address(callsign, line("roger_intentions"))
}

func nothingIssuedWords(callsign string) contract.Words {
	return address(callsign, line("nothing_issued"))
}

func routeAgainWords(callsign string, route []string, alongRunways ...string) contract.Words {
	return address(callsign, line("route_again", "route", spokenRoute(route, alongRunways...)))
}

func destinationAgainWords(callsign, destination string, runway bool) contract.Words {
	var where = literal(destination)
	if runway {
		where = line("runway", "runway", spokenRunway(destination))
	}
	return address(callsign, line("destination_again", "place", where))
}

// taxiWords is the instruction itself: where to, along what, and where to stop.
func taxiWords(callsign string, destination place, route, alongRunways []string, holdShort string, follow contract.Words) contract.Words {
	words := line("taxi_to", "place", destination.spoken())
	if len(route) > 0 {
		words = line("via", "instruction", words, "route", spokenRoute(route, alongRunways...))
	}
	// After the route and before the hold short, which is the order the
	// instruction is flown in: this is the way, that is who is in front of you,
	// and this is where you stop regardless.
	parts := []contract.Words{words, follow}
	if holdShort != "" {
		parts = append(parts, line("hold_short", "runway", spokenRunway(holdShort)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// continueTaxiWords picks a taxi up after Tower has put the aircraft across a
// runway.
//
// "Continue taxi" and not "taxi to", because the pilot already has this
// instruction and read it back: what changed is that a runway is behind them
// and the next stop may be a different one. Saying "taxi to" again would be a
// second instruction to somebody who is following the first.
func continueTaxiWords(callsign string, instruction TaxiInstruction, holdShort string) contract.Words {
	destination := place{Label: instruction.Destination, Runway: instruction.DestinationRunway, At: instruction.Intersection}
	parts := []contract.Words{line("continue_taxi_to", "place", destination.spoken())}
	if holdShort != "" {
		parts = append(parts, line("hold_short", "runway", spokenRunway(holdShort)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

func correctionWords(callsign string, instruction contract.Words) contract.Words {
	// The correction is the whole instruction again. A pilot who read back the
	// wrong hold short needs the instruction, not an argument about which part
	// of it they got wrong.
	return address(callsign, line("negative", "instruction", contract.Unaddressed(callsign, instruction)))
}

func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}

func verifyReadbackWords(callsign string, instruction contract.Words) contract.Words {
	return address(callsign, line("verify_taxi", "instruction", contract.Unaddressed(callsign, instruction)))
}

// holdForTrafficWords stops an aircraft that asked to taxi somewhere Ground
// cannot yet send it.
//
// "Hold position" and a traffic advisory. The aircraft is stopped, it is told
// why, and it is told again when the pavement is free.
//
// This is for traffic Ground cannot account for or cannot send anybody past:
// something it cannot name, something too old to place, something that is not
// an aeroplane, and an aircraft coming the other way down the same pavement.
// An aircraft going the same way is a queue and gets followWords instead —
// FAA 3-7-1 issues a taxi instruction with FOLLOW, and an earlier version of
// this comment had it that a follow was a forbidden conditional clearance.
// What 3-7-2 forbids is conditional *runway* authority — "cross behind the
// landing 737" — and nothing here issues any.
//
// Where the pavement has no name a pilot would recognise, the advisory is
// dropped rather than invented: an instruction to hold is complete on its own,
// and "traffic on" followed by a node identifier is worse than silence.
//
// The place is said the way the taxi instruction says it: V is Victor. At Hanoi
// the hold went out as "traffic on V", which a pilot hears as a letter rather
// than a taxiway (G66).
func holdForTrafficWords(callsign, where string) contract.Words {
	if where == "" {
		return func(language contract.Language) string {
			return callsign + ", " + line("hold_position_traffic").In(language)
		}
	}
	return func(language contract.Language) string {
		return callsign + ", " + line("hold_position_traffic_on", "taxiway", spokenTaxiway(where)).In(language)
	}
}

// followWords names the aircraft in front, for a taxi instruction issued behind
// one (FAA 3-7-1).
//
// It is a description and never an identity to act on: the pilot is being told
// what to look for out of the window. The type is preferred over the callsign
// because that is what a pilot can see — an A320 is an A320 from behind, and
// its callsign is painted nowhere the aircraft following it can read.
//
// A target this console can name neither way produces no follow at all. "Follow
// the traffic" with nothing to identify it is an instruction a pilot cannot
// carry out, and the hold it would replace is the safe answer.
func followWords(track contract.Track) (contract.Words, bool) {
	if described := strings.TrimSpace(track.AircraftType); described != "" {
		return line("follow_the", "traffic", described), true
	}
	if described := strings.TrimSpace(track.Callsign); described != "" {
		return line("follow", "traffic", described), true
	}
	return nil, false
}

// giveWayWords is the order at a join: the aircraft that took it first goes
// first, described the way a leader to follow is.
func giveWayWords(track contract.Track) (contract.Words, bool) {
	if described := strings.TrimSpace(track.AircraftType); described != "" {
		return line("give_way_the", "traffic", described), true
	}
	if described := strings.TrimSpace(track.Callsign); described != "" {
		return line("give_way", "traffic", described), true
	}
	return nil, false
}

func holdShortWords(callsign, runway string) contract.Words {
	return address(callsign, line("hold_short_sentence", "runway", spokenRunway(runway)))
}

// rogerWords acknowledges something Ground has heard and is not acting on.
func rogerWords(callsign string) contract.Words {
	return address(callsign, line("roger"))
}

// holdPositionWords is the only thing Ground shouts. An aircraft that is on a
// runway it was told to hold short of gets the shortest sentence that stops it.
func holdPositionWords(callsign, runway string) contract.Words {
	return address(callsign, line("hold_position_hold_short", "runway", spokenRunway(runway)))
}

func progressiveWords(callsign, taxiway, next string) contract.Words {
	parts := []contract.Words{line("continue_on", "taxiway", spokenTaxiway(taxiway))}
	if next != "" {
		parts = append(parts, line("then", "taxiway", spokenTaxiway(next)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

func progressiveArrivalWords(callsign, taxiway string, destination place) contract.Words {
	return address(callsign, line("continue_on_to", "taxiway", spokenTaxiway(taxiway), "place", destination.spoken()))
}

// contactDeliveryWords sends a pilot to the position that issues clearances.
// The channel is left out where the field publishes several and nothing says
// which, as a handoff to Tower does.
func contactDeliveryWords(callsign string, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 && channel == own {
		return remainWords(callsign)
	}
	return address(callsign, then(joined(" ", line("contact_delivery"), frequencyOr(channel, standard)), "."))
}

// contactTowerWords hands the aircraft to Tower, on the channel the field
// publishes for it when the field publishes exactly one. A field working
// several Tower positions gets the role and no number: "contact Tower" is
// something a pilot with the chart can act on, and the wrong number is not.
func contactTowerWords(callsign string, channel, own contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 && channel == own {
		return remainWords(callsign)
	}
	return address(callsign, then(joined(" ", line("contact_tower"), frequencyOr(channel, standard)), "."))
}

// frequencyOr is a channel said, or nothing where there is none.
func frequencyOr(channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel == 0 {
		return nil
	}
	return frequency(channel, standard)
}

// The two sentences for a transmission this controller heard and could not
// place. Neither is "say again", which is the point: the words arrived.

// sayYourRequestWords is the floor — what a pilot gets when this console does
// not know what they wanted, and when there was nothing to be asked about. It
// asks for the request rather than for the words, because the words were
// heard.
func sayYourRequestWords(callsign string) contract.Words {
	return address(callsign, line("say_request"))
}

// notMyFactWords answers a request this position understood and holds nothing
// for. It names nobody else: this is for a question no position in this console
// can answer, and sending a pilot to Tower for it would be sending them to
// somebody with no more of an answer.
func notMyFactWords(callsign string) contract.Words {
	return address(callsign, line("no_information"))
}

// remainWords keeps the pilot where they are when the next position is on this
// frequency, because one controller works both (FAA JO 7110.65 2-1-17). At a
// field that publishes no Ground, Ground is the tower's own channel, and
// "contact Tower one one eight point four" to a pilot already on 118.4 would
// send them nowhere.
func remainWords(callsign string) contract.Words {
	return address(callsign, line("remain_this_frequency"))
}
