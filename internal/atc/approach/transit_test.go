package approach_test

import (
	"context"
	"encoding/json"
	"math"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// stripBoard is one strip, the way the board answers for this flight.
type stripBoard struct{ strip contract.Strip }

func (b *stripBoard) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *stripBoard) Withdraw(context.Context, string, string) error     { return nil }
func (b *stripBoard) Strip(_ context.Context, flightID string) (contract.Strip, bool, error) {
	return b.strip, b.strip.FlightID == flightID, nil
}

func clearedTo(destination string) *stripBoard {
	return &stripBoard{strip: contract.Strip{
		FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
		DestinationICAO: destination, AltitudeFt: 18000,
	}}
}

// centreBeyond is Ottawa's terminal area out to twenty miles and Montreal
// Centre past it.
const centreChannel contract.FrequencyHz = 132450000

func centreBeyond() contract.Airspace {
	return contract.AirspaceFunc(func(_ context.Context, latitude, longitude, _ float64) (contract.StationView, bool, error) {
		if distanceFromField(latitude, longitude) <= 20 {
			return contract.StationView{
				ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL",
				Role: contract.RoleApproach, FrequencyHz: approachChannel,
			}, true, nil
		}
		return contract.StationView{
			ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
			Role: contract.RoleCenter, FrequencyHz: centreChannel,
		}, true, nil
	})
}

// A34: a departure out of a neighbour, handed here on its way somewhere else,
// was told to expect an approach to this field.
func TestAnAircraftClearedElsewhereIsNotSequenced(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"),
	})
	h.World(out(15, 45, 8000))

	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "radar contact")
	assert.NotContains(t, result.Transmission.Text, "expect")
	assert.NotContains(t, result.Transmission.Text, "in sight")

	state := approachState(t, h)
	assert.True(t, state.Identified)
	assert.Equal(t, "CYOW", state.Transit)
	assert.Empty(t, state.Runway)
}

func TestAnAircraftClearedHereIsStillAnArrival(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYOW"),
	})
	h.World(out(15, 45, 8000))

	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	assert.Empty(t, approachState(t, h).Transit)
}

func TestADepartureHandedHereIsNotSequenced(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(), Weather: vfr(),
	})
	payload, err := json.Marshal(map[string]any{"callsign": "TEST123", "altitudeFt": 18000})
	require.NoError(t, err)
	_, err = h.Coordination(context.Background(), contract.CoordinationEvent{
		Kind: "departure.handoff", From: contract.RoleDeparture, To: contract.RoleApproach, Payload: payload,
	})
	require.NoError(t, err)
	h.World(out(15, 45, 8000))

	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "expect")
	assert.Equal(t, "CYOW", approachState(t, h).Transit)
}

// Passing through is worked until the next controller's sky, and then handed
// to that controller.
func TestAnAircraftPassingThroughIsHandedToTheSkyItIsEntering(t *testing.T) {
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"), Airspace: centreBeyond(),
	})
	h.World(out(15, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)

	inside := out(10, 225, 9000)
	result, err := h.World(inside).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "contact")
	}

	leaving := out(19, 225, 10000)
	leaving.Ownship.HeadingDeg = 225
	result, err = h.World(leaving).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Montreal Center one three two point four five.", result.Transmission.Text)
	assert.Equal(t, string(contract.RoleCenter), approachState(t, h).HandedTo)
}

func distanceFromField(latitude, longitude float64) float64 {
	north := (latitude - cyow.LatitudeDeg) * 60
	east := (longitude - cyow.LongitudeDeg) * 60 * math.Cos(cyow.LatitudeDeg*math.Pi/180)
	return math.Hypot(north, east)
}

// The replay of 1 November: Osan Approach identified AC21 passing through and
// twenty seconds later sent it to Seoul Approach, whose volume overlapping
// Osan's had become the smaller of the two. Osan's own sky still contained it.
func TestAnOverlappingNeighbourIsNotWhereAnAircraftPassingThroughIsGoing(t *testing.T) {
	seoul := contract.StationView{
		ID: "RKSS_APP", Facility: "RKSS", Name: "SEOUL",
		Role: contract.RoleApproach, FrequencyHz: 119050000,
	}
	own := contract.StationView{
		ID: "CYOW_APP", Facility: "CYOW", Name: "OTTAWA TERMINAL",
		Role: contract.RoleApproach, FrequencyHz: approachChannel,
	}
	centre := contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL",
		Role: contract.RoleCenter, FrequencyHz: centreChannel,
	}
	covering := func(latitude, longitude, _ float64) []contract.StationView {
		miles := distanceFromField(latitude, longitude)
		var out []contract.StationView
		if miles >= 8 && miles <= 30 {
			out = append(out, seoul)
		}
		if miles <= 20 {
			out = append(out, own)
		}
		return append(out, centre)
	}
	h := working(t, approach.Dependencies{
		Model: judging("check_in", 0.95, nil), Airports: airports(), Stations: stations(),
		Weather: vfr(), Strips: clearedTo("CYYZ"),
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitude float64) (contract.StationView, bool, error) {
			return covering(latitude, longitude, altitude)[0], true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, latitude, longitude, altitude float64) ([]contract.StationView, error) {
			return covering(latitude, longitude, altitude), nil
		}),
	})
	h.World(out(5, 45, 8000))
	_, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)

	overlapped := out(12, 225, 9000)
	overlapped.Ownship.HeadingDeg = 225
	result, err := h.World(overlapped).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission != nil {
		assert.NotContains(t, result.Transmission.Text, "Seoul")
	}
	assert.Empty(t, approachState(t, h).HandedTo)

	// Leaving its own sky, into the neighbour's: that is a boundary.
	leaving := out(19, 225, 10000)
	leaving.Ownship.HeadingDeg = 225
	result, err = h.World(leaving).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, contact Seoul Approach one one niner point zero five.", result.Transmission.Text)
}
