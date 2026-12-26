package departure

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How long before the top of its climb an aircraft is handed to the centre.
//
// The centre's climb has to reach the pilot before the aircraft levels. Between
// the two are "contact", which waits its turn on this channel, the change of
// frequency, the check-in and the centre's answer. The wait differs from field
// to field and from minute to minute, so it is measured: it is taken to be what
// this position's last instruction to the aircraft took.

const (
	// afterContact is the rest of it: from the pilot hearing "contact" to hearing
	// the centre's climb. The recorded flights took 18 seconds at O'Hare and 16 at
	// Los Angeles (P66).
	afterContact = 20 * time.Second
	// longestLead bounds it. One slow call does not send an aircraft on from low
	// in the climb, and in the recorded flights a longer lead gained nothing.
	longestLead = 90 * time.Second
)

// levelsDuringHandoff reports an aircraft that, climbing as it is, would level at
// the top of its climb here before a handoff begun now was over. Without a rate
// of climb, or a call to measure the channel by, it is false.
func levelsDuringHandoff(state State, ownship contract.AircraftState, assignedFt int) bool {
	if state.CallTookSeconds <= 0 {
		return false
	}
	lead := min(time.Duration(state.CallTookSeconds)*time.Second+afterContact, longestLead)
	return float64(assignedFt)-ownship.AltitudeFtMSL <= ownship.VerticalSpeedFpm*lead.Minutes()
}

// nothingToSeparate reports an aircraft this position has finished with: nothing
// given for traffic or for the ground is in force, owed or unread, and flying on
// to its level and along it keeps it clear of everybody.
func (m *Module) nothingToSeparate(ctx context.Context, state State, input contract.Input, assignedFt int) bool {
	if climb := state.Climb; climb != nil && !climb.ReadBack {
		return false
	}
	if vector := state.Vector; vector != nil && (!vector.ReadBack || vector.Spacing != "") {
		return false
	}
	if state.WantedFt != 0 || state.VectorHeld || state.Speed != nil || state.TerrainAlert != nil ||
		len(state.AlertedTracks) > 0 || len(state.Separations) > 0 {
		return false
	}
	_, lost := m.conflict(ctx, input, assignedFt)
	return !lost
}

// callTook is how long an instruction that has just played took to reach the
// pilot since it was decided, in whole seconds, or zero for one not on record.
func callTook(state State, id string, now time.Time) int {
	var issued time.Time
	switch {
	case state.Climb != nil && state.Climb.ID == id:
		issued = state.Climb.Issued
	case state.Vector != nil && state.Vector.ID == id:
		issued = state.Vector.Issued
	case state.Speed != nil && state.Speed.ID == id:
		issued = state.Speed.Issued
	}
	if issued.IsZero() || now.Before(issued) {
		return 0
	}
	return int(now.Sub(issued).Seconds())
}

// releaseLevel leaves the level of an aircraft handed on standing in the shared
// record, as no position's.
//
// Of two aircraft one position works, only one is moved for the other
// (contract.OtherAircraft.WorkedInstead). This position no longer moves the one
// it has handed on, and the next has not got it yet, so until then the other is
// the one to move.
func (m *Module) releaseLevel(ctx context.Context, input contract.Input) {
	if m.levels == nil {
		return
	}
	standing, found, err := m.levels.Assigned(ctx, input.Flight.ID)
	if err != nil || !found || standing.Station != input.Station.ID {
		return
	}
	standing.Station = ""
	standing.At = input.Since()
	standing.Until = standing.At.Add(levelLifetime)
	_ = m.levels.Assign(ctx, standing)
}
