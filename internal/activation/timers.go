package activation

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
)

// Timer is one deadline a controller set for itself.
type Timer struct {
	FlightID string        `json:"flight_id"`
	Role     contract.Role `json:"role"`
	ID       string        `json:"id"`
	Kind     string        `json:"kind"`
	Deadline time.Time     `json:"deadline"`
	// ArmedAtTurn travels with the timer because the console that set it is
	// often not the console that fires it, and by then the only record of what
	// the aircraft had said at the time is this one.
	ArmedAtTurn uint64 `json:"armed_at_turn,omitempty"`
	// Station and Facility are the position that set the timer. A deadline is
	// that position's own, and it fires there: a reminder set by Wuhan Center
	// is Wuhan's to give, whoever has the aircraft by then. Additive, so a
	// timer stored before it existed fires where custody says, as before.
	Station  string `json:"station,omitempty"`
	Facility string `json:"facility,omitempty"`
	// Version is the controller state version of the outcome that set or
	// cancelled the timer. A change from an older outcome than the last one
	// applied is refused, so outcomes read out of order cannot bring back a
	// deadline the controller has since taken away. Zero is unfenced.
	Version uint64 `json:"version,omitempty"`
}

// Key is the identity of a timer: the same controller's same timer for the same
// flight, whatever deadline it currently carries. Rescheduling one replaces it
// rather than adding a second.
func (t *Timer) Key() string {
	return string(t.Role) + "\x1f" + t.FlightID + "\x1f" + t.ID
}

func (t *Timer) Validate() error {
	if strings.TrimSpace(t.FlightID) == "" || strings.TrimSpace(t.ID) == "" {
		return fmt.Errorf("activation: a timer needs a flight and an id")
	}
	return t.Role.Validate()
}

// Timers is where deadlines wait. It is Redis in production for the same reason
// everything else is: the console that set a timer may not be the one running
// when it comes due.
type Timers interface {
	Schedule(ctx context.Context, timer Timer) error
	Cancel(ctx context.Context, timer Timer) error
	// Due returns the timers that have come due without removing them. They are
	// cleared once the input they produce has been published, so a console that
	// dies in between fires the same timer again rather than losing it — and
	// the input carries the same event ID, which the controller runtime already
	// deduplicates.
	Due(ctx context.Context, now time.Time, limit int64) ([]Timer, error)
	// Clear removes a timer that has been dealt with, if it still carries the
	// deadline that was dealt with: one rescheduled meanwhile stays.
	Clear(ctx context.Context, timer Timer) error
}

// fireTimers is the clock. A controller that set a deadline for itself is asked
// about it once it passes, on whichever console is running then.
func (w *Worker) fireTimers(ctx context.Context) error {
	ticker := time.NewTicker(w.config.Tick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
		if err := w.FireDue(ctx); err != nil {
			if ctx.Err() != nil {
				return nil
			}
			return err
		}
	}
}

// FireDue puts every deadline that has passed in front of the controller that
// set it.
func (w *Worker) FireDue(ctx context.Context) error {
	due, err := w.timers.Due(ctx, w.config.Now(), w.config.BatchSize)
	if err != nil {
		return err
	}
	for _, timer := range due {
		if err := w.fire(ctx, timer); err != nil {
			return err
		}
	}
	return nil
}

func (w *Worker) fire(ctx context.Context, timer Timer) error {
	input, ready, err := w.facts.assemble(ctx, timer.FlightID, timer.Role)
	if err != nil {
		return err
	}
	if ready && timer.Station != "" && input.Station.ID != timer.Station {
		// The position that set it, not whoever has the aircraft now.
		if input, ready, err = w.facts.at(ctx, timer.FlightID, timer.Role, timer.Station, timer.Facility); err != nil {
			return err
		}
	}
	if !ready {
		// The flight is gone, or the role is no longer staffed where it is.
		// The deadline has nothing left to be about.
		return w.timers.Clear(ctx, timer)
	}
	input.EventID = timer.FlightID + ":" + string(timer.Role) + ":" + timer.ID + ":" +
		strconv.FormatInt(timer.Deadline.UnixMilli(), 10)
	input.Kind = contract.InputTimerFired
	input.OccurredAt = w.config.Now()
	input.Timer = &contract.TimerEvent{
		ID: timer.ID, Kind: timer.Kind, ArmedAtTurn: timer.ArmedAtTurn,
	}
	if err := w.publish(ctx, input, event.Envelope{}); err != nil {
		return err
	}
	w.log.Info("timer fired",
		"role", timer.Role, "flight_id", timer.FlightID, "timer", timer.ID, "kind", timer.Kind)
	// Cleared only after the input is durable. A console that dies here fires
	// the same timer again, with the same event ID, which is deduplicated.
	return w.timers.Clear(ctx, timer)
}
