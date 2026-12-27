package exploration

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// presses is every call a menu lets the pilot make.
func presses(menu contract.Menu, questions bool, options int) []contract.MenuItem {
	var out []contract.MenuItem
	for _, item := range menu.Items {
		// "Say again" is never left out: it is how a pilot who did not hear
		// something gets it back, which is a way out of a state rather than a
		// question about it.
		if !questions && strings.HasPrefix(item.Key, contract.AskPrefix) {
			continue
		}
		if len(item.Options) == 0 {
			out = append(out, item)
			continue
		}
		choices := item.Options
		if options > 0 && len(choices) > options {
			// The likeliest first, and the least likely last: the two ends of
			// what the role ranks, which is where a choice is most different.
			kept := append([]contract.MenuItem{}, choices[:options-1]...)
			choices = append(kept, choices[len(choices)-1])
		}
		out = append(out, choices...)
	}
	return out
}

// normalPresses is what the console's own pilot would press: the readback
// owed, or else the call expected.
func normalPresses(menu contract.Menu) []contract.MenuItem {
	if item, ok := menu.Readback(); ok {
		return []contract.MenuItem{item}
	}
	if item, ok := menu.Expected(); ok {
		return []contract.MenuItem{item}
	}
	return nil
}

type runFunc func(station string, kind contract.InputKind, fill func(*contract.Input)) error

func (e *explorer) successors(ctx context.Context, b *bench, n *node) ([]*node, []Failure) {
	var out []*node
	var failures []Failure
	try := func(step Step, work func(*node, runFunc) error) {
		next, failure := e.apply(ctx, b, n, step, work)
		if failure != nil {
			failures = append(failures, *failure)
			return
		}
		out = append(out, next)
	}

	// What the cockpit says about the transmission it was sent comes back
	// within seconds, before the pilot does anything else.
	if len(n.deliveries) > 0 {
		d := n.deliveries[0]
		outcomes := []bool{true}
		if e.console.Failures {
			outcomes = append(outcomes, false)
		}
		for _, ok := range outcomes {
			try(Step{Event: fmt.Sprintf("delivered %s ok=%t", d.Station, ok)}, func(next *node, run runFunc) error {
				next.deliveries = next.deliveries[1:]
				next.clock = next.clock.Add(3 * time.Second)
				reason := ""
				if !ok {
					reason = "not_played"
				} else {
					for _, flag := range d.Unlearnt {
						delete(next.flags, flag)
					}
					for _, flag := range d.Flags {
						next.flags[flag] = true
					}
				}
				return run(d.Station, contract.InputDeliveryResult, func(input *contract.Input) {
					input.Delivery = &contract.DeliveryResult{TransmissionID: d.ID, Delivered: ok, Reason: reason}
				})
			})
		}
		return out, failures
	}

	// The earliest deadline. One already due fires before the pilot can do
	// anything else, the way the scheduler fires it on time; one not yet due
	// is a branch beside the pilot acting first.
	if len(n.timers) > 0 {
		first := 0
		for i, t := range n.timers {
			if t.Change.Deadline.Before(n.timers[first].Change.Deadline) {
				first = i
			}
		}
		t := n.timers[first]
		try(Step{Event: "timer " + t.Station + " " + t.Change.Kind}, func(next *node, run runFunc) error {
			next.timers = append(append([]timer{}, next.timers[:first]...), next.timers[first+1:]...)
			if t.Change.Deadline.After(next.clock) {
				next.clock = t.Change.Deadline
			}
			return run(t.Station, contract.InputTimerFired, func(input *contract.Input) {
				input.Timer = &contract.TimerEvent{ID: t.Change.ID, Kind: t.Change.Kind, ArmedAtTurn: t.Change.ArmedAtTurn}
			})
		})
		if !t.Change.Deadline.After(n.clock) {
			return out, failures
		}
	}

	// The aircraft reporting where it is, which it does every few seconds
	// whether or not it has gone anywhere, to every position that has worked
	// it: moving on to the next place, or still where it is.
	reported := func(next *node, run runFunc) error {
		for _, station := range sortedKeys(next.interested) {
			module := b.modules[e.stations[station].Role]
			moduleDefinition := module.Definition()
			if !moduleDefinition.Supports(contract.InputWorldChanged) {
				continue
			}
			if err := run(station, contract.InputWorldChanged, func(input *contract.Input) {
				input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
			}); err != nil {
				return err
			}
		}
		return nil
	}

	// The pilot pressing a button the tuned position offers.
	if menu, ok := e.menu(ctx, b, n); ok && n.tuned != "" {
		pressable := presses(menu, e.console.Questions, e.console.Options)
		if e.console.Normal {
			pressable = normalPresses(menu)
		}
		for _, item := range pressable {
			item := item
			if contains(e.console.Skip, item.Key) {
				continue
			}
			try(Step{Event: "press " + n.tuned + " " + item.Key}, func(next *node, run runFunc) error {
				next.turns++
				next.clock = next.clock.Add(10 * time.Second)
				// What the pilot says themselves they know whether or not the
				// answer plays: their own "going around" ends their landing.
				for _, flag := range e.console.Flags {
					if contains(flag.CancelledBy, item.Key) {
						delete(next.flags, flag.Name)
					}
					if flag.ReadBack && item.Readback && (flag.Station == "" || flag.Station == n.tuned) {
						next.flags[flag.Name] = true
					}
				}
				return run(n.tuned, contract.InputPilotTranscript, func(input *contract.Input) {
					input.Flight.TurnsCaptured = next.turns
					input.Transcript = &contract.Transcript{
						Text: item.Sentence, Confidence: 1, TurnID: input.EventID, Ordinal: next.turns,
						Selection: &contract.Selection{Key: item.Key},
					}
				})
			})
		}
		// Tuning the frequency the position gave, by the cockpit's one press.
		// The next report shows every position the new frequency, within moments.
		// One that never comes is a lost connection (docs/architecture/exploration.md).
		if menu.NextFrequencyHz != 0 && e.stationOn(menu.NextFrequencyHz) != n.tuned {
			to := e.stationOn(menu.NextFrequencyHz)
			label := to
			if label == "" {
				label = strconv.FormatUint(uint64(menu.NextFrequencyHz), 10)
			}
			try(Step{Event: "tune " + label}, func(next *node, run runFunc) error {
				next.tuned = to
				e.untold(next)
				next.clock = next.clock.Add(5 * time.Second)
				return reported(next, run)
			})
		}
	}
	// The console's own pilot tunes the frequency it was told to contact
	// because it heard it, whether or not the position still offers it.
	if e.console.Normal {
		for _, flag := range sortedKeys(n.flags) {
			hz, told := strings.CutPrefix(flag, contactFlag)
			if !told {
				continue
			}
			channel, _ := strconv.ParseUint(hz, 10, 64)
			to := e.stationOn(contract.FrequencyHz(channel))
			if to == "" || to == n.tuned {
				continue
			}
			flag := flag
			try(Step{Event: "tune " + to}, func(next *node, run runFunc) error {
				next.tuned = to
				delete(next.flags, flag)
				e.untold(next)
				next.clock = next.clock.Add(5 * time.Second)
				return reported(next, run)
			})
		}
	}

	// A position outside the console answering.
	for i, a := range n.awaiting {
		i, a := i, a
		for _, reply := range a.Replies {
			reply := reply
			try(Step{Event: "reply " + a.Effect.Kind + " " + reply.Label}, func(next *node, run runFunc) error {
				next.awaiting = append(append([]awaiting{}, next.awaiting[:i]...), next.awaiting[i+1:]...)
				next.clock = next.clock.Add(2 * time.Second)
				event := reply.Event
				return run(a.From, contract.InputCoordination, func(input *contract.Input) {
					input.Coordination = &event
				})
			})
		}
	}

	// Only one in a row. A second report from the same place with nothing
	// between them tells every position what the first did and only ages the
	// clock, and a deadline that ageing would reach comes due as a timer.
	if len(n.interested) > 0 && n.idle == 0 {
		try(Step{Event: "report " + n.place}, func(next *node, run runFunc) error {
			next.clock = next.clock.Add(30 * time.Second)
			next.idle = n.idle + 1
			return reported(next, run)
		})
	}
	for _, move := range e.console.Places[n.place].Next {
		move := move
		if !allSet(n.flags, move.Needs) {
			continue
		}
		try(Step{Event: "move " + move.To}, func(next *node, run runFunc) error {
			next.place = move.To
			next.clock = next.clock.Add(30 * time.Second)
			return reported(next, run)
		})
	}
	return out, failures
}

func allSet(flags map[string]bool, needs []string) bool {
	for _, need := range needs {
		if !flags[need] {
			return false
		}
	}
	return true
}

func sortedKeys(set map[string]bool) []string {
	keys := make([]string, 0, len(set))
	for key := range set {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func (e *explorer) stationOn(frequency contract.FrequencyHz) string {
	return e.byFreq[frequency]
}

// store is a runner's state store holding exactly this node's memories.
func (e *explorer) store(ctx context.Context, n *node) (*atcruntime.MemoryStateStore, *atcruntime.Runner) {
	store := atcruntime.NewMemoryStateStore()
	for station, memory := range n.roles {
		ref := atcruntime.StateRef{FlightID: e.console.Flight.ID, Role: e.stations[station].Role, Station: station}
		// One version, whatever the role had reached: a version orders commits
		// against each other and decides nothing, and replaying every one of
		// them made each step cost the length of the path to it.
		if memory.Version > 0 {
			_, _ = store.Commit(ctx, atcruntime.CommitRequest{
				Ref: ref, EventID: "seed", Body: memory.Body, WorkedThrough: memory.Worked,
			})
		}
		if memory.Version == 0 && memory.Worked > 0 {
			_, _ = store.Commit(ctx, atcruntime.CommitRequest{
				Ref: ref, EventID: "seed-worked", Body: memory.Body, Unchanged: true, WorkedThrough: memory.Worked,
			})
		}
	}
	return store, atcruntime.NewRunner(store, atcruntime.RunnerConfig{
		Positional: contract.Roles, Telephony: e.console.Telephony,
	})
}

func (e *explorer) input(n *node, station string, kind contract.InputKind) contract.Input {
	n.seq++
	flight := e.console.Flight
	flight.TurnsCaptured = n.turns
	if tuned, ok := e.stations[n.tuned]; ok {
		flight.ActiveFrequencyHz = tuned.FrequencyHz
	} else {
		flight.ActiveFrequencyHz = 0
	}
	world := e.console.Places[n.place].World
	world.ObservedAt = n.clock
	if e.console.Squawks && n.flags[squawkFlag] {
		var shared sharedData
		_ = json.Unmarshal(n.shared, &shared)
		if code, err := strconv.Atoi(shared.Codes[e.console.Flight.ID]); err == nil {
			world.Ownship.SquawkCode = code
		}
	}
	return contract.Input{
		EventID: "EV." + strconv.FormatUint(n.seq, 10), Kind: kind,
		OccurredAt: n.clock, ReceivedAt: n.clock,
		Flight: flight, Station: e.stations[station], World: world,
	}
}

func (e *explorer) menu(ctx context.Context, b *bench, n *node) (contract.Menu, bool) {
	if n.tuned == "" {
		return contract.Menu{}, false
	}
	if n.drawn {
		return n.drawnMenu, n.drawnOK
	}
	defer func() { n.drawn = true }()
	b.shared.restore(n.shared)
	_, runner := e.store(ctx, n)
	probe := *n
	input := e.input(&probe, n.tuned, contract.InputMenuWanted)
	input.MenuWanted = &contract.MenuWanted{}
	menu, _, ok, err := runner.Menu(ctx, b.modules[e.stations[n.tuned].Role], input)
	if err != nil || !ok {
		return contract.Menu{}, false
	}
	n.drawnMenu, n.drawnOK = menu, true
	return menu, true
}

// apply runs one event against a copy of a state, carrying every coordination
// to the positions inside the console at once, the way the carrier does in
// milliseconds.
func (e *explorer) apply(ctx context.Context, b *bench, n *node, step Step, work func(*node, runFunc) error) (next *node, failure *Failure) {
	next = e.clone(n)
	next.step = step
	next.idle = 0
	b.shared.restore(n.shared)
	store, runner := e.store(ctx, n)
	defer func() {
		if recovered := recover(); recovered != nil {
			failure = &Failure{Error: fmt.Sprintf("panic: %v", recovered), Trace: e.failureTrace(n, next.step)}
			next = nil
		}
	}()

	type queued struct {
		station string
		event   contract.CoordinationEvent
	}
	var carry []queued
	var run runFunc
	run = func(station string, kind contract.InputKind, fill func(*contract.Input)) error {
		view, ok := e.stations[station]
		if !ok {
			return fmt.Errorf("exploration: no position %q", station)
		}
		module := b.modules[view.Role]
		moduleDefinition := module.Definition()
		if !moduleDefinition.Supports(kind) {
			return nil
		}
		input := e.input(next, station, kind)
		fill(&input)
		e.mu.Lock()
		e.reached[station] = true
		e.mu.Unlock()
		result, err := runner.Execute(ctx, module, input)
		if err != nil {
			return err
		}
		next.interested[station] = true
		if tx := result.Outcome.Transmission; tx != nil {
			if err := scenario.ElementsSaid(tx.Text, tx.Elements); err != nil {
				return fmt.Errorf("%s: %w", station, err)
			}
		}
		e.record(next, station, result.Outcome)
		// The conversation record, written from what was committed.
		exchange := contract.Exchange{By: view.Role, At: input.OccurredAt}
		if input.Transcript != nil {
			exchange.TurnID, exchange.Pilot = input.Transcript.TurnID, input.Transcript.Text
		}
		if tx := result.Outcome.Transmission; tx != nil {
			exchange.Controller = tx.Text
		}
		if exchange.Pilot != "" || exchange.Controller != "" {
			b.shared.said(e.console.Flight.ID, exchange)
		}
		for _, effect := range result.Outcome.Coordination {
			event := contract.CoordinationEvent{
				Kind: effect.Kind, From: effect.From, To: effect.To, Payload: effect.Payload,
				FromStation: station, Offer: effect.Offer,
			}
			target := effect.StationID
			if _, inside := e.stations[target]; !inside {
				target = e.byRole[effect.To]
				if effect.StationID != "" && !strings.EqualFold(effect.StationID, target) {
					// Addressed by name to a position the console does not staff.
					target = ""
				}
			}
			if target != "" {
				carry = append(carry, queued{target, event})
				continue
			}
			replies := e.replies(effect, station)
			if len(replies) > 0 {
				next.awaiting = append(next.awaiting, awaiting{From: station, Effect: effect, Replies: replies})
			}
		}
		return nil
	}
	if err := work(next, run); err != nil {
		return nil, &Failure{Error: err.Error(), Trace: e.failureTrace(n, next.step)}
	}
	for hops := 0; len(carry) > 0; hops++ {
		if hops > 50 {
			return nil, &Failure{Error: "coordination did not settle in 50 hops", Trace: e.failureTrace(n, next.step)}
		}
		item := carry[0]
		carry = carry[1:]
		next.step.Said = append(next.step.Said, "["+item.event.Kind+" → "+item.station+"]")
		event := item.event
		if err := run(item.station, contract.InputCoordination, func(input *contract.Input) {
			input.Coordination = &event
		}); err != nil {
			return nil, &Failure{Error: err.Error(), Trace: e.failureTrace(n, next.step)}
		}
	}
	for station, view := range e.stations {
		ref := atcruntime.StateRef{FlightID: e.console.Flight.ID, Role: view.Role, Station: station}
		snapshot, err := store.Load(ctx, ref)
		if err != nil {
			return nil, &Failure{Error: err.Error(), Trace: e.failureTrace(n, next.step)}
		}
		if snapshot.Version == 0 && snapshot.WorkedThrough == 0 {
			continue
		}
		next.roles[station] = memory{Body: snapshot.Body, Version: snapshot.Version, Worked: snapshot.WorkedThrough}
	}
	next.shared = b.shared.snapshot()
	if _, err := e.menuChecked(ctx, b, next); err != nil {
		return nil, &Failure{Error: err.Error(), Trace: e.failureTrace(n, next.step)}
	}
	return next, nil
}

// menuChecked draws the tuned position's menu and fails on a menu the cockpit
// could not draw.
func (e *explorer) menuChecked(ctx context.Context, b *bench, n *node) (contract.Menu, error) {
	if n.tuned == "" {
		return contract.Menu{}, nil
	}
	b.shared.restore(n.shared)
	_, runner := e.store(ctx, n)
	probe := *n
	input := e.input(&probe, n.tuned, contract.InputMenuWanted)
	input.MenuWanted = &contract.MenuWanted{}
	menu, _, ok, err := runner.Menu(ctx, b.modules[e.stations[n.tuned].Role], input)
	if err == nil {
		n.drawn, n.drawnOK, n.drawnMenu = true, ok, menu
	}
	return menu, err
}

func (e *explorer) replies(effect contract.CoordinationEffect, from string) []Reply {
	if e.console.Answer != nil {
		return e.console.Answer(effect)
	}
	if effect.Kind != contract.CoordinationHandoffOffer {
		return nil
	}
	offer := contract.CoordinationEvent{
		Kind: effect.Kind, From: effect.From, To: effect.To, FromStation: from, Offer: effect.Offer,
	}
	var out []Reply
	for _, accepted := range []bool{true, false} {
		answer := contract.AnswerHandoff(offer, effect.To, effect.StationID, accepted, "explore")
		label := "refused"
		if accepted {
			label = "accepted"
		}
		out = append(out, Reply{Label: label, Event: contract.CoordinationEvent{
			Kind: answer.Kind, From: answer.From, To: answer.To, Payload: answer.Payload,
			FromStation: effect.StationID, Offer: answer.Offer,
		}})
	}
	return out
}

// record takes one committed outcome's effects into the state.
func (e *explorer) record(n *node, station string, outcome contract.Outcome) {
	for _, change := range outcome.Timers {
		kept := n.timers[:0:0]
		for _, t := range n.timers {
			if !(t.Station == station && t.Change.ID == change.ID) {
				kept = append(kept, t)
			}
		}
		n.timers = kept
		if !change.Cancel {
			n.timers = append(n.timers, timer{Station: station, Change: change})
		}
	}
	if tx := outcome.Transmission; tx != nil {
		n.step.Said = append(n.step.Said, station+": "+tx.Text)
		// What the pilot learns from it is learnt when it has played: a
		// "cross runway one four" the cockpit could not play is one the pilot
		// never heard, and nobody crosses on it.
		var learnt []string
		if carries(tx.Elements, func(e contract.Element) bool { return e.Squawk != "" }) {
			learnt = append(learnt, squawkFlag)
		}
		if e.console.Normal {
			for _, element := range tx.Elements {
				if element.Kind == contract.ElementContact && element.Frequency != 0 {
					learnt = append(learnt, contactFlag+strconv.FormatUint(uint64(element.Frequency), 10))
				}
			}
		}
		var unlearnt []string
		for _, flag := range e.console.Flags {
			if flag.Cancelled != nil && carries(tx.Elements, flag.Cancelled) {
				unlearnt = append(unlearnt, flag.Name)
			}
			if flag.Station != "" && flag.Station != station || flag.ReadBack {
				continue
			}
			if flag.Heard == nil || carries(tx.Elements, flag.Heard) {
				learnt = append(learnt, flag.Name)
			}
		}
		// The transmission worker drops what the aircraft is not tuned to hear,
		// and says nothing back about it.
		if tuned, ok := e.stations[n.tuned]; ok && tuned.FrequencyHz == tx.FrequencyHz {
			n.deliveries = append(n.deliveries, delivery{Station: station, ID: tx.ID, Flags: learnt, Unlearnt: unlearnt})
		}
	}
}

const squawkFlag = "squawk"

// untold forgets every frequency the pilot was told to contact that is the
// one it is now on.
func (e *explorer) untold(n *node) {
	for flag := range n.flags {
		if hz, told := strings.CutPrefix(flag, contactFlag); told {
			channel, _ := strconv.ParseUint(hz, 10, 64)
			if to := e.stationOn(contract.FrequencyHz(channel)); to == "" || to == n.tuned {
				delete(n.flags, flag)
			}
		}
	}
}

// contactFlag is a normal pilot having heard a frequency to contact, until it
// tunes it: "contact:<hz>".
const contactFlag = "contact:"

// identify works out a state's identity and packs its memories to wait.
func (e *explorer) identify(n *node) {
	n.digest = sha256.Sum256([]byte(e.key(n)))
	n.pack()
}
