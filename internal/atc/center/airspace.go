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
//
// The second is C72's rule applied to the sky rather than to the handoff. An
// arrival is not handed to a terminal position that works nothing of its
// destination's from up in the centre's levels, and that sky is no more that
// position's for anything else a centre decides there: where the boundary is,
// and how low the centre can take its arrival. atc.dat files Gran Canaria's
// "tracon" from 1,000 feet to FL460 and three hundred miles out, over the
// whole of the Canaries' centre. Inbound to Tenerife South on 30 November,
// 30893 crossed TERTO at FL340 into it; Casablanca looked past the boundary
// for a centre, found an approach, and never handed the aircraft on; and
// every level below it was Gran Canaria's, so no descent was ever planned
// (C95). Under that volume is the centre's own, Canaries', and that is the
// position working the aircraft there.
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
// A centre published twice is still one position to a pilot on its frequency.
// Out of Montreal for Miami, New York Center's 118.55 is listed both by the
// centre and by State College airport, so the pilot's calls on it reached a
// position named for KUNV while the boundary named New York's own record.
// Center told the pilot "contact New York Center one one eight point five
// five" four times on one eight point five five. A position of this role on
// the channel the pilot is already talking on, published under this one's
// name, is this one.
//
// Under the same name, because VHF is reused and two centres side by side can
// publish one channel. Kunming and Guangzhou both list 118.95; read as one
// position, AC21 crossed into Guangzhou's airspace without a word (C66). A
// channel shared by two names is two controllers, and the pilot is told the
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
// Out of Chengdu for Chongqing, Departure handed AC21 to Kunming at flight
// level 190, still under the Chengdu terminal area. Kunming said "radar
// contact, climb and maintain" and, one second later, "contact Chengdu
// Approach" (C64). Any other terminal area is still handed over when the
// aircraft enters it.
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
// Out of Thunder Bay on 14 November AC4418 called Winnipeg Center at 1,500
// feet, still inside CYQT's tower zone, and was told "contact Thunder Bay
// Tower" three times: CYQT publishes a tower and a ground and nothing else, so
// the tower had nobody else to hand it to. A field like that is worked from
// above by the centre, and an aircraft its tower has released is the centre's
// as soon as it calls.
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
