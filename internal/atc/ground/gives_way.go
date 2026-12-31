package ground

import (
	"context"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// A pilot told to give way at a junction stops short of it for whoever comes, and not only for
// the aircraft it was told of. Told to give way to that pilot, another stops there too, and
// neither has room to pass. So only one of two is told: the others go first.

// givesWay marks, beside a junction a flight holds, that its pilot was told to give way there.
// Flights share the mark, so it refuses nobody anything.
const givesWay = "gives way "

// givesWayMark is the mark for a taxi told to give way at a junction still ahead on this path.
func givesWayMark(input contract.Input, field *diagram, taxi TaxiInstruction, path []string) []contract.SurfaceZone {
	if taxi.Taxi == nil || taxi.Taxi.GiveWayAt == nil {
		return nil
	}
	return marksAt(input, field, path, *taxi.Taxi.GiveWayAt)
}

func marksAt(input contract.Input, field *diagram, path []string, at geo.Point) []contract.SurfaceZone {
	i := slices.IndexFunc(path, func(id string) bool {
		node, known := field.nodes[id]
		return known && node.Position() == at
	})
	if i < 0 {
		return nil
	}
	return []contract.SurfaceZone{{Facility: input.Station.Facility, FlightID: input.Flight.ID, Place: givesWay + "intersection:" + path[i],
		Movement: "taxi", Purpose: "taxi", Until: input.Since().Add(routeAuthority)}}
}

// markGivesWay marks where a new taxi gives way, and takes away the mark of the one it replaces.
func (m *Module) markGivesWay(ctx context.Context, input contract.Input, field *diagram, previous *TaxiInstruction, path []string, at *geo.Point) {
	if m.zones == nil {
		return
	}
	if previous != nil {
		for _, mark := range givesWayMark(input, field, *previous, previous.Path) {
			_ = m.zones.Release(ctx, mark.Facility, mark.FlightID, mark.Place)
		}
	}
	if at != nil {
		// Without the mark another may be told to give way there as well, as before.
		_, _ = m.zones.Reserve(ctx, marksAt(input, field, path, *at))
	}
}

// givesWayThere reports that the flight holding this junction was told to give way at it.
func (m *Module) givesWayThere(ctx context.Context, input contract.Input, junction contract.SurfaceZone) bool {
	held, err := m.zones.Held(ctx, input.Station.Facility, junction.FlightID)
	return err == nil && slices.ContainsFunc(held, func(zone contract.SurfaceZone) bool {
		return zone.Place == givesWay+junction.Place && zone.Until.After(input.Since())
	})
}
