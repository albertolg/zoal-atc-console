package runwayinuse

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// recorded has the field's departures be these.
func recorded(f *Fields, departures ...Departing) *Fields {
	f.config.Departures = func(context.Context, string) ([]Departing, error) { return departures, nil }
	return f
}

// denverDay is the shape of Denver's recorded day: more turn right than left, and the
// ones that do neither were recorded off 34R.
var denverDay = []Departing{
	{SID: "EPKEE7", Runway: "34R", Flights: 280}, {SID: "CONNR8", Runway: "34L", Flights: 190},
	{SID: "SLEEK2", Runway: "34R", Flights: 100},
}

func withStand(airport *navdata.Airport) *navdata.Airport {
	airport.Stands = []navdata.Stand{{Kind: "gate", LatitudeDeg: denverStand.LatitudeDeg, LongitudeDeg: denverStand.LongitudeDeg}}
	return airport
}

func TestADepartureWithoutASideTakesTheParallelUsedLeast(t *testing.T) {
	for name, c := range map[string]struct {
		sid, planned string
		day          []Departing
		want         string
	}{
		"planned the busy one":              {"SLEEK2", "34R", denverDay, "34L"},
		"planned none":                      {"SLEEK2", "", denverDay, "34L"},
		"planned the quiet one":             {"SLEEK2", "34L", denverDay, "34L"},
		"one that turns is not moved":       {"EPKEE7", "34R", denverDay, "34R"},
		"the left ones are more":            {"SLEEK2", "34R", []Departing{{SID: "CONNR8", Runway: "34L", Flights: 9}, {SID: "SLEEK2", Runway: "34L", Flights: 1}}, "34R"},
		"used alike":                        {"SLEEK2", "34R", []Departing{{SID: "EPKEE7", Flights: 5}, {SID: "CONNR8", Flights: 5}, {SID: "SLEEK2", Flights: 5}}, "34R"},
		"nobody recorded":                   {"SLEEK2", "34R", nil, "34R"},
		"the busiest would be no less busy": {"SLEEK2", "34R", []Departing{{SID: "EPKEE7", Flights: 10}, {SID: "CONNR8", Flights: 9}, {SID: "SLEEK2", Runway: "34R", Flights: 20}, {SID: "SLEEK2", Runway: "34L", Flights: 5}}, "34R"},
	} {
		t.Run(name, func(t *testing.T) {
			f := recorded(departing(t, withStand(denverDeparting()), 340), c.day...)
			assert.Equal(t, c.want, given(t, f, c.sid, c.planned, denverStand))
		})
	}
	unread := departing(t, withStand(denverDeparting()), 340)
	unread.config.Departures = func(context.Context, string) ([]Departing, error) { return nil, errors.New("closed") }
	assert.Equal(t, "34R", given(t, unread, "SLEEK2", "34R", denverStand))
}

// Its path would cross that of the one leaving beside it: ahead for eight miles and
// then right, over one that can only go straight ahead from 34R.
func TestADepartureWithoutASideDoesNotCrossAnothersPath(t *testing.T) {
	f := recorded(departing(t, withStand(denverDeparting()), 340), append([]Departing{{SID: "CHUWY1", Runway: "34R", Flights: 5}, {SID: "ONLY34R", Runway: "34R", Flights: 5}}, denverDay...)...)
	assert.Equal(t, "34R", given(t, f, "CHUWY1", "34R", denverStand))
	assert.Equal(t, "34L", given(t, f, "SLEEK2", "34R", denverStand))
}

// The runway is the same all the way to it, whichever parallel is the nearer: for one
// whose SID turns, and for one whose SID does not.
func TestADeparturesRunwayDoesNotChangeAsItTaxis(t *testing.T) {
	airport := withStand(denverDeparting())
	f := recorded(departing(t, airport, 340), denverDay...)
	place := map[string]geo.Point{}
	for _, node := range airport.Surface.Nodes {
		place[node.ID] = node.Position()
	}
	nearest, unfiled, thresholds := map[bool]bool{}, map[string]bool{}, thresholdsOf(airport)
	way := []string{"stand", "at 34R", "south of 34R", "at 34L"}
	for i := 1; i < len(way); i++ {
		from, to := place[way[i-1]], place[way[i]]
		for step := range 21 {
			at := from.Destination(from.BearingTo(to), from.DistanceNM(to)*float64(step)/20)
			nearest[at.DistanceNM(thresholds["34L"]) < at.DistanceNM(thresholds["34R"])] = true
			if onRunway(&airport.Surface, at) == "" {
				unfiled[given(t, f, "", "", at)] = true
			}
			for sid, want := range map[string]string{"EPKEE7": "34R", "CONNR8": "34L", "SLEEK2": "34L"} {
				if onRunway(&airport.Surface, at) == "" {
					assert.Equal(t, want, given(t, f, sid, "", at), "%s, %d of 20 from %s", sid, step, way[i-1])
				}
			}
		}
	}
	assert.Len(t, nearest, 2, "the nearest changes on the way")
	assert.Len(t, unfiled, 1, "one that filed no SID is not given the nearest")
}
