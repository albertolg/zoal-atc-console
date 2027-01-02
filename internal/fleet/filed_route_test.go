package fleet

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// fixesByName answers a fix lookup with the candidate of that name nearest
// the point asked from, as navdata does, and knows no airports.
type fixesByName map[string][]navdata.Fix

func (fixesByName) Airport(context.Context, string) (*navdata.Airport, bool, error) {
	return nil, false, nil
}

// routeData is fixes and the airports whose procedures a route names.
type routeData struct {
	fixesByName
	airports map[string]*navdata.Airport
}

func (r *routeData) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	airport, found := r.airports[icao]
	return airport, found, nil
}

func (f fixesByName) Fix(_ context.Context, ident string, lat, lon float64) (navdata.Fix, bool, error) {
	best, found, bestNM := navdata.Fix{}, false, 0.0
	for _, fix := range f[ident] {
		away := motion.DistanceNM(motion.At(lat, lon), motion.At(fix.LatitudeDeg, fix.LongitudeDeg))
		if !found || away < bestNM {
			best, found, bestNM = fix, true, away
		}
	}
	return best, found, nil
}

// A timetable route is a string; filed, it is its places in order, each the
// one of its name nearest the point before it. DCT, the procedure's name and a
// planner's speed and level are not places.
func TestATimetableRouteIsFiledAsItsPlaces(t *testing.T) {
	finder := fixesByName{
		"TIPAN": {{Ident: "TIPAN", LatitudeDeg: 62.0, LongitudeDeg: 7.0}},
		"WECOW": {{Ident: "WECOW", LatitudeDeg: 58.0, LongitudeDeg: 5.5}},
		// Two LARDIs: the one on the way, and one across the world.
		"LARDI": {
			{Ident: "LARDI", LatitudeDeg: -33.0, LongitudeDeg: 151.0},
			{Ident: "LARDI", LatitudeDeg: 55.0, LongitudeDeg: 5.0},
		},
		"TOPPA": {{Ident: "TOPPA", LatitudeDeg: 53.0, LongitudeDeg: 4.8}},
	}
	origin := motion.At(62.56, 6.11) // ENAL

	fixes := filedRouteFixes(context.Background(), finder, origin, "TIPAN DCT WECOW/N0450F350 DCT LARDI DCT TOPPA TOPP2A", routeEnds{})

	var idents []string
	for _, fix := range fixes {
		idents = append(idents, fix.Ident)
	}
	assert.Equal(t, []string{"TIPAN", "WECOW", "LARDI", "TOPPA"}, idents)
	assert.InDelta(t, 55.0, fixes[2].LatDeg, 1e-9, "the LARDI on the way")
}

// A name navdata only knows far from the route is not the fix filed.
func TestARouteFixFarAwayIsNotFiled(t *testing.T) {
	finder := fixesByName{"SEL": {{Ident: "SEL", LatitudeDeg: -32.0, LongitudeDeg: 116.0}}}
	assert.Empty(t, filedRouteFixes(context.Background(), finder, motion.At(37.46, 126.44), "SEL", routeEnds{}))
}

func TestAnEmptyRouteFilesNoPlaces(t *testing.T) {
	assert.Empty(t, filedRouteFixes(context.Background(), fixesByName{}, motion.At(45, -75), "", routeEnds{}))
}

// The departure and arrival a route names are their fixes: off the runway the
// flight used and onto the transition the route names beside each.
func TestTheProceduresARouteNamesAreFiledAsTheirFixes(t *testing.T) {
	fix := func(ident string, lat, lon float64) []navdata.Fix {
		return []navdata.Fix{{Ident: ident, LatitudeDeg: lat, LongitudeDeg: lon}}
	}
	leg := func(fix string) contract.ProcedureLeg { return contract.ProcedureLeg{Fix: fix, Path: "TF"} }
	data := routeData{
		fixesByName: fixesByName{
			"DEP05": fix("DEP05", 43.75, -79.55), "DEP23": fix("DEP23", 43.65, -79.70),
			"GOPUP": fix("GOPUP", 43.60, -80.20), "HOCKE": fix("HOCKE", 43.26, -82.71),
			"OTHER": fix("OTHER", 44.00, -80.00), "WYNDE": fix("WYNDE", 42.46, -87.11),
			"ARRIN": fix("ARRIN", 42.20, -87.60), "FINAL": fix("FINAL", 42.05, -87.80),
		},
		airports: map[string]*navdata.Airport{
			"CYYZ": {LatitudeDeg: 43.68, LongitudeDeg: -79.63, Procedures: []contract.Procedure{{
				Kind: contract.ProcedureSID, Ident: "GOPUP4",
				Segments: []contract.ProcedureSegment{
					{Kind: contract.SegmentRunway, Transition: "RW05", Runways: []string{"05"},
						Legs: []contract.ProcedureLeg{{Path: "VA"}, leg("DEP05")}},
					{Kind: contract.SegmentRunway, Transition: "RW23", Runways: []string{"23"},
						Legs: []contract.ProcedureLeg{leg("DEP23")}},
					{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{leg("GOPUP")}},
					{Kind: contract.SegmentEnroute, Transition: "HOCKE", Legs: []contract.ProcedureLeg{leg("GOPUP"), leg("HOCKE")}},
					{Kind: contract.SegmentEnroute, Transition: "OTHER", Legs: []contract.ProcedureLeg{leg("OTHER")}},
				},
			}}},
			"KORD": {LatitudeDeg: 41.98, LongitudeDeg: -87.90, Procedures: []contract.Procedure{{
				Kind: contract.ProcedureSTAR, Ident: "WYNDE2",
				Segments: []contract.ProcedureSegment{
					{Kind: contract.SegmentEnroute, Transition: "WYNDE", Legs: []contract.ProcedureLeg{leg("WYNDE"), leg("ARRIN")}},
					{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{leg("ARRIN"), leg("FINAL")}},
				},
			}}},
		},
	}
	ends := routeEnds{Origin: "CYYZ", Destination: "KORD", DepartureRunway: "05", ArrivalRunway: "28C"}

	fixes := filedRouteFixes(context.Background(), &data, motion.At(43.68, -79.63), "GOPUP4 HOCKE DCT WYNDE WYNDE2", ends)

	var idents []string
	for _, fix := range fixes {
		idents = append(idents, fix.Ident)
	}
	assert.Equal(t, []string{"DEP05", "GOPUP", "HOCKE", "WYNDE", "ARRIN", "FINAL"}, idents,
		"runway 05's way out, the HOCKE transition, and the arrival from WYNDE")

	unknown := filedRouteFixes(context.Background(), &data, motion.At(43.68, -79.63), "GOPUP4 HOCKE DCT WYNDE WYNDE2",
		routeEnds{Origin: "CYYZ", Destination: "KORD"})
	idents = nil
	for _, fix := range unknown {
		idents = append(idents, fix.Ident)
	}
	assert.Equal(t, []string{"GOPUP", "HOCKE", "WYNDE", "ARRIN", "FINAL"}, idents, "no runway: the common route alone")

	assert.Equal(t, []string{"HOCKE", "WYNDE"}, func() (out []string) {
		for _, fix := range filedRouteFixes(context.Background(), &data, motion.At(43.68, -79.63), "GOPUP4 HOCKE DCT WYNDE WYNDE2", routeEnds{}) {
			out = append(out, fix.Ident)
		}
		return out
	}(), "with no fields to read procedures from, the places alone, as before")
}

// EXTAN7 off Denver goes on past EXTAN to CABET and SHAYK, and UAL2637's route
// left it at EXTAN for TXC. Drawn whole, the flight went 109 NM on to SHAYK,
// turned round and came back to EXTAN. CLASH5 is the same at its other end:
// SKW5391's route joined it at ROOTZ, and drawn whole it went back to CLASH.
// Positions are the simulator's.
func TestAProcedureIsFiledOnlyAsFarAsTheRouteFollowsIt(t *testing.T) {
	leg := func(fix string) contract.ProcedureLeg { return contract.ProcedureLeg{Fix: fix, Path: "TF"} }
	legs := func(fixes ...string) (out []contract.ProcedureLeg) {
		for _, fix := range fixes {
			out = append(out, leg(fix))
		}
		return out
	}
	places := fixesByName{}
	for ident, at := range map[string][2]float64{
		"EXTAN": {39.7433, -103.7572}, "CABET": {39.5942, -102.0108}, "SHAYK": {39.5456, -101.4095},
		"TXC": {39.6983, -103.2149}, "AVNEW": {39.5190, -104.4222}, "CLASH": {39.2864, -103.6989},
		"EVRLY": {39.4417, -103.9932}, "JURKY": {39.5555, -104.1908}, "ROOTZ": {39.6939, -104.5500},
		"RPIDS": {39.7429, -104.6468},
	} {
		places[ident] = []navdata.Fix{{Ident: ident, LatitudeDeg: at[0], LongitudeDeg: at[1]}}
	}
	data := routeData{fixesByName: places, airports: map[string]*navdata.Airport{
		"KDEN": {LatitudeDeg: 39.8617, LongitudeDeg: -104.6731, Procedures: []contract.Procedure{
			{Kind: contract.ProcedureSID, Ident: "EXTAN7", Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentCommon, Legs: legs("EXTAN", "CABET", "SHAYK")},
			}},
			{Kind: contract.ProcedureSID, Ident: "ROUND1", Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentCommon, Legs: legs("EXTAN", "CABET", "TXC", "EXTAN", "SHAYK")},
			}},
			{Kind: contract.ProcedureSTAR, Ident: "CLASH5", Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentCommon, Legs: legs("CLASH", "EVRLY")},
				{Kind: contract.SegmentRunway, Transition: "RW16R", Runways: []string{"16R"},
					Legs: legs("EVRLY", "JURKY", "ROOTZ", "RPIDS")},
			}},
		}},
	}}
	for _, filed := range []struct {
		name, route string
		ends        routeEnds
		want        []string
	}{
		{"left short of its end", "EXTAN7 EXTAN DCT TXC", routeEnds{Origin: "KDEN"}, []string{"EXTAN", "TXC"}},
		{"flown to its end", "EXTAN7 SHAYK", routeEnds{Origin: "KDEN"}, []string{"EXTAN", "CABET", "SHAYK"}},
		{"left for a fix it does not pass", "EXTAN7 TXC", routeEnds{Origin: "KDEN"}, []string{"EXTAN", "CABET", "SHAYK", "TXC"}},
		{"published round a loop", "ROUND1 EXTAN DCT AVNEW", routeEnds{Origin: "KDEN"}, []string{"EXTAN", "CABET", "TXC", "EXTAN", "AVNEW"}},
		{"joined past its start", "AVNEW DCT ROOTZ CLASH5", routeEnds{Destination: "KDEN", ArrivalRunway: "16R"}, []string{"AVNEW", "ROOTZ", "RPIDS"}},
		{"joined at its start", "SHAYK DCT CLASH CLASH5", routeEnds{Destination: "KDEN", ArrivalRunway: "16R"}, []string{"SHAYK", "CLASH", "EVRLY", "JURKY", "ROOTZ", "RPIDS"}},
	} {
		t.Run(filed.name, func(t *testing.T) {
			var idents []string
			for _, fix := range filedRouteFixes(context.Background(), &data, motion.At(39.8617, -104.6731), filed.route, filed.ends) {
				idents = append(idents, fix.Ident)
			}
			assert.Equal(t, filed.want, idents)
		})
	}
}

// A procedure is revised by its number, and a route recorded against one cycle
// names that cycle's revision. The one revision of the name is the procedure
// filed; two of them, or a different name, is none.
func TestARevisedProcedureIsTheOneFiled(t *testing.T) {
	star := func(ident string) contract.Procedure {
		return contract.Procedure{Kind: contract.ProcedureSTAR, Ident: ident}
	}
	got, found := filedProcedure([]contract.Procedure{star("BENKY6"), star("WYNDE3")}, contract.ProcedureSTAR, "WYNDE2")
	assert.True(t, found)
	assert.Equal(t, "WYNDE3", got.Ident)

	got, found = filedProcedure([]contract.Procedure{star("WYNDE3"), star("WYNDE2")}, contract.ProcedureSTAR, "WYNDE2")
	assert.True(t, found)
	assert.Equal(t, "WYNDE2", got.Ident, "the exact name first")

	_, found = filedProcedure([]contract.Procedure{star("WYNDE3"), star("WYNDE4")}, contract.ProcedureSTAR, "WYNDE2")
	assert.False(t, found, "two revisions: which one is a guess")
	_, found = filedProcedure([]contract.Procedure{{Kind: contract.ProcedureSID, Ident: "WYNDE3"}}, contract.ProcedureSTAR, "WYNDE2")
	assert.False(t, found, "a departure is not the arrival filed")

	got, found = filedProcedure([]contract.Procedure{{Kind: contract.ProcedureSID, Ident: "NAH3B"}}, contract.ProcedureSID, "NAH3A")
	assert.True(t, found)
	assert.Equal(t, "NAH3B", got.Ident)
	_, found = filedProcedure([]contract.Procedure{star("HOCKE")}, contract.ProcedureSTAR, "HOCKE")
	assert.True(t, found, "an unnumbered name matches only itself")
	_, found = filedProcedure([]contract.Procedure{star("HOCKE1")}, contract.ProcedureSTAR, "HOCKE")
	assert.False(t, found)
}

// SKW3502's route: it comes onto the HLYWD1 at AVATR, its third fix.
func TestAnAircraftKnowsWhereItsRouteJoinsTheArrival(t *testing.T) {
	fixes := []flightplan.Fix{
		{Ident: "WLVRN", LatDeg: 33.799828, LonDeg: -113.803158},
		{Ident: "AVATR", LatDeg: 34.045189, LonDeg: -116.887986},
		{Ident: "DAAAY", LatDeg: 34.026664, LonDeg: -117.031017},
	}
	for route, want := range map[string]string{
		"WLVRN DCT AVATR HLYWD1":               "HLYWD1",
		"wlvrn dct avatr/N0450F300 dct hlywd1": "HLYWD1",
		// An airway beside the arrival: where it joins is not known.
		"WLVRN DCT AVATR J4 HLYWD1": "",
		"HLYWD1":                    "",
		"":                          "",
	} {
		aircraft := motion.Airborne(motion.State{Position: motion.At(33.81, -113.9), HeadingDeg: 276}, motion.PerformanceOf("E75L"))
		flyRoute(aircraft, route, fixes)
		known := aircraft.Snapshot()
		assert.Equal(t, want, known.FiledArrival, route)
		if want != "" {
			assert.Equal(t, motion.At(34.045189, -116.887986), known.FiledJoin, route)
		}
	}
}
