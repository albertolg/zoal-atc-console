package aipilot

import (
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// TakeoffStandsAfter is how long an aircraft cleared for takeoff stands still
// before that is reported. The runway is kept for it all that time, so everybody
// behind it waits too.
const TakeoffStandsAfter = time.Minute

// takeoffClearance is a takeoff clearance the pilot heard and has not used.
type takeoffClearance struct {
	// Heard is when, zero for none.
	Heard time.Time `json:"heard,omitzero"`
	// Still is since when the aircraft has stood still with it, and Reported
	// whether this standing has been reported.
	Still    time.Time `json:"still,omitzero"`
	Reported bool      `json:"reported,omitempty"`
}

// hear takes in the elements of a transmission. The ones that take a clearance back
// in the aircraft (motion.Flight.Obey) take it back here.
func (t *takeoffClearance) hear(elements []contract.Element, at time.Time) {
	for _, element := range elements {
		switch element.Kind {
		case contract.ElementClearedTakeoff:
			if t.Heard.IsZero() {
				*t = takeoffClearance{Heard: at}
			}
		case contract.ElementHoldPosition, contract.ElementLineUpAndWait, contract.ElementTaxi:
			*t = takeoffClearance{}
		}
	}
}

// watchTakeoff reports, once each time, an aircraft cleared for takeoff that has
// not moved for TakeoffStandsAfter. AAL1445 stood that way at Miami for half an
// hour on 27 December, and nothing said what it was waiting for.
func (p *Pilots) watchTakeoff(id string, m *pilotMind, now time.Time, s motion.Standing, still bool) {
	t := &m.takeoff
	switch {
	case t.Heard.IsZero():
	case !still:
		t.Still, t.Reported = time.Time{}, false
	case t.Still.IsZero():
		t.Still = now
	case !t.Reported && now.Sub(t.Still) >= TakeoffStandsAfter:
		t.Reported = true
		p.log.Warn("ai aircraft cleared for takeoff has not moved",
			"flight_id", id, "phase", string(s.Phase), "runway", s.Runway,
			"latitude", s.Position.LatitudeDeg, "longitude", s.Position.LongitudeDeg,
			"waiting_for", string(s.Waiting), "neighbour", s.Neighbour,
			"cleared", now.Sub(t.Heard).Round(time.Second), "for", now.Sub(t.Still).Round(time.Second))
	}
}
