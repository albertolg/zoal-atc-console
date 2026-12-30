package tower_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// groundAt is level ground at one height, or none known, and the one minimum
// over it.
type groundAt struct {
	feet    float64
	missing bool
	err     error
	minimum contract.TerrainMinimum
	asked   []contract.TerrainQuery
}

func (g *groundAt) Ground(context.Context, []geo.Point) (float64, bool, error) {
	return g.feet, !g.missing, g.err
}

func (g *groundAt) Minimum(_ context.Context, query contract.TerrainQuery) (contract.TerrainMinimum, error) {
	g.asked = append(g.asked, query)
	return g.minimum, g.err
}

// towerOver is a Tower over this ground, at a field in this country, about to
// hear an arrival for 25.
func towerOver(t *testing.T, country string, terrain contract.Terrain, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	inbound := judgementStub{Intent: "inbound_report", Confidence: 0.95,
		Slots: map[string]string{"runway": "25", "position": "final", "request": "full_stop"}}
	unit := contract.PressureHPa
	if country == "CAN Canada" || country == "USA United States" {
		unit = contract.PressureInHg
	}
	return working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model:    &speaking{turns: append([]judgementStub{inbound}, turns...), readback: readBackWrongly("landing clearance", "cleared to land", "climbing")},
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(), Terrain: terrain,
		Weather: contract.WeatherFunc(func(_ context.Context, station string) (contract.Observation, bool, error) {
			return contract.Observation{Station: station, ObservedAt: observedAt, Wind: contract.Wind{DirectionDeg: 250, SpeedKts: 8},
				AltimeterHPa: 1013, AltimeterInHg: 29.92, AltimeterUnit: unit}, true, nil
		}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", City: "Ottawa", Country: country, ElevationFt: ottawaElevationFt,
				Procedures: []contract.Procedure{{Kind: contract.ProcedureApproach, Ident: "I25", Runways: []string{"25"}}},
			}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
}

// watched is that Tower with the arrival cleared to land on 25.
func watched(t *testing.T, country string, terrain contract.Terrain, turns ...judgementStub) *scenario.Harness {
	t.Helper()
	h := towerOver(t, country, terrain, turns...)
	h.World(descending(3, 318))
	_, err := h.Pilot(context.Background(), "three mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)
	return h
}

// descending is the arrival this far out on the final to 25, this many feet a
// mile above the field and going down three degrees.
func descending(nm, ftPerNM float64) contract.WorldView {
	view := arriving(nm)
	view.Ownship.AltitudeFtMSL = ottawaElevationFt + nm*ftPerNM
	view.Ownship.GroundspeedKts = 140
	view.Ownship.VerticalSpeedFpm = -740
	return view
}

func level(t *testing.T) *groundAt { t.Helper(); return &groundAt{feet: ottawaElevationFt} }

func reported(t *testing.T, h *scenario.Harness, view contract.WorldView) *contract.Transmission {
	t.Helper()
	result, err := h.Advance(2*time.Second).World(view).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return result.Transmission
}

// Low on the final at 2.3 miles and going down at three degrees, an arrival
// reaches the ground two miles short. It is told in the words of the field's
// state, once, and again only after it has been clear.
func TestAnArrivalGoingIntoTheGroundIsTold(t *testing.T) {
	for country, words := range map[string]string{
		"USA United States":  "TEST123, low altitude alert, check your altitude immediately.",
		"":                   "TEST123, low altitude alert, check your altitude immediately.",
		"CAN Canada":         "TEST123, low altitude alert, verify your altitude immediately, Ottawa altimeter two niner niner two.",
		"NZL New Zealand":    "TEST123, low altitude warning, check your altitude immediately, QNH is one zero one three.",
		"GBR United Kingdom": "TEST123, terrain alert, check your altitude, QNH one zero one three.",
	} {
		t.Run(country, func(t *testing.T) {
			h := watched(t, country, level(t))
			for nm := 3.0; nm > 2.4; nm -= 0.1 {
				require.Nil(t, reported(t, h, descending(nm, 318)), "a normal final says nothing")
			}
			alert := reported(t, h, descending(2.3, 90))
			require.NotNil(t, alert)
			assert.Equal(t, contract.CategorySafetyAlert, alert.Category)
			assert.Equal(t, words, alert.Text)
			assert.True(t, alert.RequiresReadback, "as Tower's other alerts do")
			require.NotNil(t, towerState(t, h).TerrainAlert)

			assert.Nil(t, reported(t, h, descending(2.2, 80)), "said once")
			assert.Nil(t, reported(t, h, descending(2.1, 80)))
			assert.Nil(t, reported(t, h, descending(2, 318)), "back on the path, and clear")
			assert.Nil(t, towerState(t, h).TerrainAlert)
			assert.NotNil(t, reported(t, h, descending(1.9, 80)), "another one is another alert")
			assert.NotNil(t, towerState(t, h).Clearance, "none of it touches the landing clearance")
		})
	}
}

// A jet lifting off is not told its altitude is low. One still as low a mile
// and a half past the runway is.
func TestADepartureLiftingOffIsNotWarned(t *testing.T) {
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", ElevationFt: ottawaElevationFt}, strings.EqualFold(icao, "CYOW"), nil
		}),
		Terrain: level(t), Model: judging("departure_request", 0.95, map[string]string{"runway": "25"}),
		Surfaces: surfaces(), Runways: newAuthority(), Stations: stations(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	h.World(at("holdshort25", true))
	_, err := h.Pilot(context.Background(), "holding short two five, ready for departure")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)

	ownship := at("threshold07", false).Ownship
	end := ownship.Position()
	track := bearing("threshold25", "threshold07")
	lifting := func(pastNM, aboveFt, fpm float64) contract.WorldView {
		view, place := at("threshold07", false), end.Ahead(track, pastNM, time.Hour)
		view.Ownship.LatitudeDeg, view.Ownship.LongitudeDeg = place.LatitudeDeg, place.LongitudeDeg
		view.Ownship.HeadingDeg, view.Ownship.GroundTrackDeg, view.Ownship.GroundTrackKnown = track, track, true
		view.Ownship.AltitudeFtMSL = ottawaElevationFt + aboveFt
		view.Ownship.GroundspeedKts, view.Ownship.VerticalSpeedFpm = 150, fpm
		return view
	}
	for _, view := range []contract.WorldView{lifting(0, 2, -25), lifting(0.05, 7, 150)} {
		if said := reported(t, h, view); said != nil {
			assert.NotEqual(t, contract.CategorySafetyAlert, said.Category, said.Text)
		}
		assert.Nil(t, towerState(t, h).TerrainAlert)
	}
	said := reported(t, h, lifting(1.5, 50, 0))
	require.NotNil(t, said)
	assert.Equal(t, contract.CategorySafetyAlert, said.Category)
}

// Cleared for one of two parallels and landing on the other, whose threshold is
// well short of the first's, is not too low. Low on that final, it is warned.
func TestALandingOnTheOtherParallelIsNotWarned(t *testing.T) {
	ctx := context.Background()
	parallels := func(ctx context.Context, icao string) (contract.Surface, bool, error) {
		surface, found, err := surfaces().Surface(ctx, icao)
		course := bearing("threshold25", "threshold07")
		ownship := at("threshold25", false).Ownship
		ownshipPosition := ownship.Position()
		ahead := ownshipPosition.Ahead(course, -0.9, time.Hour)
		from := ahead.Ahead(course+90, 0.7, time.Hour)
		far := from.Ahead(course, 1.5, time.Hour)
		surface.Runways = append(append([]contract.Runway{}, surface.Runways...), contract.Runway{Ends: []contract.RunwayEnd{
			{Ident: "24", LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg},
			{Ident: "06", LatitudeDeg: far.LatitudeDeg, LongitudeDeg: far.LongitudeDeg}}})
		return surface, found, err
	}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: judging("inbound_report", 0.95, map[string]string{"runway": "25", "position": "final", "request": "full_stop"}),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW", ElevationFt: ottawaElevationFt}, strings.EqualFold(icao, "CYOW"), nil
		}),
		Surfaces: contract.SurfacesFunc(parallels), Runways: newAuthority(), Stations: stations(), Terrain: level(t),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
	})
	h.World(descending(3, 318))
	_, err := h.Pilot(ctx, "three mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Clearance)

	course := bearing("threshold25", "threshold07")
	ownship := at("threshold25", false).Ownship
	ownshipPosition := ownship.Position()
	ahead := ownshipPosition.Ahead(course, -0.9, time.Hour)
	from := ahead.Ahead(course+90, 0.7, time.Hour)
	onTheOther := func(outNM, aboveFt float64) contract.WorldView {
		view, place := descending(1, 318), from.Ahead(course, -outNM, time.Hour)
		view.Ownship.LatitudeDeg, view.Ownship.LongitudeDeg = place.LatitudeDeg, place.LongitudeDeg
		view.Ownship.HeadingDeg, view.Ownship.GroundTrackDeg, view.Ownship.GroundTrackKnown = course, course, true
		view.Ownship.AltitudeFtMSL = ottawaElevationFt + aboveFt
		return view
	}
	alerted := func(view contract.WorldView) bool {
		said := reported(t, h, view)
		return said != nil && said.Category == contract.CategorySafetyAlert
	}
	for out := 1.5; out > 0; out -= 0.08 {
		assert.False(t, alerted(onTheOther(out, 50+out*318)), "%.2f miles out", out)
	}
	assert.True(t, alerted(onTheOther(2.3, 200)))
}

// With no terrain port, no data under the aircraft, or a failure to read it,
// Tower gives no alert.
func TestWithNoGroundToReadTowerIsWhatItWas(t *testing.T) {
	for name, terrain := range map[string]contract.Terrain{
		"no port": nil, "no mesh": &groundAt{missing: true}, "an error": &groundAt{err: errors.New("unreadable")},
	} {
		t.Run(name, func(t *testing.T) {
			h := watched(t, "NZL New Zealand", terrain)
			result, err := h.World(descending(2.3, 90)).WorldChanged(context.Background(), contract.WorldPositionReport, "")
			require.NoError(t, err)
			assert.Nil(t, result.Transmission)
			assert.Empty(t, result.Outcome.Events)
			assert.Nil(t, towerState(t, h).TerrainAlert)
		})
	}
}

// An aircraft on another frequency hears nothing said here.
func TestNoTerrainAlertOffFrequency(t *testing.T) {
	h := watched(t, "USA United States", level(t))
	h.Tune(departureChannel)
	assert.Nil(t, reported(t, h, descending(2.3, 90)))
	h.Tune(towerChannel)
	assert.NotNil(t, reported(t, h, descending(2.2, 90)))
}

// It comes before anything else this position had to say: here the landing
// clearance of an arrival told to continue, which follows on the next report.
func TestTheTerrainAlertComesFirst(t *testing.T) {
	ctx := context.Background()
	h := towerOver(t, "USA United States", level(t))
	behind := flying(descending(3, 318), "shortfinal25", "PD2238", bearing("shortfinal25", "threshold25"))
	_, err := h.World(behind).Pilot(ctx, "three mile final runway two five")
	require.NoError(t, err)
	require.NotNil(t, towerState(t, h).Continuing)

	alert := reported(t, h, descending(2.3, 90))
	require.NotNil(t, alert)
	assert.Contains(t, alert.Text, "low altitude alert")
	assert.Nil(t, towerState(t, h).Clearance, "said alone")
	after := reported(t, h, descending(2.2, 90))
	require.NotNil(t, after)
	assert.Contains(t, after.Text, "cleared to land")
}

// A pilot who chose another language hears the same alert in it, and the
// transmission still carries the English every check reads.
func TestTheTerrainAlertIsSaidInThePilotsLanguage(t *testing.T) {
	for language, words := range map[contract.Language]string{
		"es": "aviso de baja altitud, compruebe su altitud inmediatamente, el QNH es uno cero uno tres",
		"fr": "avertissement de basse altitude, vérifiez votre altitude immédiatement, le QNH est un zéro un trois",
		"it": "avviso di bassa quota, controllate immediatamente la vostra altitudine, il QNH è uno zero uno tre",
	} {
		t.Run(string(language), func(t *testing.T) {
			h := watched(t, "ITA Italy", level(t))
			h.Speaking(language)
			alert := reported(t, h, descending(2.3, 90))
			require.NotNil(t, alert)
			assert.Contains(t, alert.Spoken, words)
			assert.Contains(t, alert.Text, "QNH is one zero one three")
		})
	}
}

// Two that did not play are followed by one every 30 seconds, in turn. One that plays ends it.
func TestAnAlertThatNeverPlaysIsGivenAgainWhileTheGroundIsAhead(t *testing.T) {
	h := watched(t, "USA United States", level(t))
	var at []int
	for second := 0; second <= 90; second += 5 { // a report moves the clock two seconds
		alert := reported(t, h.Advance(3*time.Second), descending(2.3, 90))
		if alert == nil || !strings.Contains(alert.Text, "low altitude alert") {
			continue
		}
		at = append(at, second)
		assert.Equal(t, len(at) <= 2, alert.Category == contract.CategorySafetyAlert, "at %d s", second)
		assert.Equal(t, len(at) <= 2, alert.StaleAt.IsZero(), "at %d s", second)
		if len(at) < 4 {
			_, err := h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: alert.ID, Reason: "voice_failed"})
			require.NoError(t, err)
		}
	}
	assert.Equal(t, []int{0, 5, 35, 65}, at)
}

// One that never played is said once more on the next report, and not on every report.
func TestAnAlertThatNeverPlayedIsSaidAgainOnce(t *testing.T) {
	ctx := context.Background()
	h := watched(t, "USA United States", level(t))
	for attempt := range 3 {
		alert := reported(t, h, descending(2.3, 90))
		if attempt == 2 {
			assert.Nil(t, alert)
			break
		}
		require.NotNil(t, alert)
		_, err := h.Delivery(ctx, contract.DeliveryResult{TransmissionID: alert.ID, Reason: "voice_failed"})
		require.NoError(t, err)
	}
}

// The answer to the alert is an answer, and not a landing clearance read back
// wrong or a transmission to ask about.
func TestTheAnswerToTheAlertIsLeftAlone(t *testing.T) {
	ctx := context.Background()
	for _, said := range []string{"readback", "off_procedure"} {
		t.Run(said, func(t *testing.T) {
			h := watched(t, "USA United States", level(t), judgementStub{Intent: said, Confidence: 0.95})
			require.NotNil(t, reported(t, h, descending(2.3, 90)))
			result, err := h.Pilot(ctx, "checking altitude, climbing, test one two three")
			require.NoError(t, err)
			assert.Nil(t, result.Transmission)
			state := towerState(t, h)
			assert.True(t, state.TerrainAlert.Answered)
			assert.False(t, state.Clearance.ReadBack, "the clearance is still owed its readback")
		})
	}
}

// "Fly runway heading" is Tower's own heading, so the ground along it is
// checked. Where a climb at the least a procedure allows is not over it by the
// end, the arrival flies the missed approach its runway publishes.
func TestAGoAroundIsNotGivenAHeadingIntoTheGround(t *testing.T) {
	goingAround := judgementStub{Intent: "going_around", Confidence: 0.95}
	for name, test := range map[string]struct {
		terrain contract.Terrain
		flies   string
	}{
		"low ground ahead":   {&groundAt{minimum: contract.TerrainMinimum{AltitudeFt: 1800, Basis: contract.TerrainMesh}}, "fly runway heading"},
		"high ground ahead":  {&groundAt{minimum: contract.TerrainMinimum{AltitudeFt: 6000, Basis: contract.TerrainMesh}}, "fly the published missed approach"},
		"only the grid says": {&groundAt{minimum: contract.TerrainMinimum{AltitudeFt: 6000, Basis: contract.TerrainGrid}}, "fly runway heading"},
		"nothing known":      {&groundAt{}, "fly runway heading"},
		"an error":           {&groundAt{err: errors.New("unreadable")}, "fly runway heading"},
		"no port":            {nil, "fly runway heading"},
	} {
		t.Run(name, func(t *testing.T) {
			h := watched(t, "USA United States", test.terrain, goingAround)
			h.Station(contract.StationView{ID: "CYOW_TWR", Facility: "CYOW", FrequencyHz: towerChannel, Country: "USA United States"})
			result, err := h.World(descending(0.5, 400)).Pilot(context.Background(), "test one two three going around")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, test.flies+", contact Approach")
			if ground, isGround := test.terrain.(*groundAt); isGround {
				require.Len(t, ground.asked, 1)
				query := ground.asked[0]
				assert.Equal(t, "USA United States", query.Country)
				first, last := query.Path[0], query.Path[len(query.Path)-1]
				assert.InDelta(t, 7, first.DistanceNM(last), 0.2, "three minutes at 140 knots")
				assert.InDelta(t, course25, first.BearingTo(last), 2)
			}
		})
	}
}
