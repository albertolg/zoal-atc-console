package ground_test

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// These three came off one live flight at CYOW. Each is written the way it
// actually happened, because each was found by flying rather than by reading.

// A pilot asked to push back and was told to taxi across the airport.
//
// The prompt listed "push back" under taxi_request, so the model was doing
// exactly as it was told. A push is its own request: refused as the ramp's
// business until #1068, approved by Ground since, and never a route.
func TestAPushbackRequestIsNotAnsweredWithATaxiRoute(t *testing.T) {
	h := complexGround(t, judging("pushback_request", 0.95, nil))
	world := at("gate12")
	world.Ownship.HeadingDeg = 180
	h.World(world)

	result, err := h.Pilot(context.Background(), "Ottawa Ground, Test one two three, request pushback")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	said := result.Transmission.Text
	assert.NotContains(t, said, "taxi to", "a request to move backwards is not answered with a route")
	assert.NotContains(t, said, " via ")
	assert.NotContains(t, said, "hold short")
	assert.Contains(t, said, "push back approved")

	// No taxi was issued, so no taxi readback is being waited for.
	state := groundState(t, h)
	assert.Nil(t, state.Taxi, "no taxi is in force")
	assert.Empty(t, result.Timers, "and no readback is being waited for")
}

// The pilot had no time to read back: the reminder arrived while the
// instruction was still being spoken.
//
// The window was opened at the moment the turn was taken, and on the flight
// that found this the language model alone took thirteen seconds of it — then
// the transmission still had to reach the aeroplane and be read out loud.
func TestTheReadbackWindowStartsWhenThePilotCouldHaveHeardTheWords(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "Ground, Test one two three, gate twelve, taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Len(t, issued.Timers, 1)

	deadline := issued.Timers[0].Deadline
	require.False(t, deadline.IsZero())

	// The instruction is a dozen words and takes several seconds to say, so the
	// pilot's window starts after that rather than instead of it.
	window := deadline.Sub(scenarioNow)
	assert.Greater(t, window, 20*time.Second,
		"the window is longer than the bare twenty seconds, because the words take time to say")
	assert.Less(t, window, 60*time.Second,
		"and an unacknowledged hold short still does not sit unnoticed")
	assert.NotEmpty(t, issued.Transmission.Text)
}

// The same failure from the other side: the aircraft is told to be told again
// only once it has actually been given the words.
func TestDeliveryRestartsTheReadbackClock(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Len(t, issued.Timers, 1)
	decided := issued.Timers[0].Deadline

	// Time passes while the transmission queues and crosses to the aircraft.
	h.Advance(30 * time.Second)
	delivered, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)

	require.Len(t, delivered.Timers, 1, "the clock is restarted, not left running")
	assert.False(t, delivered.Timers[0].Cancel)
	assert.Equal(t, "ground.readback_overdue", delivered.Timers[0].Kind)
	assert.True(t, delivered.Timers[0].Deadline.After(decided),
		"a pilot who has only just been given the instruction has the full window to answer it")
}

// At CYOW the model took twenty-one seconds over the taxi request, the
// decision-time deadline came due while the instruction was still playing, and
// "verify taxi instructions" followed it straight away. A deadline that comes
// due before the delivery result says nothing and waits for it.
func TestNoReadbackReminderBeforeTheInstructionHasPlayed(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Len(t, issued.Timers, 1)

	h.Advance(time.Minute)
	early, err := h.Fire(context.Background(), issued.Timers[0])
	require.NoError(t, err)
	assert.Nil(t, early.Transmission, "nothing is asked of a pilot still hearing the instruction")
	require.Len(t, early.Timers, 1, "and the instruction is still watched")
	assert.False(t, early.Timers[0].Cancel)

	delivered, err := h.Delivery(context.Background(), contract.DeliveryResult{
		TransmissionID: issued.Transmission.ID, Delivered: true,
	})
	require.NoError(t, err)
	require.Len(t, delivered.Timers, 1)

	h.Advance(time.Minute)
	reminder, err := h.Fire(context.Background(), delivered.Timers[0])
	require.NoError(t, err)
	require.NotNil(t, reminder.Transmission, "once it has played, silence is a missing readback")
	assert.Contains(t, reminder.Transmission.Text, "verify taxi instructions")
}

// Ground refused a perfectly correct readback because the model had not put a
// callsign in its slots — even though the pilot plainly said one.
//
// "Taxi to runway 07 via Bravo/Charty. Hold short of runway 32 AC21." came back
// as a readback with a destination, a route and a hold short, and no callsign
// slot. Absence of extraction is not absence of speech.
func TestAReadbackIsAcceptedWhenThePilotSaidTheCallsignAndTheModelDidNotExtractIt(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		// Exactly what the live model returned: everything but the callsign.
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
			"destination": "runway 07", "route": "charlie alpha", "hold_short": "07",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))

	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(),
		"taxi to runway zero seven via charlie alpha, hold short of runway zero seven, test one two three")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)

	assert.Equal(t, "TEST123, readback correct.", result.Transmission.Text,
		"the pilot identified themselves; the model simply did not write it down")
	assert.True(t, groundState(t, h).Taxi.ReadBack)
}

// The rule it enforces is still enforced: a readback with no callsign anywhere
// in it is not this aircraft complying.
func TestAReadbackWithNoCallsignAtAllIsStillQueried(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
		{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
			"destination": "runway 07", "route": "charlie alpha", "hold_short": "07",
		}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))

	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	result, err := h.Pilot(context.Background(),
		"taxi to runway zero seven via charlie alpha, hold short of runway zero seven")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "verify callsign",
		"a correct readback from an unnamed aircraft is not this one complying")
	assert.False(t, groundState(t, h).Taxi.ReadBack)
}

// A callsign the transcriber wrote differently is the same callsign. The
// comparison is on the reduced form, so spoken phonetics and digits match the
// identity the simulator gave the flight.
func TestASpokenCallsignIsFoundHoweverItWasTranscribed(t *testing.T) {
	for name, said := range map[string]string{
		"digits":   "taxi to runway zero seven via charlie alpha, hold short zero seven, test 123",
		"phonetic": "taxi to runway zero seven via charlie alpha, hold short zero seven, test one two three",
		"trailing": "taxi to runway zero seven via charlie alpha, hold short zero seven, TEST123.",
	} {
		t.Run(name, func(t *testing.T) {
			model := &speaking{turns: []judgementStub{
				{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 07"}},
				{Intent: "readback", Confidence: 0.95, Slots: map[string]string{
					"destination": "runway 07", "route": "charlie alpha", "hold_short": "07",
				}},
			}}
			h := complexGround(t, model)
			h.World(at("gate12"))

			_, err := h.Pilot(context.Background(), "taxi runway zero seven")
			require.NoError(t, err)
			result, err := h.Pilot(context.Background(), said)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Equal(t, "TEST123, readback correct.", result.Transmission.Text)
		})
	}
}

// working is a field that publishes which runway it is using, the way a real
// one does through its own flows and its own reported weather.
func working(runway string) contract.Configuration {
	return contract.ConfigurationFunc(func(_ context.Context, airport string) (contract.RunwayInUse, bool, error) {
		if airport != "FAA-COMPLEX" {
			return contract.RunwayInUse{}, false, nil
		}
		return contract.RunwayInUse{Runway: runway, Reason: "wind"}, true, nil
	})
}

// complexGroundWorking is the fictional field with a runway in use, which is
// what a controller has in front of it at any staffed airport.
func complexGroundWorking(t *testing.T, model contract.LanguageModel, runway string) *scenario.Harness {
	t.Helper()
	return groundGiven(t, ground.Dependencies{
		Model: model, Surfaces: surfaces(), Stations: stations(), Field: working(runway),
	})
}

// A pilot who says only "ready for taxi" has made a complete and ordinary
// request. Ground assigns the departure runway; the pilot does not have to know
// it, and being asked for it is the console admitting it cannot read its own
// field.
//
// This was found live: the model returned the words of the request as the
// destination — destination "ready for taxi" — and Ground only consulted the
// runway in use when the slot was empty, so it asked.
func TestReadyForTaxiIsAnsweredWithTheRunwayInUse(t *testing.T) {
	for name, slots := range map[string]map[string]string{
		"no destination at all":       {"callsign": "test 123"},
		"the request read as a place": {"callsign": "test 123", "destination": "ready for taxi"},
		"a bare request":              {"callsign": "test 123", "destination": "request taxi"},
	} {
		t.Run(name, func(t *testing.T) {
			h := complexGroundWorking(t, judging("taxi_request", 0.95, slots), "07")
			h.World(at("gate12"))

			result, err := h.Pilot(context.Background(), "Ottawa Ground, Test one two three, ready for taxi")
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)

			assert.Contains(t, result.Transmission.Text, "runway zero seven",
				"the field is using 07 and the controller is the one who knows that")
			assert.NotContains(t, result.Transmission.Text, "say destination")
			assert.Equal(t, contract.CategoryInstruction, result.Transmission.Category)
		})
	}
}

// The opposite case, and the reason the rule is not simply "fall back whenever
// it does not resolve": a pilot who asked for a place this field does not have
// is never sent to a runway instead. A numbered gate or stand that does not
// exist is said so and another given (#1101); anywhere else is asked about.
func TestAPlaceThisFieldDoesNotHaveIsStillAskedAbout(t *testing.T) {
	for name, want := range map[string][2]string{
		"an unknown gate":  {"gate ninety nine", "there is no gate"},
		"an unknown stand": {"stand 4", "there is no stand 4"},
		"an unknown apron": {"the south apron", "say destination"},
	} {
		t.Run(name, func(t *testing.T) {
			said := want[0]
			h := complexGroundWorking(t,
				judging("taxi_request", 0.95, map[string]string{"destination": said}), "07")
			h.World(at("gate12"))

			result, err := h.Pilot(context.Background(), "Test one two three, taxi to "+said)
			require.NoError(t, err)
			require.NotNil(t, result.Transmission)
			assert.Contains(t, result.Transmission.Text, want[1])
			assert.NotContains(t, result.Transmission.Text, "runway zero seven",
				"a pilot who named somewhere is never redirected to a runway")
		})
	}
}

// A field that publishes no runway in use still has to ask. There is nothing to
// send anybody to, and inventing one would be the console making up the way an
// airport is being run.
func TestAFieldWithNoRunwayInUseStillAsks(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "ready for taxi"}))
	h.World(at("gate12"))

	result, err := h.Pilot(context.Background(), "Test one two three, ready for taxi")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Contains(t, result.Transmission.Text, "say destination")
}

// An aircraft stopped at the hold line it was sent to has received the
// instruction and complied with it. Ground asked for the readback twice anyway,
// while the pilot sat at the line reporting exactly that.
func TestReportingTheHoldShortRetiresTheReadbackReminder(t *testing.T) {
	model := &speaking{turns: []judgementStub{
		{Intent: "taxi_request", Confidence: 0.95, Slots: map[string]string{"destination": "runway 25"}},
		{Intent: "hold_short_report", Confidence: 0.95, Slots: map[string]string{"runway": "14"}},
	}}
	h := complexGround(t, model)
	h.World(at("gate12"))

	issued, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Equal(t, "14", groundState(t, h).Taxi.HoldShort)

	h.World(at("hold14"))
	reported, err := h.Pilot(context.Background(), "holding short of runway one four, test one two three")
	require.NoError(t, err)
	// The aircraft goes to Tower for the crossing, which is the point of
	// stopping there. Nothing is said until Tower agrees to take them.
	assert.Nil(t, reported.Transmission)
	require.Len(t, reported.Coordination, 1)
	assert.Equal(t, "ground.handoff", reported.Coordination[0].Kind)

	// And the console stops asking about a readback it has been answered by.
	var cancelled bool
	for _, timer := range reported.Timers {
		if timer.Cancel && timer.ID == issued.Transmission.ID+":readback" {
			cancelled = true
		}
	}
	assert.True(t, cancelled, "a pilot at the hold line is not still being asked to read it back")

	state := groundState(t, h)
	assert.True(t, state.Taxi.Heard, "Ground knows the words arrived")
	assert.False(t, state.Taxi.ReadBack, "and does not claim the pilot repeated them")
}

// Reporting a hold short at the runway Ground actually sent them to is the
// handoff, not a crossing: the departure runway is Tower's.
func TestReachingTheDepartureRunwayHandsOverToTower(t *testing.T) {
	h := complexGround(t, departingFrom14())
	offered := taxiToHold14(t, h)
	assert.Nil(t, offered.Transmission, "Tower is asked before the pilot is told")
	assert.Equal(t, "14", groundState(t, h).OfferedToTower)

	reported := takenByTower(t, h)
	assert.Contains(t, reported.Text, "contact Tower",
		"the departure runway is Tower's, and this is where Ground's job ends")
	assert.NotContains(t, reported.Text, "stand by for crossing")
	assert.True(t, groundState(t, h).HandedToTower)
}

// Arriving at the runway Ground taxied them to is something the console can
// see. Waiting to be told leaves an aircraft parked at the hold line on a
// frequency with nothing left to say to it, which is how this was found: the
// pilot had to call Ground to be sent to Tower.
func TestArrivingAtTheDepartureRunwayHandsOverWithoutBeingAsked(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)
	require.False(t, groundState(t, h).HandedToTower)

	h.World(at("hold07"))
	arrived, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, arrived.Transmission, "Tower is offered the aircraft first")
	assert.Equal(t, "07", groundState(t, h).OfferedToTower)

	// Offered once, not once per telemetry tick.
	again, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, again.Transmission)

	sent, err := h.Coordination(context.Background(), *towerSays("tower.handoff_accepted", "07"))
	require.NoError(t, err)
	require.NotNil(t, sent.Transmission)
	assert.Contains(t, sent.Transmission.Text, "contact Tower")
	assert.True(t, groundState(t, h).HandedToTower)
}

// A hold short on the way somewhere else is a handoff too, and it is a loan
// rather than a transfer: Tower owns the pavement and says the words, and the
// aeroplane comes back here with the taxi unfinished.
func TestArrivingAtACrossingOnTheWayLendsTheAircraftToTower(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 25"}))
	h.World(at("gate12"))
	issued, err := h.Pilot(context.Background(), "taxi runway two five")
	require.NoError(t, err)
	require.NotNil(t, issued.Transmission)
	require.Equal(t, "14", groundState(t, h).Taxi.HoldShort, "14 is crossed on the way to 25")

	h.World(at("hold14"))
	lent, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	require.Len(t, lent.Coordination, 1)
	assert.Equal(t, "ground.handoff", lent.Coordination[0].Kind)
	var payload map[string]string
	require.NoError(t, json.Unmarshal(lent.Coordination[0].Payload, &payload))
	assert.Equal(t, "crossing", payload["purpose"], "lent, not transferred")
	assert.Equal(t, "14", payload["runway"])
	assert.False(t, groundState(t, h).HandedToTower, "a crossing does not end Ground's interest")
}

// An aeroplane still rolling toward the line has not finished arriving, and a
// handoff spoken while it is moving is one the pilot answers and then has to
// interrupt to stop.
func TestAnAircraftStillRollingUpToTheLineIsNotHandedOver(t *testing.T) {
	h := complexGround(t, judging("taxi_request", 0.95, map[string]string{"destination": "runway 07"}))
	h.World(at("gate12"))
	_, err := h.Pilot(context.Background(), "taxi runway zero seven")
	require.NoError(t, err)

	rolling := at("hold07")
	rolling.Ownship.GroundspeedKts = 12
	h.World(rolling)
	moving, err := h.WorldChanged(context.Background(), contract.WorldPositionReport, "")
	require.NoError(t, err)
	assert.Nil(t, moving.Transmission)
	assert.False(t, groundState(t, h).HandedToTower)
}

// A field that publishes its tower from several positions has not published
// several frequencies for it. Counting the entries rather than the numbers is
// why an aircraft was told "contact Tower" and left to find 118.8 itself.
func TestOneChannelPublishedTwiceIsStillOneChannel(t *testing.T) {
	twice := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR_N", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
		}, nil
	})
	assert.Contains(t, handedOffWith(t, twice), "one one eight point eight",
		"one number, however many positions name it")
}

// Two genuinely different tower frequencies, with nothing published to tell
// them apart, still get a number: the first one.
//
// That is a reversal, taken at the user's direction after flying it twice. The
// old rule named the role and no number on the grounds that choosing between
// controllers belongs to the facility, and the premise is not true of this
// console: routing assigns a transcript by the frequency the pilot keyed up on,
// so both of these reach Tower, and there is no wrong one to be sent to. The
// only pilot who cannot act on the answer is the one given none, which is what
// happened.
//
// Where the names do carry the split, contract.Sectors answers first and this
// is never reached.
func TestTwoDifferentChannelsGetTheFirstPublished(t *testing.T) {
	differing := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR_N", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel + 25000},
		}, nil
	})
	said := handedOffWith(t, differing)
	assert.Contains(t, said, "contact Tower one one eight point eight",
		"a number the pilot can act on, and one this console answers on")
}

// handedOffWith taxis an aircraft to its departure runway and returns what
// Ground says when it gets there.
func handedOffWith(t *testing.T, stations contract.Stations) string {
	t.Helper()
	return handedOffWithAirspace(t, stations, nil)
}

// A field that publishes its tower on several different frequencies has not
// said which one works this aircraft. The published boundary has: whoever owns
// the sky the aeroplane is sitting in is the position it is being sent to.
//
// This is why a departure could name Tower's frequency while Ground, reading
// the whole list of published positions, could only say "contact Tower".
func TestSeveralTowerChannelsAreSettledByTheBoundary(t *testing.T) {
	two := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR_N", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel + 25000},
		}, nil
	})
	owner := contract.AirspaceFunc(func(_ context.Context, _, _, _ float64) (contract.StationView, bool, error) {
		return contract.StationView{
			ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX",
			Role: contract.RoleTower, FrequencyHz: towerChannel + 25000,
		}, true, nil
	})

	said := handedOffWithAirspace(t, two, owner)
	assert.Contains(t, said, "contact Tower")
	assert.Contains(t, said, "one one eight point eight two five",
		"the boundary names the tower that owns this piece of sky")
}

// A boundary that names somebody other than the role being handed to is not
// about this handoff, and is not used for it.
func TestABoundaryNamingAnotherRoleIsNotUsed(t *testing.T) {
	two := contract.StationsFunc(func(_ context.Context, airport string) ([]contract.StationView, error) {
		if airport != "FAA-COMPLEX" {
			return nil, nil
		}
		return []contract.StationView{
			{ID: "FAA_COMPLEX_GND", Facility: "FAA-COMPLEX", Role: contract.RoleGround, FrequencyHz: groundChannel},
			{ID: "FAA_COMPLEX_TWR_N", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel},
			{ID: "FAA_COMPLEX_TWR_S", Facility: "FAA-COMPLEX", Role: contract.RoleTower, FrequencyHz: towerChannel + 25000},
		}, nil
	})
	approach := contract.AirspaceFunc(func(_ context.Context, _, _, _ float64) (contract.StationView, bool, error) {
		return contract.StationView{
			ID: "FAA_COMPLEX_APP", Facility: "FAA-COMPLEX",
			Role: contract.RoleApproach, FrequencyHz: 119200000,
		}, true, nil
	})

	said := handedOffWithAirspace(t, two, approach)
	assert.Contains(t, said, "contact Tower")
	assert.NotContains(t, said, "one one niner point two")
}

// handedOffWithAirspace is handedOffWith at a field whose published airspace
// is known.
func handedOffWithAirspace(t *testing.T, stations contract.Stations, airspace contract.Airspace) string {
	t.Helper()
	h := groundGiven(t, ground.Dependencies{
		Model: departingFrom14(), Surfaces: surfaces(), Stations: stations, Airspace: airspace,
	})
	taxiToHold14(t, h)
	return takenByTower(t, h).Text
}
