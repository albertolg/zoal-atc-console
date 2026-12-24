package ground_test

import (
	"context"
	"sync"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// turningField is a field whose runway in use changes when the test says so,
// as a new METAR changes it.
type turningField struct {
	mu     sync.Mutex
	runway string
}

func (f *turningField) set(runway string) { f.mu.Lock(); f.runway = runway; f.mu.Unlock() }

func (f *turningField) configuration() contract.Configuration {
	return contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
		f.mu.Lock()
		defer f.mu.Unlock()
		return contract.RunwayInUse{Runway: f.runway}, f.runway != "", nil
	})
}

func turningGround(t *testing.T, field *turningField, slots map[string]string) *scenario.Harness {
	t.Helper()
	h, err := scenario.New(ground.New(ground.Dependencies{
		Model:    judging("taxi_request", 0.95, slots),
		Surfaces: surfaces(), Stations: stations(), Field: field.configuration(),
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", FrequencyHz: groundChannel})
	h.Tune(groundChannel)
	return h
}

// A departure taxiing to the runway in use when the field turns round is sent
// to the new one from where it is, with the reason, and owes the readback
// (#1225). Before, Ground let it reach the old runway and handed it to Tower
// there.
func TestATaxiToTheRunwayInUseFollowsARunwayChange(t *testing.T) {
	field := &turningField{runway: "25"}
	h := turningGround(t, field, nil)
	h.World(at("gate12"))

	first, err := h.Pilot(context.Background(), "gate twelve, ready to taxi")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	assert.Contains(t, first.Transmission.Text, "taxi to runway two five")

	quiet, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, quiet.Transmission, "nothing has changed")

	field.set("07")
	changed, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, changed.Transmission)
	assert.Equal(t, "TEST123, runway change, taxi to runway zero seven via Charlie, Alpha, hold short of runway zero seven.", changed.Transmission.Text)
	assert.True(t, changed.Transmission.RequiresReadback)

	state := groundState(t, h)
	require.NotNil(t, state.Taxi)
	assert.Equal(t, "07", state.Taxi.Destination)
	assert.Equal(t, "07", state.Taxi.FieldRunway)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission, "the aircraft already has the new runway")
}

// A runway the pilot asked for that was not the one in use is the pilot's,
// and a change of the field's runway does not move it.
func TestARunwayThePilotAskedForStaysThroughARunwayChange(t *testing.T) {
	field := &turningField{runway: "25"}
	h := turningGround(t, field, map[string]string{"destination": "runway 07"})
	h.World(at("gate12"))

	first, err := h.Pilot(context.Background(), "gate twelve, request taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, first.Transmission)
	assert.Contains(t, first.Transmission.Text, "runway zero seven")

	field.set("14")
	h.World(at("a1"))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, result.Transmission)
	assert.Equal(t, "07", groundState(t, h).Taxi.Destination)
}
