package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// On a vector, Departure's plan is where the vector ends: the heading drawn
// ahead of the aircraft, the point on it five miles from the field where
// endVector turns it direct, and the fix it is sent to. Once "proceed direct"
// is said there is no heading left to plan.
func TestDeparturePlansWhereTheVectorEnds(t *testing.T) {
	h := vectoredAndReadBack(t, vectorsOnlySID(), "CYOW4", "")
	h.World(out(3, 230, 2500))

	plan, planned, err := h.Plan(context.Background())
	require.NoError(t, err)
	require.True(t, planned)
	var end, rejoin *contract.PlanMark
	for i := range plan.Marks {
		switch plan.Marks[i].Kind {
		case "end_vector":
			end = &plan.Marks[i]
		case "rejoin":
			rejoin = &plan.Marks[i]
		}
	}
	require.NotNil(t, end, "%+v", plan)
	assert.Contains(t, end.Label, "direct TUKIR")
	require.NotNil(t, rejoin)
	assert.Equal(t, "TUKIR", rejoin.Label)
	field, _, err := vectorsOnlySID().Airport(context.Background(), "CYOW")
	require.NoError(t, err)
	fieldPosition := field.Position()
	assert.InDelta(t, 5, fieldPosition.DistanceNM(end.Point), 0.6, "where the aircraft is clear of the field")
	kinds := map[string]bool{}
	for _, line := range plan.Lines {
		kinds[line.Kind] = true
	}
	assert.True(t, kinds["vector"] && kinds["direct"])

	result, err := h.World(out(8, 230, 4800)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	plan, _, err = h.Plan(context.Background())
	require.NoError(t, err)
	assert.True(t, plan.IsZero(), "a direct is not a vector to plan the end of")
}
