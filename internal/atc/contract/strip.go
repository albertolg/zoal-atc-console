package contract

import (
	"context"
	"fmt"
	"strings"
	"time"
)

// Strip is the departure clearance an aircraft is actually flying under, as a
// fact the next positions can read.
//
// A clearance is not only a radio sentence. It is the control record every
// position after the one that issued it works from: the code that identifies
// the target, the level the aircraft is climbing to, the procedure it is
// following and the route beyond it. Delivery held all of that in private state
// and handed Ground three fields of it, so Departure could not match a beacon
// code against anything and began from whatever altitude the pilot reported.
//
// It is a separate fact rather than a controller reaching into Delivery's state
// for two reasons. Private state is private — a controller decoding another
// controller's JSON is the coupling this architecture exists to prevent — and
// what is public is deliberately less than what Delivery knows. Nothing here
// says what Delivery asked, what it refused, or how many times it reminded
// somebody; those are that controller's own business.
//
// One flight has one strip. An amendment replaces it rather than adding to it,
// which is what makes "what is this aircraft cleared to do?" a question with one
// answer.
type Strip struct {
	FlightID string `json:"flight_id"`
	// Facility is the field the clearance is out of, so a strip cannot be read
	// as authority at an airport that did not issue it.
	Facility string `json:"facility"`
	Callsign string `json:"callsign,omitempty"`
	// IFR reports which rules were issued. A VFR departure carries a code and a
	// channel and no clearance limit, and a position reading this has to be
	// able to tell the two apart rather than inferring it from an empty field.
	IFR bool `json:"ifr"`

	DestinationICAO string `json:"destination_icao,omitempty"`
	Destination     string `json:"destination,omitempty"`
	// VFR is what kind of VFR flight this is when IFR is false: "local" for
	// circuits or work in the vicinity, "departing" for one leaving the area,
	// and empty for a pilot who did not say. A local flight and a departing one
	// are different flights to every position after the one that issued this,
	// and identical from it.
	VFR string `json:"vfr,omitempty"`
	// Route is what was cleared, as it was filed. Empty means the clearance
	// carried no route element rather than that the route was direct.
	Route string `json:"route,omitempty"`
	// Departure is the procedure and the transition it joins the route at.
	DepartureProcedure  string `json:"departure_procedure,omitempty"`
	DepartureTransition string `json:"departure_transition,omitempty"`
	// AltitudeFt is the level on the strip. With neither ClimbVia nor
	// PublishedClimb it is an assignment: the aircraft was cleared to climb to
	// it and maintain it. With either flag the aircraft flies the altitude the
	// SID publishes and this is the requested or expected cruise level.
	//
	// A position reading the two apart matters: one is what the aircraft is
	// doing now, the other is what it is going to do. Zero means the clearance
	// carried no level at all.
	AltitudeFt int `json:"altitude_ft,omitempty"`
	// CruiseAltitudeFt is the level the flight is working toward, when that is
	// higher than the one it was assigned.
	//
	// A facility may only clear an aircraft into sky it holds, so a departure
	// filed for the flight levels leaves the gate assigned something a good
	// deal lower and told to expect the rest. Both numbers are facts and they
	// are different facts: AltitudeFt is what the aircraft may climb to now,
	// and this is where it is going. Zero means they are the same.
	//
	// Added rather than repurposed, so a strip written by an older console
	// still reads correctly: it carries no cruise and its AltitudeFt was
	// already the assigned level.
	CruiseAltitudeFt     int         `json:"cruise_altitude_ft,omitempty"`
	ClimbVia             bool        `json:"climb_via,omitempty"`
	PublishedClimb       bool        `json:"published_climb,omitempty"`
	DepartureFrequencyHz FrequencyHz `json:"departure_frequency_hz,omitempty"`
	// SquawkCode is the code that was assigned, as four octal digits in the
	// form they were said. It is the fact that lets a radar position identify
	// the target by beacon code (7110.65 5-3-1) instead of by geometry alone.
	SquawkCode string `json:"squawk_code,omitempty"`

	// ClearanceID is the transmission the aircraft actually heard. It is the
	// identity of this clearance, so a withdrawal for one that has already been
	// replaced cannot remove its successor.
	ClearanceID string `json:"clearance_id"`
	// IssuedBy is the position that issued it, and IssuedAt when. IssuedAt is
	// also the fence: a strip older than the one recorded is late work from an
	// instance that has been overtaken, and must not replace a newer clearance.
	IssuedBy string    `json:"issued_by,omitempty"`
	IssuedAt time.Time `json:"issued_at"`
	// VoidAt is when this clearance stops being authority to depart, at a field
	// with nobody to release its own departures, and Void that the time has
	// passed with the aircraft still on the ground.
	//
	// Void is not withdrawn. Everything else on this strip is still what the
	// aircraft is cleared to do; what it has lost is permission to go and do
	// it, until a new release. A position reading a void strip is looking at an
	// aircraft that is not departing on it.
	VoidAt time.Time `json:"void_at"`
	Void   bool      `json:"void,omitempty"`
	// Amended records that this clearance replaced one the aircraft already
	// held, and ReadBack that the pilot repeated it correctly. A position
	// reading a strip that has not been read back knows the aircraft has the
	// clearance and has not confirmed it.
	Amended  bool `json:"amended,omitempty"`
	ReadBack bool `json:"read_back,omitempty"`
}

// Cleared reports whether this strip is an IFR clearance to somewhere, which is
// the only kind that authorizes a route and a level.
func (s *Strip) Cleared() bool { return s.IFR && strings.TrimSpace(s.DestinationICAO) != "" }

// IssuedFrom reports whether this strip was issued by the field named, which is
// the only field it means anything at.
func (s *Strip) IssuedFrom(facility string) bool {
	return strings.EqualFold(strings.TrimSpace(s.Facility), strings.TrimSpace(facility)) &&
		strings.TrimSpace(facility) != ""
}

func (s *Strip) Validate() error {
	if strings.TrimSpace(s.FlightID) == "" {
		return fmt.Errorf("atc contract: strip needs a flight")
	}
	if strings.TrimSpace(s.Facility) == "" {
		// A clearance out of nowhere cannot be read as authority anywhere.
		return fmt.Errorf("atc contract: strip needs the facility it was issued at")
	}
	if strings.TrimSpace(s.ClearanceID) == "" {
		// Without it a withdrawal cannot say which clearance it is withdrawing.
		return fmt.Errorf("atc contract: strip needs the clearance it records")
	}
	if s.IssuedAt.IsZero() {
		// The fence. A strip with no time on it would replace anything.
		return fmt.Errorf("atc contract: strip needs the time it was issued")
	}
	return nil
}

// Strips is the public departure-clearance record.
//
// Post and Withdraw belong to the position that issues clearances; every other
// position reads. The split is not enforced by the type — one store answers all
// of them — but a controller calling Post for a clearance it did not issue is
// writing down somebody else's decision, and nothing in this console does that.
type Strips interface {
	// Post records the clearance a flight is departing under, replacing
	// whatever stood before it. A strip older than the one recorded is refused
	// rather than applied, so late work from an overtaken instance cannot
	// reinstate a clearance that has since been amended or cancelled.
	//
	// The second return is whether this strip is the one that now stands.
	Post(ctx context.Context, strip Strip) (bool, error)
	// Withdraw removes the strip for one clearance. Naming the clearance is
	// what makes it safe: a withdrawal arriving after an amendment refers to a
	// clearance that no longer stands and must leave its successor alone.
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
