package navdata

import (
	"context"
	"sort"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// PublishedStation is one controller position an airport publishes.
type PublishedStation struct {
	Airport string
	// Country is the state the position belongs to: its airport's, or its
	// facility's for a centre or oceanic area. Empty where nothing says.
	Country     string
	Role        contract.Role
	FrequencyHz contract.FrequencyHz
	// Name is what the position is called on the radio, and Label what the
	// source published, kept for tracing a name back to its row.
	Name    string
	Label   string
	Service Service
	// ClaimedBy is the airport that publishes this channel as one of its own
	// positions, when that is not this facility: Montreal Centre lists 118.9,
	// and CYUL publishes it as MONTREAL ARR.
	ClaimedBy string
	id        string
}

// ID is the station identifier an operator would recognise, spelled the way the
// hand-written file spelled them: CYOW_GND, CYOW_TWR.
func (p *PublishedStation) ID() string { return p.id }

// PublishedStations is every position an airport publishes a controller
// frequency for.
//
// This is what replaces a hand-written station file. What it cannot say is who
// is on duty: a published frequency is a fact about the airport, and staffing
// is a fact about the facility right now. The operator still says which of
// these are being worked.
func (d *Dataset) PublishedStations(ctx context.Context, icaos ...string) ([]PublishedStation, error) {
	index, err := d.loadIndex(ctx)
	if err != nil {
		return nil, err
	}
	wanted := map[string]bool{}
	for _, icao := range icaos {
		key := strings.ToUpper(strings.TrimSpace(icao))
		if current, renamed := index.former[key]; renamed {
			key = current
		}
		wanted[key] = true
	}
	var out []PublishedStation
	for _, airport := range index.Airports {
		if len(wanted) > 0 && !wanted[airport.ICAO] {
			continue
		}
		var published []PublishedStation
		for _, frequency := range airport.Frequencies {
			role, controlled := frequency.Service.Role()
			if !controlled {
				continue
			}
			name := frequency.Spoken
			if name == "" {
				// A dataset built before frequencies were named.
				name = frequency.Name
			}
			published = append(published, PublishedStation{
				Airport: airport.ICAO, Role: role, FrequencyHz: frequency.Hz,
				Name: name, Label: frequency.Name, Service: frequency.Service,
				Country: airport.Country,
			})
		}
		out = append(out, identify(approachWorksDepartures(published))...)
	}
	return out, nil
}

// approachWorksDepartures gives a field that publishes approach positions and
// no departure position a departure position on each approach channel.
//
// A radar approach control provides departure service as well (AIM 4-1-8;
// FAA JO 7110.65 Chapter 5), and many fields publish the facility only under
// the one name. LaGuardia lists 128.8 and 120.4, both "NEW YORK APP", and
// nothing as departure: on 24 October a clearance out of it named no departure
// frequency, and Tower had nobody to hand the departure to. New York TRACON
// works LaGuardia's departures on those channels as "New York Departure".
//
// The position is named as a departure, "NEW YORK DEP", because that is what a
// pilot is told to call. Which of the two roles answers a call on the shared
// channel is routing's question, and it is answered by the handoff that sent
// the aircraft there.
func approachWorksDepartures(published []PublishedStation) []PublishedStation {
	var approach []PublishedStation
	for _, station := range published {
		switch station.Role {
		case contract.RoleDeparture:
			return published
		case contract.RoleApproach:
			approach = append(approach, station)
		}
	}
	for _, station := range approach {
		station.Role = contract.RoleDeparture
		station.Service = ServiceDeparture
		station.Name = departureName(station.Name)
		published = append(published, station)
	}
	return published
}

// departureName is an approach position's name said as the departure
// position: "New York Approach" is "New York Departure", and a raw label's
// "NEW YORK APP" is "NEW YORK DEP". A name that does not say approach is given
// the word.
func departureName(name string) string {
	words := strings.Fields(name)
	for i := len(words) - 1; i >= 0; i-- {
		switch strings.ToUpper(strings.Trim(words[i], ".,/")) {
		case "APP", "APPR", "ARR":
			words[i] = "DEP"
			return strings.Join(words, " ")
		case "APPROACH", "ARRIVAL", "ARRIVALS", "TERMINAL", "DIRECTOR", "RADAR":
			words[i] = "Departure"
			return strings.Join(words, " ")
		}
	}
	if len(words) == 0 {
		return "Departure"
	}
	return strings.Join(append(words, "Departure"), " ")
}

// IdentifyStations gives every position a stable unique identifier. It is
// exported so a caller assembling stations by hand, in a test or a tool, gets
// the identifiers the dataset would have produced.
func IdentifyStations(stations []PublishedStation) []PublishedStation {
	return identify(stations)
}

// identify gives every position a stable unique identifier.
//
// One role can be published several times at one airport, and Toronto is the
// reason this cannot be ignored: it works three separate Ground positions on
// three frequencies. A directory that called them all CYYZ_GND could not tell
// routing which one a pilot reached, so the ones after the first are numbered
// in frequency order, which does not move when the file is reparsed.
func identify(stations []PublishedStation) []PublishedStation {
	// Grouped by airport as well as role. Numbering by role alone would make
	// Ottawa's only Ground position depend on how many Ground positions
	// Toronto publishes, and a station identifier that moves when an unrelated
	// airport is added is not an identifier.
	type position struct {
		airport string
		role    contract.Role
	}
	byRole := map[position][]int{}
	for i, station := range stations {
		key := position{station.Airport, station.Role}
		byRole[key] = append(byRole[key], i)
	}
	for key, indexes := range byRole {
		role := key.role
		sort.Slice(indexes, func(a, b int) bool {
			return stations[indexes[a]].FrequencyHz < stations[indexes[b]].FrequencyHz
		})
		for position, index := range indexes {
			stations[index].id = stations[index].Airport + "_" + strings.ToUpper(shortRole(role))
			if position > 0 {
				stations[index].id += "_" + strconv.Itoa(position+1)
			}
		}
	}
	return stations
}

func shortRole(role contract.Role) string {
	switch role {
	case contract.RoleDelivery:
		return "del"
	case contract.RoleGround:
		return "gnd"
	case contract.RoleTower:
		return "twr"
	case contract.RoleDeparture:
		return "dep"
	case contract.RoleApproach:
		return "app"
	case contract.RoleCenter:
		return "ctr"
	case contract.RoleOceanic:
		return "oca"
	default:
		return string(role)
	}
}

// EnrouteStations is every position published by a facility whose airspace
// contains this position. It is what an aircraft nowhere near an airport can
// call.
func (d *Dataset) EnrouteStations(ctx context.Context, latitude, longitude, altitudeFt float64) ([]PublishedStation, error) {
	covering, err := d.CoveringFacilities(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return nil, err
	}
	var out []PublishedStation
	for _, facility := range covering {
		for _, frequency := range facility.Frequencies {
			out = append(out, PublishedStation{
				Airport: facility.FacilityID, Role: facility.Role,
				FrequencyHz: frequency, Name: facility.Name, Country: facility.Country,
				ClaimedBy: facility.ClaimedBy[frequency],
				id:        facility.PositionID(frequency),
			})
		}
	}
	return out, nil
}

// EnroutePosition resolves the named center or oceanic controller on its
// published channel even after the aircraft crosses its facility boundary.
func (d *Dataset) EnroutePosition(ctx context.Context, stationID string, channel contract.FrequencyHz) (PublishedStation, bool, error) {
	nav, err := d.Navigation(ctx)
	if err != nil {
		return PublishedStation{}, false, err
	}
	for _, facility := range nav.Facilities {
		if (facility.Role != contract.RoleCenter && facility.Role != contract.RoleOceanic) ||
			!facility.Works(channel) || facility.PositionID(channel) != stationID || facility.ClaimedBy[channel] != "" {
			continue
		}
		return PublishedStation{
			Airport: facility.FacilityID, Role: facility.Role, FrequencyHz: channel,
			Name: facility.Name, Country: facility.Country, id: stationID,
		}, true, nil
	}
	return PublishedStation{}, false, nil
}
