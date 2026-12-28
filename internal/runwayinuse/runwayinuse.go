// Package runwayinuse decides which runway a field is using, and which of its
// runways an aircraft there is given.
//
// Three things decide the field's configuration: its own authored flows, its
// own latest observation, and its published approaches or the table of
// preferences where the wind is too light to choose (Select). The decision is
// made once and recorded (Settle): the field turns round when the wind has
// convincingly moved rather than with each report, and every console reads the
// one decision. Which runway of that configuration an aircraft gets is worked
// out for the aircraft (pickUse), because that is a question about the
// aircraft. An arrival is not given a runway an aircraft has stopped on
// (blocked.go).
//
// It is a facility fact rather than a controller's opinion, so every role asks
// here (contract.Configuration) and gets one answer.
package runwayinuse

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Decisions keeps each field's decided configuration.
type Decisions interface {
	// Decided is the field's decision and the revision it was recorded at.
	Decided(ctx context.Context, icao string) (Decision, int64, bool, error)
	// Decide records next only if the decision is still at revision (zero:
	// none recorded), and says whether it did.
	Decide(ctx context.Context, icao string, revision int64, next Decision) (bool, error)
}

// Config is what a console may add to the decision.
type Config struct {
	// Classes says what an aircraft type is to a flow's runway uses
	// (AircraftClasses). Nil filters nothing.
	Classes func(ctx context.Context, designator string) string
	// Changed is told when an observation turns a field, once, by the console
	// whose decision was recorded (PublishChanges). Nil tells nobody.
	Changed func(context.Context, Change)
	// Pictures is the traffic a stopped aircraft is seen on a runway in
	// (blocked.go). Nil never looks.
	Pictures Pictures
	// Departures is the recorded departures of a field, which say which of its parallels
	// has room (departure_spread.go). It answers the same as long as the console runs.
	// Nil says nothing.
	Departures func(ctx context.Context, icao string) ([]Departing, error)
	// Now is the clock Pictures are dated by.
	Now func() time.Time
}

// Fields answers which runway each field is using, for the aircraft asking
// (contract.RunwayQuery). The first console to ask after a new observation
// weighs it.
type Fields struct {
	dataset      *navdata.Dataset
	observations contract.Weather
	decisions    Decisions
	config       Config
	log          *slog.Logger
	// departing is what each field's departures need, by airport.
	departing sync.Map
}

var _ contract.Configuration = (*Fields)(nil)

func New(dataset *navdata.Dataset, observations contract.Weather, decisions Decisions, cfg Config, log *slog.Logger) (*Fields, error) {
	if dataset == nil || observations == nil || decisions == nil {
		return nil, fmt.Errorf("runwayinuse: a dataset, observations and recorded decisions are required")
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	if log == nil {
		log = slog.Default()
	}
	return &Fields{dataset: dataset, observations: observations, decisions: decisions, config: cfg, log: log}, nil
}

func (f *Fields) InUse(ctx context.Context, icao string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	airport, found, err := f.dataset.Airport(ctx, icao)
	if err != nil || !found || len(airport.Surface.Runways) == 0 {
		return contract.RunwayInUse{}, false, err
	}
	preference := preferences[strings.ToUpper(strings.TrimSpace(icao))]
	airport = withUses(airport, preference.Uses)
	observation, reported, err := f.observations.Observed(ctx, icao)
	if err != nil {
		return contract.RunwayInUse{}, false, err
	}
	preferred := calmWindPreferred(icao, ApproachPreference(airport.Procedures))
	decided, chosen, err := f.decide(ctx, icao, func(flow string) (Choice, bool) {
		return Select(observation, reported, withWindLimits(airport, preference.Winds, observation, flow), airport.Surface.Runways, preferred)
	}, observation, reported, airport)
	if err != nil {
		return contract.RunwayInUse{}, false, err
	}
	if !chosen {
		return contract.RunwayInUse{}, false, nil
	}
	choice := decided.Choice
	inUse := contract.RunwayInUse{
		Runway: choice.Ident, Flow: choice.Flow, Reason: choice.Reason,
		DepartureFrequencyHz: departureFrequency(airport.Flows, choice.Flow, choice.Ident),
		Arrivals:             landedOn(airport, choice.Flow),
	}
	if query.Operation == contract.RunwayForField {
		inUse.Landing = namedFor(airport, choice.Flow, contract.RunwayArrival)
		inUse.Departing = namedFor(airport, choice.Flow, contract.RunwayDeparture)
	}
	class := ""
	if f.config.Classes != nil && strings.TrimSpace(query.AircraftType) != "" {
		class = f.config.Classes(ctx, strings.TrimSpace(query.AircraftType))
	}
	comesFrom := f.comesFrom(ctx, airport, query)
	if use, picked := pickUse(airport, choice.Flow, query, class, nil, comesFrom); picked {
		if query.Operation == contract.RunwayArrival {
			on := f.pavement(ctx, icao, airport, decided)
			avoided := func(end string) bool { return on.avoids(pavementOf(airport, end), query.FlightID) }
			if avoided(use.Runway) {
				if other, _ := pickUse(airport, choice.Flow, query, class, avoided, comesFrom); other.Runway != use.Runway {
					inUse.Reason += ", an aircraft had stopped on " + use.Runway
					use = other
				}
			}
			if query.FlightID != "" {
				inUse.Others = othersFrom(airport, usesFor(airport, choice.Flow, query, class, avoided), use.Runway, avoided, comesFrom)
			}
		}
		if query.Operation == contract.RunwayDeparture {
			use = f.onItsSide(ctx, airport, choice.Flow, query, class, use)
		}
		inUse.Runway = use.Runway
		inUse.Reason += ", " + string(query.Operation) + " runway for this aircraft"
		if query.Operation == contract.RunwayDeparture && use.FrequencyHz != 0 {
			inUse.DepartureFrequencyHz = use.FrequencyHz
		}
	}
	return inUse, true, nil
}

// decide is the field's recorded configuration after weighing this
// observation. choose is what the observation alone would choose, for a field that is
// using the flow it is given. Two consoles weighing one observation reach one decision, so
// the one that loses the race reads the winner's.
func (f *Fields) decide(ctx context.Context, icao string, choose func(flow string) (Choice, bool),
	observation contract.Observation, reported bool, airport *navdata.Airport) (Decision, bool, error) {
	var fresh Choice
	var chosen bool
	for range 3 {
		current, revision, held, err := f.decisions.Decided(ctx, icao)
		if err != nil {
			return Decision{}, false, err
		}
		fresh, chosen = choose(current.Flow)
		next, write, change := Settle(current, held, fresh, chosen, observation, reported, airport.Flows, airport.Surface.Runways)
		if !write {
			// Either the decision has weighed this observation already, or
			// there is none and nothing to make one from.
			return next, next.Ident != "", nil
		}
		recorded, err := f.decisions.Decide(ctx, icao, revision, next)
		if err != nil {
			return Decision{}, false, err
		}
		if !recorded {
			continue
		}
		if change != nil && f.config.Changed != nil {
			f.config.Changed(ctx, Change{
				Airport: strings.ToUpper(strings.TrimSpace(icao)), From: change.From.Ident, To: change.To.Ident,
				Flow: change.To.Flow, Reason: change.To.Reason, At: change.At,
			})
		}
		return next, true, nil
	}
	// Three races lost in a row: answer this observation's own choice and let
	// the next question settle it.
	return Decision{Choice: fresh}, chosen, nil
}
