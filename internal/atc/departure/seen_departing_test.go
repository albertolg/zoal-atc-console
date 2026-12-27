package departure_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/departure"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// departingFrom is Departure at CYOW's position in the country named, with one
// runway whose takeoff end, for a departure off 07, is half a mile northeast of
// the field.
func departingFrom(t *testing.T, country string, with ...func(*departure.Dependencies)) *scenario.Harness {
	t.Helper()
	field := cyow
	field.Country = country
	near, far := out(1.5, 225, 0).Ownship, out(0.5, 45, 0).Ownship
	deps := departure.Dependencies{
		Model:    judging("check_in", 0.95, nil),
		Airspace: terminal(),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return field, true, nil
		}),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{Runways: []contract.Runway{{Ends: []contract.RunwayEnd{
				{Ident: "07", LatitudeDeg: near.LatitudeDeg, LongitudeDeg: near.LongitudeDeg},
				{Ident: "25", LatitudeDeg: far.LatitudeDeg, LongitudeDeg: far.LongitudeDeg},
			}}}}, true, nil
		}),
	}
	for _, change := range with {
		change(&deps)
	}
	h := working(t, deps)
	h.Tune(towerChannel)
	return h
}

func handedUp(t *testing.T, h *scenario.Harness, view contract.WorldView, runway string) {
	t.Helper()
	h.World(view)
	_, err := h.Coordination(context.Background(), towerHandoff(runway))
	require.NoError(t, err)
}

func checksIn(t *testing.T, h *scenario.Harness, view contract.WorldView) string {
	t.Helper()
	h.Tune(departureChannel)
	h.World(view)
	result, err := h.Pilot(context.Background(), "departure, with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission.Text
}

// FAA JO 7110.65 5-3-6 asks for no position where a departure was identified
// within a mile of the takeoff runway end, and CAP 493 asks for none for a
// departing aircraft. Other countries keep it.
func TestADepartureSeenOffTheRunwayIsNotToldItsPosition(t *testing.T) {
	for _, c := range []struct{ country, want string }{
		{"USA United States", "TEST123, radar contact."},
		{"GBR United Kingdom", "TEST123, identified."},
		{"CAN Canada", "TEST123, radar contact, four miles northeast of Ottawa."},
		{"DEU Germany", "TEST123, identified, four miles northeast of Ottawa."},
		{"", "TEST123, radar contact, four miles northeast of Ottawa."},
	} {
		t.Run(c.country, func(t *testing.T) {
			h := departingFrom(t, c.country)
			handedUp(t, h, out(0.6, 45, 700), "07")
			assert.Equal(t, c.want, checksIn(t, h, out(4, 45, 2500)))
			assert.True(t, departureState(t, h).Identified)
		})
	}
}

// Tower hands up an aircraft that lifts off early on a long runway before it is
// within a mile of the end. The reports that follow see it there.
func TestADepartureIsWatchedToTheEndOfTheRunway(t *testing.T) {
	h := departingFrom(t, "USA United States")
	handedUp(t, h, out(1.2, 225, 500), "07")
	h.World(out(0.2, 45, 900))
	_, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Equal(t, "TEST123, radar contact.", checksIn(t, h, out(6, 45, 3000)))
}

// Without Tower's word, or without having been seen within the mile, the
// position is still given.
func TestADepartureNotSeenOffTheRunwayIsToldItsPosition(t *testing.T) {
	const position = "TEST123, radar contact, four miles northeast of Ottawa."
	onTheGround := out(0.4, 45, 374)
	onTheGround.Ownship.OnGround = true
	for name, prepare := range map[string]func(h *scenario.Harness){
		"Tower said nothing":      func(*scenario.Harness) {},
		"too far when handed up":  func(h *scenario.Harness) { handedUp(t, h, out(2, 45, 1500), "07") },
		"the other runway end":    func(h *scenario.Harness) { handedUp(t, h, out(0.6, 45, 700), "25") },
		"a runway not on the map": func(h *scenario.Harness) { handedUp(t, h, out(0.6, 45, 700), "14") },
		"still on the ground":     func(h *scenario.Harness) { handedUp(t, h, onTheGround, "07") },
		"no position when handed up": func(h *scenario.Harness) {
			handedUp(t, h, contract.WorldView{}, "07")
		},
		"seen on an earlier departure only": func(h *scenario.Harness) {
			handedUp(t, h, out(0.6, 45, 700), "07")
			handedUp(t, h, out(2, 45, 1500), "07")
		},
	} {
		t.Run(name, func(t *testing.T) {
			h := departingFrom(t, "USA United States")
			prepare(h)
			assert.Equal(t, position, checksIn(t, h, out(4, 45, 2500)))
		})
	}
}

// Past the distance a departure is identified at, the position is asked for as
// before, however it left.
func TestADepartureSeenOffAndNowFarAwayIsStillAsked(t *testing.T) {
	h := departingFrom(t, "USA United States")
	handedUp(t, h, out(0.6, 45, 700), "07")
	assert.Equal(t, "TEST123, radar contact not established, say position.", checksIn(t, h, out(60, 45, 9000)))
}

// A flight keeps one record for its whole journey. On its next leg, what this
// field's Tower said outlives the record of the last field.
func TestTheNextLegIsSeenDepartingToo(t *testing.T) {
	h := departingFrom(t, "USA United States")
	h.Station(contract.StationView{ID: "CYYZ_DEP", Facility: "CYYZ", FrequencyHz: departureChannel})
	checksIn(t, h, out(4, 45, 2500))
	h.Station(contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", FrequencyHz: departureChannel})
	h.Tune(towerChannel)
	// The last field's Departure never handed the aircraft on.
	handedUp(t, h, out(0.6, 45, 700), "07")
	assert.Equal(t, "TEST123, radar contact.", checksIn(t, h, out(4, 45, 2500)))
	assert.Equal(t, "07", departureState(t, h).DepartureRunway)
}

// The climb and the vector keep every word, the purpose of the vector included
// (FAA JO 7110.65 5-6-2).
func TestOnlyThePositionIsLeftOut(t *testing.T) {
	board := cleared("4776", 5000)
	board.strip.DepartureProcedure = "CYOW4"
	board.strip.Route = "DCT TUKIR Q806 ILUSI TICAT1"
	h := departingFrom(t, "USA United States", func(deps *departure.Dependencies) {
		published, _, err := vectorSID().Airport(context.Background(), "CYOW")
		require.NoError(t, err)
		published.Country = "USA United States"
		deps.Airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return published, true, nil
		})
		deps.Strips, deps.Fixes = board, fixes()
	})
	handedUp(t, h, out(0.6, 45, 700), "07")
	assert.Equal(t, "TEST123, radar contact, climb and maintain five thousand, "+
		"fly heading two four zero, vectors to TUKIR.", checksIn(t, h, out(4, 45, 2500)))
}
