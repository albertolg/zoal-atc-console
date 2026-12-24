package contract

import (
	"context"
	"fmt"
	"math"
	"strings"
)

// SurfaceNodeKind is what a place on the field is for. A controller reasons
// about the kind, never about the identifier the source data happened to use.
type SurfaceNodeKind string

const (
	// SurfaceParking is a gate, stand or ramp position: somewhere an aircraft
	// starts from and somewhere it can be sent to.
	SurfaceParking SurfaceNodeKind = "parking"
	// SurfaceTaxiway is an ordinary point on the taxiway system.
	SurfaceTaxiway SurfaceNodeKind = "taxiway"
	// SurfaceRunwayHold is the holding position at a runway boundary. It names
	// the runway it protects, and it is the only place a ground controller may
	// stop an aircraft on account of a runway.
	SurfaceRunwayHold SurfaceNodeKind = "runway_hold"
)

func (k SurfaceNodeKind) valid() bool {
	switch k {
	case SurfaceParking, SurfaceTaxiway, SurfaceRunwayHold:
		return true
	default:
		return false
	}
}

// SurfaceNode is a named place an aircraft can be sent to or stopped at.
type SurfaceNode struct {
	ID   string          `json:"id"`
	Kind SurfaceNodeKind `json:"kind"`
	// Name is what a pilot would call it: "Gate 12" for a stand, "A" for a
	// taxiway intersection. A hold node carries the runway in Runway instead.
	Name string `json:"name,omitempty"`
	// Runway is the runway a holding position protects, named the way it is
	// spoken there. A hold on the approach end of 14/32 is "14": a controller
	// says "hold short of runway one four", never the pavement's chart name.
	Runway       string  `json:"runway,omitempty"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
	// The rest describe a stand, as the field publishes it. Width is the ICAO
	// aerodrome reference code letter of the largest aircraft it takes ("C",
	// "E"); Classes are the kinds of aircraft it takes ("heavy", "jets",
	// "turboprops", "props", "helos", "fighters"); Operation is who uses it
	// ("airline", "cargo", "general_aviation", "military"). All empty where
	// the field says nothing, which is not the same as "takes anything".
	Width     string   `json:"width,omitempty"`
	Classes   []string `json:"classes,omitempty"`
	Operation string   `json:"operation,omitempty"`
}

// SurfaceEdge is one segment an aircraft can taxi along, named by the taxiway a
// pilot would be told to follow down it.
type SurfaceEdge struct {
	From    string `json:"from"`
	To      string `json:"to"`
	Taxiway string `json:"taxiway"`
	// OneWay marks a segment usable only in the From/To direction.
	OneWay bool `json:"one_way,omitempty"`
	// OnRunway marks a segment that is runway pavement. Taxiing along a runway
	// is legal and sometimes the only way across a field, but it is never the
	// first choice, and a controller that cannot tell the difference will route
	// an aircraft down the active.
	OnRunway bool `json:"on_runway,omitempty"`
}

// RunwayEnd is one landing direction, named as it is painted and charted.
type RunwayEnd struct {
	Ident string `json:"ident"`
	// Former is the number the simulator's scenery still paints here, where
	// the navigation cycle has renumbered the runway since. It is never said:
	// it is how a pilot reading a sign is understood.
	Former       string  `json:"former,omitempty"`
	LatitudeDeg  float64 `json:"latitude_deg"`
	LongitudeDeg float64 `json:"longitude_deg"`
}

// NormalizeRunway reduces the many ways a runway is written or transcribed to
// one comparable form: "Runway 7 Left", "07L" and "rwy 7l" are all "07L".
//
// This is the identity of a name rather than a policy choice, which is why it
// lives beside the data instead of inside one controller.
func NormalizeRunway(name string) string {
	// Both ends written together stay a pair, each end with its own letter.
	// "15L/33R" and "15R/33L" are two runways — Toronto's parallels — and a
	// pair reduced to its digits named them both "15/33": one hold on the
	// runway authority for two runways, and a crossing of one read as a
	// departure from the other.
	if first, second, paired := strings.Cut(name, "/"); paired {
		left, right := NormalizeRunway(first), NormalizeRunway(second)
		if left == "" || right == "" {
			return ""
		}
		return left + "/" + right
	}
	upper := strings.ToUpper(strings.TrimSpace(name))
	for _, prefix := range []string{"RUNWAY", "RWY", "RW"} {
		upper = strings.TrimSpace(strings.TrimPrefix(upper, prefix))
	}
	upper = strings.ReplaceAll(upper, " LEFT", "L")
	upper = strings.ReplaceAll(upper, " RIGHT", "R")
	upper = strings.ReplaceAll(upper, " CENTER", "C")
	upper = strings.ReplaceAll(upper, " CENTRE", "C")

	var digits, suffix strings.Builder
	for _, char := range upper {
		switch {
		case char >= '0' && char <= '9':
			digits.WriteRune(char)
		case char == 'L' || char == 'R' || char == 'C':
			suffix.WriteRune(char)
		}
	}
	if digits.Len() == 0 {
		// No number, so no runway. "The active" and "runway centre" carry a
		// letter this would otherwise keep, and a bare "C" must not compare
		// equal to a runway anybody could be cleared onto.
		return ""
	}
	return padRunway(digits.String()) + suffix.String()
}

func padRunway(digits string) string {
	if len(digits) == 1 {
		return "0" + digits
	}
	return digits
}

// Surface is one airport's movement area.
//
// It is a graph rather than a chart because that is the shape of the question a
// ground controller answers: name the taxiways between where an aircraft is and
// where it asked to go, and say where it has to stop. Whatever is needed only
// to draw a map belongs to whatever draws maps.
type Surface struct {
	AirportID string        `json:"airport_id"`
	Name      string        `json:"name,omitempty"`
	Runways   []Runway      `json:"runways,omitempty"`
	Nodes     []SurfaceNode `json:"nodes,omitempty"`
	Edges     []SurfaceEdge `json:"edges,omitempty"`
	// Scenery is the scenery the diagram was read from: the custom scenery
	// package's folder name, or "Global Airports". A cockpit showing other
	// scenery is showing other pavement, and lights placed from this diagram
	// can land on the grass there (Guidance).
	Scenery string `json:"scenery,omitempty"`
}

// FindRunway resolves any of a runway's spoken names to the pavement.
func (s *Surface) FindRunway(name string) (Runway, bool) {
	for _, runway := range s.Runways {
		if runway.Designates(name) {
			return runway, true
		}
	}
	return Runway{}, false
}

// CurrentRunway is what a runway end is called now. A pilot who names one by
// the number on the simulator's own signs, which the cycle has since changed,
// means the end that number used to be; any other name is returned as it came.
func (s *Surface) CurrentRunway(name string) string {
	for _, runway := range s.Runways {
		for _, end := range runway.Ends {
			if sameEnd(end.Ident, name) {
				return name
			}
		}
	}
	for _, runway := range s.Runways {
		if end, found := runway.End(name); found {
			return end.Ident
		}
	}
	return name
}

// Validate rejects a diagram a controller could taxi an aircraft off the edge
// of. It is checked where the data is loaded, so a controller reading a surface
// can rely on its edges and hold points resolving.
func (s *Surface) Validate() error {
	if strings.TrimSpace(s.AirportID) == "" {
		return fmt.Errorf("atc contract: surface airport id is required")
	}
	for _, runway := range s.Runways {
		if len(runway.Ends) != 2 {
			return fmt.Errorf("atc contract: %s runway %q needs exactly two ends", s.AirportID, runway.Name())
		}
		if NormalizeRunway(runway.Ends[0].Ident) == NormalizeRunway(runway.Ends[1].Ident) {
			return fmt.Errorf("atc contract: %s runway %q has two identical ends", s.AirportID, runway.Name())
		}
		for _, end := range runway.Ends {
			if err := checkPosition(s.AirportID, "runway end "+end.Ident, end.LatitudeDeg, end.LongitudeDeg); err != nil {
				return err
			}
		}
	}

	nodes := make(map[string]SurfaceNode, len(s.Nodes))
	for _, node := range s.Nodes {
		if strings.TrimSpace(node.ID) == "" {
			return fmt.Errorf("atc contract: %s has a surface node with no id", s.AirportID)
		}
		if _, exists := nodes[node.ID]; exists {
			return fmt.Errorf("atc contract: %s has duplicate surface node %q", s.AirportID, node.ID)
		}
		if !node.Kind.valid() {
			return fmt.Errorf("atc contract: %s node %q has unknown kind %q", s.AirportID, node.ID, node.Kind)
		}
		if err := checkPosition(s.AirportID, "node "+node.ID, node.LatitudeDeg, node.LongitudeDeg); err != nil {
			return err
		}
		if node.Kind == SurfaceRunwayHold {
			if _, found := s.FindRunway(node.Runway); !found {
				// A hold point protecting a runway the diagram does not contain
				// is the one error that could put an aircraft on pavement
				// nobody is watching.
				return fmt.Errorf("atc contract: %s hold node %q protects unknown runway %q", s.AirportID, node.ID, node.Runway)
			}
		}
		nodes[node.ID] = node
	}

	for _, edge := range s.Edges {
		if _, found := nodes[edge.From]; !found {
			return fmt.Errorf("atc contract: %s edge from unknown node %q", s.AirportID, edge.From)
		}
		if _, found := nodes[edge.To]; !found {
			return fmt.Errorf("atc contract: %s edge to unknown node %q", s.AirportID, edge.To)
		}
		if edge.From == edge.To {
			return fmt.Errorf("atc contract: %s edge %q leaves and arrives at the same node", s.AirportID, edge.From)
		}
	}
	return nil
}

func checkPosition(airport, what string, latitude, longitude float64) error {
	if math.IsNaN(latitude) || math.IsNaN(longitude) || math.IsInf(latitude, 0) || math.IsInf(longitude, 0) {
		return fmt.Errorf("atc contract: %s %s has a non-finite position", airport, what)
	}
	if latitude < -90 || latitude > 90 || longitude < -180 || longitude > 180 {
		return fmt.Errorf("atc contract: %s %s is off the earth", airport, what)
	}
	return nil
}

// Surfaces is the airport-layout port a controller may hold.
//
// It is a port and not a field on WorldView on purpose. A diagram is large, it
// changes on a navdata cycle rather than on a telemetry tick, and copying one
// into every event envelope crossing Redis would bloat the streams and drown
// the journal for a fact that did not change.
type Surfaces interface {
	Surface(ctx context.Context, airportID string) (Surface, bool, error)
}

// SurfacesFunc adapts a function, for tests and small compositions.
type SurfacesFunc func(context.Context, string) (Surface, bool, error)

func (f SurfacesFunc) Surface(ctx context.Context, airportID string) (Surface, bool, error) {
	return f(ctx, airportID)
}

// MetersFrom is how close an aircraft is to the runway, measured from its
// centreline, and whether that can be measured at all.
func (r *Runway) MetersFrom(aircraft AircraftState) (float64, bool) {
	at := aircraft.Position()
	if len(r.Ends) != 2 || !at.Usable() {
		return 0, false
	}
	return at.MetersFromSegment(r.Ends[0].Position(), r.Ends[1].Position()), true
}
