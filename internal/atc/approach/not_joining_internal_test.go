package approach

import (
	"context"
	"fmt"
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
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
	t.Run("from a fix, through the final short of the runway", func(t *testing.T) {
		a := ohareArrival(14, -1, 205, 4000)
		a.cleared()
		a.state.Approach.From = "WAVIE"
		assert.Nil(t, a.goesOn(t, 5*time.Minute))
	})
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

// ual1047 is UAL1047 at a simulated Denver, cleared from PURRL for the ILS to 35R and too
// high for it, a mile short of the runway. It flew over it and the published missed
// approach to its hold, told nobody, and was there two hours later, still on record as
// cleared.
func ual1047(t *testing.T) *flownOn {
	t.Helper()
	a := denverArrival("35R", 39.8420, -104.6454, 10565, 319, 305)
	end := func(ident string, latitude, longitude float64) contract.RunwayEnd {
		return contract.RunwayEnd{Ident: ident, LatitudeDeg: latitude, LongitudeDeg: longitude}
	}
	a.m.surfaces = contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{AirportID: "KDEN", Runways: []contract.Runway{
			{Ends: []contract.RunwayEnd{end("35R", 39.832019, -104.641726), end("17L", 39.864951, -104.641315)}}}}, true, nil
	})
	a.m.airports = contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
		return contract.Airport{ICAO: "KDEN", Country: "United States", LatitudeDeg: 39.8617, LongitudeDeg: -104.6732, ElevationFt: 5434,
			TransitionAltitudeFt: 18000, MagneticVariationDeg: -8, MagneticVariationKnown: true,
			Procedures: []contract.Procedure{denverILS("I35R", "35R", "DRUMM", "FRONZ", 353)}}, true, nil
	})
	a.input.Flight.Callsign = "UAL1047"
	a.state.Approach = &Clearance{Kind: "ils", Ident: "I35R", Runway: "35R", From: "PURRL", FromFt: 10900, OffRoute: true, Heard: true, ReadBack: true}
	a.state.Approach.ID = "clearance"
	return a
}

// overflew is UAL1047 past the runway: minutes since it was a mile short of it, where it
// was, its altitude, track, groundspeed and rate of climb.
var overflew = [][7]float64{
	{1, 39.9055, -104.6354, 8491, 25, 215, -1717}, {1.5, 39.9303, -104.6406, 7723, 328, 170, -1359},
	{2, 39.9522, -104.6398, 7074, 358, 162, -1293}, {2.25, 39.9627, -104.6400, 6772, 0, 162, -1293},
	{2.5, 39.9747, -104.6399, 6428, 0, 162, -1293}, {2.75, 39.9852, -104.6398, 6126, 0, 162, -1293},
	{3, 39.9973, -104.6397, 5781, 0, 162, -1293}, {3.25, 40.0080, -104.6395, 5585, 0, 176, 453},
	{3.5, 40.0222, -104.6389, 6042, 9, 208, 2000}, {3.75, 40.0349, -104.6305, 6508, 42, 236, 2000},
	{4, 40.0442, -104.6103, 7042, 75, 250, 2000}, {4.25, 40.0447, -104.5893, 7508, 96, 250, 2000},
	{4.5, 40.0428, -104.5652, 8042, 96, 250, 2000}, {4.75, 40.0411, -104.5442, 8508, 96, 250, 2000},
	{5, 40.0391, -104.5202, 9042, 96, 250, 2000}, {5.5, 40.0355, -104.4751, 9983, 96, 250, 717},
	{6, 40.0321, -104.4300, 10000, 90, 250, 0}, {6.5, 40.0413, -104.3867, 10554, 63, 250, 2000},
	{7, 40.0593, -104.3480, 10900, 55, 250, 0}, {7.5, 40.0798, -104.3114, 10900, 52, 250, 0},
	{8, 40.1012, -104.2757, 10900, 51, 250, 0},
}

// asRecorded flies the track, and is what it was told about its approach and when.
func (a *flownOn) asRecorded(t *testing.T, track [][7]float64) (*contract.Transmission, float64) {
	t.Helper()
	began := a.input.OccurredAt
	for _, p := range track {
		a.input.OccurredAt = began.Add(time.Duration(p[0] * float64(time.Minute)))
		a.input.World.ObservedAt = a.input.OccurredAt
		o := &a.input.World.Ownship
		o.LatitudeDeg, o.LongitudeDeg, o.AltitudeFtMSL = p[1], p[2], p[3]
		o.HeadingDeg, o.GroundTrackDeg, o.GroundspeedKts, o.VerticalSpeedFpm = p[4], p[4], p[5], p[6]
		outcome, err := a.m.observe(t.Context(), a.state, a.input)
		require.NoError(t, err)
		a.reduce(t, outcome.Events...)
		for _, event := range outcome.Events {
			if event.Kind == eventApproachWithdrawn {
				return outcome.Transmission, p[0]
			}
		}
	}
	return nil, 0
}

func TestAnApproachBegunAtAFixIsOverPastItsRunway(t *testing.T) {
	a := ual1047(t)
	said, after := a.asRecorded(t, overflew)
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "cancel approach clearance, turn ")
	assert.Less(t, after, 6.0, "minutes, and before it was in the hold")
	assert.Greater(t, a.input.World.Ownship.AltitudeFtMSL, 8700.0, "it climbs before it is turned")
	assert.Nil(t, a.state.Approach)
	require.NotNil(t, a.state.Vectoring, "it is worked again")
	assert.Equal(t, "I35R", a.state.Vectoring.Ident)
}

func TestAnApproachBegunAtAFixIsLeftToThePilot(t *testing.T) {
	straight := func(minutes int, latitude, longitude, altitudeFt, track, knots, climb float64) (flown [][7]float64) {
		here := geo.At(latitude, longitude)
		for i := range minutes * 6 {
			at := here.Ahead(track, knots, time.Duration(i)*10*time.Second)
			flown = append(flown, [7]float64{float64(i) / 6, at.LatitudeDeg, at.LongitudeDeg, altitudeFt, track, knots, climb})
		}
		return flown
	}
	// Four miles from the field all the way round it.
	var circling [][7]float64
	field := geo.At(39.848, -104.6415)
	for i := range 40 {
		track := float64((360 + i*15) % 360)
		at := field.Ahead(math.Mod(track+270, 360), 4*360, 10*time.Second)
		circling = append(circling, [7]float64{float64(i) / 3, at.LatitudeDeg, at.LongitudeDeg, 6500, track, 150, 0})
	}
	for name, c := range map[string]struct {
		track [][7]float64
		but   func(*State)
	}{
		"on its way to the fix":             {straight(5, 39.75, -104.30, 11000, 217, 250, 0), nil},
		"on its way there from beyond":      {straight(6, 40.10, -104.45, 11000, 189, 250, 0), nil},
		"down the final":                    {straight(4, 39.60, -104.6446, 9000, 0.4, 170, -700), nil},
		"outbound in a procedure turn":      {straight(5, 39.70, -104.6433, 9000, 180, 180, 0), nil},
		"off to the side of a turn like it": {straight(3, 39.55, -104.6450, 9000, 225, 180, 0), nil},
		"circling to land":                  {circling, nil},
		"past the runway and still low":     {straight(6, 39.94, -104.6415, 6500, 0, 160, 0), nil},
		"past the runway, with Tower":       {overflew, func(s *State) { s.HandedTo = string(contract.RoleTower) }},
		"a missed approach it reported":     {overflew, func(s *State) { s.OnMissed = true }},
		"one Tower reported":                {overflew, func(s *State) { s.MissedPending = true }},
		"a curved approach":                 {overflew, func(s *State) { s.Approach.Curved = true }},
		"a visual":                          {overflew, func(s *State) { s.Approach.Kind = "visual" }},
	} {
		t.Run(name, func(t *testing.T) {
			a := ual1047(t)
			if c.but != nil {
				c.but(&a.state)
			}
			said, after := a.asRecorded(t, c.track)
			assert.Nil(t, said, "cancelled after %.1f minutes", after)
		})
	}
}
