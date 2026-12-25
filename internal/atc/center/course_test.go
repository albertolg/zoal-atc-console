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

// southwestFixes are the first fixes of a route to the southwest, flown by an
// aircraft still on its runway-06 heading.
var southwestFixes = map[string]contract.Fix{
	"FAWNS": {Ident: "FAWNS", LatitudeDeg: 44.99, LongitudeDeg: -74.09},
	"BUGSY": {Ident: "BUGSY", LatitudeDeg: 44.2, LongitudeDeg: -75.1},
}

// southbound is an aircraft identified by Montreal Center at thirteen thousand,
// heading 048 off runway 06, with a strip routing it DCT FAWNS DCT BUGSY.
func southbound(t *testing.T, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "13000"},
	}}, next...)}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
			DestinationICAO: "KMIA", Route: "DCT FAWNS DCT BUGSY",
			AltitudeFt: 13000, CruiseAltitudeFt: 38000, ClearanceID: "cx-1", IssuedBy: "CYUL_DEL",
		}},
		Fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			fix, found := southwestFixes[ident]
			return fix, found, nil
		}),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	aircraft := flying(-73.27, 13000, 48)
	aircraft.Ownship.LatitudeDeg = 45.81
	h.Tune(centreChannel).World(aircraft)
	_, err = h.Pilot(context.Background(), "montreal center, test one two three, one three thousand")
	require.NoError(t, err)
	require.Equal(t, "CZUL_CTR", centerState(t, h).IdentifiedBy)
	return h
}

// The direction of flight is the route's, not the heading the aircraft happens
// to be on: just after departure the two can be opposite.
func TestTheDirectionOfFlightIsTheRouteNotTheHeading(t *testing.T) {
	h := southbound(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "38000"},
	})
	result, err := h.Pilot(context.Background(), "request flight level three eight zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "wrong direction")
	assert.Contains(t, result.Transmission.Text, "flight level three eight zero")
}

// An odd level is wrong for a southwest course, whatever the heading says.
func TestAnOddLevelSouthwestboundIsTheWrongDirection(t *testing.T) {
	h := southbound(t, judgementStub{
		Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "37000"},
	})
	result, err := h.Pilot(context.Background(), "request flight level three seven zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "wrong direction")
}

// A call from an aircraft Center already has, naming a level it is not at, is a
// request for that level even when the model judges it a check-in.
func TestALevelTheAircraftIsNotAtIsARequest(t *testing.T) {
	h := southbound(t, judgementStub{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "38000"},
	})
	result, err := h.Pilot(context.Background(), "perquas, flying level three eight zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotEqual(t, "TEST123, roger.", result.Transmission.Text)
	assert.Contains(t, result.Transmission.Text, "flight level three eight zero")
}
