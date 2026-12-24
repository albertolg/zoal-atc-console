package tower_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The departure lined up and waiting has the runway next. Into Van Nuys
// KOW513 was told to line up and wait on 16R and waited eleven and a half
// minutes, while Tower cleared two arrivals to land and another departure
// for takeoff: each took the pavement the moment it came free, and the
// aircraft waiting on it only held its spot. An arrival calling with a
// departure lined up is told to continue, and the runway is not its.
func TestAnArrivalIsNotClearedToLandWhileADepartureWaitsOnTheRunway(t *testing.T) {
	h, runways := ottawa(t, judging("inbound_report", 0.95,
		map[string]string{"runway": "25", "position": "final", "request": "full_stop"}))
	runways.givenTo("KOW513", contract.LineUpSpot("25"), "line_up")
	h.World(at("fivemile25", false))

	result, err := h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, runway two five, continue, traffic departing.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the pavement is not the arrival's while a departure waits on it")
	spot, _ := runways.held("CYOW", contract.LineUpSpot("25"))
	assert.Equal(t, "KOW513", spot.FlightID)
}

// An arrival told to continue behind a departure lined up is cleared once the
// departure has rolled, without calling again.
func TestAContinuingArrivalIsClearedOnceTheLinedUpDepartureHasGone(t *testing.T) {
	h, runways := ottawa(t, judging("inbound_report", 0.95,
		map[string]string{"runway": "25", "position": "final", "request": "full_stop"}))
	runways.givenTo("KOW513", contract.LineUpSpot("25"), "line_up")
	h.World(at("fivemile25", false))
	_, err := h.Pilot(context.Background(), "five mile final runway two five")
	require.NoError(t, err)

	waiting, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, waiting.Transmission)
	assert.Equal(t, "tower_continuing_arrival_departure_lined_up", waiting.NoActionReason)

	require.NoError(t, runways.Release(context.Background(), "CYOW", contract.LineUpSpot("25"), "KOW513"))
	cleared, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.Contains(t, cleared.Transmission.Text, "cleared to land")
}

// A departure at a hold line does not go ahead of the one already lined up.
// Into Van Nuys PFT318 was cleared for takeoff from its hold line while
// KOW513 had been waiting on the runway for six minutes.
func TestADepartureAtTheLineDoesNotGoAheadOfTheOneLinedUp(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	runways.givenTo("KOW513", contract.LineUpSpot("25"), "line_up")
	h.World(at("holdshort25", true))

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic departing.", result.Transmission.Text)
	_, held := runways.held("CYOW", "07/25")
	assert.False(t, held, "the runway is not given past the aircraft waiting on it")
}

// An arrival cleared to land holds the spot at its landing end, so nothing is
// lined up in front of it; once it is on the ground the spot goes back and the
// next departure may line up behind it as it rolls out.
func TestAClearedArrivalKeepsTheSpotUntilItIsDown(t *testing.T) {
	h, runways, _ := clearedToLand(t)
	spot, held := runways.held("CYOW", contract.LineUpSpot("25"))
	require.True(t, held, "cleared to land, nothing lines up in front of it")
	assert.Equal(t, purposeArrivalForTest, spot.Purpose)

	_, err := h.World(at("onrunway", true)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	_, held = runways.held("CYOW", contract.LineUpSpot("25"))
	assert.False(t, held, "down and rolling out, it is in front of nobody")
}

// A departure is told to hold short, not to line up, behind traffic it will
// still be waiting behind when an arrival reaches the runway. Into Van Nuys
// EJA984, N269ZR and EJA873 were each sent around from 16R for a departure
// lined up in front of them.
func TestNoLineUpWithAnArrivalInsideSixMiles(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	view := rollingOn(at("holdshort25", true), "JZA123")
	final := alongRunway25(-5 * 1852)
	view.Tracks = append(view.Tracks, contract.Track{
		ID: "FAR1", Callsign: "FAR1", Class: contract.TrackParticipant,
		LatitudeDeg: final[0], LongitudeDeg: final[1], AltitudeFtMSL: 1800,
		GroundTrackDeg: course25, GroundspeedKts: 140, Motion: contract.MotionMoving,
	})
	h.World(view)

	result, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, hold short of runway two five, traffic five mile final.", result.Transmission.Text)
	_, waiting := runways.held("CYOW", contract.LineUpSpot("25"))
	assert.False(t, waiting, "not lined up")
}

// A departure already held short is not told again on every report. Into Van
// Nuys PFT318 and PXT578 were told "hold short of runway one six right,
// traffic departing" every two seconds, 125 times between them. Asked, it is
// still answered.
func TestAHeldDepartureIsNotToldAgainOnEveryReport(t *testing.T) {
	h, runways := ottawa(t, judging("departure_request", 0.95, map[string]string{"runway": "25"}))
	runways.givenTo("KOW513", contract.LineUpSpot("25"), "line_up")
	h.World(rollingOn(at("holdshort25", true), "JZA123"))

	held, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	require.NotNil(t, held.Transmission)
	require.Contains(t, held.Transmission.Text, "hold short of runway two five")

	for range 3 {
		again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		assert.Nil(t, again.Transmission, "already told")
	}

	asked, err := h.Pilot(context.Background(), "test one two three, ready")
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission, "a pilot who asks is answered")
	assert.Contains(t, asked.Transmission.Text, "hold short of runway two five")
}

const purposeArrivalForTest = "arrival"
