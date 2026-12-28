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

// twoDeparturePositions is Ottawa with a second departure position.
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
	return handedOffSharing(t, cleared, facility, nil)
}

func handedOffSharing(t *testing.T, cleared contract.FrequencyHz, facility string, sectors contract.Sectors) string {
	t.Helper()
	model := &speaking{turns: []judgementStub{
		{Intent: "departure_request", Confidence: 0.95, Slots: map[string]string{"runway": "25"}},
	}}
	h := working(t, "CYOW", "CYOW_TWR", tower.Dependencies{
		Model: model, Surfaces: surfaces(), Runways: newAuthority(), Stations: twoDeparturePositions(), Sectors: sectors,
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

	// Asked by button before the pilot has changed over, Tower says the same channel.
	asked, err := h.Press(t.Context(), contract.AskKey("departure_frequency"))
	require.NoError(t, err)
	require.NotNil(t, asked.Transmission)
	_, channel, _ := strings.Cut(result.Transmission.Text, "contact Departure ")
	require.NotEmpty(t, strings.Trim(channel, ". "))
	assert.Contains(t, asked.Transmission.Text, strings.Trim(channel, ". "))
	return result.Transmission.Text
}

// A departure is handed to the frequency its clearance named, not to the first
// published one: the pilot has it written down and set.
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

// Handed over, a departure goes where the field says, which is told the frequency the
// clearance named. Where the field says nothing, it goes to that one.
func TestADepartureIsHandedToTheQuieterPosition(t *testing.T) {
	var asked contract.SectorQuery
	first := contract.StationView{ID: "CYOW_DEP", Facility: "CYOW", Role: contract.RoleDeparture}
	for _, station := range positions["CYOW"] {
		if station.Role == contract.RoleDeparture {
			first = station
		}
	}
	require.NotZero(t, first.FrequencyHz)
	sharing := func(found bool) contract.Sectors {
		return contract.SectorsFunc(func(_ context.Context, query contract.SectorQuery) (contract.StationView, bool, error) {
			if query.Role != contract.RoleDeparture {
				return contract.StationView{}, false, nil
			}
			asked = query
			return first, found, nil
		})
	}
	assert.NotContains(t, handedOffSharing(t, 124650000, "CYOW", sharing(true)), "one two four point six five")
	assert.True(t, asked.Handoff)
	assert.EqualValues(t, 124650000, asked.Cleared)
	assert.Contains(t, handedOffSharing(t, 124650000, "CYOW", sharing(false)), "one two four point six five")
}
