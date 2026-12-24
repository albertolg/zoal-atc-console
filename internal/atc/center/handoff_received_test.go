package center_test

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func handedBy(from string, payload map[string]any) contract.CoordinationEvent {
	payload["fromStation"] = from
	body, _ := json.Marshal(payload)
	return contract.CoordinationEvent{
		Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleCenter, Payload: body,
	}
}

// A centre handed an aircraft already descending via its arrival is told so,
// and does not clear it again: into Chengdu, every centre on the way said its
// own "descend via the AKDK6K arrival" (docs/architecture/positions.md).
func TestAnAircraftHandedOnTheArrivalIsNotClearedOntoItAgain(t *testing.T) {
	h := intoVancouver(t, "08R", eastOfBooth(140, 440))
	_, err := h.Coordination(context.Background(), handedBy("CZEG_CTR", map[string]any{
		"callsign": "TEST123", "arrival": "CANUC7", "descendVia": true,
		"descendViaFt": 7000, "descendViaLanding": "landing east",
	}))
	require.NoError(t, err)

	state := centerState(t, h)
	assert.True(t, state.DescendVia)
	assert.Equal(t, "CANUC7", state.Arrival)
	assert.Equal(t, "CZEG_CTR", state.HandedFrom)

	for _, miles := range []float64{90, 66, 40} {
		said := observed(t, h, eastOfBooth(miles, 440))
		if said != nil {
			assert.NotContains(t, said.Text, "descend via", "already descending via it, on the last centre's word")
			assert.NotContains(t, said.Text, "cleared via")
		}
	}
}

// The level the last centre gave is the one standing here, read back already.
func TestTheLevelTheLastCentreGaveStandsHere(t *testing.T) {
	h := intoVancouver(t, "08R", eastOfBooth(140, 440))
	_, err := h.Coordination(context.Background(), handedBy("CZEG_CTR", map[string]any{
		"callsign": "TEST123", "altitudeFt": 36000,
	}))
	require.NoError(t, err)

	state := centerState(t, h)
	require.NotNil(t, state.Assigned)
	assert.Equal(t, 36000, state.Assigned.AltitudeFt)
	assert.True(t, state.Assigned.ReadBack, "the pilot read it back to the last centre")
}

// And a centre handing on says who it is, so the next does not hand the
// aircraft straight back (handedHereEarly) without sharing a record.
func TestAHandoffSaysWhoSentIt(t *testing.T) {
	h := enroute(t, judging("check_in", 0.95, map[string]string{}),
		departing(12000, 34000), flying(-74, 13000, 270))
	_, err := h.Pilot(context.Background(), "Montreal centre, test one two three with you")
	require.NoError(t, err)

	h.World(flying(-81, 34000, 270))
	result, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, result.Coordination, 1)
	assert.Contains(t, string(result.Coordination[0].Payload), `"fromStation":"CZUL_CTR"`)
}
