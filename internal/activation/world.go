package activation

import (
	"context"
	"encoding/json"
	"strconv"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
)

const (
	// reportLanes is how many flights' reports are carried at once. Nearly all
	// of the work is waiting on Redis.
	reportLanes = 16
	// reportWithin is how long one flight may take. One that takes longer gives
	// its lane up, and its reports are claimed again later.
	reportWithin = 5 * time.Second
)

// recordWaits is how long to wait for a flight's record to take in the report
// that says it moved, before each time the record is read again.
var recordWaits = [...]time.Duration{10 * time.Millisecond, 40 * time.Millisecond}

// followTelemetry turns an aircraft moving into something the controllers
// working it can see.
func (w *Worker) followTelemetry(ctx context.Context) error {
	return (&event.Subscription{
		Stream: gateway.TelemetryStream, Group: TelemetryGroup,
		Consumer: w.config.Consumer + "-telemetry", Pace: w.config.Pace,
	}).FollowByFlight(ctx, w.stream, reportLanes, gateway.ReportedFlight, func(ctx context.Context, deliveries []event.Delivery) error {
		carrying, cancel := context.WithTimeout(ctx, reportWithin)
		defer cancel()
		if err := w.Reported(carrying, deliveries); err != nil && ctx.Err() == nil {
			// Left unacknowledged, and claimed again. One flight that cannot be
			// carried does not stop the others.
			w.behind.failed(len(deliveries), err)
		}
		w.behind.log(w.config.Now(), w.log)
		return nil
	})
}

// Reported turns one flight's waiting position reports into a world change, at
// most one per interval.
//
// A report says that the flight moved; what the controllers are shown is its
// record, as it is now. Several reports waiting therefore become one world
// change, one that waited long never shows where the aircraft was, and none is
// dropped for being old, however far behind this console is.
//
// The event ID is built from the interval, so two consoles following the same
// aircraft in the same window produce the same input, which the controller
// runtime deduplicates.
func (w *Worker) Reported(ctx context.Context, deliveries []event.Delivery) error {
	entries := make([]string, 0, len(deliveries))
	var newest gateway.TelemetryReport
	var parent event.Envelope
	for _, delivery := range deliveries {
		entries = append(entries, delivery.EntryID)
		var report gateway.TelemetryReport
		if delivery.Event.Type != event.TypePluginTelemetry ||
			json.Unmarshal(delivery.Event.Payload, &report) != nil || report.FlightID == "" {
			continue
		}
		w.behind.reported(report.FlightID, w.window(report.ObservedAt), report.ObservedAt, w.config.Now())
		if newest.FlightID == "" || report.ObservedAt.After(newest.ObservedAt) {
			newest, parent = report, delivery.Event
		}
	}
	if newest.FlightID != "" && !w.behind.told(newest.FlightID, w.window(newest.ObservedAt)) {
		if err := w.moved(ctx, newest, parent); err != nil {
			return err
		}
	}
	return w.stream.Ack(ctx, gateway.TelemetryStream, TelemetryGroup, entries...)
}

func (w *Worker) window(at time.Time) int64 {
	return at.UnixMilli() / w.config.WorldInterval.Milliseconds()
}

// moved puts the flight as it is now in front of every role working it. The
// flight and the traffic around it are read once and are the same for every
// role; which station it is for is not.
func (w *Worker) moved(ctx context.Context, report gateway.TelemetryReport, parent event.Envelope) error {
	roles, err := w.interest.Roles(ctx, report.FlightID)
	if err != nil {
		return err
	}
	var record flight.Record
	found := false
	if len(roles) > 0 {
		if record, found, err = w.recordWith(ctx, report); err != nil {
			return err
		}
	}
	if !found {
		w.behind.unworked(report.FlightID)
		return nil
	}
	// The input is dated when what it shows was observed, never later.
	seen := record.ObservedAt
	if seen.IsZero() {
		seen = report.ObservedAt
	}
	at := report.ObservedAt
	if seen.After(at) {
		at = seen
	}
	window := w.window(at)
	if w.behind.told(report.FlightID, window) {
		return nil
	}
	var world *contract.WorldView
	for _, role := range roles {
		station, found, err := w.facts.resolve(ctx, record, role)
		if err != nil {
			return err
		}
		if !found {
			continue
		}
		if world == nil {
			around := w.facts.picture(ctx, record)
			world = &around
		}
		input := inputOf(record, station, *world)
		input.EventID = report.FlightID + ":world:" + strconv.FormatInt(window, 10)
		input.Kind = contract.InputWorldChanged
		input.OccurredAt = seen
		input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldPositionReport}
		if err := w.publish(ctx, input, parent); err != nil {
			return err
		}
	}
	// Marked only after publishing, so a report that failed on the way is not
	// taken for one already carried when it is delivered again.
	w.behind.tell(report.FlightID, window, w.config.Now())
	return nil
}

// followSessions carries the pilot saying the journey is over to the roles that
// have been working it.
func (w *Worker) followSessions(ctx context.Context) error {
	return (&event.Subscription{
		Stream: flight.SessionEndedStream, Group: flight.SessionEndedGroup,
		Consumer: w.config.Consumer + "-sessions", Pace: w.config.Pace,
	}).Follow(ctx, w.stream, event.Each(w.Ended))
}

// recordWith is the flight's record, with this report in it if that takes no
// longer than recordWaits.
//
// The record is written from the same stream by another reader (flight.Projector),
// so it can still be the one before. One that stays older is used as it is, and
// dated by itself.
func (w *Worker) recordWith(ctx context.Context, report gateway.TelemetryReport) (flight.Record, bool, error) {
	record, found, err := w.facts.flights.Get(ctx, report.FlightID)
	for _, wait := range recordWaits {
		// The record keeps milliseconds, and a report may carry less than one.
		if err != nil || !found || record.ObservedAt.UnixMilli() >= report.ObservedAt.UnixMilli() {
			break
		}
		select {
		case <-ctx.Done():
			return flight.Record{}, false, ctx.Err()
		case <-time.After(wait):
		}
		record, found, err = w.facts.flights.Get(ctx, report.FlightID)
	}
	return record, found, err
}

// endedSuffix ends the event ID of every input Ended writes, and of no other
// input, so the outcomes it leads to can be told from any other
// (endedSession).
func endedSuffix(role contract.Role) string { return ":ended:" + string(role) }

// Ended puts one ended session in front of every role, not only the roles the
// interest record names. That record expires and a controller's private state
// does not, so a role missing from it could hold the old flight's clearance
// against the next one. A role with nothing to forget makes one empty commit.
//
// It is a world change rather than an input kind of its own, and a role that
// does not care ignores the kind as it does any other. The event ID is built
// from the ended session's own, so two consoles carrying it produce one input
// per role.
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
		// Delivered with no station: every role handles the end of a session
		// before it looks at one.
		input := contract.Input{
			EventID:    delivery.Event.ID + endedSuffix(role),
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
	// Nobody holds the aircraft any more: the next flight's first call finds
	// its controller from where it is, not from where this one ended.
	if err := w.interest.Forget(ctx, ended.FlightID); err != nil {
		return err
	}
	return w.stream.Ack(ctx, stream, flight.SessionEndedGroup, delivery.EntryID)
}
