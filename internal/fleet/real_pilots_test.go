package fleet

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// recorded is a flight store holding these records.
type recorded struct {
	flight.Store
	records []flight.Record
}

func (r *recorded) List(context.Context) ([]flight.Record, error) {
	return append([]flight.Record(nil), r.records...), nil
}

// holding is the flights somebody holds a socket for.
type holding map[string]bool

func (h holding) Holder(_ context.Context, flightID string) (string, uint64, bool) {
	return "console", 1, h[flightID]
}

func (h holding) Holders(_ context.Context, flightIDs []string) (map[string]flight.Holding, error) {
	holders := map[string]flight.Holding{}
	for _, id := range flightIDs {
		if h[id] {
			holders[id] = flight.Holding{Console: "console", Epoch: 1}
		}
	}
	return holders, nil
}

// A rollout closes the pilot's socket and the client redials seconds later. A
// tick in between still counts the pilot, so the aircraft around them are not
// let go.
func TestAPilotReconnectingKeepsTheirTraffic(t *testing.T) {
	now := time.Date(2026, 12, 8, 14, 21, 35, 0, time.UTC)
	lax := contract.AircraftState{LatitudeDeg: 33.9425, LongitudeDeg: -118.4081, OnGround: true}
	const ground = contract.FrequencyHz(121400000)
	pilot := func(id string, gone, observed time.Time) flight.Record {
		return flight.Record{ID: id, Ownship: lax, ActiveFrequencyHz: ground, ObservedAt: observed, DisconnectedAt: gone}
	}
	for _, c := range []struct {
		name   string
		record flight.Record
		held   bool
		here   bool
	}{
		{"connected", pilot("real", time.Time{}, now), true, true},
		// A simulator paused keeps its socket and reports nothing.
		{"connected and silent two minutes", pilot("real", time.Time{}, now.Add(-2*time.Minute)), true, true},
		{"connected and silent ten minutes", pilot("real", time.Time{}, now.Add(-10*time.Minute)), true, false},
		{"away five seconds", pilot("real", now.Add(-5*time.Second), now.Add(-5*time.Second)), false, true},
		// The console holding the socket was killed and recorded no
		// disconnection, so the flight was last known at its last report.
		{"lost without a word", pilot("real", time.Time{}, now.Add(-5*time.Second)), false, true},
		{"gone a minute", pilot("real", now.Add(-time.Minute), now.Add(-time.Minute)), false, false},
		{"flown by the console", pilot(flight.SimulatedPrefix+"tt:1", time.Time{}, now), true, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			s := &spawner{flights: flight.New(&recorded{records: []flight.Record{c.record}},
				holding{c.record.ID: c.held}, flight.FlightsConfig{})}
			pilots, err := s.pilotsNow(context.Background(), now)
			require.NoError(t, err)
			beside := motion.At(33.95, -118.40)
			assert.Equal(t, c.here, stillFlown(pilots, beside, 0), "the aircraft beside them")
			if c.here {
				require.Len(t, pilots, 1)
				assert.Equal(t, ground, pilots[0].Channel, "still on the channel they were listening to")
			}
		})
	}
}

// A real pilot on the ground is shown to the fleet's taxis, and one stops
// behind the pilot, here at a hold line.
func TestTheFleetsTaxisStopBehindARealPilot(t *testing.T) {
	route := []motion.Point{motion.At(44.877363, -93.207088), motion.At(44.877162, -93.206619),
		motion.At(44.875091, -93.201852), motion.At(44.874816, -93.202088)}
	dal506 := contract.AircraftState{LatitudeDeg: 44.87506, LongitudeDeg: -93.2019596, HeadingDeg: 176, OnGround: true}
	records := []flight.Record{{ID: "05eed482f630b758", Callsign: "DAL506", Ownship: dal506}}
	flights := flight.New(&recorded{records: records}, holding{"05eed482f630b758": true}, flight.FlightsConfig{})

	fleet := newSky(&nowhere{}, nil)
	fft2166 := &motion.Flight{State: motion.State{Position: route[0], HeadingDeg: 121, OnGround: true},
		Perf: motion.PerformanceOf("A21N"), Phase: motion.PhaseStopped}
	fft2166.Taxi(route, route[3:])
	fleet.add(flight.SimulatedPrefix+"tt:195561:20261211", fft2166, "KMSP", "KATL", nil, wire.TelemetrySnapshot{})

	go func() { _ = watchPilots(flights, fleet)(t.Context()) }()
	require.Eventually(t, func() bool {
		fleet.mu.Lock()
		defer fleet.mu.Unlock()
		return len(fleet.pilots) == 1
	}, 3*pilotsOnGroundEvery, 20*time.Millisecond, "the fleet sees the pilot")

	for range 480 {
		fleet.mu.Lock()
		fleet.keepDistance()
		fft2166.Advance(0.25)
		fleet.mu.Unlock()
	}
	gap := motion.DistanceNM(fft2166.State.Position, motion.At(dal506.LatitudeDeg, dal506.LongitudeDeg)) * motion.MetresPerNM
	assert.Less(t, fft2166.State.GroundspeedKts, 0.5, "stopped")
	assert.Greater(t, gap, 50.0, "behind the pilot, not inside them")
}

// The fleet's taxis see every real pilot here and on the ground, as somebody
// flown by a person; not the aircraft the fleet flies, which it shows them
// already, nor one in the air, nor one who left.
func TestTheRealPilotsOnTheGroundAreTheOnesHere(t *testing.T) {
	now := time.Date(2026, 12, 10, 23, 49, 0, 0, time.UTC)
	msp := contract.AircraftState{LatitudeDeg: 44.87506, LongitudeDeg: -93.2019596, HeadingDeg: 176, GroundspeedKts: 3, OnGround: true}
	aloft := msp
	aloft.OnGround = false
	got := pilotsOnGround([]flight.Record{
		{ID: "real", Connected: true, Ownship: msp},
		// Paused on a taxiway, it is still in the way.
		{ID: "silent ten minutes", Connected: true, ObservedAt: now.Add(-10 * time.Minute), Ownship: msp},
		{ID: "away five seconds", DisconnectedAt: now.Add(-5 * time.Second), Ownship: msp},
		{ID: "gone a minute", DisconnectedAt: now.Add(-time.Minute), Ownship: msp},
		{ID: "airborne", Connected: true, Ownship: aloft},
		{ID: "nowhere", Connected: true, Ownship: contract.AircraftState{OnGround: true}},
		{ID: flight.SimulatedPrefix + "tt:1", Connected: true, Ownship: msp},
	}, now)
	require.Len(t, got, 3, "the pilot connected, the one away five seconds and the one who is silent")
	for _, pilot := range got {
		assert.True(t, pilot.Piloted)
		assert.Equal(t, motion.State{Position: motion.At(msp.LatitudeDeg, msp.LongitudeDeg), HeadingDeg: 176, GroundspeedKts: 3, OnGround: true},
			pilot.State)
	}
}
