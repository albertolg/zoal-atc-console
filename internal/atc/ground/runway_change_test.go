package ground_test

import (
	"context"
	"encoding/json"
	"os"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// turningField is a field whose runway in use the test can change, as a new
// METAR would.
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

// When the runway in use changes, a departure taxiing to the old one is sent to
// the new one from where it is, with the reason, and owes the readback.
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

// A pilot who asked for a runway other than the one in use keeps it when the
// runway in use changes.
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

// At a simulated Denver the field turned from west to north at minute 120 as UAL480
// stopped at the hold line of 25. Three aircraft had come up behind it on Golf, the only
// way back, so no route to the new runway could be reserved. Ground went on trying for the hour
// left and never gave it to Tower, and 20 aircraft stood behind it. These are the
// positions at minute 127.
func TestAnAircraftAtTheOldRunwayGoesToTowerWhenItCannotBeTaxiedToTheNewOne(t *testing.T) {
	body, err := os.ReadFile("testdata/kden_surface.json")
	require.NoError(t, err)
	var surface contract.Surface
	require.NoError(t, json.Unmarshal(body, &surface))
	golf := []string{"n135", "n136", "n134", "n467", "n468", "n393"}

	for _, test := range []struct {
		name   string
		behind []string
		tower  bool
	}{
		{"a line behind it", []string{"UAL2643", "SKW5757", "UAL1874"}, true},
		{"nobody behind it", nil, false},
	} {
		t.Run(test.name, func(t *testing.T) {
			field := &turningField{runway: "25"}
			zones := newAuthority()
			h, err := scenario.New(ground.New(ground.Dependencies{
				Model: judging("taxi_request", 0.95, nil), Zones: zones, Field: field.configuration(),
				Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
					return surface, true, nil
				}),
			}))
			require.NoError(t, err)
			h.Flight(contract.FlightView{ID: "UAL480", Callsign: "UAL480"})
			h.Station(contract.StationView{ID: "KDEN_GND", Facility: "KDEN", FrequencyHz: groundChannel})
			h.Tune(groundChannel)

			onGolf := standingAt(39.849920, -104.684080)
			onGolf.Ownship.HeadingDeg = 180
			onGolf.Ownship.GroundspeedKts = 15
			_, err = h.World(onGolf).Pilot(t.Context(), "Ground, request taxi")
			require.NoError(t, err)
			require.Equal(t, "25", groundState(t, h).Taxi.Destination)

			for _, callsign := range test.behind {
				for _, zone := range contract.ZonesAlong("KDEN", callsign, "taxi", time.Time{}, golf) {
					zones.give(zone)
				}
			}
			field.set("34L")
			atTheLine := standingAt(39.841644, -104.684173)
			atTheLine.Ownship.HeadingDeg = 181
			_, err = h.World(atTheLine).WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			if !test.tower {
				assert.Equal(t, "34L", groundState(t, h).Taxi.Destination, "there is a way back")
				return
			}
			assert.Empty(t, groundState(t, h).OfferedToTower, "the way back may come free in a moment")

			h.Advance(2 * time.Minute)
			_, err = h.WorldChanged(t.Context(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Equal(t, "25", groundState(t, h).OfferedToTower)
		})
	}
}
