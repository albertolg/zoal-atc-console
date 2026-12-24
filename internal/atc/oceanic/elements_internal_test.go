package oceanic

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A level assigned carries what it instructed as data (contract/uplink.go),
// built from the same values as the words: a cockpit tunes and flies from the
// element, and reads the sentence only if it can.
func TestALevelCarriesTheDirectionItWasGivenIn(t *testing.T) {
	for _, one := range []struct {
		name     string
		assigned Level
		flying   float64
		want     []contract.Element
	}{
		{
			name: "the level the aircraft is already at", assigned: Level{AltitudeFt: 35000}, flying: 34900,
			want: []contract.Element{contract.Maintain(contract.FlightLevelOf(350))},
		},
		{
			name: "a level below the aircraft", assigned: Level{AltitudeFt: 33000}, flying: 35000,
			want: []contract.Element{contract.Descend(contract.FlightLevelOf(330))},
		},
		{
			name: "a level above the aircraft", assigned: Level{AltitudeFt: 37000}, flying: 35000,
			want: []contract.Element{contract.Climb(contract.FlightLevelOf(370))},
		},
		{
			// Oceanic levels are requested climbs far more than descents, and
			// an aircraft the simulator reports no altitude for is climbed to
			// rather than left where it is.
			name: "with no altitude reported", assigned: Level{AltitudeFt: 37000}, flying: 0,
			want: []contract.Element{contract.Climb(contract.FlightLevelOf(370))},
		},
		{
			name: "below the transition", assigned: Level{AltitudeFt: 12000}, flying: 10000,
			want: []contract.Element{contract.Climb(contract.FeetOf(12000))},
		},
	} {
		t.Run(one.name, func(t *testing.T) {
			input := contract.Input{World: contract.WorldView{
				Ownship: contract.AircraftState{AltitudeFtMSL: one.flying},
			}}
			assert.Equal(t, one.want, one.assigned.elements(input))
		})
	}
}

// A level with no altitude in it instructs nothing, and carries nothing.
func TestALevelWithNoAltitudeInItCarriesNothing(t *testing.T) {
	assert.Nil(t, (&Level{ID: "tx-1"}).elements(contract.Input{}))
}
