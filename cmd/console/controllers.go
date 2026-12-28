package main

import (
	"context"
	"log/slog"

	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
	"github.com/x-z7a/zoal-atc-console/internal/atis"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// controllerDependencies are the facts and shared resources this console hands
// the seven controllers.
func (c *console) controllerDependencies(data published, language contract.LanguageModel, ground contract.Terrain, day *timetable.Timetable, cfg config) (roles.Dependencies, error) {
	// A second directory over the same dataset, holding the model.
	//
	// Routing's own directory stays model-free: assigning a transcript to a
	// role is a lookup and must never wait on a provider. Reading a field's
	// published position names is a different question with a different
	// answer when it fails, and only a controller naming somebody else's
	// channel asks it.
	//
	// It names only the positions open now: a field's sectors are combined
	// on its first published position while quiet and opened as their
	// channels get busy, in one record every console shares (#1094).
	sectors, err := routing.NewDirectory(data.dataset, routing.DirectoryConfig{
		SectorModel: language,
		Staffing:    redisstore.NewStaffingStore(c.redis), Load: redisstore.NewOccupancyStore(c.redis),
		Handoffs: redisstore.NewCustodyStore(c.redis),
	})
	if err != nil {
		return roles.Dependencies{}, err
	}
	weather := redisstore.NewWeatherStore(c.redis, 0)
	// The field's runways are decided once and recorded, and a change is
	// carried to every position working an aircraft there (#1230).
	field, err := runwayinuse.New(data.dataset, weather, redisstore.NewRunwayDecisionStore(c.redis), runwayinuse.Config{
		Classes:    runwayinuse.AircraftClasses(aircraft.Doc8643(), aircraft.FAACharacteristics()),
		Changed:    runwayinuse.PublishChanges(c.streams, c.log),
		Pictures:   redisstore.NewSurveillancePictureStore(c.redis, 0),
		Departures: recordedDepartures(day),
	}, c.log)
	if err != nil {
		return roles.Dependencies{}, err
	}
	return roles.Dependencies{
		VariedPhrasing: true,
		Model:          language, Surfaces: data.dataset, Airports: navdata.ControllerAirports(data.dataset),
		Nearby:   navdata.ControllerNearby(data.dataset),
		Stations: data.directory, Sectors: sectors,
		Weather: weather,
		Runways: redisstore.NewRunwayStore(c.redis), Airspace: data.directory, Terminal: data.directory,
		Jurisdictions: data.directory,
		Field:         field,
		Plans:         filedPlans(redisstore.NewFlightPlanStore(c.redis, 0)),
		Strips:        redisstore.NewStripStore(c.redis),
		Codes:         redisstore.NewBeaconStore(c.redis),
		Zones:         redisstore.NewZoneStore(c.redis),
		Levels:        redisstore.NewLevelStore(c.redis),
		Landing:       redisstore.NewLandingOrderStore(c.redis),
		Fixes:         navdata.ControllerFixes(data.dataset),
		Declination:   navdata.ControllerDeclination(data.dataset),
		Wake:          aircraft.Doc8643(),
		Settings: contract.FixedSettings{
			contract.SettingOpenLookups:      cfg.OpenLookups,
			contract.SettingPilotsHearPilots: cfg.PilotsHearPilots,
		},
		Sizes:     aircraft.FAACharacteristics(),
		Stands:    redisstore.NewStandStore(c.redis),
		Telephony: airline.Designators(),
		Terrain:   ground,
		ATIS:      terminalInformation(data.dataset, weather, field, redisstore.NewATISStore(c.redis), c.log),
	}, nil
}

// filedPlans is the plan a pilot filed, reduced to what a controller reads off
// a strip, and the points the route passes through. The points are what the
// pilot's own FMS flies, and a controller ending a vector needs them in order
// to say which one is next: out of Haneda AC21 flew past BEKLA on a traffic
// heading, and the route string names no point between BEKLA and PIGAP while
// the airway passes OLBER (P43). Navlog rows that are not places are already
// dropped by the planner's parser.
func filedPlans(store *redisstore.FlightPlanStore) contract.FlightPlans {
	return contract.FlightPlansFunc(func(ctx context.Context, flightID string) (contract.FlightPlan, bool, error) {
		plan, found, err := store.Get(ctx, flightID)
		if err != nil || !found {
			return contract.FlightPlan{}, false, err
		}
		return contract.FlightPlan{
			Destination: plan.Destination, Origin: plan.Origin,
			CruiseAltitudeFt: plan.CruiseAltFt, AircraftICAO: plan.AircraftICAO,
			Route: plan.Route, Fixes: routeFixes(plan.Fixes),
			DepartureRunway: plan.DepartureRunway, ArrivalRunway: plan.ArrivalRunway,
		}, true, nil
	})
}

// routeFixes is the planner's navlog as the controller vocabulary's fixes.
func routeFixes(fixes []flightplan.Fix) []contract.Fix {
	if len(fixes) == 0 {
		return nil
	}
	out := make([]contract.Fix, 0, len(fixes))
	for _, fix := range fixes {
		out = append(out, contract.Fix{Ident: fix.Ident, LatitudeDeg: fix.LatDeg, LongitudeDeg: fix.LonDeg})
	}
	return out
}

// terminalInformation is the ATIS a field is putting out.
//
// None of it is this console's. The weather is the field's own real
// observation and the runway is its own configuration. What is maintained
// here is the information letter.
func terminalInformation(dataset *navdata.Dataset, weather contract.Weather, field contract.Configuration, store *redisstore.ATISStore, log *slog.Logger) contract.ATIS {
	channels := atis.ChannelsFunc(func(ctx context.Context, airportID string) (contract.FrequencyHz, bool, error) {
		airport, found, err := dataset.Airport(ctx, airportID)
		if err != nil || !found {
			return 0, false, err
		}
		for _, published := range airport.Frequencies {
			if published.Service == navdata.ServiceATIS {
				return published.Hz, true, nil
			}
		}
		// A field that publishes no ATIS frequency broadcasts none, which
		// is the one case a controller may say so in.
		return 0, false, nil
	})
	service, err := atis.New(channels, weather, store, atis.ServiceConfig{Field: field})
	if err != nil {
		log.Warn("terminal information is unavailable", "error", err)
		return nil
	}
	return service
}

// recordedDepartures is a field's departures by the timetable, or nil without one.
func recordedDepartures(day *timetable.Timetable) func(context.Context, string) ([]runwayinuse.Departing, error) {
	if day == nil {
		return nil
	}
	return func(ctx context.Context, icao string) ([]runwayinuse.Departing, error) {
		counts, err := day.DepartureCounts(ctx, icao)
		departing := make([]runwayinuse.Departing, len(counts))
		for i, count := range counts {
			departing[i] = runwayinuse.Departing(count)
		}
		return departing, err
	}
}
