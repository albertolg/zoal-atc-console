package fleet

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot"
	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/gateway"
	redisstore "github.com/x-z7a/zoal-atc-console/internal/redis"
	"github.com/x-z7a/zoal-atc-console/internal/traffic"
)

// startedDrawn waits for an aircraft to be drawn for the cockpits.
func startedDrawn(t *testing.T, client *redisstore.Client, flightID string) traffic.Participant {
	t.Helper()
	var drawn traffic.Participant
	require.Eventually(t, func() bool {
		all, err := redisstore.NewTrafficStore(client).Participants(t.Context(), time.Now(), time.Minute)
		if err != nil {
			return false
		}
		for _, p := range all {
			if p.FlightID == flightID {
				drawn = p
				return true
			}
		}
		return false
	}, startedWithin, startedLook, "the aircraft is drawn")
	return drawn
}

// startedMetresFrom is how far an aircraft is drawn from a place.
// startedMetresFrom is how far an A220-300 drawn facing east is from standing with its
// nose gear on a gate: it is drawn where it reports itself, back from there.
func startedMetresFrom(p traffic.Participant, latitude, longitude float64) float64 {
	back := motion.PerformanceOf("BCS3").Size.NoseGearAheadM
	stands := motion.Destination(motion.At(latitude, longitude), 270, back/motion.MetresPerNM)
	return motion.DistanceNM(motion.At(p.State.LatDeg, p.State.LonDeg), stands) * motion.MetresPerNM
}

// An operator's aircraft on the console flying the fleet is boarded at once:
// at the stand named, on the plan it was given, drawn, and listed until it is
// taken away, which ends its flight.
func TestAnOperatorBoardsListsAndTakesAwayAnAircraft(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.Traffic = true
	rig := startedFleet(t, cfg)
	rig.holds(t)
	ctx := t.Context()

	boarded, err := rig.Operator.Board(ctx, BoardRequest{Callsign: "ACA451", ICAOType: "bcs3", Airport: "WEST", Destination: "EAST",
		CruiseFt: 21000, Route: "ALPHA DCT BRAVO", Stand: "gate 2"})
	require.NoError(t, err)
	assert.False(t, boarded.Queued)
	aircraft, ok := boarded.Aircraft.(aipilot.Aircraft)
	require.True(t, ok)
	assert.Equal(t, boarded.FlightID, aircraft.FlightID)
	assert.True(t, flight.Simulated(boarded.FlightID))
	assert.Equal(t, "BCS3", aircraft.ICAOType)
	assert.Equal(t, startedDelivery, rig.Operator.cockpit.Tuned(boarded.FlightID), "on the first position a departure calls")

	plan, found, err := redisstore.NewFlightPlanStore(client, 0).Get(ctx, boarded.FlightID)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "operator", plan.Source)
	assert.Equal(t, "WEST", plan.Origin)
	assert.Equal(t, "EAST", plan.Destination)
	assert.InDelta(t, 21000, plan.CruiseAltFt, 0)
	require.Len(t, plan.Fixes, 2, "filed fix by fix")
	assert.Equal(t, "ALPHA", plan.Fixes[0].Ident)
	assert.Equal(t, "BRAVO", plan.Fixes[1].Ident)

	drawn := startedDrawn(t, client, boarded.FlightID)
	assert.Equal(t, "ACA451", drawn.Callsign)
	assert.True(t, drawn.State.OnGround)
	assert.Less(t, startedMetresFrom(drawn, 45.0035, -75.0125), 5.0, "at Gate 2")

	second, err := rig.Operator.Board(ctx, BoardRequest{Callsign: "ACA453", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
	require.NoError(t, err)
	assert.NotEqual(t, aircraft.ModeS, second.Aircraft.(aipilot.Aircraft).ModeS, "an address each")
	third, err := rig.Operator.Board(ctx, BoardRequest{Callsign: "ACA455", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
	require.NoError(t, err)
	assert.Less(t, startedMetresFrom(startedDrawn(t, client, second.FlightID), 45.0025, -75.0125), 5.0, "the first stand free is Gate 1")
	assert.Less(t, startedMetresFrom(startedDrawn(t, client, third.FlightID), 45.0045, -75.0125), 5.0, "and after it Gate 3")
	ids, err := rig.Operator.Aircraft(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{boarded.FlightID, second.FlightID, third.FlightID}, ids, "each once, in order")

	left, err := rig.Operator.Leave(ctx, boarded.FlightID)
	require.NoError(t, err)
	assert.Equal(t, Left{FlightID: boarded.FlightID}, left, "done here, not queued")
	ids, err = rig.Operator.Aircraft(ctx)
	require.NoError(t, err)
	assert.Equal(t, []string{second.FlightID, third.FlightID}, ids)
	require.NoError(t, rig.streams.EnsureGroup(ctx, flight.SessionEndedStream, "test"))
	ended, err := rig.streams.ReadNew(ctx, flight.SessionEndedStream, "test", "t", 16, startedLook)
	require.NoError(t, err)
	require.Len(t, ended, 1)
	assert.Equal(t, event.TypeFlightSessionEnded, ended[0].Event.Type)
	assert.Equal(t, boarded.FlightID, ended[0].Event.FlightID)
}

// An aircraft asked for in the air needs no stand and no field with a
// frequency: it flies from where it was put, on the channel it was given.
func TestAnOperatorPutsAnAircraftInTheAir(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.Traffic = true
	rig := startedFleet(t, cfg)
	rig.holds(t)
	boarded, err := rig.Operator.Board(t.Context(), BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "NOWHERE", Destination: "EAST",
		Airborne: &AirborneRequest{LatitudeDeg: 45, LongitudeDeg: -74.5, AltitudeFt: 12000, HeadingDeg: 90, GroundspeedKts: 300, FrequencyMHz: 132.45}})
	require.NoError(t, err)
	assert.Equal(t, worldCentre, rig.Operator.cockpit.Tuned(boarded.FlightID))
	drawn := startedDrawn(t, client, boarded.FlightID)
	assert.False(t, drawn.State.OnGround)
	assert.InDelta(t, 12000, drawn.State.AltFtMSL, 500)
	assert.Less(t, startedMetresFrom(drawn, 45, -74.5), 5*motion.MetresPerNM)
}

// The fleet says why it did not do what an operator asked, so the web layer
// can answer each differently (Failure), and flies nothing it refused.
func TestARefusedOperatorIsToldWhy(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	cfg := startedConfig(t, client, worldData(t, client), "console-a")
	cfg.Traffic = true
	rig := startedFleet(t, cfg)
	rig.holds(t)
	at := func(airport, stand string) BoardRequest {
		return BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: airport, Destination: "EAST", Stand: stand}
	}
	for _, c := range []struct {
		name    string
		request BoardRequest
		lease   error
		want    Failure
	}{
		{"no such airport", at("NOWHERE", ""), nil, Unplaceable},
		{"no such stand", at("WEST", "Gate 99"), nil, Unplaceable},
		{"a field with no stand", at("EAST", ""), nil, Unplaceable},
		{"another console flies it", at("WEST", ""), gateway.ErrFlightOwned, Conflict},
		{"the leases do not answer", at("WEST", ""), errStartedOutage, Unavailable},
	} {
		t.Run(c.name, func(t *testing.T) {
			if c.lease != nil {
				rig.leases.claiming.Store(&c.lease)
				defer rig.leases.claiming.Store(nil)
			}
			_, err := rig.Operator.Board(t.Context(), c.request)
			var refused *Refusal
			require.ErrorAs(t, err, &refused)
			assert.Equal(t, c.want, refused.Failure)
			if c.lease != nil {
				require.ErrorIs(t, err, c.lease)
			}
			ids, err := rig.Operator.Aircraft(t.Context())
			require.NoError(t, err)
			assert.Empty(t, ids)
		})
	}

	t.Run("a flight the fleet does not fly", func(t *testing.T) {
		_, err := rig.Operator.Leave(t.Context(), "ai:op:ACA999:1")
		require.ErrorContains(t, err, "ai:op:ACA999:1")
		assert.Equal(t, NotFlown, FailureOf(err))
	})

	t.Run("the stand of a refused aircraft is free", func(t *testing.T) {
		boarded, err := rig.Operator.Board(t.Context(), at("WEST", ""))
		require.NoError(t, err)
		assert.Less(t, startedMetresFrom(startedDrawn(t, client, boarded.FlightID), 45.0025, -75.0125), 5.0,
			"Gate 1, which two refused aircraft were put on")
	})
}

// Shared state that does not answer is Unavailable, whatever was asked.
func TestAnOperatorIsToldWhenSharedStateDoesNotAnswer(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	data := worldData(t, client)
	rig := startedFleet(t, startedConfig(t, client, data, "console-a"))
	rig.holds(t)
	other := startedFleet(t, startedConfig(t, client, data, "console-b"))
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	aloft := BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST",
		Airborne: &AirborneRequest{LatitudeDeg: 45, LongitudeDeg: -74.5, AltitudeFt: 12000, GroundspeedKts: 300, FrequencyMHz: 132.45}}

	refused := map[string]error{}
	_, refused["the list is not read"] = rig.Operator.Aircraft(gone)
	_, refused["the plan is not filed"] = rig.Operator.Board(gone, aloft)
	_, refused["the board request is not queued"] = other.Operator.Board(gone, aloft)
	_, refused["the leave request is not queued"] = other.Operator.Leave(gone, "ai:op:ACA451:1")
	boarded, err := rig.Operator.Board(t.Context(), aloft)
	require.NoError(t, err)
	rig.leases.releasing.Store(&errStartedOutage)
	_, refused["the lease is not given back"] = rig.Operator.Leave(t.Context(), boarded.FlightID)
	for name, err := range refused {
		var why *Refusal
		if assert.ErrorAs(t, err, &why, name) {
			assert.Equal(t, Unavailable, why.Failure, name)
		}
	}
}

// An operator reaches whichever console the load balancer picks. One not
// flying the fleet puts the request in line and says so, the holder carries it
// out, and either lists what is flown.
func TestAnOperatorOnAConsoleNotFlyingTheFleetIsServedByTheOneThatIs(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	data := worldData(t, client)
	holder := startedFleet(t, startedConfig(t, client, data, "console-a"))
	holder.holds(t)
	other := startedFleet(t, startedConfig(t, client, data, "console-b"))
	ctx := t.Context()

	asked, err := other.Operator.Board(ctx, BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
	require.NoError(t, err)
	assert.True(t, asked.Queued)
	assert.Nil(t, asked.Aircraft, "nothing is boarded yet")
	lists := func(o *Operator, want ...string) func() bool {
		return func() bool {
			ids, err := o.Aircraft(ctx)
			return err == nil && assert.ObjectsAreEqual(append([]string{}, want...), append([]string{}, ids...))
		}
	}
	require.Eventually(t, lists(holder.Operator, asked.FlightID), startedWithin, startedLook, "the holder boards it, under the ID the operator was given")
	require.Eventually(t, lists(other.Operator, asked.FlightID), startedWithin, startedLook, "the other console lists it")
	assert.False(t, other.Operator.aboard(asked.FlightID), "and does not fly it")

	left, err := other.Operator.Leave(ctx, asked.FlightID)
	require.NoError(t, err)
	assert.Equal(t, Left{FlightID: asked.FlightID, Queued: true}, left)
	require.Eventually(t, lists(holder.Operator), startedWithin, startedLook, "the holder takes it away")
	require.Eventually(t, lists(other.Operator), startedWithin, startedLook)
}

// Nobody waits on the answer to a request put in line, so what the holder
// could not do is in its log, and the next request is still carried out.
func TestAQueuedRequestThatFailsIsInTheHoldersLog(t *testing.T) {
	t.Parallel()
	client := worldRedis(t)
	rig := startedFleet(t, startedConfig(t, client, worldData(t, client), "console-a"))
	rig.holds(t)
	boarded, err := rig.Operator.Board(t.Context(), BoardRequest{Callsign: "ACA451", ICAOType: "BCS3", Airport: "WEST", Destination: "EAST"})
	require.NoError(t, err)
	lost := errors.New("the lease was not given back")
	rig.leases.releasing.Store(&lost)

	for _, request := range []fleetRequest{
		{Kind: requestBoard, FlightID: "ai:op:ACA453:1", Board: &BoardRequest{Callsign: "ACA453", Airport: "NOWHERE", Destination: "EAST"}},
		{Kind: requestLeave, FlightID: "ai:op:ACA999:1"},
		{Kind: requestLeave, FlightID: boarded.FlightID},
		{Kind: requestBoard, FlightID: "ai:op:ACA455:1", Board: &BoardRequest{Callsign: "ACA455", Airport: "WEST", Destination: "EAST"}},
	} {
		body, err := json.Marshal(request)
		require.NoError(t, err)
		require.NoError(t, rig.Operator.roster.store.Request(t.Context(), body))
	}
	require.Eventually(t, func() bool { return rig.Operator.aboard("ai:op:ACA455:1") }, startedWithin, startedLook, "the last is boarded")
	assert.True(t, rig.log.says("level=WARN", "not boarded", "ai:op:ACA453:1", "NOWHERE is not in the navdata"))
	assert.True(t, rig.log.says("does not fly", "ai:op:ACA999:1"))
	assert.True(t, rig.log.says("level=WARN", "did not leave", boarded.FlightID, lost.Error()))
}
