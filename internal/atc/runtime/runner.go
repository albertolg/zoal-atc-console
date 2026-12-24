package runtime

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Result is a committed controller outcome. Callers may publish its effects
// only when Duplicate is false.
type Result struct {
	contract.Outcome
	StateVersion     uint64
	Duplicate        bool
	CommittedOutcome contract.Outcome
	// DecidedAt is when the outcome was decided, the first time.
	DecidedAt time.Time
}

// DeliverableOutcome returns the newly committed outcome, or the exact durable
// outbox outcome when this execution recovered an already-committed input.
// Transport consumers must deduplicate effects by their stable event IDs.
func (r *Result) DeliverableOutcome() contract.Outcome {
	if r.Duplicate {
		return r.CommittedOutcome
	}
	return r.Outcome
}

// RunnerConfig is what a runner may be given beside its store.
type RunnerConfig struct {
	// Positional are the roles that keep memory per position rather than per
	// role (docs/architecture/positions.md).
	Positional []contract.Role
	// Telephony is the published operator names the roles say callsigns with.
	Telephony contract.Telephony
}

// Runner provides the identical state/idempotency boundary for every role.
type Runner struct {
	store StateStore
	// positional are the roles that keep memory per position rather than per
	// role (docs/architecture/positions.md). Switched over one role at a time.
	positional map[contract.Role]bool
	// telephony is how an operator's callsign is said, so a transmission that
	// names the aircraft the way a controller says it — "Delta one forty-one"
	// for DAL141 — is recognised as naming it.
	telephony contract.Telephony
}

func NewRunner(store StateStore, cfg RunnerConfig) *Runner {
	r := &Runner{store: store, telephony: cfg.Telephony}
	if len(cfg.Positional) > 0 {
		r.positional = map[contract.Role]bool{}
		for _, role := range cfg.Positional {
			r.positional[role] = true
		}
	}
	return r
}

// Positional reports a role that keeps memory per position.
func (r *Runner) Positional(role contract.Role) bool { return r != nil && r.positional[role] }

// Positions is every position of a role holding a record of a flight, where
// the store can say.
func (r *Runner) Positions(ctx context.Context, flightID string, role contract.Role) ([]string, error) {
	index, ok := r.store.(PositionIndex)
	if !ok {
		return nil, nil
	}
	return index.Positions(ctx, flightID, role)
}

func (r *Runner) Execute(ctx context.Context, module contract.Module, input contract.Input) (Result, error) {
	if r == nil || r.store == nil {
		return Result{}, fmt.Errorf("atc runtime: state store is required")
	}
	if module == nil {
		return Result{}, fmt.Errorf("atc runtime: controller module is required")
	}
	definition := module.Definition()
	if err := definition.Validate(); err != nil {
		return Result{}, err
	}
	if err := input.Validate(); err != nil {
		return Result{}, err
	}
	if input.Station.Role != definition.Role {
		return Result{}, fmt.Errorf("atc runtime: input assigned to %s, module is %s", input.Station.Role, definition.Role)
	}
	if !definition.Supports(input.Kind) {
		return Result{}, fmt.Errorf("atc runtime: %s controller does not subscribe to %s", definition.Role, input.Kind)
	}

	ref := StateRef{FlightID: input.Flight.ID, Role: definition.Role}
	if r.positional[definition.Role] {
		// This position's own memory. An input naming no position is the
		// role-wide record, which a positional role only still has from
		// before it was switched over.
		ref.Station = input.Station.ID
	}
	// Check the durable inbox/outbox before invoking policy. This matters once a
	// role calls an LLM: an acknowledged-but-replayed event must not repeat model
	// work merely to discover at commit time that the outcome already exists.
	prior, found, err := r.store.LoadTurn(ctx, ref, input.EventID)
	if err != nil {
		return Result{}, err
	}
	if found {
		return Result{
			StateVersion: prior.StateVersion, Duplicate: true,
			CommittedOutcome: prior.Outcome, DecidedAt: prior.DecidedAt,
		}, nil
	}
	snapshot, err := r.store.Load(ctx, ref)
	if err != nil {
		return Result{}, err
	}
	if snapshot.Version == 0 {
		snapshot.Body = append(json.RawMessage(nil), module.InitialState()...)
	}
	if !json.Valid(snapshot.Body) {
		return Result{}, fmt.Errorf("atc runtime: %s initial/private state is invalid JSON", definition.Role)
	}

	// A deadline is compared with the turns the role has worked since, not
	// with the mark it was set at alone: a turn that has landed and was not
	// the answer is the pilot having spoken, and the role should not wait a
	// further window to find that out.
	if input.Timer != nil && snapshot.WorkedThrough > input.Timer.ArmedAtTurn {
		timer := *input.Timer
		timer.ArmedAtTurn = snapshot.WorkedThrough
		input.Timer = &timer
	}
	outcome, err := module.Handle(ctx, contract.Turn{
		Input: input, State: snapshot.Body, StateVersion: snapshot.Version,
	})
	if err != nil {
		return Result{}, fmt.Errorf("atc runtime: %s handle input %s: %w", definition.Role, input.EventID, err)
	}
	if err := outcome.Validate(definition.Role); err != nil {
		return Result{}, refused(err)
	}
	if err := addressed(input, outcome, r.telephony); err != nil {
		return Result{}, refused(err)
	}
	stampTurn(input, snapshot, &outcome)
	next, err := module.Reduce(snapshot.Body, outcome.Events)
	if err != nil {
		return Result{}, refused(fmt.Errorf("atc runtime: %s reduce input %s: %w", definition.Role, input.EventID, err))
	}
	if !json.Valid(next) {
		return Result{}, refused(fmt.Errorf("atc runtime: %s reducer returned invalid JSON", definition.Role))
	}

	// A turn that decided nothing does not consume a version. Both halves are
	// required: the reducer must have returned the state it was given, and the
	// outcome must have claimed no events. A controller that emits an event
	// which reduces to identical state has a bug in one of the two, and this is
	// not the place to paper over it.
	unchanged := len(outcome.Events) == 0 && bytes.Equal(next, snapshot.Body)
	version := snapshot.Version + 1
	if unchanged {
		version = snapshot.Version
	}
	committed := CommittedTurn{StateVersion: version, Outcome: outcome, DecidedAt: input.ReceivedAt}
	commit, err := r.store.Commit(ctx, CommitRequest{
		Ref: ref, EventID: input.EventID, Expected: snapshot.Version,
		Body: next, Turn: committed, Unchanged: unchanged,
		WorkedThrough: workedThrough(input),
	})
	if err != nil {
		return Result{}, err
	}
	switch commit.Status {
	case CommitDuplicate:
		return Result{
			StateVersion: commit.Turn.StateVersion, Duplicate: true,
			CommittedOutcome: commit.Turn.Outcome, DecidedAt: commit.Turn.DecidedAt,
		}, nil
	case CommitConflict:
		return Result{}, ErrStateConflict
	case CommitApplied:
		return Result{Outcome: outcome, StateVersion: commit.Turn.StateVersion, DecidedAt: committed.DecidedAt}, nil
	default:
		return Result{}, fmt.Errorf("atc runtime: unknown commit status %d", commit.Status)
	}
}

// ErrOutcomeRefused marks a decision the runtime will not commit: an outcome
// that fails its own validation, a transmission that names nobody, a reducer
// that cannot take the role's own events. Each is a fact about what the role
// decided from this input and this state, so deciding it again decides it
// again: the worker dead-letters the input and goes on, rather than failing
// the whole role and being handed the same input when it restarts. XFL550's
// check-in was refused 197 times that way and Center answered nobody.
var ErrOutcomeRefused = errors.New("atc runtime: outcome refused")

func refused(err error) error { return fmt.Errorf("%w: %w", ErrOutcomeRefused, err) }

// addressed refuses a transmission that does not name the aircraft it is for.
//
// A radio is a broadcast. Every pilot on the frequency hears every word, and
// the only thing that says who a clearance belongs to is the callsign in front
// of it — which is why real phraseology puts it there and why a controller who
// omits it has not issued a clearance, they have issued a hazard. With one
// pilot connected the omission is invisible; with two it is somebody taking a
// runway that was given to somebody else.
//
// Enforced here, once, rather than trusted to seven controllers. Each of them
// builds its own phraseology and any of them could forget; this is the
// framework's guarantee that none of them can.
//
// A flight the console has no callsign for is a different problem and not this
// one: the check applies only when a callsign is known, because refusing to
// speak to an aircraft whose simulator never told us its name would mute a
// pilot rather than protect one. That gap is real and belongs to whatever
// finally makes a callsign mandatory at the door.
func addressed(input contract.Input, outcome contract.Outcome, telephony contract.Telephony) error {
	callsign := strings.TrimSpace(input.Flight.Callsign)
	if callsign == "" || outcome.Transmission == nil {
		return nil
	}
	if said := outcome.Transmission; said.Category == contract.CategoryBroadcast {
		// Said to everybody on the frequency, so it names nobody (#1237).
		// That is safe only while it gives nobody anything to do.
		if said.RequiresReadback || len(said.Elements) > 0 {
			return fmt.Errorf("atc runtime: %s broadcast %s instructs, and names nobody: %q",
				said.Role, said.ID, said.Text)
		}
		return nil
	}
	if !strings.Contains(strings.ToUpper(outcome.Transmission.Text), strings.ToUpper(callsign)) &&
		!names(outcome.Transmission.Text, callsign, telephony) {
		return fmt.Errorf(
			"atc runtime: %s transmission %s does not name %s, and every pilot on the frequency will hear it: %q",
			outcome.Transmission.Role, outcome.Transmission.ID, callsign, outcome.Transmission.Text)
	}
	return nil
}

// stampTurn records on every timer a role sets how many of the pilot's turns
// the role had worked through at the moment it was set.
//
// It is here rather than in the roles because it is bookkeeping about the input
// and not a decision: seven controllers arming their own timers would each have
// to remember to copy the same number off the same field, and the one that
// forgot would have a reminder that fires at a pilot mid-sentence and no
// obvious reason why. What a role does with the number when the timer comes due
// is still entirely its own.
//
// Worked through, not captured. Into Miami Center re-armed a readback reminder
// in the second the pilot's readback was captured, stamped it with a count that
// already included that readback, and when the clock ran out again — the model
// took twenty seconds to judge and check it — the readback no longer counted as
// the pilot answering. "Verify readback" went out on top of the answer to the
// readback itself. A turn this role has not finished is still the pilot
// answering. A role that has never worked a turn from this pilot has nothing to
// measure from, and keeps the captured count it always had.
//
// A role that has filled it in itself is left alone, and a cancellation carries
// nothing because there is no deadline left to compare against.
func stampTurn(input contract.Input, snapshot Snapshot, outcome *contract.Outcome) {
	mark := input.Flight.TurnsCaptured
	switch {
	case input.Transcript != nil && input.Transcript.Ordinal > 0:
		mark = input.Transcript.Ordinal
	case snapshot.WorkedThrough > 0 && snapshot.WorkedThrough < mark:
		mark = snapshot.WorkedThrough
	}
	for index := range outcome.Timers {
		timer := &outcome.Timers[index]
		if timer.Cancel || timer.ArmedAtTurn != 0 {
			continue
		}
		timer.ArmedAtTurn = mark
	}
}

// workedThrough is the pilot's turn an input was, or zero where it was not one.
func workedThrough(input contract.Input) uint64 {
	if input.Transcript == nil {
		return 0
	}
	return input.Transcript.Ordinal
}

// standing is a role's state for a flight as it stands now, as a turn a module
// can read a projection from: its menu, its guidance or its plan. A flight the
// role has not worked is read from the module's initial state, at version zero.
func (r *Runner) standing(ctx context.Context, module contract.Module, input contract.Input) (contract.Turn, error) {
	ref := StateRef{FlightID: input.Flight.ID, Role: module.Definition().Role}
	if r.positional[ref.Role] {
		ref.Station = input.Station.ID
	}
	snapshot, err := r.store.Load(ctx, ref)
	if err != nil {
		return contract.Turn{}, err
	}
	if snapshot.Version == 0 {
		snapshot.Body = append(json.RawMessage(nil), module.InitialState()...)
	}
	return contract.Turn{Input: input, State: snapshot.Body, StateVersion: snapshot.Version}, nil
}
