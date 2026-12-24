package delivery_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/delivery"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// canadian is Ottawa as the dataset publishes it, with its country: the
// standard a PDC is decided by.
func canadian(t *testing.T, country string) *scenario.Harness {
	t.Helper()
	fields := airports()
	return working(t, "CYOW", "CYOW_DEL", delivery.Dependencies{
		Model: noModel(t), Stations: stations(), Weather: reporting(observedAt),
		Plans: filed(contract.FlightPlan{Destination: "CYYZ", CruiseAltitudeFt: 23000}),
		Airports: contract.AirportsFunc(func(ctx context.Context, icao string) (contract.Airport, bool, error) {
			airport, found, err := fields.Airport(ctx, icao)
			airport.Country = country
			return airport, found, err
		}),
	})
}

// departure is an aircraft on Delivery's frequency.
func departure(callsign string, datalink bool) contract.FlightView {
	return contract.FlightView{ID: "flight-1", Callsign: callsign, Datalink: datalink, ActiveFrequencyHz: deliveryChannel}
}

// An airline departure whose cockpit takes datalink gets its clearance as a
// PDC at a Canadian field: asked for, issued and acknowledged in text, none
// of it on the air, and then sent to Ground as before. The clearance itself
// and the readback it needs are what they always were.
func TestAnAirlineDepartureGetsItsClearanceByDatalink(t *testing.T) {
	ctx := context.Background()
	h := canadian(t, "CAN Canada")
	h.Flight(departure("ACA123", true))

	menu, _, err := h.Menu(ctx)
	require.NoError(t, err)
	item, offered := menu.Offered("clearance_ifr")
	require.True(t, offered)
	assert.True(t, item.Datalink, "offered as a PDC")

	cleared, err := h.Press(ctx, "clearance_ifr")
	require.NoError(t, err)
	require.NotNil(t, cleared.Transmission)
	assert.True(t, cleared.Transmission.Datalink, "the clearance is sent, not said")
	assert.True(t, cleared.Transmission.RequiresReadback)
	assert.Contains(t, cleared.Transmission.Text, "cleared to Toronto Lester B Pearson Intl airport")

	require.NoError(t, h.Played(ctx))
	menu, _, err = h.Menu(ctx)
	require.NoError(t, err)
	wilco := menu.Items[0]
	require.True(t, wilco.Readback)
	assert.True(t, wilco.Datalink, "the WILCO is the readback, by datalink")

	handed, err := h.Press(ctx, wilco.Key)
	require.NoError(t, err)
	require.NotNil(t, handed.Transmission)
	assert.True(t, handed.Transmission.Datalink, "contact Ground comes by datalink too")
	assert.Contains(t, handed.Transmission.Text, "Ground")
	var contact bool
	for _, element := range handed.Transmission.Elements {
		contact = contact || element.Kind == contract.ElementContact
	}
	assert.True(t, contact, "the handoff is an element the pilot flies")
	assert.True(t, deliveryState(t, h).Clearance.ReadBack)
}

// The same departure is cleared by voice where it is not a PDC: a cockpit that
// never said it takes datalink, a callsign that is not an airline's, or a
// field outside North America's order.
func TestAClearanceIsSpokenWhereThereIsNoPDC(t *testing.T) {
	ctx := context.Background()
	for name, c := range map[string]struct {
		flight  contract.FlightView
		country string
	}{
		"no datalink":    {departure("ACA123", false), "CAN Canada"},
		"registration":   {departure("CGABC", true), "CAN Canada"},
		"outside the US": {departure("ACA123", true), "FRA France"},
	} {
		h := canadian(t, c.country)
		h.Flight(c.flight)
		menu, _, err := h.Menu(ctx)
		require.NoError(t, err, name)
		item, _ := menu.Offered("clearance_ifr")
		assert.False(t, item.Datalink, name)
		result, err := h.Press(ctx, "clearance_ifr")
		require.NoError(t, err, name)
		require.NotNil(t, result.Transmission, name)
		assert.False(t, result.Transmission.Datalink, name)
	}
}
