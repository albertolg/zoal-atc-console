package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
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

		far := at.own
		far.longitude += 9.0 / 44.6
		heading, _, said = recordedAt(t, at.runway, far, 3*time.Minute).based(t, at.runway)
		assert.True(t, said, name)
		assert.Greater(t, heading, 270, "%s is not sent out without end", name)
	}
}
