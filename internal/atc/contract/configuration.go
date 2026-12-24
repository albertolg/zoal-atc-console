package contract

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// RunwayInUse is the runway a field is working for one aircraft, and why.
//
// It is a facility fact rather than any one controller's: every role asking
// about the same aircraft gets the same answer, because the field decides it
// from its own authored flow, its own weather and the aircraft (RunwayQuery),
// never from which controller asks. Reason travels with it because a runway
// chosen from the wind and a runway chosen from the airport's own published
// configuration are different kinds of answer, and an operator reading a log
// should be able to tell which one a pilot was sent to.
type RunwayInUse struct {
	// Runway is the end in use, "07" rather than "07/25".
	Runway string `json:"runway"`
	// Flow names the authored configuration this came from, when one applied.
	Flow string `json:"flow,omitempty"`
	// Reason is why this end and not the other.
	Reason string `json:"reason,omitempty"`
	// DepartureFrequencyHz is the departure frequency the field publishes for
	// departures off this runway in this configuration, or zero where it
	// publishes none. It is the field's answer to which of several departure
	// positions a departure calls, and it depends on the runway rather than
	// on where the aircraft is.
	DepartureFrequencyHz FrequencyHz `json:"departure_frequency_hz,omitempty"`
}

// RunwayOperation is what the aircraft is using the runway for.
type RunwayOperation string

const (
	// RunwayForField asks about the field rather than an aircraft: the
	// flow's first runway, which is what a broadcast names.
	RunwayForField  RunwayOperation = ""
	RunwayDeparture RunwayOperation = "departures"
	RunwayArrival   RunwayOperation = "arrivals"
)

// RunwayQuery is the aircraft a runway is asked for (#1066).
//
// A flow publishes several runways for an operation — Toronto's north-east
// flow departs 05 and 06L and lands 05 and 06R — and which one an aircraft
// gets depends on the aircraft: the uses its class may make, the procedure it
// flies, and for a departure where it is. The flow is the field's, decided
// once from its weather and recorded so it turns only when the wind has
// convincingly moved (#1230); the runway is a function of the query and that
// flow and nothing else, so every role and every console asking about one
// aircraft agrees. A change of flow moves an aircraft that has not yet been
// given a runway, and a role that has given one keeps it in its own state
// until it sees the field has turned.
type RunwayQuery struct {
	Operation RunwayOperation
	// FlightID is the aircraft. An arrival's runway is chosen from it, so it
	// stays put while the aircraft moves.
	FlightID string
	// AircraftType is the ICAO designator, for the classes a use is for.
	AircraftType string
	// Position is where the aircraft is, where known. A departure is given
	// the nearest runway that will take it.
	Position *geo.Point
	// Procedure is a SID or STAR the aircraft flies or asked for. Only the
	// runways it serves are offered, where it serves any of them.
	Procedure string
	// Runway is the end the aircraft planned to use. Where the flow uses it
	// for the operation it is the answer, because a field departing 05 and
	// 06L has no reason to move an aircraft planned off 06L onto 05; where
	// it does not, it says nothing and the aircraft is given one as if it
	// had planned none.
	Runway string
}

// Filed is the query about airport asked with what the aircraft filed: the
// runway it planned at that end and the procedure its route begins or ends
// with, each only where the query does not already say one. A departure takes
// them only at the plan's origin and an arrival only at its destination, so a
// question about some other field is not answered with this one's runway.
// Every role asks with the same filed plan, so they all give one aircraft the
// same runway.
func (q *RunwayQuery) Filed(plan FlightPlan, airport string) RunwayQuery {
	out := *q
	var end, runway, procedure string
	switch out.Operation {
	case RunwayDeparture:
		end, runway, procedure = plan.Origin, plan.DepartureRunway, FiledDeparture(plan.Route)
	case RunwayArrival:
		end, runway, procedure = plan.Destination, plan.ArrivalRunway, FiledArrival(plan.Route)
	default:
		return out
	}
	if end = strings.TrimSpace(end); end != "" && !strings.EqualFold(end, strings.TrimSpace(airport)) {
		return out
	}
	if strings.TrimSpace(out.Runway) == "" {
		out.Runway = strings.TrimSpace(runway)
	}
	if strings.TrimSpace(out.Procedure) == "" {
		out.Procedure = procedure
	}
	return out
}

// FiledQuery is the query asked with the plan the flight filed, where there
// is one. A plan that cannot be read leaves the query as it was: the aircraft
// is given a runway as if it had planned none, which is what it was given
// before plans carried runways.
func FiledQuery(ctx context.Context, plans FlightPlans, flightID, airport string, q RunwayQuery) RunwayQuery {
	if plans == nil || strings.TrimSpace(flightID) == "" {
		return q
	}
	plan, found, err := plans.FlightPlan(ctx, flightID)
	if err != nil || !found {
		return q
	}
	return q.Filed(plan, airport)
}

// FiledDeparture is the first element of a route string, which is where a
// departure procedure is written ("GOPUP4 HOCKE DCT ..."). It is a candidate
// and not a finding: the field decides whether it names a procedure it
// publishes, and a fix or an airway names none.
func FiledDeparture(route string) string {
	tokens := routeTokens(route)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[0]
}

// FiledArrival is the last element of a route string, where an arrival is
// written ("... DCT WYNDE WYNDE2").
func FiledArrival(route string) string {
	tokens := routeTokens(route)
	if len(tokens) == 0 {
		return ""
	}
	return tokens[len(tokens)-1]
}

// routeTokens are a route string's elements without its DCTs, each cut at a
// transition or runway suffix ("GOPUP4.HOCKE", "GOPUP4/06L").
func routeTokens(route string) []string {
	var out []string
	for token := range strings.FieldsSeq(strings.ToUpper(route)) {
		if i := strings.IndexAny(token, "./"); i >= 0 {
			token = token[:i]
		}
		if token == "" || token == "DCT" {
			continue
		}
		out = append(out, token)
	}
	return out
}

// DepartureQuery is the runway question for the aircraft an input is about,
// as a departure.
func DepartureQuery(input Input) RunwayQuery { return queryOf(input, RunwayDeparture) }

// ArrivalQuery is the runway question for the aircraft an input is about, as
// an arrival.
func ArrivalQuery(input Input) RunwayQuery { return queryOf(input, RunwayArrival) }

func queryOf(input Input, operation RunwayOperation) RunwayQuery {
	query := RunwayQuery{Operation: operation, FlightID: input.Flight.ID,
		AircraftType: input.World.Ownship.AircraftType}
	if own := input.World.Ownship; own.LatitudeDeg != 0 || own.LongitudeDeg != 0 {
		at := own.Position()
		query.Position = &at
	}
	return query
}

// Configuration is how a field is being run.
//
// A field with no answer is the ordinary case rather than a failure: an airport
// with no authored flows, whose weather nothing has reported, is a field the
// console cannot choose a runway for, and a controller asks the pilot instead
// of sending them to one it made up.
type Configuration interface {
	InUse(ctx context.Context, airportID string, query RunwayQuery) (RunwayInUse, bool, error)
}

// ConfigurationFunc adapts a function, for tests and small compositions: a
// field with one runway for every aircraft, whatever the query.
type ConfigurationFunc func(context.Context, string) (RunwayInUse, bool, error)

func (f ConfigurationFunc) InUse(ctx context.Context, airportID string, _ RunwayQuery) (RunwayInUse, bool, error) {
	return f(ctx, airportID)
}
