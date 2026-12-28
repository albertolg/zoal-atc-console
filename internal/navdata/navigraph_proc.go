package navdata

import (
	"context"
	"database/sql"
	"fmt"
	"maps"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata/internal/cifp"
)

// The instrument procedures, read from the Navigraph export in place of the
// per-airport CIFP files. The export is the same Jeppesen data decoded once by
// Little Navmap, and what comes out here is the shape ParseProcedures produces,
// so a controller cannot tell which source filled an airport.
//
// The export folds a departure's runway transition and its common route into
// one row per runway, and an arrival's common route into each of its runway
// transitions. The common route is put back where every runway row ends (for a
// departure) or begins (for an arrival) with the same legs, because a
// controller that knows the procedure but not yet the runway still asks for
// it. A procedure published for one runway keeps the whole route on that
// runway, which is what the file says it serves.

// navigraphApproachKinds is what the export calls each approach type, in the
// names ParseProcedures reads out of the CIFP route-type letter.
var navigraphApproachKinds = map[string]contract.ApproachKind{
	"ILS":    contract.ApproachILS,
	"LOC":    contract.ApproachLocaliser,
	"LOCB":   contract.ApproachBackcourse,
	"LDA":    contract.ApproachLDA,
	"RNAV":   contract.ApproachRNAV,
	"FMS":    contract.ApproachRNAV,
	"GPS":    contract.ApproachGPS,
	"GNSS":   contract.ApproachGLS,
	"VOR":    contract.ApproachVOR,
	"VORDME": contract.ApproachVORDME,
	"NDB":    contract.ApproachNDB,
	"NDBDME": contract.ApproachNDBDME,
	"TCN":    contract.ApproachTACAN,
	"IGS":    contract.ApproachIGS,
	"MLS":    contract.ApproachMLS,
	"SDF":    contract.ApproachSDF,
}

type navigraphProcedureRow struct {
	id       int64
	airport  string
	kind     contract.ProcedureKind
	ident    string
	name     string // the runway transition for a SID or STAR
	runway   string
	approach contract.ApproachKind
	legs     []contract.ProcedureLeg
	enroute  []contract.ProcedureSegment
}

// ReadNavigraphProcedures reads every airport's procedures, keyed by the
// identifier the export files them under, which is the CIFP file's name.
func ReadNavigraphProcedures(ctx context.Context, path string) (map[string][]contract.Procedure, error) {
	db, err := openNavigraph(path)
	if err != nil {
		return nil, err
	}
	defer func() { _ = db.Close() }()

	rows, err := navigraphProcedureRows(ctx, db)
	if err != nil {
		return nil, err
	}
	if err := navigraphProcedureLegs(ctx, db, rows); err != nil {
		return nil, err
	}
	if err := navigraphProcedureTransitions(ctx, db, rows); err != nil {
		return nil, err
	}

	byAirport := map[string][]*navigraphProcedureRow{}
	ids := make([]int64, 0, len(rows))
	for id := range rows {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		row := rows[id]
		byAirport[row.airport] = append(byAirport[row.airport], row)
	}
	out := make(map[string][]contract.Procedure, len(byAirport))
	for airport, list := range byAirport {
		out[airport] = assembleProcedures(list)
	}
	return out, nil
}

func navigraphProcedureRows(ctx context.Context, db *sql.DB) (map[int64]*navigraphProcedureRow, error) {
	result, err := db.QueryContext(ctx, `
		SELECT approach_id, COALESCE(airport_ident, ''), COALESCE(arinc_name, ''),
		       COALESCE(runway_name, ''), COALESCE(type, ''), COALESCE(suffix, ''),
		       COALESCE(fix_ident, '')
		FROM approach`)
	if err != nil {
		return nil, fmt.Errorf("navdata: read procedures: %w", err)
	}
	defer func() { _ = result.Close() }()
	rows := map[int64]*navigraphProcedureRow{}
	for result.Next() {
		var row navigraphProcedureRow
		var arinc, kind, suffix, fix string
		if err := result.Scan(&row.id, &row.airport, &arinc, &row.runway, &kind, &suffix, &fix); err != nil {
			return nil, fmt.Errorf("navdata: read procedures: %w", err)
		}
		row.airport = strings.ToUpper(strings.TrimSpace(row.airport))
		arinc = strings.ToUpper(strings.TrimSpace(arinc))
		fix = strings.ToUpper(strings.TrimSpace(fix))
		kind = strings.ToUpper(strings.TrimSpace(kind))
		// A departure and an arrival are both typed GPS and told apart by the
		// suffix. An approach's suffix is a letter that can also be A or D, so
		// the identifier decides: a GPS approach is named P06 or GPSA, a
		// departure's row by its runway transition.
		terminal := kind == "GPS" && (suffix == "D" || suffix == "A") &&
			!strings.HasPrefix(arinc, "GPS") && !(len(arinc) > 1 && arinc[0] == 'P' && arinc[1] >= '0' && arinc[1] <= '9')
		switch {
		case terminal && suffix == "D":
			row.kind, row.ident, row.name = contract.ProcedureSID, fix, arinc
		case terminal:
			row.kind, row.ident, row.name = contract.ProcedureSTAR, fix, arinc
		default:
			row.kind, row.ident = contract.ProcedureApproach, arinc
			if approach, known := navigraphApproachKinds[kind]; known {
				row.approach = approach
			} else {
				row.approach = contract.ApproachOther
			}
		}
		if row.airport == "" || row.ident == "" {
			continue
		}
		rows[row.id] = &row
	}
	return rows, result.Err()
}

const navigraphLegColumns = `COALESCE(type, ''), COALESCE(fix_ident, ''), COALESCE(course, 0),
	COALESCE(is_true_course, 0), COALESCE(alt_descriptor, ''), COALESCE(altitude1, 0),
	COALESCE(arinc_descr_code, ''), COALESCE(speed_limit_type, ''), COALESCE(speed_limit, 0),
	COALESCE(vertical_angle, 0), COALESCE(recommended_fix_ident, ''),
	COALESCE(recommended_fix_region, ''), COALESCE(distance, 0), COALESCE(theta, 0),
	COALESCE(recommended_fix_laty, 0), COALESCE(recommended_fix_lonx, 0)`

func scanNavigraphLeg(scan func(...any) error, owner *int64, extra ...any) (contract.ProcedureLeg, error) {
	var leg contract.ProcedureLeg
	var course, altitude, angle float64
	var trueCourse, speed int
	var rule, code, speedRule, navaid, region string
	var distance, radial, latitude, longitude float64
	if err := scan(append([]any{owner, &leg.Path, &leg.Fix, &course, &trueCourse, &rule, &altitude,
		&code, &speedRule, &speed, &angle, &navaid, &region, &distance, &radial, &latitude, &longitude}, extra...)...); err != nil {
		return leg, err
	}
	if len(code) >= 4 {
		leg.Role = contract.FixRoleOf(code[3])
	}
	if angle < 0 {
		// Hundredths, as CIFP writes it: the column is a binary fraction.
		leg.DescentDeg = math.Round(-angle*100) / 100
	}
	if speed > 0 {
		leg.SpeedKts = speed
		switch speedRule = strings.TrimSpace(speedRule); speedRule {
		case "+", "-":
			leg.SpeedRule = speedRule
		default:
			leg.SpeedRule = "@"
		}
	}
	leg.Path = strings.ToUpper(strings.TrimSpace(leg.Path))
	leg.Fix = strings.ToUpper(strings.TrimSpace(leg.Fix))
	leg.End = contract.LegEndOf(leg.Path, navaid, region, math.Round(distance*10)/10, math.Round(radial*10)/10)
	if leg.End.Navaid != "" {
		// The export gives an ILS's DME no region, so its position is what tells
		// it from the others of its ident.
		leg.End.LatitudeDeg, leg.End.LongitudeDeg = latitude, longitude
	}
	// An arc has no one course, and CIFP publishes none on it.
	if course > 0 && leg.Path != "RF" {
		if degrees := int(math.Round(course)); degrees <= 360 {
			leg.CourseDeg = degrees
		}
	}
	if trueCourse != 0 {
		readTrue(&leg)
	}
	if feet := int(math.Round(altitude)); feet > 0 {
		leg.AltitudeFt = feet
		switch rule = strings.TrimSpace(rule); rule {
		case "+", "-", "B":
			leg.AltitudeRule = rule
		default:
			leg.AltitudeRule = "@"
		}
	}
	return leg, nil
}

// readTrue takes a leg's course as published true.
func readTrue(leg *contract.ProcedureLeg) {
	if leg.CourseDeg > 0 {
		leg.CourseDeg, leg.TrueCourseDeg = 0, leg.CourseDeg
	}
}

// readCoursesTrue takes every course of these procedures as published true. The
// export writes the numbers of a field that publishes true and does not say so:
// its is_true_course is 0 on every leg, and only the field's CIFP file tells.
func readCoursesTrue(procedures []contract.Procedure) {
	for i := range procedures {
		for _, segment := range procedures[i].Segments {
			for j := range segment.Legs {
				readTrue(&segment.Legs[j])
			}
		}
	}
}

func navigraphProcedureLegs(ctx context.Context, db *sql.DB, rows map[int64]*navigraphProcedureRow) error {
	result, err := db.QueryContext(ctx, `SELECT approach_id, `+navigraphLegColumns+`, COALESCE(is_missed, 0)
		FROM approach_leg ORDER BY approach_id, approach_leg_id`)
	if err != nil {
		return fmt.Errorf("navdata: read procedure legs: %w", err)
	}
	defer func() { _ = result.Close() }()
	for result.Next() {
		var owner, missed int64
		leg, err := scanNavigraphLeg(result.Scan, &owner, &missed)
		if err != nil {
			return fmt.Errorf("navdata: read procedure legs: %w", err)
		}
		leg.Missed = missed != 0
		if row, known := rows[owner]; known {
			row.legs = append(row.legs, leg)
		}
	}
	return result.Err()
}

func navigraphProcedureTransitions(ctx context.Context, db *sql.DB, rows map[int64]*navigraphProcedureRow) error {
	result, err := db.QueryContext(ctx, `
		SELECT t.transition_id, t.approach_id, COALESCE(t.fix_ident, ''), `+prefixed("l.", navigraphLegColumns)+`
		FROM transition t JOIN transition_leg l ON l.transition_id = t.transition_id
		ORDER BY t.approach_id, t.transition_id, l.transition_leg_id`)
	if err != nil {
		return fmt.Errorf("navdata: read procedure transitions: %w", err)
	}
	defer func() { _ = result.Close() }()
	last := int64(-1)
	for result.Next() {
		var transition, owner int64
		var name string
		var discard int64
		leg, err := scanNavigraphLeg(func(dest ...any) error {
			return result.Scan(append([]any{&transition, &owner, &name}, dest[1:]...)...)
		}, &discard)
		if err != nil {
			return fmt.Errorf("navdata: read procedure transitions: %w", err)
		}
		row, known := rows[owner]
		if !known {
			continue
		}
		if transition != last {
			row.enroute = append(row.enroute, contract.ProcedureSegment{
				Kind: contract.SegmentEnroute, Transition: strings.ToUpper(strings.TrimSpace(name)),
			})
			last = transition
		}
		segment := &row.enroute[len(row.enroute)-1]
		segment.Legs = append(segment.Legs, leg)
	}
	return result.Err()
}

// prefixed qualifies every column of a select list with a table alias.
func prefixed(alias, columns string) string {
	replacer := strings.NewReplacer("COALESCE(", "COALESCE("+alias)
	return replacer.Replace(columns)
}

// assembleProcedures groups one airport's rows into procedures, in the order
// and shape ParseProcedures gives them.
func assembleProcedures(rows []*navigraphProcedureRow) []contract.Procedure {
	type collected struct {
		procedure   contract.Procedure
		runways     map[string]bool
		transitions map[string]bool
		rows        []*navigraphProcedureRow
	}
	byIdent := map[string]*collected{}
	var order []string
	for _, row := range rows {
		key := string(row.kind) + ":" + row.ident
		entry, seen := byIdent[key]
		if !seen {
			entry = &collected{
				procedure:   contract.Procedure{Kind: row.kind, Ident: row.ident, Approach: row.approach},
				runways:     map[string]bool{},
				transitions: map[string]bool{},
			}
			byIdent[key] = entry
			order = append(order, key)
		}
		entry.rows = append(entry.rows, row)
	}

	procedures := make([]contract.Procedure, 0, len(order))
	for _, key := range order {
		entry := byIdent[key]
		procedure := &entry.procedure
		if procedure.Kind == contract.ProcedureApproach {
			for _, row := range entry.rows {
				if runway, ok := cifp.IdentRunway(row.ident); ok {
					entry.runways[runway] = true
				}
				for _, runway := range cifp.RunwayEnds("RW" + row.runway) {
					entry.runways[runway] = true
				}
				for _, leg := range row.legs {
					for _, runway := range cifp.RunwayEnds(leg.Fix) {
						entry.runways[runway] = true
					}
				}
				procedure.Segments = append(procedure.Segments, row.enroute...)
				procedure.Segments = append(procedure.Segments, contract.ProcedureSegment{Kind: contract.SegmentFinal, Legs: row.legs})
			}
		} else {
			procedure.Segments = terminalSegments(procedure.Kind, entry.rows, entry.runways, &procedure.AllRunways)
		}
		seenTransition := map[string]bool{}
		var enroute []contract.ProcedureSegment
		for _, row := range entry.rows {
			for _, segment := range row.enroute {
				if segment.Transition != "" {
					entry.transitions[segment.Transition] = true
				}
				if procedure.Kind != contract.ProcedureApproach && !seenTransition[segment.Transition] {
					// Every runway row repeats the procedure's enroute
					// transitions; the procedure has each once.
					seenTransition[segment.Transition] = true
					enroute = append(enroute, segment)
				}
			}
		}
		procedure.Segments = append(procedure.Segments, enroute...)
		for _, segment := range procedure.Segments {
			for _, leg := range segment.Legs {
				if procedure.Kind == contract.ProcedureSID {
					if leg.Vectored() {
						procedure.RadarVectored = true
					}
					if (leg.AltitudeRule == "+" || leg.AltitudeRule == "@") && leg.AltitudeFt > 0 &&
						(procedure.ClimbToFt == 0 || leg.AltitudeFt < procedure.ClimbToFt) {
						procedure.ClimbToFt = leg.AltitudeFt
					}
				}
			}
		}
		procedure.Runways = slices.Sorted(maps.Keys(entry.runways))
		procedure.Transitions = slices.Sorted(maps.Keys(entry.transitions))
		procedures = append(procedures, *procedure)
	}
	sort.SliceStable(procedures, func(i, j int) bool {
		if procedures[i].Kind != procedures[j].Kind {
			return procedures[i].Kind < procedures[j].Kind
		}
		return procedures[i].Ident < procedures[j].Ident
	})
	return procedures
}

// terminalSegments are a departure's or an arrival's runway transitions with
// the common route they share taken back out of them.
func terminalSegments(kind contract.ProcedureKind, rows []*navigraphProcedureRow, runways map[string]bool, all *bool) []contract.ProcedureSegment {
	var segments []contract.ProcedureSegment
	var runwayRows []*navigraphProcedureRow
	for _, row := range rows {
		if row.name == "ALL" {
			// Published for every runway: the route is the common one.
			*all = true
			segments = append(segments, contract.ProcedureSegment{Kind: contract.SegmentCommon, Legs: row.legs})
			continue
		}
		ends := cifp.RunwayEnds(row.name)
		for _, end := range ends {
			runways[end] = true
		}
		if len(ends) == 0 {
			// A helipad's departure or a transition the file names otherwise:
			// the route itself, with nothing to say about a runway.
			segments = append(segments, contract.ProcedureSegment{Kind: contract.SegmentCommon, Legs: row.legs})
			continue
		}
		runwayRows = append(runwayRows, row)
	}
	if len(runwayRows) == 0 {
		return segments
	}

	shared := 0
	if len(runwayRows) > 1 {
		shared = sharedLegs(kind, runwayRows)
	}
	var common []contract.ProcedureLeg
	for _, row := range runwayRows {
		legs := row.legs
		// Each runway keeps its own copy of the joining fix, as CIFP publishes
		// it at both ends: how the runway transition reaches it (DF from a
		// vector, TF from a fix) is the runway's, not the common route's.
		own := legs
		if shared > 0 {
			if kind == contract.ProcedureSID {
				own = legs[:len(legs)-shared+1]
				if common == nil {
					common = legs[len(legs)-shared:]
				}
			} else {
				own = legs[shared-1:]
				if common == nil {
					common = legs[:shared]
				}
			}
		}
		segments = append(segments, contract.ProcedureSegment{
			Kind: contract.SegmentRunway, Transition: row.name, Runways: cifp.RunwayEnds(row.name), Legs: own,
		})
	}
	if len(common) > 0 {
		segments = append(segments, contract.ProcedureSegment{Kind: contract.SegmentCommon, Legs: common})
	}
	return segments
}

// sharedLegs is how many legs every runway row has in common, counted from the
// end of a departure and from the start of an arrival, beginning at a fix.
func sharedLegs(kind contract.ProcedureKind, rows []*navigraphProcedureRow) int {
	shortest := len(rows[0].legs)
	for _, row := range rows[1:] {
		shortest = min(shortest, len(row.legs))
	}
	at := func(row *navigraphProcedureRow, i int) contract.ProcedureLeg {
		if kind == contract.ProcedureSID {
			return row.legs[len(row.legs)-1-i]
		}
		return row.legs[i]
	}
	n := 0
	for ; n < shortest; n++ {
		first := at(rows[0], n)
		same := first.Fix != ""
		for _, row := range rows[1:] {
			if leg := at(row, n); leg.Fix != first.Fix || leg.AltitudeFt != first.AltitudeFt || leg.AltitudeRule != first.AltitudeRule {
				same = false
				break
			}
		}
		if !same {
			break
		}
	}
	// Leave each runway at least one leg of its own, so the path through its
	// transition still exists.
	if n >= shortest {
		n = shortest - 1
	}
	return max(n, 0)
}

func openNavigraph(path string) (*sql.DB, error) {
	db, err := sql.Open("sqlite", "file:"+path+"?mode=ro&immutable=1")
	if err != nil {
		return nil, fmt.Errorf("navdata: open %s: %w", path, err)
	}
	return db, nil
}
