package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAnEmergencySaidAgainIsStillTheOneEmergency(t *testing.T) {
	first := contract.DeclareEmergency(true, "engine failure", nil)
	assert.Equal(t, contract.Emergency{Distress: true, Problem: "engine failure"}, first)

	first.Airport, first.Offered = "KPUB", "KCOS"
	again := contract.DeclareEmergency(false, "", &first)
	assert.Equal(t, first, again, "a later word downgrades nothing and forgets nothing")
	assert.Equal(t, "smoke", contract.DeclareEmergency(false, "smoke", &first).Problem)
	assert.Equal(t, "distress", again.Label())
	urgency := contract.DeclareEmergency(false, "", nil)
	assert.Equal(t, "urgency", urgency.Label())

	body, err := json.Marshal(contract.Emergency{Distress: true})
	require.NoError(t, err)
	assert.JSONEq(t, `{"distress":true}`, string(body), "what a position does not fill in is not on its record")
}

func TestARunwayChangeIsAnnouncedOnlyByTheAircraftChosenForIt(t *testing.T) {
	ctx := context.Background()
	inUse := func(runway string, known bool, err error) contract.Configuration {
		return contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: runway}, known, err
		})
	}
	input := tunedHere("CYYZ")
	input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldRunwayChanged, Announce: true}

	runways, changed := contract.RunwaysToAnnounce(ctx, inUse("05", true, nil), input)
	assert.True(t, changed)
	assert.Equal(t, contract.FieldRunways{Runway: "05"}, runways)

	for name, configuration := range map[string]contract.Configuration{
		"no port": nil, "not known": inUse("05", false, nil), "no runway": inUse("", true, nil),
		"failed": inUse("05", true, errors.New("down")),
	} {
		_, changed := contract.RunwaysToAnnounce(ctx, configuration, input)
		assert.False(t, changed, name)
	}
	input.WorldEvent = &contract.WorldEvent{Kind: contract.WorldRunwayChanged}
	_, changed = contract.RunwaysToAnnounce(ctx, inUse("05", true, nil), input)
	assert.False(t, changed, "another aircraft is announcing it")
	input.WorldEvent = nil
	_, changed = contract.RunwaysToAnnounce(ctx, inUse("05", true, nil), input)
	assert.False(t, changed)
}

func TestADeliveryResultIsRecordedUnderTheRolesOwnKind(t *testing.T) {
	rec := &contract.Recorder{}
	want := contract.DeliveryResult{TransmissionID: "tx-1", Reason: contract.DeliveryStale}
	got := rec.Delivery("tower.delivery_recorded", contract.Input{Delivery: &want})
	assert.Equal(t, want, got)
	require.Len(t, rec.Events, 1)
	assert.Equal(t, "tower.delivery_recorded", rec.Events[0].Kind)
	assert.JSONEq(t, `{"transmissionId":"tx-1","delivered":false,"reason":"`+string(contract.DeliveryStale)+`"}`,
		string(rec.Events[0].Payload))
}

func TestTheReadbackWindowRestartsWhenTheInstructionHasPlayed(t *testing.T) {
	clock := contract.ReadbackClock{Kind: "due", Window: time.Minute}
	at := time.Date(2026, 11, 20, 13, 41, 52, 0, time.UTC)
	played := contract.DeliveryResult{TransmissionID: "tx-2", Delivered: true}

	assert.Equal(t, []contract.TimerChange{clock.Arm("tx-2", at)}, clock.Played(played, at, "tx-1", "tx-2"))
	assert.Empty(t, clock.Played(played, at, "tx-1", ""), "nothing here waits on it")
	assert.Empty(t, clock.Played(contract.DeliveryResult{TransmissionID: "tx-2"}, at, "tx-2"), "never heard")
	assert.Empty(t, clock.Played(contract.DeliveryResult{Delivered: true}, at, ""), "an empty ID waits for nothing")
}

func TestARecordStartsAgainAtAnotherAirport(t *testing.T) {
	var applied []contract.DomainEvent
	apply := func(event contract.DomainEvent) error { applied = append(applied, event); return nil }

	moved, err := contract.MovedAirport("ground.facility_worked", "CYOW", tunedHere("CYYZ"), apply)
	require.NoError(t, err)
	require.Len(t, moved, 1)
	assert.Equal(t, moved, applied, "the role's own reducer has seen it")
	assert.Equal(t, "ground.facility_worked", moved[0].Kind)
	assert.JSONEq(t, `{"facility":"CYYZ","previous":"CYOW"}`, string(moved[0].Payload))

	passing := tunedHere("CYYZ")
	passing.Flight.ActiveFrequencyHz = 121_900_000
	for name, given := range map[string]struct {
		recorded string
		input    contract.Input
	}{
		"the same field": {"CYYZ", tunedHere("CYYZ")}, "no field": {"CYOW", tunedHere(" ")}, "passing": {"CYOW", passing},
	} {
		moved, err := contract.MovedAirport("k", given.recorded, given.input, apply)
		require.NoError(t, err, name)
		assert.Empty(t, moved, name)
	}

	_, err = contract.MovedAirport("k", "", tunedHere("CYYZ"), func(contract.DomainEvent) error { return errors.New("refused") })
	assert.EqualError(t, err, "refused")
}

func TestARecordStartsAgainOnAnotherClearance(t *testing.T) {
	apply := func(contract.DomainEvent) error { return nil }
	strips := oneStrip{clearance: "cx-2"}
	for name, given := range map[string]struct {
		recorded string
		worked   bool
		want     string
	}{
		"another journey":          {"cx-1", false, `{"clearance":"cx-2","previous":"cx-1","reset":true}`},
		"worked before it had one": {"", true, `{"clearance":"cx-2","reset":true}`},
		"never worked":             {"", false, `{"clearance":"cx-2"}`},
		"the same journey":         {"cx-2", true, ""},
	} {
		moved, err := contract.MovedJourney(context.Background(), &strips, "k", given.recorded, given.worked, contract.Input{}, apply)
		require.NoError(t, err, name)
		if given.want == "" {
			assert.Empty(t, moved, name)
			continue
		}
		require.Len(t, moved, 1, name)
		assert.JSONEq(t, given.want, string(moved[0].Payload), name)
	}
	moved, err := contract.MovedJourney(context.Background(), nil, "k", "cx-1", true, contract.Input{}, apply)
	require.NoError(t, err)
	assert.Empty(t, moved, "no board to read")
}

func TestAnOutcomeFollowsTheEventsBeforeIt(t *testing.T) {
	outcome := contract.Outcome{Events: []contract.DomainEvent{{Kind: "second"}}}
	after := outcome.Following([]contract.DomainEvent{{Kind: "first"}})
	assert.Equal(t, []contract.DomainEvent{{Kind: "first"}, {Kind: "second"}}, after.Events)
	assert.Len(t, outcome.Events, 1)
	assert.Equal(t, outcome, outcome.Following(nil))
}

func TestARecorderGoesBackToItsMark(t *testing.T) {
	rec := &contract.Recorder{}
	rec.Add("kept", struct{}{})
	mark := rec.Mark()
	rec.Add("dropped", struct{}{})
	rec.Tell(contract.CoordinationEffect{Kind: "dropped"}, struct{}{})
	rec.Rewind(mark)
	require.Len(t, rec.Events, 1)
	assert.Equal(t, "kept", rec.Events[0].Kind)
	assert.Empty(t, rec.Coordination)
}

func TestATransmissionAlreadyBuiltTakesAPreface(t *testing.T) {
	transmission := &contract.Transmission{Text: "TEST123, runway two five, cleared to land."}
	transmission.Preface(contract.Literal("roger mayday"))
	assert.Equal(t, "TEST123, roger mayday, runway two five, cleared to land.", transmission.Text)
	assert.Empty(t, transmission.Spoken)

	transmission.Spoken, transmission.Language = "TEST123, piste deux cinq.", "fr"
	transmission.Preface(contract.Literal("reçu"))
	assert.Equal(t, "TEST123, reçu, piste deux cinq.", transmission.Spoken)

	var silent *contract.Transmission
	assert.NotPanics(t, func() { silent.Preface(contract.Literal("roger")) })
}

func TestTheFieldsOwnPositionsForARole(t *testing.T) {
	ctx := context.Background()
	north := contract.StationView{ID: "n", Role: contract.RoleGround, FrequencyHz: 121_650_000}
	south := contract.StationView{ID: "s", Role: contract.RoleGround, FrequencyHz: 121_900_000}
	stations := contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "silent", Role: contract.RoleGround}, north, {ID: "t", Role: contract.RoleTower, FrequencyHz: 118_700_000}, south}, nil
	})
	assert.Equal(t, []contract.StationView{north, south}, contract.PositionsFor(ctx, stations, "CYYZ", contract.RoleGround))
	assert.Empty(t, contract.PositionsFor(ctx, nil, "CYYZ", contract.RoleGround))
	assert.Empty(t, contract.PositionsFor(ctx, stations, "", contract.RoleGround))

	sectors := func(station contract.StationView, found bool, err error) contract.Sectors {
		return contract.SectorsFunc(func(context.Context, contract.SectorQuery) (contract.StationView, bool, error) {
			return station, found, err
		})
	}
	station, found := contract.WorkingPosition(ctx, sectors(south, true, nil), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround})
	assert.True(t, found)
	assert.Equal(t, south, station)
	for name, port := range map[string]contract.Sectors{
		"absent": nil, "not placed": sectors(south, false, nil), "failed": sectors(south, true, errors.New("down")),
		"no channel": sectors(contract.StationView{ID: "s"}, true, nil),
	} {
		_, found := contract.WorkingPosition(ctx, port, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround})
		assert.False(t, found, name)
	}
	assert.True(t, north.ElsewhereThan(south.FrequencyHz, 118_700_000))
	assert.False(t, north.ElsewhereThan(south.FrequencyHz, north.FrequencyHz))
}

func TestAnOldObservationIsNoObservation(t *testing.T) {
	now := time.Date(2026, 11, 2, 12, 0, 0, 0, time.UTC)
	input := contract.Input{OccurredAt: now, Station: contract.StationView{Facility: "CYYZ"}}
	reported := func(at time.Time) contract.Weather {
		return contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			return contract.Observation{Station: "CYYZ", ObservedAt: at}, true, nil
		})
	}
	observation, fresh := contract.FreshObservation(context.Background(), reported(now.Add(-time.Hour)), input, time.Hour)
	assert.True(t, fresh)
	assert.Equal(t, "CYYZ", observation.Station)
	for name, weather := range map[string]contract.Weather{
		"absent": nil, "old": reported(now.Add(-time.Hour - time.Second)), "undated": reported(time.Time{}),
	} {
		_, fresh := contract.FreshObservation(context.Background(), weather, input, time.Hour)
		assert.False(t, fresh, name)
	}
}

func TestACallsignCutShortIsTheStartOfTheKnownOne(t *testing.T) {
	assert.True(t, contract.CallsignCutShort(nil, "AC2", "AC21"))
	assert.True(t, contract.CallsignCutShort(nil, "alpha charlie two", "AC21"))
	assert.False(t, contract.CallsignCutShort(nil, "AC3", "AC21"))
	assert.False(t, contract.CallsignCutShort(nil, "", "AC21"))
	assert.False(t, contract.CallsignCutShort(nil, "AC21", ""))
}

// tunedHere is an input from an aircraft on the channel of this facility's
// position.
func tunedHere(facility string) contract.Input {
	const channel = 118_700_000
	input := contract.Input{Station: contract.StationView{Facility: facility, FrequencyHz: channel}}
	input.Flight.ActiveFrequencyHz = channel
	return input
}

type oneStrip struct {
	contract.Strips
	clearance string
}

func (s *oneStrip) Strip(context.Context, string) (contract.Strip, bool, error) {
	return contract.Strip{ClearanceID: s.clearance}, true, nil
}
