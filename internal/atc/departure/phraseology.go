package departure

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Departure actually says.
//
// Every value spoken on the radio is built here, from facts the deterministic
// policy already validated. Radar identification and traffic advisories follow
// FAA JO 7110.65 5-3-3 and 2-1-21: "RADAR CONTACT (position if required)" and
// "TRAFFIC, (clock position) O'CLOCK, (distance) MILES, (altitude)".

// spokenAltitude is an assigned altitude as a controller says it: a flight
// level above the field's published transition altitude, and feet below it.
func spokenAltitude(feet int, flightLevel bool) contract.Words {
	if flightLevel {
		return line("flight_level", "digits", digits(fmt.Sprintf("%03d", feet/100)))
	}
	return contract.SaidThousands(feet,
		func(count contract.Words) contract.Words { return line("thousands", "digits", count) },
		func(count int) contract.Words { return line("hundreds_" + strconv.Itoa(count)) })
}

// spokenDistance is a distance in miles, said as a number rather than digit by
// digit: "three miles", "one five miles".
func spokenDistance(miles float64) contract.Words {
	return digits(strconv.Itoa(roundedMiles(miles)))
}

// spokenMiles is a distance with its unit on it, singular where it has to be.
//
// "One miles southeast of the field" is the console showing that it built the
// sentence out of parts. A controller says one mile.
func spokenMiles(miles float64) contract.Words {
	if rounded := roundedMiles(miles); rounded == 1 {
		return line("mile", "distance", digits(strconv.Itoa(rounded)))
	}
	return line("miles", "distance", spokenDistance(miles))
}

// roundedMiles is a distance to the nearest whole mile, and never none: a
// target half a mile away is a mile away, not zero miles away.
func roundedMiles(miles float64) int {
	rounded := max(int(miles+0.5), 1)
	return rounded
}

// spokenCompass is a compass point as it is said: "northeast".
func spokenCompass(point string) contract.Words {
	if point == "" {
		return literal("")
	}
	return line("compass_" + point)
}

// spokenDirection is a turn's direction as it is said: "left" or "right".
func spokenDirection(right bool) contract.Words {
	if right {
		return line("direction_right")
	}
	return line("direction_left")
}

// spokenPosition is the name a position is called on the radio
// (contract.StationView.SpokenName).
func spokenPosition(station contract.StationView) string {
	return station.SpokenName(roleWord(station.Role))
}

func roleWord(role contract.Role) string {
	switch role {
	case contract.RoleCenter:
		return "Center"
	case contract.RoleApproach:
		return "Approach"
	case contract.RoleDeparture:
		return "Departure"
	case contract.RoleTower:
		return "Tower"
	case contract.RoleGround:
		return "Ground"
	default:
		return ""
	}
}

func radioCheckWords(callsign string) contract.Words {
	return address(callsign, line("readability_five"))
}
func sayAgainWords(callsign string) contract.Words { return address(callsign, line("say_again")) }
func standByWords(callsign string) contract.Words  { return address(callsign, line("stand_by")) }
func rogerWords(callsign string) contract.Words    { return address(callsign, line("roger")) }

// readbackCorrectWords answers a pilot repeating a readback already accepted,
// who is asking whether it was heard.
func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}
func sayPositionWords(callsign string, standard contract.Standard) contract.Words {
	if standard.ICAOFamily() {
		return address(callsign, line("not_identified_say_position"))
	}
	return address(callsign, line("radar_not_established"))
}
func sayAltitudeWords(callsign string) contract.Words {
	return address(callsign, line("say_requested_altitude"))
}

// radarContactWords is identification, with the position that makes it mean
// something to the pilot.
func radarContactWords(callsign string, where relative, field string, standard contract.Standard) contract.Words {
	// "Radar contact" is the FAA's (5-3-3); ICAO and the UK say "identified".
	words := line("radar_contact")
	if standard.ICAOFamily() {
		words = line("identified")
	}
	if field != "" {
		words = joined(", ", words, line("position_of",
			"distance", spokenMiles(where.DistanceNM), "direction", spokenCompass(where.Bearing), "place", field))
	}
	return address(callsign, then(words, "."))
}

func climbWords(callsign string, feet int, field contract.Airport) contract.Words {
	return address(callsign, then(assignWords(verbClimb, feet, field), "."))
}

// verifyAssignedAltitudeWords asks about an aircraft above the level this
// position assigned it.
//
// It names the assignment and not only the readout, because the assignment is
// the half the pilot may have lost: an aeroplane four thousand feet above its
// clearance is one where somebody has the wrong number written down, and
// saying which number this position holds is what resolves it. What is showing
// is said too, so the pilot can tell at once whether the disagreement is about
// the altimeter or about the clearance.
//
// It asks and never instructs. This position does not know why the aircraft is
// where it is — a higher clearance from somebody else, a misread readback, a
// levelling error — and "descend and maintain" issued on a guess would be this
// controller inventing an amendment to a clearance it cannot see.
func verifyAssignedAltitudeWords(callsign string, assignedFt, observedFt int, flightLevel bool) contract.Words {
	return address(callsign, line("verify_assigned_altitude",
		"level", spokenAltitude(assignedFt, flightLevel),
		"showing", spokenAltitude(roundAltitude(observedFt), flightLevel)))
}

// roundAltitude is the readout said the way a controller says it, to the
// hundred. The extra digits are the simulator's and mean nothing on a radio.
func roundAltitude(feet int) int {
	return int(math.Round(float64(feet)/100) * 100)
}

// climbExpectWords gives the part of a climb this position owns and says who
// gives the rest: "climb and maintain one two thousand, expect higher from
// Atlanta Center."
func climbExpectWords(callsign string, feet int, field contract.Airport, next string) contract.Words {
	words := assignWords(verbClimb, feet, field)
	if next != "" {
		words = joined(", ", words, line("expect_higher_from", "position", next))
	}
	return address(callsign, then(words, "."))
}

// unableClimbWords refuses a climb into airspace this controller does not own,
// and says who to ask instead when there is somebody to name.
func unableClimbWords(callsign string, next string) contract.Words {
	words := line("unable_higher")
	if next != "" {
		words = joined(", ", words, line("expect_higher_from", "position", next))
	}
	return address(callsign, then(words, "."))
}

// trafficWords is the advisory itself: where to look, how far, and how high.
func trafficWords(callsign string, where relative, track contract.Track) contract.Words {
	parts := []contract.Words{line("traffic",
		"clock", clockWords(where.Clock), "distance", spokenMiles(where.DistanceNM))}
	switch {
	case track.OnGround:
		parts = append(parts, line("on_the_ground"))
	case track.AltitudeFtMSL > 0:
		parts = append(parts, spokenAltitude(int(track.AltitudeFtMSL/100)*100, false))
	default:
		// A target with no height is a target with no height. Saying one would
		// be inventing the number the pilot looks up or down for.
		parts = append(parts, line("altitude_unknown"))
	}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// vectorWords turns an aircraft on course.
//
// "Fly heading" and three digits, which is how a heading is said (FAA JO
// 7110.65 5-6-2), and then what the heading is for. 5-6-2 wants the reason
// given where there is one, and here there always is: this console assigns no
// vector it cannot name a destination for, so "vectors to TUKIR" is both the
// reason and the whole of this controller's justification for the turn. A crew
// told only a heading has to guess whether they are being sequenced, moved off
// traffic, or put on course, and those want different things of them.
func vectorWords(callsign string, headingDeg int, toward string) contract.Words {
	words := line("fly_heading", "heading", spokenHeading(headingDeg))
	if toward = strings.TrimSpace(toward); toward != "" {
		words = joined(", ", words, line("vectors_to", "fix", spokenFix(toward)))
	}
	return address(callsign, then(words, "."))
}

// spokenFix is a point said the way a controller says it.
//
// A five-letter waypoint is a word and is pronounced as one: TUKIR is "TUKIR",
// not "tango uniform kilo india romeo". A two- or three-letter navaid is not a
// word and is spelled out in the phonetic alphabet, which is how "YOW" is said
// and how a pilot expects to hear it, in every language.
func spokenFix(ident string) string {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	if len(ident) > 3 {
		return ident
	}
	var letters []string
	for _, char := range ident {
		word := contract.LetterWord(char)
		switch {
		case char == 'X':
			word = "X-ray"
		case word == "":
			word = string(char)
		}
		letters = append(letters, word)
	}
	return strings.Join(letters, " ")
}

// spokenHeading is a heading said the way it is flown: three digits, each one
// on its own, and never a number.
func spokenHeading(headingDeg int) contract.Words {
	return digits(fmt.Sprintf("%03d", headingDeg))
}

func resumeNavigationWords(callsign string) contract.Words {
	return address(callsign, line("resume_own_navigation"))
}

// unableVectorWords is what a controller says when it cannot work out where the
// aircraft is going. It does not offer a heading anyway.
func unableVectorWords(callsign string) contract.Words {
	return address(callsign, line("unable_vectors"))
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

// together is one transmission said from parts that were each written to stand
// alone (contract.Together).
var together = contract.Together

// directWords ends a vector: "proceed direct SELES, resume own navigation", or
// "proceed direct VIVET, resume the DEDKI five departure" where the fix is on a
// published departure the aircraft goes back to flying.
func directWords(callsign, fix, procedure string) contract.Words {
	words := line("proceed_direct", "fix", spokenFix(fix))
	if procedure = strings.TrimSpace(procedure); procedure != "" {
		return address(callsign, then(joined(", ", words,
			line("resume_departure", "procedure", spokenProcedure(procedure))), "."))
	}
	return address(callsign, then(joined(", ", words, line("resume_own_navigation_clause")), "."))
}

// spokenProcedure says a procedure's name the way a controller does: the
// revision number on the end is a word — "DEDKI five", not "DEDKI 5".
func spokenProcedure(ident string) contract.Words {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	cut := len(ident)
	for cut > 0 && ident[cut-1] >= '0' && ident[cut-1] <= '9' {
		cut--
	}
	name, revision := ident[:cut], ident[cut:]
	if name == "" || revision == "" {
		return literal(ident)
	}
	return joined(" ", literal(name), digits(revision))
}

// levelVerb is what an assignment asks of the aircraft.
type levelVerb int

const (
	verbClimb levelVerb = iota
	verbDescend
	verbMaintain
)

func (v levelVerb) key() string {
	switch v {
	case verbClimb:
		return "climb"
	case verbDescend:
		return "descend"
	case verbMaintain:
		// Said below, and for anything else.
	}
	return "maintain"
}

// assignWords is a level assignment said the way this field's state says it
// (docs/national-standards.md, NAT-P2).
//
// North America climbs "and maintains": "climb and maintain one two thousand".
// ICAO climbs to a level, and an altitude carries its unit: "climb to flight
// level one two zero", "descend to five thousand feet" (Doc 4444). The UK drops
// "to" before a flight level, because "to" is "two" on a radio, and names an
// altitude as one: "climb flight level eight zero", "descend to altitude three
// thousand feet" (CAP 413). Above the field's transition altitude it is a
// flight level everywhere.
func assignWords(verb levelVerb, feet int, field contract.Airport) contract.Words {
	flightLevel := field.FlightLevel(float64(feet))
	level := spokenAltitude(feet, flightLevel)
	switch field.Standard() {
	case contract.StandardICAO:
		if !flightLevel {
			level = line("level_feet", "level", level)
		}
		if verb == verbMaintain {
			return line("maintain", "level", level)
		}
		return line(verb.key()+"_to", "level", level)
	case contract.StandardUK:
		if verb == verbMaintain {
			if !flightLevel {
				level = line("level_altitude_feet", "level", level)
			}
			return line("maintain", "level", level)
		}
		if !flightLevel {
			return line(verb.key()+"_to", "level", line("level_altitude_feet", "level", level))
		}
		return line(verb.key()+"_bare", "level", level)
	}
	if verb == verbMaintain {
		return line("maintain", "level", level)
	}
	return line(verb.key()+"_maintain", "level", level)
}

// unableTurnTrafficWords refuses a turn that would take the aircraft into
// traffic, and keeps it on what it is flying.
func unableTurnTrafficWords(callsign string) contract.Words {
	return address(callsign, line("unable_turn_traffic"))
}

// clockWords is a clock position as a controller says it: "twelve o'clock",
// never "one two o'clock" (FAA JO 7110.65 2-1-21).
func clockWords(clock int) contract.Words {
	return line("clock_" + strconv.Itoa(clock))
}
