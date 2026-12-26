package approach

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// goesOn flies it straight on for a while with a report every ten seconds, and is
// what it was told to do about its approach, if anything.
func (a *flownOn) goesOn(t *testing.T, length time.Duration, each ...func()) *contract.Transmission {
	t.Helper()
	const every = 10 * time.Second
	for elapsed := time.Duration(0); elapsed < length; elapsed += every {
		at := a.input.World.Ownship.Ahead(every)
		a.input.World.Ownship.LatitudeDeg, a.input.World.Ownship.LongitudeDeg = at.LatitudeDeg, at.LongitudeDeg
		a.input.OccurredAt = a.input.OccurredAt.Add(every)
		a.input.World.ObservedAt = a.input.OccurredAt
		for _, change := range each {
			change()
		}
		outcome, err := a.m.observe(t.Context(), a.state, a.input)
		require.NoError(t, err)
		outcome, err = perishable(a.state, a.input, outcome)
		require.NoError(t, err)
		a.reduce(t, outcome.Events...)
		for _, event := range outcome.Events {
			if event.Kind == eventApproachWithdrawn {
				return outcome.Transmission
			}
		}
	}
	return nil
}

func (a *flownOn) reduce(t *testing.T, events ...contract.DomainEvent) {
	t.Helper()
	raw, err := a.m.Reduce(encodeState(a.state), events)
	require.NoError(t, err)
	a.state, err = decodeState(raw)
	require.NoError(t, err)
}

// GJS4554 went around at O'Hare during seven minutes without a report, still on record
// as cleared, and flew west until the recording ended an hour later.
func goneAround() *flownOn {
	a := ohareArrival(-6, 1.5, 286, 4000)
	a.cleared()
	return a
}

func TestAnArrivalFlyingAwayFromItsApproachIsVectoredAgain(t *testing.T) {
	for name, a := range map[string]*flownOn{
		"gone around, and nobody told": goneAround(),
		"through the final and on":     ohareArrival(14, -1, 205, 4000),
		"never turned from a downwind": ohareArrival(8, 5, 90, 4000),
	} {
		t.Run(name, func(t *testing.T) {
			a.cleared()
			said := a.goesOn(t, 4*time.Minute)
			require.NotNil(t, said)
			assert.Contains(t, said.Text, "cancel approach clearance, turn ")
			assert.True(t, said.RequiresReadback)
			require.GreaterOrEqual(t, len(said.Elements), 2)
			assert.Equal(t, contract.ElementCancelApproach, said.Elements[0].Kind)
			assert.Equal(t, contract.ElementFlyHeading, said.Elements[1].Kind)
			assert.Nil(t, a.state.Approach)
			assert.Nil(t, a.state.GivenUp, "it was heard, so it cannot come back as heard after all")
			require.NotNil(t, a.state.Vectoring)
			assert.Equal(t, "I28C", a.state.Vectoring.Ident)

			a.reduce(t, event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: said.ID, Reason: contract.DeliveryStale, At: a.input.OccurredAt}),
				event(t, eventUnsaid, unsaid{ID: said.ID}))
			require.NotNil(t, a.state.Approach, "never told, it is still cleared")
			assert.Zero(t, a.state.Cancelled)
		})
	}
}

func event(t *testing.T, kind string, payload any) contract.DomainEvent {
	t.Helper()
	made, err := contract.Event(kind, payload)
	require.NoError(t, err)
	return made
}

func TestAnApproachIsNotCancelledForAnyOther(t *testing.T) {
	for name, but := range map[string]func(a *flownOn){
		"with Tower":                     func(a *flownOn) { a.state.HandedTo = string(contract.RoleTower) },
		"on the published missed":        func(a *flownOn) { a.state.OnMissed = true },
		"handed back by Tower":           func(a *flownOn) { a.state.MissedPending = true },
		"climbing away":                  func(a *flownOn) { a.input.World.Ownship.VerticalSpeedFpm = 1800 },
		"in an emergency":                func(a *flownOn) { a.state.Emergency = &Emergency{} },
		"on a visual":                    func(a *flownOn) { a.state.Approach.Kind = "visual" },
		"on a curved approach":           func(a *flownOn) { a.state.Approach.Curved = true },
		"cleared from a fix":             func(a *flownOn) { a.state.Approach.From = "WAVIE" },
		"on its published route":         func(a *flownOn) { a.state.Approach.OffRoute = false },
		"not yet heard":                  func(a *flownOn) { a.state.Approach.Heard, a.state.Approach.ReadBack = false, false },
		"cancelled twice, and no longer": func(a *flownOn) { a.state.Cancelled = mostCancelled },
	} {
		t.Run(name, func(t *testing.T) {
			a := goneAround()
			but(a)
			assert.Nil(t, a.goesOn(t, 5*time.Minute))
		})
	}
	t.Run("on the final", func(t *testing.T) {
		a := ohareArrival(24, 0.1, 270, 4000)
		a.cleared()
		assert.Nil(t, a.goesOn(t, 3*time.Minute))
	})
	t.Run("on its way to the final", func(t *testing.T) {
		a := ohareArrival(22, 7, 240, 4000)
		a.cleared()
		assert.Nil(t, a.goesOn(t, 3*time.Minute))
	})
	t.Run("still turning, a minute and a quarter", func(t *testing.T) {
		a := ohareArrival(8, 5, 90, 4000)
		a.cleared()
		assert.Nil(t, a.goesOn(t, 75*time.Second))
		a.input.World.Ownship.HeadingDeg, a.input.World.Ownship.GroundTrackDeg = 240, 240
		assert.Nil(t, a.goesOn(t, 60*time.Second))
		assert.Nil(t, a.state.Leaving)
	})
	t.Run("on old positions", func(t *testing.T) {
		a := goneAround()
		assert.Nil(t, a.goesOn(t, 5*time.Minute, func() { a.input.World.ObservedAt = a.input.OccurredAt.Add(-time.Minute) }))
	})
	t.Run("on one position out of place", func(t *testing.T) {
		a := ohareArrival(24, 0.1, 270, 4000)
		a.cleared()
		straight := a.input.World.Ownship
		a.input.World.Ownship = goneAround().input.World.Ownship
		assert.Nil(t, a.goesOn(t, 10*time.Second))
		require.NotNil(t, a.state.Leaving)
		a.input.World.Ownship = straight
		assert.Nil(t, a.goesOn(t, 3*time.Minute))
		assert.Nil(t, a.state.Leaving)
	})
}

// turnedOn is a turn onto final decided and waiting for the channel, given to an
// aircraft on vectors at 4,000 ft on heading 240.
func turnedOn(t *testing.T) *flownOn {
	t.Helper()
	a := ohareArrival(18, 5, 236, 5000)
	a.told(Assignment{HeadingDeg: 240, HeadingTrueDeg: 236, AltitudeFt: 5000})
	before := a.state.worked()
	a.reduce(t,
		event(t, eventRadarDecided, radarDecision{ID: "clearance", At: a.input.OccurredAt, Since: a.input.OccurredAt, Instructs: true, Before: before}),
		event(t, eventApproachCleared, approachCleared{Clearance: Clearance{ID: "clearance", Kind: "ils", Ident: "I28C", Runway: "28C",
			OffRoute: true, At: a.input.OccurredAt, Phrase: contract.Phrase{Text: "SKW6228, turn right heading two four five, cleared ILS runway two eight center approach."}}}))
	return a
}

// thenLevel is a level given behind it, for traffic.
func (a *flownOn) thenLevel(t *testing.T) {
	t.Helper()
	at := a.input.OccurredAt.Add(16 * time.Second)
	a.reduce(t,
		event(t, eventRadarDecided, radarDecision{ID: "level", At: at, Since: at, Instructs: true, Before: a.state.worked()}),
		event(t, eventAltitudeIssued, altitudeIssued{Assignment: Assignment{ID: "level", AltitudeFt: 4000, At: at}}))
}

func (a *flownOn) neverSaid(t *testing.T, id string) {
	t.Helper()
	a.reduce(t, event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: id, Reason: contract.DeliveryStale, At: a.input.OccurredAt}),
		event(t, eventUnsaid, unsaid{ID: id}))
}

// AAL1460 was given a level sixteen seconds behind a clearance it never heard. The
// clearance stayed on record, and it flew on through the final and out of the area.
func TestAClearanceNobodyHeardIsTakenBackWithALevelSaidSince(t *testing.T) {
	a := turnedOn(t)
	a.thenLevel(t)
	a.neverSaid(t, "clearance")
	assert.Nil(t, a.state.Approach)
	require.NotNil(t, a.state.Vectoring, "it is still on the vectors it had")
	require.NotNil(t, a.state.Assigned)
	assert.Equal(t, "level", a.state.Assigned.ID)
	assert.Equal(t, 240, a.state.Assigned.HeadingDeg)

	a.neverSaid(t, "level")
	assert.Nil(t, a.state.Approach, "nor does the level bring it back")
	require.NotNil(t, a.state.Vectoring)
	require.NotNil(t, a.state.Assigned)
	assert.Equal(t, "told", a.state.Assigned.ID)
}

// CAO3107's clearance was withdrawn by the readback clock forty seconds before word
// came that it had never been said. It flew two hundred and fifty miles.
func TestAClearanceWithdrawnUnheardLeavesTheVectors(t *testing.T) {
	a := turnedOn(t)
	a.reduce(t, event(t, eventApproachWithdrawn, approachWithdrawn{ID: "clearance", Reason: "no_delivery_result"}))
	for range 2 {
		assert.Nil(t, a.state.Approach)
		require.NotNil(t, a.state.Vectoring)
		require.NotNil(t, a.state.Assigned)
		assert.Equal(t, 240, a.state.Assigned.HeadingDeg)
		a.neverSaid(t, "clearance")
	}
}

// UAL1005 was cleared, and called four aircraft in the fifteen seconds after. The
// calls pushed the clearance out of what is remembered, and it was out of date half a
// minute later. It was then cleared again as an aircraft on no vectors.
func TestTrafficCallsDoNotMakeAClearanceForgotten(t *testing.T) {
	a := turnedOn(t)
	for i := range 2 * mostUnheard {
		at := a.input.OccurredAt.Add(time.Duration(i+1) * time.Second)
		a.reduce(t, event(t, eventRadarDecided, radarDecision{ID: fmt.Sprintf("call %d", i), At: at, Since: at, Calls: true, Before: a.state.worked()}))
	}
	assert.Len(t, a.state.Unheard, 1+mostUnheard, "the calls are bounded")
	assert.Equal(t, "clearance", a.state.Unheard[0].ID)

	a.neverSaid(t, "clearance")
	assert.Nil(t, a.state.Approach)
	require.NotNil(t, a.state.Vectoring, "it is still on the vectors it had")
	require.NotNil(t, a.state.Assigned)
	assert.Equal(t, 240, a.state.Assigned.HeadingDeg)
	assert.False(t, a.state.OwedSince.IsZero(), "and keeps its place in line")
}

func TestALevelTakenBackLeavesTheClearanceAsHeard(t *testing.T) {
	a := turnedOn(t)
	a.thenLevel(t)
	a.reduce(t, event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: "clearance", Delivered: true, At: a.input.OccurredAt}),
		event(t, eventTransmissionConfirmed, transmissionConfirmed{ID: "clearance", ReadBack: true}))
	a.neverSaid(t, "level")
	require.NotNil(t, a.state.Approach)
	assert.True(t, a.state.Approach.Heard)
	assert.True(t, a.state.Approach.ReadBack)
}

func TestNothingIsGivenBehindAClearanceWaitingToBeSaid(t *testing.T) {
	a := turnedOn(t)
	a.state.WantedFt = 4000
	level := func(after time.Duration) string {
		a.input.OccurredAt = a.state.Approach.At.Add(after)
		outcome, err := a.m.observe(t.Context(), a.state, a.input)
		require.NoError(t, err)
		if outcome.Transmission == nil {
			return ""
		}
		return outcome.Transmission.Text
	}
	assert.Empty(t, level(12*time.Second))
	a.reduce(t, event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: "clearance", Delivered: true, At: a.input.OccurredAt}),
		event(t, eventTransmissionConfirmed, transmissionConfirmed{ID: "clearance", ReadBack: true}))
	assert.Contains(t, level(24*time.Second), "four thousand")
}

// N106 read back the heading before while its clearance waited for the channel. It was
// told "negative" and cleared by words that carried no clearance to its cockpit.
func TestAReadbackOfTheInstructionBeforeAClearanceWaitingIsNotWrong(t *testing.T) {
	a := turnedOn(t)
	a.m.model = contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		return contract.ModelResponse{RequestID: request.ID, Task: request.Task,
			Text: `{"verdict":"incorrect","confidence":0.95,"element":"heading","expected":"245","heard":"240"}`}, nil
	})
	a.input.Transcript = &contract.Transcript{Text: "heading two four zero, SKW6228"}
	a.input.OccurredAt = a.input.OccurredAt.Add(8 * time.Second)
	early, err := a.m.readback(t.Context(), &recorder{}, a.state, 1, a.input)
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "they have not heard the clearance yet")

	a.reduce(t, event(t, eventDeliveryRecorded, deliveryRecorded{TransmissionID: "clearance", Delivered: true, At: a.input.OccurredAt}),
		event(t, eventTransmissionConfirmed, transmissionConfirmed{ID: "clearance"}))
	wrong, err := a.m.readback(t.Context(), &recorder{}, a.state, 1, a.input)
	require.NoError(t, err)
	require.NotNil(t, wrong.Transmission)
	assert.Contains(t, wrong.Transmission.Text, "negative.")
	require.NotEmpty(t, wrong.Transmission.Elements)
	assert.Equal(t, contract.ElementClearedApproach, wrong.Transmission.Elements[0].Kind)
}
