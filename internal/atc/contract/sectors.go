package contract

import "context"

// Sectors answers which of a role's published positions works an aircraft at a
// place.
//
// A large field splits one role across several positions and publishes the
// split in the names: Toronto works Ground South on 121.900, Ground North on
// 121.650 and Ground Center on 119.100. `Stations` returns all three and has no
// way to say which one an aeroplane on the south apron belongs to, so a
// controller naming a channel had a choice between silence and a coin toss.
// This is the third answer, and the only one a pilot can act on.
//
// It is a fact about the facility, in the shape `Airspace` and `Configuration`
// already have: the published data says it, the console reads it, and no
// controller has an opinion about it. What a role does with the answer — which
// position it names, in which sentence, to which pilot — stays the role's.
//
// The split is read from the published names rather than from geometry nobody
// publishes, which means it is read by a language model and means it can fail.
// A facility whose names carry no sector, a name the model cannot place, a
// provider that is down: all of them answer `false`, and a role falls back to
// the channel it would have named anyway. Nothing here is ever the difference
// between a clearance and no clearance.
type Sectors interface {
	// Working reports the position that works this aircraft, where the field
	// publishes several for the role and the aircraft can be placed among
	// them.
	Working(ctx context.Context, facility string, role Role, at AircraftState) (StationView, bool, error)
}

// SectorsFunc adapts a function, for tests and small compositions.
type SectorsFunc func(context.Context, string, Role, AircraftState) (StationView, bool, error)

func (f SectorsFunc) Working(ctx context.Context, facility string, role Role, at AircraftState) (StationView, bool, error) {
	return f(ctx, facility, role, at)
}

// WorkingPosition is the position the field's own published split puts an
// aircraft with, and false where nothing published distinguishes one or the
// port is absent.
func WorkingPosition(ctx context.Context, sectors Sectors, facility string, role Role, at AircraftState) (StationView, bool) {
	if sectors == nil {
		return StationView{}, false
	}
	station, found, err := sectors.Working(ctx, facility, role, at)
	if err != nil || !found || station.FrequencyHz == 0 {
		return StationView{}, false
	}
	return station, true
}
