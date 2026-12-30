package tower_test

import (
	"bytes"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

const proceedPast28R = "TEST123, proceed past the runway two eight right hold line."

// passing28R is GJS4587 at the first line for 28R on Papa, with Ground saying that it
// only goes past the two of them, and Tower having sent it on.
func passing28R(t *testing.T) (*scenario.Harness, *authority, *contract.Transmission) {
	t.Helper()
	h, runways := onPapa(t)
	lent := lentToCross("28R", "SC15")
	payload, err := json.Marshal(map[string]any{
		"runway": "28R", "callsign": "TEST123", "purpose": "crossing", "destination": "SC15",
		"passing": map[string]float64{"latitudeDeg": 41.967417, "longitudeDeg": -87.887789},
	})
	require.NoError(t, err)
	lent.Payload = payload
	_, err = h.Coordination(t.Context(), lent)
	require.NoError(t, err)
	said := checksIn(t, h.World(contract.WorldView{Ownship: gjs4587AtPapa}))
	require.NotNil(t, said.Transmission)
	return h, runways, said.Transmission
}

// It was told to "cross runway two eight right", and never did.
func TestAnAircraftPassingAHoldLineIsNotToldToCross(t *testing.T) {
	h, runways, said := passing28R(t)
	assert.Equal(t, proceedPast28R, said.Text)
	require.Len(t, said.Elements, 1)
	assert.Equal(t, contract.ElementCrossRunway, said.Elements[0].Kind, "what a simulated pilot goes on for")
	assert.True(t, holds28R(runways), "nobody lands over it meanwhile")

	along := facingAt(41.967417, -87.887789, 89.9)
	along.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: along})
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission)
	assert.True(t, holds28R(runways), "at the last line, and not past it")

	past := facingAt(41.96742, -87.88700, 89.9)
	past.GroundspeedKts = 15
	h.World(contract.WorldView{Ownship: past})
	sent := reportAfter(t, h, 5*time.Second)
	assert.False(t, holds28R(runways))
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Ground")
	assert.Equal(t, contract.RoleGround, coordinated(t, sent.Coordination, "tower.handoff").To)
}

func TestAnAircraftThatDoesNotGoPastTheLineIsStopped(t *testing.T) {
	h, runways, said := passing28R(t)
	delivered(t, h, said.ID, true)
	require.Nil(t, reportAfter(t, h, 80*time.Second).Transmission)
	stopped := reportAfter(t, h, 80*time.Second)
	require.NotNil(t, stopped.Transmission)
	assert.Equal(t, "TEST123, hold position, hold short of runway two eight right.", stopped.Transmission.Text)
	delivered(t, h, stopped.Transmission.ID, true)
	reportAfter(t, h, 5*time.Second)
	assert.False(t, holds28R(runways))
}

// The recorded places at O'Hare of GJS4613, going to 22L by November and Victor six past the
// end of 28R, and of UAL723 at the line on Victor six for 28R, facing it.
var (
	gjs4613 = facingAt(41.970340, -87.883400, 79.5)
	ual723  = facingAt(41.970920, -87.882750, 203.7)
)

// passingTheEnd is GJS4613 calling at the line on November, with these others about it.
func passingTheEnd(t *testing.T, others ...contract.AircraftState) (*scenario.Harness, *authority, string) {
	t.Helper()
	h, runways := towerAt28R(t, endOf28R(), "crossing_request")
	lent := lentToCross("28R", "22L")
	payload, err := json.Marshal(map[string]any{
		"runway": "28R", "callsign": "TEST123", "purpose": "crossing", "destination": "22L",
		"passing": map[string]float64{"latitudeDeg": 41.970884, "longitudeDeg": -87.882803},
	})
	require.NoError(t, err)
	lent.Payload = payload
	_, err = h.Coordination(t.Context(), lent)
	require.NoError(t, err)
	said := checksIn(t, h.World(seenFrom(gjs4613, others...)))
	require.NotNil(t, said.Transmission)
	return h, runways, said.Transmission.Text
}

// GJS4613 was sent past the end of 28R and stopped for UAL723, which stood in its way. 28R
// was held for it for the last 138 minutes of the flight, and nobody left.
func TestNobodyIsSentPastTheLineTowardAnAircraftInItsWay(t *testing.T) {
	const held = "TEST123, hold short of runway two eight right."
	coming := seenFrom(gjs4613, facingAt(41.971400, -87.882802, 180))
	coming.Tracks[0].Motion, coming.Tracks[0].GroundspeedKts, coming.Tracks[0].GroundTrackDeg = contract.MotionMoving, 12, 180

	h, runways, said := passingTheEnd(t, ual723)
	assert.Equal(t, held, said)
	assert.False(t, holds28R(runways), "28R is free for whoever waits on Yankee")

	h.World(coming)
	assert.Nil(t, reportAfter(t, h, 30*time.Second).Transmission, "another comes down Victor six toward it")

	h.World(seenFrom(gjs4613))
	sent := reportAfter(t, h, 30*time.Second)
	require.NotNil(t, sent.Transmission, "it need not call again")
	assert.Equal(t, proceedPast28R, sent.Transmission.Text)
	assert.True(t, holds28R(runways))
}

func TestWhoIsNotInTheWayPastTheLineDoesNotHoldIt(t *testing.T) {
	for name, other := range map[string]contract.AircraftState{
		"ENY4212 at the line on Yankee":    facingAt(41.970010, -87.884440, 180),
		"ENY4131 behind it on November":    facingAt(41.970300, -87.883760, 82),
		"one farther on than it has to go": facingAt(41.972200, -87.882802, 0),
		"one on November past Victor six":  facingAt(41.970446, -87.881900, 90),
	} {
		t.Run(name, func(t *testing.T) {
			_, _, said := passingTheEnd(t, other)
			assert.Equal(t, proceedPast28R, said)
		})
	}
	t.Run("one ahead of it going the same way", func(t *testing.T) {
		h, _, _ := passingTheEnd(t, ual723)
		view := seenFrom(gjs4613, facingAt(41.971000, -87.882802, 0))
		view.Tracks[0].Motion, view.Tracks[0].GroundspeedKts, view.Tracks[0].GroundTrackDeg = contract.MotionMoving, 12, 0
		h.World(view)
		sent := reportAfter(t, h, 30*time.Second)
		require.NotNil(t, sent.Transmission)
		assert.Equal(t, proceedPast28R, sent.Transmission.Text)
	})
}

// GJS4613 stood past the line for 138 minutes and nothing said so. It keeps the runway, and
// the log says that once each time it stops.
func TestAnAircraftStoppedPastTheLineKeepsTheRunwayAndIsLoggedOnce(t *testing.T) {
	var log bytes.Buffer
	before := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&log, nil)))
	t.Cleanup(func() { slog.SetDefault(before) })
	logged := func() int { return strings.Count(log.String(), "has stopped, and keeps the runway") }

	h, runways, said := passingTheEnd(t)
	require.Equal(t, proceedPast28R, said)
	silentFor(t, h, 30*time.Second)
	stopped := facingAt(41.970410, -87.882990, 76.7)
	h.World(seenFrom(moving(stopped, 8), ual723))
	silentFor(t, h, 30*time.Second)
	h.World(seenFrom(stopped, ual723))
	silentFor(t, h, 2*time.Minute)
	assert.Zero(t, logged())
	silentFor(t, h, 10*time.Minute)
	assert.Equal(t, 1, logged())
	assert.Contains(t, log.String(), "nearest=OTHER")
	assert.True(t, holds28R(runways))

	h.World(seenFrom(moving(stopped, 8), ual723))
	silentFor(t, h, 30*time.Second)
	h.World(seenFrom(stopped, ual723))
	silentFor(t, h, 5*time.Minute)
	assert.Equal(t, 2, logged(), "stopped again")
}
