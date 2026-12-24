package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A runway is chosen for an aircraft, so the question carries who it is and
// what it is using the runway for. Where it is is carried only where the
// aircraft has one: an aircraft at a gate has no position, and 0,0 is the
// simulator saying nothing rather than a place in the Gulf of Guinea.
func TestAQuestionCarriesTheAircraftAndWhereItIsWhenItHasSomewhere(t *testing.T) {
	for _, test := range []struct {
		name    string
		ownship contract.AircraftState
		at      bool
	}{
		{
			name:    "an aircraft airborne over the field",
			ownship: contract.AircraftState{LatitudeDeg: 43.6773, LongitudeDeg: -79.6306},
			at:      true,
		}, {
			// Latitude zero is a real place. It is only zero on both axes
			// together that the simulator is saying nothing.
			name:    "an aircraft on the equator",
			ownship: contract.AircraftState{LatitudeDeg: 0, LongitudeDeg: -79.6306},
			at:      true,
		}, {
			// An aircraft at a gate, and one the simulator has not fixed yet.
			name:    "an aircraft with no position",
			ownship: contract.AircraftState{},
			at:      false,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			input := contract.Input{
				Flight: contract.FlightView{ID: "cyyz-ac21", Callsign: "AC21"},
				World:  contract.WorldView{Ownship: test.ownship},
			}

			for _, asked := range []struct {
				name      string
				got       contract.RunwayQuery
				operation contract.RunwayOperation
			}{
				{"as a departure", contract.DepartureQuery(input), contract.RunwayDeparture},
				{"as an arrival", contract.ArrivalQuery(input), contract.RunwayArrival},
			} {
				assert.Equal(t, asked.operation, asked.got.Operation, "asked %s", asked.name)
				assert.Equal(t, "cyyz-ac21", asked.got.FlightID, "the runway is for an aircraft")

				if !test.at {
					assert.Nil(t, asked.got.Position,
						"a position of zero is nowhere, and no field chooses a runway from the Gulf of Guinea")
					continue
				}
				if assert.NotNil(t, asked.got.Position) {
					assert.Equal(t, test.ownship.LatitudeDeg, asked.got.Position.LatitudeDeg)
					assert.Equal(t, test.ownship.LongitudeDeg, asked.got.Position.LongitudeDeg)
				}
			}
		})
	}
}
