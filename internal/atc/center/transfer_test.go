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

// One centre hands an aircraft to the next, which is most of what an enroute
// flight is: the sky is divided, an aeroplane crosses the line, and the
// position that owns the next piece takes it.
//
// The boundary is the published one and nothing here reads distance or phase of
// flight. The aircraft is identified over Montreal, it flies west, and Toronto
// owns where it now is.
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

// Once given away, it is given away once. A centre that repeated the handoff on
// every position report would be talking over the controller it just handed the
// aircraft to.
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

// Descending into the terminal area is the same rule with a different answer:
// the smallest volume containing the aircraft is the approach controller's, and
// that is who the arrival goes to.
func TestACentreHandsAnArrivalToTheTerminalController(t *testing.T) {
	h := identified(t)

	h.World(flying(-74, 11000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "contact Ottawa Terminal")
	assert.Equal(t, string(contract.RoleApproach), centerState(t, h).HandedTo)
}

// A centre does not hand an aircraft to itself, however the boundary is
// published. Nothing in the sky changed, so nothing is said.
func TestACentreDoesNotHandTheAircraftToItself(t *testing.T) {
	h := identified(t)

	h.World(flying(-74, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// The transfer is completed before the aircraft enters the next centre's sky
// (7110.65 5-4-5), not after. Toronto's is west of eighty degrees; at 440 knots
// a tenth of a degree east of the line is less than a minute from it.
//
// It has to be. Once the aircraft is over the line every observation of it is
// addressed to the centre that owns that sky, on a channel the pilot is not on,
// and the one that had it is never asked again: AC21 crossed into Montreal's
// sky from Toronto Centre and heard nothing for the rest of the cruise.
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

// Close to the line and flying away from it is not leaving.
func TestAnAircraftFlyingAwayFromTheBoundaryIsKept(t *testing.T) {
	h := identified(t)
	h.World(flying(-79.9, 23000, 90))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Empty(t, centerState(t, h).HandedTo)
}

// Two points along the track have to agree. A minute ahead is Toronto's and two
// minutes ahead is Montreal's again: a sliver the aircraft will be through
// before anybody could work it is not a handoff.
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

// Handed over early, the aircraft is still in the sky of the centre that
// handed it over, and the one that took it keeps it. Across the Montreal and
// Toronto line every aircraft of a convoy was told "contact Toronto Center" and
// twenty seconds later "contact Montreal Center" by Toronto.
func TestTheCentreThatTookAnAircraftEarlyDoesNotHandItBack(t *testing.T) {
	h := identified(t)
	h.World(flying(-79.9, 23000, 270))
	handed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	require.Contains(t, handed.Transmission.Text, "contact Toronto Center")

	// Toronto now, with the aircraft a few seconds on and still east of the line.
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

// The same aircraft checking in, rather than being looked at. The convoy rerun
// after the handoff fix still went round the loop on the radio: Montreal said
// "contact Toronto Center", the pilot called "Toronto Centre, AC21 with you"
// half a minute later still east of the line, and Toronto answered "contact
// Montreal Center". A check-in from an aircraft handed here early is the
// transfer completing, and the answer is radar contact.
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

// An aircraft that calls the wrong centre is still sent to the right one: the
// exception is the position that handed it here, with the track carrying it
// across the line, and nobody else.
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
	// Turned back east: it is not coming into Toronto's sky after all.
	h.Tune(133400000).World(flying(-79.9, 23000, 90))
	result, err := h.Pilot(context.Background(), "toronto centre, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
}

// A handoff to another centre does not stand once the aircraft is calling from
// deep inside this position's own sky with no boundary ahead. Toronto Center
// sent ACA122 back to Montreal on its first call, and then answered every call
// for ten minutes with "contact Montreal Center" while the aircraft cruised
// west through Toronto's own sky.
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

// The boundary just ahead, the handoff still stands: a pilot who called back
// on the old frequency is told the new one again.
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
