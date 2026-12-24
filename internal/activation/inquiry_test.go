package activation_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// withFar is a directory in which the approach position nearest the aircraft
// is Ottawa's, and another field's is published too.
type withFar struct {
	stations
	far contract.StationView
}

func (w *withFar) At(ctx context.Context, facility string) ([]contract.StationView, error) {
	if facility == w.far.Facility {
		return []contract.StationView{w.far}, nil
	}
	return w.stations.At(ctx, facility)
}

// The landline is between two positions (docs/architecture/lookups.md). Center
// phones the destination's approach position, which is nowhere near the
// aircraft and is not the approach position the aircraft is nearest; and the
// answer goes back to the centre that asked.
func TestALandlineCallReachesThePositionItNamesAndIsAnsweredToTheCaller(t *testing.T) {
	near := contract.StationView{ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL", Role: contract.RoleApproach, FrequencyHz: 128_175_000}
	far := contract.StationView{ID: "CYUL_APP", Facility: "CYUL", Name: "MONTREAL ARRIVAL", Role: contract.RoleApproach, FrequencyHz: 124_650_000}
	centre := contract.StationView{ID: publishedAs(contract.RoleCenter), Facility: "CZUL", Name: "MONTREAL", Role: contract.RoleCenter, FrequencyHz: 132_450_000}
	worker, out, _, _ := consoleWithStations(t, &withFar{
		far:       far,
		published: map[contract.Role]contract.StationView{contract.RoleApproach: near, contract.RoleCenter: centre},
		airspace:  centre, owned: true, covering: []contract.StationView{centre},
	})

	ask := outcomeOf(contract.RoleCenter, "turn-1", contract.Outcome{Coordination: []contract.CoordinationEffect{
		contract.Inquire(contract.RoleCenter, far, contract.Inquiry{ID: "turn-1:inquiry", Topic: contract.InquiryExpectedApproach}),
	}})
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-center", ask))
	asked := out.inputs(t, contract.RoleApproach)
	require.Len(t, asked, 1)
	assert.Equal(t, "CYUL_APP", asked[0].Station.ID, "the position named, not the one nearest the aircraft")
	require.NotNil(t, asked[0].Coordination)
	assert.Equal(t, contract.CoordinationInquiry, asked[0].Coordination.Kind)
	assert.Equal(t, publishedAs(contract.RoleCenter), asked[0].Coordination.FromStation)

	answer := outcomeOf(contract.RoleApproach, "turn-1:coordination:0", contract.Outcome{Coordination: []contract.CoordinationEffect{
		contract.AnswerInquiry(*asked[0].Coordination, contract.RoleApproach,
			contract.InquiryAnswer{ID: "turn-1:inquiry", Topic: contract.InquiryExpectedApproach, Known: true, Runway: "24R"}),
	}})
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-approach", answer))
	answered := out.inputs(t, contract.RoleCenter)
	require.Len(t, answered, 1)
	assert.Equal(t, publishedAs(contract.RoleCenter), answered[0].Station.ID, "back to the centre that asked")
	require.NotNil(t, answered[0].Coordination)
	reply, readable := answered[0].Coordination.InquiryAnswer()
	require.True(t, readable)
	assert.Equal(t, "24R", reply.Runway)
}
