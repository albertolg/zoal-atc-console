package activation_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// fields is a directory of two airports: the one the aircraft left hours ago
// and the one it is on. Only the second is within reach.
type fields struct {
	byField map[string][]contract.StationView
	here    string
}

func (f *fields) Resolve(_ context.Context, facility string, role contract.Role, tuned contract.FrequencyHz) (contract.StationView, bool, error) {
	var first contract.StationView
	found := false
	for _, station := range f.byField[facility] {
		if station.Role != role {
			continue
		}
		if station.FrequencyHz == tuned {
			return station, true, nil
		}
		if !found {
			first, found = station, true
		}
	}
	return first, found, nil
}

func (f *fields) Controller(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
	return contract.StationView{}, false, nil
}

func (f *fields) At(_ context.Context, facility string) ([]contract.StationView, error) {
	return f.byField[facility], nil
}

func (f *fields) Covering(context.Context, float64, float64, float64) ([]contract.StationView, error) {
	return nil, nil
}

func (f *fields) EnroutePosition(context.Context, string, contract.FrequencyHz) (contract.StationView, bool, error) {
	return contract.StationView{}, false, nil
}

func (f *fields) Reaches(_ context.Context, stationID string, channel contract.FrequencyHz, _ contract.AircraftState) (contract.StationView, bool, error) {
	for _, station := range f.byField[f.here] {
		if station.ID == stationID && station.FrequencyHz == channel {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

// Into Sydney on 10 November, Ground's last position was Queenstown's, four
// hours and a sea earlier. Tower's arrival handoff and every position report
// went there, and Sydney Ground never heard of the aircraft it was talking to.
// Custody is the position working the aircraft while the aircraft is where it
// works.
func TestCustodyEndsWhereThePositionsReachDoes(t *testing.T) {
	ground := contract.StationView{ID: "CYOW_GND", Facility: "CYOW", Role: contract.RoleGround, FrequencyHz: groundChannel}
	landed := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "CYOW",
		ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 45.32, LongitudeDeg: -75.67, OnGround: true},
	}}
	worker, out, _, noted := consoleOver(t, landed, pictures{}, &fields{here: "CYOW", byField: map[string][]contract.StationView{
		"NZQN": {{ID: "NZQN_TWR_GND", Facility: "NZQN", Role: contract.RoleGround, FrequencyHz: 118100000}},
		"CYOW": {ground},
	}})
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleGround, "NZQN", "NZQN_TWR_GND"))

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-tower", outcome(contract.RoleTower,
		contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "tower.handoff", From: contract.RoleTower, To: contract.RoleGround,
			Payload: []byte(`{"runway":"34L","callsign":"TEST123"}`),
		}}})))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CYOW_GND", inputs[0].Station.ID, "the field the aircraft is on, not the one it left")
	assert.True(t, inputs[0].OnFrequency())
}

// A deadline set by a position the aircraft has left fires there, on no
// channel: the position keeps its record and speaks to nobody. Into LaGuardia
// on 1 December Toronto City's Ground/Delivery reminder fired 300 miles away
// on the 121.7 both fields publish, and its menu reached JZA536 (#1295).
func TestATimerAtAPositionOutOfReachReachesNobody(t *testing.T) {
	far := contract.StationView{ID: "CYTZ_GND_DEL", Facility: "CYTZ", Role: contract.RoleDelivery, FrequencyHz: groundChannel}
	here := contract.StationView{ID: "KLGA_DEL", Facility: "KLGA", Role: contract.RoleDelivery, FrequencyHz: groundChannel}
	parked := flights{"flight-a": {
		ID: "flight-a", Callsign: "TEST123", AirportID: "KLGA",
		ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 40.77, LongitudeDeg: -73.87, OnGround: true},
	}}
	worker, out, held, _ := consoleOver(t, parked, pictures{}, &fields{here: "KLGA", byField: map[string][]contract.StationView{
		"CYTZ": {far}, "KLGA": {here},
	}})
	require.NoError(t, held.Schedule(context.Background(), activation.Timer{
		FlightID: "flight-a", Role: contract.RoleDelivery,
		ID: "tx:readback", Kind: "delivery.readback_overdue", Deadline: flying.Add(-time.Second),
		Station: far.ID, Facility: far.Facility,
	}))

	require.NoError(t, worker.FireDue(context.Background()))

	inputs := out.inputs(t, contract.RoleDelivery)
	require.Len(t, inputs, 1)
	assert.Equal(t, far.ID, inputs[0].Station.ID, "still the position that set it")
	assert.Zero(t, inputs[0].Station.FrequencyHz, "and on no channel, 300 miles from it")
	assert.False(t, inputs[0].OnFrequency())
}
