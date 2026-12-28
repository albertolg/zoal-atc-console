package contract

import (
	"context"
	"time"
)

// The other aircraft a position separates its own from, and the first of them
// it would come too close to.
//
// How near an aircraft has to be to be considered, the minimum and the horizon
// are each position's, and so is everything done about an encounter.

// OtherAircraft is a target and the level it is taken to be going to: the one a
// position assigned it, and otherwise where it is.
type OtherAircraft struct {
	Track    Track
	TargetFt float64
	// Station is the position that assigned the level, empty for none.
	Station string
	// LevelKnown is a level another position assigned it: where it is going,
	// rather than where it happens to be. A climbing aircraft with no known
	// level is projected as if it stopped where it is, which is a guess.
	LevelKnown bool
}

// OthersAirborne is every other airborne aircraft in the picture that the
// position considers near, with the level each has been assigned by whichever
// position gave it one.
//
// Every aircraft is a participant, a real pilot or one the console flies
// (docs/architecture/traffic.md).
func OthersAirborne(ctx context.Context, levels Levels, input Input, near func(Track) bool) []OtherAircraft {
	var out []OtherAircraft
	for _, track := range input.World.Tracks {
		if track.FlightID != "" && track.FlightID == input.Flight.ID {
			continue
		}
		position := track.Position()
		if track.OnGround || track.AltitudeFtMSL <= 0 || !position.Usable() || !near(track) {
			continue
		}
		other := OtherAircraft{Track: track, TargetFt: track.AltitudeFtMSL}
		if track.FlightID != "" && levels != nil {
			if assigned, found, err := levels.Assigned(ctx, track.FlightID); err == nil && found {
				other.TargetFt, other.Station = float64(assigned.AltitudeFt), assigned.Station
				other.LevelKnown = true
			}
		}
		out = append(out, other)
	}
	return out
}

// projected is the aircraft flown on along its own track to its level.
func (o *OtherAircraft) projected() Projected {
	return Projected{FromFt: o.Track.AltitudeFtMSL, TargetFt: o.TargetFt, Path: o.Track.Straight()}
}

// WorkedInstead reports a pair this position keeps apart through the other
// aircraft, which it is working too (WorkedThroughOther).
func (o *OtherAircraft) WorkedInstead(input Input) bool {
	return o.Station != "" && o.Station == input.Station.ID && o.Track.FlightID != "" &&
		WorkedThroughOther(input.Flight.ID, input.World.Ownship, o.Track)
}

// TheirsFirst reports a pair another position is to keep apart, by moving the aircraft
// it works: the same one of the two that WorkedThroughOther names. The levels recorded
// say who works it, and no position can see whether that one can be moved, so this is
// only a reason to wait.
func (o *OtherAircraft) TheirsFirst(input Input) bool {
	return o.Station != "" && o.Station != input.Station.ID && o.Track.FlightID != "" &&
		WorkedThroughOther(input.Flight.ID, input.World.Ownship, o.Track)
}

// Encounter is a predicted loss, and the aircraft it is with.
type Encounter struct {
	Other  OtherAircraft
	After  time.Duration
	Miles  float64
	FeetAt float64
}

// EncounterWith is a predicted loss as an encounter with an aircraft.
func (o *OtherAircraft) EncounterWith(loss Loss) Encounter {
	return Encounter{Other: *o, After: loss.After, Miles: loss.Miles, FeetAt: loss.FeetAt}
}

// With is LossWith for an aircraft and the level it was assigned.
func (s *Separation) With(ownship AircraftState, targetFt float64, other OtherAircraft, horizon time.Duration) (Encounter, bool) {
	loss, lost := s.LossWith(ownship, targetFt, other.Track, other.TargetFt, horizon)
	if !lost {
		return Encounter{}, false
	}
	return other.EncounterWith(loss), true
}

// FirstOf is the first aircraft listed that flying toward targetFt loses
// separation with inside the horizon.
func (s *Separation) FirstOf(ownship AircraftState, targetFt float64, others []OtherAircraft, horizon time.Duration) (Encounter, bool) {
	for _, other := range others {
		if found, lost := s.With(ownship, targetFt, other, horizon); lost {
			return found, true
		}
	}
	return Encounter{}, false
}

// With predicts this aircraft, flying straight toward targetFt, and another
// coming into unsafe proximity (Unsafe).
func (p *Proximity) With(ownship AircraftState, targetFt float64, other OtherAircraft) (Encounter, bool) {
	loss, found := p.Unsafe(
		Projected{FromFt: ownship.AltitudeFtMSL, TargetFt: targetFt, Path: ownship.Straight()}, other.projected())
	return other.EncounterWith(loss), found
}
