package approach_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// onDownwind is a jet on a right downwind for 08R, four miles beside final,
// at a groundspeed and an altitude, flying the airspeed it reports.
func onDownwind(outboundNM, groundspeedKts, airspeedKts, altitudeFt float64) contract.WorldView {
	world := flying(relativeTo(outboundNM, -4, trueCourse08R+180, altitudeFt), "A319", airspeedKts)
	world.Ownship.GroundspeedKts = groundspeedKts
	return world
}

// downwindAt starts vectors for an arrival on its downwind with nobody ahead,
// and returns what it hears on the next sweep, from where it is then.
func downwindAt(t *testing.T, then contract.WorldView) *contract.Transmission {
	t.Helper()
	model := &speaking{turns: append(requestingTheILS().turns, judgementStub{Intent: "readback", Confidence: 0.95})}
	start := onDownwind(-5, 210, 210, then.Ownship.AltitudeFtMSL)
	h := vectoringWith(t, model, start, nil, characteristics(), ils08R)
	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	_, err = h.Pilot(context.Background(), "wilco, test one two three")
	require.NoError(t, err)
	heard, err := h.Advance(flown).World(then).WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	return heard.Transmission
}

// Into Toronto ACA252 heard "resume normal speed" on the downwind with nobody
// ahead and turned its base at about 250 knots, which needs three and a half
// miles across of the four the downwind is flown beside final (#1052). With
// nobody ahead, an arrival on its downwind too fast to turn from is slowed for
// the turn (#1111).
func TestADownwindTooFastToTurnFromIsSlowed(t *testing.T) {
	heard := downwindAt(t, onDownwind(2, 250, 250, 5000))
	require.NotNil(t, heard)
	assert.Contains(t, heard.Text, "reduce speed to two one zero")
}

// One already slow enough to turn is left at its speed.
func TestADownwindSlowEnoughToTurnFromIsNotSlowed(t *testing.T) {
	if heard := downwindAt(t, onDownwind(2, 210, 210, 5000)); heard != nil {
		assert.NotContains(t, heard.Text, "speed")
	}
}

// Above 10,000 feet a jet is not slowed below two five zero (FAA JO 7110.65
// 5-7-3), whatever its turn will need later.
func TestADownwindAboveTenThousandIsNotSlowedForTheTurn(t *testing.T) {
	if heard := downwindAt(t, onDownwind(-20, 300, 280, 12000)); heard != nil {
		assert.NotContains(t, heard.Text, "speed")
	}
}

// The vector onto the downwind says the speed with it. Into Toronto on 28
// November ACA252's downwind and base were turns from start to finish, and the
// speed that waited for a heading to be flown was never said: it turned onto
// the ILS 23 at 270 knots over the ground and swung through the localizer.
func TestTheDownwindVectorSaysTheSpeedForTheTurn(t *testing.T) {
	model := &speaking{turns: requestingTheILS().turns}
	h := vectoringWith(t, model, onDownwind(-5, 250, 250, 5000), nil, characteristics(), ils08R)
	result, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "heading")
	assert.Contains(t, result.Transmission.Text, "reduce speed to two one zero")
}

// And the speed given for the turn is not ended on the downwind, though nobody
// is ahead and it has stood for minutes.
func TestTheSpeedForTheTurnIsNotEndedOnTheDownwind(t *testing.T) {
	model := &speaking{turns: append(requestingTheILS().turns,
		judgementStub{Intent: "readback", Confidence: 0.95})}
	h := vectoringWith(t, model, onDownwind(-5, 250, 250, 5000), nil, characteristics(), ils08R)
	slowed, err := h.Pilot(context.Background(), "request vectors for the ILS runway zero eight right")
	require.NoError(t, err)
	require.NotNil(t, slowed.Transmission)
	require.Contains(t, slowed.Transmission.Text, "reduce speed to two one zero")
	_, err = h.Pilot(context.Background(), "wilco, two one zero, test one two three")
	require.NoError(t, err)

	for _, out := range []float64{2, 5, 8} {
		later, err := h.Advance(3*time.Minute).World(onDownwind(out, 210, 210, 3000)).
			WorldChanged(context.Background(), contract.WorldPositionReport, "")
		require.NoError(t, err)
		if later.Transmission != nil {
			assert.NotContains(t, later.Transmission.Text, "resume")
		}
	}
	assert.Equal(t, 210, approachState(t, h).SpeedKts)
}

// So does the base, for an arrival that reaches the end of its downwind still
// too fast to turn from it: "turn ... heading ..., reduce speed to ...", one
// instruction, flown as the aircraft turns.
func TestTheBaseSaysTheSpeedForTheTurn(t *testing.T) {
	heard := downwindAt(t, onDownwind(15, 250, 250, 3000))
	require.NotNil(t, heard)
	assert.Contains(t, heard.Text, "heading")
	assert.Contains(t, heard.Text, "reduce speed to")
}
