package flightreplay

import (
	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/runwayinuse"
)

// The facts the seven roles are given, assembled the way `cmd/console`
// assembles them.
//
// It is deliberately the same set and not a reduced one. A replay that handed
// controllers a thinner world than production would be exercising a different
// facility, and the whole point is that the path under test is the path a pilot
// flew.
func controllerDependencies(dataset *navdata.Dataset, directory *routing.Directory,
	sectors *routing.Directory, observations *redisstore.WeatherStore,
	shared *redisstore.Client, language contract.LanguageModel,
	filed contract.FlightPlans, ground contract.Terrain, replay *clock) (roles.Dependencies, error) {

	// Decided and recorded as the console's is, so a replay flies the runway
	// changes the flight did.
	field, err := runwayinuse.New(dataset, observations, redisstore.NewRunwayDecisionStore(shared), runwayinuse.Config{
		Classes:  runwayinuse.AircraftClasses(aircraft.Doc8643(), aircraft.FAACharacteristics()),
		Changed:  runwayinuse.PublishChanges(redisstore.NewStreams(shared), nil),
		Pictures: redisstore.NewSurveillancePictureStore(shared, 0), Now: replay.Now,
	}, nil)
	if err != nil {
		return roles.Dependencies{}, err
	}
	return roles.Dependencies{
		VariedPhrasing: true,
		Model:          language,
		Surfaces:       dataset,
		Airports:       navdata.ControllerAirports(dataset),
		Nearby:         navdata.ControllerNearby(dataset),
		Stations:       directory,
		Sectors:        sectors,
		Airspace:       directory,
		Terminal:       directory,
		Jurisdictions:  directory,
		Weather:        observations,
		Runways:        &replayRunways{store: redisstore.NewRunwayStore(shared), clock: replay},
		Field:          field,
		Strips:         redisstore.NewStripStore(shared),
		Codes:          redisstore.NewBeaconStore(shared),
		Zones:          &replayZones{store: redisstore.NewZoneStore(shared), clock: replay},
		Levels:         redisstore.NewLevelStore(shared),
		Landing:        redisstore.NewLandingOrderStore(shared),
		Fixes:          navdata.ControllerFixes(dataset),
		Declination:    navdata.ControllerDeclination(dataset),
		Plans:          filed,
		Terrain:        ground,
		// Published tables, the same ones production reads.
		Wake:      aircraft.Doc8643(),
		Sizes:     aircraft.FAACharacteristics(),
		Telephony: airline.Designators(),
		Stands:    &replayStands{store: redisstore.NewStandStore(shared), clock: replay},
		// ATIS is the one port a replay is still not given: the information
		// letter advances with observations on the wall clock.
	}, nil
}
