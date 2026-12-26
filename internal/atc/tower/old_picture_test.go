package tower_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// noon is the harness clock before anything advances it.
var noon = time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)

// seenAgo is a picture whose every track was seen this long before a moment.
func seenAgo(view contract.WorldView, now time.Time, age time.Duration) contract.WorldView {
	tracks := append([]contract.Track(nil), view.Tracks...)
	for i := range tracks {
		tracks[i].ObservedAt = now.Add(-age)
	}
	// The picture's own time is the newest thing in it, this aircraft's report.
	view.Tracks, view.ObservedAt = tracks, now
	return view
}

// recorded is an arrival to 27R at O'Hare where its own report put it.
func recorded(id string, latitude, longitude, altitudeFt, kts float64) contract.Track {
	return contract.Track{
		ID: "track-" + id, FlightID: id, Callsign: id, Class: contract.TrackParticipant, AircraftType: "E75L",
		LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt, VerticalSpeedFpm: -701,
		GroundTrackDeg: 270.1, GroundspeedKts: kts, Motion: contract.MotionMoving,
	}
}

// ual1928 is that aircraft at minute 173.5 of the flight, 3.4 miles out.
func ual1928() contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 42.002829, LongitudeDeg: -87.822456, AltitudeFtMSL: 1805,
		GroundTrackDeg: 270.1, GroundTrackKnown: true, HeadingDeg: 270.1, GroundspeedKts: 150,
	}}
}

// SKW5977 was 1.1 miles ahead of UAL1928 and is behind it in a picture 48 seconds
// old. UAL1928 was cleared to land.
func TestAnArrivalAheadInFactAndBehindInAnOldPictureIsStillAhead(t *testing.T) {
	ual := &arrival{id: "UAL1928", runway: "27R"}
	view := ual1928()
	view.Tracks = []contract.Track{recorded("SKW5977", 42.002815, -87.807852, 2013, 138.5)}

	t.Run("on the call", func(t *testing.T) {
		runways := newAuthority()
		h := chicago(t, runways, ual)
		assert.Equal(t, "UAL1928, runway two seven right, continue, traffic two mile final.",
			says(t, h, seenAgo(view, noon, 48*time.Second), true))
		_, held := runways.held("KORD", "09L/27R")
		assert.False(t, held)
	})
	t.Run("on the next report", func(t *testing.T) {
		h := chicago(t, newAuthority(), ual)
		ahead := ual1928()
		ahead.Tracks = []contract.Track{recorded("SKW5783", 42.002869, -87.885202, 914, 132)}
		require.Contains(t, says(t, h, seenAgo(ahead, noon, 2*time.Second), true), "continue")
		assert.Empty(t, says(t, h, seenAgo(view, noon, 48*time.Second), false))
	})
	t.Run("seen two seconds ago it is behind", func(t *testing.T) {
		assert.Contains(t, says(t, chicago(t, newAuthority(), ual), seenAgo(view, noon, 2*time.Second), true), "cleared to land")
	})
}

// The wait ends with the picture that shows the runway free, without another call,
// and however late that picture still is.
func TestTheWaitForAnAircraftNotSeenLatelyEnds(t *testing.T) {
	ual := &arrival{id: "UAL1928", runway: "27R"}
	continuing := func(t *testing.T) *scenario.Harness {
		h := chicago(t, newAuthority(), ual)
		view := ual1928()
		view.Tracks = []contract.Track{recorded("SKW5977", 42.002815, -87.807852, 2013, 138.5)}
		require.Contains(t, says(t, h, seenAgo(view, noon, 48*time.Second), true), "continue")
		h.Advance(30 * time.Second)
		return h
	}
	later := noon.Add(30 * time.Second)
	t.Run("it has landed and left the runway", func(t *testing.T) {
		view := ual1928()
		vacated := recorded("SKW5977", 42.0052, -87.9150, 668, 12)
		vacated.OnGround, vacated.GroundTrackDeg = true, 10
		view.Tracks = []contract.Track{vacated}
		assert.Contains(t, says(t, continuing(t), seenAgo(view, later, 48*time.Second), false), "cleared to land")
	})
	t.Run("it went around", func(t *testing.T) {
		view := ual1928()
		climbing := recorded("SKW5977", 42.0200, -87.9270, 2300, 220)
		climbing.VerticalSpeedFpm, climbing.GroundTrackDeg = 2200, 350
		view.Tracks = []contract.Track{climbing}
		assert.Contains(t, says(t, continuing(t), seenAgo(view, later, 48*time.Second), false), "cleared to land")
	})
	t.Run("it went quiet and was dropped", func(t *testing.T) {
		assert.Contains(t, says(t, continuing(t), ual1928(), false), "cleared to land")
	})
}

// An aircraft on the base leg may be on the final by now. One landing on another
// runway will not be, nor one that has not had the time to turn.
func TestAnAircraftThatMayHaveTurnedOnToTheFinal(t *testing.T) {
	ual := &arrival{id: "UAL1928", runway: "27R"}
	base := recorded("SKW5977", 42.0200, -87.8650, 2100, 170)
	base.GroundTrackDeg = 180
	downwind := base
	downwind.GroundTrackDeg, downwind.LatitudeDeg = 90, 42.0530
	parallelFinal := recorded("SKW5977", 41.9882, -87.8300, 1900, 140)
	for name, ahead := range map[string]struct {
		track contract.Track
		age   time.Duration
		says  string
	}{
		"on the base leg most of a minute ago": {base, 48 * time.Second, "continue."},
		"on the base leg two seconds ago":      {base, 2 * time.Second, "cleared to land"},
		"downwind":                             {downwind, 48 * time.Second, "cleared to land"},
		"on the final to the parallel":         {parallelFinal, 48 * time.Second, "cleared to land"},
	} {
		t.Run(name, func(t *testing.T) {
			view := ual1928()
			view.Tracks = []contract.Track{ahead.track}
			assert.Contains(t, says(t, chicago(t, newAuthority(), ual), seenAgo(view, noon, ahead.age), true), ahead.says)
		})
	}
}

// Sending an arrival around does not wait for a better picture.
func TestAGoAroundDoesNotWaitForAnOldPicture(t *testing.T) {
	ual := &arrival{id: "UAL1928", runway: "27R", out: 0.8, altitudeFt: 930, kts: 140}
	h := chicago(t, newAuthority(), ual)
	view := ual.seeing()
	view.Tracks = []contract.Track{{
		ID: "track-AAL1", FlightID: "AAL1", Callsign: "AAL1", Class: contract.TrackParticipant,
		LatitudeDeg: 42.0028, LongitudeDeg: -87.9100, OnGround: true, Motion: contract.MotionStopped,
	}}
	require.Contains(t, says(t, h, seenAgo(view, noon, 48*time.Second), true), "continue, traffic on the runway")
	assert.Contains(t, says(t, h, seenAgo(view, noon, 48*time.Second), false), "go around")
}

// onFinal25 is an arrival this far out on the final to 25 at Ottawa.
func onFinal25(view contract.WorldView, miles, kts float64) contract.WorldView {
	threshold := geo.At(places["threshold25"][0], places["threshold25"][1])
	inbound := bearing("threshold25", "threshold07")
	from := threshold.Destination(inbound+180, miles)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-PD2238", FlightID: "PD2238", Callsign: "PD2238", Class: contract.TrackParticipant,
		LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg,
		GroundTrackDeg: inbound, GroundspeedKts: kts, Motion: contract.MotionMoving,
	})
	return view
}

// taxiingAcross25 is an aircraft that was taxiing at the middle of 07/25, 150
// metres short of it.
func taxiingAcross25(view contract.WorldView) contract.WorldView {
	middle := geo.At(places["onrunway"][0], places["onrunway"][1])
	toward := bearing("threshold25", "threshold07") + 90
	from := middle.Destination(toward+180, 150/1852.0)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "track-VEH1", FlightID: "VEH1", Callsign: "VEH1", Class: contract.TrackParticipant, OnGround: true,
		LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg,
		GroundTrackDeg: toward, GroundspeedKts: 12, Motion: contract.MotionMoving,
	})
	return view
}

// A takeoff waits for an aircraft that an old picture does not show on the runway,
// or on the final close to it. Seen as lately as aircraft are, the same picture
// clears it.
func TestATakeoffWaitsForAnAircraftNotSeenLately(t *testing.T) {
	for name, hidden := range map[string]struct {
		view contract.WorldView
		age  time.Duration
		says string
	}{
		"landed since":              {onFinal25(at("holdshort25", true), 3.2, 140), 100 * time.Second, "traffic one mile final"},
		"near the threshold by now": {onFinal25(at("holdshort25", true), 4, 140), 48 * time.Second, "traffic two mile final"},
		"taxiing at the runway":     {taxiingAcross25(at("holdshort25", true)), 48 * time.Second, "hold short of runway two five."},
	} {
		t.Run(name, func(t *testing.T) {
			h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
			held, err := h.World(seenAgo(hidden.view, noon, hidden.age)).Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, held.Transmission)
			assert.Contains(t, held.Transmission.Text, "hold short")
			assert.Contains(t, held.Transmission.Text, hidden.says)
			_, taken := runways.held("CYOW", "07/25")
			assert.False(t, taken)

			waiting, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Nil(t, waiting.Transmission, "and is not cleared on the next report of the same picture")

			// Seen again, where nothing is in the way.
			cleared, err := h.World(seenAgo(onFinal25(at("holdshort25", true), 6, 140), noon, 3*time.Second)).
				WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, cleared.Transmission)
			assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
		})
		t.Run(name+", seen nine seconds ago", func(t *testing.T) {
			h, _ := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
			cleared, err := h.World(seenAgo(hidden.view, noon, 9*time.Second)).Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.NotNil(t, cleared.Transmission)
			assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
		})
	}
}

// Lined up and waiting, a departure is not cleared through one either.
func TestADepartureLinedUpWaitsForAnAircraftNotSeenLately(t *testing.T) {
	for name, hidden := range map[string]contract.WorldView{
		"on the final":          onFinal25(at("threshold25", true), 4, 140),
		"taxiing at the runway": taxiingAcross25(at("threshold25", true)),
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := ottawa(t, readyThenReadsBack("25"))
			lined, err := h.World(seenAgo(rollingOn(at("holdshort25", true), "PD1"), noon, 2*time.Second)).
				Pilot(context.Background(), "holding short two five, ready")
			require.NoError(t, err)
			require.Contains(t, lined.Transmission.Text, "line up and wait")
			readsBackLineUp(t, h)

			waiting, err := h.World(seenAgo(hidden, noon, 48*time.Second)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Nil(t, waiting.Transmission)
			cleared, err := h.World(seenAgo(hidden, noon, 4*time.Second)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			require.NotNil(t, cleared.Transmission)
			assert.Contains(t, cleared.Transmission.Text, "cleared for takeoff")
		})
	}
}

// UAL2414 was cleared across 27C with SKW6300 1.3 miles out, five and a half miles
// out in the picture.
func TestACrossingWaitsForAnArrivalNotSeenLately(t *testing.T) {
	h, _ := ottawa(t, judging("contact", 0.95, nil))
	_, err := h.Coordination(context.Background(), lentToCross("25", "14"))
	require.NoError(t, err)
	h.World(seenAgo(onFinal25(at("holdshort07", true), 5.5, 170), noon, 108*time.Second))
	held := checksIn(t, h)
	require.NotNil(t, held.Transmission)
	assert.Contains(t, held.Transmission.Text, "hold short of runway two five, traffic")

	crossed, err := h.World(seenAgo(onFinal25(at("holdshort07", true), 5.5, 170), noon, 4*time.Second)).
		WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, crossed.Transmission)
	assert.Contains(t, crossed.Transmission.Text, "cross runway two five")
}

// The next in the line, taxiing up to it, is behind the aircraft that is waiting,
// and not on the runway in front of it. One as near but farther along may be.
func TestTheNextInTheLineIsNotOnTheRunwayByNow(t *testing.T) {
	line := geo.At(places["holdshort07"][0], places["holdshort07"][1])
	middle := geo.At(places["onrunway"][0], places["onrunway"][1])
	toward := line.BearingTo(middle)
	crossing := func(t *testing.T, from geo.Point) string {
		h, _ := ottawa(t, judging("contact", 0.95, nil))
		_, err := h.Coordination(context.Background(), lentToCross("25", "14"))
		require.NoError(t, err)
		view := at("holdshort07", true)
		view.Tracks = []contract.Track{{
			ID: "track-NEXT", FlightID: "NEXT", Callsign: "NEXT", Class: contract.TrackParticipant, OnGround: true,
			LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg,
			GroundTrackDeg: toward, GroundspeedKts: 10, Motion: contract.MotionMoving,
		}}
		h.World(seenAgo(view, noon, 48*time.Second))
		return checksIn(t, h).Transmission.Text
	}
	assert.Contains(t, crossing(t, line.Destination(toward+180, 80/1852.0)), "cross runway two five")
	assert.Contains(t, crossing(t, line.Destination(bearing("threshold25", "threshold07"), 400/1852.0)), "hold short of runway two five.")
}
