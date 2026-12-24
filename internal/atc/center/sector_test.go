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

// Two sectors of one centre are two controllers (navdata sector.go): the
// west of Montreal Centre's sky is worked on 132.85 and the east on 124.65,
// each its own position under the one facility.
const eastSectorChannel contract.FrequencyHz = 124650000

var (
	westSector = contract.StationView{
		ID: "CZUL_CTR_132850", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	eastSector = contract.StationView{
		ID: "CZUL_CTR_124650", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: eastSectorChannel,
	}
)

func sectored() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, _, longitude, _ float64) (contract.StationView, bool, error) {
		if longitude > -73.5 {
			return eastSector, true, nil
		}
		return westSector, true, nil
	})
}

func inWestSector(t *testing.T) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: []judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "23000"},
	}}}
	h, err := scenario.New(center.New(center.Dependencies{Model: model, Airspace: sectored()}))
	require.NoError(t, err)
	h.Station(westSector)
	h.Tune(centreChannel).World(flying(-74.5, 23000, 90))
	_, err = h.Pilot(context.Background(), "montreal center, flight level two three zero")
	require.NoError(t, err)
	require.True(t, centerState(t, h).Identified)
	return h
}

// Crossing into the next sector of the same centre is a handoff to the
// controller working it, on its channel. Before sectors, a centre was one
// position on one frequency from one end of Quebec to the other.
func TestTheNextSectorOfTheSameCentreTakesTheAircraft(t *testing.T) {
	h := inWestSector(t)

	h.World(flying(-73, 23000, 90))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Contains(t, result.Transmission.Text, "contact Montreal Center")
	assert.Contains(t, result.Transmission.Text, "one two four point six five")
	state := centerState(t, h)
	assert.Equal(t, string(contract.RoleCenter), state.HandedTo)
	require.Len(t, result.Coordination, 1)
	assert.Equal(t, eastSector.ID, result.Coordination[0].StationID,
		"the handoff names the sector, so the pilot's call reaches it")
}

// Inside its own sector the aircraft stays: the same facility on another
// channel is somebody else, but this sector's own sky is this sector's.
func TestASectorKeepsTheAircraftInItsOwnSky(t *testing.T) {
	h := inWestSector(t)

	h.World(flying(-74, 23000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}
	assert.Empty(t, centerState(t, h).HandedTo)
}

// The handoff protocol's one refusal is an aircraft the receiver would hand
// straight back. Another sector of the offering centre is a third controller,
// not the offering one.
func TestAnotherSectorOfTheSameCentreIsNotTheOfferingOne(t *testing.T) {
	assert.False(t, eastSector.Is(westSector.ID, contract.RoleCenter))
	assert.True(t, westSector.Is(westSector.ID, contract.RoleCenter))
	approach := contract.StationView{ID: "RKSI_APP_2", Facility: "RKSI", Role: contract.RoleApproach}
	assert.True(t, approach.Is("RKSI_APP", contract.RoleApproach),
		"a field's numbered positions for one role are still one controller to a pilot")
}
