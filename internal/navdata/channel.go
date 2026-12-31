package navdata

import (
	"maps"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Which of a facility's frequencies a controller should name.
//
// atc.dat publishes a centre as one block with one boundary and a flat list of
// channels, with no names and no sector geometry. The list can include a
// channel that apt.dat publishes, at a field inside the centre's own airspace,
// under a terminal position's name. That channel is the terminal's, whatever
// the enroute file also lists it under.
//
// The published name is read rather than the collision counted, because a field
// may also publish the channel as the centre's own ("CTR Toronto"), which
// confirms it. Names are classified by classify, as for every airport frequency
// in the dataset. No frequency or boundary is invented here.

// ClaimChannels marks the frequencies in each facility's list that a field
// inside its airspace publishes as another position's. Only airports that
// publish a frequency some facility lists are tested for containment.
//
// Where several fields publish one channel, the alphabetically first one claims
// it: a call on that channel is routed to the claimant, so every build has to
// name the same one.
func ClaimChannels(facilities []Facility, airports map[string]*Airport) {
	listed := map[contract.FrequencyHz]bool{}
	for _, facility := range facilities {
		for _, channel := range facility.Frequencies {
			listed[channel] = true
		}
	}
	if len(listed) == 0 {
		return
	}

	// Every airport position on one of those channels, with where it is and
	// what its own published name says it is.
	type claim struct {
		airport             string
		latitude, longitude float64
		service             Service
	}
	claims := map[contract.FrequencyHz][]claim{}
	for _, icao := range slices.Sorted(maps.Keys(airports)) {
		airport := airports[icao]
		if airport == nil || len(airport.Frequencies) == 0 {
			continue
		}
		if airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0 {
			// A record with no position cannot be placed in anybody's airspace.
			continue
		}
		for _, frequency := range airport.Frequencies {
			if !listed[frequency.Hz] {
				continue
			}
			claims[frequency.Hz] = append(claims[frequency.Hz], claim{
				airport:  airport.ICAO,
				latitude: airport.LatitudeDeg, longitude: airport.LongitudeDeg,
				service: frequency.Service,
			})
		}
	}
	if len(claims) == 0 {
		return
	}

	for index := range facilities {
		facility := &facilities[index]
		if len(facility.Frequencies) < 2 || len(facility.Airspace) == 0 {
			// One channel is not a choice, and a facility with no boundary has
			// no inside for a field to be in.
			continue
		}
		for _, channel := range facility.Frequencies {
			for _, claimed := range claims[channel] {
				// Under the facility's boundary at any of its levels: a field
				// beneath a centre's upper block is still under that centre.
				if !facility.Over(claimed.latitude, claimed.longitude) {
					continue
				}
				if claimed.service == ServiceATIS {
					// A recorded broadcast is nobody's position, so a call on
					// it is still this facility's. It is not a channel to send
					// a pilot to, because the simulator plays the field's
					// broadcast there.
					if !slices.Contains(facility.Broadcast, channel) {
						facility.Broadcast = append(facility.Broadcast, channel)
					}
					continue
				}
				role, controlled := claimed.service.Role()
				if !controlled || role == facility.Role {
					// A field publishing this channel under this facility's own
					// role confirms it, and an advisory or unclassified service
					// says nothing about who works the sky.
					continue
				}
				if facility.claimed(channel) {
					continue
				}
				facility.ClaimedElsewhere = append(facility.ClaimedElsewhere, channel)
				if facility.ClaimedBy == nil {
					facility.ClaimedBy = map[contract.FrequencyHz]string{}
				}
				facility.ClaimedBy[channel] = claimed.airport
			}
		}
	}
}

// Channel is the frequency a controller names for this facility: the first one
// listed that no field inside its airspace publishes as a different position,
// or the first listed where every channel is claimed. It is zero for a facility
// with no frequencies.
//
// It is one frequency for a whole centre, because nothing published says where
// the sector boundaries are.
func (f *Facility) Channel() contract.FrequencyHz {
	if len(f.Frequencies) == 0 {
		return 0
	}
	// The centre's own channel, where its fields' sectors leave it one
	// (sector.go). For a facility with no sectors that is the first channel
	// nobody else claims.
	if channel, has := f.own(); has {
		return channel
	}
	return f.Frequencies[0]
}

func (f *Facility) claimed(channel contract.FrequencyHz) bool {
	return slices.Contains(f.ClaimedElsewhere, channel)
}

func (f *Facility) broadcast(channel contract.FrequencyHz) bool {
	return slices.Contains(f.Broadcast, channel)
}
