package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The rows are earth_nav.dat's own.
func TestTheEndOfALegIsMeasuredFromItsOwnNavaid(t *testing.T) {
	navaids := ParseNavaids(`I
1200 Version

 3  34.010244444 -118.456716667      114    11080    40     15.000  SMO ENRT K2 SANTA MONICA VOR/DME
12  34.010244444 -118.456716667      114    11080    40      0.000  SMO ENRT K2 SANTA MONICA VOR/DME
 4  65.669694444  -18.071250000        7    10890    18   3235.544  IAL BIAR BI 01 ILS-cat-I
12  65.648444444  -18.068055556        1    10890    25      0.000  IAL BIAR BI LEIRA DME-ILS
12  47.485019444    9.554322222     1333    10875    25      0.000  IAL LSZR LS ALTENRHEIN DME-ILS
`)
	leg := func(end contract.LegEnd) contract.ProcedureLeg { return contract.ProcedureLeg{End: end} }
	airport := &Airport{ICAO: "TEST", LatitudeDeg: 65.65, LongitudeDeg: -18.07, Procedures: []contract.Procedure{{
		Segments: []contract.ProcedureSegment{{Legs: []contract.ProcedureLeg{
			leg(contract.LegEnd{Navaid: "IAL", Region: "BI", DistanceNM: 2.5}),
			leg(contract.LegEnd{Navaid: "SMO", Region: "K2", RadialDeg: 154}),
			leg(contract.LegEnd{Navaid: "IAL", LatitudeDeg: 47.485, LongitudeDeg: 9.554, DistanceNM: 4}),
			leg(contract.LegEnd{Navaid: "IAL", Region: "BI", LatitudeDeg: 65.6, LongitudeDeg: -18, RadialDeg: 90}),
			leg(contract.LegEnd{Navaid: "NONE", Region: "K2", DistanceNM: 4}),
			leg(contract.LegEnd{}),
		}}}}}}
	located, missing := locateLegEnds(map[string]*Airport{"TEST": airport}, navaids)
	assert.Equal(t, 3, located)
	assert.Equal(t, 2, missing)
	legs := airport.Procedures[0].Segments[0].Legs
	assert.InDelta(t, 65.648444, legs[0].End.LatitudeDeg, 1e-6, "the DME, not the localizer beside it")
	assert.InDelta(t, 34.010244, legs[1].End.LatitudeDeg, 1e-6)
	assert.InDelta(t, 15, legs[1].End.VariationDeg, 1e-9, "the station's own, where the field's is 11")
	assert.InDelta(t, 47.485, legs[2].End.LatitudeDeg, 1e-9, "where the file says it is")
	assert.Zero(t, legs[3].End.LatitudeDeg, "a radial of no VOR")
	assert.Zero(t, legs[4].End.LatitudeDeg)
}
