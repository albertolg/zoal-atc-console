package fleet

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// choiceBrokenSky is a fakeSky one of whose questions fails.
type choiceBrokenSky struct {
	fakeSky
	covering, terminal error
}

func (s *choiceBrokenSky) CoveringFacilities(ctx context.Context, lat, lon, alt float64) ([]navdata.Facility, error) {
	if s.covering != nil {
		return nil, s.covering
	}
	return s.fakeSky.CoveringFacilities(ctx, lat, lon, alt)
}

func (s *choiceBrokenSky) TerminalCovers(ctx context.Context, airport string, lat, lon, alt float64) (bool, error) {
	if s.terminal != nil {
		return false, s.terminal
	}
	return s.fakeSky.TerminalCovers(ctx, airport, lat, lon, alt)
}

// choiceBrokenPositions is a directory that cannot be read.
type choiceBrokenPositions struct{ err error }

func (p *choiceBrokenPositions) Resolve(context.Context, string, contract.Role, contract.FrequencyHz) (contract.StationView, bool, error) {
	return contract.StationView{}, false, p.err
}

// The leg is logged and kept in words an operator reads.
func TestALegIsNamedInWords(t *testing.T) {
	assert.Equal(t, "arriving", legArriving.String())
	assert.Equal(t, "departing", legDeparting.String())
}

// Published data that cannot be read is an error, never a guess at the
// centre: the flight is not caught until its channel is known.
func TestAFlightIsNotCaughtWhereTheAirspaceCannotBeRead(t *testing.T) {
	down := errors.New("redis down")
	terminal := fakeSky{covering: []navdata.Facility{ottawaTerminal, montrealCentre}, terminals: map[string]bool{"CYOW": true}}
	for name, c := range map[string]struct {
		sky       captureSky
		positions capturePositions
	}{
		"the airspace over it":      {&choiceBrokenSky{fakeSky: terminal, covering: down}, ottawaSeats},
		"its field's terminal area": {&choiceBrokenSky{fakeSky: terminal, terminal: down}, ottawaSeats},
		"its field's positions":     {&terminal, &choiceBrokenPositions{err: down}},
	} {
		got, found, err := captureStation(t.Context(), c.sky, c.positions, toNewark, motion.At(45.3, -75.7), 6000, legDeparting)
		assert.ErrorIs(t, err, down, name)
		assert.False(t, found, name)
		assert.Zero(t, got, name)
	}
}

// A flight is tuned to a channel somebody publishes. Under no airspace, or
// under airspace with no channel, there is nobody to talk to and it is not
// caught.
func TestAFlightWithNoChannelOverItIsNotCaught(t *testing.T) {
	silent := navdata.Facility{FacilityID: "CZUL", Role: contract.RoleCenter}
	silentTower := navdata.Facility{ICAO: "CYOW", Role: contract.RoleTower}
	for name, covering := range map[string][]navdata.Facility{
		"no airspace":                    nil,
		"a centre with no channel":       {silent},
		"its own tower, with no channel": {silentTower},
	} {
		_, found := capture(t, fakeSky{covering: covering}, toOttawa, legArriving)
		assert.False(t, found, name)
	}
}

// Beyond either end of its route a flight has flown none of it, or all of
// it: progress never runs past the path.
func TestProgressStopsAtTheEndsOfThePath(t *testing.T) {
	a, b, c := motion.At(45, -75), motion.At(45, -74), motion.At(45, -73)
	path := []motion.Point{a, b, c}
	length := motion.DistanceNM(a, b) + motion.DistanceNM(b, c)

	flown, remaining := progressNM(path, motion.At(45, -72))
	assert.InDelta(t, length, flown, 1e-6, "past the destination")
	assert.InDelta(t, 0, remaining, 1e-6)

	flown, remaining = progressNM(path, motion.At(45, -76))
	assert.InDelta(t, 0, flown, 1e-6, "behind the origin")
	assert.InDelta(t, length, remaining, 1e-6)

	// A fix filed twice is a leg of no length, which has no track to be
	// abeam of.
	flown, remaining = progressNM([]motion.Point{a, b, b, c}, b)
	require.InDelta(t, length, flown+remaining, 1e-6)
	assert.InDelta(t, motion.DistanceNM(a, b), flown, 0.01)
}
