package ground

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A model can call a readback correct that left one of several runways out.
func TestARunwayLeftOutOfAReadbackIsSeen(t *testing.T) {
	var two TaxiInstruction
	two.setHolds([]HoldPoint{{Runway: "1L", Line: "a"}, {Runway: "28L", Line: "b"}})
	for said, dropped := range map[string]bool{
		"via Alpha, holding short of runway one left, hold short of runway two eight left, United nine": false,
		"via Alpha, hold short of 1L and 28L":                    false,
		"via Alpha, hold short of 01 left and 28 left":           false,
		"via Alpha, hold short of runway one left, United three": true,
		"via Alpha, hold short of 28L":                           true,
		"mantenga fuera de la pista uno izquierda":               false,
	} {
		assert.Equal(t, dropped, droppedHolds(two, said), said)
	}
	var one TaxiInstruction
	one.setHolds([]HoldPoint{{Runway: "1L", Line: "a"}})
	assert.False(t, droppedHolds(one, "hold short"), "the shared readback judges a single one")
}
