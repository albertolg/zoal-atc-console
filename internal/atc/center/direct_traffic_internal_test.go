package center

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Center alerted UAL647 at Denver, 30 December 2026, about FFT2818, eight miles off and
// a little to its left, coming the other way. Four seconds later it cleared it direct
// WITNE, northeast behind it. It turned left across the arrival's nose, and they passed
// at half a mile. A straight track to WITNE was clear of it, so only the open alert says
// that the turn is not.
func TestTheTurnBackWaitsForAnAlertOnThatSide(t *testing.T) {
	const fft2818 = "participant:ai:tt:417376:20261230"
	input := contract.Input{World: contract.WorldView{
		Ownship: contract.AircraftState{LatitudeDeg: 39.69373, LongitudeDeg: -104.678685,
			AltitudeFtMSL: 12000, HeadingDeg: 218.4, GroundspeedKts: 336},
		Tracks: []contract.Track{{ID: fft2818, Class: contract.TrackParticipant,
			LatitudeDeg: 39.558611, LongitudeDeg: -104.724703, AltitudeFtMSL: 12900,
			GroundTrackDeg: 7.4, GroundspeedKts: 286, Motion: contract.MotionMoving}},
	}}
	witne := routePoint{ident: "WITNE", latitude: 39.84, longitude: -104.32}
	climbing := State{Assigned: &Assignment{AltitudeFt: 33000}}
	m := New(Dependencies{})

	_, blocked := m.turnBackBlocked(context.Background(), climbing, input, witne)
	assert.False(t, blocked, "the straight track is clear")

	climbing.AlertedTracks = []string{fft2818}
	found, blocked := m.turnBackBlocked(context.Background(), climbing, input, witne)
	assert.True(t, blocked)
	assert.Equal(t, fft2818, found.Other.Track.ID)

	// By, and behind it to the right: a turn left is away from it.
	input.World.Ownship.HeadingDeg = 190
	input.World.Tracks[0].LatitudeDeg, input.World.Tracks[0].LongitudeDeg = 39.80, -104.80
	_, blocked = m.turnBackBlocked(context.Background(), climbing, input, witne)
	assert.False(t, blocked)
}
