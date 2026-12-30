package fleet

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// spawnedFullField is a stand authority with every stand held for somebody
// else, which remembers what it was asked for.
type spawnedFullField struct {
	contract.Stands
	asked map[string]int
}

func (a *spawnedFullField) Hold(_ context.Context, h contract.StandHold) (contract.StandHold, bool, error) {
	a.asked[h.Stand]++
	h.FlightID = "somebody else"
	return h, false, nil
}

// A departure refused eight different stands waits for the next tick rather
// than asking after every gate of a big field.
func TestADepartureRefusedEightStandsWaits(t *testing.T) {
	var stands []navdata.Stand
	for i := range standTries + 4 {
		stands = append(stands, navdata.Stand{Name: fmt.Sprintf("Gate %d", i), Kind: "gate", Width: "C",
			LatitudeDeg: 45 + float64(i)*0.01, LongitudeDeg: -75})
	}
	full := &spawnedFullField{asked: map[string]int{}}
	s := &spawner{standHolds: full, log: slog.New(slog.DiscardHandler)}
	taken := map[string]bool{"Gate 0": true}
	assert.Nil(t, s.standFor(t.Context(), stands, taken, nil, need("C", 35), timetable.Flight{ID: 1, Origin: "WEST"}, "ai:tt:1", time.Now()))
	assert.Len(t, full.asked, standTries, "each asked for once")
	assert.NotContains(t, full.asked, "Gate 0")
	assert.Equal(t, map[string]bool{"Gate 0": true}, taken, "a stand held for an arrival is free again when it is let go")

	alone := &spawner{}
	assert.NotNil(t, alone.standFor(t.Context(), stands, taken, nil, need("C", 35), timetable.Flight{ID: 1}, "ai:tt:1", time.Now()),
		"with no authority, any stand nobody is on")
}

// A stand goes back only from the flight that holds it, and one that could
// not be given back is logged.
func TestAStandIsGivenBackByTheFlightThatHoldsIt(t *testing.T) {
	client := worldRedis(t)
	holds := redisstore.NewStandStore(client)
	var said bytes.Buffer
	s := &spawner{standHolds: holds, log: slog.New(slog.NewTextHandler(&said, nil))}
	hold := func(flightID string) bool {
		_, mine, err := holds.Hold(t.Context(), contract.StandHold{Facility: "WEST", Stand: "Gate 1", FlightID: flightID,
			Until: time.Now().Add(time.Minute)})
		require.NoError(t, err)
		return mine
	}
	require.True(t, hold("a"))
	s.releaseStand(t.Context(), "WEST", "Gate 1", "b")
	assert.False(t, hold("b"), "it was never b's")
	// A console stopping gives back what it holds after its context ended.
	stopped, stop := context.WithCancel(t.Context())
	stop()
	s.releaseStand(stopped, "WEST", "Gate 1", "a")
	assert.True(t, hold("b"))
	assert.Empty(t, said.String())

	require.NoError(t, client.Close())
	s.releaseStand(t.Context(), "WEST", "Gate 1", "b")
	assert.Contains(t, said.String(), "departure stand not given back")
}

// What a type needs of a stand is what is published of it: a narrow-body's
// room where nothing is.
func TestWhatATypeNeedsOfAStand(t *testing.T) {
	published := map[string]contract.AircraftSize{
		"B77W": {WingspanFt: 212.6, Engine: "jet"}, "DH8D": {WingspanFt: 93.2, Engine: "turboprop"},
		"C172": {WingspanFt: 36.1, Engine: "piston"}, "GLID": {Engine: "none"},
	}
	s := &spawner{sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		size, known := published[designator]
		return size, known
	})}
	for designator, want := range map[string]standNeed{
		"B77W": {letter: "E", class: "jets", spanM: 64.8}, "DH8D": {letter: "C", class: "turboprops", spanM: 28.4},
		"C172": {letter: "A", class: "props", spanM: 11}, "GLID": {spanM: defaultSpanM}, "ZZZZ": {spanM: defaultSpanM},
	} {
		got := s.standNeed(t.Context(), designator)
		assert.InDelta(t, want.spanM, got.spanM, 0.05, designator)
		got.spanM = want.spanM
		assert.Equal(t, want, got, designator)
	}
	assert.Equal(t, standNeed{spanM: defaultSpanM}, (&spawner{}).standNeed(t.Context(), "B77W"), "no published sizes")
}

// Everything on the ground at a field takes room there, as wide as it is: this
// console's aircraft, counted once and where they are now, another console's,
// and a real pilot's. One in the air, elsewhere or gone takes none.
func TestEveryAircraftOnTheGroundAtAFieldTakesRoomThere(t *testing.T) {
	at := func(lon float64) contract.AircraftState {
		return contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: lon, OnGround: true}
	}
	aloft := at(-75.003)
	aloft.OnGround = false
	const mine, theirs = flight.SimulatedPrefix + "tt:1:20261224", flight.SimulatedPrefix + "tt:2:20261224"
	records := &recorded{records: []flight.Record{
		{ID: mine, Ownship: at(-75.009), AircraftType: "B77W"},
		{ID: theirs, Ownship: at(-75.001), AircraftType: "B77W"},
		{ID: "real", Ownship: at(-75.002), AircraftType: "C172"},
		{ID: "aloft", Ownship: aloft},
		{ID: "at east", Ownship: at(-73)},
		{ID: "gone", Ownship: at(-75.004)},
	}}
	fleet := newSky(nil, nil)
	add := func(id string, lon float64, icaoType string) {
		fleet.add(id, motion.Parked(motion.At(45, lon), 0, 0, motion.PerformanceOf(icaoType)), "WEST", "", nil, wire.TelemetrySnapshot{})
		fleet.identify(id, "", icaoType, 1)
	}
	add(mine, -75, "B77W")
	add(flight.SimulatedPrefix+"op:EAST:1", -73, "B77W")
	s := &spawner{fleet: fleet, sizes: contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		span := map[string]float64{"B77W": 200, "C172": 40}[designator]
		return contract.AircraftSize{WingspanFt: span}, span > 0
	}), flights: flight.New(records, holding{mine: true, theirs: true, "real": true, "aloft": true, "at east": true}, flight.FlightsConfig{})}

	west := &navdata.Airport{LatitudeDeg: 45, LongitudeDeg: -75}
	spans := map[motion.Point]float64{}
	parked := s.parked(t.Context(), west)
	for _, a := range parked {
		spans[a.at] = a.spanM
	}
	assert.Len(t, parked, 3)
	assert.Equal(t, map[motion.Point]float64{motion.At(45, -75): 200 * 0.3048, motion.At(45, -75.001): 200 * 0.3048,
		motion.At(45, -75.002): 40 * 0.3048}, spans)

	s.flights = flight.New(&spawnedLostFlights{}, holding{}, flight.FlightsConfig{})
	assert.Len(t, s.parked(t.Context(), west), 1, "with nobody else to see, its own are still there")
}

// An operator's aircraft is put at the stand named, or the first one free,
// facing as the stand does, with its radio on the first position a departure
// calls there. Its nose gear is on the stand's point, so it stands and reports
// itself nine tenths of its wheelbase back from there: an A220-300's is 48.0
// feet, and the stand faces east.
func TestAnAircraftAtAStandReportsTheStand(t *testing.T) {
	data := worldData(t, worldRedis(t))
	parked, snapshot, err := atStand(t.Context(), data, "WEST", "gate 2", "BCS3", nil)
	require.NoError(t, err)
	assert.Equal(t, motion.PhaseParked, parked.Phase)
	gate := motion.At(45.0035, -75.0125)
	assert.InDelta(t, 48.0*0.3048*0.9, motion.DistanceNM(gate, parked.State.Position)*motion.MetresPerNM, 0.01)
	assert.InDelta(t, 270, motion.BearingDeg(gate, parked.State.Position), 0.01, "behind the stand's point")
	assert.Less(t, motion.DistanceNM(gate, motion.NoseGear(parked.State, parked.Perf))*motion.MetresPerNM, 0.01)
	assert.InDelta(t, 90, parked.State.HeadingDeg, 1e-6)
	assert.InDelta(t, 100, parked.State.AltitudeFt, 1e-6, "the field's elevation")
	assert.Equal(t, []any{parked.State.Position.LatitudeDeg, parked.State.Position.LongitudeDeg, 90.0, true, 121.3, "WEST", 1200},
		[]any{snapshot.LatitudeDeg, snapshot.LongitudeDeg, snapshot.HeadingTrueDeg, snapshot.OnGround,
			snapshot.COM1FreqMHz, snapshot.AirportID, snapshot.TransponderCode})

	first := parked.State.Position
	free, _, err := atStand(t.Context(), data, "WEST", "", "BCS3", func(at motion.Point) bool { return at == motion.At(45.0025, -75.0125) })
	require.NoError(t, err)
	assert.Equal(t, first, free.State.Position, "Gate 1 is taken")
}

func TestAnAircraftThatCannotBeStoodIsRefused(t *testing.T) {
	r := spawnedOver(t, spawnedNoon)
	whole, lost := r.data, r.lostData(t)
	for _, c := range []struct {
		icao, stand string
		data        published
		want        string
	}{
		{"ZZZZ", "", whole, "ZZZZ is not in the navdata"},
		{"WEST", "Gate 99", whole, `WEST publishes no stand "Gate 99"`},
		{"BARE", "", spawnedWiderWorld(t), "BARE publishes no delivery, ground or tower frequency"},
		{"WEST", "", lost, "closed"},
		{"WEST", "", published{dataset: whole.dataset, directory: lost.directory}, "closed"},
	} {
		parked, _, err := atStand(t.Context(), c.data, c.icao, c.stand, "BCS3", nil)
		require.ErrorContains(t, err, c.want)
		assert.Nil(t, parked)
	}
}
