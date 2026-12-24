package navdata

import (
	"slices"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// towerZoneAGLFt is how far above its field a tower's sky reaches where no
// control zone is published over it. A control zone is drawn to keep an
// aircraft on an instrument approach inside controlled airspace down to the
// runway, and its upper limit is commonly 2,000 to 5,000 feet above the field;
// the top of that range keeps every honest zone whole.
const towerZoneAGLFt = 5000.0

// SplitTowers keeps a tower's volume to the sky a tower works, and gives what
// it filed above that to whoever works it (#1203).
//
// atc.dat files whatever a publisher drew under a field's tower, and a tower's
// volume is nearly always the smallest over its field, so ControllingFacility
// answered with the tower wherever such a volume reached high. 332 of 2,738
// towers reached more than 10,000 feet above their fields: Mexico City's ran
// to 29,500 feet, and AMX949 at FL232 was the tower's. The part above the zone
// is usually the terminal area filed under the tower that sits in it: the
// Mexico City polygon from 11,500 to 29,500 is MEXICO TMA in the published
// airspace file.
//
// A tower whose every volume stays within towerZoneAGLFt of its field is left
// alone. Anywhere else the tower keeps its zone, which is the control zone
// published over the field or towerZoneAGLFt above it, whichever is lower:
// the airspace file is no better bounded than atc.dat, and Pisa's CTR runs to
// 21,500 feet and San Javier's to 34,000. Above that:
//
//   - a field publishing an approach or departure position of its own is given
//     the volume as that position's, because that is who works a terminal area,
//     and Nadi's APP/DEP is who works the 2,500-to-25,000-foot sky filed under
//     Nadi Tower;
//   - but never above the ceiling of a terminal area the field already has from
//     another source, because that ceiling is where the terminal controller's
//     sky ends and the centre's begins;
//   - and never a volume reaching further than terminalReachNM from the field,
//     which is a control area and not a terminal area, the same rule
//     TerminalArea keeps;
//   - and everything else is dropped, so the smallest volume left there is the
//     centre's.
//
// A tower at a real field keeps its zone however wide it is drawn: Mount
// Pleasant's covers the Falklands, and taking it would leave the tower no sky
// at all, which is a different finding from this one.
//
// It runs after TerminalFacilities, so the terminal areas a field has from the
// airspace file are in hand, and it adds positions only where the field's own
// apt.dat publishes them, as that join does. A tower whose field is not in
// apt.dat keeps its volumes, because nothing says how high its field is,
// except those reaching further than terminalReachNM from their own middle.
// Those are not towers: DAAA is no airport, its "tower" is named ALGIERS
// CENTER SECTOR and spans five hundred miles, and France's upper control
// areas are filed as towers named LTA. Each stays the centre's.
func SplitTowers(facilities []Facility, airports map[string]*Airport, published []ControlledAirspace) []Facility {
	// The terminal ceiling each field already has, from an atc.dat TRACON or
	// the airspace file's column.
	terminalCeiling := map[string]float64{}
	for _, facility := range facilities {
		if facility.Role != contract.RoleApproach && facility.Role != contract.RoleDeparture {
			continue
		}
		icao := facilityAirport(facility)
		for _, volume := range facility.Airspace {
			if volume.CeilingFt > terminalCeiling[icao] {
				terminalCeiling[icao] = volume.CeilingFt
			}
		}
	}

	out := make([]Facility, 0, len(facilities))
	var added []Facility
	for _, facility := range facilities {
		if facility.Role != contract.RoleTower || facility.Published != "twr" {
			out = append(out, facility)
			continue
		}
		icao := facilityAirport(facility)
		airport := airports[icao]
		if airport == nil || !usableAirportPosition(airport) {
			out = append(out, withoutContinentalVolumes(facility))
			continue
		}
		if !reachesAboveZone(facility, airport) {
			out = append(out, facility)
			continue
		}
		cut := towerCeiling(airport, published)
		ceiling, independent := terminalCeiling[icao]
		frequencies := terminalFrequencies(airport)

		var zone, above []Volume
		for _, volume := range facility.Airspace {
			low, high, hasLow, hasHigh := splitAt(volume, cut)
			if hasLow {
				zone = append(zone, low)
			}
			if !hasHigh || len(frequencies) == 0 || volumeReachNM(volume, airport) > terminalReachNM {
				continue
			}
			if independent {
				if high.FloorFt >= ceiling {
					continue
				}
				high.CeilingFt = min(high.CeilingFt, ceiling)
			}
			above = append(above, high)
		}
		facility.Airspace = zone
		out = append(out, facility)
		if len(above) == 0 {
			continue
		}
		for _, role := range []contract.Role{contract.RoleApproach, contract.RoleDeparture} {
			if len(frequencies[role]) == 0 {
				continue
			}
			added = append(added, Facility{
				Name: airport.Name, FacilityID: airport.ICAO, ICAO: airport.ICAO,
				Role: role, Published: "twr-above-zone", Frequencies: frequencies[role],
				TransitionAltFt: airport.TransitionAltFt, Airspace: slices.Clone(above),
			})
		}
	}
	return append(out, added...)
}

// reachesAboveZone reports a tower volume reaching higher above its field than
// any zone.
func reachesAboveZone(facility Facility, airport *Airport) bool {
	for _, volume := range facility.Airspace {
		if volume.CeilingFt > airport.ElevationFt+towerZoneAGLFt {
			return true
		}
	}
	return false
}

// towerCeiling is the top of a tower's own sky over its field: the highest
// control zone published over it, but never more than towerZoneAGLFt above
// the field.
func towerCeiling(airport *Airport, published []ControlledAirspace) float64 {
	limit := airport.ElevationFt + towerZoneAGLFt
	ceiling, found := 0.0, false
	for _, airspace := range published {
		if !airspace.controlZone() || !airspace.encloses(airport.LatitudeDeg, airport.LongitudeDeg) {
			continue
		}
		if !found || airspace.CeilingFt > ceiling {
			ceiling, found = airspace.CeilingFt, true
		}
	}
	if found && ceiling > airport.ElevationFt {
		return min(ceiling, limit)
	}
	return limit
}

// splitAt cuts a volume at an altitude into the part at or below it and the
// part above it.
func splitAt(volume Volume, cut float64) (low, high Volume, hasLow, hasHigh bool) {
	if volume.FloorFt < cut {
		low, hasLow = volume, true
		low.CeilingFt = min(volume.CeilingFt, cut)
	}
	if volume.CeilingFt > cut {
		high, hasHigh = volume, true
		high.FloorFt = max(volume.FloorFt, cut)
	}
	return low, high, hasLow, hasHigh
}

// facilityAirport is the field a facility is filed under.
func facilityAirport(facility Facility) string {
	if facility.ICAO != "" {
		return strings.ToUpper(facility.ICAO)
	}
	return strings.ToUpper(facility.FacilityID)
}

// volumeReachNM is how far the farthest point of a volume lies from a field.
func volumeReachNM(volume Volume, airport *Airport) float64 {
	return (&ControlledAirspace{Points: volume.Points}).reachNM(airport.LatitudeDeg, airport.LongitudeDeg)
}

// withoutContinentalVolumes drops the volumes of a tower with no field that
// reach further than terminalReachNM from their own middle.
func withoutContinentalVolumes(facility Facility) Facility {
	var kept []Volume
	for _, volume := range facility.Airspace {
		latitude, longitude := centroid(volume.Points)
		middle := Airport{LatitudeDeg: latitude, LongitudeDeg: longitude}
		if volumeReachNM(volume, &middle) <= terminalReachNM {
			kept = append(kept, volume)
		}
	}
	facility.Airspace = kept
	return facility
}
