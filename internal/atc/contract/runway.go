package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Runway is one strip of pavement, described by its two ends.
//
// A ground controller never assigns a runway. It holds aircraft short of them
// and asks whoever owns the surface before letting anybody on, so what a runway
// has to answer here is what a pilot would call it and where the pavement runs.
type Runway struct {
	Ends    []RunwayEnd `json:"ends"`
	WidthFt float64     `json:"width_ft,omitempty"`
}

// Name is the chart name, both ends, in the order the source gave them.
func (r *Runway) Name() string {
	names := make([]string, 0, len(r.Ends))
	for _, end := range r.Ends {
		names = append(names, end.Ident)
	}
	return strings.Join(names, "/")
}

// Designates reports whether a spoken runway name refers to this pavement.
// "07", "25" and "07/25" are three names for one runway, and a pilot may use
// any of them.
func (r *Runway) Designates(name string) bool {
	wanted := NormalizeRunway(name)
	if wanted == "" {
		return false
	}
	if wanted == NormalizeRunway(r.Name()) {
		return true
	}
	if _, found := r.End(name); found {
		return true
	}
	if len(r.Ends) != 2 || r.Ends[0].Former == "" || r.Ends[1].Former == "" {
		return false
	}
	return wanted == NormalizeRunway(r.Ends[0].Former+"/"+r.Ends[1].Former)
}

// End is the end a name means: the one called that now, or the one the
// simulator's scenery still calls that. No runway at a field is called what
// another used to be, so the two never disagree.
func (r *Runway) End(name string) (RunwayEnd, bool) {
	for _, end := range r.Ends {
		if sameEnd(end.Ident, name) {
			return end, true
		}
	}
	for _, end := range r.Ends {
		if sameEnd(end.Former, name) {
			return end, true
		}
	}
	return RunwayEnd{}, false
}

func sameEnd(ident, name string) bool {
	normalized := NormalizeRunway(ident)
	return normalized != "" && normalized == NormalizeRunway(name)
}

// RunwayHold is one aircraft's authority to be on one piece of pavement.
//
// It exists because a runway is the one thing an aircraft-facing controller
// gives away that another aircraft's controller must not give away at the same
// moment, and because surveillance cannot see it. A clearance is authority that
// spans time: from the moment it is issued the runway belongs to that aircraft
// until it is airborne, has vacated, or never heard it. The console's own
// clearance never appears in its own traffic picture, so between "cleared for
// takeoff" and the aircraft rolling the runway still reads clear, and a second
// aircraft could be cleared onto it with every component self-consistent.
//
// FAA JO 7110.65 3-9-6 and 3-10-3 are the rules behind it: what separates an
// aircraft from the one before it on the same runway is the controller's record
// of what was issued, not the radar return.
type RunwayHold struct {
	// Facility is the airport the pavement belongs to. A hold on 07 at one
	// field says nothing about 07 at another.
	Facility string `json:"facility"`
	// Runway names the whole pavement rather than the direction in use, because
	// both ends are one runway: an aircraft departing 07 and an aircraft
	// landing 25 are on the same concrete. Only the field's diagram knows which
	// ends pair up, so the controller resolves what the pilot said against it
	// and passes the pavement, "07/25".
	Runway   string `json:"runway"`
	FlightID string `json:"flight_id"`
	// Purpose is why the controller took it, in that controller's own words.
	// Nothing here reads it; it travels so a refusal can say what the runway is
	// busy with and an operator can see why it was held.
	Purpose string    `json:"purpose,omitempty"`
	Until   time.Time `json:"until"`
}

// Key is the identity of the pavement this hold is on.
func (h *RunwayHold) Key() string {
	return strings.ToUpper(strings.TrimSpace(h.Facility)) + ":" + PavementName(h.Runway)
}

// PavementName is the comparable identity of a whole runway.
//
// It is NormalizeRunway with the two ends put in a fixed order, because which
// end a field writes first is a detail of the source data: a console holding
// "07/25" and one holding "25/07" are holding the same concrete, and a key that
// told them apart would let both clear an aircraft onto it.
func PavementName(runway string) string {
	if end, spot := strings.CutPrefix(strings.TrimSpace(runway), lineUpMark); spot {
		if normalized := NormalizeRunway(end); normalized != "" {
			return lineUpMark + normalized
		}
		return ""
	}
	normalized := NormalizeRunway(runway)
	first, second, paired := strings.Cut(normalized, "/")
	if !paired {
		return normalized
	}
	if first > second {
		first, second = second, first
	}
	return first + "/" + second
}

// lineUpMark begins the name of a line-up spot, which no runway's name can.
const lineUpMark = "@"

// LineUpSpot names the place on a runway where a departure told "line up and
// wait" waits, at the end it departs from (#1229).
//
// It is held separately from the pavement, because it is a different
// question. The pavement goes to the aircraft cleared to use it, and the one
// lined up behind a departure on its roll is on the same concrete without
// using it. The spot is that waiting place, and only one aircraft can be
// there: at KLAX two departures nose to tail at one hold line were each told
// "line up and wait" within a second, by two decisions for two flights that
// could not see each other. Held under its own key in the same authority, it
// is taken, extended and released like any runway hold.
func LineUpSpot(end string) string {
	normalized := NormalizeRunway(end)
	if normalized == "" {
		return ""
	}
	return lineUpMark + normalized
}

func (h *RunwayHold) Validate() error {
	if strings.TrimSpace(h.Facility) == "" {
		return fmt.Errorf("atc contract: runway hold needs a facility")
	}
	if PavementName(h.Runway) == "" {
		return fmt.Errorf("atc contract: runway hold needs a runway, got %q", h.Runway)
	}
	if strings.TrimSpace(h.FlightID) == "" {
		return fmt.Errorf("atc contract: runway hold needs a flight")
	}
	if h.Until.IsZero() {
		// A hold with no expiry is a runway nothing can ever give back. The
		// console that took it may be killed between taking it and using it.
		return fmt.Errorf("atc contract: runway hold needs an expiry")
	}
	return nil
}

// Runways is the runway-authority port. It is deliberately not part of any
// controller's private state: private state is per flight, and the question
// this answers is whether somebody else already has the pavement.
type Runways interface {
	// Hold gives the runway to one flight until the stated time. It reports the
	// hold that stands afterwards and whether this caller has it.
	//
	// It is idempotent for the holder: an aircraft re-taking a runway it
	// already holds extends its own hold rather than being refused by itself.
	Hold(ctx context.Context, hold RunwayHold) (RunwayHold, bool, error)
	// Release gives the runway back. Only the flight holding it may, so a late
	// release from a withdrawn clearance cannot free a runway somebody else has
	// since been given.
	Release(ctx context.Context, facility, runway, flightID string) error
}
