package approach

import (
	"context"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// How long an approach clearance is true.
//
// One with a turn in it is true as long as the turn is (lifeOf). One with no turn is
// true while the aircraft can still fly the approach from where it is: heard later, it
// sends an aircraft down a final it is already past, or thousands of feet above. So it
// carries that moment too (Transmission.StaleAt), whether it was decided from the radar
// or answers a pilot. One dropped was never given, and the next report clears the
// aircraft again or brings it round.

const (
	// clearanceLook is how far ahead the aircraft is looked at. Beyond it, where it will
	// be is not known, nor who else is on the final.
	clearanceLook = 2 * time.Minute
	// clearanceStep is how finely.
	clearanceStep = 5 * time.Second
)

// clearanceStands gives a transmission that clears an aircraft for an approach, and has
// no life of its own, the moment it can no longer be flown. A clearance said again after
// one that was dropped takes its place in line.
func (m *Module) clearanceStands(ctx context.Context, state State, input contract.Input, outcome contract.Outcome) (contract.Outcome, error) {
	if outcome.Transmission == nil || !outcome.Transmission.StaleAt.IsZero() {
		return outcome, nil
	}
	for _, event := range outcome.Events {
		if event.Kind != eventApproachCleared {
			continue
		}
		payload, err := contract.DecodeEvent[approachCleared](contract.RoleApproach, event)
		if err != nil {
			return contract.Outcome{}, err
		}
		if life := m.clearanceLife(ctx, input, payload.Clearance); life > 0 {
			outcome.Transmission.StaleAt = input.Since().Add(max(life, turnedOnFor))
		}
		if outcome.Transmission.OwedSince.IsZero() {
			outcome.Transmission.OwedSince = state.OwedSince
		}
	}
	return outcome, nil
}

// clearanceLife is how long until the aircraft, flying on as it is, can no longer fly the
// clearance; zero where that cannot be told, or where it already cannot and was cleared
// all the same.
func (m *Module) clearanceLife(ctx context.Context, input contract.Input, clearance Clearance) time.Duration {
	ownship := input.World.Ownship
	if clearance.HeadingDeg != 0 {
		return turnedOnFor
	}
	here := ownship.Position()
	if !here.Usable() || ownship.GroundspeedKts <= 0 {
		return 0
	}
	if clearance.From != "" {
		if m.fixes == nil {
			return 0
		}
		fix, found, err := m.fixes.Fix(ctx, clearance.From, here.LatitudeDeg, here.LongitudeDeg)
		if err != nil || !found {
			return 0
		}
		return time.Duration(here.DistanceNM(fix.Position()) / ownship.GroundspeedKts * float64(time.Hour))
	}
	procedure, runway, expecting := m.expectedApproach(ctx, input, clearance.Runway)
	if !expecting {
		runway = clearance.Runway
	}
	if curvedFinal(procedure) {
		procedure = contract.Procedure{}
	}
	f, drawn := m.finalFor(ctx, input, runway, procedure)
	if !drawn || f.pastJoining(ownship) {
		return 0
	}
	for after := clearanceStep; after < clearanceLook; after += clearanceStep {
		later := ownship
		at := ownship.Ahead(after)
		later.LatitudeDeg, later.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
		if f.pastJoining(later) {
			return after
		}
	}
	return clearanceLook
}
