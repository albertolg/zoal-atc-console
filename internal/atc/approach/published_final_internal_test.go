package approach

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// Washington National's runway 19 and its RNAV Y approach, as cycle 2612
// publishes them.
var (
	kdca19 = contract.RunwayEnd{Ident: "19", LatitudeDeg: 38.8567472, LongitudeDeg: -77.0387250}
	kdca01 = contract.RunwayEnd{Ident: "01", LatitudeDeg: 38.8415833, LongitudeDeg: -77.0367472}

	kdcaFixes = map[string][2]float64{
		"DARIC": {38.965013889, -77.153188889}, "SUNEY": {38.933802778, -77.118522222},
		"RORRK": {38.909847222, -77.098894444}, "SLAKR": {38.900558333, -77.067630556},
		"DALLA": {38.891708333, -77.057527778}, "UDERE": {38.876577778, -77.040272222},
	}

	rnavY19 = contract.Procedure{
		Kind: contract.ProcedureApproach, Ident: "R19-Y", Approach: contract.ApproachRNAV, Runways: []string{"19"},
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "DARIC", Path: "IF", AltitudeFt: 2700, AltitudeRule: "+"},
			{Fix: "SUNEY", Path: "TF", CourseDeg: 150, AltitudeFt: 2000, AltitudeRule: "+"},
			{Fix: "RORRK", Path: "TF", CourseDeg: 158, AltitudeFt: 1500, AltitudeRule: "+"},
			{Fix: "SLAKR", Path: "TF", CourseDeg: 122, AltitudeFt: 1020, AltitudeRule: "+", Role: contract.FixFinalApproach},
			{Fix: "DALLA", Path: "TF", CourseDeg: 149},
			{Fix: "UDERE", Path: "TF", CourseDeg: 149},
			{Fix: "RW19", Path: "TF", CourseDeg: 187},
			{Fix: "BADDN", Path: "DF", Missed: true, AltitudeFt: 3000},
		}}},
	}
)

// washington is the final this position draws for a procedure to runway 19.
func washington(t *testing.T, procedure contract.Procedure, fixes contract.Fixes, known bool) final {
	t.Helper()
	m := New(Dependencies{
		Fixes: fixes,
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "KDCA", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{kdca01, kdca19}}}}, true, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "KDCA", ElevationFt: 15, LatitudeDeg: 38.8521, LongitudeDeg: -77.0377,
				MagneticVariationDeg: -11, MagneticVariationKnown: known}, true, nil
		}),
	})
	f, drawn := m.finalFor(context.Background(), contract.Input{Station: contract.StationView{Facility: "KDCA"}}, "19", procedure)
	require.True(t, drawn)
	return f
}

func dcaFixes() contract.Fixes {
	return contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at, found := kdcaFixes[ident]
		return contract.Fix{Ident: ident, LatitudeDeg: at[0], LongitudeDeg: at[1]}, found, nil
	})
}

// Into Washington a base meant as 085 true was said as "zero six zero", 36
// degrees from the 095 the pilot had to fly, because the approach's offset
// course was read as the field's variation (A86).
func TestAnOffsetFinalIsNotTheFieldsVariation(t *testing.T) {
	for name, fixes := range map[string]contract.Fixes{"with its fixes": dcaFixes(), "without them": nil} {
		t.Run(name, func(t *testing.T) {
			f := washington(t, rnavY19, fixes, true)
			assert.InDelta(t, -11, f.variation, 1.5)
			assert.InDelta(t, 95, f.assignedHeading(85), 5)
		})
	}
}

// The line an arrival is vectored to is the one the approach publishes, DARIC
// to SUNEY, and the distance out on it is the distance left to fly.
func TestAnOffsetFinalIsFlownOnItsPublishedCourse(t *testing.T) {
	f := washington(t, rnavY19, dcaFixes(), true)
	assert.InDelta(t, 139, f.trueCourse, 1.5, "150 magnetic")

	suney, left := f.position(kdcaFixes["SUNEY"][0], kdcaFixes["SUNEY"][1])
	assert.InDelta(t, 0, left, 0.05)
	assert.InDelta(t, 6.1, suney, 0.3, "SUNEY to the threshold by way of the fixes after it")
	daric, left := f.position(kdcaFixes["DARIC"][0], kdcaFixes["DARIC"][1])
	assert.InDelta(t, 0, left, 0.05)
	assert.InDelta(t, 2.5, daric-suney, 0.1)
}

// An approach down the runway is drawn where it always was, and its variation
// is still the procedure's own, which is to the degree.
func TestAFinalDownTheRunwayIsUnchanged(t *testing.T) {
	straight := contract.Procedure{Kind: contract.ProcedureApproach, Ident: "R19", Approach: contract.ApproachRNAV,
		Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
			{Fix: "OUTER", Path: "IF", AltitudeFt: 3000}, {Fix: "INNER", Path: "TF", CourseDeg: 185, AltitudeFt: 1700},
			{Fix: "RW19", Path: "TF", CourseDeg: 185},
		}}}}
	runway := washington(t, contract.Procedure{}, nil, true)
	on := func(outNM float64) geo.Point {
		point := geo.At(kdca19.LatitudeDeg, kdca19.LongitudeDeg)
		return point.Ahead(runway.trueCourse+180, outNM, time.Hour)
	}
	fixes := contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
		at := on(map[string]float64{"OUTER": 10, "INNER": 5}[ident])
		return contract.Fix{Ident: ident, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg}, true, nil
	})
	f := washington(t, straight, fixes, true)
	assert.Equal(t, runway.trueCourse, f.trueCourse)
	assert.Equal(t, runway.thresholdLat, f.thresholdLat)
	assert.InDelta(t, runway.trueCourse-185, f.variation, 0.001)
}

// A field with no variation of its own still has the procedure's.
func TestWithNoFieldVariationTheProceduresIsUsed(t *testing.T) {
	assert.InDelta(t, 16, variationFor(99, 83, contract.Airport{}), 0.001)
	assert.Zero(t, variationFor(99, 0, contract.Airport{}))
}
