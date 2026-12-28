package center_test

import (
	"context"
	"math"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// levelBook is the shared level record, in memory.
type levelBook struct {
	mu     sync.Mutex
	levels map[string]contract.LevelAssignment
}

func newLevelBook() *levelBook { return &levelBook{levels: map[string]contract.LevelAssignment{}} }

func (b *levelBook) Assign(_ context.Context, a contract.LevelAssignment) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	if standing, found := b.levels[a.FlightID]; found && standing.At.After(a.At) {
		return nil
	}
	b.levels[a.FlightID] = a
	return nil
}

func (b *levelBook) Assigned(_ context.Context, flightID string) (contract.LevelAssignment, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	a, found := b.levels[flightID]
	return a, found, nil
}

// westbound is this aircraft over Montreal's sky heading west at 400 knots.
func westbound(altitudeFt float64) contract.WorldView {
	view := flying(-74, altitudeFt, 270)
	view.Ownship.GroundspeedKts = 400
	return view
}

// participant puts another console's aircraft some miles away on a bearing,
// flying a track at a speed.
func participant(view contract.WorldView, flightID string, bearingDeg, miles, altitudeFt, trackDeg, speedKts float64) contract.WorldView {
	radians := bearingDeg * math.Pi / 180
	meters := miles * 1852
	own := view.Ownship
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "participant:" + flightID, FlightID: flightID, Class: contract.TrackParticipant,
		Callsign: "AC21", AircraftType: "A339",
		LatitudeDeg:   own.LatitudeDeg + meters*math.Cos(radians)/111320,
		LongitudeDeg:  own.LongitudeDeg + meters*math.Sin(radians)/(111320*math.Cos(own.LatitudeDeg*math.Pi/180)),
		AltitudeFtMSL: altitudeFt, GroundTrackDeg: trackDeg, GroundspeedKts: speedKts,
		Motion: contract.MotionMoving,
	})
	return view
}

// climbing is a view whose last track is on its way up to the level it was given.
func climbing(view contract.WorldView) contract.WorldView {
	view.Tracks[len(view.Tracks)-1].VerticalSpeedFpm = 1500
	return view
}

func separating(t *testing.T, book *levelBook, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	model := &speaking{turns: append([]judgementStub{{
		Intent: "check_in", Confidence: 0.95, Slots: map[string]string{"altitude_ft": "13000"},
	}}, turns...)}
	h, err := scenario.New(center.New(center.Dependencies{Model: model, Airspace: airspace(), Levels: book}))
	require.NoError(t, err)
	h.Station(contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel})
	h.Tune(centreChannel)
	return h
}

func requesting(feet string) judgementStub {
	return judgementStub{Intent: "altitude_request", Confidence: 0.95, Slots: map[string]string{"altitude_ft": feet}}
}

// A level taken by traffic on the same route is refused, and the nearest
// separated one is given with the rest to follow. Radar separation here is five
// miles (FAA JO 7110.65 5-5-4).
func TestALevelTakenByTrafficAheadIsNotGivenAgain(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "ac21", AltitudeFt: 40000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h := separating(t, book, requesting("40000"))
	world := climbing(participant(westbound(13000), "ac21", 270, 4, 20000, 270, 400))
	h.World(world)
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, one three thousand")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level four zero zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable flight level four zero zero due traffic, climb and maintain flight level three eight zero, expect higher.",
		result.Transmission.Text)
	state := centerState(t, h)
	assert.Equal(t, 40000, state.WantedFt, "still owed")
	assert.Equal(t, 38000, state.Assigned.AltitudeFt)

	given, found, _ := book.Assigned(context.Background(), "flight-1")
	require.True(t, found, "and recorded where every other position can see it")
	assert.Equal(t, 38000, given.AltitudeFt)
}

// The level still owed is given once the traffic is clear, without being asked
// for.
func TestTheOwedLevelIsGivenWhenTheTrafficIsClear(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "ac21", AltitudeFt: 40000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h := separating(t, book, requesting("40000"))
	h.World(participant(westbound(13000), "ac21", 270, 4, 20000, 270, 400))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, one three thousand")
	require.NoError(t, err)
	_, err = h.Pilot(context.Background(), "request flight level four zero zero")
	require.NoError(t, err)

	// The traffic has turned off north and is thirty miles away.
	h.World(participant(westbound(30000), "ac21", 0, 30, 40000, 0, 400))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level four zero zero.", result.Transmission.Text)
	assert.Zero(t, centerState(t, h).WantedFt)
}

// A level well clear of the traffic is given as asked.
func TestASeparatedLevelIsGivenAsAsked(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "ac21", AltitudeFt: 40000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h := separating(t, book, requesting("36000"))
	h.World(participant(westbound(30000), "ac21", 270, 4, 40000, 270, 400))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen")
	require.NoError(t, err)
	result, err := h.Pilot(context.Background(), "request flight level three six zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, climb and maintain flight level three six zero.", result.Transmission.Text)
}

// Two aircraft at one level closing head-on get an immediate safety alert with
// the level that resolves it (FAA JO 7110.65 2-1-6).
func TestAnAircraftAboutToLoseSeparationIsAlerted(t *testing.T) {
	h, result := alertedHeadOn(t)
	assert.Contains(t, result.Transmission.Text, "traffic alert, twelve o'clock")
	assert.Contains(t, result.Transmission.Text, "advise you descend and maintain flight level three four zero immediately")
	assert.Equal(t, contract.CategorySafetyAlert, result.Transmission.Category, "said before anything else waiting")
	assert.True(t, result.Transmission.RequiresReadback)
	require.Len(t, result.Transmission.Elements, 1, "what an aircraft this console flies obeys")
	assert.Equal(t, 34000, result.Transmission.Elements[0].Altitude.Feet)

	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	if again.Transmission != nil {
		assert.NotContains(t, again.Transmission.Text, "traffic alert", "one encounter, one alert")
		// Nor is it called as ordinary traffic a moment after the alert.
		assert.NotContains(t, again.Transmission.Text, "traffic, ", "an alerted aircraft is not called again")
	}
}

// A loss of separation a minute and a half away is prevented with an ordinary
// instruction, and alerted only if that does not work.
func TestALossStillAWayOffIsPreventedRatherThanAlerted(t *testing.T) {
	h := separating(t, newLevelBook(), judgementStub{Intent: "readback", Confidence: 0.95})
	h.World(westbound(35000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three five zero")
	require.NoError(t, err)

	h.World(participant(westbound(35000), "oncoming", 270, 25, 35000, 90, 450))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, traffic, twelve o'clock, two five miles, flight level three five zero, A339, descend and maintain flight level three four zero.",
		result.Transmission.Text)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.Separates, "it goes ahead of routine calls")
	require.Len(t, result.Transmission.Elements, 1)

	// The traffic then descends into the level this aircraft was given.
	h.World(participant(westbound(34000), "oncoming", 270, 10, 34000, 90, 450))
	alert, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	assert.Contains(t, alert.Transmission.Text, "traffic alert, twelve o'clock")
	assert.Equal(t, contract.CategorySafetyAlert, alert.Transmission.Category)
	assert.False(t, alert.Transmission.Separates)
}

// Of two aircraft this position works, only one is moved.
func TestOneOfAPairIsMoved(t *testing.T) {
	for other, moved := range map[string]bool{"flight-0": false, "flight-2": true} {
		book := newLevelBook()
		h := separating(t, book, judgementStub{Intent: "readback", Confidence: 0.95})
		h.World(westbound(35000))
		_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three five zero")
		require.NoError(t, err)
		require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{FlightID: other, AltitudeFt: 35000,
			Role: contract.RoleCenter, Station: "CZUL_CTR", At: scenarioStart(), Until: scenarioStart().Add(time.Hour)}))
		result, err := h.World(participant(westbound(35000), other, 270, 25, 35000, 90, 450)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if moved {
			require.NotNil(t, result.Transmission, other)
			assert.Contains(t, result.Transmission.Text, "descend and maintain")
		} else if result.Transmission != nil {
			assert.NotContains(t, result.Transmission.Text, "maintain", other)
		}
	}
}

// scenarioStart is the clock the scenario harness starts on.
func scenarioStart() time.Time { return time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC) }

// Two aircraft going the same way inside the minimum are in trail and may not
// share a level, even if slightly different headings project them apart.
func TestTwoAircraftInTrailAreNotClearedToOneLevel(t *testing.T) {
	book := newLevelBook()
	require.NoError(t, book.Assign(context.Background(), contract.LevelAssignment{
		FlightID: "ac21", AltitudeFt: 40000, At: scenarioStart(), Until: scenarioStart().Add(time.Hour),
	}))
	h := separating(t, book, requesting("40000"))
	h.World(climbing(participant(westbound(24651), "ac21", 270, 2.8, 27376, 262, 410)))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(), "request flight level four zero zero")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, unable flight level four zero zero due traffic, climb and maintain flight level three eight zero, expect higher.",
		result.Transmission.Text)
}

// alertedHeadOn is an aircraft at flight level 350 alerted to traffic closing
// head-on at its level. It also returns the alert.
func alertedHeadOn(t *testing.T) (*scenario.Harness, atcruntime.Result) {
	t.Helper()
	h := separating(t, newLevelBook())
	h.World(westbound(35000))
	_, err := h.Pilot(context.Background(), "montreal center, delta one fourteen, flight level three five zero")
	require.NoError(t, err)

	h.World(participant(westbound(35000), "oncoming", 270, 12, 35000, 90, 450))
	alert, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, alert.Transmission)
	return h, alert
}

// A safety alert is said once. A reminder repeats only the instruction in it,
// because the traffic has moved by then.
func TestASafetyAlertIsRemindedAsItsInstructionAlone(t *testing.T) {
	h, alert := alertedHeadOn(t)
	require.Contains(t, alert.Transmission.Text, "traffic alert")
	require.Len(t, alert.Timers, 1)
	// The cockpit has played it, so silence from here on is a missing readback.
	_, err := h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: alert.Transmission.ID, Delivered: true})
	require.NoError(t, err)

	reminder, err := h.Fire(context.Background(), alert.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, reminder.Transmission)
	assert.Contains(t, reminder.Transmission.Text, "descend and maintain flight level three four zero")
	assert.NotContains(t, reminder.Transmission.Text, "traffic alert")
}

// Traffic an alert was about is not called as new traffic after the encounter
// ends.
func TestTrafficAnAlertWasAboutIsNotCalledAfterTheEncounterEnds(t *testing.T) {
	h, alert := alertedHeadOn(t)
	require.Contains(t, alert.Transmission.Text, "traffic alert")

	// The aircraft is down at the resolution, with the oncoming traffic still
	// close but separated.
	for range 3 {
		later, err := h.World(participant(westbound(34000), "oncoming", 270, 6, 35000, 90, 450)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if later.Transmission != nil {
			assert.NotContains(t, later.Transmission.Text, "traffic, ", "the alert already called it")
		}
	}
}
