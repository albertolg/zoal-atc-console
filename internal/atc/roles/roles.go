// Package roles builds the seven controllers from the facts a console offers.
//
// It is wiring and nothing else: which of a console's ports each role is
// handed. It holds no policy and no state, and no controller imports it — it
// imports them, which is why it is not the contract package and not a
// controller. It exists so there is one answer to "what is each role given".
// The production console and the replay of a recorded flight each used to
// write this out, and the replay's copy had fallen behind: its Delivery was
// handed no route fixes and its Ground no aircraft sizes or wake categories,
// so a replay exercised a thinner facility than the pilot had flown through.
package roles

import (
	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/atc/oceanic"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// Dependencies are the neutral facts a console can offer a controller, one
// port per field.
// Which of them a role holds is the role's own declaration; nothing here
// decides anything, and no controller sees the adapter behind a port.
type Dependencies struct {
	Model    contract.LanguageModel
	Surfaces contract.Surfaces
	Airports contract.Airports
	// Nearby is the fields around a point, for an emergency that has not
	// chosen one.
	Nearby   contract.NearbyAirports
	Stations contract.Stations
	// Sectors is which of a field's several positions for one role works an
	// aircraft where it is. It reads the names the field published them under,
	// so it needs the language model and is absent without one.
	Sectors  contract.Sectors
	Weather  contract.Weather
	Runways  contract.Runways
	Airspace contract.Airspace
	// Terminal is whether a point is inside an airport's own terminal
	// airspace, which is how a terminal position knows an aircraft is still
	// its own.
	Terminal contract.TerminalAreas
	// Jurisdictions is every position whose airspace contains a point, which
	// is how a terminal position knows the sky is still its own where the
	// published volumes overlap.
	Jurisdictions contract.Jurisdictions
	Field         contract.Configuration
	Plans         contract.FlightPlans
	// Strips is the public departure record: one clearance per flight, written
	// by the position that issues them and read by the positions that work the
	// aircraft afterwards.
	Strips contract.Strips
	// Codes is the transponder-code pool, shared across the console because a
	// code has to be unique among the aircraft one radar can see.
	Codes contract.BeaconCodes
	// Zones is shared movement authority over an airport's surface: which
	// pavement a route has already been given. Like the runway and the beacon
	// pool it is a question about every other aircraft, so it cannot live in one
	// flight's private state.
	Zones contract.SurfaceZones
	// Fixes turns a name on a filed route into a place, which is what a vector
	// onto that route is aimed at.
	Fixes contract.Fixes
	// Declination is the magnetic variation anywhere, from the dataset's
	// model where the installation has one.
	Declination contract.Declination
	// Wake is each aircraft type's wake turbulence category, ICAO Doc 8643's.
	Wake contract.WakeCategories
	// Sizes is each aircraft type's published wingspan, the FAA's, which is
	// what decides the gates it fits.
	Sizes contract.AircraftSizes
	// Stands is which gates are held for which flight, shared between consoles
	// so two arrivals are never sent to the same one.
	Stands contract.Stands
	// Telephony is each operator's published radio name, FAA JO 7340.2's: how
	// every role says a callsign, and how the runtime recognises one said.
	Telephony contract.Telephony
	// Levels is the level every aircraft has been assigned, shared between
	// positions so each separates its aircraft from the others' (FAA JO 7110.65
	// 5-5-4, 4-5-1).
	Levels contract.Levels
	// Terrain is the lowest altitude a radar position may assign over the
	// ground, along the whole of a path. Nil is a console with neither the
	// simulator's scenery nor a grid to read.
	Terrain contract.Terrain
	// ATIS is the terminal information a field is broadcasting.
	ATIS contract.ATIS
	// Exchanges is the recent conversation a flight has had with the console,
	// which is what a position explaining "unable" reads to know where the
	// pilot is in their flight.
	Exchanges contract.Exchanges
	// Settings are the operator's runtime switches: whether the open tier of
	// answering runs, per role.
	Settings contract.Settings
	// VariedPhrasing has every role say the sentences that carry no
	// instruction one of the ways its phrasebook allows. Off, which is what
	// a role's own tests run with, every sentence is said exactly as written.
	VariedPhrasing bool
}

// Modules builds the named roles, each from the ports it declares.
func Modules(roles []contract.Role, deps Dependencies) []contract.Module {
	available := map[contract.Role]contract.Module{
		contract.RoleDelivery: delivery.New(delivery.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Airports: deps.Airports,
			Stations: deps.Stations, Sectors: deps.Sectors,
			Weather: deps.Weather, Plans: deps.Plans,
			Field: deps.Field, Strips: deps.Strips, Codes: deps.Codes,
			Airspace: deps.Airspace, Information: deps.ATIS, Telephony: deps.Telephony,
			Fixes: deps.Fixes, Exchanges: deps.Exchanges,
		}),
		contract.RoleGround: ground.New(ground.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Surfaces: deps.Surfaces, Airports: deps.Airports,
			Stations: deps.Stations, Sectors: deps.Sectors,
			Field: deps.Field, Zones: deps.Zones,
			Airspace: deps.Airspace, Telephony: deps.Telephony,
			Sizes: deps.Sizes, Wake: deps.Wake, Stands: deps.Stands,
			Plans: deps.Plans, Exchanges: deps.Exchanges,
		}),
		contract.RoleTower: tower.New(tower.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Surfaces: deps.Surfaces, Runways: deps.Runways,
			Stations: deps.Stations, Sectors: deps.Sectors,
			Weather: deps.Weather, Field: deps.Field, Wake: deps.Wake,
			Telephony: deps.Telephony, Strips: deps.Strips, Fixes: deps.Fixes,
			Airports: deps.Airports, Sizes: deps.Sizes, Jurisdictions: deps.Jurisdictions,
			Plans: deps.Plans, Exchanges: deps.Exchanges, Terrain: deps.Terrain,
		}),
		contract.RoleDeparture: departure.New(departure.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Airports: deps.Airports, Airspace: deps.Airspace,
			Strips: deps.Strips, Fixes: deps.Fixes, Telephony: deps.Telephony,
			Levels: deps.Levels, Sizes: deps.Sizes, Stations: deps.Stations,
			Plans: deps.Plans, Terminal: deps.Terminal, Jurisdictions: deps.Jurisdictions,
			Nearby: deps.Nearby, Surfaces: deps.Surfaces, Wake: deps.Wake,
			Exchanges: deps.Exchanges, Terrain: deps.Terrain, Weather: deps.Weather,
		}),
		contract.RoleApproach: approach.New(approach.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Airports: deps.Airports, Airspace: deps.Airspace,
			Stations: deps.Stations, Sectors: deps.Sectors, Weather: deps.Weather,
			Field: deps.Field, Surfaces: deps.Surfaces, Telephony: deps.Telephony,
			Levels: deps.Levels, Sizes: deps.Sizes, Plans: deps.Plans, Fixes: deps.Fixes,
			Strips: deps.Strips, Jurisdictions: deps.Jurisdictions,
			Exchanges: deps.Exchanges, Terrain: deps.Terrain, Nearby: deps.Nearby,
			Wake: deps.Wake,
		}),
		contract.RoleCenter: center.New(center.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Airspace: deps.Airspace, Strips: deps.Strips, Plans: deps.Plans,
			Airports: deps.Airports, Stations: deps.Stations, Sectors: deps.Sectors,
			Fixes: deps.Fixes, Field: deps.Field, Telephony: deps.Telephony,
			Levels: deps.Levels, Jurisdictions: deps.Jurisdictions,
			Declination: deps.Declination, Exchanges: deps.Exchanges,
			Weather: deps.Weather, Information: deps.ATIS, Settings: deps.Settings,
			Surfaces: deps.Surfaces, Terminal: deps.Terminal, Wake: deps.Wake, Sizes: deps.Sizes,
			Nearby: deps.Nearby, Terrain: deps.Terrain,
		}),
		contract.RoleOceanic: oceanic.New(oceanic.Dependencies{
			VariedPhrasing: deps.VariedPhrasing,
			Model:          deps.Model, Airspace: deps.Airspace, Telephony: deps.Telephony,
			Strips: deps.Strips, Jurisdictions: deps.Jurisdictions,
			Plans: deps.Plans, Exchanges: deps.Exchanges,
		}),
	}
	modules := make([]contract.Module, 0, len(roles))
	for _, role := range roles {
		modules = append(modules, available[role])
	}
	return modules
}
