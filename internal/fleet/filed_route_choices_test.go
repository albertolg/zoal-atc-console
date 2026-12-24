package fleet

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// choiceUnreadableAirports knows every fix and cannot read a field.
type choiceUnreadableAirports struct{ fixesByName }

func (*choiceUnreadableAirports) Airport(context.Context, string) (*navdata.Airport, bool, error) {
	return nil, false, errors.New("redis down")
}

// choiceRouteData is a field whose departure DEPAR1 goes by ONE and TWO, the
// fixes named, and MIDDL beyond them.
func choiceRouteData(known ...string) *routeData {
	data := &routeData{fixesByName: fixesByName{}, airports: map[string]*navdata.Airport{
		"WEST": {LatitudeDeg: 45, LongitudeDeg: -75, Procedures: []contract.Procedure{
			{Kind: contract.ProcedureSID, Ident: "DEPAR1", Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Fix: "ONE", Path: "TF"}, {Fix: "TWO", Path: "TF"}}}}},
			{Kind: contract.ProcedureSID, Ident: "RADAR1", Segments: []contract.ProcedureSegment{
				{Kind: contract.SegmentCommon, Legs: []contract.ProcedureLeg{{Path: "VA"}, {Path: "VM"}}}}},
		}}}}
	at := map[string]float64{"ONE": -74.8, "TWO": -74.5, "MIDDL": -74.0}
	for _, ident := range known {
		data.fixesByName[ident] = []navdata.Fix{{Ident: ident, LatitudeDeg: 45, LongitudeDeg: at[ident]}}
	}
	return data
}

func choiceIdents(fixes []flightplan.Fix) []string {
	out := make([]string, 0, len(fixes))
	for _, fix := range fixes {
		out = append(out, fix.Ident)
	}
	return out
}

// With nothing to look a name up in, a route has no places.
func TestARouteWithNothingToResolveItFilesNoPlaces(t *testing.T) {
	assert.Empty(t, filedRouteFixes(t.Context(), nil, motion.At(45, -75), "ONE TWO", routeEnds{}))
}

// A procedure is flown whole or not at all: one missing a fix would cut the
// corner that fix is there to turn. The rest of the route is still filed.
func TestAProcedureThatCannotBePlacedIsNotExpanded(t *testing.T) {
	from, ends := motion.At(45, -75), routeEnds{Origin: "WEST"}

	whole := filedRouteFixes(t.Context(), choiceRouteData("ONE", "TWO", "MIDDL"), from, "DEPAR1 MIDDL", ends)
	assert.Equal(t, []string{"ONE", "TWO", "MIDDL"}, choiceIdents(whole))

	missing := filedRouteFixes(t.Context(), choiceRouteData("ONE", "MIDDL"), from, "DEPAR1 MIDDL", ends)
	assert.Equal(t, []string{"MIDDL"}, choiceIdents(missing), "TWO is not in the data")

	vectors := filedRouteFixes(t.Context(), choiceRouteData("MIDDL"), from, "RADAR1 MIDDL", ends)
	assert.Equal(t, []string{"MIDDL"}, choiceIdents(vectors), "a departure on vectors has no place")

	another := filedRouteFixes(t.Context(), choiceRouteData("ONE", "TWO", "MIDDL"), from, "OTHER1 MIDDL", ends)
	assert.Equal(t, []string{"MIDDL"}, choiceIdents(another), "a departure the field does not publish")
}

// A field navdata cannot give still leaves the places the route names.
func TestARouteIsFiledWithoutTheProceduresOfAFieldThatCannotBeRead(t *testing.T) {
	data := choiceRouteData("ONE", "TWO", "MIDDL")
	unknown := filedRouteFixes(t.Context(), data, motion.At(45, -75), "DEPAR1 MIDDL", routeEnds{Origin: "NONE"})
	assert.Equal(t, []string{"MIDDL"}, choiceIdents(unknown))

	broken := &choiceUnreadableAirports{fixesByName: data.fixesByName}
	assert.Equal(t, []string{"MIDDL"},
		choiceIdents(filedRouteFixes(t.Context(), broken, motion.At(45, -75), "DEPAR1 MIDDL", routeEnds{Origin: "WEST"})))
}

// Only a name followed by a revision is a procedure of another cycle. An
// airway and a coordinate carry digits too, and are nobody's revision.
func TestOnlyANameWithARevisionIsUnrevised(t *testing.T) {
	for ident, want := range map[string]string{"WYNDE2": "WYNDE", "NAH3A": "NAH", " wynde2 ": "WYNDE"} {
		got, ok := unrevised(ident)
		assert.True(t, ok, ident)
		assert.Equal(t, want, got, ident)
	}
	for _, ident := range []string{"", "HOCKE", "2", "2A", "A", "45N030", "J174"} {
		got, ok := unrevised(ident)
		assert.False(t, ok, "%q", ident)
		assert.Empty(t, got, "%q", ident)
	}
}
