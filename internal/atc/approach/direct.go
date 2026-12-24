package approach

import (
	"context"
	"math"
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Cleared direct to a fix on the approach.
//
// Off a published arrival that joins the approach, every arrival was vectored,
// and the vectors were a straight line from wherever the aircraft was to a
// point beside final: never the approach the chart publishes (A47). A radar
// controller has a second way onto an approach, which is to clear the aircraft
// direct to a fix on it and let it fly the rest as published (FAA JO 7110.65
// 4-8-1, 5-9-4): "seven miles from FORRE, cleared direct FORRE, cross FORRE at
// or above four thousand, cleared RNAV runway one eight approach".
//
// 4-8-1 bounds it, and each bound is kept here:
//   - to an initial approach fix, or to the intermediate fix where the chart
//     labels one and publishes no initial approach fix — the pilot cleared to
//     an IF where an IAF exists must have been told to expect it, and this
//     position says nothing of the kind in advance;
//   - never to the final approach fix, and never to a fix that begins or lies
//     within an RF leg;
//   - at an intercept of ninety degrees or less to the course leaving the fix;
//   - at an altitude that permits a normal descent to the final approach fix,
//     which the order puts at 150 to 300 feet a mile, so never one the
//     aircraft is too high to make from there;
//   - "cleared straight-in" where the chart has a procedure turn or a hold in
//     lieu of one at the fix, because at ninety degrees or less it is not
//     flown.
//
// And it is never a climb, never below the published sector altitude or the
// lowest over the ground on the way to the fix (terrain.go), and only where the
// altitude given is separated from every other aircraft along the way to the
// fix (5-5-4). Anything else is vectors as before. The aircraft
// is taken to be able to fly direct to a fix, as every airliner and most
// light aircraft flying instruments can; nothing here says otherwise.
//
// An aircraft with an arrival to fly is vectored off it and not cleared direct,
// unless its pilot asks to go direct (#1444).

const (
	// directLeastNM is the closest to a fix an aircraft is cleared direct to
	// it: far enough to turn onto the course leaving it and come down. 4-8-1
	// asks the same five miles of the notice an IF clearance is expected with.
	directLeastNM = 5.0
	// directMostNM is the furthest: a fix the radar is working toward, not one
	// across the terminal area.
	directMostNM = 30.0
	// directMaxInterceptDeg is 4-8-1's ninety degrees.
	directMaxInterceptDeg = 90.0
)

// directJoin is a fix on the approach an aircraft can be cleared direct to.
type directJoin struct {
	fix        string
	distanceNM float64
	crossFt    int
	straightIn bool
}

// directToFix is the fix on this approach the aircraft can be cleared direct
// to, where there is one: the one named, or of those 4-8-1 allows, the one
// asking least of the turn.
func (m *Module) directToFix(ctx context.Context, input contract.Input, f final, procedure contract.Procedure, runway, named string) (directJoin, bool) {
	if m.fixes == nil || f.interceptFt <= 0 {
		return directJoin{}, false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return directJoin{}, false
	}
	role := startingRole(procedure, runway)
	best, bestTurn, found := directJoin{}, math.Inf(1), false
	transitions := append([]string{""}, procedure.Transitions...)
	for _, transition := range transitions {
		legs := procedure.Path(runway, transition)
		points, resolved := m.place(ctx, f, legs)
		if !resolved {
			continue
		}
		for i, leg := range legs {
			if leg.Role != role || leg.Fix == "" || i+1 >= len(legs) || (named != "" && leg.Fix != named) {
				continue
			}
			join, turn, allowed := m.directTo(ctx, input, f, procedure, legs, points, i)
			if allowed && turn < bestTurn {
				best, bestTurn, found = join, turn, true
			}
		}
	}
	return best, found
}

// askedDirect answers a pilot asking to go direct to a fix on the approach: the
// clearance, or the words that say it is not given, to go before the vectors
// that are. The fix they named is the one meant where the approach has it, and
// otherwise the one 4-8-1 allows, which the clearance names.
func (m *Module) askedDirect(ctx context.Context, rec *recorder, input contract.Input, f final, procedure contract.Procedure,
	runway, said string, preface contract.Words) (contract.Outcome, contract.Words, bool, error) {
	named := strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(said), " ", ""))
	if !onApproach(procedure, runway, named) {
		named = ""
	}
	if _, _, crowded := f.gapAhead(input); !crowded {
		if join, joins := m.directToFix(ctx, input, f, procedure, runway, named); joins {
			outcome, err := m.clearDirect(ctx, rec, input, f, join, procedure, runway, preface)
			return outcome, nil, true, err
		}
	}
	refused := line("unable_direct")
	if named != "" {
		refused = line("unable_direct_fix", "fix", spokenFix(named))
	}
	if preface != nil {
		refused = joined(", ", preface, refused)
	}
	return contract.Outcome{}, refused, false, nil
}

// onApproach reports a fix of that name anywhere on the approach to a runway.
func onApproach(procedure contract.Procedure, runway, fix string) bool {
	if fix == "" {
		return false
	}
	for _, transition := range append([]string{""}, procedure.Transitions...) {
		if slices.ContainsFunc(procedure.Path(runway, transition), func(leg contract.ProcedureLeg) bool { return leg.Fix == fix }) {
			return true
		}
	}
	return false
}

// startingRole is the fix an approach may be started at from a vector: an
// initial approach fix, or the intermediate fix where it publishes none.
func startingRole(procedure contract.Procedure, runway string) contract.FixRole {
	if publishes(procedure, runway, contract.FixInitialApproach) {
		return contract.FixInitialApproach
	}
	return contract.FixIntermediate
}

// publishes reports a fix of a role anywhere on the approach to a runway.
func publishes(procedure contract.Procedure, runway string, role contract.FixRole) bool {
	transitions := append([]string{""}, procedure.Transitions...)
	for _, transition := range transitions {
		for _, leg := range procedure.Path(runway, transition) {
			if leg.Role == role {
				return true
			}
		}
	}
	return false
}

// place is where each leg's fix is, in order; a leg with no fix takes the
// place of the one before it. Not resolved where a fix cannot be found.
//
// The runway is written as a fix, "RW18", and is its own threshold. Looked up by
// name it was whichever runway 18 anywhere has one in the file of fixes:
// Winnipeg's was at Chambery, and runway 08R, which is at none, kept every
// aircraft from being cleared direct to a fix on its approaches (#1444).
func (m *Module) place(ctx context.Context, f final, legs []contract.ProcedureLeg) ([][2]float64, bool) {
	points := make([][2]float64, len(legs))
	latitude, longitude := f.thresholdLat, f.thresholdLon
	for i, leg := range legs {
		if strings.HasPrefix(leg.Fix, "RW") {
			latitude, longitude = f.thresholdLat, f.thresholdLon
		} else if leg.Fix != "" {
			fix, found, err := m.fixes.Fix(ctx, leg.Fix, latitude, longitude)
			if err != nil || !found {
				return nil, false
			}
			latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
		}
		points[i] = [2]float64{latitude, longitude}
	}
	return points, true
}

// directTo is the clearance direct to the fix at legs[i], how far the
// aircraft turns to join the course leaving it, and whether 4-8-1 allows it.
func (m *Module) directTo(ctx context.Context, input contract.Input, f final, procedure contract.Procedure, legs []contract.ProcedureLeg, points [][2]float64, i int) (directJoin, float64, bool) {
	ownship := input.World.Ownship
	leg := legs[i]
	if leg.Path == "RF" || legs[i+1].Path == "RF" {
		return directJoin{}, 0, false
	}
	at := points[i]
	ownshipPosition := ownship.Position()
	distance := ownshipPosition.DistanceNM(geo.At(at[0], at[1]))
	if distance < directLeastNM || distance > directMostNM {
		return directJoin{}, 0, false
	}
	inbound := ownshipPosition.BearingTo(geo.At(at[0], at[1]))
	leaving, published := courseLeaving(f, legs, points, i)
	if !published {
		return directJoin{}, 0, false
	}
	turn := math.Abs(angleBetween(leaving, inbound))
	if turn > directMaxInterceptDeg {
		return directJoin{}, 0, false
	}
	// The altitude to cross at: the one published there, and never below the
	// sector altitude where the aircraft is or where the fix is.
	if leg.AltitudeFt <= 0 || leg.AltitudeRule == "-" {
		return directJoin{}, 0, false
	}
	cross := max(roundUpHundred(leg.AltitudeFt),
		f.floorAt(ownship.LatitudeDeg, ownship.LongitudeDeg), f.floorAt(at[0], at[1]))
	// And over the ground on the way there, which is no published route (A91).
	way := wayTo(ownship, geo.At(at[0], at[1]))
	needed := m.lowestOver(ctx, input, way.points())
	raised := !m.clears(ctx, input, cross, needed)
	cross = m.raisedOver(ctx, input, cross, needed)
	if ownship.AltitudeFtMSL < float64(cross)-100 {
		// Never a climb.
		return directJoin{}, 0, false
	}
	// A normal descent to the final approach fix from where the aircraft is.
	toFAF, reaches := milesToFinalFix(legs, points, i)
	if !reaches {
		return directJoin{}, 0, false
	}
	if ownship.AltitudeFtMSL-float64(f.interceptFt) > (distance+toFAF)*normalDescentFtPerNM {
		return directJoin{}, 0, false
	}
	if raised && float64(cross-f.interceptFt) > toFAF*normalDescentFtPerNM {
		// Kept too high by the ground to come down from the fix.
		return directJoin{}, 0, false
	}
	// Separated at that altitude along the way to the fix.
	if _, exact := m.clearLevel(ctx, input.OnHeading(inbound), cross); !exact {
		return directJoin{}, 0, false
	}
	return directJoin{
		fix: leg.Fix, distanceNM: distance, crossFt: cross,
		straightIn: reversalAt(procedure, leg.Fix),
	}, turn, true
}

// courseLeaving is the true course of the procedure leaving the fix at
// legs[i]: toward the next fix where there is one, and otherwise the course
// the next leg publishes.
func courseLeaving(f final, legs []contract.ProcedureLeg, points [][2]float64, i int) (float64, bool) {
	for j := i + 1; j < len(legs); j++ {
		if isReversal(legs[j]) {
			continue
		}
		if legs[j].Fix != "" && legs[j].Fix != legs[i].Fix {
			point := geo.At(points[i][0], points[i][1])
			return point.BearingTo(geo.At(points[j][0], points[j][1])), true
		}
		if legs[j].CourseDeg > 0 {
			return math.Mod(float64(legs[j].CourseDeg)+f.variation+360, 360), true
		}
	}
	return 0, false
}

// milesToFinalFix is the distance along the procedure from the fix at legs[i]
// to the final approach fix, which must lie after it.
func milesToFinalFix(legs []contract.ProcedureLeg, points [][2]float64, i int) (float64, bool) {
	miles := 0.0
	for j := i + 1; j < len(legs); j++ {
		point := geo.At(points[j-1][0], points[j-1][1])
		miles += point.DistanceNM(geo.At(points[j][0], points[j][1]))
		if legs[j].Role == contract.FixFinalApproach {
			return miles, true
		}
	}
	return 0, false
}

// isReversal is a procedure turn or a hold in lieu of one.
func isReversal(leg contract.ProcedureLeg) bool {
	switch leg.Path {
	case "PI", "HF", "HA", "HM":
		return true
	}
	return false
}

// reversalAt reports a procedure turn or a hold in lieu of one published at a
// fix, which a straight-in clearance says is not flown. It reads the segments
// as published, because a path through the procedure flies a fix once and
// keeps only the first leg at it.
func reversalAt(procedure contract.Procedure, fix string) bool {
	for _, segment := range procedure.Segments {
		for _, leg := range segment.Legs {
			if !leg.Missed && isReversal(leg) && leg.Fix == fix {
				return true
			}
		}
	}
	return false
}

// clearDirect is the approach clearance direct to a fix on it (5-9-4): where
// the aircraft is from the fix, the fix, the altitude to cross it at, and the
// approach.
func (m *Module) clearDirect(ctx context.Context, rec *recorder, input contract.Input, f final,
	join directJoin, procedure contract.Procedure, runway string, preface contract.Words) (contract.Outcome, error) {
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(procedure.Approach),
		Ident: procedure.Ident, Runway: runway, SpeedKts: m.finalSpeed(ctx, input, f),
		Curved: curvedFinal(procedure), From: join.fix, FromFt: join.crossFt, OffRoute: true,
	}
	clearance.Phrase = contract.PhraseOf(directApproachWords(input.Flight.Callsign, join, clearance.SpeedKts, procedure, runway))
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// directApproachWords is "seven miles from FORRE, cleared direct FORRE, cross
// FORRE at or above four thousand, cleared RNAV runway one eight approach".
func directApproachWords(callsign string, join directJoin, speedKts int, procedure contract.Procedure, runway string) contract.Words {
	fix := spokenFix(join.fix)
	cleared := "cleared_approach"
	if join.straightIn {
		cleared = "cleared_straight_in"
	}
	parts := []contract.Words{
		line("distance_from", "distance", spokenDistance(join.distanceNM), "fix", fix),
		line("cleared_direct", "fix", fix),
		line("cross_at_or_above", "fix", fix, "level", spokenAltitude(join.crossFt)),
		line(cleared, "approach", approachRunway(approachName(procedure), runway)),
	}
	if speedKts > 0 {
		parts = append(parts, knotsToFiveMile(speedKts))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}
