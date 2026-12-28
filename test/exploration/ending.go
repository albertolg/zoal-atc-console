package exploration

import (
	"context"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"sort"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// endingSteps bounds the run-out after a session ends: far more deadlines,
// deliveries and answers than any position keeps for one flight, and fewer
// than a position re-arming a deadline for ever would need.
const endingSteps = 64

// ending ends the flight's session from a state and runs out what is pending
// (Console.Ending), reporting what was left behind and the steps taken.
func (e *explorer) ending(ctx context.Context, b *bench, n *node) ([]string, []Step) {
	var left []string
	var steps []Step
	leave := func(what string) {
		if !contains(left, what) {
			left = append(left, what)
		}
	}
	// To every position holding a record of the flight, as the runtime
	// delivers it, with the station unresolved: forgetting needs none.
	current, failure := e.apply(ctx, b, n, Step{Event: "session ended"}, func(next *node, run runFunc) error {
		for _, station := range sortedKeys(n.interested) {
			if err := run(station, contract.InputWorldChanged, func(input *contract.Input) {
				input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldSessionEnded, Detail: "ai_left_the_bubble"}
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if failure != nil {
		return []string{"session end refused: " + failure.Error}, nil
	}
	said := func(step Step) {
		for _, line := range step.Said {
			if strings.HasPrefix(line, "[") {
				continue // coordination between positions, not the radio
			}
			station, _, _ := strings.Cut(line, ": ")
			leave(station + " spoke to a flight whose session had ended")
		}
	}
	steps = append(steps, current.step)
	said(current.step)
	for range endingSteps {
		var step Step
		var work func(*node, runFunc) error
		switch {
		case len(current.deliveries) > 0:
			d := current.deliveries[0]
			step = Step{Event: "delivered " + d.Station + " ok=false"}
			work = func(next *node, run runFunc) error {
				next.deliveries = next.deliveries[1:]
				return run(d.Station, contract.InputDeliveryResult, func(input *contract.Input) {
					input.Delivery = &contract.DeliveryResult{TransmissionID: d.ID, Delivered: false, Reason: "not_addressable"}
				})
			}
		case len(current.timers) > 0:
			first := 0
			for i, t := range current.timers {
				if t.Change.Deadline.Before(current.timers[first].Change.Deadline) {
					first = i
				}
			}
			t := current.timers[first]
			step = Step{Event: "timer " + t.Station + " " + t.Change.Kind}
			work = func(next *node, run runFunc) error {
				next.timers = append(append([]timer{}, next.timers[:first]...), next.timers[first+1:]...)
				if t.Change.Deadline.After(next.clock) {
					next.clock = t.Change.Deadline
				}
				return run(t.Station, contract.InputTimerFired, func(input *contract.Input) {
					input.Timer = &contract.TimerEvent{ID: t.Change.ID, Kind: t.Change.Kind, ArmedAtTurn: t.Change.ArmedAtTurn}
				})
			}
		case len(current.awaiting) > 0 && len(current.awaiting[0].Replies) > 0:
			a := current.awaiting[0]
			reply := a.Replies[0]
			step = Step{Event: "reply " + a.Effect.Kind + " " + reply.Label}
			work = func(next *node, run runFunc) error {
				next.awaiting = next.awaiting[1:]
				event := reply.Event
				return run(a.From, contract.InputCoordination, func(input *contract.Input) {
					input.Coordination = &event
				})
			}
		default:
			e.heldAfter(current, leave)
			return left, steps
		}
		next, failure := e.apply(ctx, b, current, step, work)
		if failure != nil {
			leave("after the session ended, " + step.Event + " was refused: " + failure.Error)
			return left, steps
		}
		steps = append(steps, next.step)
		said(next.step)
		current = next
	}
	pending := make([]string, 0, len(current.timers))
	for _, t := range current.timers {
		pending = append(pending, t.Station+" "+t.Change.Kind)
	}
	sort.Strings(pending)
	leave(fmt.Sprintf("still waiting %d steps after the session ended: %s", endingSteps, strings.Join(pending, ", ")))
	return left, steps
}

// heldAfter reports every shared resource still held once a session has
// ended and everything pending has run out. A level is not one: it is read
// only for an aircraft in the picture, and a flight that has gone is not.
func (e *explorer) heldAfter(n *node, leave func(string)) {
	var held sharedData
	if err := json.Unmarshal(n.shared, &held); err != nil {
		leave("shared state unreadable: " + err.Error())
		return
	}
	for _, key := range slices.Sorted(maps.Keys(held.Runways)) {
		if lapses(key) {
			continue
		}
		leave("runway " + key + " still held")
	}
	for _, key := range slices.Sorted(maps.Keys(held.Stands)) {
		leave("stand " + key + " still held")
	}
	for _, key := range slices.Sorted(maps.Keys(held.Zones)) {
		leave("surface zone " + key + " still held")
	}
	if len(held.Codes) > 0 {
		leave("transponder code still held")
	}
	if len(held.Strips) > 0 {
		leave("strip still up")
	}
}

// lapses reports a note Tower keeps in the runway authority that is meant to outlive
// the flight that made it, and holds no runway: a departure in the air counts for the
// others for a minute, and the next turn to cross waits six from the last. Redis lets
// them lapse; nothing here does (shared.go).
func lapses(key string) bool {
	return strings.Contains(key, " DEPARTED:") || strings.Contains(key, " CROSSING TURN BEGUN:")
}
