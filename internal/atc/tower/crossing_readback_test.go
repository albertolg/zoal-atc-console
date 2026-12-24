package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// T4. A crossing is read back like any clearance, and a readback is not a new
// request. Flown at CYYZ, twice:
//
//	TOWER  AC21, cross runway one five right.
//	PILOT  Cross Runway 15R AC21.
//	TOWER  AC21, stand by.
//	TOWER  AC21, unable, Tower has no information on that.
//
// The only readback this position knew was a takeoff or landing clearance, so
// the pilot's readback of the crossing went to the answer pass.

func crossingIssued(t *testing.T, model *speaking) *scenario.Harness {
	t.Helper()
	h, _ := ottawa(t, model)
	_, err := h.Coordination(context.Background(), lentToCross("14", "07"))
	require.NoError(t, err)
	crossed := checksIn(t, h)
	require.NotNil(t, crossed.Transmission)
	require.Contains(t, crossed.Transmission.Text, "cross runway one four")
	return h
}

func TestACrossingReadBackIsAcceptedInSilence(t *testing.T) {
	h := crossingIssued(t, &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}})

	said, err := h.Pilot(context.Background(), "cross runway one four, test one two three")
	require.NoError(t, err)
	assert.Nil(t, said.Transmission)
	assert.Equal(t, "tower_crossing_read_back", said.NoActionReason)
	assert.True(t, towerState(t, h).Crossing.ReadBack)
}

// The judge called both CYYZ readbacks off_procedure. Until the crossing has
// been read back, that reading is checked against it before anything else.
func TestACrossingReadBackTheJudgeCalledOffProcedureIsStillAReadback(t *testing.T) {
	h := crossingIssued(t, &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "off_procedure", Confidence: 0.9},
	}})

	said, err := h.Pilot(context.Background(), "cross runway one four, test one two three")
	require.NoError(t, err)
	assert.Nil(t, said.Transmission)
	assert.Equal(t, "tower_crossing_read_back", said.NoActionReason)
}

func TestAWrongCrossingReadBackGetsTheCrossingAgain(t *testing.T) {
	h := crossingIssued(t, &speaking{
		readback: readBackWrongly("runway", "14", "07"),
		turns: []judgementStub{
			{Intent: "contact", Confidence: 0.95},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"runway": "07"}},
		},
	})

	said, err := h.Pilot(context.Background(), "cross runway zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "cross runway one four")
}

// Asked again, often over the clearance itself, the answer is the crossing
// they already have.
func TestAskingToCrossAgainIsAnsweredWithTheCrossing(t *testing.T) {
	h := crossingIssued(t, &speaking{turns: []judgementStub{
		{Intent: "contact", Confidence: 0.95},
		{Intent: "crossing_request", Confidence: 0.94, Slots: map[string]string{"runway": "14"}},
	}})

	said, err := h.Pilot(context.Background(), "tower, test one two three, request crossing runway one four")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	assert.Contains(t, said.Transmission.Text, "cross runway one four")
	assert.NotContains(t, said.Transmission.Text, "stand by")
}

// T5. At a field with parallels the pavement key "15/33" names two runways, and
// the crossing is watched on the one that was cleared. At CYYZ the aircraft
// crossed 15R four metres from its centreline while Tower measured 15L, never
// saw it start, and never gave it back to Ground.
func TestACrossingOfOneParallelIsWatchedOnThatParallel(t *testing.T) {
	model := &speaking{turns: []judgementStub{{Intent: "crossing_request", Confidence: 0.95}}}
	h := working(t, "CYYZ", "CYYZ_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 90, SpeedKts: 10}),
	})
	_, err := h.Coordination(context.Background(), lentToCross("15R", "05"))
	require.NoError(t, err)
	crossed, err := h.Pilot(context.Background(), "tower, test one two three, holding short one five right")
	require.NoError(t, err)
	require.NotNil(t, crossed.Transmission)
	require.Contains(t, crossed.Transmission.Text, "cross runway one five right")

	// The middle of 15R, the better part of a kilometre from 15L.
	h.World(contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 43.67701535, LongitudeDeg: -79.64089225, OnGround: true,
	}})
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "tower_crossing_under_way", result.NoActionReason)
	assert.True(t, towerState(t, h).Crossing.Started)
}

// T6. Across 33R and ready for 33L is a departure, not the crossing again.
// Flown at CYYZ: Tower kept the finished crossing, and because 33L and 33R
// share the pavement key "15/33", every "ready for departure 33L" was answered
// "cross runway three three right".
func TestReadyForTheOtherParallelAfterCrossingIsADeparture(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "crossing_request", Confidence: 0.95},
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "33L"}},
	}}
	h := working(t, "CYYZ", "CYYZ_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 330, SpeedKts: 10}),
	})
	_, err := h.Coordination(context.Background(), lentToCross("33R", "33L"))
	require.NoError(t, err)
	crossed, err := h.Pilot(context.Background(), "tower, test one two three, holding short three three right")
	require.NoError(t, err)
	require.NotNil(t, crossed.Transmission)
	require.Contains(t, crossed.Transmission.Text, "cross runway three three right")

	// On 15L/33R, then well clear of it on the far side.
	for _, at := range [][2]float64{{43.6818117, -79.62892945}, {43.6790, -79.6340}} {
		h.World(contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: at[0], LongitudeDeg: at[1], OnGround: true}})
		_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
	}
	require.Nil(t, towerState(t, h).Crossing, "the crossing is over once the runway is given back")

	ready, err := h.Pilot(context.Background(), "tower, test one two three, holding short three three left, ready for departure")
	require.NoError(t, err)
	require.NotNil(t, ready.Transmission)
	assert.NotContains(t, ready.Transmission.Text, "cross runway")
	assert.Contains(t, ready.Transmission.Text, "three three left")
}
