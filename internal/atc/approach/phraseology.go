package approach

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The words Approach actually says.
//
// The clearance follows FAA JO 7110.65 7-4-3: "(call sign) CLEARED VISUAL
// APPROACH RUNWAY (number)", with "WEATHER NOT AVAILABLE" where that is what
// the console has. Traffic advisories follow 2-1-21. The sentences are in
// messages/, one file per language; what is built here is contract.Words.

func spokenRunway(ident string) contract.Words {
	return contract.SaidRunway(ident, line("runway_left"), line("runway_right"), line("runway_center"))
}

// spokenThousands is a number said in thousands and hundreds, "two thousand
// five hundred", or digit by digit where it has neither.
func spokenThousands(value int) contract.Words {
	return contract.SaidThousands(value,
		func(count contract.Words) contract.Words { return line("thousands", "digits", count) },
		func(count int) contract.Words { return line("hundreds_" + strconv.Itoa(count)) })
}

func spokenAltitude(feet int) contract.Words { return spokenThousands(feet) }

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

func radioCheckWords(callsign string) contract.Words {
	return address(callsign, line("readability_five"))
}
func sayAgainWords(callsign string) contract.Words { return address(callsign, line("say_again")) }
func rogerWords(callsign string) contract.Words    { return address(callsign, line("roger")) }

// runwayChangeWords tells an arrival the field has turned round, and what to
// expect now.
func runwayChangeWords(callsign string, expect contract.Words) contract.Words {
	return joined(" ", address(callsign, line("runway_change")), expect)
}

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
func sayRunwayWords(callsign string) contract.Words {
	return address(callsign, line("say_landing_runway"))
}

// radarContactWords is identification, said with the position it rests on.
func radarContactWords(callsign string, where relative, field string, standard contract.Standard) contract.Words {
	return radarContactWithAltimeter(callsign, where, field, standard, nil)
}

// radarContactWithAltimeter is identification with the field's altimeter after
// it, the way the FAA and Canada give it on initial contact (2-7-1, 4-7-10).
func radarContactWithAltimeter(callsign string, where relative, field string, standard contract.Standard,
	altimeter contract.Words) contract.Words {
	// "Radar contact" is the FAA's (5-3-3); ICAO and the UK say "identified".
	words := line("radar_contact")
	if standard.ICAOFamily() {
		words = line("identified")
	}
	if field != "" {
		words = joined(", ", words, line("miles_of",
			"distance", spokenMiles(where.DistanceNM),
			"direction", spokenCompass(where.Bearing), "place", field))
	}
	if altimeter != nil {
		words = joined(", ", words, altimeter)
	}
	return address(callsign, then(words, "."))
}

// reportFieldWords is the instruction that leads to the only approach this
// console can clear: 7-4-3 needs the pilot to have the airport in sight, and
// they have to be asked before they can say so.
func reportFieldWords(callsign, field string) contract.Words {
	if field == "" {
		return address(callsign, line("report_field"))
	}
	return address(callsign, line("report_named_field", "place", field))
}

func standByWords(callsign string) contract.Words { return address(callsign, line("stand_by")) }

// approachRunway is "ILS runway two seven approach".
func approachRunway(kind, runway string) contract.Words {
	return line("approach_runway", "approach", kind, "runway", spokenRunway(runway))
}

// instrumentApproachWords is the clearance for a procedure the field actually
// publishes: the kind, the runway, and the word that makes it a clearance.
func instrumentApproachWords(callsign string, procedure contract.Procedure, runway string) contract.Words {
	kind := procedure.SpokenName()
	if kind == "" {
		// A type this console does not recognise is still a published approach,
		// and the identifier is what a pilot has on the plate in front of them.
		kind = procedure.Ident
	}
	return address(callsign, then(line("cleared_approach", "approach", approachRunway(kind, runway)), "."))
}

// noApproachWords is a runway with no published instrument approach at all.
func noApproachWords(callsign, runway, field string) contract.Words {
	if field != "" {
		return address(callsign, then(line("no_approach_at", "runway", spokenRunway(runway), "place", field), "."))
	}
	return address(callsign, then(line("no_approach", "runway", spokenRunway(runway)), "."))
}

// otherApproachWords refuses the approach they asked for by naming the ones
// they can have. A pilot told only "unable" has to guess what to ask for next.
func otherApproachWords(callsign string, wanted contract.ApproachKind, letter string, published []contract.Procedure, runway string) contract.Words {
	var available []string
	seen := map[string]bool{}
	for _, procedure := range published {
		spoken := procedure.SpokenName()
		if spoken == "" || seen[spoken] {
			continue
		}
		seen[spoken] = true
		available = append(available, spoken)
	}
	words := line("unable_runway", "runway", spokenRunway(runway))
	if spoken := strings.TrimSpace(wanted.Spoken() + " " + letter); spoken != "" {
		words = line("unable_kind_runway", "approach", spoken, "runway", spokenRunway(runway))
	}
	switch len(available) {
	case 0:
	case 1:
		words = joined(", ", words, line("approach_available", "approach", available[0]))
	default:
		words = joined(", ", words, line("approaches_available",
			"approach", strings.Join(available[:len(available)-1], ", "), "last", available[len(available)-1]))
	}
	return address(callsign, then(words, "."))
}

// visualApproachWords is the clearance itself. "Weather not available" is not
// an apology: 7-4-3 allows the visual either with VFR conditions at the field
// or with the pilot told there is no weather for it, and saying which one this
// is keeps the difference on the radio where the pilot can act on it.
func visualApproachWords(callsign, runway string, weatherKnown bool) contract.Words {
	cleared := line("cleared_visual", "runway", spokenRunway(runway))
	if !weatherKnown {
		cleared = joined(", ", line("weather_not_available"), cleared)
	}
	return address(callsign, then(cleared, "."))
}

// followVisualWords is the visual approach behind the arrival ahead the pilot
// reported in sight (FAA JO 7110.65 7-4-3 b): "follow the A320, cleared visual
// approach runway three one left", with "caution wake turbulence" behind a
// heavy or a super (2-1-20).
func followVisualWords(callsign, leaderType, runway string, weatherKnown, wake bool) contract.Words {
	parts := []contract.Words{line("follow_traffic", "type", literal(leaderType))}
	if !weatherKnown {
		parts = append(parts, line("weather_not_available"))
	}
	parts = append(parts, line("cleared_visual", "runway", spokenRunway(runway)))
	if wake {
		parts = append(parts, line("caution_wake"))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// rogerExpectVisualWords acknowledges a field reported too far out to be
// cleared to it yet: "roger, expect visual approach runway three one left".
func rogerExpectVisualWords(callsign, runway string) contract.Words {
	return address(callsign, then(joined(", ", line("roger_clause"),
		line("expect_visual", "runway", spokenRunway(runway))), "."))
}

// leaderWords is the arrival ahead called as the traffic to follow (7-4-3 b):
// "traffic to follow, eleven o'clock, six miles, two thousand five hundred,
// A320, report it in sight."
func leaderWords(callsign string, where relative, track contract.Track) contract.Words {
	parts := trafficParts(where, track)
	parts[0] = line("traffic_to_follow", "clock", clockWords(where.Clock),
		"distance", spokenMiles(where.DistanceNM))
	parts = append(parts, line("report_it_in_sight"))
	return address(callsign, then(joined(", ", parts...), "."))
}

// unableVisualWords refuses the visual and says what the field is reporting,
// because the weather is the whole reason and the pilot is planning around it.
func unableVisualWords(callsign, field string, observation contract.Observation, standard contract.Standard) contract.Words {
	words := line("unable_visual")
	if field != "" {
		words = joined(", ", words, literal(field))
	}
	if ceiling := observation.CeilingFtAGL(); ceiling > 0 {
		words = joined(" ", words, line("ceiling", "level", spokenAltitude(ceiling)))
	}
	if observation.VisibilityMeters > 0 {
		words = joined(", ", words, line("visibility", "distance", spokenVisibility(observation.VisibilityMeters, standard)))
	}
	return address(callsign, then(words, "."))
}

// spokenVisibility is said in statute miles, which is the unit a ceiling and
// visibility report is judged in here.
func spokenVisibility(meters int, standard contract.Standard) contract.Words {
	if standard.ICAOFamily() {
		// ICAO reports visibility in metres below five kilometres and in
		// kilometres above it, as the METAR it came from does.
		if meters < 5000 {
			rounded := max((meters+50)/100*100, 100)
			return line("metres", "distance", spokenMetres(rounded))
		}
		return line("kilometres", "distance", spokenDistance(float64(min(meters, 10000))/1000))
	}
	miles := float64(meters) / 1609.344
	if miles < 1 {
		return line("less_than_a_mile")
	}
	return line("statute_miles", "distance", spokenDistance(miles))
}

// spokenMetres is a whole number of metres as a visibility is said: "eight
// hundred", "one thousand five hundred". Under a hundred it says nothing.
func spokenMetres(meters int) contract.Words {
	if meters < 100 {
		return literal("")
	}
	return spokenThousands(meters)
}

func unableLowerWords(callsign string, reportField bool, field string) contract.Words {
	if reportField {
		if field == "" {
			return address(callsign, line("unable_lower_report_field"))
		}
		return address(callsign, line("unable_lower_report_named", "place", field))
	}
	return address(callsign, line("unable_lower"))
}

func trafficWords(callsign string, where relative, track contract.Track) contract.Words {
	return address(callsign, then(joined(", ", trafficParts(where, track)...), "."))
}

// trafficParts is traffic said: where it is, its altitude and its type.
func trafficParts(where relative, track contract.Track) []contract.Words {
	parts := []contract.Words{line("traffic", "clock", clockWords(where.Clock),
		"distance", spokenMiles(where.DistanceNM))}
	switch {
	case track.OnGround:
		parts = append(parts, line("on_the_ground"))
	case track.AltitudeFtMSL > 0:
		parts = append(parts, spokenAltitude(int(track.AltitudeFtMSL/100)*100))
	default:
		parts = append(parts, line("altitude_unknown"))
	}
	if strings.TrimSpace(track.AircraftType) != "" {
		parts = append(parts, literal(strings.TrimSpace(track.AircraftType)))
	}
	return parts
}

func contactWords(callsign string, position contract.Words, channel contract.FrequencyHz, standard contract.Standard) contract.Words {
	if channel != 0 {
		return address(callsign, line("contact_on", "position", position, "frequency", frequency(channel, standard)))
	}
	return address(callsign, line("contact", "position", position))
}

func correctionWords(callsign string, clearance contract.Words) contract.Words {
	return address(callsign, line("negative", "instruction", contract.Unaddressed(callsign, clearance)))
}

func verifyReadbackWords(callsign string, clearance contract.Words) contract.Words {
	return address(callsign, line("verify_readback", "instruction", contract.Unaddressed(callsign, clearance)))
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

// holdUntilEstablishedWords is an altitude given to an aircraft already cleared
// for its approach.
func holdUntilEstablishedWords(callsign string, feet int, kind string, field contract.Airport) contract.Words {
	words := assignWords(verbDescend, feet, field)
	if kind != "" && kind != "visual" {
		words = line("until_established_localizer", "instruction", words)
	}
	return address(callsign, then(words, "."))
}

// spokenHeading is a magnetic heading said digit by digit, three digits: "zero
// eight three".
func spokenHeading(degrees int) contract.Words {
	return digits(fmt.Sprintf("%03d", degrees))
}

// headingClause is "turn left heading one eight zero", from turnWord's turn.
func headingClause(turn string, heading int) contract.Words {
	switch turn {
	case "turn right":
		return line("turn_right_heading", "heading", spokenHeading(heading))
	case "turn left":
		return line("turn_left_heading", "heading", spokenHeading(heading))
	}
	return line("fly_heading", "heading", spokenHeading(heading))
}

// expectVisualWords is the visual approach an arrival should brief, in visual
// conditions at a field whose approach control runs arrivals onto it: "expect
// visual approach runway two five left."
func expectVisualWords(callsign, runway string) contract.Words {
	return address(callsign, then(line("expect_visual", "runway", spokenRunway(runway)), "."))
}

// expectApproachWords is the approach an arrival should brief (FAA JO 7110.65
// 4-7-10): "expect ILS runway three three left approach."
func expectApproachWords(callsign string, procedure contract.Procedure, runway string) contract.Words {
	return address(callsign, then(line("expect_approach",
		"approach", approachRunway(approachName(procedure), runway)), "."))
}

// vectorsWords starts an arrival toward final: a heading, the level with it
// where one has to be said, and what the vectors are for, so the pilot can
// brief it.
//
// For the visual, FAA JO 7110.65 7-4-2 says "vector for visual approach to
// (airport name)". At a towered field with parallels the runway is what the
// pilot briefs and what 7-4-3 clears them to, so it is the runway that is
// named: "vector for visual approach runway one six center".
func vectorsWords(callsign, turn string, heading int, level contract.Words, descending bool, speed contract.Words, procedure contract.Procedure, runway string, visual bool) contract.Words {
	parts := []contract.Words{headingClause(turn, heading)}
	if level != nil {
		parts = append(parts, level)
	}
	switch {
	case speed != nil && level != nil && descending:
		// A turbojet slows or descends, not both at once, and is told which
		// comes first (FAA JO 7110.65 5-7-2).
		parts = append(parts, line("then", "instruction", speed))
	case speed != nil:
		parts = append(parts, speed)
	}
	if visual {
		parts = append(parts, line("vector_visual", "runway", spokenRunway(runway)))
	} else {
		parts = append(parts, line("vectors_approach", "approach", approachRunway(approachName(procedure), runway)))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// knotsToFiveMile is the speed held to five mile final.
func knotsToFiveMile(speedKts int) contract.Words {
	return line("maintain_knots_five_mile", "speed", digits(strconv.Itoa(speedKts)))
}

// interceptWords is the turn onto final and the clearance with it (FAA JO
// 7110.65 5-9-4): the heading to join on, the altitude to hold until on the
// course, and the approach. A speed comes after the clearance, because the
// clearance cancels any speed said before it (5-7-1), and it ends five miles
// out, outside which none may be assigned (5-7-1).
func interceptWords(callsign, turn string, heading, altitudeFt, speedKts int, procedure contract.Procedure, runway string, field contract.Airport) contract.Words {
	parts := []contract.Words{headingClause(turn, heading)}
	if altitudeFt > 0 {
		parts = append(parts, line(courseKey(procedure), "instruction", assignWords(verbMaintain, altitudeFt, field)))
	}
	parts = append(parts, line("cleared_approach", "approach", approachRunway(approachName(procedure), runway)))
	if speedKts > 0 {
		parts = append(parts, knotsToFiveMile(speedKts))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// approachName is the kind of approach as it is said, or the published
// identifier where this console does not know the kind.
func approachName(procedure contract.Procedure) string {
	if kind := procedure.SpokenName(); kind != "" {
		return kind
	}
	return procedure.Ident
}

// courseName is what an aircraft is established on: the localizer for an ILS or
// a localizer approach, the final approach course for anything else.
func courseName(procedure contract.Procedure) string {
	switch procedure.Approach {
	case contract.ApproachILS, contract.ApproachLocaliser, contract.ApproachLDA, contract.ApproachBackcourse:
		return "localizer"
	}
	return "final approach course"
}

// courseKey is the sentence "until established on" the course courseName names.
func courseKey(procedure contract.Procedure) string {
	if courseName(procedure) == "localizer" {
		return "until_established_localizer"
	}
	return "until_established_course"
}

// headingWords is a heading on vectors and nothing else: "turn left heading
// one eight zero".
func headingWords(callsign, turn string, heading int) contract.Words {
	return address(callsign, then(headingClause(turn, heading), "."))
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
	}
	return "maintain"
}

// levelPhrase is a level as this field's state says it, without the verb:
// "flight level one two zero", "four thousand feet", "altitude four thousand
// feet" (CAP 413), or bare in North America.
func levelPhrase(feet int, field contract.Airport) contract.Words {
	flightLevel := field.FlightLevel(float64(feet))
	if flightLevel {
		return line("flight_level", "digits", digits(fmt.Sprintf("%03d", feet/100)))
	}
	level := spokenAltitude(feet)
	switch field.Standard() {
	case contract.StandardICAO:
		return line("level_feet", "level", level)
	case contract.StandardUK:
		return line("level_altitude_feet", "level", level)
	}
	return level
}

// assignWords is a level assignment said the way this field's state says it
// (docs/national-standards.md, NAT-A2 and NAT-A3).
//
// North America climbs "and maintains": "descend and maintain four thousand".
// ICAO descends to a level, and an altitude carries its unit: "descend to four
// thousand feet" (Doc 4444). The UK drops "to" before a flight level and names
// an altitude as one: "descend flight level seven zero", "descend to altitude
// four thousand feet" (CAP 413).
//
// Above the field's transition altitude a level is a flight level everywhere.
// This position used to say feet whatever the level, which no North American
// arrival noticed under an 18,000-foot transition altitude, and which at
// Frankfurt's 5,000 would say FL120 as "one two thousand".
func assignWords(verb levelVerb, feet int, field contract.Airport) contract.Words {
	flightLevel := field.FlightLevel(float64(feet))
	level := levelPhrase(feet, field)
	if verb == verbMaintain {
		return line("maintain", "level", level)
	}
	switch field.Standard() {
	case contract.StandardICAO:
		return line(verb.key()+"_to", "level", level)
	case contract.StandardUK:
		if flightLevel {
			return line(verb.key()+"_bare", "level", level)
		}
		return line(verb.key()+"_to", "level", level)
	}
	return line(verb.key()+"_maintain", "level", level)
}

// clockWords is a clock position as a controller says it: "twelve o'clock",
// never "one two o'clock" (FAA JO 7110.65 2-1-21).
func clockWords(clock int) contract.Words {
	return line("clock_" + strconv.Itoa(clock))
}
