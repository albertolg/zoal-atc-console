package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// worksTheTerminalArea reports a point this position may work an aircraft at:
// its own airspace, or its own airport's terminal area.
//
// A TRACON is one volume worked by approach and departure control together, and
// atc.dat types it as approach, so the boundary over a departing aircraft is
// often published under the other role.
//
// Only this airport's terminal area counts: another airport's approach is a
// different controller with its own name and frequencies. The question is
// whether the point is inside a terminal volume this field publishes, not who
// owns the smallest volume there, because one volume may be filed under several
// airports. The exception is a field that publishes this position's own channel
// (publishesMyChannel).
func (m *Module) worksTheTerminalArea(ctx context.Context, input contract.Input, there contract.StationView,
	latitude, longitude, altitudeFt float64) bool {
	station := input.Station
	if there.ID != "" && there.ID == station.ID {
		return true
	}
	switch there.Role {
	case contract.RoleDeparture, contract.RoleApproach:
	default:
		return false
	}
	if m.terminal == nil {
		return strings.EqualFold(there.Facility, station.Facility) || m.publishesMyChannel(ctx, there, station)
	}
	inside, err := m.terminal.InTerminalArea(ctx, station.Facility, latitude, longitude, altitudeFt)
	if err != nil {
		// A boundary that cannot be read is no reason to hand an aircraft to
		// somebody, nor to refuse it a climb.
		return true
	}
	return inside || m.publishesMyChannel(ctx, there, station)
}

// publishesMyChannel reports a terminal volume filed under another airport
// whose positions include the one this position is: the same controller, listed
// by both fields.
//
// A controller is identified by its frequency, not by the airport a file puts
// its airspace under. One terminal control unit may work several fields, as
// Seoul does for Incheon and Gimpo.
func (m *Module) publishesMyChannel(ctx context.Context, there, station contract.StationView) bool {
	return contract.PublishesChannel(ctx, m.stations, there.Facility, station.FrequencyHz, contract.RoleDeparture, contract.RoleApproach)
}

// beyondMyAirspace reports whether an altitude is in somebody else's airspace,
// and who they are when the boundary names them.
//
// It asks about the level over the aircraft, not the volume the aircraft is in
// now. A departure checking in is usually still inside the tower's surface
// area, so comparing the level with the present volume would refuse every first
// climb.
//
// With no airspace data it answers no: a console that cannot see a boundary has
// no basis to refuse a climb.
func (m *Module) beyondMyAirspace(ctx context.Context, input contract.Input, altitudeFt int) (string, bool) {
	if m.airspace == nil {
		return "", false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return "", false
	}
	there, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
	if err != nil || !found {
		return "", false
	}
	if m.worksTheTerminalArea(ctx, input, there, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt)) {
		return "", false
	}
	return spokenPosition(there), true
}

// assignableCeiling is the highest level this position may send the aircraft
// to, or zero when there is none to give.
//
// The airspace port answers who owns one point in the sky, so the top of a
// volume is found by probing upwards over the aircraft in steps of levelStepFt.
// The walk starts above the aircraft, so the answer is always a climb. It stops
// at the level the clearance already assigned, and after maxCeilingProbes
// steps, so a dataset with no boundary over the field costs a bounded scan.
func (m *Module) assignableCeiling(ctx context.Context, input contract.Input, cleared int) int {
	if m.airspace == nil || cleared <= 0 {
		return 0
	}
	ownshipPosition := input.World.Ownship.Position()
	if !ownshipPosition.Usable() {
		return 0
	}
	highest := 0
	level := (int(input.World.Ownship.AltitudeFtMSL)/levelStepFt + 1) * levelStepFt
	for probe := 0; probe < maxCeilingProbes && level < cleared; probe++ {
		switch {
		case m.worksThisLevel(ctx, input, level):
			highest = level
		case highest > 0:
			// Past the top of the volume this position works.
			return highest
		}
		level += levelStepFt
	}
	return highest
}

// worksThisLevel reports whether this position positively works the sky at a
// level over the aircraft.
//
// Unlike beyondMyAirspace, which grants a requested climb where no boundary is
// published, this decides how high the controller may send an aircraft of its
// own accord, so an unpublished level is a no.
func (m *Module) worksThisLevel(ctx context.Context, input contract.Input, altitudeFt int) bool {
	ownship := input.World.Ownship
	there, found, err := m.airspace.Controller(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
	if err != nil || !found {
		return false
	}
	return m.worksTheTerminalArea(ctx, input, there, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
}

// ownSkyAt reports that some volume containing a point is this position's own:
// filed under its airport, or under another airport publishing its channel.
func (m *Module) ownSkyAt(ctx context.Context, input contract.Input, latitude, longitude, altitudeFt float64) bool {
	if m.covering == nil {
		return false
	}
	covering, err := m.covering.Covering(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return false
	}
	for _, station := range covering {
		if station.ID == input.Station.ID {
			return true
		}
		switch station.Role {
		case contract.RoleDeparture, contract.RoleApproach:
			if strings.EqualFold(station.Facility, input.Station.Facility) ||
				m.publishesMyChannel(ctx, station, input.Station) {
				return true
			}
		}
	}
	return false
}
