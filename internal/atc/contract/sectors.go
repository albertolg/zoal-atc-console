package contract

import "context"

// Sectors answers which of a role's published positions works an aircraft at a
// place.
//
// A large field splits one role across several positions and publishes the
// split in their names: Ground South, Ground North and Ground Center, each on
// its own channel. Stations returns all of them and cannot say which one works
// a given aircraft. This port can. What a role does with the answer stays the
// role's.
//
// The split is read from the published names by a language model, because no
// geometry for it is published, so it can fail. Where nothing published tells
// the open positions apart, the answer is the one whose channel is quietest. It
// is false where no load is kept to say so, and the role falls back to the
// channel it would have named anyway. A clearance never depends on it.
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
