package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

func TestALabelIsSaidOneDigitAtATime(t *testing.T) {
	assert.Equal(t, "four seven one niner", contract.SpokenDigits("4719"))
	assert.Equal(t, "two niner", contract.SpokenDigits("2-9"), "anything that is not a digit is left out")
	assert.Equal(t, "", contract.DigitWord('A'))
}

func TestAChannelIsSaidWithoutItsTrailingZeros(t *testing.T) {
	assert.Equal(t, "one two four point six five", contract.FrequencyHz(124_650_000).Spoken())
	assert.Equal(t, "one one eight point zero", contract.FrequencyHz(118_000_000).Spoken())
	assert.Equal(t, "one two eight point one seven five", contract.FrequencyHz(128_175_000).Spoken())
	assert.Equal(t, "", contract.FrequencyHz(0).Spoken(), "no channel is no words")
}

func TestOnlyTheNamedDeadlineWaitsForTheSaying(t *testing.T) {
	at := time.Date(2026, 11, 13, 17, 3, 0, 0, time.UTC)
	words := "radar contact, climb and maintain one two thousand, fly heading two seven five"
	allowance := contract.SayingFor(words)
	require.Greater(t, allowance, time.Duration(0))

	timers := contract.AllowForSaying(words, []contract.TimerChange{
		{ID: "a", Kind: "role.readback_overdue", Deadline: at},
		{ID: "b", Kind: "role.answer_due", Deadline: at},
		{ID: "c", Kind: "role.readback_overdue", Cancel: true},
	}, "role.readback_overdue")

	assert.Equal(t, at.Add(allowance), timers[0].Deadline)
	assert.Equal(t, at, timers[1].Deadline, "a timer of another kind is the role's to place")
	assert.True(t, timers[2].Deadline.IsZero(), "a cancellation has no deadline to move")
	assert.Equal(t, 30*time.Second, contract.SayingFor(string(make([]byte, 0))+longText(400)), "capped")
}

func longText(words int) string {
	out := ""
	for range words {
		out += "word "
	}
	return out
}

func TestATranscriberLoopingIsNotAPilotAsking(t *testing.T) {
	assert.True(t, contract.Repeating("Clearance Delivery, Ground Center, Arrivals, Arrivals, Arrivals, Arrivals"))
	assert.False(t, contract.Repeating("heading one one one"), "a number said three times is a number")
	assert.False(t, contract.Repeating("mayday mayday mayday"), "said three times on purpose")
	assert.False(t, contract.Repeating("request taxi"))
}

func TestARecorderAssemblesOneOutcome(t *testing.T) {
	var rec contract.Recorder
	rec.Add("role.something", map[string]int{"n": 1})
	rec.Tell(contract.CoordinationEffect{Kind: "role.handoff", From: contract.RoleTower, To: contract.RoleDeparture},
		map[string]string{"runway": "24"})

	silent, err := rec.Silent("nothing_to_say")
	require.NoError(t, err)
	assert.Equal(t, "nothing_to_say", silent.NoActionReason)
	require.Len(t, silent.Events, 1)
	require.Len(t, silent.Coordination, 1)
	assert.JSONEq(t, `{"runway":"24"}`, string(silent.Coordination[0].Payload))

	input := contract.Input{EventID: "evt-1", Station: contract.StationView{ID: "CYUL_TWR", FrequencyHz: 119_900_000}}
	spoken, err := rec.Transmit(contract.Say(contract.RoleTower, input, contract.CategoryInstruction, "hold short", true))
	require.NoError(t, err)
	require.NotNil(t, spoken.Transmission)
	assert.Equal(t, "evt-1:tx", spoken.Transmission.ID, "stable for one input")
	assert.Equal(t, contract.FrequencyHz(119_900_000), spoken.Transmission.FrequencyHz)
	assert.True(t, spoken.Transmission.RequiresReadback)
}

func TestARecorderKeepsItsFirstFailure(t *testing.T) {
	var rec contract.Recorder
	rec.Add("role.broken", make(chan int)) // cannot be encoded
	require.Error(t, rec.Err)
	rec.Add("role.later", struct{}{})
	assert.Empty(t, rec.Events, "nothing is recorded after a failure")
	_, err := rec.Silent("anything")
	assert.Error(t, err)
}

func TestTwoPlacesAreMeasuredAlongTheGreatCircle(t *testing.T) {
	ottawa := geo.At(45.3225, -75.6692)
	north := geo.At(46.3225, -75.6692)
	east := geo.At(45.3225, -74.6692)

	assert.InDelta(t, 60.04, ottawa.DistanceNM(north), 0.01, "a degree of latitude")
	assert.InDelta(t, 0, ottawa.BearingTo(north), 0.001)
	assert.InDelta(t, 90, ottawa.BearingTo(east), 0.5, "the great circle sets out a little north of east")
	assert.InDelta(t, 270, east.BearingTo(ottawa), 0.5)
	assert.Less(t, ottawa.DistanceNM(east), ottawa.DistanceNM(north), "a degree of longitude is shorter up here")
	assert.InDelta(t, ottawa.DistanceNM(east), east.DistanceNM(ottawa), 1e-9, "the same both ways")

	track := contract.Track{LatitudeDeg: 46.3225, LongitudeDeg: -75.6692}
	assert.Equal(t, north, track.Position())
}

func TestTheDateLineIsNotTheLongWayRound(t *testing.T) {
	west, east := geo.At(0, 179), geo.At(0, -179)
	assert.InDelta(t, 120.08, west.DistanceNM(east), 0.01, "two degrees of the equator")
	assert.InDelta(t, 90, west.BearingTo(east), 0.001)
	eastward, _ := west.OffsetMeters(east)
	assert.InDelta(t, 2*111_320.0, eastward, 1, "and two degrees on the plane, not 358 the other way")
}

func TestAnAirportIsMeasuredOnAPlane(t *testing.T) {
	threshold := geo.At(45.3225, -75.6692)
	far := geo.At(45.3325, -75.6692)
	east, north := threshold.OffsetMeters(far)
	assert.InDelta(t, 0, east, 1e-6)
	assert.InDelta(t, 1113.2, north, 0.01)
	assert.InDelta(t, 1113.2, threshold.SurfaceMeters(far), 0.01)
}

func departureDesk() contract.HandoffDesk {
	return contract.HandoffDesk{
		Role: contract.RoleDeparture, Offered: "departure.handoff_offered",
		Answered: "departure.handoff_answered", AnswerDue: "departure.handoff_answer_due",
	}
}

func TestAnOfferIsRecordedAddressedAndGivenADeadline(t *testing.T) {
	at := time.Date(2026, 11, 13, 17, 0, 0, 0, time.UTC)
	input := contract.Input{EventID: "evt-7", ReceivedAt: at}
	next := contract.StationView{ID: "CZUL_CTR", Role: contract.RoleCenter, FrequencyHz: 132_350_000}

	var rec contract.Recorder
	desk := departureDesk()
	due := desk.Offer(&rec, input, next, contract.Literal("contact Montreal Center"), false)

	assert.Equal(t, contract.TimerChange{
		ID: "evt-7:offer", Kind: "departure.handoff_answer_due", Deadline: at.Add(contract.HandoffAnswerWindow),
	}, due)
	require.Len(t, rec.Events, 1)
	assert.Equal(t, "departure.handoff_offered", rec.Events[0].Kind)
	var offer contract.PendingOffer
	require.NoError(t, json.Unmarshal(rec.Events[0].Payload, &offer))
	assert.Equal(t, "CZUL_CTR", offer.Station)
	assert.Equal(t, "contact Montreal Center", offer.Words)
	require.Len(t, rec.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffOffer, rec.Coordination[0].Kind)
	assert.Equal(t, "evt-7:offer", rec.Coordination[0].Offer)
}

func TestOnlyTheOutstandingOffersAnswerCounts(t *testing.T) {
	desk := departureDesk()
	offers := contract.HandoffOffers{Pending: &contract.PendingOffer{ID: "evt-7:offer", Station: "CZUL_CTR"}}
	answer := func(kind, offer string) contract.Input {
		return contract.Input{Coordination: &contract.CoordinationEvent{Kind: kind, Offer: offer}}
	}

	var stale contract.Recorder
	_, verdict := desk.Heard(&stale, offers, answer(contract.CoordinationHandoffAccepted, "evt-1:offer"))
	assert.Equal(t, contract.HandoffStale, verdict)
	assert.Empty(t, stale.Events, "a stale answer changes nothing")

	var taken contract.Recorder
	offer, verdict := desk.Heard(&taken, offers, answer(contract.CoordinationHandoffAccepted, "evt-7:offer"))
	assert.Equal(t, contract.HandoffAccepted, verdict)
	assert.Equal(t, "CZUL_CTR", offer.Station)
	require.Len(t, taken.Events, 1)

	var kept contract.Recorder
	_, verdict = desk.Heard(&kept, offers, answer(contract.CoordinationHandoffRefused, "evt-7:offer"))
	assert.Equal(t, contract.HandoffRefused, verdict)
}

func TestSilenceIsNotRefusal(t *testing.T) {
	desk := departureDesk()
	offers := contract.HandoffOffers{Pending: &contract.PendingOffer{ID: "evt-7:offer", Station: "CZUL_CTR"}}

	var rec contract.Recorder
	offer, due := desk.Unanswered(&rec, offers, contract.Input{Timer: &contract.TimerEvent{ID: "evt-7:offer"}})
	require.True(t, due)
	assert.Equal(t, "CZUL_CTR", offer.Station)
	var answered contract.HandoffAnswered
	require.NoError(t, json.Unmarshal(rec.Events[0].Payload, &answered))
	assert.True(t, answered.Accepted)
	assert.Equal(t, "unanswered", answered.Reason)

	var late contract.Recorder
	_, due = desk.Unanswered(&late, contract.HandoffOffers{}, contract.Input{Timer: &contract.TimerEvent{ID: "evt-7:offer"}})
	assert.False(t, due, "answered before its deadline fired")
	assert.Empty(t, late.Events)
}

func TestAReplyRefusesOnlyAnAircraftItWouldHandBack(t *testing.T) {
	desk := departureDesk()
	input := contract.Input{
		Station:      contract.StationView{ID: "CYYZ_DEP"},
		Coordination: &contract.CoordinationEvent{From: contract.RoleCenter, FromStation: "CZYZ_CTR", Offer: "evt-9:offer"},
	}

	var taken contract.Recorder
	desk.Reply(&taken, input, false)
	require.Len(t, taken.Coordination, 1)
	assert.Equal(t, contract.CoordinationHandoffAccepted, taken.Coordination[0].Kind)
	assert.Equal(t, "CZYZ_CTR", taken.Coordination[0].StationID, "addressed to the position that offered")

	var refused contract.Recorder
	desk.Reply(&refused, input, true)
	assert.Equal(t, contract.CoordinationHandoffRefused, refused.Coordination[0].Kind)
	assert.JSONEq(t, `{"station":"CYYZ_DEP","reason":"would_hand_back"}`, string(refused.Coordination[0].Payload))
}

func TestAStationIsTheOneNamedByIDOrByRoleAtItsFacility(t *testing.T) {
	approach := contract.StationView{ID: "CYYZ_APP_2", Role: contract.RoleApproach}
	assert.True(t, approach.Is("CYYZ_APP_2", contract.RoleApproach))
	assert.True(t, approach.Is("CYYZ_APP_1", contract.RoleApproach), "a pilot hears the same controller")
	assert.False(t, approach.Is("CYYZ_DEP", contract.RoleDeparture))
	assert.False(t, approach.Is("CYTZ_APP", contract.RoleApproach))
}

func TestALossIsPredictedInsideBothMinimaAndNotWhenMovingApart(t *testing.T) {
	terminal := contract.Separation{LateralNM: 3}
	ownship := contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 5000, HeadingDeg: 90, GroundspeedKts: 240}
	// Head-on, ten miles ahead, at the level this aircraft is climbing to.
	opposite := contract.Track{LatitudeDeg: 45, LongitudeDeg: -74.7645, AltitudeFtMSL: 7000, GroundTrackDeg: 270, GroundspeedKts: 240}

	loss, lost := terminal.LossWith(ownship, 7000, opposite, 7000, 5*time.Minute)
	require.True(t, lost)
	assert.Less(t, loss.Miles, 3.0)
	assert.Greater(t, loss.After, time.Duration(0))
	assert.InDelta(t, 7000, loss.FeetAt, 1)

	_, lost = terminal.LossWith(ownship, 5000, opposite, 7000, 5*time.Minute)
	assert.False(t, lost, "two thousand feet apart is separated")

	// Level with it now, and being taken away from it: not refused the level
	// that separates them.
	beside := contract.Track{LatitudeDeg: 45.01, LongitudeDeg: -75, AltitudeFtMSL: 5000, GroundTrackDeg: 0, GroundspeedKts: 240}
	_, lost = terminal.LossWith(ownship, 9000, beside, 5000, 5*time.Minute)
	assert.False(t, lost)

	assert.Equal(t, 1000.0, contract.VerticalMinimumFt(35000, 36000))
	assert.Equal(t, 2000.0, contract.VerticalMinimumFt(41000, 43000))
}

func TestAircraftInTrailNeedTheirLevelsApart(t *testing.T) {
	enroute := contract.Separation{LateralNM: 5}
	ownship := contract.AircraftState{LatitudeDeg: 45, LongitudeDeg: -75, AltitudeFtMSL: 38000, HeadingDeg: 270, GroundspeedKts: 460}
	ahead := contract.Track{LatitudeDeg: 45, LongitudeDeg: -75.06, AltitudeFtMSL: 40000, GroundTrackDeg: 275, GroundspeedKts: 460}

	loss, lost := enroute.LossWith(ownship, 40000, ahead, 40000, 4*time.Minute)
	require.True(t, lost, "2.5 miles behind, cleared to the same level")
	assert.Zero(t, loss.After)

	_, lost = enroute.LossWith(ownship, 38000, ahead, 40000, 4*time.Minute)
	assert.False(t, lost)
}

func TestAReadbackDeadlineIsNamedAfterItsTransmission(t *testing.T) {
	at := time.Date(2026, 11, 13, 17, 0, 0, 0, time.UTC)
	clock := contract.ReadbackClock{Kind: "tower.readback_overdue", Window: 20 * time.Second}

	assert.Equal(t, contract.TimerChange{ID: "evt-1:tx:readback", Kind: "tower.readback_overdue", Deadline: at.Add(20 * time.Second)},
		clock.Arm("evt-1:tx", at))
	assert.Equal(t, contract.TimerChange{ID: "evt-1:tx:readback", Kind: "tower.readback_overdue", Cancel: true},
		clock.Cancel("evt-1:tx"))
}

// A branch records several things and checks once, at the end, so that the
// first failure is the one it reports. Once anything has failed the recorder
// is spent: later calls do nothing rather than half-record, and every way of
// assembling an outcome hands back the same failure rather than an outcome
// built from a branch that never finished.
func TestARecorderIsSpentOnceAnythingHasFailed(t *testing.T) {
	var rec contract.Recorder
	rec.Tell(contract.CoordinationEffect{Kind: "role.handoff", From: contract.RoleTower}, make(chan int))
	require.Error(t, rec.Err)

	rec.Add("role.later", struct{}{})
	rec.Tell(contract.CoordinationEffect{Kind: "role.later"}, struct{}{})
	assert.Empty(t, rec.Events, "nothing is recorded after a failure")
	assert.Empty(t, rec.Coordination)

	_, err := rec.Transmit(nil)
	assert.ErrorIs(t, err, rec.Err)
	_, err = rec.Silent("anything")
	assert.ErrorIs(t, err, rec.Err)

	// A failure in an event leaves coordination just as spent, and a payload
	// that cannot be encoded is the recorder's only way of knowing.
	var broken contract.Recorder
	broken.Add("role.broken", make(chan int))
	broken.Tell(contract.CoordinationEffect{Kind: "role.handoff"}, struct{}{})
	assert.Empty(t, broken.Coordination)
}

// A role reduces its own events, so it reads its own payloads back. The error
// names the seat and the event, because a payload that will not decode is a
// schema the role has moved on from and the event that says so is the only
// clue there is.
func TestAnEventASeatCannotReadBackSaysWhichSeatAndWhichEvent(t *testing.T) {
	type groundContact struct {
		Runway string `json:"runway"`
	}

	event, err := contract.Event("ground.contact_established", groundContact{Runway: "24R"})
	require.NoError(t, err)

	got, err := contract.DecodeEvent[groundContact](contract.RoleGround, event)
	require.NoError(t, err)
	assert.Equal(t, "24R", got.Runway)

	// A payload written by an older schema, or by another seat.
	broken := contract.DomainEvent{Kind: "ground.contact_established", Payload: []byte(`{"runway":`)}
	_, err = contract.DecodeEvent[groundContact](contract.RoleGround, broken)
	assert.EqualError(t, err, `ground: reduce ground.contact_established: unexpected end of JSON input`)
}

// Nothing to say takes no time, and a seat with nothing to say leaves every
// deadline where it put it rather than moving all of them by zero.
func TestNothingToSayMovesNoDeadline(t *testing.T) {
	assert.Zero(t, contract.SayingFor(""))
	assert.Zero(t, contract.SayingFor("   \t "))

	at := time.Date(2026, 11, 13, 17, 3, 0, 0, time.UTC)
	timers := []contract.TimerChange{
		{ID: "a", Kind: "role.readback_overdue", Deadline: at},
		{ID: "b", Kind: "role.answer_due", Deadline: at},
	}
	assert.Equal(t, timers, contract.AllowForSaying("", timers, "role.readback_overdue"))
}

// A heading written in digits is still a heading.
func TestAHeadingWrittenInDigitsIsNotALoopingTranscriber(t *testing.T) {
	assert.False(t, contract.Repeating("270 270 270"),
		"a transcriber that writes the digits three times is not whisper looping")
}
