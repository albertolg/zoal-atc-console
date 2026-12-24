package routing

import (
	"context"
	"math"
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
// It has to reach at least as far as the centre hands an arrival over, or the
// check-in to the position it was handed to reaches nobody. Into Vancouver,
// Center handed AC21 to 133.1 at fifty miles; "Vancouver Approach, AC21 with
// you" from thirty-four miles at 13,266 feet — outside twenty miles and above
// the published terminal volume — was dropped as a channel nobody staffs, and
// the radio check two minutes later got through only because the aircraft had
// descended into the volume.
const terminalReachNM = 60

// Addressee is the role that answers an uncoordinated call.
//
// Routing uses this and nothing else to assign a transcript. It never reads
// altitude, phase of flight or what the pilot appears to want: choosing a
// controller from the content of a transmission is controller policy, and this
// is the wrong side of that line.
//
// The airport is not optional. A frequency identifies a channel only within a
// facility, and 121.9 is Ground at a few thousand of them, so an aircraft the
// world picture cannot place reaches nobody rather than reaching a guess.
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
		// Near Gatineau, 128.175 — Ottawa Departure — was answered by an
		// "approach" nobody works, because Gatineau publishes it as OTTAWA
		// TRML and was the simulator's nearest airport.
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
		// that centre, not a centre of its own. Airborne, the call reaches the
		// centre working that channel in the sky the aircraft is in; State
		// College's listing of New York Center's 118.55 was answering for New
		// York Center with none of its record. On the ground at a field with
		// no tower, the listing is how the field reaches it, and stands.
		if centre, aloft, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, true); err != nil || aloft {
			return centre, aloft, err
		}
		if centre, near, err := d.centreNearby(ctx, channel, ownship); err != nil || near {
			return centre, near, err
		}
		return station, found, err
	}
	// The simulator's nearest airport is often not the one being called: on
	// final to CYUL at three thousand feet it was a small field nearby, and
	// "Montreal Tower, AC21, ILS 06L, with you" on 119.3 reached nobody. A
	// controlled field close by that publishes this channel is who was called.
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
func (d *Directory) coldCall(ctx context.Context, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	station, found, err := d.nearbyField(ctx, "", channel, ownship.LatitudeDeg, ownship.LongitudeDeg)
	if err != nil {
		return contract.StationView{}, false, err
	}
	// A clearance delivery seat on a centre's channel is how a field on the
	// ground reaches that centre, whether the field publishes it (State
	// College, Pottstown and Doylestown list New York Center's 118.55 as their
	// clearance delivery) or has it bound there for want of one of its own
	// (#1152). In the air on that channel the pilot is calling the centre, as
	// AddresseeAloft already says for a field's own record: at FL320 a cold
	// call on 118.55 reached KUNV's Delivery, which has nothing to say to an
	// aircraft at cruise. The seat still answers where no centre in this sky
	// works the channel.
	if found && !((enroute(station.Role) || station.Role == contract.RoleDelivery) && d.enroute != nil) {
		return station, true, nil
	}
	if d.enroute != nil && channel != 0 {
		// An airport listing a centre's channel is publishing where to reach
		// that centre, not a centre of its own: State College's listing of New
		// York Center's 118.55 was answering for New York Center with none of
		// its record.
		if centre, aloft, err := d.enrouteAt(ctx, channel, ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL, found); err != nil || aloft {
			return centre, aloft, err
		}
		if centre, near, err := d.centreNearby(ctx, channel, ownship); err != nil || near {
			return centre, near, err
		}
	}
	return station, found, nil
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
// A frequency is assigned to one sector of one facility, and the pilot keying
// up on it was sent there by name. The published data cannot say that alone:
// New York Center's 118.55 is listed by Boston Center and Atlanta Center too,
// and by every airport near it. Out of CYUL, Boston said "contact New York
// Center one one eight point five five", and the check-in on it, made in
// Boston's sky as a transfer is (FAA JO 7110.65 5-4-5), was answered by Boston
// with "roger"; the calls after it reached State College airport's listing,
// which told the pilot four times to contact the frequency they were on.
//
// The handoff is checked against the sky rather than trusted: a position the
// aircraft has flown away from is not who a call reaches, and the last handoff
// may be an hour old.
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
					// A channel a field under this centre publishes as its
					// own position is that position's, here as in enrouteAt.
					// Montreal Centre lists 118.9 and CYUL publishes it as
					// Montreal Arrival; after Center handed AC4552 there,
					// this answered that the centre still reached them on
					// it, and the centre issued two traffic alerts over
					// Approach — one "descend and maintain one thousand
					// immediately" to an aircraft cleared for the ILS.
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
// Seoul Approach is published on 119.75 by Incheon and by Gimpo alike. Incheon
// Control handed AC21, bound for Incheon, to Incheon's listing; the check-in on
// 119.75 was resolved by distance, Gimpo was nearer, and Gimpo's approach
// answered with radar contact "southeast of Gimpo" and refused an approach to
// Incheon's runway (A32). The pilot keyed up on the frequency they were sent
// to, and the position that sent them named who answers it.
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
// channels for both: LaGuardia's 120.4 is New York Approach to an arrival and
// New York Departure to a departure. Which one a pilot is calling is not read
// from their phase of flight. It is whoever sent them: Tower hands a departure
// to Departure, a centre hands an arrival to Approach. A call nobody handed,
// or handed to a role this channel does not have, stays where Addressee put
// it, with the earlier link in the control chain.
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
	// A field may publish one frequency for two roles, which is a combined
	// position: one controller working both. A pilot calling it reaches one of
	// them, and with nobody to declare which, the earlier link in the control
	// chain answers. A departing pilot calling a combined ground and tower
	// channel wants to taxi first.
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
