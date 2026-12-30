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
// A Ground position is placed by the area it works, which is published for
// some fields and derived from the runways for the rest. For any other role
// the split is read from the published names by a language model, because no
// geometry for it is published, so it can fail. Where nothing published tells
// the open positions apart, the answer is the one whose channel is quietest. It
// is false where no load is kept to say so, and the role falls back to the
// channel it would have named anyway. A clearance never depends on it.
//
// An arrival's first handoff to Approach may go to a quieter position than its
// arrival gate's, and a departure's to a quieter one than its clearance named
// (docs/development/routing-and-delivery.md).
type Sectors interface {
	// Working reports the position that works this aircraft, where the field
	// publishes several for the role and the aircraft can be placed among
	// them.
	Working(ctx context.Context, query SectorQuery) (StationView, bool, error)
}

// SectorQuery is which aircraft is asked about, and for what.
type SectorQuery struct {
	// Flight is the aircraft's flight ID. One already told a position is
	// answered with that position, so the answer never moves under it.
	Flight   string
	Facility string
	Role     Role
	At       AircraftState
	// Handoff is the aircraft being handed to the role now, by a radar
	// controller to Approach or by Tower to Departure: the one time how busy
	// the channels are may choose between them. A question about a frequency
	// leaves it false.
	Handoff bool
	// Cleared is the departure frequency the aircraft's clearance named. It is
	// where a handoff to Departure goes unless that channel is far busier than
	// another.
	Cleared FrequencyHz
	// GoAround is Tower sending an arrival that did not land back to Approach,
	// which goes to the position that last worked it. A departure sent to
	// Approach leaves it false.
	GoAround bool
}

// SectorsFunc adapts a function, for tests and small compositions.
type SectorsFunc func(context.Context, SectorQuery) (StationView, bool, error)

func (f SectorsFunc) Working(ctx context.Context, query SectorQuery) (StationView, bool, error) {
	return f(ctx, query)
}

// WorkingPosition is the position the field's own published split puts an
// aircraft with, and false where nothing published distinguishes one or the
// port is absent.
func WorkingPosition(ctx context.Context, sectors Sectors, query SectorQuery) (StationView, bool) {
	if sectors == nil {
		return StationView{}, false
	}
	station, found, err := sectors.Working(ctx, query)
	if err != nil || !found || station.FrequencyHz == 0 {
		return StationView{}, false
	}
	return station, true
}
