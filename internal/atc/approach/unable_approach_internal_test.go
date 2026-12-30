package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The recorded AAL2357 with its visual heard 1.5 miles out at 9,000 feet, and the pilot
// unable to fly it.
func TestAPilotUnableToFlyTheApproachIsBroughtRound(t *testing.T) {
	a := aal2357()
	said := a.seesTheField(t)
	require.NotNil(t, said)
	a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = 39.808508, -104.671099
	pressed := a.input
	pressed.Kind = contract.InputPilotTranscript
	pressed.Transcript = &contract.Transcript{Text: "unable the approach", Confidence: 1, TurnID: "unable",
		Selection: &contract.Selection{Key: menuUnable}}
	answer := a.dispatched(t, pressed)
	require.NotNil(t, answer)
	assert.Contains(t, answer.Text, "cancel approach clearance")
	assert.Contains(t, answer.Text, "heading")
	require.NotEmpty(t, answer.Elements)
	assert.Equal(t, contract.ElementCancelApproach, answer.Elements[0].Kind)
	assert.Nil(t, a.state.Approach)
	assert.Nil(t, a.state.Withdrawn, "it was heard, and is not said again")
	assert.NotNil(t, a.state.Vectoring)
	assert.True(t, a.state.FieldInSight)
	assert.Zero(t, a.state.Cancelled, "the pilot asked for it")
}

// readsItBack is the clearance read back, the moment it has been heard.
func (a *flownOn) readsItBack(t *testing.T) {
	t.Helper()
	a.reduce(t, event(t, eventTransmissionConfirmed, transmissionConfirmed{ID: a.state.Approach.ID, ReadBack: true, At: a.input.OccurredAt}))
}

func (a *flownOn) offers(t *testing.T, key string) bool {
	t.Helper()
	menu, _ := a.m.menu(t.Context(), a.state, a.input)
	return menu.Lists(key)
}

// A cockpit with Auto readback on reads the clearance back as soon as it has played. The
// button stays for a minute after that, beside "Missed approach".
func TestUnableIsOfferedForAMinuteAfterTheReadback(t *testing.T) {
	a := aal2357()
	assert.False(t, a.offers(t, menuUnable), "nothing to be unable of")
	a.seesTheField(t)
	assert.True(t, a.offers(t, menuUnable))
	assert.False(t, a.offers(t, menuMissed))
	a.readsItBack(t)
	assert.True(t, a.offers(t, menuUnable))
	assert.True(t, a.offers(t, menuMissed))
	a.input.OccurredAt = a.input.OccurredAt.Add(unableAfter - time.Second)
	assert.True(t, a.offers(t, menuUnable))
	a.input.OccurredAt = a.input.OccurredAt.Add(time.Second)
	assert.False(t, a.offers(t, menuUnable))
	assert.True(t, a.offers(t, menuMissed))
}

func TestUnableEndsWhenTheApproachIsFlown(t *testing.T) {
	for name, flown := range map[string]func(*flownOn){
		"down on the final":       func(a *flownOn) { a.input.World.Ownship.VerticalSpeedFpm = -700 },
		"low over the field":      func(a *flownOn) { a.input.World.Ownship.AltitudeFtMSL = 6500 },
		"sent to Tower":           func(a *flownOn) { a.state.HandedTo = string(contract.RoleTower) },
		"no time of the readback": func(a *flownOn) { a.state.Approach.ReadBackAt = time.Time{} },
	} {
		t.Run(name, func(t *testing.T) {
			a := aal2357()
			a.seesTheField(t)
			a.readsItBack(t)
			require.True(t, a.offers(t, menuUnable))
			flown(a)
			assert.False(t, a.offers(t, menuUnable))
		})
	}
}

// saysUnable is the pilot pressing the button.
func (a *flownOn) saysUnable(t *testing.T) *contract.Transmission {
	t.Helper()
	pressed := a.input
	pressed.Kind = contract.InputPilotTranscript
	pressed.Transcript = &contract.Transcript{Text: "unable the approach", Confidence: 1, TurnID: "unable",
		Selection: &contract.Selection{Key: menuUnable}}
	return a.dispatched(t, pressed)
}

// turningOn is the aircraft three miles east of the final, turning on to it and already
// on its way down from 9,000 feet.
func (a *flownOn) turningOn() {
	own := &a.input.World.Ownship
	own.LongitudeDeg += 0.065
	own.HeadingDeg, own.GroundTrackDeg = 300, 300
	own.AltitudeFtMSL, own.VerticalSpeedFpm = 8400, -1200
}

// After the readback the aircraft may have left its level, so the heading comes with one.
func TestUnableAfterTheReadbackIsGivenALevel(t *testing.T) {
	a := aal2357()
	a.seesTheField(t)
	a.readsItBack(t)
	a.input.OccurredAt = a.input.OccurredAt.Add(30 * time.Second)
	a.turningOn()
	answer := a.saysUnable(t)
	require.NotNil(t, answer)
	assert.Regexp(t, `^AAL2357, cancel approach clearance, (turn|fly).* heading .*, climb and maintain niner thousand\.$`, answer.Text)
	assert.True(t, answer.RequiresReadback)
	require.Len(t, answer.Elements, 3)
	assert.Equal(t, contract.ElementCancelApproach, answer.Elements[0].Kind)
	require.NotNil(t, a.state.Assigned)
	assert.Equal(t, 9000, a.state.Assigned.AltitudeFt)
	assert.False(t, a.state.Assigned.LevelKept)
	assert.Nil(t, a.state.Approach)
	assert.Nil(t, a.state.Leaving)
	assert.NotNil(t, a.state.Vectoring)
	assert.False(t, a.offers(t, menuUnable))
	for range 5 {
		a.after(t, 4*time.Second)
		assert.Nil(t, a.state.Approach, "not cleared again on its way round")
	}
}

// Where another aircraft is at the level it would be sent to, it is not sent there.
func TestUnableAfterTheReadbackIsNotSentIntoTraffic(t *testing.T) {
	a := aal2357()
	a.seesTheField(t)
	a.readsItBack(t)
	a.turningOn()
	own := a.input.World.Ownship
	a.flying("UAL1", own.LatitudeDeg-0.02, own.LongitudeDeg-0.02, 9000, 190, 180, 9000)
	answer := a.saysUnable(t)
	require.NotNil(t, answer)
	assert.NotContains(t, answer.Text, "niner thousand")
	assert.Nil(t, a.state.Approach)
}

// clearedAndUnable is an arrival at Denver in kden/8 as it heard its clearance for a
// parallel, and what it is told when its pilot presses the button.
func clearedAndUnable(t *testing.T, a *flownOn, others func()) *contract.Transmission {
	t.Helper()
	a.state.Approach = &Clearance{ID: "clearance", Kind: "ILS", Ident: "I" + a.state.Runway, Runway: a.state.Runway, Heard: true, At: a.input.OccurredAt.Add(-time.Minute)}
	others()
	require.True(t, a.offers(t, menuUnable))
	return a.saysUnable(t)
}

// SWA4580, with UAL1378 on its way across the heading back to the final: 0.4 miles from it
// on the recorded track. No other heading was clear.
func TestUnableIsNotTurnedIntoTraffic(t *testing.T) {
	a := aal2357()
	own := &a.input.World.Ownship
	own.LatitudeDeg, own.LongitudeDeg, own.HeadingDeg, own.GroundTrackDeg, own.GroundspeedKts = 39.429149, -104.630084, 223.6, 223.6, 206.6
	require.Contains(t, clearedAndUnable(t, a, func() {}).Text, "turn right heading three three zero")

	a = aal2357()
	a.input.World.Ownship = *own
	answer := clearedAndUnable(t, a, func() { a.flying("UAL1378", 39.4453, -104.6785, 9000, 210, 198, 9000) })
	assert.Equal(t, "AAL2357, roger.", answer.Text)
	assert.Nil(t, a.state.Approach)
}

// SWA1755 half a minute after its readback, with UAL2493 coming the other way at its level.
// A turn the other way was clear, and it is brought back from it later.
func TestUnableIsTurnedClearOfTraffic(t *testing.T) {
	a := denver35R(39.332685, -104.540493, 10000, 332.3, 170)
	answer := clearedAndUnable(t, a, func() {
		a.readsItBack(t)
		a.flying("UAL2493", 39.5917, -104.5155, 10000, 210, 207, 10000)
	})
	assert.Equal(t, "UAL1047, cancel approach clearance, turn right heading zero two five, maintain one zero thousand.", answer.Text)
	require.NotNil(t, a.state.Vectoring)
	assert.NotEmpty(t, a.state.Vectoring.AwayFrom)
	assert.True(t, a.m.keptAway(t.Context(), a.state, a.input))
}
