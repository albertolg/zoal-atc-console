package routing

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAGateIsWhereASTARsTransitionsMeet(t *testing.T) {
	leg := func(fix string) contract.ProcedureLeg { return contract.ProcedureLeg{Fix: fix, Path: "TF"} }
	procedures := []contract.Procedure{
		{Kind: contract.ProcedureSTAR, Ident: "BOXUM7", Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Transition: "TUDAN", Legs: []contract.ProcedureLeg{leg("TUDAN"), leg("BOXUM")}},
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Path: "IF"}, leg("BOXUM"), leg("NUBER")}},
		}},
		{Kind: contract.ProcedureSTAR, Ident: "ONLY", Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentEnroute, Legs: []contract.ProcedureLeg{leg("ENTRY"), leg("NEXT")}},
		}},
		{Kind: contract.ProcedureSTAR, Ident: "BOXUM8", Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{leg("BOXUM")}},
		}},
		{Kind: contract.ProcedureSID, Ident: "DEP1", Segments: []contract.ProcedureSegment{
			{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{leg("SIDFX")}},
		}},
	}
	assert.Equal(t, []string{"BOXUM", "ENTRY"}, gateFixes(procedures))
	assert.NotNil(t, gateFixes(nil))
	assert.Empty(t, gateFixes(nil))
}

// Toronto's six gates, at their bearings from the field: four positions are
// its four corners, the three northeast gates together.
func TestTorontosFourArrivalPositionsAreItsFourCorners(t *testing.T) {
	gates := []arrivalGate{{"VIBLI", 35}, {"IMEBA", 50}, {"RAGID", 60}, {"LINNG", 150}, {"NAKBO", 245}, {"BOXUM", 320}}
	original := append([]arrivalGate(nil), gates...)
	sector := func(bearing float64) int {
		got, ok := gateSector(gates, 4, bearing)
		assert.True(t, ok)
		return got
	}
	northeast := sector(40)
	assert.Equal(t, northeast, sector(58), "one corner, one position")
	assert.Equal(t, northeast, sector(20))
	corners := map[int]bool{northeast: true, sector(150): true, sector(250): true, sector(330): true}
	assert.Len(t, corners, 4, "four corners, four positions")
	for c := range corners {
		assert.True(t, c >= 0 && c < 4)
	}
	assert.Equal(t, sector(320), sector(355), "nearest gate decides: 355 is BOXUM's, not VIBLI's")

	two := map[int]bool{}
	for _, b := range []float64{40, 150, 250, 330} {
		got, _ := gateSector(gates, 2, b)
		two[got] = true
	}
	assert.Len(t, two, 2, "two positions share the corners between them")
	got, _ := gateSector([]arrivalGate{{"ONLY", 90}}, 3, 270)
	assert.Equal(t, 0, got, "one gate, one group")
	assert.Equal(t, original, gates, "not modified")
	_, ok := gateSector(gates, 1, 90)
	assert.False(t, ok)
	_, ok = gateSector(nil, 2, 90)
	assert.False(t, ok)
}
