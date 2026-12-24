package tower_test

import (
	"context"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/tower"
)

// oneStrip is a board holding one clearance, whoever asks.
type oneStrip struct{ strip contract.Strip }

func (b *oneStrip) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *oneStrip) Withdraw(context.Context, string, string) error     { return nil }
func (b *oneStrip) Strip(_ context.Context, flightID string) (contract.Strip, bool, error) {
	strip := b.strip
	strip.FlightID = flightID
	return strip, true, nil
}

// Ottawa with a second departure position, the way Montreal publishes two.
func twoDeparturePositions() contract.Stations {
	return contract.StationsFunc(func(_ context.Context, icao string) ([]contract.StationView, error) {
		views := positions[strings.ToUpper(strings.TrimSpace(icao))]
		if strings.EqualFold(icao, "CYOW") {
			views = append(append([]contract.StationView{}, views...), contract.StationView{
				ID: "CYOW_DEP_2", Facility: "CYOW", Role: contract.RoleDeparture, FrequencyHz: 124650000,
			})
		}
		return views, nil
	})
}

func handedOffWith(t *testing.T, cleared contract.FrequencyHz, facility string) string {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: twoDeparturePositions(),
		Weather: reporting(observedAt, contract.Wind{DirectionDeg: 250, SpeedKts: 8}),
		Wake:    categories(),
		Strips: &oneStrip{strip: contract.Strip{
			Facility: facility, Callsign: "TEST123", IFR: true, ClearanceID: "cx-1",
			DepartureFrequencyHz: cleared,
		}},
	})
	h.World(departedAhead(holdingAs("A339"), 2.5, "A339"))
	_, err := h.Pilot(context.Background(), "ottawa tower, test one two three, holding short two five, ready")
	require.NoError(t, err)
	h.World(lifted())
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	require.Contains(t, result.Transmission.Text, "contact Departure")
	return result.Transmission.Text
}

// Out of Montreal Delivery cleared AC21 with 120.425 and Tower, after takeoff,
// sent it to 124.65. A departure is handed to the frequency its clearance
// named: the pilot has it written down and set.
func TestADepartureIsHandedToTheFrequencyItWasCleared(t *testing.T) {
	said := handedOffWith(t, 124650000, "CYOW")
	assert.Contains(t, said, "one two four point six five")
}

// A strip from another field, or naming a frequency this field publishes no
// departure position on, is not one to send a pilot to.
func TestAClearedFrequencyThatIsNotADeparturePositionHereIsNotUsed(t *testing.T) {
	for name, strip := range map[string]struct {
		channel  contract.FrequencyHz
		facility string
	}{
		"no such position": {119900000, "CYOW"},
		"another field":    {124650000, "CYUL"},
	} {
		t.Run(name, func(t *testing.T) {
			said := handedOffWith(t, strip.channel, strip.facility)
			assert.NotContains(t, said, "one one niner point niner")
		})
	}
}
