package activation

import (
	"context"
	"encoding/json"
	"strconv"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

// followTelemetry turns an aircraft moving into something the controllers
// working it can see.
func (w *Worker) followTelemetry(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: TelemetryGroup,
		Consumer: w.config.Consumer + "-telemetry", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Reported))
}

// Reported turns one position report into a world change, at most one per
// interval per flight.
//
// The interval is also the event ID, rounded: two consoles following the same
// aircraft in the same window produce the same input, which the controller
// runtime deduplicates rather than handling twice.
func (w *Worker) Reported(ctx context.Context, delivery event.Delivery) error {
	stream := gateway.TelemetryStream
	if delivery.Event.Type != event.TypePluginTelemetry {
		return w.stream.Ack(ctx, stream, TelemetryGroup, delivery.EntryID)
	}
	var report gateway.TelemetryReport
	if err := json.Unmarshal(delivery.Event.Payload, &report); err != nil || report.FlightID == "" {
		return w.stream.Ack(ctx, stream, TelemetryGroup, delivery.EntryID)
	}
	bucket := report.ObservedAt.UnixMilli() / w.config.WorldInterval.Milliseconds()
	if w.told(report.FlightID, bucket) {
		return w.stream.Ack(ctx, stream, TelemetryGroup, delivery.EntryID)
	}
	// A report taken over from a console that stopped can be hours old, and
	// the aircraft has reported since: a controller is not shown where it was.
	record, found, err := w.facts.flights.Get(ctx, report.FlightID)
	if err != nil {
		return err
	}
	if found && record.ObservedAt.Sub(report.ObservedAt) > w.config.WorldInterval {
		return w.stream.Ack(ctx, stream, TelemetryGroup, delivery.EntryID)
	}
	roles, err := w.interest.Roles(ctx, report.FlightID)
	if err != nil {
		return err
	}
	for _, role := range roles {
		input, ready, err := w.facts.assemble(ctx, report.FlightID, role)
		if err != nil {
			return err
		}
		if !ready {
			continue
		}
		input.EventID = report.FlightID + ":world:" + strconv.FormatInt(bucket, 10)
		input.Kind = contract.InputWorldChanged
		input.OccurredAt = report.ObservedAt
		input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
		if err := w.publish(ctx, input, delivery.Event); err != nil {
			return err
		}
	}
	// Only now. Marked before it was published, a report that failed on the
	// way was taken for one already carried when it was delivered again.
	w.tell(report.FlightID, bucket)
	return w.stream.Ack(ctx, stream, TelemetryGroup, delivery.EntryID)
}

// told reports whether this flight has already had a world change published
// for this window by this console.
func (w *Worker) told(flightID string, bucket int64) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	last, seen := w.reported[flightID]
	return seen && last >= bucket
}

// tell records that it has.
func (w *Worker) tell(flightID string, bucket int64) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.reported[flightID] = max(w.reported[flightID], bucket)
}

// followSessions carries the pilot saying the journey is over to the roles that
// have been working it.
func (w *Worker) followSessions(ctx context.Context) error {
	return (&event.Subscription{
		Stream: flight.SessionEndedStream, Group: flight.SessionEndedGroup,
		Consumer: w.config.Consumer + "-sessions", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Ended))
}

// Ended puts one ended session in front of every role.
//
// Every role, and not the roles the interest record still names. That record
// lingers two hours and a controller's private state does not expire at all,
// so a pilot who presses "new flight" three hours after the last one finds the
// record gone and every controller still holding yesterday. Out of Incheon on
// 2 November Delivery still had the previous evening's clearance, read back
// and handed to Ground: it read the same clearance out again and took the
// readback, which named the departure frequency, for the pilot leaving for
// Ground. Nothing answered it. Forgetting costs a role with nothing to forget
// one empty commit, and is the only way to be sure.
//
// It is a world change rather than an input kind of its own, because that is
// what it is from a controller's side: something about the aircraft is now
// different from what this role believed. A role that does not care ignores the
// kind, exactly as it ignores a position report it has nothing to say about.
//
// The event ID is the fact's own, so two consoles carrying the same ended
// session produce one input per role rather than two.
func (w *Worker) Ended(ctx context.Context, delivery event.Delivery) error {
	stream := flight.SessionEndedStream
	if delivery.Event.Type != event.TypeFlightSessionEnded {
		return w.stream.Ack(ctx, stream, flight.SessionEndedGroup, delivery.EntryID)
	}
	var ended flight.SessionEnded
	if err := json.Unmarshal(delivery.Event.Payload, &ended); err != nil || ended.FlightID == "" {
		return w.stream.Ack(ctx, stream, flight.SessionEndedGroup, delivery.EntryID)
	}
	for _, role := range contract.Roles {
		// Delivered with no station. Forgetting a flight needs no station, no
		// frequency and no position — every role handles the end of a session
		// before it looks at any of them — and resolving one would place the
		// old flight's outcome at a position the next flight would then be
		// held by. The pilot pressed "new flight" before the new flight's
		// first telemetry, the record still placed the aircraft where
		// yesterday's ended, and Departure answered the next check-in with an
		// hour-old handoff.
		input := contract.Input{
			EventID:    delivery.Event.ID + ":" + string(role),
			Kind:       contract.InputWorldChanged,
			OccurredAt: ended.At,
			Flight:     contract.FlightView{ID: ended.FlightID},
			Station:    contract.StationView{Role: role},
			WorldEvent: &contract.WorldEvent{
				Kind: contract.WorldSessionEnded, Detail: ended.Reason,
			},
		}
		if err := w.publish(ctx, input, delivery.Event); err != nil {
			return err
		}
	}
	// And nobody holds the aircraft any more: the next flight's first call
	// finds its controller from where it is, not from where this one ended.
	if err := w.interest.Forget(ctx, ended.FlightID); err != nil {
		return err
	}
	return w.stream.Ack(ctx, stream, flight.SessionEndedGroup, delivery.EntryID)
}
