package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Simulated O'Hare (kord/30, 31 December 2026). Each was a mile or so beside its final, flying
// away from the field past the last base, and was given its base. The turn took it 1.1 to 2.2
// miles through the final, and each was within 1.4 miles of another arrival a minute or two later.
func TestABasePastTheLastBaseWaitsForTheRoomToTurn(t *testing.T) {
	for name, at := range map[string]struct {
		runway string
		own    placed
	}{
		"UAL1005": {"28C", placed{41.953458, -87.391126, 5000, 90.1, 226.2}},
		"ENY4088": {"27C", placed{41.966000, -87.361762, 5000, 66.3, 226.2}},
		"GJS4528": {"28C", placed{41.948467, -87.243557, 4000, 98.9, 222.8}},
		"SKW5406": {"28C", placed{41.951224, -87.250127, 4000, 90.7, 222.8}},
	} {
		heading, _, said := recordedAt(t, at.runway, at.own, 3*time.Minute).based(t, at.runway)
		assert.True(t, said, name)
		assert.Equal(t, 115, heading, "%s goes out on its own side first", name)

		room := at.own
		room.latitude -= 4.0 / 60
		heading, _, said = recordedAt(t, at.runway, room, 3*time.Minute).based(t, at.runway)
		assert.True(t, said, name)
		assert.Greater(t, heading, 270, "%s has the room four miles further out", name)

		further := at.own
		further.longitude += 6.0 / 44.6
		heading, _, said = recordedAt(t, at.runway, further, 3*time.Minute).based(t, at.runway)
		assert.True(t, said, name)
		assert.Equal(t, 115, heading, "%s goes out on its own side six miles on too", name)

		far := at.own
		far.longitude += 17.0 / 44.6
		heading, _, said = recordedAt(t, at.runway, far, 3*time.Minute).based(t, at.runway)
		assert.True(t, said, name)
		assert.Greater(t, heading, 270, "%s is not sent out without end", name)
	}
}

// Kden/13. Each was on its base when it was sent back out, for traffic or for its height, and all
// but SWA3259 crossed their final in the turn: the way round leads toward it first.
func TestAnArrivalOnItsBaseIsSentOutOnlyWhereTheTurnStaysBeside(t *testing.T) {
	for name, at := range map[string]struct {
		latitude, longitude, track, knots float64
		stays                             bool
	}{
		"ATN3391": {39.557514, -104.581901, 272.1, 244.4, false},
		"UAL1302": {39.285959, -104.571299, 283.6, 295.5, false},
		"UAL1475": {39.334695, -104.622097, 305.4, 244.4, false},
		"SWA3259": {39.540665, -104.772028, 106.9, 195.8, true},
	} {
		a := denver35R(at.latitude, at.longitude, 10000, at.track, at.knots)
		f := a.finalTo(t, "35R")
		assert.Equal(t, at.stays, f.turnsOutBeside(a.input.World.Ownship), name)

		a.state.Vectoring = &Vectoring{Runway: "35R", Ident: "I35R", AltitudeFt: 9000, Base: true}
		rec := &recorder{}
		_, said, done, err := a.m.outOrRound(t.Context(), rec, a.state, a.input, f, true)
		require.NoError(t, err)
		require.True(t, said && done, name)
		round := false
		for _, happened := range rec.Events {
			if happened.Kind == eventVectorsAmended {
				amended, err := contract.DecodeEvent[vectorsAmended](contract.RoleApproach, happened)
				require.NoError(t, err)
				round = amended.Orbit
			}
		}
		assert.Equal(t, !at.stays, round, "%s goes round instead", name)
	}
}
