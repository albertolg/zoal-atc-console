package fleet

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// entryBeside is UAL631 as UAL1424 was put in the air at Denver (kden/13, minute 162.3):
// 2.2 miles to its right and 218 feet above it, bound for the other parallel.
var entryBeside = motion.State{Position: motion.Destination(spawnedEnroute, 76, 2.2), AltitudeFt: 9218,
	HeadingDeg: 90, GroundspeedKts: 198}

func entryRecord(id string, at motion.State) flight.Record {
	return flight.Record{ID: id, ObservedAt: time.Now(), Ownship: contract.AircraftState{
		LatitudeDeg: at.Position.LatitudeDeg, LongitudeDeg: at.Position.LongitudeDeg,
		AltitudeFtMSL: at.AltitudeFt, OnGround: at.OnGround}}
}

func (r *spawnedRig) entryFlown(id string, at motion.State) {
	r.fleet.add(id, motion.Airborne(at, motion.PerformanceOf("A319")), "WEST", "EAST", nil, wire.TelemetrySnapshot{})
}

// Whoever flies it, an aircraft near keeps a flight out of the air, and the flight is
// flown once it is alone.
func TestNoAircraftIsPutInTheAirBesideAnother(t *testing.T) {
	elsewhere := aipilot.IDPrefix + "tt:9:20261231"
	for name, c := range map[string]struct {
		put, gone func(r *spawnedRig)
	}{
		"one of this fleet": {
			func(r *spawnedRig) { r.entryFlown(elsewhere, entryBeside) },
			func(r *spawnedRig) { r.fleet.remove(elsewhere) }},
		"a real pilot": {
			func(r *spawnedRig) { r.people.records = []flight.Record{entryRecord("real", entryBeside)} },
			func(r *spawnedRig) { r.people.records = nil }},
		"one another console flies": {
			func(r *spawnedRig) {
				r.flights = flight.New(r.people, holding{elsewhere: true}, flight.FlightsConfig{})
				r.people.records = []flight.Record{entryRecord(elsewhere, entryBeside)}
			},
			func(r *spawnedRig) { r.people.records = nil }},
	} {
		t.Run(name, func(t *testing.T) {
			r := spawnedOver(t, spawnedNoon)
			c.put(r)
			with := spawnedClearSky()
			f, flightID := spawnedCatch(t, r, spawnedEnroute, 0, with)
			require.Empty(t, r.flying(1))
			assert.False(t, r.claimed(t, flightID))
			assert.Empty(t, with.arrivals, "it holds no place in the stream")
			assert.True(t, r.waits(f.ID, time.Now()))
			assert.False(t, r.waits(f.ID, time.Now().Add(waitFor)), "asked about again after fifteen seconds")

			c.gone(r)
			_, flightID = spawnedCatch(t, r, spawnedEnroute, 0, with)
			assert.Equal(t, flightID, r.flying(1))
		})
	}
}

func TestAnAircraftFarEnoughOffKeepsNobodyOutOfTheAir(t *testing.T) {
	for name, there := range map[string]motion.State{
		"beside it, over five miles":        {Position: motion.Destination(spawnedEnroute, 76, 5.1), AltitudeFt: 9000},
		"in its place, 1,500 feet above":    {Position: spawnedEnroute, AltitudeFt: 10500},
		"in its place, on the ground there": {Position: spawnedEnroute, AltitudeFt: 9000, OnGround: true},
	} {
		t.Run(name, func(t *testing.T) {
			r := spawnedOver(t, spawnedNoon)
			r.people.records = []flight.Record{entryRecord("real", there)}
			_, flightID := spawnedCatch(t, r, spawnedEnroute, 0, spawnedClearSky())
			assert.Equal(t, flightID, r.flying(1))
		})
	}
}

// Not knowing who is near is no reason to think nobody is.
func TestWithTheTrafficUnreadAFlightWaits(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	r.flights = flight.New(&spawnedLostFlights{}, holding{}, flight.FlightsConfig{})
	f, _ := spawnedCatch(t, r, spawnedEnroute, 0, spawnedClearSky())
	assert.Empty(t, r.flying(1))
	assert.True(t, r.waits(f.ID, time.Now()))
}
