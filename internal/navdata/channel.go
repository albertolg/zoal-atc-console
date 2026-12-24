package navdata

import (
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Which of a facility's many frequencies a controller should name.
//
// A centre is published as one block with one boundary and a flat list of
// channels. Toronto's is twenty-eight lines long and carries no names, no
// sector geometry and nothing at all to say which of them works which piece of
// Ontario:
//
//	CONTROLLER
//	NAME TORONTO
//	FACILITY_ID CZYZ
//	ROLE ctr
//	FREQ 11970
//	FREQ 12402
//	...
//
// So `Frequencies[0]` was the answer, and it is arbitrary. For Toronto it is
// 119.700 — which `apt.dat` publishes at Hamilton, thirty-three miles away and
// well inside CZYZ, as:
//
//	1055 119700 Toronto Terminal APP
//	1056 119700 Toronto Terminal DEP
//
// A live aircraft was handed to "Toronto Center one one niner point seven" and
// the pilot asked whose frequency that was. It is the terminal's.
//
// The published names are the evidence, and they are in the other file. A
// channel that a field inside this facility's own airspace publishes under a
// name identifying a different position is that position's channel, whatever
// the enroute file also lists it under. It cuts both ways, which is why the
// name is read rather than the collision counted: CYSB publishes 135.500 as
// "CTR Toronto" and CYYB publishes 127.250 as "PALToronto Ctr", and both of
// those are the centre confirming itself.
//
// Nothing here invents a frequency or a boundary. It reorders a list the file
// wrote, using names the same installation published, and the classification is
// the one `classify` already does for every airport frequency in the dataset.

// ClaimChannels marks the frequencies in each facility's list that a field
// inside its airspace publishes as somebody else's position.
//
// It runs once per dataset build, and it only looks at airports that publish a
// frequency some facility lists — a handful rather than thirty-five thousand —
// so the containment tests are few.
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
	for _, airport := range airports {
		if airport == nil || len(airport.Frequencies) == 0 {
			continue
		}
		if airport.LatitudeDeg == 0 && airport.LongitudeDeg == 0 {
			// No position, so nothing can be said about whose airspace it is
			// in. Null island is also every broken record's answer.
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
				// Under the facility's boundary, at any of its levels: the
				// fields beneath a centre's upper block are as much under it
				// as under the block from the surface (Over).
				if !facility.Over(claimed.latitude, claimed.longitude) {
					continue
				}
				if claimed.service == ServiceATIS {
					// A recorded broadcast is nobody's position, so a call on
					// it is still this facility's. But it is no channel to
					// send a pilot to: the simulator plays the field's
					// broadcast there.
					if !slices.Contains(facility.Broadcast, channel) {
						facility.Broadcast = append(facility.Broadcast, channel)
					}
					continue
				}
				role, controlled := claimed.service.Role()
				if !controlled || role == facility.Role {
					// A field publishing this channel as this facility's own
					// role is the facility confirming itself, and an
					// advisory or unclassified service says nothing about
					// who works the sky.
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

// Channel is the frequency a controller names for this facility.
//
// The first one the file lists that no field inside this facility's airspace
// publishes as a different position. Where every channel is claimed, or none
// is, it is the first published — which is what this always answered, and is
// still the only answer available for a facility whose channels appear nowhere
// else.
//
// It is one sector's frequency for a whole centre either way, because nothing
// published says where the sector boundaries are. What this fixes is naming a
// channel that demonstrably belongs to somebody else.
func (f *Facility) Channel() contract.FrequencyHz {
	if len(f.Frequencies) == 0 {
		return 0
	}
	// The centre's own position's channel, where its fields' sectors leave
	// it one (sector.go); for a facility with no sectors that is the first
	// channel nobody else claims.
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
