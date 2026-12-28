package contract

import (
	"context"
	"iter"
	"math"
	"slices"
	"time"
)

// Looking for an encounter: with the traffic a level would meet, and on a
// position report with the traffic already near.
//
// Every number is the position's own, and what comes back is the encounter.
// Whether anything is said about it, and what, is the role's.

// InFlight reports an aircraft that is off the ground and whose place is known,
// which is one there is separation to look at for.
func (s *AircraftState) InFlight() bool {
	position := s.Position()
	return !s.OnGround && position.Usable()
}

// HeadedFor is the altitude an aircraft is going to: the level it was assigned
// where one is known, and otherwise where it is.
func (s *AircraftState) HeadedFor(assignedFt int, known bool) float64 {
	if known {
		return float64(assignedFt)
	}
	return s.AltitudeFtMSL
}

// LevelHorizon is how far ahead a level is checked.
type LevelHorizon struct {
	// Levelled is how long it is checked past the moment it is reached, and
	// Longest bounds the whole prediction.
	Levelled, Longest time.Duration
}

// To is how long a level is looked at ahead: until the aircraft reaches it, and
// a while beyond.
func (h *LevelHorizon) To(ownship AircraftState, levelFt int) time.Duration {
	reach := time.Duration(math.Abs(float64(levelFt)-ownship.AltitudeFtMSL)/assumedRateFpm*60) * time.Second
	return min(reach+h.Levelled, h.Longest)
}

// AtLevel is the first aircraft a level would lose separation with inside the
// horizon. One given another level counts at the level it is flying as well, until it is
// seen to leave it. The others are asked for only where the aircraft is in flight.
func (s *Separation) AtLevel(ctx context.Context, input Input, levelFt int, horizon LevelHorizon,
	others func(context.Context, Input) []OtherAircraft) (Encounter, bool) {

	ownship := input.World.Ownship
	if !ownship.InFlight() {
		return Encounter{}, false
	}
	around, ahead := others(ctx, input), horizon.To(ownship, levelFt)
	if found, lost := s.FirstOf(ownship, float64(levelFt), around, ahead); lost {
		return found, true
	}
	return s.FirstOf(ownship, float64(levelFt), notLeaving(around), ahead)
}

// EncounterOverAt is the altitude an encounter is measured against to be over.
//
// The encounter is over when the level the aircraft is owed is clear of the
// traffic. Measured against the resolution instead, an alert would end the
// moment it was given, and the aircraft would be sent back through the traffic.
// Where nothing is owed it is where the aircraft is going.
func EncounterOverAt(targetFt float64, owedFt int) float64 {
	if owedFt > 0 {
		return float64(owedFt)
	}
	return targetFt
}

// EncounterWatch is what a position looks for around an aircraft on a report.
type EncounterWatch struct {
	// Danger is unsafe proximity, which is what an alert is for (FAA JO 7110.65
	// 2-1-6).
	Danger Proximity
	// Minima is the separation it applies, and Within how close in time a
	// predicted loss of it has to be.
	Minima Separation
	Within time.Duration
}

// EncountersTold is the tracks this aircraft has already been worked about: All
// for any reason, and Urgent for unsafe proximity.
type EncountersTold struct {
	Urgent, All []string
}

// Due is each encounter there is something new to do about, in the order the
// others are listed, and whether it is urgent: unsafe proximity, rather than a
// loss to keep from happening.
//
// It is one of each per encounter: a loss already worked comes back only if it
// turns urgent, and an urgent one not at all. A loss this position keeps from
// happening through the other aircraft, which it is working too, is left out
// (OtherAircraft.WorkedInstead). One that another position is to keep from happening
// (OtherAircraft.TheirsFirst) is left to it until half of Within is left: if it is still
// coming then, that one could not be moved. A real alert is said to both.
func (w *EncounterWatch) Due(input Input, targetFt float64, others []OtherAircraft, told EncountersTold) iter.Seq2[Encounter, bool] {
	return func(yield func(Encounter, bool) bool) {
		for _, other := range others {
			found, urgent := w.Danger.With(input.World.Ownship, targetFt, other)
			if slices.Contains(told.Urgent, other.Track.ID) || (!urgent && slices.Contains(told.All, other.Track.ID)) {
				continue
			}
			if !urgent {
				var lost bool
				if found, lost = w.Minima.With(input.World.Ownship, targetFt, other, w.Within); !lost || other.WorkedInstead(input) ||
					(found.After > w.Within/2 && other.TheirsFirst(input)) {
					continue
				}
			}
			if !yield(found, urgent) {
				return
			}
		}
	}
}
