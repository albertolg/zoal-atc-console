package cifp

import (
	"sort"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The published instrument procedures, one file per airport in ARINC 424 rows.
//
// What is decoded is what a controller says and what it needs to know to say
// it: the procedure's name, the runways it serves, its transitions, and its
// legs, with each fix, how the leg ends, the course it publishes and the
// altitude restriction on it. A controller vectoring an aircraft off a SID has
// to know which heading the vector leg publishes and which fix the aircraft
// rejoins after it, and neither is in the identifier.
//
// The rest, such as the navaid a leg is referenced to and arc radii, is
// ignored.

// approachKinds maps an approach's route type to what a controller calls it.
//
// The type comes from its own column rather than the name, because the two do
// not always agree: a circling VOR/DME approach is identified VDMA and typed D.
// A row typed A is a transition onto the approach rather than the approach
// itself, and says nothing about its kind.
//
// Every letter here is one a current installation publishes. Any other leaves
// the approach named and its type unstated, because saying the wrong kind of
// approach is worse than saying none.
var approachKinds = map[byte]contract.ApproachKind{
	'R': contract.ApproachRNAV,
	'I': contract.ApproachILS,
	'D': contract.ApproachVORDME,
	'L': contract.ApproachLocaliser,
	'N': contract.ApproachNDB,
	'T': contract.ApproachTACAN,
	'S': contract.ApproachVOR,
	'Q': contract.ApproachNDBDME,
	'V': contract.ApproachVOR,
	'J': contract.ApproachGLS,
	'B': contract.ApproachBackcourse,
	'X': contract.ApproachLDA,
	'P': contract.ApproachGPS,
	'G': contract.ApproachIGS,
	'M': contract.ApproachMLS,
	'U': contract.ApproachSDF,
	'H': contract.ApproachRNAV,
}

// Parse reads one airport's CIFP file.
//
// Rows are grouped by procedure identifier rather than kept in file order,
// giving one entry per procedure with the runways and transitions it names.
func Parse(text string) []contract.Procedure {
	type collected struct {
		procedure   contract.Procedure
		runways     map[string]bool
		transitions map[string]bool
		segments    map[string]int
		missed      map[string]bool
	}
	byIdent := map[string]*collected{}
	var order []string

	for line := range strings.SplitSeq(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		head, rest, found := strings.Cut(line, ":")
		if !found {
			continue
		}
		var kind contract.ProcedureKind
		switch strings.ToUpper(head) {
		case "SID":
			kind = contract.ProcedureSID
		case "STAR":
			kind = contract.ProcedureSTAR
		case "APPCH":
			kind = contract.ProcedureApproach
		default:
			// RWY rows repeat what apt.dat already says about the pavement, and
			// PRDAT is procedure data no controller reads.
			continue
		}
		fields := strings.Split(strings.TrimSuffix(strings.TrimSpace(rest), ";"), ",")
		if len(fields) < 12 {
			continue
		}
		ident := strings.TrimSpace(fields[2])
		if ident == "" {
			continue
		}
		key := string(kind) + ":" + ident
		entry, seen := byIdent[key]
		if !seen {
			entry = &collected{
				procedure:   contract.Procedure{Kind: kind, Ident: ident},
				runways:     map[string]bool{},
				transitions: map[string]bool{},
				segments:    map[string]int{},
				missed:      map[string]bool{},
			}
			byIdent[key] = entry
			order = append(order, key)
		}
		if kind == contract.ProcedureApproach && entry.procedure.Approach == "" {
			entry.procedure.Approach = approachKind(strings.TrimSpace(fields[1]))
		}

		// The transition column names either a runway or an enroute fix: a
		// procedure that serves 07, or one that begins at ELSUB.
		switch transition := strings.ToUpper(strings.TrimSpace(fields[3])); {
		case transition == "ALL":
			entry.procedure.AllRunways = true
		case transition == "":
		default:
			if runways := RunwayEnds(transition); len(runways) > 0 {
				for _, runway := range runways {
					entry.runways[runway] = true
				}
			} else {
				entry.transitions[transition] = true
			}
		}
		// An approach names its runway on the leg that flies to it rather than
		// in the transition column, and it is also spelled in the identifier.
		if kind == contract.ProcedureApproach {
			for _, runway := range RunwayEnds(strings.TrimSpace(fields[4])) {
				entry.runways[runway] = true
			}
			if runway, ok := IdentRunway(ident); ok {
				entry.runways[runway] = true
			}
		}
		// The leg itself, in the segment it belongs to. Rows are in flying
		// order within a segment, and a segment is the route type and the
		// transition together: RNAV and conventional runway transitions of one
		// SID are different ways off the same runway.
		if segmentKind, flown := segmentOf(kind, strings.TrimSpace(fields[1]), strings.TrimSpace(fields[3])); flown {
			transition := strings.ToUpper(strings.TrimSpace(fields[3]))
			segmentKey := strings.TrimSpace(fields[1]) + ":" + transition
			index, exists := entry.segments[segmentKey]
			if !exists {
				segment := contract.ProcedureSegment{Kind: segmentKind, Transition: transition}
				if segmentKind == contract.SegmentRunway {
					segment.Runways = RunwayEnds(transition)
				}
				entry.procedure.Segments = append(entry.procedure.Segments, segment)
				index = len(entry.procedure.Segments) - 1
				entry.segments[segmentKey] = index
			}
			leg := decodeLeg(fields)
			// The description code's third character marks the first leg
			// of the missed approach; every leg after it in the segment is
			// the missed approach too.
			if kind == contract.ProcedureApproach {
				if code := fields[8]; len(code) >= 3 && code[2] == 'M' {
					entry.missed[segmentKey] = true
				}
				leg.Missed = entry.missed[segmentKey]
			}
			entry.procedure.Segments[index].Legs = append(entry.procedure.Segments[index].Legs, leg)
		}

		if kind == contract.ProcedureSID {
			if vectoredLeg(fields[11]) {
				entry.procedure.RadarVectored = true
			}
			if climb := publishedAltitude(fields); climb > 0 &&
				(entry.procedure.ClimbToFt == 0 || climb < entry.procedure.ClimbToFt) {
				// The lowest altitude the departure publishes, which is the one
				// an aircraft reaches first.
				entry.procedure.ClimbToFt = climb
			}
		}
	}

	procedures := make([]contract.Procedure, 0, len(order))
	for _, key := range order {
		entry := byIdent[key]
		entry.procedure.Runways = sortedKeys(entry.runways)
		entry.procedure.Transitions = sortedKeys(entry.transitions)
		procedures = append(procedures, entry.procedure)
	}
	sort.SliceStable(procedures, func(i, j int) bool {
		if procedures[i].Kind != procedures[j].Kind {
			return procedures[i].Kind < procedures[j].Kind
		}
		return procedures[i].Ident < procedures[j].Ident
	})
	return procedures
}

// approachKind reads the type off one approach row. A transition row leaves it
// unanswered, because a transition is a way onto an approach rather than a kind
// of one.
func approachKind(routeType string) contract.ApproachKind {
	if len(routeType) != 1 || routeType == "A" {
		return ""
	}
	if approach, known := approachKinds[routeType[0]]; known {
		return approach
	}
	return contract.ApproachOther
}

// IdentRunway is the runway spelled inside an approach identifier.
//
// After the type letter comes the runway, then a parallel designator where
// there is one, then a letter distinguishing this procedure from another of the
// same type to the same runway. That last part may be hyphenated or not, R07-Y
// or R04LY. A circling approach names no runway, and gives false.
func IdentRunway(ident string) (string, bool) {
	body, _, _ := strings.Cut(ident, "-")
	if len(body) < 3 {
		return "", false
	}
	digits := body[1:3]
	if digits[0] < '0' || digits[0] > '9' || digits[1] < '0' || digits[1] > '9' {
		return "", false
	}
	number, err := strconv.Atoi(digits)
	if err != nil || number < 1 || number > 36 {
		return "", false
	}
	// A parallel designator belongs to the runway; anything after it
	// distinguishes procedures rather than pavement. "RW07B", the file's way of
	// saying both parallels, is read as the number they share.
	if len(body) > 3 {
		if parallel := body[3]; parallel == 'L' || parallel == 'R' || parallel == 'C' {
			return digits + string(parallel), true
		}
	}
	return digits, true
}

// RunwayEnds reads the file's way of naming one or more runway ends into the
// names a controller says. ARINC's B designator means both left and right
// parallels: keeping only their shared number makes a procedure published as
// RW15B fail to serve either 15L or 15R.
func RunwayEnds(value string) []string {
	value = strings.ToUpper(strings.TrimSpace(value))
	if !strings.HasPrefix(value, "RW") {
		return nil
	}
	body := strings.TrimPrefix(value, "RW")
	if len(body) == 3 && body[2] == 'B' {
		if runway, ok := IdentRunway("X" + body[:2]); ok {
			return []string{runway + "L", runway + "R"}
		}
		return nil
	}
	runway, ok := IdentRunway("X" + body)
	if !ok {
		return nil
	}
	return []string{runway}
}

// publishedAltitude is the altitude a procedure row constrains, in feet.
//
// A row that says nothing about altitude gives zero. "Above" constraints are
// the ones a departure climbs to; a "below" constraint is a ceiling, so it is
// left out.
func publishedAltitude(fields []string) int {
	if len(fields) < 24 {
		return 0
	}
	switch strings.TrimSpace(fields[22]) {
	case "", "+":
	default:
		return 0
	}
	return decodeAltitude(fields[23])
}

// vectoredLeg reports a leg the file ends manually rather than at a fix, an
// altitude or a distance: VM from a heading, FM from a fix. Both mean the
// procedure stops there and ATC takes over, which is what the FAA order calls a
// radar vector segment.
//
// The heading legs that end on a condition (VA at an altitude, VI at an
// intercept, VD at a distance) are published segments an aircraft flies on its
// own, and are not vectors.
func vectoredLeg(path string) bool {
	switch strings.ToUpper(strings.TrimSpace(path)) {
	case "VM", "FM":
		return true
	default:
		return false
	}
}

// decodeAltitude reads an ARINC altitude, which is either feet or a flight
// level written as FL230.
func decodeAltitude(value string) int {
	value = strings.TrimSpace(value)
	if value == "" {
		return 0
	}
	if level, found := strings.CutPrefix(value, "FL"); found {
		hundreds, err := strconv.Atoi(strings.TrimSpace(level))
		if err != nil {
			return 0
		}
		return hundreds * 100
	}
	feet, err := strconv.Atoi(value)
	if err != nil || feet <= 0 {
		return 0
	}
	return feet
}

func sortedKeys(values map[string]bool) []string {
	if len(values) == 0 {
		return nil
	}
	out := make([]string, 0, len(values))
	for value := range values {
		out = append(out, value)
	}
	sort.Strings(out)
	return out
}

// segmentOf is which part of a procedure a row's route type puts it in.
//
// ARINC 424 numbers route types differently for each kind of procedure: a
// departure's 1 is a runway transition and an arrival's 1 is an enroute one.
// The engine-out departures (route type 0) are not a way a controller clears
// anybody, and are left out. A transition column that names a runway is a
// runway transition whatever the number says.
func segmentOf(kind contract.ProcedureKind, routeType, transition string) (contract.SegmentKind, bool) {
	upper := strings.ToUpper(transition)
	if kind != contract.ProcedureApproach && (upper == "ALL" || len(RunwayEnds(upper)) > 0) {
		return contract.SegmentRunway, routeType != "0"
	}
	switch kind {
	case contract.ProcedureSID:
		switch routeType {
		case "1", "4", "F", "T":
			return contract.SegmentRunway, true
		case "2", "5", "M":
			return contract.SegmentCommon, true
		case "3", "6", "S", "V":
			return contract.SegmentEnroute, true
		}
	case contract.ProcedureSTAR:
		switch routeType {
		case "1", "4", "7", "F":
			return contract.SegmentEnroute, true
		case "2", "5", "8", "M":
			return contract.SegmentCommon, true
		case "3", "6", "9", "S":
			return contract.SegmentRunway, true
		}
	case contract.ProcedureApproach:
		if routeType == "A" {
			return contract.SegmentEnroute, true
		}
		if routeType != "" {
			return contract.SegmentFinal, true
		}
	}
	return "", false
}

// decodeLeg reads one leg: its fix, how it ends, the course and the descent angle
// it publishes, and the altitude and speed restrictions on it.
func decodeLeg(fields []string) contract.ProcedureLeg {
	leg := contract.ProcedureLeg{
		Fix:  strings.ToUpper(strings.TrimSpace(fields[4])),
		Path: strings.ToUpper(strings.TrimSpace(fields[11])),
	}
	if len(fields) > 20 {
		leg.CourseDeg, leg.TrueCourseDeg = publishedCourse(fields[20])
	}
	if len(fields) > 21 {
		leg.End = contract.LegEndOf(leg.Path, fields[13], fields[14], tenths(fields[21]), tenths(fields[18]))
	}
	if code := fields[8]; len(code) >= 4 {
		leg.Role = contract.FixRoleOf(code[3])
	}
	if len(fields) > 27 {
		if speed, err := strconv.Atoi(strings.TrimSpace(fields[27])); err == nil && speed > 0 {
			leg.SpeedKts = speed
			switch rule := strings.TrimSpace(fields[26]); rule {
			case "+", "-":
				leg.SpeedRule = rule
			default:
				leg.SpeedRule = "@"
			}
		}
	}
	if len(fields) > 28 {
		// Hundredths of a degree, negative down.
		if angle, err := strconv.Atoi(strings.TrimSpace(fields[28])); err == nil && angle < 0 {
			leg.DescentDeg = float64(-angle) / 100
		}
	}
	if len(fields) > 23 {
		if altitude := decodeAltitude(fields[23]); altitude > 0 {
			leg.AltitudeFt = altitude
			switch rule := strings.TrimSpace(fields[22]); rule {
			case "+", "-", "B":
				leg.AltitudeRule = rule
			default:
				leg.AltitudeRule = "@"
			}
		}
	}
	return leg
}

// tenths reads a distance or a bearing the file writes in tenths, zero where the
// field holds no plain number.
func tenths(value string) float64 {
	n, err := strconv.Atoi(strings.TrimSpace(value))
	if err != nil || n <= 0 {
		return 0
	}
	return float64(n) / 10
}

// publishedCourse is a leg's magnetic course in whole degrees, from the file's
// tenths, or its true course, which the file writes in whole degrees and a T. The
// two are kept apart because they differ by the variation: a heading said true is
// a turn that far wrong.
func publishedCourse(value string) (magnetic, trueCourse int) {
	value = strings.ToUpper(strings.TrimSpace(value))
	if whole, isTrue := strings.CutSuffix(value, "T"); isTrue {
		degrees, err := strconv.Atoi(whole)
		if err != nil || degrees <= 0 || degrees > 360 {
			return 0, 0
		}
		return 0, degrees
	}
	tenths, err := strconv.Atoi(value)
	if err != nil || tenths <= 0 {
		return 0, 0
	}
	degrees := (tenths + 5) / 10
	if degrees > 360 {
		return 0, 0
	}
	return degrees, 0
}

// PublishesTrue is whether an airport's CIFP file writes its courses true. A field
// writes all of them one way.
func PublishesTrue(text string) bool {
	for line := range strings.SplitSeq(text, "\n") {
		if !strings.Contains(line, "T,") {
			continue
		}
		_, rest, _ := strings.Cut(line, ":")
		if fields := strings.Split(rest, ","); len(fields) > 20 {
			if _, trueCourse := publishedCourse(fields[20]); trueCourse > 0 {
				return true
			}
		}
	}
	return false
}
