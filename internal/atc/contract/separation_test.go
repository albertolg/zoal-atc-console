package contract_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

var overhead = geo.At(38.85, -77.03)

// placed is an aircraft some miles from a common point, flying straight.
func placed(bearing, nm, trackDeg, kts, fromFt, targetFt float64) contract.Projected {
	at := overhead.Ahead(bearing, nm, time.Hour)
	return contract.Projected{FromFt: fromFt, TargetFt: targetFt,
		Path: func(elapsed time.Duration) geo.Point { return at.Ahead(trackDeg, kts, elapsed) }}
}

// A safety alert is for unsafe proximity (FAA JO 7110.65 2-1-6), not for every
// three miles that may be lost.
func TestUnsafeProximity(t *testing.T) {
	for name, pair := range map[string]struct {
		own, other contract.Projected
		unsafe     bool
	}{
		"head on, three miles, one level": {placed(180, 1.5, 0, 220, 4000, 4000), placed(0, 1.5, 180, 220, 4000, 4000), true},
		// 2.5 miles abeam each other: separation lost, and nobody in danger.
		"passing two and a half miles abeam": {placed(180, 4, 0, 220, 4000, 4000), placed(32, 4.72, 180, 220, 4000, 4000), false},
		"head on, a thousand feet apart":     {placed(180, 1.5, 0, 220, 4000, 4000), placed(0, 1.5, 180, 220, 5000, 5000), false},
		"head on, ten miles away":            {placed(180, 5, 0, 220, 4000, 4000), placed(0, 5, 180, 220, 4000, 4000), false},
		// Toronto's 33s and the like: side by side all the way down.
		"parallel finals a mile apart":           {placed(270, 0.5, 0, 150, 3000, 1000), placed(90, 0.5, 0, 150, 3000, 1000), false},
		"one final, 0.4 miles and 700 feet":      {placed(180, 0.2, 0, 170, 3000, 3000), placed(0, 0.2, 0, 170, 3700, 3700), true},
		"crossed already and opening fast":       {placed(0, 0.2, 0, 220, 4000, 4000), placed(180, 0.2, 180, 220, 4000, 4000), false},
		"one descending through the other level": {placed(180, 1.5, 0, 220, 4400, 3000), placed(0, 1.5, 180, 220, 4000, 4000), true},
	} {
		t.Run(name, func(t *testing.T) {
			_, unsafe := contract.TerminalProximity.Unsafe(pair.own, pair.other)
			assert.Equal(t, pair.unsafe, unsafe)
		})
	}
}

// Two on opposite bases are pointed at each other, and neither flies through
// the final: along the way they are going to fly they keep their distance.
func TestALossIsPredictedAlongTheWayAnAircraftWillFly(t *testing.T) {
	minimum := contract.Separation{LateralNM: 3}
	other := placed(90, 8, 270, 180, 3000, 3000)
	straight := placed(270, 8, 90, 180, 3000, 3000)
	loss, lost := minimum.LossBetween(straight, other, 4*time.Minute)
	require.True(t, lost)
	assert.Greater(t, loss.After, time.Minute)

	turnsIn := straight
	turnsIn.Path = func(elapsed time.Duration) geo.Point {
		if elapsed <= time.Minute {
			return straight.Path(elapsed)
		}
		straightPath := straight.Path(time.Minute)
		return straightPath.Ahead(180, 180, elapsed-time.Minute)
	}
	_, lost = minimum.LossBetween(turnsIn, other, 2*time.Minute)
	assert.False(t, lost)
}

// Both askings of one pair agree on which aircraft is moved, and of two going
// the same way it is the one behind.
func TestOneOfAPairIsWorked(t *testing.T) {
	at := func(id string, bearing, nm, track float64) (contract.AircraftState, contract.Track) {
		p := overhead.Ahead(bearing, nm, time.Hour)
		return contract.AircraftState{LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, HeadingDeg: track},
			contract.Track{FlightID: id, LatitudeDeg: p.LatitudeDeg, LongitudeDeg: p.LongitudeDeg, GroundTrackDeg: track}
	}
	behind, behindTrack := at("a", 180, 4, 0)
	front, frontTrack := at("b", 0, 0, 5)
	assert.False(t, contract.WorkedThroughOther("a", behind, frontTrack))
	assert.True(t, contract.WorkedThroughOther("b", front, behindTrack))

	crossing, crossingTrack := at("c", 90, 4, 270)
	assert.NotEqual(t, contract.WorkedThroughOther("a", behind, crossingTrack), contract.WorkedThroughOther("c", crossing, behindTrack))
}

// En route two close twice as fast, and an alert comes further ahead.
func TestAnEnRouteAlertIsFurtherAhead(t *testing.T) {
	own, other := placed(180, 8, 0, 450, 35000, 35000), placed(0, 8, 180, 450, 35000, 35000)
	_, enRoute := contract.EnRouteProximity.Unsafe(own, other)
	_, terminal := contract.TerminalProximity.Unsafe(own, other)
	assert.True(t, enRoute)
	assert.False(t, terminal)
}
