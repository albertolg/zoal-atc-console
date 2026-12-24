package surveillance_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// A pilot whose link drops and who comes back somewhere else — a flight
// reloaded at another field, or a reconnect after the aircraft has flown on —
// is one aircraft, where they are now. The areas they left are rebuilt only
// when somebody reports into them, so each keeps a copy of the pilot frozen
// at the last rebuild, still marked connected, until its picture expires.
// The dashboard took whichever picture sorted first and drew that copy: the
// pilot where they had been, or not where they were.
func TestAReconnectedPilotIsWhereTheyAreNowAndOnlyThere(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})

	// Los Angeles' areas sort before San Francisco's, so taking the first
	// picture is taking the frozen copy.
	f.report("pilot", at(33.9416, -118.4085, 120)) // Los Angeles
	f.tick(20 * time.Second)
	f.report("pilot", at(37.6213, -122.3790, 100)) // and back, at San Francisco

	pictures, err := f.pictures.Pictures(context.Background())
	require.NoError(t, err)
	frozen, ok := trackFor(f.picture(surveillance.Cell(33.9416, -118.4085)), "pilot")
	require.True(t, ok, "the area left behind still holds its copy")
	assert.True(t, frozen.Connected, "and nothing has rebuilt it to say otherwise")

	tracks := surveillance.Latest(pictures, f.now,
		surveillance.DefaultParticipantFreshness, surveillance.DefaultCoast)
	require.Len(t, tracks, 1, "one aircraft")
	assert.InDelta(t, 37.6213, tracks[0].LatitudeDeg, 1e-6, "where it reported last")
	assert.True(t, tracks[0].Connected)
	assert.Equal(t, contract.TrackParticipant, tracks[0].Class)
}

// A pilot whose link dropped and who was alone in their area leaves a picture
// nobody rebuilds. Judged against the clock rather than the picture, they go
// stale and then leave, as they would on a picture somebody else kept fresh.
func TestADroppedPilotAloneInTheirAreaGoesStaleThenLeaves(t *testing.T) {
	t.Parallel()
	f := newFacility(t, surveillance.WorkerConfig{})
	f.report("pilot", at(37.6213, -122.3790, 100))

	f.tick(surveillance.DefaultParticipantFreshness + time.Second)
	pictures, err := f.pictures.Pictures(context.Background())
	require.NoError(t, err)
	tracks := surveillance.Latest(pictures, f.now,
		surveillance.DefaultParticipantFreshness, surveillance.DefaultCoast)
	require.Len(t, tracks, 1)
	assert.False(t, tracks[0].Connected, "silent is not connected")
	assert.Equal(t, contract.TrackStaleParticipant, tracks[0].Class)

	f.tick(surveillance.DefaultCoast)
	tracks = surveillance.Latest(pictures, f.now,
		surveillance.DefaultParticipantFreshness, surveillance.DefaultCoast)
	assert.Empty(t, tracks, "and after the coast, gone")
}
