package departure_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

type levelBook struct {
	mu     sync.Mutex
	levels map[string]contract.LevelAssignment
}

func (b *levelBook) Assign(_ context.Context, a contract.LevelAssignment) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.levels[a.FlightID] = a
	return nil
}

func (b *levelBook) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, found := b.levels[flightID]
	return a, found, nil
}

func bookWith(flightID string, feet int) *levelBook {
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	return &levelBook{levels: map[string]contract.LevelAssignment{
		flightID: {FlightID: flightID, AltitudeFt: feet, At: start, Until: start.Add(time.Hour)},
	}}
}

// ahead is another departure some miles ahead on the same track, climbing.
func ahead(view contract.WorldView, flightID string, miles, altitudeFt float64) contract.WorldView {
	own := view.Ownship
	radians := own.HeadingDeg * math.Pi / 180
	meters := miles * 1852
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "participant:" + flightID, FlightID: flightID, Class: contract.TrackParticipant, AircraftType: "A339",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(radians)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: own.HeadingDeg, GroundspeedKts: own.GroundspeedKts,
		Motion: contract.MotionMoving,
	})
	return view
}

func separatedDeparture(t *testing.T, book *levelBook, next ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95,
		Slots: map[string]string{"passing_altitude_ft": "2000", "altitude_ft": "5000"},
	}}, next...)}
	h := working(t, departure.Dependencies{Model: model, Airports: airports(), Airspace: terminal(), Levels: book})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, passing two thousand for five thousand")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Identified)
	return h
}

// Two departures off one runway on one track, two miles apart: the one
// behind is not climbed into the level the one ahead was given (FAA JO 7110.65
// 5-5-4, three miles in the terminal area; 4-5-1, a thousand feet). It gets
// the level beneath, the rest once the traffic is clear, and its level is
// recorded for every other position.
func TestADepartureBehindIsNotClimbedIntoTheLevelAhead(t *testing.T) {
	book := bookWith("ac21", 8000)
	h := separatedDeparture(t, book, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	climbing := ahead(out(6, 45, 4000), "ac21", 2, 6000)
	climbing.Tracks[len(climbing.Tracks)-1].VerticalSpeedFpm = 1500
	h.World(climbing)

	result, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable eight thousand due traffic, climb and maintain seven thousand, expect higher.",
		result.Transmission.Text)
	assert.Equal(t, 8000, departureState(t, h).WantedFt)
	given, found, _ := book.Assigned(context.Background(), "flight-1")
	require.True(t, found)
	assert.Equal(t, 7000, given.AltitudeFt)

	// The traffic has gone.
	h.World(out(8, 45, 7000))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Equal(t, "TEST123, climb and maintain eight thousand.", cleared.Transmission.Text)
}

// Converging at one altitude inside two minutes: a safety alert with a turn
// that resolves it (2-1-6), to the right for head-on traffic.
func TestADepartureAboutToLoseSeparationIsAlerted(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}})
	result, err := h.World(oncoming(out(6, 45, 5000), 5000)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic alert, twelve o'clock")
	assert.Contains(t, result.Transmission.Text, "advise you turn right heading")
	assert.Contains(t, result.Transmission.Text, "immediately")
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category)
	assert.True(t, result.Transmission.RequiresReadback)
	vector := departureState(t, h).Vector
	require.NotNil(t, vector)
	assert.True(t, vector.Alert)
	assert.Equal(t, "oncoming", vector.Spacing)
	assert.Zero(t, departureState(t, h).WantedFt, "a turn replaces no level")
}

// The same traffic ten miles away is turned away from in good time, and nobody
// is alerted.
func TestADepartureIsTurnedAwayFromTrafficInGoodTime(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}})
	view := out(6, 45, 5000)
	ownshipPosition := view.Ownship.Position()
	at := ownshipPosition.Ahead(45, 10, time.Hour)
	view.Tracks = []contract.Track{{
		ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "DH8D",
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
		AltitudeFtMSL: 5000, GroundTrackDeg: 225, GroundspeedKts: 220, Motion: contract.MotionMoving,
	}}
	result, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "traffic, twelve o'clock")
	assert.Contains(t, result.Transmission.Text, "turn right heading")
	assert.NotContains(t, result.Transmission.Text, "immediately")
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.Separates, "it goes ahead of routine calls")
}

// At a simulated O'Hare a turn for traffic waited a minute and a half for the
// channel and was said after a newer alert. Out of date, it is not said: the
// heading is off the record, and the next report turns the aircraft from where it
// is, in the first one's place in line.
func TestATurnForTrafficNeverSaidIsWorkedOutAgain(t *testing.T) {
	h := separatedDeparture(t, &levelBook{levels: map[string]contract.LevelAssignment{}})
	seen := func(out contract.WorldView, miles float64) contract.WorldView {
		at := out.Ownship.Position()
		there := at.Ahead(45, miles, time.Hour)
		out.Tracks = []contract.Track{{
			ID: "oncoming", Class: contract.TrackParticipant, AircraftType: "DH8D",
			LatitudeDeg: there.LatitudeDeg, LongitudeDeg: there.LongitudeDeg,
			AltitudeFtMSL: 5000, GroundTrackDeg: 225, GroundspeedKts: 220, Motion: contract.MotionMoving,
		}}
		return out
	}
	observe := func(view contract.WorldView) *contract.Transmission {
		t.Helper()
		result, err := h.World(view).WorldChanged(t.Context(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		return result.Transmission
	}
	before := departureState(t, h)
	turn := observe(seen(out(6, 45, 5000), 10))
	require.NotNil(t, turn)
	require.NotNil(t, departureState(t, h).Vector)
	require.False(t, turn.StaleAt.IsZero(), "it is right for only so long")

	h.Advance(61 * time.Second)
	_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: turn.ID, Reason: contract.DeliveryStale})
	require.NoError(t, err)
	state := departureState(t, h)
	assert.Equal(t, before.Vector, state.Vector, "a turn nobody heard was never given")
	assert.Equal(t, before.Climb, state.Climb)
	assert.Empty(t, state.AlertedTracks)

	again := observe(seen(out(6.5, 45, 5000), 9))
	require.NotNil(t, again)
	assert.Contains(t, again.Text, "turn right heading")
	assert.True(t, again.Separates)
	assert.Equal(t, turn.StaleAt.Add(-time.Minute), again.OwedSince, "it keeps the first one's place in line")

	require.NoError(t, h.Played(t.Context()))
	assert.Empty(t, departureState(t, h).Separations)
	assert.NotNil(t, departureState(t, h).Vector)
}

// A part-way level the aircraft is almost at is no level: climbing through
// 6,500 with traffic at eight, it would be through seven thousand before the
// words were finished.
func TestAPartWayLevelTheAircraftIsAlmostAtIsNotGiven(t *testing.T) {
	book := bookWith("ac21", 8000)
	h := separatedDeparture(t, book, judgementStub{
		Intent: "altitude_request", Confidence: 0.94, Slots: map[string]string{"altitude_ft": "8000"},
	})
	h.World(ahead(out(6, 45, 6500), "ac21", 2, 8000))

	result, err := h.Pilot(context.Background(), "request eight thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.NotContains(t, result.Transmission.Text, "seven thousand")
}
