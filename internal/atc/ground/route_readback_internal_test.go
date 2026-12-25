package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestATaxiwayLeftOutOfTheRouteIsCaught(t *testing.T) {
	route := []string{"EY", "E", "V"}
	for heard, want := range map[string]bool{
		// Echo is left out, and "Victor" is transcribed as "Vector".
		"Taxi to runway 33R via Echo Yankee Vector, hold short of runway 33R, Air Canada 122.": true,
		// The whole route, with the same transcription of "Victor".
		"Taxi to runway 33R via Echo Yankee, Echo, Vector, hold short of runway 33R, Air Canada 122.": false,
		"via echo yankee echo victor, hold short three three right":                                   false,
		"via EY, E, V hold short 33R": false,
		// A route not read back at all is left to the model's check.
		"hold short runway 33 right, Air Canada 122": false,
		// A garbled route naming a taxiway Ground did not give.
		"via echo yankee bravo victor, hold short 33R": false,
	} {
		_, dropped := droppedTaxiways(route, heard)
		assert.Equal(t, want, dropped, heard)
	}
}

func TestATaxiwayWithANumberIsOneTaxiway(t *testing.T) {
	route := []string{"B4", "C", "E", "B"}
	_, dropped := droppedTaxiways(route, "taxi runway 24R via Bravo 4, Charlie, Echo, Bravo, Air Canada 21")
	assert.False(t, dropped)
	_, dropped = droppedTaxiways(route, "taxi runway 24R via bravo four charlie echo bravo")
	assert.False(t, dropped)
	_, dropped = droppedTaxiways(route, "taxi runway 24R via bravo four, echo, bravo")
	assert.True(t, dropped, "Charlie is missing")
}

// The slash in a segment name such as "14/32" is punctuation, not something the
// pilot can leave out.
func TestASegmentNamedWithASlashIsReadBackWhole(t *testing.T) {
	route := []string{"E", "14/32", "C", "B"}
	heard, dropped := droppedTaxiways(route,
		"taxi to Cargo Gate 40 via Echo, 14/32, Charlie, Bravo, holding short of runway three two, Porter Air twenty-two sixty-seven")
	assert.Equal(t, "E1432CB", heard)
	assert.False(t, dropped, "every segment was said")

	_, dropped = droppedTaxiways(route, "via Echo, Charlie, Bravo, holding short of runway three two")
	assert.True(t, dropped, "and one left out is still caught")
}
