package approach

import (
	"context"
	"math"
	"slices"
	"strings"
	"unicode"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Clearing the approach from the arrival.
//
// An arrival whose runway transition ends where a transition of the approach
// begins flows into the approach on a published path, so it needs no vectors.
// An aircraft on such a route is cleared for the approach from it, with an
// altitude to maintain until it reaches a segment that publishes one (FAA JO
// 7110.65 4-8-1): "maintain seven thousand three hundred until UU922, cleared
// ILS runway two zero right approach".

// arrivalLateralNM is how far from its arrival's path an aircraft can be and
// still be flying it.
const arrivalLateralNM = 5.0

// arrivalJoin is how the arrival this aircraft filed joins the approach: the
// arrival, the approach transition it flows into, and the fix to maintain an
// altitude until — the first ahead of the aircraft that publishes one.
type arrivalJoin struct {
	arrival    contract.Procedure
	approach   contract.Procedure
	transition string
	until      string
	untilFt    int
}

// joinsFromArrival is the approach this aircraft can be cleared for from the
// arrival it is flying, where that arrival's runway transition ends at the
// start of a transition of an approach to this runway of the kind chosen.
func (m *Module) joinsFromArrival(ctx context.Context, input contract.Input, field contract.Airport,
	runway string, chosen contract.Procedure, cleared string) (arrivalJoin, bool) {
	if m.fixes == nil {
		return arrivalJoin{}, false
	}
	// The arrival the centre cleared the aircraft for comes before the one the
	// pilot filed, because a centre assigns the arrival that serves the runway
	// in use.
	arrival, filed := m.arrivalFor(ctx, input, field, cleared)
	if !filed {
		return arrivalJoin{}, false
	}
	legs := arrival.Path(runway, "")
	end := ""
	for _, leg := range legs {
		if leg.Fix != "" {
			end = leg.Fix
		}
	}
	if end == "" {
		return arrivalJoin{}, false
	}
	var approach contract.Procedure
	for _, candidate := range field.Approaches(runway) {
		if candidate.Approach != chosen.Approach || authorisationRequired(candidate) {
			continue
		}
		for _, transition := range candidate.Transitions {
			if strings.EqualFold(transition, end) {
				approach = candidate
			}
		}
	}
	if approach.Ident == "" {
		return arrivalJoin{}, false
	}
	until, untilFt, flying := m.aheadOnArrival(ctx, input.World.Ownship, field, legs)
	if !flying {
		return arrivalJoin{}, false
	}
	return arrivalJoin{arrival: arrival, approach: approach, transition: end, until: until, untilFt: untilFt}, true
}

// tooHighToJoin reports an aircraft that would have to come down faster than a normal
// descent to be where the final is joined by the final approach fix, along the arrival
// and the approach. One whose way cannot be measured is not known to be.
func (m *Module) tooHighToJoin(ctx context.Context, state State, input contract.Input, f final, join arrivalJoin, runway string) bool {
	points, nearest, flying := m.alongArrival(ctx, input.World.Ownship, f.field, join.arrival.Path(runway, ""))
	legs := join.approach.Path(runway, join.transition)
	places, placed := m.place(ctx, f, legs)
	if !flying || !placed {
		return false
	}
	miles, reaches := milesToFinalFix(legs, places, 0)
	if !reaches {
		return false
	}
	here, toFinalFix := input.World.Ownship.Position(), miles
	kept := 0.0
	for _, ahead := range points[nearest+1:] {
		fix := geo.At(ahead.latitude, ahead.longitude)
		miles += here.DistanceNM(fix)
		here = fix
		if strings.EqualFold(ahead.leg.Fix, join.until) {
			kept = miles - toFinalFix
		}
	}
	if input.World.Ownship.AltitudeFtMSL-float64(f.interceptFt) > miles*normalDescentFtPerNM {
		return true
	}
	// Kept up by traffic as far as the fix named, it has the rest of the way.
	published := m.publishedUntil(input, f, join)
	held := m.levelUntilFix(ctx, state, input, published)
	return held > published && float64(held-f.interceptFt) > (miles-kept)*normalDescentFtPerNM
}

// filedArrival is the arrival the filed route ends on, published by this
// field: the last word of the route that names one of its STARs.
func filedArrival(field contract.Airport, route string) (contract.Procedure, bool) {
	words := strings.Fields(strings.ToUpper(route))
	for _, word := range slices.Backward(words) {
		for _, procedure := range field.Procedures {
			if procedure.Kind == contract.ProcedureSTAR && strings.EqualFold(procedure.Ident, word) {
				return procedure, true
			}
		}
	}
	return contract.Procedure{}, false
}

// arrivalFor is the arrival this aircraft is flying into this field: the one
// the centre cleared it for, where it said, before the one the pilot filed.
func (m *Module) arrivalFor(ctx context.Context, input contract.Input, field contract.Airport, cleared string) (contract.Procedure, bool) {
	if arrival, published := filedArrival(field, cleared); published {
		return arrival, true
	}
	if m.plans == nil {
		return contract.Procedure{}, false
	}
	plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID)
	if err != nil || !found {
		return contract.Procedure{}, false
	}
	return filedArrival(field, plan.Route)
}

// onArrival is the arrival this aircraft is flying to a runway, as points, and
// the segment of it the aircraft is on. Not flying where it filed none, was
// cleared on none, or is off its path.
func (m *Module) onArrival(ctx context.Context, state State, input contract.Input, field contract.Airport, runway string) ([]arrivalPoint, int, bool) {
	if m.fixes == nil {
		return nil, 0, false
	}
	arrival, filed := m.arrivalFor(ctx, input, field, handedArrival(state, field.ICAO))
	if !filed {
		return nil, 0, false
	}
	return m.alongArrival(ctx, input.World.Ownship, field, arrival.Path(runway, ""))
}

// arrivalPoint is a fix on an arrival's path, where it is.
type arrivalPoint struct {
	leg                 contract.ProcedureLeg
	latitude, longitude float64
}

// alongArrival is the arrival's path as points, and the segment of it the
// aircraft is on: the start of the nearest leg, within arrivalLateralNM of it.
// Not flying it where the path cannot be drawn or the aircraft is off it.
func (m *Module) alongArrival(ctx context.Context, ownship contract.AircraftState, field contract.Airport,
	legs []contract.ProcedureLeg) ([]arrivalPoint, int, bool) {
	var points []arrivalPoint
	latitude, longitude := field.LatitudeDeg, field.LongitudeDeg
	for _, leg := range legs {
		if leg.Fix == "" {
			continue
		}
		fix, found, err := m.fixes.Fix(ctx, leg.Fix, latitude, longitude)
		if err != nil || !found {
			return nil, 0, false
		}
		if n := len(points); n > 0 && strings.EqualFold(points[n-1].leg.Fix, leg.Fix) {
			// A path ending "from the fix" names it twice (PETLU, then FM
			// from PETLU): one point, with what either leg publishes.
			if leg.SpeedKts > 0 {
				points[n-1].leg.SpeedKts, points[n-1].leg.SpeedRule = leg.SpeedKts, leg.SpeedRule
			}
			continue
		}
		points = append(points, arrivalPoint{leg: leg, latitude: fix.LatitudeDeg, longitude: fix.LongitudeDeg})
		latitude, longitude = fix.LatitudeDeg, fix.LongitudeDeg
	}
	if len(points) < 2 {
		return nil, 0, false
	}
	nearest, nearestNM := -1, math.Inf(1)
	for i := 0; i+1 < len(points); i++ {
		a, b := points[i], points[i+1]
		if nm := segmentNM(ownship.LatitudeDeg, ownship.LongitudeDeg, a.latitude, a.longitude, b.latitude, b.longitude); nm < nearestNM {
			nearest, nearestNM = i, nm
		}
	}
	if nearest < 0 || nearestNM > arrivalLateralNM {
		return nil, 0, false
	}
	return points, nearest, true
}

// aheadOnArrival reports an aircraft flying the arrival — within
// arrivalLateralNM of its path and not past its end — and the first fix ahead
// of it that publishes an altitude, with that altitude.
func (m *Module) aheadOnArrival(ctx context.Context, ownship contract.AircraftState, field contract.Airport,
	legs []contract.ProcedureLeg) (string, int, bool) {
	points, nearest, flying := m.alongArrival(ctx, ownship, field, legs)
	if !flying {
		return "", 0, false
	}
	for _, ahead := range points[nearest+1:] {
		if ahead.leg.AltitudeFt > 0 && ahead.leg.AltitudeRule != "-" {
			return ahead.leg.Fix, ahead.leg.AltitudeFt, true
		}
	}
	end := points[len(points)-1]
	return end.leg.Fix, 0, true
}

// segmentNM is how far a point is from the segment between two others.
func segmentNM(latitude, longitude, aLat, aLon, bLat, bLon float64) float64 {
	point := geo.At(aLat, aLon)
	bx, by := point.OffsetMeters(geo.At(bLat, bLon))
	start := geo.At(aLat, aLon)
	px, py := start.OffsetMeters(geo.At(latitude, longitude))
	length := bx*bx + by*by
	t := 0.0
	if length > 0 {
		t = math.Max(0, math.Min(1, (px*bx+py*by)/length))
	}
	return math.Hypot(px-t*bx, py-t*by) / metersPerNauticalMile
}

// publishedUntil is the altitude published to be kept until a segment that publishes
// one, never below the sector's.
func (m *Module) publishedUntil(input contract.Input, f final, join arrivalJoin) int {
	ownship := input.World.Ownship
	maintain := max(f.sectorAt(ownship.LatitudeDeg, ownship.LongitudeDeg), roundUpHundred(join.untilFt))
	// Never a climb. An aircraft already below the floor here was put there by somebody
	// with the minimum vectoring altitude, which this console does not have.
	return min(maintain, int(math.Round(ownship.AltitudeFtMSL/100)*100))
}

// clearFromArrival clears the approach from the arrival the aircraft is on,
// at an altitude it holds until a segment that publishes one.
func (m *Module) clearFromArrival(ctx context.Context, rec *recorder, state State, input contract.Input, f final,
	join arrivalJoin, runway string, preface contract.Words) (contract.Outcome, error) {
	maintain := m.levelUntilFix(ctx, state, input, m.publishedUntil(input, f, join))
	clearance := Clearance{
		ID: input.TransmissionID(), Kind: string(join.approach.Approach),
		Ident: join.approach.Ident, Runway: runway, SpeedKts: m.finalSpeed(ctx, input, f),
	}
	if maintain > 0 && join.until != "" {
		until := m.altitudeAt(ctx, input, maintain)
		clearance.Until = &until
	}
	clearance.Phrase = contract.PhraseOf(arrivalApproachWords(input.Flight.Callsign, maintain, join.until,
		clearance.SpeedKts, join.approach, runway, m.airportFor(ctx, input)))
	rec.Add(eventApproachCleared, approachCleared{Clearance: clearance})
	return rec.instruct(input, contract.CategoryClearance, contract.Prefaced(clearance.Words(), preface), clearance.elements(),
		readbacks.Arm(clearance.ID, input.Since()))
}

// arrivalApproachWords is the approach clearance for an aircraft on a
// published route that joins it: "maintain seven thousand three hundred until
// UU922, cleared ILS runway two zero right approach".
func arrivalApproachWords(callsign string, altitudeFt int, until string, speedKts int,
	procedure contract.Procedure, runway string, field contract.Airport) contract.Words {
	var parts []contract.Words
	if altitudeFt > 0 && until != "" {
		parts = append(parts, line("until_fix", "instruction", assignWords(verbMaintain, altitudeFt, field), "fix", spokenFix(until)))
	}
	parts = append(parts, line("cleared_approach", "approach", approachRunway(approachName(procedure), runway)))
	if speedKts > 0 {
		parts = append(parts, knotsToFiveMile(speedKts))
	}
	return address(callsign, then(joined(", ", parts...), "."))
}

// spokenFix is a fix as it is said: a five-letter name as a word, and anything
// with a digit in it letter by letter and digit by digit — "UU922" is "Uniform
// Uniform niner two two".
func spokenFix(ident string) string {
	ident = strings.ToUpper(strings.TrimSpace(ident))
	if !strings.ContainsFunc(ident, unicode.IsDigit) {
		return ident
	}
	return contract.SpellOut(ident)
}

// handedArrival is the arrival the centre handed this aircraft over on, at
// this field, or nothing.
func handedArrival(state State, facility string) string {
	if state.HandedArrival == "" || !strings.EqualFold(state.HandedArrivalAt, facility) {
		return ""
	}
	return state.HandedArrival
}
