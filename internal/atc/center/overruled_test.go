package center_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// A safety alert that says where to fly ends every older call still in line that does
// (docs/development/routing-and-delivery.md, "Sending"). Center is told each was never
// said, and gives what is still right again without being asked.

// closingOn is a view with traffic closing from in front, at a level the aircraft is
// at or going through.
func closingOn(view contract.WorldView, altitudeFt float64) contract.WorldView {
	return participant(view, "oncoming", view.Ownship.HeadingDeg, 7, altitudeFt, view.Ownship.HeadingDeg+180, 450)
}

// overruled has Center alert the aircraft while a call of its own is in line, and then
// hear that the call was never said. The alert was heard and read back.
func overruled(t *testing.T, h *scenario.Harness, view contract.WorldView, trafficFt float64, id string) {
	t.Helper()
	alert := observed(t, h, closingOn(view, trafficFt))
	require.NotNil(t, alert)
	require.Equal(t, contract.CategorySafetyAlert, alert.Category, alert.Text)
	require.NotEmpty(t, alert.Elements, "it says where to fly")
	word(t, h, id, false)
	level := centerState(t, h).Assigned
	require.NotNil(t, level)
	assert.Equal(t, alert.ID, level.ID, "the alert's level stands")
	word(t, h, alert.ID, true)
	key, offered := h.ReadbackKey(t.Context())
	require.True(t, offered)
	_, err := h.Press(t.Context(), key)
	require.NoError(t, err)
}

// afterwards is everything Center says in the minutes after the traffic has gone.
func afterwards(t *testing.T, h *scenario.Harness, view contract.WorldView) (texts []string) {
	t.Helper()
	view.Ownship.AltitudeFtMSL = float64(centerState(t, h).Assigned.AltitudeFt)
	h.Advance(time.Minute)
	for range 8 {
		h.Advance(4 * time.Second)
		if call := observed(t, h, view); call != nil {
			texts = append(texts, call.Text)
			word(t, h, call.ID, true)
			if key, offered := h.ReadbackKey(t.Context()); offered && call.RequiresReadback {
				_, err := h.Press(t.Context(), key)
				require.NoError(t, err)
			}
		}
	}
	return texts
}

func TestALevelOverruledByAnAlertIsGivenAfterIt(t *testing.T) {
	h := separating(t, newLevelBook(), requesting("36000"))
	h.World(westbound(35000))
	_, err := h.Pilot(t.Context(), "montreal center, delta one fourteen, flight level three five zero")
	require.NoError(t, err)
	given, err := h.Pilot(t.Context(), "request flight level three six zero")
	require.NoError(t, err)
	require.Contains(t, given.Transmission.Text, "climb and maintain flight level three six zero")

	overruled(t, h, westbound(35000), 36000, given.Transmission.ID)
	assert.Equal(t, []string{"TEST123, climb and maintain flight level three six zero."}, afterwards(t, h, westbound(35000)))
}

// AAL2285 at a simulated O'Hare, 27 December 2026: "radar contact, climb and maintain
// flight level three four zero" was in line when Center told it to descend for traffic.
func TestRadarContactLostUnderAnAlertIsStillSaid(t *testing.T) {
	h := enroute(t, judging("check_in", 0.95, nil), departing(12000, 34000), westbound(23000))
	contact, err := h.Pilot(t.Context(), "montreal center, test one two three with you")
	require.NoError(t, err)
	require.Equal(t, "TEST123, radar contact, climb and maintain flight level three four zero.", contact.Transmission.Text)

	overruled(t, h, westbound(23000), 24000, contact.Transmission.ID)
	assert.Equal(t, []string{"TEST123, radar contact.", "TEST123, climb and maintain flight level three four zero."},
		afterwards(t, h, westbound(23000)))
}

// The level the alert took it off is owed, whatever becomes of the direct.
func TestADirectOverruledByAnAlertIsGivenAfterIt(t *testing.T) {
	h := directing(t, judgementStub{Intent: "direct_request", Confidence: 0.94, Slots: map[string]string{"fix": "eastb"}})
	require.NoError(t, h.Played(t.Context()))
	direct, err := h.Pilot(t.Context(), "request direct EASTB")
	require.NoError(t, err)
	require.Equal(t, "TEST123, proceed direct EASTB.", direct.Transmission.Text)

	view := flying(-74, 35000, 90)
	overruled(t, h, view, 35000, direct.Transmission.ID)
	state := centerState(t, h)
	assert.Empty(t, state.Direct, "the pilot does not have it")
	assert.ElementsMatch(t, []string{"TEST123, proceed direct EASTB.", "TEST123, climb and maintain flight level three five zero."},
		afterwards(t, h, view))
	assert.Equal(t, "EASTB", centerState(t, h).Direct)
}

func TestTheTurnBackToTheRouteOverruledByAnAlertIsGivenAfterIt(t *testing.T) {
	view := onTheVector()
	h := onAVector(t, view)
	direct := observed(t, h, view)
	require.NotNil(t, direct)
	require.Equal(t, "TEST123, proceed direct ANTEG.", direct.Text)

	overruled(t, h, view, 35000, direct.ID)
	require.NotNil(t, centerState(t, h).OnVector, "it is still on the vector")
	assert.Contains(t, afterwards(t, h, view), "TEST123, proceed direct ANTEG.")
}

func TestADeviationOverruledByAnAlertIsApprovedAfterIt(t *testing.T) {
	h := directing(t, judgementStub{Intent: "weather_deviation", Confidence: 0.94, Slots: map[string]string{"direction": "left"}})
	require.NoError(t, h.Played(t.Context()))
	approved, err := h.Pilot(t.Context(), "request deviation left for weather")
	require.NoError(t, err)
	require.Contains(t, approved.Transmission.Text, "deviation")
	require.Contains(t, approved.Transmission.Text, "direct")

	view := flying(-74, 35000, 90)
	overruled(t, h, view, 35000, approved.Transmission.ID)
	assert.False(t, centerState(t, h).Deviating)
	assert.Contains(t, afterwards(t, h, view), approved.Transmission.Text)
}

func TestAnArrivalOverruledByAnAlertIsClearedAfterIt(t *testing.T) {
	view := eastOfBooth(66, 440)
	h := intoVancouver(t, "08R", view)
	cleared := observed(t, h, view)
	require.NotNil(t, cleared)
	require.Contains(t, cleared.Text, "descend via")

	overruled(t, h, view, 38000, cleared.ID)
	assert.False(t, centerState(t, h).DescendVia)
	assert.Contains(t, afterwards(t, h, view), cleared.Text)
}
