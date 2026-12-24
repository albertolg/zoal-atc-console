package routing

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The radar position over a field that publishes none of its own.
//
// Most tower fields publish a tower and a ground and nothing else. Their
// arrivals and departures are still worked by radar: the centre whose airspace
// the field sits in is their approach and departure control (FAA JO 7110.65
// 5-9-1 and 5-9-2 apply to centres vectoring to final, and a tower hands its
// departures to whoever provides the field's IFR service). That is one
// controller at one microphone, so it is the same shape as a tower working
// ground control: the field's Approach and Departure roles are bound to the
// centre's channel, combined with it.
//
// The roles are the same controllers as anywhere else. Approach vectors to
// final, clears the approach and hands the aircraft to the tower; Departure
// identifies a departure off the runway and climbs it. Only the position and
// the channel are the centre's, and the pilot hears the centre's voice.
//
// Into Thunder Bay on 14 November ACA122 was given no approach at all: CYQT
// publishes a tower and a ground, and Winnipeg Center has no approach control
// in it. Out of Thunder Bay, AC4418 was told "contact Departure" by a tower
// with nobody to hand it to.

// overlyingAltitudeFt is how far above a field the sky is looked at for its
// radar position: above any tower's zone, below where a centre splits high.
const overlyingAltitudeFt = 5000

// overlyingRoles are the roles a field with only a tower has worked from above.
var overlyingRoles = []contract.Role{contract.RoleApproach, contract.RoleDeparture}

// The clearance at a field with no tower.
//
// A field with no tower and no clearance position of its own still has IFR
// departures, and the pilot gets the clearance from the centre over it, on
// the centre's channel (AIM 5-2-1; FAA JO 7110.65 4-3-4, with a void time).
// That is the same shape as the radar above: one controller at one
// microphone, so the field's Delivery role is bound to the centre's channel,
// combined with it. Delivery is the controller that already knows a field
// with no tower — it gives the clearance a void time and has nobody to send
// the pilot to afterwards — so the centre does not learn to clear anybody.
//
// Only a call from the ground at the field reaches it: an aircraft on the
// ground is placed by its own airport, and an airborne call on the same
// channel is placed by the sky and is the centre's.
//
// Parked at Yampa Valley (KHDN) on 28 November, UAL762 asked Denver Center
// on 120.475 for an IFR clearance to Denver. KHDN publishes an AWOS and a
// CTAF and nothing else, nothing on that channel could issue a clearance, and
// the centre answered "go ahead with your request" and then "radar contact".
var overlyingClearance = []contract.Role{contract.RoleDelivery}

// overlyingClearanceSeat reports whether a position is a centre giving the
// clearance at a field with no tower.
func overlyingClearanceSeat(station contract.StationView) bool {
	_, overlying := overlyingHost(station)
	return overlying && station.Role == contract.RoleDelivery
}

// withOverlyingRadar adds, for a towered field that publishes neither Approach
// nor Departure, both roles bound to the centre over it; and for a field with
// no tower that publishes no Delivery, its Delivery bound to that centre.
func (d *Directory) withOverlyingRadar(ctx context.Context, facility string, stations []contract.StationView) []contract.StationView {
	publishes := func(role contract.Role) bool {
		for _, station := range stations {
			if station.Role == role {
				return true
			}
		}
		return false
	}
	var roles []contract.Role
	switch {
	case publishes(contract.RoleTower):
		if publishes(contract.RoleApproach) || publishes(contract.RoleDeparture) {
			return stations
		}
		roles = overlyingRoles
	case publishes(contract.RoleDelivery):
		return stations
	default:
		roles = overlyingClearance
	}
	if cached, found := d.overlying.Load(facility); found {
		return append(stations, cached.([]contract.StationView)...)
	}
	added, known := d.overlyingRadar(ctx, facility, roles)
	if known {
		// Only an answer read from the dataset is kept. One that could not
		// be read is asked again next time: kept, a console that asked while
		// navdata was activating, or once when Redis did not answer, held
		// that the field had nobody above it for as long as it ran, and
		// disagreed with every console beside it.
		d.overlying.Store(facility, added)
	}
	return append(stations, added...)
}

// overlyingRadar is the centre over a field, working the given roles there,
// and whether that is the dataset's answer rather than a lookup that failed.
func (d *Directory) overlyingRadar(ctx context.Context, facility string, roles []contract.Role) ([]contract.StationView, bool) {
	if d.fields == nil || d.covering == nil {
		return nil, true
	}
	field, found, err := d.fields.Airport(ctx, facility)
	if err != nil || !found || field == nil {
		return nil, false
	}
	covering, err := d.Covering(ctx, field.LatitudeDeg, field.LongitudeDeg, field.ElevationFt+overlyingAltitudeFt)
	if err != nil {
		return nil, false
	}
	var centre *contract.StationView
	for _, want := range []contract.Role{contract.RoleCenter, contract.RoleOceanic} {
		for i := range covering {
			if covering[i].Role == want && covering[i].FrequencyHz != 0 {
				centre = &covering[i]
				break
			}
		}
		if centre != nil {
			break
		}
	}
	if centre == nil {
		return nil, true
	}
	out := make([]contract.StationView, 0, len(roles))
	for _, role := range roles {
		out = append(out, contract.StationView{
			ID:       OverlyingID(facility, centre.ID, role),
			Facility: facility, Name: centre.Name, Role: role,
			FrequencyHz: centre.FrequencyHz, CombinedWith: centre.Role, Country: centre.Country,
		})
	}
	return out, true
}

// OverlyingID names a role a centre works at one field: CYQT_CZWG_CTR_APP is
// Winnipeg Center working Thunder Bay's approach. The field comes first, so
// the position is filed under the field it serves, and two fields under one
// centre are two positions with two memories.
func OverlyingID(facility, centreID string, role contract.Role) string {
	return strings.ToUpper(strings.TrimSpace(facility)) + "_" + centreID + "_" + overlyingSuffix(role)
}

func overlyingSuffix(role contract.Role) string {
	switch role {
	case contract.RoleDeparture:
		return "DEP"
	case contract.RoleDelivery:
		return "DEL"
	}
	return "APP"
}

// overlyingHost is the centre an overlying position is worked by.
func overlyingHost(station contract.StationView) (string, bool) {
	if station.CombinedWith != contract.RoleCenter && station.CombinedWith != contract.RoleOceanic {
		return "", false
	}
	id := strings.TrimPrefix(station.ID, strings.ToUpper(station.Facility)+"_")
	id = strings.TrimSuffix(id, "_"+overlyingSuffix(station.Role))
	return id, id != station.ID && id != ""
}
