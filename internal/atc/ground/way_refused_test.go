package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
)

// refusals is who each record of a refused way names.
func refusals(t *testing.T, result atcruntime.Result) (by [][]string) {
	t.Helper()
	for _, event := range result.Events {
		if event.Kind != "ground.way_refused" {
			continue
		}
		payload, err := contract.DecodeEvent[struct {
			By []string `json:"by"`
		}](contract.RoleGround, event)
		require.NoError(t, err)
		by = append(by, payload.By)
	}
	return by
}

// At a simulated Denver Tower asked 25 times for the way of SWA264 past 35L, and the recording
// did not say who had it.
func TestWhoHasTheWayPastACrossingIsRecordedOnceForEach(t *testing.T) {
	zones := newAuthority()
	waiting := ual1770(t, zones)
	giveBack(t, waiting)
	comingBack := func(flightID string) {
		for _, zone := range contract.ZonesAlong("KDEN", flightID, "taxi", scenarioNow.Add(time.Hour), []string{"j98", "j97", "j91"}) {
			zones.give(zone)
		}
	}
	asked := func(question string) atcruntime.Result {
		answered, err := waiting.Coordination(t.Context(), aboutTheWay("tower.way_beyond_wanted", question))
		require.NoError(t, err)
		return answered
	}
	comingBack("SWA1030")
	first := asked("one")
	assert.Equal(t, "ground_way_beyond_not_free", first.NoActionReason)
	assert.Equal(t, [][]string{{"SWA1030"}}, refusals(t, first))
	assert.Empty(t, refusals(t, asked("two")), "the same one is recorded once")

	require.NoError(t, zones.Release(t.Context(), "KDEN", "SWA1030"))
	comingBack("UAL302")
	assert.Equal(t, [][]string{{"UAL302"}}, refusals(t, asked("three")))

	require.NoError(t, zones.Release(t.Context(), "KDEN", "UAL302"))
	require.Equal(t, "ground_way_beyond_held", asked("four").NoActionReason)
	assert.Empty(t, groundState(t, waiting).WaitsFor)
}

// A push refused for pavement says whose it is.
func TestAHoldForPavementNamesWhoHasIt(t *testing.T) {
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("KDEN", "SWA2251", "taxi", scenarioNow.Add(time.Hour), []string{"j35", "j37", "n29"}) {
		zones.give(zone)
	}
	intent := "pushback_request"
	united := denverDeparture(t, zones, "UAL1029", &intent)
	held, err := united.World(standing(39.853327, -104.668942, 359.4)).Pilot(t.Context(), "Ground, request pushback")
	require.NoError(t, err)
	named := 0
	for _, event := range held.Events {
		if event.Kind == "ground.pushback_held" {
			assert.Contains(t, string(event.Payload), `"by":["SWA2251"]`)
			named++
		}
	}
	assert.Equal(t, 1, named)
}
