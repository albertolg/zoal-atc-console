package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/center"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// Out of CYUL for Vienna the pilot asked Montreal "do you have our flight
// plan" and was asked for their request (C34). The strip is the plan this
// position works from, and it is on the sheet: the limit, the route as filed
// and the level asked for, each read from the strip rather than the model.
func TestAPilotAskingForTheirFlightPlanIsToldTheClearance(t *testing.T) {
	model := &unplacedModel{intent: "off_procedure", facts: []string{"flight_plan"}}
	h, err := scenario.New(center.New(center.Dependencies{
		Model: model, Airspace: airspace(),
		Strips: &board{strip: contract.Strip{
			FlightID: "flight-1", Facility: "CYUL", Callsign: "TEST123", IFR: true,
			DestinationICAO: "LOWW", Route: "DCT ANTEG DCT BUDE2W",
			AltitudeFt: 3000, CruiseAltitudeFt: 35000, ClearanceID: "cx-1", IssuedBy: "CYUL_DEL",
		}},
	}))
	require.NoError(t, err)
	h.Station(contract.StationView{
		ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", FrequencyHz: centreChannel,
	})
	h.Tune(centreChannel).World(flying(-74, 23000, 90))

	heard, err := h.Pilot(context.Background(), "montreal center, test one two three, do you have our flight plan")
	require.NoError(t, err)
	answered := scenario.AnswerNow(t, h, heard)
	assert.Equal(t, "TEST123, I have your flight plan, cleared to Lima Oscar Whiskey Whiskey airport as filed, "+
		"requested flight level three five zero.", answered.Text)
	assert.Contains(t, model.asked[contract.ModelTaskAnswer], "DCT ANTEG DCT BUDE2W",
		"the route is on the sheet, so a question about it is recognised")
}
