package activation_test

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/activation"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The channel a handoff named is recorded from the words that named it, so
// routing can tell a pilot who has changed frequency from one who has not.
func TestAHandoffRecordsTheChannelThePilotWasGiven(t *testing.T) {
	worker, _, _, noted := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{
			Transmission: &contract.Transmission{
				ID: "tx-1", Role: contract.RoleGround, FrequencyHz: groundChannel,
				Category: contract.CategoryInstruction,
				Text:     "TEST123, contact Tower one one eight point niner five.",
			},
			Coordination: []contract.CoordinationEffect{{
				Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
				StationID: "CYOW_TWR", Payload: []byte(`{"runway":"25"}`),
			}},
		})))

	noted.mu.Lock()
	defer noted.mu.Unlock()
	assert.Equal(t, contract.FrequencyHz(118950000), noted.channels["flight-a"])
}

func TestRadarStaysWithTheNamedCentreUntilHandoffOnASharedChannel(t *testing.T) {
	ctx := context.Background()
	previous := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Role: contract.RoleCenter, FrequencyHz: groundChannel}
	next := contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Role: contract.RoleCenter, FrequencyHz: groundChannel}
	tracking := flights{"flight-a": {
		ID: "flight-a", ActiveFrequencyHz: groundChannel, ObservedAt: flying,
		Ownship: contract.AircraftState{LatitudeDeg: 44.35, LongitudeDeg: -78.05, AltitudeFtMSL: 23500},
	}}
	worker, out, _, noted := consoleOver(t, tracking, pictures{}, &namedCentres{
		airspace: next, owned: true,
		byID: map[string]contract.StationView{previous.ID: previous, next.ID: next},
	})
	require.NoError(t, noted.Handed(ctx, "flight-a", previous.Role, previous.ID, groundChannel, time.Time{}))
	require.NoError(t, noted.Note(ctx, "flight-a", next.Role, next.Facility, next.ID))

	require.NoError(t, worker.Reported(ctx, telemetry(flying)))
	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	assert.Equal(t, previous.ID, inputs[0].Station.ID)
	assert.True(t, inputs[0].OnFrequency())

	require.NoError(t, worker.Outcome(ctx, "controller-outcome-center", outcome(contract.RoleCenter, contract.Outcome{
		Transmission: &contract.Transmission{
			FrequencyHz: groundChannel, Text: "TEST123, contact Toronto Centre one two one point niner.",
		},
		Coordination: []contract.CoordinationEffect{{
			Kind: "center.handoff", From: previous.Role, To: next.Role, StationID: next.ID,
		}},
	})))
	id, channel, err := noted.HandedContact(ctx, "flight-a")
	require.NoError(t, err)
	assert.Equal(t, next.ID, id)
	assert.Equal(t, groundChannel, channel)
	require.NoError(t, worker.Reported(ctx, telemetry(flying.Add(time.Minute))))
	inputs = out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 3)
	assert.Equal(t, next.ID, inputs[1].Station.ID, "the transfer reaches the named sector")
	assert.Equal(t, next.ID, inputs[2].Station.ID, "only that sector gets subsequent radar updates")
	assert.True(t, inputs[2].OnFrequency())
}

type namedCentres struct {
	stations
	byID map[string]contract.StationView
}

func (s *namedCentres) EnroutePosition(_ context.Context, id string, channel contract.FrequencyHz) (contract.StationView, bool, error) {
	station, found := s.byID[id]
	return station, found && station.FrequencyHz == channel, nil
}

// A handoff that names no channel forgets the last one.
func TestAHandoffNamingNoChannelRecordsNone(t *testing.T) {
	worker, _, _, noted := console(t)

	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-ground",
		outcome(contract.RoleGround, contract.Outcome{Coordination: []contract.CoordinationEffect{{
			Kind: "ground.handoff", From: contract.RoleGround, To: contract.RoleTower,
			StationID: "CYOW_TWR", Payload: []byte(`{"runway":"25"}`),
		}}})))

	noted.mu.Lock()
	defer noted.mu.Unlock()
	channel, recorded := noted.channels["flight-a"]
	assert.True(t, recorded)
	assert.Zero(t, channel)
}

// A deadline is the position's that set it, and fires there: Ground North's
// readback reminder is North's, even when the flight is now with South.
func TestATimerFiresAtThePositionThatSetIt(t *testing.T) {
	worker, out, held, _ := console(t)
	require.NoError(t, held.Schedule(context.Background(), activation.Timer{
		FlightID: "flight-a", Role: contract.RoleGround,
		ID: "tx:readback", Kind: "ground.readback_overdue", Deadline: flying.Add(-time.Second),
		Station: "CYOW_GND_NORTH", Facility: "CYOW",
	}))

	require.NoError(t, worker.FireDue(context.Background()))

	inputs := out.inputs(t, contract.RoleGround)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CYOW_GND_NORTH", inputs[0].Station.ID, "not the position custody resolves")
	assert.Zero(t, inputs[0].Station.FrequencyHz,
		"a position that cannot be found keeps its record and reaches nobody")
}

// An arrival descending into a terminal area under a centre is still the
// centre's until the centre hands it on: the terminal's volume is the smallest
// over it, and the centre's own still covers it. Into Chengdu, Kunming Center
// heard nothing of AC21 once it was below the terminal ceiling, so it never
// handed it to Approach.
func TestACentreKeepsAnArrivalDescendingIntoTheTerminalArea(t *testing.T) {
	approach := contract.StationView{ID: "CYOW_APP", Facility: "CYOW", Role: contract.RoleApproach, FrequencyHz: 135150000}
	centre := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", Role: contract.RoleCenter, FrequencyHz: centreChannel}
	worker, out, _, noted := consoleWith(t, stations{
		published: map[contract.Role]contract.StationView{contract.RoleApproach: approach},
		airspace:  approach, owned: true,
		covering: []contract.StationView{approach, centre},
	})
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleCenter, "CZUL", "CZUL_CTR"))

	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1, "the centre still hears about its arrival")
	assert.Equal(t, "CZUL_CTR", inputs[0].Station.ID)
}

// reaching is a directory that also says a centre works a second channel.
type reaching struct {
	stations
	second contract.StationView
}

func (r *reaching) Reaches(_ context.Context, stationID string, channel contract.FrequencyHz, _ contract.AircraftState) (contract.StationView, bool, error) {
	if stationID == r.second.ID && channel == r.second.FrequencyHz {
		return r.second, true, nil
	}
	return contract.StationView{}, false, nil
}

// A centre's radar input carries the channel the pilot is working it on, not
// the one its airspace happens to name. Over Guangxi, AC21 was on Guangzhou's
// 118.975 while every input named Guangzhou on 118.95. All were refused as
// not addressable, and the handoff to Hanoi never came.
func TestACentreIsReachedOnTheChannelThePilotIsOn(t *testing.T) {
	named := contract.StationView{ID: "ZGZU_CTR", Facility: "ZGZU", Name: "GUANGZHOU", Role: contract.RoleCenter, FrequencyHz: 118950000}
	second := named
	second.FrequencyHz = groundChannel // the channel this console's test flight is tuned to
	worker, out, _, noted := consoleWithStations(t, &reaching{airspace: named, owned: true, second: second})
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleCenter, "ZGZU", "ZGZU_CTR"))
	require.NoError(t, worker.Reported(context.Background(), telemetry(flying)))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	assert.Equal(t, "ZGZU_CTR", inputs[0].Station.ID)
	assert.Equal(t, groundChannel, inputs[0].Station.FrequencyHz)
	assert.True(t, inputs[0].OnFrequency())
}

// A centre hands an aircraft to the next one before the boundary, so the sky
// over the aircraft is still the handing centre's. The handoff reaches the
// position it named, on the channel it named, and not the position whose sky
// the aircraft is still in. West of Ottawa at FL160, Montreal handed ACA122 to
// Toronto Center on 124.025; the handoff was delivered to Montreal itself, and
// Toronto, never told, answered the check-in with "contact Montreal Center".
func TestACentreHandoffReachesTheNextCentreBeforeTheBoundary(t *testing.T) {
	montreal := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", Role: contract.RoleCenter, FrequencyHz: 118475000}
	toronto := contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", Role: contract.RoleCenter, FrequencyHz: 124025000}
	worker, out, _, noted := consoleWithStations(t, &reaching{
		airspace: montreal, owned: true, covering: []contract.StationView{montreal},
		second: toronto,
	})
	require.NoError(t, noted.Note(context.Background(), "flight-a", contract.RoleCenter, "CZUL", "CZUL_CTR"))

	handed := outcomeOf(contract.RoleCenter, "turn-1", contract.Outcome{
		Transmission: &contract.Transmission{
			ID: "tx-1", Role: contract.RoleCenter, FrequencyHz: montreal.FrequencyHz,
			Category: contract.CategoryInstruction,
			Text:     "ACA122, contact Toronto Center one two four point zero two five.",
		},
		Coordination: []contract.CoordinationEffect{{
			Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleCenter,
			StationID: "CZYZ_CTR", Payload: []byte(`{"fromStation":"CZUL_CTR"}`),
		}},
	})
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-center", handed))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CZYZ_CTR", inputs[0].Station.ID, "the centre the pilot was sent to, not the one sending them")
	assert.Equal(t, toronto.FrequencyHz, inputs[0].Station.FrequencyHz)
}

// A handoff offer is between two positions (docs/architecture/handoffs.md). It
// reaches the position it names on the channel it would send the pilot to,
// carrying the position that made it so the answer can come back there; and it
// is not a handoff, so nothing records the pilot as sent anywhere.
func TestAHandoffOfferReachesTheNamedPositionAndSaysWhoMadeIt(t *testing.T) {
	montreal := contract.StationView{ID: "CZUL_CTR", Facility: "CZUL", Name: "MONTREAL", Role: contract.RoleCenter, FrequencyHz: 118475000}
	toronto := contract.StationView{ID: "CZYZ_CTR", Facility: "CZYZ", Name: "TORONTO", Role: contract.RoleCenter, FrequencyHz: 124025000}
	worker, out, _, noted := consoleWithStations(t, &reaching{
		airspace: montreal, owned: true, covering: []contract.StationView{montreal},
		second: toronto,
	})

	offer := outcomeOf(contract.RoleCenter, "turn-1", contract.Outcome{
		Coordination: []contract.CoordinationEffect{contract.OfferHandoff(contract.RoleCenter, toronto, "offer-1")},
	})
	require.NoError(t, worker.Outcome(context.Background(), "controller-outcome-center", offer))

	inputs := out.inputs(t, contract.RoleCenter)
	require.Len(t, inputs, 1)
	assert.Equal(t, "CZYZ_CTR", inputs[0].Station.ID)
	require.NotNil(t, inputs[0].Coordination)
	assert.Equal(t, contract.CoordinationHandoffOffer, inputs[0].Coordination.Kind)
	assert.Equal(t, publishedAs(contract.RoleCenter), inputs[0].Coordination.FromStation)
	assert.Equal(t, "offer-1", inputs[0].Coordination.Offer)

	noted.mu.Lock()
	defer noted.mu.Unlock()
	assert.Empty(t, noted.handed, "an offer moves nobody")
}
