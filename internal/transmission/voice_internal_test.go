package transmission

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// A cockpit that predates the catalogue is never sent a voice past its last:
// it would read 56 as some other voice. It hears its own default instead, and
// the English voices it has are sent as they are.
func TestACatalogueVoiceReachesOnlyACockpitThatHasIt(t *testing.T) {
	old := flight.Record{}
	current := flight.Record{Capabilities: []string{wire.CapabilityVoiceCatalogue}}
	assert.Equal(t, 0, playable(56, old))
	assert.Equal(t, 17, playable(17, old))
	assert.Equal(t, 56, playable(56, current))
}

// The Italian blends added after the first catalogue go only to a cockpit that
// has them. One that does not still hears an Italian voice, for every one.
func TestALaterVoiceIsAnEarlierOneToACockpitWithoutIt(t *testing.T) {
	first := flight.Record{Capabilities: []string{wire.CapabilityVoiceCatalogue}}
	both := flight.Record{Capabilities: []string{wire.CapabilityVoiceCatalogue, wire.CapabilityVoiceCatalogue3}}
	for _, voice := range VoicesFor(AccentItalian) {
		assert.Equal(t, voice, playable(voice, both))
		heard := playable(voice, first)
		assert.Contains(t, VoicesFor(AccentItalian), heard)
		assert.LessOrEqual(t, heard, catalogue2Voices)
		assert.Equal(t, 0, playable(voice, flight.Record{}))
	}
}
