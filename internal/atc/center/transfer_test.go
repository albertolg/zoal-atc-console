package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// One centre hands an aircraft to the next when the aircraft crosses the
// published boundary. Distance and phase of flight play no part.
func TestOneCentreHandsTheAircraftToTheNext(t *testing.T) {
	h := identified(t)
	require.Empty(t, centerState(t, h).HandedTo, "still Montreal's")

	h.World(flying(-81, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
	assert.Contains(t, result.Transmission.Text, "one three three point four",
		"named and numbered, so the pilot can go there")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo,
		"a centre gives the aircraft to a centre")
}

// A handoff is made once. Repeating it on every position report would talk over
// the controller who now has the aircraft.
func TestACentreHandsTheAircraftOverOnlyOnce(t *testing.T) {
	h := identified(t)
	h.World(flying(-81, 23000, 270))

	first, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)
}

// The smallest volume containing a descending aircraft is the approach
// controller's, so that is who it is handed to.
func TestACentreHandsAnArrivalToTheTerminalController(t *testing.T) {
	h := identified(t)

	h.World(flying(-74, 11000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
	assert.Equal(t, string(contract.RoleApproach), centerState(t, h).HandedTo)
}

// A centre never hands an aircraft to itself, however the boundary is
// published.
func TestACentreDoesNotHandTheAircraftToItself(t *testing.T) {
	h := identified(t)

	h.World(flying(-74, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// The transfer is completed before the aircraft enters the next centre's
// airspace (FAA JO 7110.65 5-4-5). Toronto's is west of eighty degrees, and at
// 440 knots a tenth of a degree east of the line is less than a minute from it.
//
// Once across, observations of the aircraft are addressed to the centre that
// owns the airspace, on a channel the pilot is not on, and the previous centre
// no longer gets a chance to hand it over.
func TestACentreHandsTheAircraftOnBeforeTheBoundary(t *testing.T) {
	h := identified(t)
	h.World(flying(-79.9, 23000, 270))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, contract.RoleCenter, result.Coordination[0].To)
}

// An aircraft close to the line but flying away from it is not leaving.
func TestAnAircraftFlyingAwayFromTheBoundaryIsKept(t *testing.T) {
	h := identified(t)
	h.World(flying(-79.9, 23000, 90))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// Two points along the track have to agree. Here a minute ahead is Toronto's
// and two minutes ahead is Montreal's again, and a sliver the aircraft crosses
// that quickly is not a handoff.
func TestASliverOfAnotherCentresSkyIsNotAHandoff(t *testing.T) {
	sliver := contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
		if longitude < -80 && longitude > -80.15 {
			return contract.StationView{
				ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
				Role: contract.RoleCenter, FrequencyHz: 133400000,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
	h, err := scenario.New(center.New(center.Dependencies{
		Model: judging("check_in", 0.95, map[string]string{}), Airspace: sliver,
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(flying(-74, 23000, 270))
	_, err = h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)

	h.World(flying(-79.9, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// An aircraft handed over early is still in the previous centre's airspace, and
// the centre that took it keeps it rather than handing it back.
func TestTheCentreThatTookAnAircraftEarlyDoesNotHandItBack(t *testing.T) {
	h := identified(t)
	h.World(flying(-79.9, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Center")

	// Toronto now has the aircraft, a few seconds on and still east of the
	// line.
	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000,
	})
	h.Tune(133400000).World(flying(-79.92, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact Montreal")
	}
}

// A check-in from an aircraft handed here early completes the transfer, so it
// is answered with radar contact even though the aircraft is still in the
// previous centre's airspace.
func TestACheckInHandedEarlyIsNotSentBack(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"},
	})
	h.World(flying(-79.9, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Center")

	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000,
	})
	h.Tune(133400000).World(flying(-79.92, 23000, 270))
	result, err := h.Pilot(context.Background(), "toronto centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "contact Montreal")
	assert.Contains(t, result.Transmission.Text, "radar contact")
}

// An aircraft that calls the wrong centre is still sent to the right one. The
// only exception is one handed here whose track carries it across the line.
func TestACheckInFlyingAwayFromThisCentreIsStillSentOn(t *testing.T) {
	h := identified(t, judgementStub{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"},
	})
	h.World(flying(-79.9, 23000, 270))
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)

	h.Station(contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", FrequencyHz: 133400000,
	})
	// The aircraft has turned back east, so it is not entering Toronto's
	// airspace.
	h.Tune(133400000).World(flying(-79.9, 23000, 90))
	result, err := h.Pilot(context.Background(), "toronto centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
}

// A handoff to another centre lapses once the aircraft calls from deep inside
// this position's own airspace with no boundary ahead.
func TestAHandoffIsWithdrawnWhenTheAircraftCallsFromThisCentresOwnSky(t *testing.T) {
	checkIn := judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"}}
	h := identified(t, checkIn)
	h.World(flying(-79.9, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Center")

	h.World(flying(-76, 23000, 90))
	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "Toronto", "the aircraft is Montreal's, and Montreal works it")
	assert.Empty(t, centerState(t, h).HandedTo)
}

// With the boundary just ahead the handoff still stands, and a pilot who calls
// back on the old frequency is told the new one again.
func TestAHandoffMadeBeforeTheBoundaryIsStillRepeated(t *testing.T) {
	checkIn := judgementStub{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"}}
	h := identified(t, checkIn)
	h.World(flying(-79.9, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)

	result, err := h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Toronto Center")
	assert.Equal(t, string(contract.RoleCenter), centerState(t, h).HandedTo)
}
