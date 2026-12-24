package approach

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft passing through on its way down to a field under this sky.
//
// atc.dat files Gran Canaria's terminal area from 1,000 feet to FL460 and three
// hundred miles out, over Tenerife South as well. On 30 November MML101,
// inbound to Tenerife South, checked in with Gran Canaria Approach at FL336
// fifty miles from its destination, and was worked as passing through: told
// "climb to flight level three five zero" toward its filed cruise (A76), with
// nothing to hand it to, because the sky ahead all the way to the runway was
// still Gran Canaria's (A77).
//
// A transit's destination close enough to be descending for is an arrival.
// It is not climbed toward its cruise, and once inside the ring a centre hands
// arrivals to their approach at, it goes to its destination's own approach,
// which is what a terminal controller does with traffic for a neighbouring
// field (FAA JO 7110.65 5-4-5): transfer it before it reaches that facility's
// area.

const (
	// destinationHandoffNM is where an aircraft passing through is handed to
	// its destination's approach: the ring a centre hands arrivals to Approach
	// at.
	destinationHandoffNM = 50.0
	// descentMilesPerThousandFt is the descent profile an arrival flies: three
	// miles to the thousand feet.
	descentMilesPerThousandFt = 3.0
)

// transitDestination is the field an aircraft passing through is going to,
// placed, and how far away it is.
func (m *Module) transitDestination(ctx context.Context, input contract.Input) (contract.Airport, float64, bool) {
	if m.airports == nil {
		return contract.Airport{}, 0, false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.Airport{}, 0, false
	}
	destination, _, elsewhere := m.landsElsewhere(ctx, input, m.airportFor(ctx, input))
	if !elsewhere {
		return contract.Airport{}, 0, false
	}
	there, known, err := m.airports.Airport(ctx, destination)
	if err != nil || !known {
		return contract.Airport{}, 0, false
	}
	position := there.Position()
	if !position.Usable() {
		return contract.Airport{}, 0, false
	}
	return there, ownshipPosition.DistanceNM(position), true
}

// descendingFor reports an aircraft passing through that is inside the
// distance it needs to come down from the level it is going to.
func (m *Module) descendingFor(ctx context.Context, input contract.Input, going int) bool {
	_, distanceNM, found := m.transitDestination(ctx, input)
	return found && distanceNM <= float64(going)/1000*descentMilesPerThousandFt
}

// toDestinationApproach hands an aircraft passing through to its destination's
// own approach once it is inside destinationHandoffNM of it.
func (m *Module) toDestinationApproach(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || m.stations == nil {
		return contract.Outcome{}, false, nil
	}
	there, distanceNM, found := m.transitDestination(ctx, input)
	if !found || distanceNM > destinationHandoffNM {
		return contract.Outcome{}, false, nil
	}
	published, err := m.stations.At(ctx, there.ICAO)
	if err != nil {
		return contract.Outcome{}, false, nil
	}
	var next contract.StationView
	for _, station := range published {
		if station.Role != contract.RoleApproach || station.FrequencyHz == 0 ||
			station.ID == input.Station.ID || strings.EqualFold(station.Facility, input.Station.Facility) ||
			station.FrequencyHz == input.Station.FrequencyHz {
			continue
		}
		next = station
		break
	}
	if next.ID == "" {
		return contract.Outcome{}, false, nil
	}
	words := contactWords(input.Flight.Callsign, literal(stationWords(next)), next.FrequencyHz, m.standard(ctx, input))
	if outcome, handled, proceed, err := m.offerFirst(rec, state, input, next, words); !proceed {
		return outcome, handled, err
	}
	outcome, err := m.transferOnward(ctx, rec, input, next, words)
	return outcome, true, err
}
