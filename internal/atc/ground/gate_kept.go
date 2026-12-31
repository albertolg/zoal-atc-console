package ground

import (
	"context"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The gate an arrival is taxiing to stays its own until it is there. The hold is
// renewed on its position reports, on this frequency or on Tower's, and a gate
// somebody else has all the same is changed for another (docs/ground.md, G188).

const (
	// standRenewal is how long a gate hold goes before Ground takes it again. A
	// third of its life, so reports missed for a while never let it lapse.
	standRenewal = standHoldLife / 3
	// gateLookAgain is how long Ground waits before it looks for another gate
	// again, where the last look found none the aircraft could be sent to.
	gateLookAgain = 15 * time.Second
)

const (
	lostToHold   = "held"
	lostToParked = "parked"
)

// renewStand holds the gate of the taxi in force for longer once standRenewal has
// passed. It reports true where the gate is held for somebody else.
func (m *Module) renewStand(ctx context.Context, rec *recorder, state State, input contract.Input) bool {
	taxi := state.Taxi
	if m.stands == nil || taxi == nil || !taxi.Inbound || input.Station.Facility != state.Facility ||
		!input.World.Ownship.OnGround {
		return false
	}
	if strings.EqualFold(state.Stand, taxi.Destination) && input.Since().Sub(state.StandHeldAt) < standRenewal {
		return false
	}
	return !m.holdStand(ctx, rec, input, contract.SurfaceNode{Name: taxi.Destination})
}

// watchGate sends an arrival to another gate when somebody else has the one it is
// taxiing to, held (lost, from renewStand) or parked on: "Gate 21 is occupied, taxi to Gate 20". Where there is no other it can
// be sent to now, nothing is said, it keeps its taxi, and Ground looks again.
func (m *Module) watchGate(ctx context.Context, rec *recorder, field *diagram, state State, input contract.Input, lost bool) (contract.Outcome, bool, error) {
	taxi := state.Taxi
	why := ""
	switch {
	case lost:
		why = lostToHold
	case taxi.Inbound && parkedOn(field, field.nodes[taxi.DestinationNode], input):
		why = lostToParked
	}
	if why == "" || !routeWatchable(state, input) || input.Since().Sub(state.StandLostAt) < gateLookAgain {
		return contract.Outcome{}, false, nil
	}
	rec.Add(eventStandLost, standLost{Stand: taxi.Destination, Why: why, At: input.Since()})
	trial := &recorder{trial: true}
	outcome, err := m.taxiWith(ctx, trial, state, input, taxiTo(destinationSlot(*taxi)), nil)
	if err != nil {
		return contract.Outcome{}, true, err
	}
	if changed, issued := issuedIn(outcome); issued && changed.DestinationNode != taxi.DestinationNode {
		outcome.Events = append(slices.Clone(rec.Events), outcome.Events...)
		return outcome, true, nil
	}
	m.keepOnlyStand(ctx, rec, trial, input, taxi.Destination, why)
	return contract.Outcome{}, false, nil
}

// keepOnlyStand undoes what looking for another gate did to the holds: the gates it
// took go back, and the aircraft's own, where it was still its own, is held again.
func (m *Module) keepOnlyStand(ctx context.Context, rec, trial *recorder, input contract.Input, own, why string) {
	if m.stands == nil {
		return
	}
	for _, event := range trial.Events {
		if event.Kind != eventStandHeld {
			continue
		}
		held, err := contract.DecodeEvent[standHeld](contract.RoleGround, event)
		if err == nil && held.Issue == "" && !strings.EqualFold(held.Stand, own) {
			_ = m.stands.Release(ctx, input.Station.Facility, held.Stand, input.Flight.ID)
		}
	}
	if why == lostToParked {
		m.holdStand(ctx, rec, input, contract.SurfaceNode{Name: own})
	}
}

// parkedOn reports another aircraft standing on a stand. It is measured from the nose
// gear, which stands on the stand's point, and never further off than a stand is not
// given out for (standOccupied). One about to push counts: its push can be held for long.
func parkedOn(field *diagram, stand contract.SurfaceNode, input contract.Input) bool {
	if stand.Kind != contract.SurfaceParking {
		return false
	}
	at := stand.Position()
	return slices.ContainsFunc(input.World.Tracks, func(track contract.Track) bool {
		reach := min(standOccupiedMeters, onStandMeters+field.noseGearMeters(track.AircraftType))
		return track.FlightID != input.Flight.ID && track.Motion == contract.MotionStopped &&
			standingStill(track, input) && at.SurfaceMeters(track.Position()) <= reach
	})
}
