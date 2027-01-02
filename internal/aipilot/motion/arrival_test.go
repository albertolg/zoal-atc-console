package motion

import (
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// O'Hare's WATSN4: north along the lake to CENAK and then west until told otherwise.
var (
	ohare  = At(41.9786, -87.9048)
	watsn  = At(41.283453, -86.035336)
	cenak  = At(41.996111, -86.975278)
	watsn4 = []Leg{
		{Path: "IF", Fix: watsn, HasFix: true, AltitudeFt: 18000, AltitudeRule: "+"},
		{Path: "TF", Fix: At(41.342575, -86.543100), HasFix: true},
		{Path: "TF", Fix: At(41.400000, -86.692778), HasFix: true},
		{Path: "TF", Fix: At(41.535556, -86.781389), HasFix: true},
		{Path: "TF", Fix: At(41.656667, -86.793333), HasFix: true},
		{Path: "TF", Fix: At(41.773972, -86.808383), HasFix: true},
		{Path: "TF", Fix: At(41.865833, -86.829444), HasFix: true},
		{Path: "TF", Fix: cenak, HasFix: true},
		{Path: "VM", Fix: ohare, HasFix: true, CourseDeg: 266},
	}
)

type lakeField struct {
	field
	legs []Leg
}

func (l *lakeField) Procedure(string, string, string) ([]Leg, bool) { return l.legs, true }

func clearedVia(kind contract.ElementKind, latitude, longitude, heading, altitudeFt, knots float64) *Flight {
	f := Airborne(State{Position: At(latitude, longitude), AltitudeFt: altitudeFt, HeadingDeg: heading, GroundspeedKts: knots}, a320)
	// The filed route has the arrival's fixes in it.
	f.Toward(ohare)
	f.Route([]Point{watsn, cenak})
	f.Obey([]contract.Element{{Kind: kind, Procedure: "WATSN4"}}, "KORD", &lakeField{legs: watsn4})
	return f
}

// At a simulated O'Hare these were put in the air on the last miles of the WATSN4, were
// cleared via it, and turned round for its first fix, up to 69 miles behind them.
func TestAnArrivalIsJoinedWhereTheAircraftIs(t *testing.T) {
	for name, at := range map[string][5]float64{
		"AAL423":  {41.9709, -87.2144, 265.9, 9800, 282},
		"JIA5221": {41.9209, -87.0515, 267.2, 9000, 252},
		"AAL2644": {41.9779, -87.2586, 261.2, 9900, 260},
		"UAL2414": {41.9436, -87.1523, 266.3, 9900, 250},
		"UAL2465": {41.9190, -87.0023, 271.1, 10000, 329},
		"ENY3413": {41.9794, -87.2368, 263.4, 9900, 291},
		"ENY3398": {41.6086, -86.6972, 282.0, 14157, 367},
		"UAL1793": {41.4307, -86.3240, 285.1, 21117, 394},
		// Flown straight at the field, well west of the arrival.
		"AAL2476": {41.5795, -87.2950, 315.7, 36000, 450},
	} {
		for _, kind := range []contract.ElementKind{contract.ElementClearedArrival, contract.ElementDescendVia} {
			t.Run(name+" "+string(kind), func(t *testing.T) {
				f := clearedVia(kind, at[0], at[1], at[2], at[3], at[4])
				turned := 0.0
				from, nearest := DistanceNM(f.State.Position, watsn), math.Inf(1)
				advance(f, 600, func(f *Flight) bool {
					nearest = min(nearest, DistanceNM(f.State.Position, watsn))
					turned = max(turned, math.Abs(AngleDiff(at[2], f.State.HeadingDeg)))
					return DistanceNM(f.State.Position, ohare) < 15
				})
				assert.Greater(t, nearest, from-5, "it does not go back")
				if at[0] > 41.9 {
					assert.Less(t, turned, 45.0, "past the last fix it flies on")
				}
				assert.Less(t, DistanceNM(f.State.Position, ohare), DistanceNM(At(at[0], at[1]), ohare), "it comes nearer the field")
			})
		}
	}
}

// One that has not come to it flies all of it, whichever way it happens to be pointing.
func TestAnArrivalIsFlownFromItsStartByOneNotYetOnIt(t *testing.T) {
	before := At(41.18, -85.48)
	for name, heading := range map[string]float64{"on the way there": 283, "turning": 100} {
		t.Run(name, func(t *testing.T) {
			f := clearedVia(contract.ElementClearedArrival, before.LatitudeDeg, before.LongitudeDeg, heading, 24000, 420)
			advance(f, 1200, func(f *Flight) bool { return DistanceNM(f.State.Position, watsn) < 1 })
			require.Less(t, DistanceNM(f.State.Position, watsn), 1.0)
		})
	}
	// RPA4541 was cleared via the TRTLL6 138 miles before it, pointing away.
	t.Run("far off, pointing away", func(t *testing.T) {
		f := clearedVia(contract.ElementClearedArrival, 43.5, -85.5, 45, 24000, 420)
		advance(f, 2400, func(f *Flight) bool { return DistanceNM(f.State.Position, watsn) < 1 })
		require.Less(t, DistanceNM(f.State.Position, watsn), 1.0)
	})
	t.Run("abeam it, on the way to the start", func(t *testing.T) {
		f := clearedVia(contract.ElementClearedArrival, 41.75, -86.55, 141, 24000, 420)
		advance(f, 1200, func(f *Flight) bool { return DistanceNM(f.State.Position, watsn) < 1 })
		require.Less(t, DistanceNM(f.State.Position, watsn), 1.0)
	})
}

// A vector across the arrival, or a clearance given again, does not send it back.
func TestAnArrivalClearedAgainIsFlownOn(t *testing.T) {
	for name, heading := range map[string]float64{"along it": 355, "off it on a vector": 60, "turned round": 175} {
		t.Run(name, func(t *testing.T) {
			f := clearedVia(contract.ElementDescendVia, 41.70, -86.80, heading, 19000, 380)
			advance(f, 900, func(f *Flight) bool { return DistanceNM(f.State.Position, cenak) < 1 })
			require.Less(t, DistanceNM(f.State.Position, cenak), 1.0)
		})
	}
}

// Where the arrival ends at a fix there is no heading to fly on from it, and the filed
// route's fixes behind are let go of too: it goes on to the field.
func TestAnArrivalFlownPastItsEndIsLeftForTheField(t *testing.T) {
	f := Airborne(State{Position: At(41.18, -85.48), AltitudeFt: 9800, HeadingDeg: 283, GroundspeedKts: 280}, a320)
	f.Toward(ohare)
	var filed []Point
	for _, leg := range watsn4[:8] {
		filed = append(filed, leg.Fix)
	}
	f.Route(filed)
	f.State.Position, f.State.HeadingDeg = At(41.70, -87.60), 290.0
	f.Obey([]contract.Element{{Kind: contract.ElementClearedArrival, Procedure: "WATSN4"}}, "KORD", &lakeField{legs: watsn4[:8]})
	from, nearest := DistanceNM(f.State.Position, cenak), math.Inf(1)
	advance(f, 600, func(f *Flight) bool {
		nearest = min(nearest, DistanceNM(f.State.Position, cenak))
		return DistanceNM(f.State.Position, ohare) < 5
	})
	assert.Greater(t, nearest, from-5)
	assert.Less(t, DistanceNM(f.State.Position, ohare), 5.0)
}

// The altitudes of the fixes behind are behind it too.
func TestAnArrivalJoinedPartOfTheWayIsDescendedViaFromThere(t *testing.T) {
	f := Airborne(State{Position: Destination(starA, 180, 20), AltitudeFt: 22000, HeadingDeg: 180, GroundspeedKts: 420}, a320)
	f.Obey([]contract.Element{{Kind: contract.ElementDescendVia, Procedure: "DNVIA1"}}, "KSAN", &arrivalField{})
	assert.LessOrEqual(t, passing(t, f, starB), 16500.0)
	assert.InDelta(t, 11000, passing(t, f, starC), 50)
	fliesOnTheSame(t, f, 300, nil)
}

// The HLYWD1 into Los Angeles, which aircraft from the south east come onto at AVATR.
var (
	hlywd  = At(34.104236, -116.298786)
	bruen  = At(34.073153, -116.588392)
	avatr  = At(34.045189, -116.887986)
	hlywd1 = []Leg{
		{Path: "IF", Fix: hlywd, HasFix: true, AltitudeFt: 32000, AltitudeRule: "-"},
		{Path: "TF", Fix: bruen, HasFix: true, AltitudeFt: 30000, AltitudeRule: "B"},
		{Path: "TF", Fix: avatr, HasFix: true, AltitudeFt: 24000, AltitudeRule: "B"},
		{Path: "TF", Fix: At(34.026664, -117.031017), HasFix: true, AltitudeFt: 17000, AltitudeRule: "+"},
		{Path: "TF", Fix: At(34.003139, -117.229119), HasFix: true, AltitudeFt: 15000, AltitudeRule: "+"},
	}
)

// viaAvatr is an aircraft on the way from WLVRN to AVATR, which filed that arrival, as
// the console that flies it on from a snapshot has it.
func viaAvatr(t *testing.T, filed string, s State) *Flight {
	t.Helper()
	f := Airborne(s, a320)
	f.Toward(At(33.9425, -118.408))
	route := []Point{At(33.799828, -113.803158)}
	for _, leg := range hlywd1[2:] {
		route = append(route, leg.Fix)
	}
	f.Route(route)
	f.JoinArrival(filed, avatr)
	return twin(t, f)
}

func viaHLYWD1(f *Flight, kind contract.ElementKind) {
	f.Obey([]contract.Element{{Kind: kind, Procedure: "HLYWD1"}}, "KLAX", &lakeField{legs: hlywd1})
}

// Abeam HLYWD, which was not on their route, three arrivals at a simulated Los Angeles
// (klax/10, 1 January 2027) turned for it on "descend via the HLYWD1" and circled it.
func TestAnArrivalIsJoinedWhereTheFiledRouteJoinsIt(t *testing.T) {
	for name, s := range map[string]State{
		"SKW3502": {Position: At(34.0068, -116.3327), HeadingDeg: 275, GroundspeedKts: 420, AltitudeFt: 30000},
		"EJA507":  {Position: At(33.9977, -116.2188), HeadingDeg: 275.1, GroundspeedKts: 420, AltitudeFt: 32000},
		"SWA2521": {Position: At(34.0071, -116.3380), HeadingDeg: 275, GroundspeedKts: 450, AltitudeFt: 29500},
	} {
		for _, kind := range []contract.ElementKind{contract.ElementClearedArrival, contract.ElementDescendVia} {
			t.Run(name+" "+string(kind), func(t *testing.T) {
				// Filed with the revision before.
				f := viaAvatr(t, "HLYWD9", s)
				viaHLYWD1(f, kind)
				advance(f, 30, nil)
				// Said again, it changes nothing.
				viaHLYWD1(f, kind)
				turned := 0.0
				advance(f, 600, func(f *Flight) bool {
					turned = max(turned, math.Abs(AngleDiff(s.HeadingDeg, f.State.HeadingDeg)))
					return DistanceNM(f.State.Position, avatr) < 1
				})
				require.Less(t, DistanceNM(f.State.Position, avatr), 1.0)
				assert.Less(t, turned, 20.0)
				if name == "SKW3502" && kind == contract.ElementDescendVia {
					assert.LessOrEqual(t, f.State.AltitudeFt, 24000.0, "down to what AVATR publishes")
				}
			})
		}
	}
}

// Another arrival than the one filed is flown from its start, though the filed route
// meets it part of the way along.
func TestAnotherArrivalThanTheOneFiledIsFlownWhole(t *testing.T) {
	f := viaAvatr(t, "MDNYT2", State{Position: At(33.95, -115.5), HeadingDeg: 275, GroundspeedKts: 420, AltitudeFt: 32000})
	viaHLYWD1(f, contract.ElementDescendVia)
	for _, fix := range []Point{hlywd, bruen, avatr} {
		passing(t, f, fix)
	}
}

// "Proceed direct BRUEN, descend via the HLYWD1."
func TestAnArrivalIsJoinedAtTheFixTheAircraftIsSentDirectTo(t *testing.T) {
	f := viaAvatr(t, "HLYWD1", State{Position: At(33.99, -116.0), HeadingDeg: 275, GroundspeedKts: 420, AltitudeFt: 32000})
	f.Direct(bruen)
	viaHLYWD1(f, contract.ElementDescendVia)
	assert.LessOrEqual(t, passing(t, f, bruen), 30000.0)
	passing(t, f, avatr)
}
