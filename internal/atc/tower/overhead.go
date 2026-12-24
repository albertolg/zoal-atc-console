package tower

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The radar position over a field that has no Departure of its own.
//
// Most tower fields publish only a tower and a ground. Their departures are
// worked by whoever owns the sky above: the field's own approach control if it
// has one, and otherwise the centre, which is the departure controller there
// (FAA JO 7110.65 3-9-9 hands a departure to "the appropriate departure
// control", and NAV CANADA's MANOPS does the same to the ACC where no terminal
// unit exists). Out of Thunder Bay on 14 November Tower told AC4418 "contact
// Departure" with no frequency, because CYQT publishes no Departure; the pilot
// guessed at Winnipeg Center and was sent back to Tower three times.

// overhead is the radar position a departure goes to where the field publishes
// no Departure: its Approach, or the centre whose sky the aircraft is in.
func (m *Module) overhead(ctx context.Context, input contract.Input) (contract.StationView, bool) {
	if channel, _ := m.channelFor(ctx, input, contract.RoleApproach); channel != 0 {
		return contract.StationView{
			ID:   contract.StationOn(ctx, m.stations, input.Station.Facility, contract.RoleApproach, channel),
			Role: contract.RoleApproach, FrequencyHz: channel,
			Facility: input.Station.Facility,
		}, true
	}
	if m.covering == nil {
		return contract.StationView{}, false
	}
	own := input.World.Ownship
	covering, err := m.covering.Covering(ctx, own.LatitudeDeg, own.LongitudeDeg, own.AltitudeFtMSL)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, want := range []contract.Role{contract.RoleCenter, contract.RoleOceanic} {
		for _, station := range covering {
			if station.Role == want && station.FrequencyHz != 0 && station.ID != input.Station.ID {
				return station, true
			}
		}
	}
	return contract.StationView{}, false
}

// overheadName is what a pilot is told to contact: the position's published
// name with its role, "Winnipeg Center", or the role alone.
func overheadName(station contract.StationView) string {
	role := map[contract.Role]string{
		contract.RoleApproach: "Approach", contract.RoleCenter: "Center", contract.RoleOceanic: "Oceanic",
	}[station.Role]
	name := strings.TrimSpace(station.Name)
	if name == "" {
		return role
	}
	spoken := contract.TitleWords(name)
	lower := strings.ToLower(name)
	for _, word := range []string{"center", "centre", "approach", "terminal", "oceanic", "radio", "control"} {
		if strings.Contains(lower, word) {
			return spoken
		}
	}
	return spoken + " " + role
}

// hostOf is the radar position a field's own seat is worked from, where it is
// bound to a centre's channel rather than staffed at the field: "Winnipeg
// Center" rather than "Departure".
func (m *Module) hostOf(ctx context.Context, input contract.Input, stationID string) (contract.StationView, bool) {
	if m.stations == nil || stationID == "" {
		return contract.StationView{}, false
	}
	stations, err := m.stations.At(ctx, input.Station.Facility)
	if err != nil {
		return contract.StationView{}, false
	}
	for _, station := range stations {
		if station.ID == stationID && (station.CombinedWith == contract.RoleCenter || station.CombinedWith == contract.RoleOceanic) {
			return contract.StationView{Name: station.Name, Role: station.CombinedWith, FrequencyHz: station.FrequencyHz}, true
		}
	}
	return contract.StationView{}, false
}
