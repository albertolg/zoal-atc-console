package weather

import (
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// ParseBundle reads the sim's real-weather file, which holds every station it
// knows rather than one observation.
//
// The file is pairs of lines: an issue time, then the report. The time line is
// used only when the report's own day-hour-minute group cannot be placed,
// because the report is the observation and the file is the delivery.
func ParseBundle(text string, now time.Time) []contract.Observation {
	var out []contract.Observation
	var issued time.Time
	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(strings.TrimRight(line, "\r"))
		if line == "" {
			continue
		}
		if when, ok := parseIssueLine(line); ok {
			issued = when
			continue
		}
		if observation, ok := ParseReport(line, issued, now); ok {
			out = append(out, observation)
		}
	}
	return out
}

// parseIssueLine reads the "2026/08/27 17:00" header above each report.
func parseIssueLine(line string) (time.Time, bool) {
	when, err := time.Parse("2006/01/02 15:04", line)
	if err != nil {
		return time.Time{}, false
	}
	return when.UTC(), true
}

// ParseReport reads one METAR.
//
// Everything it cannot make sense of is left unset rather than guessed. A
// missing altimeter is a controller with no altimeter to read, which is a
// recoverable gap; a wrong one is not.
func ParseReport(line string, issued, now time.Time) (contract.Observation, bool) {
	fields := strings.Fields(strings.TrimSpace(line))
	if len(fields) < 2 {
		return contract.Observation{}, false
	}
	// Some files prefix the report with METAR or SPECI.
	if fields[0] == "METAR" || fields[0] == "SPECI" {
		fields = fields[1:]
	}
	// A correction can say so before the station as well as after the time.
	if len(fields) > 0 && fields[0] == "COR" {
		fields = fields[1:]
	}
	if len(fields) < 2 || !isStation(fields[0]) {
		return contract.Observation{}, false
	}
	observation := contract.Observation{Station: strings.ToUpper(fields[0]), Raw: line}

	rest := fields[1:]
	if when, ok := parseObservedAt(rest[0], issued, now); ok {
		observation.ObservedAt = when
		rest = rest[1:]
	} else {
		observation.ObservedAt = issued
	}

	for i := 0; i < len(rest); i++ {
		token := rest[i]
		// Remarks are a free-text region with its own conventions, and a trend
		// is a forecast written in the same groups as the observation: read
		// on, and the wind expected in an hour becomes the wind now. Nothing
		// past either is read.
		if endsObservation(token) {
			break
		}
		switch {
		case token == "AUTO":
			observation.Auto = true
		case token == "NIL":
			// The station saying it has no report. An observation with nothing
			// in it would replace the last real one.
			return contract.Observation{}, false
		case token == "COR":
		case token == "CAVOK":
			observation.CAVOK, observation.VisibilityMeters = true, 10000
		case parseWind(token, &observation.Wind):
		case isVariableRange(token):
			from, to, _ := strings.Cut(token, "V")
			observation.Wind.VariableFromDeg, observation.Wind.VariableToDeg = atoi(from), atoi(to)
		case parseVisibility(token, rest, i, &observation):
		case parseCloud(token, &observation):
		case parseTemperature(token, &observation):
		case parseAltimeter(token, &observation):
		default:
			if isPhenomenon(token) {
				observation.Phenomena = append(observation.Phenomena, token)
			}
		}
	}
	return observation, observation.Station != ""
}

// endsObservation is whether a token begins what follows the observation: the
// trend forecast or the remarks.
func endsObservation(token string) bool {
	switch token {
	case "RMK", "RMKS", "TEMPO", "BECMG", "NOSIG":
		return true
	}
	return false
}

func isStation(token string) bool {
	if len(token) != 4 {
		return false
	}
	for _, char := range token {
		if !((char >= 'A' && char <= 'Z') || (char >= '0' && char <= '9')) {
			return false
		}
	}
	// A four-letter identifier has to start with a letter; "1234" does not.
	return token[0] >= 'A' && token[0] <= 'Z'
}

// parseObservedAt reads the "271800Z" day-hour-minute group.
//
// It carries no month, so the month is taken from the delivery time and the
// day is used to decide whether the report belongs to the previous one. A
// report timestamped the 31st arriving on the 1st is last month's.
func parseObservedAt(token string, issued, now time.Time) (time.Time, bool) {
	if len(token) != 7 || token[6] != 'Z' || !digits(token[:6]) {
		return time.Time{}, false
	}
	day, hour, minute := atoi(token[0:2]), atoi(token[2:4]), atoi(token[4:6])
	if day < 1 || day > 31 || hour > 23 || minute > 59 {
		return time.Time{}, false
	}
	reference := issued
	if reference.IsZero() {
		reference = now
	}
	if reference.IsZero() {
		reference = time.Now().UTC()
	}
	// The group carries no month, so it means the most recent time that had
	// this day. Stepping back a month at a time also handles the day the month
	// does not have: asking for the 31st of September is not a date, and
	// building one anyway silently lands on the 1st of October.
	for back := range 3 {
		when := time.Date(reference.Year(), reference.Month()-time.Month(back),
			day, hour, minute, 0, 0, time.UTC)
		if when.Day() != day {
			continue
		}
		if when.Sub(reference) <= 24*time.Hour {
			return when, true
		}
	}
	return time.Time{}, false
}

func parseWind(token string, wind *contract.Wind) bool {
	if !strings.HasSuffix(token, "KT") && !strings.HasSuffix(token, "MPS") {
		return false
	}
	body := strings.TrimSuffix(strings.TrimSuffix(token, "KT"), "MPS")
	metresPerSecond := strings.HasSuffix(token, "MPS")
	if len(body) < 5 {
		return false
	}
	direction, speed := body[0:3], body[3:]
	gust := ""
	if at := strings.IndexByte(speed, 'G'); at >= 0 {
		speed, gust = speed[:at], speed[at+1:]
	}
	if !digits(speed) || (gust != "" && !digits(gust)) {
		return false
	}
	switch {
	case direction == "VRB":
		wind.Variable = true
	case digits(direction):
		wind.DirectionDeg = atoi(direction)
	case direction == "///":
		// The station reported that it does not know.
		return true
	default:
		return false
	}
	wind.SpeedKts, wind.GustKts = atoi(speed), atoi(gust)
	if metresPerSecond {
		wind.SpeedKts = int(float64(wind.SpeedKts)*1.94384 + 0.5)
		wind.GustKts = int(float64(wind.GustKts)*1.94384 + 0.5)
	}
	// Calm is written as all zeros and means every runway is into wind.
	if wind.DirectionDeg == 0 && wind.SpeedKts == 0 && !wind.Variable {
		wind.Calm = true
	}
	return true
}

func isVariableRange(token string) bool {
	from, to, found := strings.Cut(token, "V")
	return found && len(from) == 3 && len(to) == 3 && digits(from) && digits(to)
}

// parseVisibility handles both the metric group and the statute miles the
// North American reports use, including the fractions.
func parseVisibility(token string, all []string, index int, observation *contract.Observation) bool {
	if before, ok := strings.CutSuffix(token, "SM"); ok {
		body := before
		// "Less than" and "more than", where the station measures no further:
		// M1/4SM, P6SM. The distance written is the one a controller reads out.
		body = strings.TrimPrefix(strings.TrimPrefix(body, "M"), "P")
		miles, ok := parseMiles(body)
		if !ok {
			return false
		}
		// A whole number can precede a fraction: "1 1/2SM".
		if index > 0 && digits(all[index-1]) && strings.Contains(body, "/") {
			miles += float64(atoi(all[index-1]))
		}
		observation.VisibilityMeters = int(miles*1609.344 + 0.5)
		return true
	}
	// An automated station may append NDV, meaning it cannot say which
	// direction the visibility applies to. The distance is still the distance.
	body := strings.TrimSuffix(token, "NDV")
	if len(body) == 4 && digits(body) {
		metres := atoi(body)
		if metres == 9999 {
			metres = 10000
		}
		observation.VisibilityMeters = metres
		return true
	}
	return false
}

func parseMiles(body string) (float64, bool) {
	if numerator, denominator, found := strings.Cut(body, "/"); found {
		if !digits(numerator) || !digits(denominator) || atoi(denominator) == 0 {
			return 0, false
		}
		return float64(atoi(numerator)) / float64(atoi(denominator)), true
	}
	if !digits(body) {
		return 0, false
	}
	return float64(atoi(body)), true
}

func parseCloud(token string, observation *contract.Observation) bool {
	switch token {
	case "SKC", "CLR", "NSC", "NCD":
		return true
	}
	if strings.HasPrefix(token, "VV") && digits(token[2:]) {
		observation.VerticalVisibilityFt = atoi(token[2:]) * 100
		return true
	}
	if len(token) < 6 {
		return false
	}
	cover := token[0:3]
	switch cover {
	case "FEW", "SCT", "BKN", "OVC":
	default:
		return false
	}
	height := token[3:6]
	if !digits(height) {
		return false
	}
	suffix := token[6:]
	observation.Clouds = append(observation.Clouds, contract.CloudLayer{
		Cover: cover, BaseFtAGL: atoi(height) * 100,
		Convective: suffix == "CB" || suffix == "TCU",
	})
	return true
}

// parseTemperature reads "23/20" and "M03/M07", where M is a minus sign.
func parseTemperature(token string, observation *contract.Observation) bool {
	temperature, dewpoint, found := strings.Cut(token, "/")
	if !found || temperature == "" {
		return false
	}
	value, ok := parseSignedC(temperature)
	if !ok {
		return false
	}
	observation.TemperatureC = &value
	if point, ok := parseSignedC(dewpoint); ok {
		observation.DewpointC = &point
	}
	return true
}

func parseSignedC(token string) (int, bool) {
	negative := strings.HasPrefix(token, "M")
	body := strings.TrimPrefix(token, "M")
	if len(body) == 0 || len(body) > 2 || !digits(body) {
		return 0, false
	}
	value := atoi(body)
	if negative {
		value = -value
	}
	return value, true
}

// parseAltimeter reads both conventions and fills both, because a controller
// reads out one and the pilot may be setting the other.
func parseAltimeter(token string, observation *contract.Observation) bool {
	if len(token) != 5 || !digits(token[1:]) {
		return false
	}
	value := atoi(token[1:])
	switch token[0] {
	case 'Q':
		observation.AltimeterHPa = float64(value)
		observation.AltimeterInHg = float64(value) / 33.8638866667
		observation.AltimeterUnit = contract.PressureHPa
	case 'A':
		observation.AltimeterInHg = float64(value) / 100
		observation.AltimeterHPa = observation.AltimeterInHg * 33.8638866667
		observation.AltimeterUnit = contract.PressureInHg
	default:
		return false
	}
	return true
}

// isPhenomenon keeps the present-weather groups and rejects the many other
// tokens a report can carry. It is deliberately shallow: the groups are kept as
// written for a controller to read out, not decoded into a taxonomy.
func isPhenomenon(token string) bool {
	body := strings.TrimLeft(token, "+-")
	if body == "" || len(body) > 8 || len(body)%2 != 0 {
		return false
	}
	known := []string{
		"MI", "PR", "BC", "DR", "BL", "SH", "TS", "FZ", "VC",
		"DZ", "RA", "SN", "SG", "IC", "PL", "GR", "GS", "UP",
		"BR", "FG", "FU", "VA", "DU", "SA", "HZ", "PY",
		"PO", "SQ", "FC", "SS", "DS",
	}
	for i := 0; i+1 < len(body)+1; i += 2 {
		if i+2 > len(body) {
			return false
		}
		pair := body[i : i+2]
		found := slices.Contains(known, pair)
		if !found {
			return false
		}
	}
	return true
}

func digits(value string) bool {
	if value == "" {
		return false
	}
	for _, char := range value {
		if char < '0' || char > '9' {
			return false
		}
	}
	return true
}

func atoi(value string) int {
	parsed, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil {
		return 0
	}
	return parsed
}
