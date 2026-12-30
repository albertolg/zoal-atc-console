package approach_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/approach"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// identifying is how an aircraft comes to be identified: who handed it over, the code it
// squawks, and what its pilot reported.
type identifying struct {
	country string
	from    contract.Role
	squawk  int
	// assigned is the code on its strip, where it has one.
	assigned string
	slots    map[string]string
}

func (i *identifying) said(t *testing.T) string {
	t.Helper()
	field := cyow
	field.Country = i.country
	board := clearedTo("CYOW")
	board.strip.SquawkCode = i.assigned
	h := working(t, approach.Dependencies{
		Strips: board,
		Model:  judging("check_in", 0.95, i.slots),
		Airports: contract.AirportsFunc(func(_ context.Context, icao string) (contract.Airport, bool, error) {
			return field, strings.EqualFold(icao, "CYOW"), nil
		}),
		Stations: stations(), Weather: vfr(),
		Field: contract.ConfigurationFunc(func(_ context.Context, icao string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "07"}, strings.EqualFold(icao, "CYOW"), nil
		}),
	})
	world := out(20, 45, 8000)
	world.Ownship.SquawkCode = i.squawk
	h.World(world)
	if i.from != "" {
		_, err := h.Coordination(context.Background(), contract.CoordinationEvent{
			Kind: string(i.from) + ".handoff", From: i.from, To: contract.RoleApproach, Payload: []byte(`{}`),
		})
		require.NoError(t, err)
	}
	result, err := h.Pilot(context.Background(), "approach, test one two three with you")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	return result.Transmission.Text
}

const positionSaid = "two zero miles northeast of Ottawa"

// FAA JO 7110.65 5-3-7: "radar contact (position if required)".
func TestAnAircraftHandedOverOnItsCodeIsNotToldItsPosition(t *testing.T) {
	for _, how := range []identifying{
		{country: "USA United States", from: contract.RoleCenter, squawk: 4321},
		{country: "USA United States", from: contract.RoleCenter, squawk: 217, assigned: "0217"},
		{country: "USA United States", from: contract.RoleApproach, squawk: 4321},
		{country: "USA United States", slots: map[string]string{"distance_nm": "20", "direction": "northeast"}},
	} {
		said := how.said(t)
		assert.Contains(t, said, "radar contact")
		assert.NotContains(t, said, positionSaid, "%+v", how)
	}
}

func TestThePositionStaysWhereTheIdentificationNeedsIt(t *testing.T) {
	for _, how := range []identifying{
		{country: "USA United States", squawk: 4321},
		{country: "USA United States", from: contract.RoleCenter},
		{country: "USA United States", from: contract.RoleCenter, squawk: 1200},
		{country: "USA United States", from: contract.RoleCenter, squawk: 4300},
		{country: "USA United States", from: contract.RoleCenter, squawk: 4321, assigned: "4322"},
		{country: "USA United States", slots: map[string]string{"distance_nm": "20"}},
		{country: "CAN Canada", from: contract.RoleCenter, squawk: 4321},
		{country: "GBR United Kingdom", from: contract.RoleCenter, squawk: 4321},
		{country: "FRA France", from: contract.RoleCenter, squawk: 4321},
	} {
		assert.Contains(t, how.said(t), positionSaid, "%+v", how)
	}
}
