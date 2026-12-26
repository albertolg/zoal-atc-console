package departure_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// An aircraft climbing to the top of this airspace is offered to the centre in
// time for the centre's climb to reach it before it levels.

// climbingToTheTop is an aircraft given twelve thousand, the top here, with
// FL360 filed. The instruction took this long to reach the pilot, who has read
// it back.
func climbingToTheTop(t *testing.T, book *levelBook, took time.Duration) *scenario.Harness {
	t.Helper()
	h := givenTheTop(t, book, took)
	_, err := h.Pilot(context.Background(), "climb and maintain one two thousand, test one two three")
	require.NoError(t, err)
	require.True(t, departureState(t, h).Climb.ReadBack)
	return h
}

func givenTheTop(t *testing.T, book *levelBook, took time.Duration) *scenario.Harness {
	t.Helper()
	board := cleared("4776", 12000)
	board.strip.CruiseAltitudeFt = 36000
	h := working(t, departure.Dependencies{
		Model: &speaking{turns: []judgementStub{
			{Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"passing_altitude_ft": "2000"}},
			{Intent: "readback", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "12000"}},
		}},
		Airports: airports(), Airspace: terminal(), Strips: board, Levels: book,
	})
	h.World(out(4, 45, 2500))
	_, err := h.Pilot(context.Background(), "departure, two thousand climbing")
	require.NoError(t, err)
	require.Equal(t, 12000, departureState(t, h).Climb.AltitudeFt)
	h.Advance(took)
	require.NoError(t, h.Played(context.Background()))
	return h
}

func emptyBook() *levelBook {
	return &levelBook{levels: map[string]contract.LevelAssignment{}}
}

// climbingAt is the aircraft twelve miles out at an altitude, climbing.
func climbingAt(altitudeFt, fpm float64) contract.WorldView {
	view := out(12, 45, altitudeFt)
	view.Ownship.VerticalSpeedFpm = fpm
	return view
}

func reported(t *testing.T, h *scenario.Harness, view contract.WorldView) string {
	t.Helper()
	result, err := h.World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if result.Transmission == nil {
		return ""
	}
	return result.Transmission.Text
}

// Forty seconds for the last call, and twenty for the rest, at 2,200 feet a
// minute: 2,200 feet below the top. On a quiet channel a thousand is enough.
func TestAnAircraftIsHandedOnSoonerWhereCallsWaitLonger(t *testing.T) {
	for _, flown := range []struct {
		name       string
		took       time.Duration
		altitudeFt float64
		fpm        float64
		handed     bool
	}{
		{"a busy channel", 40 * time.Second, 9900, 2200, true},
		{"a busy channel, further down", 40 * time.Second, 9700, 2200, false},
		{"a quiet channel", 6 * time.Second, 10900, 2200, false},
		{"a quiet channel, a thousand feet below", 6 * time.Second, 11000, 2200, true},
		{"a slow climb", 40 * time.Second, 10900, 900, false},
		{"no rate of climb reported", 40 * time.Second, 10900, 0, false},
		{"one very slow call", 5 * time.Minute, 8600, 2200, false},
		{"one very slow call, ninety seconds below", 5 * time.Minute, 8800, 2200, true},
	} {
		t.Run(flown.name, func(t *testing.T) {
			h := climbingToTheTop(t, emptyBook(), flown.took)
			said := reported(t, h, climbingAt(flown.altitudeFt, flown.fpm))
			if flown.handed {
				assert.Contains(t, said, "contact Montreal")
				return
			}
			assert.NotContains(t, said, "contact")
			assert.Empty(t, departureState(t, h).HandedTo)
		})
	}
}

// A leader two miles ahead already at the top is this position's to keep it from.
func TestAnAircraftWithTrafficIsNotHandedOnSooner(t *testing.T) {
	book := emptyBook()
	h := climbingToTheTop(t, book, 40*time.Second)
	start := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	book.levels["ac21"] = contract.LevelAssignment{FlightID: "ac21", AltitudeFt: 12000, At: start, Until: start.Add(time.Hour)}

	assert.NotContains(t, reported(t, h, ahead(climbingAt(9900, 2200), "ac21", 2, 12000)), "contact")
	assert.Empty(t, departureState(t, h).HandedTo)
}

// Nor one whose level the pilot has not read back.
func TestAnAircraftWithItsLevelUnreadIsNotHandedOnSooner(t *testing.T) {
	h := givenTheTop(t, emptyBook(), 40*time.Second)

	assert.NotContains(t, reported(t, h, climbingAt(9900, 2200)), "contact")
	assert.Empty(t, departureState(t, h).HandedTo)
}

// Handed on, its level still stands for everybody to keep clear of, and it is no
// longer this position's to move: another departure in its way is moved instead.
func TestTheLevelOfAnAircraftHandedOnIsNoPositionsToMove(t *testing.T) {
	book := emptyBook()
	h := climbingToTheTop(t, book, 40*time.Second)
	given, found, _ := book.Assigned(context.Background(), "flight-1")
	require.True(t, found)
	require.Equal(t, "CYOW_DEP", given.Station)

	require.Contains(t, reported(t, h, climbingAt(9900, 2200)), "contact Montreal")

	left, found, _ := book.Assigned(context.Background(), "flight-1")
	require.True(t, found)
	assert.Equal(t, 12000, left.AltitudeFt)
	assert.Empty(t, left.Station)
	other := contract.OtherAircraft{Track: contract.Track{FlightID: "flight-1"}, Station: left.Station}
	assert.False(t, other.WorkedInstead(contract.Input{
		Flight: contract.FlightView{ID: "flight-2"}, Station: contract.StationView{ID: "CYOW_DEP"},
	}))
}
