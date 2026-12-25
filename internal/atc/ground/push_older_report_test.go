package ground_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
)

// UAL723 at a simulated O'Hare asked to push at 15:28:29.4 and was told to
// hold. A report from 15:28:26.8, handled after it, approved the push. Words are
// said in the order of what prompted them, so the approval was said first and
// the hold stopped the push. The stand, the times and AAL1424 are the
// recording's.
func TestAHeldPushIsNotApprovedByAReportFromBeforeTheHold(t *testing.T) {
	ctx := context.Background()
	h := groundGiven(t, ground.Dependencies{
		Stations: stations(), Zones: newAuthority(),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{Nodes: []contract.SurfaceNode{
				{ID: "s206", Kind: contract.SurfaceParking, Name: "Terminal 5 Gate M24", LatitudeDeg: 41.973712, LongitudeDeg: -87.88649},
				{ID: "n695", Kind: contract.SurfaceTaxiway, LatitudeDeg: 41.972687, LongitudeDeg: -87.886607},
				{ID: "n705", Kind: contract.SurfaceTaxiway, LatitudeDeg: 41.971946, LongitudeDeg: -87.886605},
				{ID: "j205", Kind: contract.SurfaceTaxiway, LatitudeDeg: 41.972686, LongitudeDeg: -87.887271},
				{ID: "j207", Kind: contract.SurfaceTaxiway, LatitudeDeg: 41.972689, LongitudeDeg: -87.885794},
			}, Edges: []contract.SurfaceEdge{
				{From: "s206", To: "n695"}, {From: "n695", To: "n705", Taxiway: "V5"},
				{From: "j205", To: "n695"}, {From: "n695", To: "j207"},
			}}, true, nil
		}),
	})
	atStand := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 41.973712, LongitudeDeg: -87.88649, HeadingDeg: 359.6, OnGround: true}}
	near := atStand
	passing := target("aal1424", "a1", scenarioNow)
	passing.FlightID, passing.Callsign = "aal1424", "AAL1424"
	passing.Identification = contract.IdentificationReported
	passing.LatitudeDeg, passing.LongitudeDeg = 41.97269, -87.885244
	passing.Motion, passing.GroundspeedKts, passing.GroundTrackDeg = contract.MotionMoving, 15, 89.8
	near.Tracks = []contract.Track{passing}

	held, err := h.World(near).Press(ctx, "pushback")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "expect pushback")

	const before = 2634 * time.Millisecond
	older, err := h.World(atStand).Advance(-before).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, older.Transmission, "it would be said before the hold")
	assert.False(t, groundState(t, h).Pushback.Approved)

	approved, err := h.Advance(before+2*time.Second).WorldChanged(ctx, contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, approved.Transmission)
	assert.Contains(t, approved.Transmission.Text, "push back approved")
}
