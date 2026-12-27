package tower_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// waitingFor25 is an arrival miles out on the 25 final, told to continue, with the
// runway or the place at its end held by JZA123 for purpose.
func waitingFor25(t *testing.T, runway, purpose string) (*scenario.Harness, *authority) {
	t.Helper()
	h, runways := ottawa(t, judging("inbound_report", 0.95,
		map[string]string{"runway": "25", "position": "final", "request": "full_stop"}))
	runways.givenTo("JZA123", runway, purpose)
	said, err := h.World(aloneOn25(5)).Pilot(t.Context(), "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, said.Transmission)
	require.Contains(t, said.Transmission.Text, "continue")
	return h, runways
}

func aloneOn25(miles float64) contract.WorldView {
	view := finalTo25(miles, 0)
	view.Tracks = nil
	return view
}

// with adds JZA123 on the ground this far from the runway, moving on a true track.
func with(view contract.WorldView, side, kts, track float64) contract.WorldView {
	at := besideRunway25(500, side)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "JZA123", FlightID: "JZA123", Callsign: "JZA123", Class: contract.TrackParticipant, OnGround: true,
		LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg, GroundTrackDeg: track, GroundspeedKts: kts,
		Motion: contract.MotionOf(kts),
	})
	return view
}

func awayFrom25() float64 {
	from, to := besideRunway25(500, 100), besideRunway25(500, 200)
	start := from.Position()
	return start.BearingTo(to.Position())
}

// At O'Hare GJS4554, SKW5402 and SKW6017 flew to the threshold of 27C, held for a crossing
// that had not started, and nothing was said to them. Two more met a departure told to
// line up.
func TestAnArrivalWithoutAClearanceIsSentAroundAtAMile(t *testing.T) {
	for name, c := range map[string]struct{ runway, purpose, said string }{
		"held for a crossing":     {"07/25", "crossing", "TEST123, go around, traffic crossing. Go around."},
		"held for a departure":    {"07/25", "departure", "TEST123, go around, traffic departing. Go around."},
		"a departure to line up":  {contract.LineUpSpot("25"), "line_up", "TEST123, go around, traffic departing. Go around."},
		"held for one that lands": {"07/25", "arrival", "TEST123, go around, landing traffic. Go around."},
	} {
		t.Run(name, func(t *testing.T) {
			h, _ := waitingFor25(t, c.runway, c.purpose)
			h.World(with(aloneOn25(1.1), 100, 0, 0))
			assert.Nil(t, reportAfter(t, h, time.Second).Transmission, "it can still be cleared")

			h.World(with(aloneOn25(0.95), 100, 0, 0))
			sent := reportAfter(t, h, time.Second)
			require.NotNil(t, sent.Transmission)
			assert.Equal(t, c.said, sent.Transmission.Text)
			assert.Equal(t, contract.CategorySafetyAlert, sent.Transmission.Category)
			assert.True(t, towerState(t, h).GoAroundIssued)
		})
	}
}

// At O'Hare SKW6198 was cleared to land 0.77 miles out, when RPA3690 had taxied clear.
func TestAnArrivalIsClearedLateWhenTheRunwayComesFree(t *testing.T) {
	h, runways := waitingFor25(t, "07/25", "crossing")
	h.World(with(aloneOn25(0.95), 100, 15, awayFrom25()))
	assert.Nil(t, reportAfter(t, h, time.Second).Transmission, "it is on its way off")

	require.NoError(t, runways.Release(t.Context(), "CYOW", "07/25", "JZA123"))
	h.World(with(aloneOn25(0.8), 150, 15, awayFrom25()))
	cleared := reportAfter(t, h, time.Second)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}

// Cleared nearer than that, four went around before they had heard it.
func TestAnArrivalStillWithoutAClearanceAtThreeQuartersOfAMileIsSentAround(t *testing.T) {
	h, _ := waitingFor25(t, "07/25", "crossing")
	h.World(with(aloneOn25(0.7), 140, 15, awayFrom25()))
	sent := reportAfter(t, h, time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, "TEST123, go around, traffic crossing. Go around.", sent.Transmission.Text)
}

// Near the runway is not short final: a circuit's downwind is half a mile from it.
func TestAnArrivalOnTheDownwindIsNotSentAround(t *testing.T) {
	h, _ := waitingFor25(t, "07/25", "crossing")
	downwind := aloneOn25(0.5)
	downwind.Ownship.HeadingDeg = course25 - 180
	assert.Nil(t, reportAfter(t, h.World(downwind), time.Second).Transmission)
}

func TestAnEmergencyIsNotSentAroundForAHeldRunway(t *testing.T) {
	h, runways := ottawa(t, judging("distress", 0.97, map[string]string{"runway": "25", "problem": "engine fire"}))
	runways.givenTo("JZA123", "07/25", "crossing")
	_, err := h.World(aloneOn25(5)).Pilot(t.Context(), "mayday mayday mayday, engine fire, runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Continuing)
	assert.Nil(t, reportAfter(t, h.World(aloneOn25(0.6)), time.Second).Transmission)
}

// Traffic not seen lately may be seen again, so it is waited for, and is not told of as
// traffic that is there.
func TestAnArrivalBehindTrafficNotSeenLatelyIsSentAroundWithoutAReason(t *testing.T) {
	h, _ := waitingFor25(t, "07/25", "crossing")
	unseen := func(miles float64) contract.WorldView {
		view := with(aloneOn25(miles), 100, 15, awayFrom25()+180)
		view.Tracks[0].FlightID, view.Tracks[0].ObservedAt = "OTHER", noon.Add(-40*time.Second)
		return view
	}
	h.World(unseen(0.95))
	assert.Equal(t, "tower_continuing_arrival_traffic_not_seen_lately", reportAfter(t, h, time.Second).NoActionReason)
	h.World(unseen(0.7))
	sent := reportAfter(t, h, time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, "TEST123, go around. Go around.", sent.Transmission.Text)
}

// At a field with no Approach nobody hands it back, and the go-around of the last circuit
// says nothing about this one.
func TestAnArrivalCanBeSentAroundOnItsNextApproachToo(t *testing.T) {
	h, _ := waitingFor25(t, "07/25", "crossing")
	require.NotNil(t, reportAfter(t, h.World(aloneOn25(0.7)), time.Second).Transmission)

	again, err := h.World(aloneOn25(5)).Pilot(t.Context(), "five mile final runway two five")
	require.NoError(t, err)
	require.Contains(t, again.Transmission.Text, "continue")
	sent := reportAfter(t, h.World(aloneOn25(0.7)), time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "go around")
}

// Of two level on one final the other has been sent around. This one is not sent around
// with it at a mile, but does not go on to the threshold without a clearance either.
func TestTheSecondOfTwoIsGivenTimeForTheFirstToGoAround(t *testing.T) {
	h, runways := waitingFor25(t, "07/25", "crossing")
	_, taken, err := runways.Hold(t.Context(), contract.RunwayHold{Facility: "CYOW go_around", Runway: "25",
		FlightID: "SKW5390", Purpose: "go_around", Until: noon.Add(time.Hour)})
	require.NoError(t, err)
	require.True(t, taken)
	level := func(miles float64) contract.WorldView {
		view := finalTo25(miles, 0.1)
		view.Tracks[0].FlightID = "SKW5390"
		return view
	}
	assert.Equal(t, "tower_continuing_arrival_traffic_ahead", reportAfter(t, h.World(level(0.95)), time.Second).NoActionReason)
	sent := reportAfter(t, h.World(level(0.7)), time.Second)
	require.NotNil(t, sent.Transmission)
	assert.Equal(t, "TEST123, go around, landing traffic. Go around.", sent.Transmission.Text)
}
