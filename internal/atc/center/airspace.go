package center

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// owner is who the published boundary says is working the sky at a position and
// altitude.
func (m *Module) owner(ctx context.Context, input contract.Input, altitudeFt float64) (contract.StationView, bool) {
	if m.airspace == nil {
		return contract.StationView{}, false
	}
	ownship := input.World.Ownship
	return m.ownerAt(ctx, input, ownship.LatitudeDeg, ownship.LongitudeDeg, altitudeFt)
}

// ownerAt is who owns the sky at a point.
func (m *Module) ownerAt(ctx context.Context, input contract.Input, latitude, longitude, altitudeFt float64) (contract.StationView, bool) {
	point := geo.At(latitude, longitude)
	if m.airspace == nil || !point.Usable() {
		return contract.StationView{}, false
	}
	station, found, err := m.airspace.Controller(ctx, latitude, longitude, altitudeFt)
	if err != nil || !found {
		return contract.StationView{}, false
	}
	return m.keptAt(ctx, input, station, latitude, longitude, altitudeFt), true
}

// keptAt is the owner a centre works to: the smallest volume, unless that is
// another enroute area overlapping one of this position's own, or another
// field's terminal area at the centre's own levels.
// The second applies to the sky the rule that decides handoffs: an arrival is
// not handed to a terminal position that does not serve its destination from up
// in the centre's levels. atc.dat files some terminal areas up to FL460 over a
// whole enroute centre. Taking such a volume as the owner would hide the next
// centre at the boundary, and leave no level below that this centre could
// descend the aircraft to.
func (m *Module) keptAt(ctx context.Context, input contract.Input, smallest contract.StationView, latitude, longitude, altitudeFt float64) contract.StationView {
	if m.covering == nil {
		return smallest
	}
	through := terminal(smallest.Role) && altitudeFt > lowTransitFt && !m.worksDestination(ctx, input, smallest)
	if !enroute(smallest.Role) && !through {
		return smallest
	}
	covering, err := m.covering.Covering(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return smallest
	}
	for _, station := range covering {
		if enroute(station.Role) && mine(station, input) {
			return station
		}
	}
	if through {
		for _, station := range covering {
			if enroute(station.Role) && station.FrequencyHz != 0 {
				return station
			}
		}
	}
	return smallest
}

func enroute(role contract.Role) bool {
	return role == contract.RoleCenter || role == contract.RoleOceanic
}

// mine reports whether a station the boundary named is this one.
//
// A centre can be published twice, once by the centre and once by an airport
// under it, and a pilot's call may resolve to either record. So a position of
// the same role, channel and place name is this one; otherwise the pilot would
// be told to contact the frequency they are already on.
//
// The name has to match because VHF channels are reused, and two neighbouring
// centres can publish the same one. Those are two controllers, and the pilot is
// told the second one's name even though the number does not change.
// second one's name even if the number does not change.
func mine(station contract.StationView, input contract.Input) bool {
	if station.ID == input.Station.ID {
		return true
	}
	// The same facility is the same controller, except for two of a centre's
	// sectors: each is a person of its own (navdata sector.go), and the
	// aircraft is handed from one to the next.
	if station.Facility != "" && station.Facility == input.Station.Facility &&
		(station.Role != contract.RoleCenter || input.Station.Role != contract.RoleCenter) {
		return true
	}
	if station.Role != input.Station.Role || station.FrequencyHz == 0 ||
		station.FrequencyHz != input.Station.FrequencyHz {
		return false
	}
	theirs, ours := placeName(station.Name), placeName(input.Station.Name)
	return theirs == "" || ours == "" || theirs == ours
}

// sameCentre is another position of the centre this one is a position of:
// one of its sectors, or its own sky above them.
func sameCentre(station contract.StationView, input contract.Input) bool {
	return oneCentre(station, input.Station)
}

// oneCentre is two positions of one centre, whichever centre that is.
func oneCentre(a, b contract.StationView) bool {
	return a.Facility != "" && a.Facility == b.Facility &&
		a.Role == contract.RoleCenter && b.Role == contract.RoleCenter
}

// placeName is the place a position is named for, without the words naming
// what kind of position it is: "NEW YORK" and "NEW YORK CENTER" are one.
func placeName(name string) string {
	var kept []string
	for word := range strings.FieldsSeq(strings.ToUpper(name)) {
		switch word {
		case "CENTER", "CENTRE", "CTR", "CONTROL", "ACC", "AREA", "RADAR", "FIR":
			continue
		}
		kept = append(kept, word)
	}
	return strings.Join(kept, " ")
}

// climbingOut is the terminal area of the field the aircraft took off from,
// owning the sky it is still climbing through.
//
// That terminal handed the aircraft up, and a centre hands an aircraft down to
// a terminal facility only when it is arriving there (FAA JO 7110.65 5-4-5).
// Without this, an aircraft handed up below the top of its departure terminal
// area would be sent straight back to it. Any other terminal area is still
// handed over when the aircraft enters it.
func (m *Module) climbingOut(ctx context.Context, input contract.Input, owner contract.StationView) bool {
	if owner.Role == contract.RoleTower {
		return m.departingUnderUs(ctx, input, owner)
	}
	if owner.Role != contract.RoleApproach && owner.Role != contract.RoleDeparture {
		return false
	}
	if m.strips == nil {
		return false
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard || strip.Facility == "" {
		return false
	}
	return strings.EqualFold(strip.Facility, owner.Facility) &&
		!strings.EqualFold(strip.DestinationICAO, owner.Facility)
}

// departingUnderUs is a departure climbing out of a tower's zone at a field
// with no terminal radar position of its own, which makes this centre its
// departure controller.
//
// Such a tower has nobody else to hand a departure to, so an aircraft it has
// released belongs to the centre as soon as it calls, even while still inside
// the tower's zone.
func (m *Module) departingUnderUs(ctx context.Context, input contract.Input, owner contract.StationView) bool {
	if input.World.Ownship.OnGround || owner.Facility == "" || m.strips == nil || m.stations == nil {
		return false
	}
	strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID)
	if err != nil || !onTheBoard || !strings.EqualFold(strip.Facility, owner.Facility) ||
		strings.EqualFold(strip.DestinationICAO, owner.Facility) {
		return false
	}
	for _, role := range []contract.Role{contract.RoleDeparture, contract.RoleApproach} {
		if radar, published := m.published(ctx, owner.Facility, role, input.World.Ownship); published && radar.FrequencyHz != 0 {
			return false
		}
	}
	return true
}
