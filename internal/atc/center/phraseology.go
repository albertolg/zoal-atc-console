package center

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Center actually says.

// flightLevelFloorFt is where an altitude is said as a flight level.
const flightLevelFloorFt = 18000

// spokenAltitude is a level as an enroute controller says it: a flight level
// above the transition altitude, and feet below it. Center works above most
// fields' transition altitudes and holds no field's published one, so the
// altitude a pilot is at decides which it is: eighteen thousand is where the
// levels start in the airspace this console's data describes.
func spokenAltitude(feet int) contract.Words {
	if feet >= flightLevelFloorFt {
		return line("flight_level", "digits", digits(fmt.Sprintf("%03d", feet/100)))
	}
	return spokenThousands(feet)
}

// spokenThousands is feet said in thousands and hundreds, or digit by digit
// where it has neither.
func spokenThousands(feet int) contract.Words {
	return contract.SaidThousands(feet,
		func(count contract.Words) contract.Words { return line("thousands", "digits", count) },
		func(count int) contract.Words { return line("hundreds_" + strconv.Itoa(count)) })
}

func spokenDistance(miles float64) contract.Words {
	rounded := max(int(miles+0.5), 1)
	return digits(strconv.Itoa(rounded))
}

// spokenMiles is a distance with its unit on it: "one mile", "two miles".
func spokenMiles(miles float64) contract.Words {
	if miles < 1.5 {
		return line("mile", "distance", spokenDistance(miles))
	}
	return line("miles", "distance", spokenDistance(miles))
}

// spokenCompass is a compass point as it is said: "northeast".
func spokenCompass(point string) contract.Words {
	if point == "" {
		return literal("")
	}
	return line("compass_" + point)
}

// sectorWords are the words a field adds to a position's name to say which part
// of its airspace that position works. They are the facility's own bookkeeping
// and never part of what a pilot calls it.
var sectorWords = map[string]bool{
	"north": true, "south": true, "east": true, "west": true,
	"low": true, "high": true, "inner": true, "outer": true,
	"upper": true, "lower": true, "final": true,
}

// placeless reports a published name that says what kind of position it is and
// which sector, and nowhere: CYVR publishes 133.1 as "Arrival Low Inner".
func placeless(name string) bool {
	words := strings.Fields(strings.ToLower(name))
	if len(words) == 0 {
		return false
	}
	for _, word := range words {
		if _, position := contract.PositionWord(word); position {
			continue
		}
		if sectorWords[word] {
			continue
		}
		if _, err := strconv.Atoi(word); err == nil {
			continue
		}
		return false
	}
	return true
}

// cityName is a placeless position's name as a pilot calls it: the city its
// field publishes, then the kind of position the name says — "Vancouver
// Arrival" for "Arrival Low Inner". Empty where the name already says where,
// or there is no city to say.
func cityName(name, city string) string {
	city = strings.TrimSpace(city)
	if city == "" || !placeless(name) {
		return ""
	}
	for word := range strings.FieldsSeq(strings.ToLower(name)) {
		if spoken, ok := contract.PositionWord(word); ok {
			return city + " " + spoken
		}
	}
	return ""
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
	case contract.RoleOceanic:
		return "Oceanic"
	case contract.RoleTower:
		return "Tower"
	default:
		return ""
	}
}

func radioCheckWords(callsign string) contract.Words {
	return address(callsign, line("readability_five"))
}
func sayAgainWords(callsign string) contract.Words { return address(callsign, line("say_again")) }
func rogerWords(callsign string) contract.Words    { return address(callsign, line("roger")) }

// readbackCorrectWords answers a pilot repeating a readback already accepted,
// who is asking whether it was heard.
func readbackCorrectWords(callsign string) contract.Words {
	return address(callsign, line("readback_correct"))
}
func radarContactWords(callsign string, standard contract.Standard) contract.Words {
	// "Radar contact" is the FAA's (5-3-3); ICAO and the UK say "identified".
	if standard.ICAOFamily() {
		return address(callsign, line("identified_sentence"))
	}
	return address(callsign, line("radar_contact_sentence"))
}
func sayAltitudeWords(callsign string) contract.Words {
	return address(callsign, line("say_requested_altitude"))
}

// expectDescentWords tells a pilot how far until the descent they asked for,
// in the nearest five miles above it, which is the precision a controller
// plans in and a pilot can do something with.
func expectDescentWords(callsign string, miles float64) contract.Words {
	rounded := float64(int((miles+4.999)/5) * 5)
	return address(callsign, line("expect_descent_in", "distance", spokenDistance(max(rounded, 5))))
}

// climbWords and descendWords are the same assignment said the way the aircraft
// will fly it, which is what a pilot reads back.
func altitudeWords(callsign string, feet int, climbing bool, standard contract.Standard) contract.Words {
	verb := verbDescend
	if climbing {
		verb = verbClimb
	}
	return address(callsign, then(assignWords(verb, feet, standard), "."))
}

// crossingWords is a descent as a crossing restriction: "cross PAITN at and
// maintain one zero thousand" (FAA JO 7110.65 4-5-7c).
func crossingWords(callsign, fix string, feet int, standard contract.Standard) contract.Words {
	// ICAO's form is a descent with the point to be level by (Doc 4444,
	// "descend to reach (level) by (significant point)"); the UK says the level
	// without "to" and the point to be level by. Neither has the FAA's
	// "at and maintain".
	switch standard {
	case contract.StandardICAO:
		return address(callsign, then(line("descend_to_reach", "level", levelWords(feet, standard), "fix", spokenFix(fix)), "."))
	case contract.StandardUK:
		return address(callsign, then(line("to_be_level_by",
			"instruction", assignWords(verbDescend, feet, standard), "fix", spokenFix(fix)), "."))
	}
	return address(callsign, then(line("cross_at_and_maintain", "fix", spokenFix(fix), "level", spokenAltitude(feet)), "."))
}

// nearestLevelWords assigns a level and, where it is not the one asked for,
// says why and what to expect: "unable flight level three six zero, wrong
// direction altitude, climb and maintain flight level three five zero", and
// "climb and maintain flight level two three zero, expect higher from Toronto
// Center" (FAA JO 7110.65 4-3-2e, C87). With neither it is the plain
// assignment.
func nearestLevelWords(callsign string, why contract.Words, feet int, climbing bool, expectFrom string, standard contract.Standard) contract.Words {
	verb := verbDescend
	if climbing {
		verb = verbClimb
	}
	parts := []contract.Words{why, assignWords(verb, feet, standard)}
	if expectFrom != "" {
		if climbing {
			parts = append(parts, line("expect_higher_from", "position", expectFrom))
		} else {
			parts = append(parts, line("expect_lower_from", "position", expectFrom))
		}
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// unableAltitudeWords refuses a level and says why, because a refusal with no
// reason is one the pilot cannot plan around.
func unableAltitudeWords(callsign string, reason contract.Words, next string) contract.Words {
	words := line("unable")
	if reason != nil {
		words = line("unable_reason", "reason", reason)
	}
	if next != "" {
		words = joined(", ", words, line("expect_it_from", "position", next))
	}
	return address(callsign, then(words, "."))
}

func trafficWords(callsign string, where relative, track contract.Track) contract.Words {
	return address(callsign, then(joined(", ", trafficParts(where, track)...), "."))
}

// trafficParts is traffic as it is called: where it is, its level and its type.
func trafficParts(where relative, track contract.Track) []contract.Words {
	parts := []contract.Words{line("traffic", "clock", clockWords(where.clock),
		"distance", spokenMiles(where.distanceNM))}
	if track.AltitudeFtMSL > 0 {
		parts = append(parts, spokenAltitude(int(track.AltitudeFtMSL/100)*100))
	} else {
		parts = append(parts, line("altitude_unknown"))
	}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	return parts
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

// arrivalWords clears an aircraft for the arrival it filed.
//
// The procedure and nothing else. "Cleared via the TICAT ONE arrival" is the
// whole instruction: the track and the altitudes are printed on the chart the
// pilot already has, and an enroute controller reading them out would be
// reciting a plate at somebody holding it.
func arrivalWords(callsign, procedure string) contract.Words {
	return address(callsign, then(line("cleared_via_arrival", "procedure", spokenProcedure(procedure)), "."))
}

// amendedArrivalWords is an arrival other than the one filed, said with the
// runway it serves so the pilot can brief the change: "cleared via the AKDK two
// echo arrival, landing south".
func amendedArrivalWords(callsign, procedure string, field contract.Airport, runway string) contract.Words {
	return address(callsign, then(joined(", ",
		line("cleared_via_arrival", "procedure", spokenProcedure(procedure)), landingFor(field, runway)), "."))
}

// landingFor is the runway an arrival ends at, as a pilot is told it: the
// direction of landing, or the runway itself in Canada and where there is no
// direction to say.
func landingFor(field contract.Airport, runway string) contract.Words {
	if direction := landingDirection(runway); direction != "" && field.Standard() != contract.StandardCanada {
		return line("landing_direction", "direction", spokenCompass(direction))
	}
	return line("expect_runway", "runway", spokenRunway(runway))
}

// spokenProcedure is a procedure identifier said the way it is named: the
// revision number on the end is a number and the rest is a word. "TICAT1" is
// "TICAT one", never "tango india charlie alpha tango one".
func spokenProcedure(ident string) contract.Words {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	cut := len(ident)
	for cut > 0 && ident[cut-1] >= '0' && ident[cut-1] <= '9' {
		cut--
	}
	if cut == 0 || cut == len(ident) {
		return literal(ident)
	}
	return joined(" ", literal(ident[:cut]), digits(ident[cut:]))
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

func remainThisFrequencyWords(callsign string) contract.Words {
	return address(callsign, line("remain_this_frequency"))
}

// together is one transmission said from parts that were each written to stand
// alone (contract.Together).
var together = contract.Together

// unableTrafficWords refuses a level because of traffic and gives the nearest
// one that keeps the aircraft separated, with the expectation of the rest when
// the traffic is clear. A level of zero is no change at all.
func unableTrafficWords(callsign string, wantedFt, givenFt int, climbing bool, standard contract.Standard) contract.Words {
	return unableForNowWords(heldByTraffic, callsign, wantedFt, givenFt, climbing, standard)
}

// unableForNowWords is the same for whatever holds the level: high ground is
// passed as traffic is, and the pilot is told which of the two it is.
func unableForNowWords(held heldBy, callsign string, wantedFt, givenFt int, climbing bool, standard contract.Standard) contract.Words {
	parts := []contract.Words{line("unable_due_"+string(held), "level", spokenAltitude(wantedFt))}
	if givenFt > 0 {
		verb := verbDescend
		if climbing {
			verb = verbClimb
		}
		parts = append(parts, assignWords(verb, givenFt, standard))
	}
	if climbing {
		parts = append(parts, line("expect_higher"))
	} else {
		parts = append(parts, line("expect_lower"))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// partWayWords is a level short of the one the aircraft is owed, with the
// expectation of the rest.
func partWayWords(callsign string, givenFt int, climbing bool, standard contract.Standard) contract.Words {
	expect := line("expect_lower")
	if climbing {
		expect = line("expect_higher")
	}
	return together(callsign, altitudeWords(callsign, givenFt, climbing, standard), expect)
}

// safetyAlertWords is FAA JO 7110.65 2-1-6's traffic alert: where the traffic
// is, and what the pilot is advised to do about it, at once.
func safetyAlertWords(callsign string, where relative, track contract.Track, resolutionFt int, verb levelVerb, standard contract.Standard) contract.Words {
	parts := []contract.Words{line("traffic_alert",
		"clock", clockWords(where.clock),
		"distance", spokenMiles(where.distanceNM)),
		spokenAltitude(int(track.AltitudeFtMSL/100) * 100)}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	if resolutionFt > 0 {
		parts = append(parts, line("advise_immediately", "instruction", assignWords(verb, resolutionFt, standard)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// unableLowerWords is a descent refused because of traffic or high ground, with
// the altitude to keep.
func unableLowerWords(held heldBy, callsign string, feet int, standard contract.Standard) contract.Words {
	return address(callsign, then(line("unable_lower_due_"+string(held),
		"instruction", assignWords(verbMaintain, feet, standard)), "."))
}

// levelVerb is what an assignment asks of the aircraft.
type levelVerb int

const (
	verbClimb levelVerb = iota
	verbDescend
	verbMaintain
)

// levelWords is a level as this position's state says it where it is not a
// flight level: bare in North America, with its unit under ICAO ("one two
// thousand feet") and named as an altitude in the UK ("altitude six thousand
// feet", CAP 413). A flight level is said the same way everywhere.
func levelWords(feet int, standard contract.Standard) contract.Words {
	level := spokenAltitude(feet)
	if feet >= flightLevelFloorFt {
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

// assignWords is a level assignment as this position's state says it
// (docs/national-standards.md, NAT-C2): "climb and maintain" in North America,
// "climb to" under ICAO (Doc 4444), and in the UK "climb" with no "to" before a
// flight level, because "to" is "two" on a radio (CAP 413).
func assignWords(verb levelVerb, feet int, standard contract.Standard) contract.Words {
	level := levelWords(feet, standard)
	flightLevel := feet >= flightLevelFloorFt
	if verb == verbMaintain {
		return line("maintain", "level", level)
	}
	word := "climb"
	if verb == verbDescend {
		word = "descend"
	}
	switch standard {
	case contract.StandardICAO, contract.StandardUK:
		if standard == contract.StandardUK && flightLevel {
			return line(word+"_bare", "level", level)
		}
		return line(word+"_to", "level", level)
	}
	return line(word+"_maintain", "level", level)
}

// clockWords is a clock position as a controller says it: "twelve o'clock",
// never "one two o'clock" (FAA JO 7110.65 2-1-21).
func clockWords(clock int) contract.Words {
	return line("clock_" + strconv.Itoa(clock))
}
