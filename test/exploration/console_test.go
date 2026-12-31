//go:build explore

package exploration_test

import (
	"context"
	"encoding/json"
	"math"
	"os"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/exploration"
)

// The console, flown by button with no model, from every state it can reach.
//
// These are the seven production modules wired the way cmd/console wires them,
// working one field, with every coordination carried between them at once the
// way the activation carrier does. The pilot presses what the position they
// are tuned to offers and tunes the frequency they are given; the aircraft
// moves on only once it has been told to. A state from which the flight can no
// longer reach its end is a dead end.

const (
	consoleDelivery contract.FrequencyHz = 121000000
	consoleCentre   contract.FrequencyHz = 132850000
	consoleApproach contract.FrequencyHz = 119000000
)

var cyowField = contract.Airport{
	ICAO: "CYOW", Name: "Ottawa", City: "Ottawa", Country: "CAN",
	LatitudeDeg: 45.3225, LongitudeDeg: -75.6692, ElevationFt: 374,
	TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
}

var cyyzField = contract.Airport{
	ICAO: "CYYZ", Name: "Toronto Pearson", City: "Toronto", Country: "CAN",
	LatitudeDeg: 43.6772, LongitudeDeg: -79.6306, ElevationFt: 569,
	TransitionAltitudeFt: 18000, TransitionLevelFt: 18000,
}

var consolePositions = []contract.StationView{
	{ID: "CYOW_DEL", Facility: "CYOW", Name: "Ottawa Clearance", Role: contract.RoleDelivery, FrequencyHz: consoleDelivery, Country: "CAN"},
	{ID: "CYOW_GND", Facility: "CYOW", Name: "Ottawa Ground", Role: contract.RoleGround, FrequencyHz: groundChannel, Country: "CAN"},
	{ID: "CYOW_TWR", Facility: "CYOW", Name: "Ottawa Tower", Role: contract.RoleTower, FrequencyHz: towerChannel, Country: "CAN"},
	{ID: "CYOW_DEP", Facility: "CYOW", Name: "Ottawa Departure", Role: contract.RoleDeparture, FrequencyHz: departureChannel, Country: "CAN"},
	{ID: "CYOW_APP", Facility: "CYOW", Name: "Ottawa Arrival", Role: contract.RoleApproach, FrequencyHz: consoleApproach, Country: "CAN"},
	{ID: "CZUL_CTR", Facility: "CZUL", Name: "Montreal Center", Role: contract.RoleCenter, FrequencyHz: consoleCentre, Country: "CAN"},
}

func consolePosition(role contract.Role) contract.StationView {
	for _, station := range consolePositions {
		if station.Role == role {
			return station
		}
	}
	panic("no position for " + string(role))
}

// terminal is Ottawa's terminal area: 25 miles and 12,000 feet, the centre
// above and beyond it.
func terminal(latitude, longitude, altitudeFt float64) bool {
	point := geo.At(latitude, longitude)
	return point.DistanceNM(cyowField.Position()) <= 25 && altitudeFt <= 12000
}

// consoleDependencies is the field's facts. The terminal area is worked by Departure
// for a flight leaving and by Arrival for one coming in, as a facility splits
// one volume by direction.
func consoleDependencies(shared *exploration.Shared, terminalRole contract.Role, plan contract.FlightPlan) roles.Dependencies {
	owner := func(latitude, longitude, altitudeFt float64) contract.StationView {
		if terminal(latitude, longitude, altitudeFt) {
			return consolePosition(terminalRole)
		}
		return consolePosition(contract.RoleCenter)
	}
	return roles.Dependencies{
		Model: &contract.AbsentModel{},
		Surfaces: contract.SurfacesFunc(func(_ context.Context, airport string) (contract.Surface, bool, error) {
			return cyow(), airport == "CYOW", nil
		}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			switch icao {
			case "CYOW":
				return cyowField, true, nil
			case "CYYZ":
				return cyyzField, true, nil
			}
			return contract.Airport{}, false, nil
		}),
		Stations: contract.StationsFunc(func(_ context.Context, facility string) ([]contract.StationView, error) {
			var out []contract.StationView
			for _, station := range consolePositions {
				if station.Facility == facility {
					out = append(out, station)
				}
			}
			return out, nil
		}),
		Airspace: contract.AirspaceFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) (contract.StationView, bool, error) {
			return owner(latitude, longitude, altitudeFt), true, nil
		}),
		Jurisdictions: contract.JurisdictionsFunc(func(_ context.Context, latitude, longitude, altitudeFt float64) ([]contract.StationView, error) {
			if terminal(latitude, longitude, altitudeFt) {
				return []contract.StationView{consolePosition(terminalRole)}, nil
			}
			return []contract.StationView{consolePosition(contract.RoleCenter)}, nil
		}),
		Terminal: contract.TerminalAreasFunc(func(_ context.Context, airport string, latitude, longitude, altitudeFt float64) (bool, error) {
			return airport == "CYOW" && terminal(latitude, longitude, altitudeFt), nil
		}),
		Field: contract.ConfigurationFunc(func(_ context.Context, airport string) (contract.RunwayInUse, bool, error) {
			if airport != "CYOW" {
				return contract.RunwayInUse{}, false, nil
			}
			return contract.RunwayInUse{Runway: "25", DepartureFrequencyHz: departureChannel}, true, nil
		}),
		Weather: contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
			if station != "CYOW" {
				return contract.Observation{}, false, nil
			}
			return contract.Observation{
				Station: "CYOW", ObservedAt: time.Date(2026, 1, 1, 11, 52, 0, 0, time.UTC),
				Wind: contract.Wind{DirectionDeg: 250, SpeedKts: 8}, CAVOK: true,
				AltimeterInHg: 29.92, AltimeterHPa: 1013.2, AltimeterUnit: contract.PressureInHg,
			}, true, nil
		}),
		Plans: contract.FlightPlansFunc(func(context.Context, string) (contract.FlightPlan, bool, error) {
			return plan, true, nil
		}),
		Runways:   shared.Runways(),
		Strips:    shared.Strips(),
		Codes:     shared.Codes(),
		Zones:     shared.Zones(),
		Levels:    shared.Levels(),
		Stands:    shared.Stands(),
		Exchanges: shared.Exchanges(),
	}
}

func onGround(where string) contract.WorldView {
	world := at(where)
	world.Ownship.AircraftType = "A320"
	return world
}

func aloft(miles, bearingDeg, altitudeFt float64) contract.WorldView {
	world := from(cyowField, miles, bearingDeg, altitudeFt)
	world.Ownship.AircraftType = "A320"
	return world
}

// heard is a flag learnt from an element a station instructed.
func heard(name, station string, match func(contract.Element) bool) exploration.Flag {
	return exploration.Flag{Name: name, Station: station, Heard: match}
}

// kind matches an element of any of the kinds.
func kind(kinds ...contract.ElementKind) func(contract.Element) bool {
	return func(e contract.Element) bool {
		for _, k := range kinds {
			if e.Kind == k {
				return true
			}
		}
		return false
	}
}

// taxiToRunway is a taxi to a runway, or carrying on with one.
func taxiToRunway(e contract.Element) bool {
	return e.Kind == contract.ElementTaxi && e.Runway != "" || e.Kind == contract.ElementContinueTaxi
}

// taxiToGate is a taxi to a stand.
func taxiToGate(e contract.Element) bool {
	return e.Kind == contract.ElementTaxi && e.Runway == "" && e.Fix != ""
}

// toGround is a hand-off back to Ground.
func toGround(e contract.Element) bool {
	return e.Kind == contract.ElementContact && e.Station == string(contract.RoleGround)
}

// cancelled is a flag that something instructed later takes back.
func cancelled(flag exploration.Flag, match func(contract.Element) bool) exploration.Flag {
	flag.Cancelled = match
	return flag
}

// goingAround is a go-around by anybody: Tower's instruction, the missed
// approach it gives a pilot going around, or the pilot's own call.
var goingAround = kind(contract.ElementGoAround)

// pilotGoingAround is the pilot's own call that they are going around.
const pilotGoingAround = "going_around"

// goneAround is a flag the pilot's own go-around takes back.
func goneAround(flag exploration.Flag) exploration.Flag {
	flag.CancelledBy = append(flag.CancelledBy, pilotGoingAround)
	return flag
}

// leg is one controller's part of a flight, finished when the pilot is with
// the next one.
type leg struct {
	name string
	done func(exploration.View) bool
	// prefer is the plain way to finish, which the next leg starts from.
	prefer func(exploration.View) bool
}

// flown explores a flight one leg at a time. Each leg is every state the
// console can reach from the moment the leg before it finished the plain way —
// its shortest path — to the moment this one hands the aircraft on, and none
// of them may be a dead end.
//
// Taken whole, the flight is the product of every position's memory: what
// Center remembers about the levels it gave is still there, still getting
// position reports, while Arrival works the approach. That product is finite
// and runs to millions of states. A leg holds the positions behind it to the
// one way they handed the aircraft over, which is what makes a leg small
// enough to be covered on every build.
func flown(t *testing.T, console exploration.Console, legs []leg) {
	t.Helper()
	var prefix []string
	reached := map[string]bool{}
	for _, l := range legs {
		console := console
		console.Prefix, console.Goal, console.Prefer = prefix, l.done, l.prefer
		report, err := exploration.Run(context.Background(), console)
		require.NoError(t, err, l.name)
		t.Logf("%s: %s", l.name, report.String())
		require.True(t, report.Complete, "%s: the space was not covered in %d states", l.name, console.MaxStates)
		require.Empty(t, report.Failures, l.name)
		require.NotZero(t, report.Goals, "%s: no state finishes the leg", l.name)
		require.Empty(t, report.DeadEnds, l.name)
		for _, station := range console.Positions {
			if !contains(report.Unreached, station.ID) {
				reached[station.ID] = true
			}
		}
		prefix = prefix[:0:0]
		for _, step := range report.Finish {
			prefix = append(prefix, step.Event)
		}
		if path, err := json.Marshal(prefix); err == nil {
			t.Logf("%s finished by: %s", l.name, path)
		}
	}
	_ = reached
}

// offers is a menu holding the call.
func offers(menu contract.Menu, key string) bool {
	for _, item := range menu.Items {
		if item.Key == key {
			return true
		}
	}
	return false
}

func contains(values []string, value string) bool {
	for _, candidate := range values {
		if candidate == value {
			return true
		}
	}
	return false
}

// A departure from the gate at Ottawa to the centre: Clearance, Ground, Tower,
// Departure and Montreal Center.
func departureConsole() exploration.Console {
	return exploration.Console{
		Build: func(shared *exploration.Shared) []contract.Module {
			return roles.Modules(contract.Roles, consoleDependencies(shared, contract.RoleDeparture,
				contract.FlightPlan{Origin: "CYOW", Destination: "CYYZ", CruiseAltitudeFt: 23000}))
		},
		Positions: consolePositions,
		Flight:    contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		Tuned:     "CYOW_DEL",
		Start:     "gate",
		Places: map[string]exploration.Place{
			// The route to 25 crosses 14, and nobody crosses a runway without
			// being told to.
			"gate":     {World: onGround("gate12"), Next: []exploration.Move{{To: "taxiing", Needs: []string{"taxi"}}}},
			"taxiing":  {World: onGround("a2"), Next: []exploration.Move{{To: "hold14", Needs: []string{"taxi"}}, {To: "gate", Needs: []string{"to gate"}}}},
			"hold14":   {World: onGround("hold14"), Next: []exploration.Move{{To: "crossing", Needs: []string{"cross"}}, {To: "taxiing", Needs: []string{"to gate"}}}},
			"crossing": {World: onGround("on1432"), Next: []exploration.Move{{To: "crossed"}}},
			"crossed":  {World: onGround("a4"), Next: []exploration.Move{{To: "hold25", Needs: []string{"taxi"}}, {To: "east14", Needs: []string{"to gate"}}}},
			// Sent back to the gate from beyond 14: short of it from the other
			// side, and across again once Tower says so.
			"east14":     {World: onGround("east14"), Next: []exploration.Move{{To: "recrossing", Needs: []string{"cross"}}}},
			"recrossing": {World: onGround("on1432"), Next: []exploration.Move{{To: "taxiing"}}},
			"hold25":     {World: onGround("hold25"), Next: []exploration.Move{{To: "airborne", Needs: []string{"takeoff"}}, {To: "crossed", Needs: []string{"to gate"}}}},
			"airborne":   {World: aloft(1, 250, 1500), Next: []exploration.Move{{To: "climbing"}}},
			// Cleared to 12,000 with the IFR clearance, which is the top of the
			// terminal area: the climb to it needs nobody to say it again.
			"climbing": {World: aloft(8, 250, 5000), Next: []exploration.Move{{To: "leaving"}}},
			"leaving":  {World: aloft(28, 250, 12000), Next: []exploration.Move{{To: "enroute", Needs: []string{"centre climb"}}}},
			"enroute":  {World: aloft(60, 250, 23000)},
		},
		Flags: []exploration.Flag{
			cancelled(heard("taxi", "CYOW_GND", taxiToRunway), taxiToGate),
			cancelled(heard("to gate", "CYOW_GND", taxiToGate), taxiToRunway),
			{Name: "read back", Station: "CYOW_GND", ReadBack: true},
			cancelled(heard("cross", "CYOW_TWR", kind(contract.ElementCrossRunway)), toGround),
			// That a crossing was given at all, for the leg that ends with it.
			heard("crossed once", "CYOW_TWR", kind(contract.ElementCrossRunway)),
			// "Cancel takeoff clearance" is said with "hold position" (3-7-2).
			cancelled(heard("takeoff", "CYOW_TWR", kind(contract.ElementClearedTakeoff)), kind(contract.ElementHoldPosition)),
			heard("centre", "CZUL_CTR", kind(contract.ElementIdentified)),
			heard("centre climb", "CZUL_CTR", kind(contract.ElementClimb)),
		},
		Skip: []string{"radio_check"},
		// The last call heard and the last transmission lost, kept for the
		// record. No policy reads the second, and the first goes only into
		// Ground's prompt, which a pressed button never reaches. Center's
		// deviation calls (C132) multiplied the climb by both.
		Forget:    []string{"lastIntent", "lastDeliveryFailure"},
		Options:   2,
		Squawks:   true,
		Failures:  true,
		MaxStates: 2000000,
	}
}

func TestConsoleDepartureHasNoDeadEnds(t *testing.T) {
	flown(t, departureConsole(), []leg{
		{"clearance", func(v exploration.View) bool { return v.Tuned == "CYOW_GND" }, nil},
		{"taxi", func(v exploration.View) bool { return v.Tuned == "CYOW_TWR" }, func(v exploration.View) bool {
			return v.Place == "hold14" && v.Flags["read back"]
		}},
		{"crossing", func(v exploration.View) bool { return v.Tuned == "CYOW_GND" && v.Flags["crossed once"] }, func(v exploration.View) bool {
			return v.Place == "crossed"
		}},
		{"to 25", func(v exploration.View) bool { return v.Tuned == "CYOW_TWR" }, func(v exploration.View) bool {
			return v.Place == "hold25"
		}},
		{"takeoff", func(v exploration.View) bool { return v.Tuned == "CYOW_DEP" }, func(v exploration.View) bool {
			return v.Flags["takeoff"]
		}},
		{"climb", func(v exploration.View) bool {
			return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
		}, nil},
	})
}

// inbound is the aircraft a distance and bearing from the field, pointing at
// it.
func inbound(miles, bearingDeg, altitudeFt float64) contract.WorldView {
	world := aloft(miles, bearingDeg, altitudeFt)
	world.Ownship.HeadingDeg = math.Mod(bearingDeg+180, 360)
	world.Ownship.GroundspeedKts = 250
	return world
}

// besideFinal is an arrival out along 25's final and beside it on the south,
// the side it comes in from, flying a true heading. The final runs out from the
// threshold on 057 true.
func besideFinal(outNM, southNM, headingDeg float64) contract.WorldView {
	threshold := contract.Airport{LatitudeDeg: 45.3283, LongitudeDeg: -75.6489}
	bearing := 57 + math.Atan2(southNM, outNM)*180/math.Pi
	world := from(threshold, math.Hypot(outNM, southNM), bearing, 4000)
	world.Ownship.AircraftType = "A320"
	world.Ownship.HeadingDeg = headingDeg
	world.Ownship.GroundspeedKts = 210
	return world
}

// headed matches a heading from one magnetic bearing up to another, which may
// be past north.
func headed(from, to int) func(contract.Element) bool {
	return func(e contract.Element) bool {
		if e.Kind != contract.ElementFlyHeading || e.Heading == nil {
			return false
		}
		heading := *e.Heading % 360
		return from <= heading && heading < to || heading+360 < to
	}
}

// either matches what one or the other does.
func either(one, other func(contract.Element) bool) func(contract.Element) bool {
	return func(e contract.Element) bool { return one(e) || other(e) }
}

// rolling is the aircraft on 07/25 after touching down on 25.
func rolling() contract.WorldView {
	return contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: 45.32075, LongitudeDeg: -75.6651, OnGround: true,
		HeadingDeg: 250, GroundspeedKts: 60, AircraftType: "A320",
	}}
}

// An arrival into Ottawa from the centre to the gate: Montreal Center, Ottawa
// Arrival, Tower and Ground.
func arrivalConsole() exploration.Console {
	return arrivalConsoleFiled(contract.FlightPlan{Origin: "CYYZ", Destination: "CYOW", CruiseAltitudeFt: 23000})
}

// arrivalConsoleFiled is the arrival with a plan of the test's choosing.
func arrivalConsoleFiled(plan contract.FlightPlan) exploration.Console {
	return exploration.Console{
		Build: func(shared *exploration.Shared) []contract.Module {
			return roles.Modules(contract.Roles, consoleDependencies(shared, contract.RoleApproach, plan))
		},
		Positions: consolePositions,
		Flight:    contract.FlightView{ID: "flight-1", Callsign: "TEST123"},
		Tuned:     "CZUL_CTR",
		Start:     "cruise",
		Places: map[string]exploration.Place{
			"cruise":     {World: inbound(60, 70, 23000), Next: []exploration.Move{{To: "descending", Needs: []string{"descend"}}}},
			"descending": {World: inbound(32, 70, 13000), Next: []exploration.Move{{To: "terminal"}}},
			"terminal": {World: inbound(18, 70, 9000), Next: []exploration.Move{
				{To: "final", Needs: []string{"approach"}}, {To: "downwind", Needs: []string{"downwind"}}}},
			// On the heading Arrival gave: a downwind for 25, beside the final
			// and inside the distance the field is seen from (#1109).
			"downwind": {World: besideFinal(8, 4, 57), Next: []exploration.Move{
				{To: "final", Needs: []string{"approach"}}, {To: "downwind end"}}},
			// Flown on to where its base is due, and turned only when told.
			"downwind end": {World: besideFinal(13, 4, 57), Next: []exploration.Move{
				{To: "final", Needs: []string{"approach"}}, {To: "base", Needs: []string{"base"}}}},
			"base":  {World: besideFinal(13.5, 2.5, 327), Next: []exploration.Move{{To: "final", Needs: []string{"approach"}}}},
			"final": {World: inbound(6, 70, 2000), Next: []exploration.Move{{To: "short"}}},
			"short": {World: inbound(2, 70, 900), Next: []exploration.Move{{To: "landed", Needs: []string{"landing"}}, {To: "missed", Needs: []string{"around"}}}},
			// Gone around: past the field on runway heading, and back to Arrival.
			"missed":  {World: aloft(3, 250, 3000), Next: []exploration.Move{{To: "terminal"}}},
			"landed":  {World: rolling(), Next: []exploration.Move{{To: "vacated"}}},
			"vacated": {World: onGround("a4"), Next: []exploration.Move{{To: "hold14", Needs: []string{"taxi"}}}},
			// The gate is on the other side of 14, and nobody crosses a runway
			// without being told to.
			"hold14":   {World: onGround("east14"), Next: []exploration.Move{{To: "crossing", Needs: []string{"cross"}}}},
			"crossing": {World: onGround("on1432"), Next: []exploration.Move{{To: "crossed"}}},
			"crossed":  {World: onGround("a2"), Next: []exploration.Move{{To: "gate", Needs: []string{"taxi"}}}},
			"gate":     {World: onGround("gate12")},
		},
		Flags: []exploration.Flag{
			heard("descend", "CZUL_CTR", kind(contract.ElementDescend, contract.ElementDescendVia)),
			goneAround(cancelled(heard("approach", "CYOW_APP", kind(contract.ElementClearedApproach, contract.ElementClearedVisual)), goingAround)),
			// Which way a heading sends it, magnetic: out along the downwind, or
			// in across it on the base. The last one heard is the one flown.
			goneAround(cancelled(heard("downwind", "CYOW_APP", headed(30, 130)), either(goingAround, headed(300, 390)))),
			goneAround(cancelled(heard("base", "CYOW_APP", headed(300, 390)), either(goingAround, headed(30, 130)))),
			goneAround(cancelled(heard("landing", "CYOW_TWR", kind(contract.ElementClearedLand)), goingAround)),
			cancelled(heard("around", "CYOW_TWR", goingAround),
				kind(contract.ElementClearedLand, contract.ElementClearedApproach, contract.ElementClearedVisual)),
			heard("taxi", "CYOW_GND", kind(contract.ElementTaxi)),
			cancelled(heard("cross", "CYOW_TWR", kind(contract.ElementCrossRunway)), toGround),
		},
		Skip:      []string{"radio_check"},
		Options:   2,
		Squawks:   true,
		Failures:  true,
		MaxStates: 5000000,
	}
}

// The landing leg ends where Tower hands the aircraft on: to Ground off the
// runway, or back to Arrival after a go-around. A go-around is a handover
// like any other, and the loop it starts — missed, vectored, cleared, short,
// missed again — is a flight that is allowed never to land. Searched as one
// leg, every lap left a different mix of what each position remembered of
// the laps before it, and the landing passed two million states without
// closing (#1048). So the missed approach and the second landing are legs of
// their own, from the plain go-around, as every other leg starts from the
// plain way the one before it finished.
func TestConsoleArrivalHasNoDeadEnds(t *testing.T) {
	toApproach := leg{"centre", func(v exploration.View) bool { return v.Tuned == "CYOW_APP" }, nil}
	toTower := leg{"approach", func(v exploration.View) bool { return v.Tuned == "CYOW_TWR" }, func(v exploration.View) bool {
		return v.Flags["approach"]
	}}
	handedOn := func(v exploration.View) bool { return v.Tuned == "CYOW_GND" || v.Tuned == "CYOW_APP" }
	landed := func(v exploration.View) bool { return v.Place == "vacated" }
	wentAround := func(v exploration.View) bool { return v.Tuned == "CYOW_APP" }
	t.Run("landed", func(t *testing.T) {
		flown(t, arrivalConsole(), []leg{
			toApproach, toTower,
			{"landing", handedOn, landed},
			{"taxi in", func(v exploration.View) bool { return v.Place == "gate" }, nil},
		})
	})
	t.Run("gone around", func(t *testing.T) {
		flown(t, arrivalConsole(), []leg{
			toApproach, toTower,
			{"landing", handedOn, wentAround},
			// Plainly, back to a Tower that has been handed the arrival
			// again and expects its call.
			{"missed approach", toTower.done, func(v exploration.View) bool {
				return v.Flags["approach"] && offers(v.Menu, "inbound_landing")
			}},
			{"landing again", handedOn, landed},
		})
	})
}

// The whole flights as one search each: every state from the first call to
// the last, with no leg starting where another finished. These are the
// product of every position's memory, and slow; ZOAL_ATC_EXPLORE_WHOLE runs
// them.
func TestConsoleWholeArrivalHasNoDeadEnds(t *testing.T) {
	if os.Getenv("ZOAL_ATC_EXPLORE_WHOLE") == "" {
		t.Skip("ZOAL_ATC_EXPLORE_WHOLE runs the whole flight as one search")
	}
	console := arrivalConsole()
	console.MaxStates = 60000000
	flown(t, console, []leg{{"whole arrival", func(v exploration.View) bool { return v.Place == "gate" }, nil}})
}

func TestConsoleWholeDepartureHasNoDeadEnds(t *testing.T) {
	if os.Getenv("ZOAL_ATC_EXPLORE_WHOLE") == "" {
		t.Skip("ZOAL_ATC_EXPLORE_WHOLE runs the whole flight as one search")
	}
	console := departureConsole()
	console.MaxStates = 60000000
	flown(t, console, []leg{{"whole departure", func(v exploration.View) bool {
		return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
	}, nil}})
}

// normal is a console flown by its own pilot: the readback and the expected
// call only, and every transmission heard (docs/architecture/traffic.md).
func normal(console exploration.Console) exploration.Console {
	console.Normal, console.Failures = true, false
	return console
}

// The property the AI pilot rests on: a flight that presses only the readback
// and the call each position expects finishes, from the gate to the centre
// and from the centre to the gate, with no state it cannot leave.
func TestANormalPilotsDepartureHasNoDeadEnds(t *testing.T) {
	flown(t, normal(departureConsole()), []leg{{"normal departure", func(v exploration.View) bool {
		return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
	}, nil}})
}

// Filed with no route, as the console's own flights are: Center plans the
// descent to the destination all the same (#1049).
func TestANormalPilotsArrivalHasNoDeadEnds(t *testing.T) {
	console := arrivalConsoleFiled(contract.FlightPlan{Origin: "CYYZ", Destination: "CYOW", CruiseAltitudeFt: 23000})
	flown(t, normal(console), []leg{{"normal arrival", func(v exploration.View) bool { return v.Place == "gate" }, nil}})
}

// coldly is a console whose aircraft appears in the air on a position's
// channel with nobody having handed it over: an AI flight the spawner caught
// mid-air at the edge of the bubble, or a real pilot who started their flight
// aloft and tuned in. Its first call is the check-in the position expects of
// an aircraft it has never worked.
func coldly(console exploration.Console, tuned, start string) exploration.Console {
	console = normal(console)
	console.Tuned, console.Start = tuned, start
	return console
}

// Caught climbing out through Ottawa's terminal area, eight miles out at
// 5,000 feet, calling Departure with no word from Tower.
func TestANormalPilotCalledColdOnDepartureHasNoDeadEnds(t *testing.T) {
	flown(t, coldly(departureConsole(), "CYOW_DEP", "climbing"), []leg{{"cold departure", func(v exploration.View) bool {
		return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
	}, nil}})
}

// Caught climbing above the terminal area, calling the centre with no word
// from Departure.
func TestANormalPilotCalledColdOnCenterHasNoDeadEnds(t *testing.T) {
	flown(t, coldly(departureConsole(), "CZUL_CTR", "enroute"), []leg{{"cold centre", func(v exploration.View) bool {
		return v.Tuned == "CZUL_CTR" && v.Flags["centre"]
	}, nil}})
}

// Caught inbound eighteen miles out at 9,000 feet, calling Arrival with no
// word from the centre, and flown to the gate.
func TestANormalPilotCalledColdOnApproachHasNoDeadEnds(t *testing.T) {
	flown(t, coldly(arrivalConsole(), "CYOW_APP", "terminal"), []leg{{"cold arrival", func(v exploration.View) bool {
		return v.Place == "gate"
	}, nil}})
}

// ended explores a console flown by its own pilot and, from every state on
// the way, ends the session: the AI flight left behind when the real pilots
// fly away from it. Nothing may speak to it afterwards, wait on it, or keep a
// runway, stand, zone, code or strip it held.
func ended(t *testing.T, console exploration.Console, done func(exploration.View) bool) {
	t.Helper()
	console = normal(console)
	console.Ending, console.Goal = true, done
	report, err := exploration.Run(context.Background(), console)
	require.NoError(t, err)
	t.Log(report.String())
	require.True(t, report.Complete, "the space was not covered in %d states", console.MaxStates)
	require.Empty(t, report.Failures)
	for _, left := range report.Leftovers {
		path, _ := json.Marshal(left.Trace)
		t.Errorf("%s (from %d states), first by: %s", left.What, left.Count, path)
	}
}

func TestADepartureLeftBehindLeavesNothingWaiting(t *testing.T) {
	ended(t, departureConsole(), func(v exploration.View) bool {
		return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
	})
}

func TestAnArrivalLeftBehindLeavesNothingWaiting(t *testing.T) {
	ended(t, arrivalConsole(), func(v exploration.View) bool { return v.Place == "gate" })
}

func TestAnAircraftCaughtColdAndLeftBehindLeavesNothingWaiting(t *testing.T) {
	t.Run("departure", func(t *testing.T) {
		ended(t, coldly(departureConsole(), "CYOW_DEP", "climbing"), func(v exploration.View) bool {
			return v.Tuned == "CZUL_CTR" && (v.Flags["centre"] || v.Flags["centre climb"])
		})
	})
	t.Run("approach", func(t *testing.T) {
		ended(t, coldly(arrivalConsole(), "CYOW_APP", "terminal"), func(v exploration.View) bool { return v.Place == "gate" })
	})
}
