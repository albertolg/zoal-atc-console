package center

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A centre controller asked about another field does not say "unable": they
// read it off another display (docs/architecture/lookups.md). These are the
// displays Center has, and every one of them answers nothing where the value
// is not there rather than a guess.

// displays is Center with every display a lookup reads, east of Ottawa at
// FL230.
func displays(weather *contract.Observation, broadcast *contract.Broadcast) *Module {
	m := &Module{
		airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			if icao != "CYOW" {
				return contract.Airport{}, false, nil
			}
			return contract.Airport{ICAO: "CYOW", City: "Ottawa", LatitudeDeg: 45.32, LongitudeDeg: -75.67,
				ElevationFt: 374}, true, nil
		}),
		stations: contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
			if icao != "CYOW" {
				return nil, nil
			}
			return []contract.StationView{
				{ID: "CYOW_TWR", Facility: "CYOW", Name: "OTTAWA TOWER", Role: contract.RoleTower, FrequencyHz: 118_700_000},
				{ID: "CYOW_GND", Facility: "CYOW", Name: "OTTAWA GROUND", Role: contract.RoleGround},
			}, nil
		}),
		fixes: contract.FixesFunc(func(_ context.Context, ident string, _, _ float64) (contract.Fix, bool, error) {
			if ident != "EPH" {
				return contract.Fix{}, false, nil
			}
			return contract.Fix{Ident: "EPH", LatitudeDeg: 45.5, LongitudeDeg: -72.0}, true, nil
		}),
	}
	if weather != nil {
		m.weather = contract.WeatherFunc(func(_ context.Context, icao string) (contract.Observation, bool, error) {
			if icao != "CYOW" {
				return contract.Observation{}, false, nil
			}
			return *weather, true, nil
		})
	}
	if broadcast != nil {
		m.atis = contract.ATISFunc(func(_ context.Context, icao string) (contract.Broadcast, bool, error) {
			if icao != "CYOW" {
				return contract.Broadcast{}, false, nil
			}
			return *broadcast, true, nil
		})
	}
	return m
}

func overOttawa() contract.Input {
	return contract.Input{
		OccurredAt: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC),
		Station:    contract.StationView{Country: "CAN"},
		World: contract.WorldView{Ownship: contract.AircraftState{
			LatitudeDeg: 45.6, LongitudeDeg: -75.0, AltitudeFtMSL: 23000, GroundspeedKts: 480,
		}},
	}
}

func ottawaObservation() contract.Observation {
	return contract.Observation{
		Station: "CYOW", ObservedAt: time.Date(2026, 1, 1, 11, 0, 0, 0, time.UTC),
		Wind: contract.Wind{DirectionDeg: 240, SpeedKts: 12}, VisibilityMeters: 24140,
		AltimeterInHg: 29.88, AltimeterUnit: contract.PressureInHg,
	}
}

func lookedUp(m *Module, input contract.Input, key string, args ...string) string {
	return said(m.lookedUp(context.Background(), input, answer.Call{Key: key, Args: args}))
}

// The weather of another field is on another display, and an observation older
// than one missed report is somebody else's weather: the pilot is sent to the
// ATIS instead of being read a stale altimeter setting.
func TestAnotherFieldsWeatherIsReadUntilItGoesStale(t *testing.T) {
	input := overOttawa()
	observed := ottawaObservation()
	m := displays(&observed, nil)
	assert.Contains(t, lookedUp(m, input, lookupWeather, "CYOW"), "Ottawa weather at one one zero zero zulu")

	stale := ottawaObservation()
	stale.ObservedAt = input.OccurredAt.Add(-3 * time.Hour)
	assert.Empty(t, lookedUp(displays(&stale, nil), input, lookupWeather, "CYOW"),
		"three hours old is not this field's weather")

	assert.Empty(t, lookedUp(displays(nil, nil), input, lookupWeather, "CYOW"), "no weather port, no reading")
	assert.Empty(t, lookedUp(m, input, lookupWeather, "CYYZ"), "a field nothing has reported for")
}

// An ATIS with an information letter is read whole: the letter, the runway in
// use and the channel. One with no letter is only a channel.
func TestAnATISIsReadWithItsLetterAndItsRunway(t *testing.T) {
	input := overOttawa()
	m := displays(nil, &contract.Broadcast{Facility: "CYOW", Letter: "C", RunwayInUse: "14L", FrequencyHz: 121_150_000})
	assert.Equal(t, "Ottawa information Charlie, runway one four left in use, the ATIS is on one two one point one five",
		lookedUp(m, input, lookupATIS, "CYOW"))

	noRunway := &contract.Broadcast{Facility: "CYOW", Letter: "A", FrequencyHz: 121_150_000}
	assert.Equal(t, "Ottawa information Alfa, the ATIS is on one two one point one five",
		lookedUp(displays(nil, noRunway), input, lookupATIS, "CYOW"))

	// A broadcast with no letter is a channel and nothing else.
	channel := &contract.Broadcast{Facility: "CYOW", FrequencyHz: 121_150_000}
	assert.Equal(t, "Ottawa ATIS is on one two one point one five",
		lookedUp(displays(nil, channel), input, lookupATIS, "CYOW"))

	assert.Empty(t, lookedUp(displays(nil, nil), input, lookupATIS, "CYOW"), "no ATIS port, no reading")
	assert.Empty(t, lookedUp(displays(nil, &contract.Broadcast{Facility: "CYOW", Letter: "A"}), input, lookupATIS, "CYOW"),
		"a broadcast on no channel is not one")
}

// A position publishes a frequency only where it has one: Ottawa's ground
// shares the tower's in this directory, and a service the field publishes none
// of is not answered with the tower's.
func TestAPublishedFrequencyIsReadOnlyWhereOneIsPublished(t *testing.T) {
	input := overOttawa()
	m := displays(nil, nil)
	assert.Equal(t, "Ottawa Tower is on one one eight point seven",
		lookedUp(m, input, lookupFrequency, "CYOW", "tower"))

	assert.Empty(t, lookedUp(m, input, lookupFrequency, "CYOW", "ground"), "published with no frequency")
	assert.Empty(t, lookedUp(m, input, lookupFrequency, "CYOW", "delivery"), "not published at all")
	assert.Empty(t, lookedUp(m, input, lookupFrequency, "CYOW", "center"), "not a service a pilot asks the field for")
	assert.Empty(t, lookedUp(displays(nil, nil), input, lookupFrequency, "CYYZ", "tower"), "no station directory")
}

// How far the aircraft is from a place, and roughly how long at its present
// speed. A fix is a place too, and a point the aircraft is over says so rather
// than "zero miles".
func TestHowFarAPlaceIsIsSaidWithItsDirection(t *testing.T) {
	// The aircraft is at 45.6N 75.0W at four hundred and eighty knots: thirty
	// three miles northeast of Ottawa and a hundred and twenty-six miles west
	// of EPH, four and sixteen minutes from them at that speed.
	input := overOttawa()
	m := displays(nil, nil)

	assert.Equal(t, "you are three three miles northeast of Ottawa, about four minutes at your present speed",
		lookedUp(m, input, lookupDistance, "CYOW"))
	assert.Equal(t, "you are one two six miles west of EPH, about one six minutes at your present speed",
		lookedUp(m, input, lookupDistance, "EPH"), "a fix is a place like any other")

	over := overOttawa()
	over.World.Ownship.LatitudeDeg, over.World.Ownship.LongitudeDeg = 45.32, -75.67
	assert.Equal(t, "you are over Ottawa", lookedUp(m, over, lookupDistance, "CYOW"),
		"inside a mile it says so rather than quoting a zero")

	slow := overOttawa()
	slow.World.Ownship.GroundspeedKts = 0
	assert.Equal(t, "you are three three miles northeast of Ottawa", lookedUp(m, slow, lookupDistance, "CYOW"),
		"no speed, no time")

	unplaced := overOttawa()
	unplaced.World.Ownship.LatitudeDeg, unplaced.World.Ownship.LongitudeDeg = 0, 0
	assert.Empty(t, lookedUp(m, unplaced, lookupDistance, "CYOW"), "an aircraft with no position")

	assert.Empty(t, lookedUp(m, input, lookupDistance, "NOWHERE"), "neither a field nor a fix")
}

// A field's published elevation, in the city's name rather than the
// identifier, and nothing for a field the dataset does not know.
func TestAFieldElevationIsReadAsPublished(t *testing.T) {
	input := overOttawa()
	m := displays(nil, nil)
	assert.Equal(t, "Ottawa field elevation three seven four feet", lookedUp(m, input, lookupElevation, "CYOW"))
	assert.Empty(t, lookedUp(m, input, lookupElevation, "CYYZ"))
	assert.Empty(t, lookedUp(m, input, "not_a_lookup"))
}

// A place is an airport the dataset knows or a fix near the aircraft; anything
// else is not a place, and is not offered as one.
func TestAPlaceIsAnAirportOrAFixAndNothingElse(t *testing.T) {
	input := overOttawa()
	m := displays(nil, nil)

	icao, ok := m.knownPoint(context.Background(), input, " cyow ")
	assert.True(t, ok)
	assert.Equal(t, "CYOW", icao)

	fix, ok := m.knownPoint(context.Background(), input, "eph")
	assert.True(t, ok)
	assert.Equal(t, "EPH", fix, "a fix is said as the file writes it")

	_, ok = m.knownPoint(context.Background(), input, "NOTAPLACE")
	assert.False(t, ok)
	_, ok = m.knownPoint(context.Background(), input, "CYO")
	assert.False(t, ok, "three letters is no identifier")

	_, ok = (&Module{}).knownPoint(context.Background(), input, "CYOW")
	assert.False(t, ok, "no airport port")
	_, found := (&Module{}).fixAt(context.Background(), input, "EPH")
	assert.False(t, found, "no fix port")
}

// Eight points of the compass, and north is north from every side.
func TestABearingIsOneOfEightDirections(t *testing.T) {
	for bearing, want := range map[float64]string{
		0: "north", 360: "north", -1: "north", 45: "northeast", 90: "east",
		135: "southeast", 180: "south", 225: "southwest", 270: "west", 315: "northwest",
		// Each point takes the quarter it straddles: twenty-two degrees either
		// side of north is still north, and three hundred and thirty-eight is
		// past northwest and back round to north.
		22: "north", 23: "northeast", 67: "northeast", 68: "east",
		112: "east", 113: "southeast", 337: "northwest", 338: "north",
	} {
		assert.Equal(t, want, compass(bearing), "%v degrees", bearing)
	}
}
