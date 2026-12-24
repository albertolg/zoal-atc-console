package fleet

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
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
// one of its name nearest the point before it. DCT, the procedure's name and
// a planner's speed and level are not places. KLC62W ENAL to EHAM, as the
// routed timetable carries it.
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
// flight used and onto the transition the route names beside each. Out of
// Toronto RPA3500 filed "GOPUP4 HOCKE DCT WYNDE WYNDE2" and flew HOCKE, WYNDE
// and Chicago, straight off the field and with no arrival at the end.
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

// A procedure is revised by its number, and a route recorded against one
// cycle names that cycle's revision: the timetable filed WYNDE2 into Chicago
// and the simulator publishes WYNDE3. The one revision of the name is the
// procedure filed; two of them, or a different name, is none.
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
