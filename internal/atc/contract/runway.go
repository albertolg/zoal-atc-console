package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Runway is one strip of pavement, described by its two ends.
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
// simulator's scenery still calls that. No runway's current name is another's
// former one, so the two never disagree.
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
// Surveillance cannot show a clearance: between "cleared for takeoff" and the
// aircraft rolling, the runway still looks clear, and a second aircraft could
// be cleared onto it. So the hold lasts from the moment the clearance is issued
// until the aircraft is airborne, has vacated, or is known not to have heard
// it.
//
// FAA JO 7110.65 3-9-6 and 3-10-3 are the rules behind it: same-runway
// separation rests on what the controller has issued, not on the radar return.
type RunwayHold struct {
	// Facility is the airport the pavement belongs to. A hold on 07 at one
	// field says nothing about 07 at another.
	Facility string `json:"facility"`
	// Runway names the whole pavement rather than the direction in use, because
	// an aircraft departing 07 and one landing 25 are on the same runway. Only
	// the field's diagram knows which ends pair up, so the controller resolves
	// the spoken name against it and passes "07/25".
	Runway   string `json:"runway"`
	FlightID string `json:"flight_id"`
	// Purpose is why the controller took it, in that controller's own words. It
	// is for operators and refusal messages; nothing here reads it.
	Purpose string    `json:"purpose,omitempty"`
	Until   time.Time `json:"until"`
}

// Key is the identity of the pavement this hold is on.
func (h *RunwayHold) Key() string {
	return strings.ToUpper(strings.TrimSpace(h.Facility)) + ":" + PavementName(h.Runway)
}

// PavementName is the comparable identity of a whole runway: NormalizeRunway
// with the two ends in a fixed order. Sources differ in which end they write
// first, and "07/25" and "25/07" must give one key or two aircraft could hold
// the same runway.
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
// wait" waits, at the end it departs from.
//
// It is held separately from the pavement: an aircraft may line up behind a
// departure that still holds the runway, but only one aircraft can be on the
// spot. Under its own key in the same authority, it is taken, extended and
// released like any runway hold.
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
		// A hold with no expiry could never be given back if the console that
		// took it died.
		return fmt.Errorf("atc contract: runway hold needs an expiry")
	}
	return nil
}

// Runways is the runway-authority port. It is not part of a controller's
// private state, which is per flight: whether somebody else already has the
// pavement is a question across flights.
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
