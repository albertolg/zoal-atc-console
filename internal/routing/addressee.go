package routing

import (
	"context"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// nearbyNM is how far from a field a call on one of its channels is taken to be
// meant for it: a tower's zone and the approach to it.
const nearbyNM = 20

// terminalReachNM is how far from a field a call on its approach or departure
// channel is taken to be meant for it: the terminal area, which reaches well
// past the tower's zone.
//
// It has to reach at least as far out as a centre hands an arrival over, or the
// check-in to the position the pilot was handed to reaches nobody.
const terminalReachNM = 60

const (
	// centreSkyFt is where the sky is a centre's whatever field is underneath:
	// a terminal area ends below it.
	centreSkyFt = 18000
	// towerZoneFt is how far above its field a tower's zone reaches, the bound
	// navdata trims the published zones to.
	towerZoneFt = 5000
)

// Addressee is the role that answers an uncoordinated call.
//
// Routing uses this and nothing else to assign a transcript. It never reads
// altitude, phase of flight or what the pilot appears to want: choosing a
// controller from the content of a transmission is controller policy.
//
// The airport is required. A frequency identifies a channel only within a
// facility, so an aircraft the world picture cannot place reaches nobody.
func (d *Directory) Addressee(ctx context.Context, facility string, channel contract.FrequencyHz) (contract.StationView, bool, error) {
	if channel == 0 || strings.TrimSpace(facility) == "" {
		return contract.StationView{}, false, nil
	}
	stations, err := d.At(ctx, facility)
	if err != nil {
		return contract.StationView{}, false, err
	}
	station, found, err := pick(stations, channel)
	if err != nil || !found {
		return station, found, err
	}
	if terminal(station.Role) && !hasTower(stations) {
		// A field with no tower publishing an approach or departure channel is
		// a satellite listing its terminal controller's frequency, and the
		// controller is the primary airport's approach control (AIM 3-2-4).
		if primary, isPrimary, err := d.primary(ctx, facility, channel); err != nil || isPrimary {
			return primary, isPrimary, err
		}
	}
	return station, true, nil
}

// AddresseeAloft is the same question for an aircraft that is not at an
// airport. On the ground the airport directory is tried first, because an
// aircraft on the ground at a field is talking to that field even though a
// centre's airspace also covers it.
//
// Airborne the simulator's nearest airport is only what is underneath, and it
// is not asked first: every field within reach that publishes the channel is
// a candidate on the same footing, the nearest of them first, and then the
// airspace the aircraft is in. Callers ask about custody before this; what is
// left is a call nobody handed.
func (d *Directory) AddresseeAloft(ctx context.Context, facility string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	ownshipPosition := ownship.Position()
	if !ownship.OnGround && d.nearby != nil && ownshipPosition.Usable() {
		return d.coldCall(ctx, channel, ownship)
	}
	if station, found, err := d.Addressee(ctx, facility, channel); err != nil || found {
		// The clearance a centre gives at a field with no tower is given to an
		// aircraft on the ground there. Airborne on that channel, the pilot is
		// talking to the centre, as they are on any channel a field lists.
		if err != nil || !(enroute(station.Role) || overlyingClearanceSeat(station)) || ownship.OnGround || d.enroute == nil {
			return station, found, err
		}
		// An airport listing a centre's channel is publishing where to reach
		// that centre. Airborne, the call goes to the centre working the
		// channel in the sky the aircraft is in. On the ground at a field with
		// no tower, the listing stands: it is how the field reaches the centre.
		if centre, aloft, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, true); err != nil || aloft {
			return centre, aloft, err
		}
		if centre, near, err := d.centreNearby(ctx, channel, ownship); err != nil || near {
			return centre, near, err
		}
		return station, found, err
	}
	// The simulator's nearest airport is often not the one being called, so a
	// controlled field close by that publishes this channel is tried next.
	if station, found, err := d.nearbyField(ctx, facility, channel, ownship.LatitudeDeg, ownship.LongitudeDeg); err != nil || found {
		return station, found, err
	}
	if d.enroute == nil || channel == 0 {
		return contract.StationView{}, false, nil
	}
	if station, found, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, false); err != nil || found {
		return station, found, err
	}
	return d.centreNearby(ctx, channel, ownship)
}

// primary is the towered field within nearbyNM of a satellite that publishes
// the same channel as a terminal position: the airport whose approach control
// the satellite's listing names.
func (d *Directory) primary(ctx context.Context, satellite string, channel contract.FrequencyHz) (contract.StationView, bool, error) {
	if d.nearby == nil {
		return contract.StationView{}, false, nil
	}
	airports, err := d.nearby.Airports(ctx)
	if err != nil {
		return contract.StationView{}, false, err
	}
	satellite = strings.ToUpper(strings.TrimSpace(satellite))
	var from *navdata.AirportSummary
	for i := range airports {
		if airports[i].ICAO == satellite {
			from = &airports[i]
			break
		}
	}
	if from == nil {
		return contract.StationView{}, false, nil
	}
	best, bestNM := "", math.Inf(1)
	for _, airport := range airports {
		if airport.ICAO == satellite {
			continue
		}
		publishes, towered := false, false
		for _, frequency := range airport.Frequencies {
			role, controlled := frequency.Service.Role()
			if !controlled {
				continue
			}
			if role == contract.RoleTower {
				towered = true
			}
			if frequency.Hz == channel && terminal(role) {
				publishes = true
			}
		}
		if !publishes || !towered {
			continue
		}
		point := geo.At(from.LatitudeDeg, from.LongitudeDeg)
		if nm := point.DistanceNM(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)); nm <= nearbyNM && nm < bestNM {
			best, bestNM = airport.ICAO, nm
		}
	}
	if best == "" {
		return contract.StationView{}, false, nil
	}
	stations, err := d.At(ctx, best)
	if err != nil {
		return contract.StationView{}, false, err
	}
	return pick(stations, channel)
}

// coldCall is an airborne call nobody handed: the nearest field within reach
// that publishes the channel, and then the airspace the aircraft is in.
//
// Height decides two cases. From centreSkyFt up, the centre whose sky the
// aircraft is in comes before any field that lists the same channel. And an
// aircraft above a field's tower zone is not calling its tower where another
// position works the channel.
func (d *Directory) coldCall(ctx context.Context, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	if ownship.AltitudeFtMSL >= centreSkyFt && d.enroute != nil && channel != 0 {
		if centre, aloft, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, true); err != nil || aloft {
			return centre, aloft, err
		}
	}
	station, found, err := d.nearbyField(ctx, "", channel, ownship.LatitudeDeg, ownship.LongitudeDeg)
	if err != nil {
		return contract.StationView{}, false, err
	}
	if found && station.Role == contract.RoleTower {
		if other, above, err := d.aboveTower(ctx, station, ownship); err != nil || above {
			return other, above, err
		}
	}
	// A clearance delivery seat on a centre's channel, published by the field
	// or bound there because the field has none of its own, is how an aircraft
	// on the ground reaches that centre. In the air on that channel the pilot
	// is calling the centre. The seat still answers where no centre in this sky
	// works the channel.
	if found && !((enroute(station.Role) || station.Role == contract.RoleDelivery) && d.enroute != nil) {
		return station, true, nil
	}
	if d.enroute != nil && channel != 0 {
		if centre, aloft, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, found); err != nil || aloft {
			return centre, aloft, err
		}
		if centre, near, err := d.centreNearby(ctx, channel, ownship); err != nil || near {
			return centre, near, err
		}
	}
	return station, found, nil
}

// aboveTower is who works a tower's channel for an aircraft above its zone: the
// field's own approach or departure on that channel, and otherwise the airspace
// the aircraft is in. It is false inside the zone, and where nobody else works
// the channel, so the tower still answers.
func (d *Directory) aboveTower(ctx context.Context, tower contract.StationView, ownship contract.AircraftState) (contract.StationView, bool, error) {
	field, known, err := d.field(ctx, tower.Facility)
	if err != nil || !known || ownship.AltitudeFtMSL <= field.ElevationFt+towerZoneFt {
		return contract.StationView{}, false, err
	}
	stations, err := d.At(ctx, tower.Facility)
	if err != nil {
		return contract.StationView{}, false, err
	}
	stations = slices.DeleteFunc(slices.Clone(stations), func(station contract.StationView) bool {
		return !terminal(station.Role)
	})
	if station, found, err := pick(stations, tower.FrequencyHz); err != nil || found || d.enroute == nil {
		return station, found, err
	}
	station, found, err := d.enrouteAt(ctx, tower.FrequencyHz, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, false)
	return station, found && station.Role != contract.RoleTower, err
}

// field is an airport's entry in the list of them all.
func (d *Directory) field(ctx context.Context, icao string) (navdata.AirportSummary, bool, error) {
	airports, err := d.nearby.Airports(ctx)
	if err != nil {
		return navdata.AirportSummary{}, false, err
	}
	for _, airport := range airports {
		if strings.EqualFold(airport.ICAO, icao) {
			return airport, true, nil
		}
	}
	return navdata.AirportSummary{}, false, nil
}

// nearbyField is the closest airport within nearbyNM, other than the one
// already asked, that publishes a controlled position on this channel.
func (d *Directory) nearbyField(ctx context.Context, asked string, channel contract.FrequencyHz, latitude, longitude float64) (contract.StationView, bool, error) {
	if d.nearby == nil || channel == 0 || (latitude == 0 && longitude == 0) {
		return contract.StationView{}, false, nil
	}
	airports, err := d.nearby.Airports(ctx)
	if err != nil {
		return contract.StationView{}, false, err
	}
	asked = strings.ToUpper(strings.TrimSpace(asked))
	best, bestNM := "", math.Inf(1)
	for _, airport := range airports {
		if airport.ICAO == asked {
			continue
		}
		reach := 0.0
		for _, frequency := range airport.Frequencies {
			role, controlled := frequency.Service.Role()
			if !controlled || frequency.Hz != channel {
				continue
			}
			if terminal(role) {
				reach = max(reach, terminalReachNM)
			} else {
				reach = max(reach, nearbyNM)
			}
		}
		if reach == 0 {
			continue
		}
		point := geo.At(latitude, longitude)
		if nm := point.DistanceNM(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)); nm <= reach && nm < bestNM {
			best, bestNM = airport.ICAO, nm
		}
	}
	if best == "" {
		return contract.StationView{}, false, nil
	}
	return d.Addressee(ctx, best, channel)
}

// Handed is the centre or oceanic position a pilot calling this channel was
// told to contact, where it works this channel in the sky the aircraft is in
// or is a couple of minutes either side of.
//
// A frequency alone does not identify the position: neighbouring centres and
// nearby airports may all list it. A transfer of communications is completed
// before the boundary (FAA JO 7110.65 5-4-5), so the check-in is often made in
// the previous centre's sky.
//
// The handoff is checked against the sky because it may be old: a position the
// aircraft has flown away from is not who a call reaches.
func (d *Directory) Handed(ctx context.Context, stationID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	ownshipPosition := ownship.Position()
	if d.enroute == nil || channel == 0 || strings.TrimSpace(stationID) == "" ||
		!ownshipPosition.Usable() {
		return contract.StationView{}, false, nil
	}
	type point struct{ latitude, longitude float64 }
	points := []point{{ownship.LatitudeDeg, ownship.LongitudeDeg}}
	if ownship.GroundspeedKts > 0 {
		for _, direction := range []float64{1, -1} {
			for _, lead := range boundaryLead {
				latitude, longitude := alongTrack(ownship, direction*ownship.GroundspeedKts*lead.Hours())
				points = append(points, point{latitude, longitude})
			}
		}
	}
	for _, at := range points {
		published, err := d.enroute.EnrouteStations(ctx, at.latitude, at.longitude, ownship.AltitudeFtMSL)
		if err != nil {
			return contract.StationView{}, false, err
		}
		for _, station := range published {
			if station.ID() == stationID && station.FrequencyHz == channel && enroute(station.Role) {
				if station.ClaimedBy != "" {
					// A channel a field under this centre publishes as its own
					// position is that position's, here as in enrouteAt.
					// Otherwise the centre would transmit over the field's
					// controller.
					return contract.StationView{}, false, nil
				}
				return enrouteView(station), true, nil
			}
		}
	}
	return contract.StationView{}, false, nil
}

// HandedAtField is an airport's position a pilot calling this channel was told
// to contact, where that position works the channel and the aircraft is within
// reach of its field.
//
// Neighbouring airports may publish the same approach channel, so the nearest
// one is not necessarily the one the pilot was sent to. The handoff names it.
func (d *Directory) HandedAtField(ctx context.Context, stationID string, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	field := contract.StationFacility(stationID)
	ownshipPosition := ownship.Position()
	if channel == 0 || field == "" || !ownshipPosition.Usable() {
		return contract.StationView{}, false, nil
	}
	stations, err := d.At(ctx, field)
	if err != nil {
		return contract.StationView{}, false, err
	}
	for _, station := range stations {
		if station.ID != stationID || station.FrequencyHz != channel {
			continue
		}
		if overlyingClearanceSeat(station) && !ownship.OnGround {
			// The centre gave this aircraft its clearance on the ground. Off
			// the ground, the same channel is the centre itself, and the
			// pilot's first call airborne is a check-in, not a readback.
			return contract.StationView{}, false, nil
		}
		reach := float64(nearbyNM)
		if terminal(station.Role) {
			reach = terminalReachNM
		}
		within, err := d.within(ctx, field, ownship, reach)
		if err != nil || !within {
			return contract.StationView{}, false, err
		}
		return station, true, nil
	}
	return contract.StationView{}, false, nil
}

// within reports whether the aircraft is within this many miles of a field.
func (d *Directory) within(ctx context.Context, field string, ownship contract.AircraftState, reachNM float64) (bool, error) {
	if d.nearby == nil {
		return false, nil
	}
	airports, err := d.nearby.Airports(ctx)
	if err != nil {
		return false, err
	}
	for _, airport := range airports {
		if !strings.EqualFold(airport.ICAO, field) {
			continue
		}
		point := geo.At(ownship.LatitudeDeg, ownship.LongitudeDeg)
		return point.DistanceNM(geo.At(airport.LatitudeDeg, airport.LongitudeDeg)) <= reachNM, nil
	}
	return false, nil
}

// SentTo is the position a pilot calling this station's channel is talking
// to, given the role they were last handed to.
//
// A radar approach control that also works departures publishes one set of
// channels for both. Which role a pilot is calling is decided by whoever sent
// them, not by their phase of flight: Tower hands a departure to Departure, a
// centre hands an arrival to Approach. A call nobody handed, or handed to a
// role this channel does not have, stays where Addressee put it, with the
// earlier link in the control chain.
func (d *Directory) SentTo(ctx context.Context, station contract.StationView, handed contract.Role) contract.StationView {
	if handed == "" || handed == station.Role {
		return station
	}
	stations, err := d.At(ctx, station.Facility)
	if err != nil {
		return station
	}
	for _, other := range stations {
		if other.Role == handed && other.FrequencyHz == station.FrequencyHz {
			return other
		}
	}
	return station
}

func pick(stations []contract.StationView, channel contract.FrequencyHz) (contract.StationView, bool, error) {
	var matches []contract.StationView
	for _, station := range stations {
		if station.FrequencyHz == channel {
			matches = append(matches, station)
		}
	}
	if len(matches) == 0 {
		return contract.StationView{}, false, nil
	}
	// A field may publish one frequency for two roles: a combined position, one
	// controller working both. With no handoff to say which is being called,
	// the earlier link in the control chain answers, because a departing pilot
	// calling a combined ground and tower channel wants to taxi first.
	sort.SliceStable(matches, func(i, j int) bool {
		// A role the field does not publish, worked on another position's
		// channel, never takes a call nobody handed: the published position
		// does. Otherwise every tower-only field would answer an aircraft on
		// final calling the tower with Ground.
		if absorbedI, absorbedJ := matches[i].CombinedWith != "", matches[j].CombinedWith != ""; absorbedI != absorbedJ {
			return absorbedJ
		}
		return chainOrder(matches[i].Role) < chainOrder(matches[j].Role)
	})
	return matches[0], true, nil
}

func terminal(role contract.Role) bool {
	return role == contract.RoleApproach || role == contract.RoleDeparture
}

func hasTower(stations []contract.StationView) bool {
	for _, station := range stations {
		if station.Role == contract.RoleTower {
			return true
		}
	}
	return false
}

// chainOrder is the aircraft-facing control chain, used only to decide which
// half of a combined position takes an uncoordinated call.
func chainOrder(role contract.Role) int {
	for i, candidate := range contract.Roles {
		if candidate == role {
			return i
		}
	}
	return len(contract.Roles)
}
