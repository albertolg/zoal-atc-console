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

const (
	lowSectorChannel  contract.FrequencyHz = 124_025_000
	highCentreChannel contract.FrequencyHz = 132_500_000
)

var (
	lowSector = contract.StationView{
		ID: "CZYZ_CTR_124025", Facility: "CZYZ", Name: "TORONTO",
		Role: contract.RoleCenter, FrequencyHz: lowSectorChannel,
	}
	highCentre = contract.StationView{
		ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO",
		Role: contract.RoleCenter, FrequencyHz: highCentreChannel,
	}
)

// lowAndHigh is Toronto as its sectors draw it: a low sector below FL180 and
// the centre's own sky above.
func lowAndHigh() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, _, altitudeFt float64) (contract.StationView, bool, error) {
		if altitudeFt < 18000 {
			return lowSector, true, nil
		}
		return highCentre, true, nil
	})
}

func stacking(t *testing.T, station contract.StationView, model contract.LanguageModel, world contract.WorldView) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: lowAndHigh(), Strips: departing(12000, 38000),
	}))
	require.NoError(t, err)
	h.Station(station)
	h.Tune(station.FrequencyHz).World(world)
	return h
}

// Out of Toronto ACA252 checked in with the low sector at 11,900 feet, FL380
// filed, and heard "radar contact" and nothing more. Then each low sector gave
// its own top and "expect higher" from the centre it was a sector of. The sky
// above is the same centre's, so the sector gives the filed level.
func TestALowSectorClimbsACheckInToTheFiledLevel(t *testing.T) {
	h := stacking(t, lowSector, judging("check_in", 0.95, map[string]string{}), flying(-81, 11900, 270))

	result, err := h.Pilot(context.Background(), "Toronto center, test one two three, one one thousand niner hundred")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three eight zero")
	assert.NotContains(t, result.Transmission.Text, "expect higher")
	assert.True(t, result.Transmission.RequiresReadback)
	require.NotNil(t, centerState(t, h).Assigned)
	assert.Equal(t, 38000, centerState(t, h).Assigned.AltitudeFt)
}

// A pilot asking for the flight levels is given them by the sector too.
func TestALowSectorGivesARequestedLevelInItsCentresSkyAbove(t *testing.T) {
	h := stacking(t, lowSector, judging("altitude_request", 0.95, map[string]string{"altitude_ft": "38000"}), flying(-81, 14000, 270))

	result, err := h.Pilot(context.Background(), "Toronto center, test one two three, request flight level three eight zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three eight zero")
	assert.NotContains(t, result.Transmission.Text, "expect higher")
}

// Climbing through the sector's sky to a level in the sky above, the aircraft
// is handed up before it reaches the floor (FAA JO 7110.65 5-4-5), and not
// while it is still well below it.
func TestALowSectorHandsTheClimbUpBeforeTheFloorAbove(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "check_in", Confidence: 0.95},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "38000"}},
	}}
	h := stacking(t, lowSector, model, flying(-81, 11900, 270))
	_, err := h.Pilot(context.Background(), "Toronto center, test one two three, one one thousand niner hundred")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "climb and maintain flight level three eight zero, test one two three")
	require.NoError(t, err)

	early, err := h.World(flying(-81, 12500, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "still well below the centre's sky above")

	near, err := h.World(flying(-81, 16500, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	var handed bool
	for _, sent := range near.Coordination {
		if sent.StationID == highCentre.ID {
			handed = true
		}
	}
	if near.Transmission != nil {
		assert.Contains(t, near.Transmission.Text, "contact Toronto Center one three two point five")
		handed = true
	}
	assert.True(t, handed, "handed up (or offered) to the centre above")
}

// The centre above, offered the aircraft from the sector below, takes it rather
// than handing it straight back for being under its floor, and climbs it on
// check-in.
func TestTheCentreAboveClimbsAnAircraftHandedUp(t *testing.T) {
	h := stacking(t, highCentre, judging("check_in", 0.95, map[string]string{}), flying(-81, 15000, 270))
	payload := []byte(`{"callsign":"TEST123","altitudeFt":16000,"fromStation":"CZYZ_CTR_124025"}`)
	_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleCenter,
		FromStation: lowSector.ID, Payload: payload,
	})
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "Toronto center, test one two three, one five thousand climbing one six thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "climb and maintain flight level three eight zero")

	later, err := h.World(flying(-81, 16500, 270)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if later.Transmission != nil {
		assert.NotContains(t, later.Transmission.Text, "one two four point zero two five", "not handed back down")
	}
}
