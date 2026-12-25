package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Strip is the departure clearance an aircraft is flying under, as a fact the
// next positions can read: the code that identifies the target, the level it is
// climbing to, the procedure it is following and the route beyond it.
//
// It is a public record so that no controller decodes Delivery's private state.
// It leaves out what is Delivery's own business: what it asked, what it refused
// and how often it reminded the pilot.
//
// One flight has one strip. An amendment replaces it rather than adding to it.
type Strip struct {
	FlightID string `json:"flight_id"`
	// Facility is the field the clearance is out of, so a strip cannot be read
	// as authority at an airport that did not issue it.
	Facility string `json:"facility"`
	Callsign string `json:"callsign,omitempty"`
	// IFR reports which rules were issued. A VFR departure carries a code and a
	// channel and no clearance limit, and readers must use this field rather
	// than infer the rules from an empty one.
	IFR bool `json:"ifr"`

	DestinationICAO string `json:"destination_icao,omitempty"`
	Destination     string `json:"destination,omitempty"`
	// VFR is what kind of VFR flight this is when IFR is false: "local" for
	// circuits or work in the vicinity, "departing" for one leaving the area,
	// and empty for a pilot who did not say.
	VFR string `json:"vfr,omitempty"`
	// Route is what was cleared, as it was filed. Empty means the clearance
	// carried no route element rather than that the route was direct.
	Route string `json:"route,omitempty"`
	// Departure is the procedure and the transition it joins the route at.
	DepartureProcedure  string `json:"departure_procedure,omitempty"`
	DepartureTransition string `json:"departure_transition,omitempty"`
	// AltitudeFt is the level on the strip. With neither ClimbVia nor
	// PublishedClimb it is an assignment to climb to and maintain. With either
	// flag the aircraft flies the altitudes the SID publishes, and this is the
	// requested or expected cruise level. Zero means the clearance carried no
	// level at all.
	AltitudeFt int `json:"altitude_ft,omitempty"`
	// CruiseAltitudeFt is the level the flight is working toward, when that is
	// higher than the one it was assigned: a facility may only clear an
	// aircraft into airspace it holds, so a departure may be assigned a lower
	// level and told to expect the rest. Zero means they are the same, which is
	// also how a strip written without this field reads.
	CruiseAltitudeFt     int         `json:"cruise_altitude_ft,omitempty"`
	ClimbVia             bool        `json:"climb_via,omitempty"`
	PublishedClimb       bool        `json:"published_climb,omitempty"`
	DepartureFrequencyHz FrequencyHz `json:"departure_frequency_hz,omitempty"`
	// SquawkCode is the assigned code, as four octal digits. It lets a radar
	// position identify the target by beacon code (7110.65 5-3-1) rather than
	// by geometry alone.
	SquawkCode string `json:"squawk_code,omitempty"`

	// ClearanceID is the transmission the aircraft heard, and the identity of
	// this clearance: a withdrawal for a clearance that has been replaced
	// cannot remove its successor.
	ClearanceID string `json:"clearance_id"`
	// IssuedBy is the position that issued it, and IssuedAt when. IssuedAt is
	// also the fence: a strip older than the one recorded is late work from an
	// overtaken instance and must not replace a newer clearance.
	IssuedBy string    `json:"issued_by,omitempty"`
	IssuedAt time.Time `json:"issued_at"`
	// VoidAt is when this clearance stops being authority to depart, at a field
	// with nobody to release its own departures. Void is set once that time has
	// passed with the aircraft still on the ground.
	//
	// Void is not withdrawn: everything else on the strip still stands, but the
	// aircraft may not depart on it until it has a new release.
	VoidAt time.Time `json:"void_at"`
	Void   bool      `json:"void,omitempty"`
	// Amended records that this clearance replaced one the aircraft already
	// held, and ReadBack that the pilot repeated it correctly. A strip not read
	// back is one the aircraft has and has not confirmed.
	Amended  bool `json:"amended,omitempty"`
	ReadBack bool `json:"read_back,omitempty"`
}

// Cleared reports whether this strip is an IFR clearance to somewhere, which is
// the only kind that authorizes a route and a level.
func (s *Strip) Cleared() bool { return s.IFR && strings.TrimSpace(s.DestinationICAO) != "" }

// IssuedFrom reports whether this strip was issued by the field named. It
// carries no authority at any other.
func (s *Strip) IssuedFrom(facility string) bool {
	return strings.EqualFold(strings.TrimSpace(s.Facility), strings.TrimSpace(facility)) &&
		strings.TrimSpace(facility) != ""
}

func (s *Strip) Validate() error {
	if strings.TrimSpace(s.FlightID) == "" {
		return fmt.Errorf("atc contract: strip needs a flight")
	}
	if strings.TrimSpace(s.Facility) == "" {
		// A clearance is authority only at the field that issued it.
		return fmt.Errorf("atc contract: strip needs the facility it was issued at")
	}
	if strings.TrimSpace(s.ClearanceID) == "" {
		// A withdrawal names the clearance it withdraws.
		return fmt.Errorf("atc contract: strip needs the clearance it records")
	}
	if s.IssuedAt.IsZero() {
		// IssuedAt is the fence that stops an older strip replacing a newer
		// one.
		return fmt.Errorf("atc contract: strip needs the time it was issued")
	}
	return nil
}

// Strips is the public departure-clearance record.
//
// Post and Withdraw belong to the position that issues clearances; every other
// position only reads. The type does not enforce the split.
type Strips interface {
	// Post records the clearance a flight is departing under, replacing
	// whatever stood before it. A strip older than the one recorded is refused
	// rather than applied, so late work from an overtaken instance cannot
	// reinstate a clearance that has since been amended or cancelled.
	//
	// The second return is whether this strip is the one that now stands.
	Post(ctx context.Context, strip Strip) (bool, error)
	// Withdraw removes the strip for one clearance. A withdrawal that arrives
	// after an amendment names a clearance that no longer stands, and leaves
	// its successor alone.
	Withdraw(ctx context.Context, flightID, clearanceID string) error
	// Strip is what this flight is cleared to do, if anything.
	Strip(ctx context.Context, flightID string) (Strip, bool, error)
}

// StandingClearance is the ID of the clearance on a flight's strip, or empty
// where it has none or the board cannot be read.
func StandingClearance(ctx context.Context, strips Strips, flightID string) string {
	if strips == nil {
		return ""
	}
	strip, onTheBoard, err := strips.Strip(ctx, flightID)
	if err != nil || !onTheBoard {
		return ""
	}
	return strip.ClearanceID
}
