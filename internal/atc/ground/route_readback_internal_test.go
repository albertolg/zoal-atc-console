package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestATaxiwayLeftOutOfTheRouteIsCaught(t *testing.T) {
	route := []string{"EY", "E", "V"}
	for heard, want := range map[string]bool{
		// ACA122 at CYYZ on 14 November, as transcribed.
		"Taxi to runway 33R via Echo Yankee Vector, hold short of runway 33R, Air Canada 122.": true,
		// The same flight's earlier, whole readback.
		"Taxi to runway 33R via Echo Yankee, Echo, Vector, hold short of runway 33R, Air Canada 122.": false,
		"via echo yankee echo victor, hold short three three right":                                   false,
		"via EY, E, V hold short 33R": false,
		// Not read back at all is the model's question, not this one.
		"hold short runway 33 right, Air Canada 122": false,
		// Garbled some other way: a taxiway Ground did not give.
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

// POE2267 at Ottawa on 29 November read a route along runway 14/32 back word
// for word and was told "negative" three times: the slash in the segment's
// name was compared as a character the pilot had left out.
func TestASegmentNamedWithASlashIsReadBackWhole(t *testing.T) {
	route := []string{"E", "14/32", "C", "B"}
	heard, dropped := droppedTaxiways(route,
		"taxi to Cargo Gate 40 via Echo, 14/32, Charlie, Bravo, holding short of runway three two, Porter Air twenty-two sixty-seven")
	assert.Equal(t, "E1432CB", heard)
	assert.False(t, dropped, "every segment was said")

	_, dropped = droppedTaxiways(route, "via Echo, Charlie, Bravo, holding short of runway three two")
	assert.True(t, dropped, "and one left out is still caught")
}
