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

// atn3358 is a departure from Denver, 30 December 2026, climbing to the twelve
// thousand feet Delivery cleared. It called Departure beside SKW3876, going to the
// same level, so no level was clear and it was told "radar contact" alone.
func atn3358(t *testing.T) (*scenario.Harness, *levelBook) {
	t.Helper()
	book := bookWith("skw3876", 12000)
	book.levels["ual2167"] = contract.LevelAssignment{FlightID: "ual2167", AltitudeFt: 10000}
	h := working(t, departure.Dependencies{
		Model:    judging("check_in", 0.95, map[string]string{"altitude_ft": "12000"}),
		Airports: airports(), Airspace: terminal(), Strips: cleared("1541", 12000), Levels: book,
	})
	contact := squawking(out(8, 24, 6529), 1541)
	contact.Ownship.GroundspeedKts = 240
	h.World(met(contact, "skw3876", 0.0005, -0.0215, 7527, 24, 250))
	result, err := h.Pilot(context.Background(), "departure, six thousand five hundred for one two thousand")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.NotContains(t, result.Transmission.Text, "maintain")
	return h, book
}

// UAL2167 was level at ten thousand feet, seven miles off and coming across. The
// departure was looked at as if it stopped where it was, so nothing was done until
// it was a mile and a half from the arrival. It is kept under it a minute before.
func TestADepartureStillGoingToItsInitialLevelIsKeptFromTraffic(t *testing.T) {
	h, _ := atn3358(t)
	view := out(9, 24, 7129)
	view.Ownship.HeadingDeg, view.Ownship.GroundspeedKts = 65.2, 250
	h.World(met(view, "ual2167", 0.0872, 0.1024, 10000, 162.4, 210))

	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
	assert.True(t, result.Transmission.Separates)
	assert.Contains(t, result.Transmission.Text, "traffic, ")
	assert.Contains(t, departureState(t, h).AlertedTracks, "participant:ual2167")
}

// The level it is climbing to is in the shared record, so that Approach, working the
// arrival, does not take it to stop at the height it is passing.
func TestTheInitialLevelIsRecordedForTheOtherPositions(t *testing.T) {
	_, book := atn3358(t)

	given, found, err := book.Assigned(context.Background(), "flight-1")
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, 12000, given.AltitudeFt)
	assert.Equal(t, contract.RoleDeparture, given.Role)
}
