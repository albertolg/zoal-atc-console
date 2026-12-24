package panel_test

import (
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	"github.com/x-z7a/zoal-atc-console/internal/panel"
	"github.com/x-z7a/zoal-atc-console/internal/wire"
)

// notices is every flight plan event pushed to the cockpit, in order.
func notices(t *testing.T, f *facility) []wire.GUIEvent {
	t.Helper()
	entries, err := f.streams.Tail(t.Context(), gateway.EgressStream("flight-1"), 50)
	require.NoError(t, err)
	var out []wire.GUIEvent
	for _, entry := range entries {
		var egress gateway.Egress
		require.NoError(t, json.Unmarshal(entry.Event.Payload, &egress))
		frame, err := wire.DecodeToAircraft(egress.Frame)
		require.NoError(t, err)
		if event, ok := frame.(*wire.GUIEvent); ok &&
			(event.Event == panel.PlanEvent || event.Event == panel.PlanFailedEvent) {
			out = append(out, *event)
		}
	}
	return out
}

// Most plans are filed by the plugin reloading on its own, when the aircraft
// loads or the airport changes, and the answer to that request goes nowhere a
// pilot is looking. So a filed plan is announced to the cockpit too, saying
// where it is going.
func TestAFiledPlanIsAnnouncedToTheCockpit(t *testing.T) {
	plan := aPlan()
	plan.Callsign = "ACA401"
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{plan: plan}})

	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)

	got := notices(t, f)
	require.Len(t, got, 1)
	assert.Equal(t, panel.PlanEvent, got[0].Event)
	var view map[string]any
	require.NoError(t, json.Unmarshal(got[0].Payload, &view))
	assert.Equal(t, true, view["hasPlan"])
	assert.Equal(t, "ACA401", view["callsign"])
	assert.Equal(t, "CYOW", view["origin"])
	assert.Equal(t, "CYYZ", view["destination"])
	assert.Equal(t, 24000.0, view["cruiseAltFt"])
	assert.Equal(t, "B738", view["aircraftIcao"])
	assert.NotEmpty(t, view["importedAt"])
	assert.Equal(t, false, view["newFlight"])
}

// A different plan at the gate ended the session; the pilot is told the
// controllers start fresh.
func TestAPlanThatStartedANewFlightSaysSo(t *testing.T) {
	source := &filed{plan: aPlan()}
	f := newFacility(t, panel.WorkerConfig{Filed: source, Flights: atTheGate()})
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)
	source.plan = toMiami()
	require.True(t, f.ask(t, gateway.PanelRequest{
		RequestID: 2, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)

	got := notices(t, f)
	require.Len(t, got, 2)
	assert.Contains(t, string(got[0].Payload), `"newFlight":false`)
	assert.Contains(t, string(got[1].Payload), `"newFlight":true`)
	assert.Contains(t, string(got[1].Payload), `"destination":"KMIA"`)
}

// A fetch that found nothing is announced with the reason, because the request
// that asked was usually the plugin's own and nobody saw its refusal.
func TestAFetchThatFoundNothingIsAnnouncedWithTheReason(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{err: errors.New("SimBrief has no OFP for 1")}})

	assert.False(t, f.ask(t, gateway.PanelRequest{
		RequestID: 1, Action: panel.ActionRefreshFlightPlan, SimbriefID: "1"}).OK)

	got := notices(t, f)
	require.Len(t, got, 1)
	assert.Equal(t, panel.PlanFailedEvent, got[0].Event)
	assert.Contains(t, string(got[0].Payload), "SimBrief has no OFP for 1")
	assert.Contains(t, string(got[0].Payload), `"at":"`)
}

// A pilot with no SimBrief identity may not use SimBrief at all, and the plugin
// reloads on every aircraft load: they are not told about it every time.
func TestNoIdentityIsNotAnnounced(t *testing.T) {
	f := newFacility(t, panel.WorkerConfig{Filed: &filed{plan: aPlan()}})

	assert.False(t, f.ask(t, gateway.PanelRequest{RequestID: 1, Action: panel.ActionRefreshFlightPlan}).OK)
	assert.Empty(t, notices(t, f))
}
