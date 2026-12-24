package runtime

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// ControllerGuidanceStream carries every position's surface guidance: the
// taxi route it has cleared an aircraft along, for the cockpit to light
// (#1041). One stream for every role, like the menu's, because its reader is
// one carrier and nothing about it is a role's work queue.
const ControllerGuidanceStream = "controller-guidance"

// GuidanceEvent is a position's guidance for one flight, as it stands after a
// turn or when the cockpit tuned it.
//
// Like a menu it is a projection and not an outcome: it commits nothing and is
// on no stream a controller or the activation carrier reads. An empty one is
// published too, because it is how lights a position lit before go out.
type GuidanceEvent struct {
	Role      contract.Role `json:"role"`
	FlightID  string        `json:"flight_id"`
	StationID string        `json:"station_id"`
	// StateVersion is the role's state the guidance was read from, so a
	// cockpit can tell newer guidance from older that arrived after it.
	StateVersion uint64            `json:"state_version"`
	Guidance     contract.Guidance `json:"guidance"`
	At           time.Time         `json:"at"`
}

// Guidance is the way a role has cleared a flight across the surface, read
// from its state as it stands now. A module that guides nothing answers false.
func (r *Runner) Guidance(ctx context.Context, module contract.Module, input contract.Input) (contract.Guidance, uint64, bool, error) {
	guides, ok := module.(contract.Guides)
	if !ok || r == nil || r.store == nil {
		return contract.Guidance{}, 0, false, nil
	}
	turn, err := r.standing(ctx, module, input)
	if err != nil {
		return contract.Guidance{}, 0, false, err
	}
	guidance, err := guides.Guidance(ctx, turn)
	if err != nil {
		return contract.Guidance{}, 0, false, fmt.Errorf("atc runtime: %s guidance: %w", module.Definition().Role, err)
	}
	if err := guidance.Validate(); err != nil {
		return contract.Guidance{}, 0, false, err
	}
	return guidance, turn.StateVersion, true, nil
}

// Guidance is the hosted role's guidance for an input.
func (h *Host) Guidance(ctx context.Context, input contract.Input) (contract.Guidance, uint64, bool, error) {
	module, ok := h.registry.Module(input.Station.Role)
	if !ok {
		return contract.Guidance{}, 0, false, fmt.Errorf("atc runtime: no %s controller is hosted here", input.Station.Role)
	}
	return h.runner.Guidance(ctx, module, input)
}

// GuidanceMarks remembers, for every console, the guidance each position
// last published for a flight.
//
// Ground's guidance was published after every turn, and a taxiing aircraft's
// position report is a turn every two seconds, so each replica sent the
// cockpit the same route about once a second for as long as it taxied
// (#1185). The cockpit ignored the repeats; the streams carried them anyway.
type GuidanceMarks interface {
	// Changed records fingerprint as the guidance published for the flight
	// at the position, and reports whether it differs from the one recorded
	// before. Check and record are one step, so two consoles deciding turns
	// of one flight publish a change once.
	Changed(ctx context.Context, flightID string, role contract.Role, stationID, fingerprint string) (bool, error)
	// Forget drops the record, so the next turn publishes whatever it reads.
	Forget(ctx context.Context, flightID string, role contract.Role, stationID string) error
}

// fingerprint is what the guidance says, without the state version it was
// read from: a turn that changed the state and not the route is no change.
func fingerprint(guidance contract.Guidance) (string, error) {
	body, err := json.Marshal(guidance)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(body)
	return hex.EncodeToString(sum[:]), nil
}

// publishGuidance sends the position's guidance as it stands after this
// input, when it is not what was last sent, or always when the cockpit asked
// (always). Best effort: lights that did not go out are replaced by the next
// change, and a mark that cannot be read publishes.
func (w *Worker) publishGuidance(ctx context.Context, envelope event.Envelope, input contract.Input, always bool) error {
	if input.Flight.ID == "" {
		return nil
	}
	guidance, version, guided, err := w.host.Guidance(ctx, input)
	if err != nil || !guided {
		return err
	}
	marks := w.config.Guidance
	if marks != nil {
		mark, err := fingerprint(guidance)
		if err != nil {
			return err
		}
		changed, err := marks.Changed(ctx, input.Flight.ID, input.Station.Role, input.Station.ID, mark)
		if err == nil && !changed && !always {
			return nil
		}
	}
	payload := GuidanceEvent{
		Role: input.Station.Role, FlightID: input.Flight.ID, StationID: input.Station.ID,
		StateVersion: version, Guidance: guidance, At: w.now(),
	}
	out, err := event.New(input.EventID+":guidance", event.TypeControllerGuidance, w.now(), payload)
	if err != nil {
		return err
	}
	out.FlightID = input.Flight.ID
	out.StationID = input.Station.ID
	out.Trace(envelope)
	if _, err = w.stream.Publish(ctx, ControllerGuidanceStream, out); err != nil && marks != nil {
		// Not sent, so not the last thing sent: the next turn tries again.
		_ = marks.Forget(ctx, input.Flight.ID, input.Station.Role, input.Station.ID)
	}
	return err
}
