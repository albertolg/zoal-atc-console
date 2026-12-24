package routing

import (
	"context"
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// enrouteAt is the position working this channel among the facilities whose sky
// a point is in. centresOnly keeps it to a centre or oceanic position, for a
// point the aircraft is not at.
func (d *Directory) enrouteAt(ctx context.Context, channel contract.FrequencyHz, latitude, longitude, altitudeFt float64, centresOnly bool) (contract.StationView, bool, error) {
	published, err := d.enroute.EnrouteStations(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return contract.StationView{}, false, err
	}
	// A channel a field under this airspace publishes as its own position is
	// that position's. Montreal Centre lists 118.9, CYUL publishes it as
	// MONTREAL ARR, and a pilot calling Montreal Arrival on it was answered by
	// the centre — which has no approach to clear them for.
	for _, station := range published {
		if station.FrequencyHz != channel || station.ClaimedBy == "" {
			continue
		}
		if centresOnly {
			// Somebody else's field, a minute away, is not who was called.
			return contract.StationView{}, false, nil
		}
		if claimant, found, err := d.Addressee(ctx, station.ClaimedBy, channel); err != nil || found {
			return claimant, found, err
		}
	}
	stations := make([]contract.StationView, 0, len(published))
	for _, station := range published {
		if centresOnly && !enroute(station.Role) {
			continue
		}
		stations = append(stations, enrouteView(station))
	}
	return pick(stations, channel)
}

func enroute(role contract.Role) bool {
	return role == contract.RoleCenter || role == contract.RoleOceanic
}

func enrouteView(station navdata.PublishedStation) contract.StationView {
	return contract.StationView{
		ID: station.ID(), Facility: station.Airport, Name: station.Name,
		Role: station.Role, FrequencyHz: station.FrequencyHz, Country: station.Country,
	}
}

// EnroutePosition looks up the exact position named in a transfer of
// communications, even when the aircraft has crossed its airspace boundary.
func (d *Directory) EnroutePosition(ctx context.Context, stationID string, channel contract.FrequencyHz) (contract.StationView, bool, error) {
	published, ok := d.published.(interface {
		EnroutePosition(context.Context, string, contract.FrequencyHz) (navdata.PublishedStation, bool, error)
	})
	if !ok || stationID == "" || channel == 0 {
		return contract.StationView{}, false, nil
	}
	station, found, err := published.EnroutePosition(ctx, stationID, channel)
	return enrouteView(station), found, err
}

// boundaryLead is how far along its track a call is matched to a centre the
// aircraft is not in yet, or has just left: the same minute, and the minute
// after it, that a centre looks ahead to hand an aircraft over.
var boundaryLead = []time.Duration{time.Minute, 2 * time.Minute}

// centreNearby is the centre whose boundary the aircraft is within a couple of
// minutes of, when that centre works the channel it called.
//
// A transfer of communications is completed before the aircraft enters the
// receiving controller's airspace (FAA JO 7110.65 5-4-5), and every handoff
// here is issued that way. So the pilot's check-in comes from the last centre's
// sky. Matched only against the sky the aircraft was in, it reached nobody:
// Edmonton handed AC21 to Vancouver Centre on 120.675 a minute short of the
// line, "Vancouver Centre, AC21 with you" was keyed up at 115.12 west with the
// boundary at 115.15, and the call was dropped as a channel nobody staffs. The
// two before it were answered only because the pilot happened to call after
// crossing. Behind is asked too, for the readback to the centre just left.
func (d *Directory) centreNearby(ctx context.Context, channel contract.FrequencyHz, ownship contract.AircraftState) (contract.StationView, bool, error) {
	if ownship.GroundspeedKts <= 0 {
		return contract.StationView{}, false, nil
	}
	for _, direction := range []float64{1, -1} {
		for _, lead := range boundaryLead {
			miles := direction * ownship.GroundspeedKts * lead.Hours()
			latitude, longitude := alongTrack(ownship, miles)
			station, found, err := d.enrouteAt(ctx, channel, latitude, longitude, ownship.AltitudeFtMSL, true)
			if err != nil || found {
				return station, found, err
			}
		}
	}
	return contract.StationView{}, false, nil
}

// alongTrack is where the aircraft will be after flying this many miles on its
// present heading; negative miles are where it was.
func alongTrack(ownship contract.AircraftState, miles float64) (float64, float64) {
	radians := ownship.HeadingDeg * math.Pi / 180
	latitude := ownship.LatitudeDeg + miles*math.Cos(radians)/60
	longitude := ownship.LongitudeDeg + miles*math.Sin(radians)/
		(60*math.Cos(ownship.LatitudeDeg*math.Pi/180))
	return latitude, longitude
}

// Controller is the position that owns the sky at a point.
//
// The dataset answers with the smallest volume containing it, because airspace
// nests: a terminal area sits inside a centre's, and an aircraft inside both is
// worked by the terminal controller. A centre whose fields publish its channels
// answers with the sector working the point.
func (d *Directory) Controller(ctx context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
	if d.owner == nil {
		return contract.StationView{}, false, nil
	}
	facility, found, err := d.owner.ControllingFacility(ctx, latitude, longitude, altitudeFt)
	if err != nil || !found || len(facility.Frequencies) == 0 {
		return contract.StationView{}, false, err
	}
	// The facility's own channel rather than the first line of its list.
	//
	// A centre is published as a flat list of channels with no names and no
	// sector geometry, and Toronto's is twenty-eight long. The first of them is
	// 119.700, which Hamilton — thirty-three miles away and inside CZYZ —
	// publishes as "Toronto Terminal APP". An aircraft was handed to "Toronto
	// Center one one niner point seven" and the pilot asked whose frequency
	// that was.
	//
	// `Channel` skips the ones a field inside this facility's airspace
	// publishes as somebody else's position, and falls back to the first
	// published where the names say nothing either way. Where the centre's
	// fields publish their own centre frequency, the sky near them is that
	// sector's (navdata sector.go), and the position at the point is the one
	// working it.
	return positionAt(facility, latitude, longitude, altitudeFt), true, nil
}

// positionAt is the facility's position working a point: a centre's sector
// there, or the facility itself on its own channel.
func positionAt(facility navdata.Facility, latitude, longitude, altitudeFt float64) contract.StationView {
	id, channel := facility.PositionAt(latitude, longitude, altitudeFt)
	return contract.StationView{
		ID: id, Facility: facility.FacilityID, Name: facility.Name,
		Role: facility.Role, FrequencyHz: channel, Country: facility.Country,
	}
}

// Covering is every position whose published airspace contains a point,
// smallest first, each named the way Controller names the first of them.
func (d *Directory) Covering(ctx context.Context, latitude, longitude, altitudeFt float64) ([]contract.StationView, error) {
	if d.covering == nil {
		return nil, nil
	}
	facilities, err := d.covering.CoveringFacilities(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return nil, err
	}
	stations := make([]contract.StationView, 0, len(facilities))
	for _, facility := range facilities {
		if len(facility.Frequencies) == 0 {
			continue
		}
		stations = append(stations, positionAt(facility, latitude, longitude, altitudeFt))
	}
	return stations, nil
}
