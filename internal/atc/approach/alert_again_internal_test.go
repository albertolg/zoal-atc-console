package approach

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// overtaken is SWA1365 on its downwind (newSWA1365) coming up behind another that is
// aheadNM in front, slower, and offFt above it.
type overtaken struct {
	*swa1365
	aheadNM, offFt, slowerKts float64
	// others are the traffic it is flown with besides, by how far in front.
	others map[string]float64
}

func overtaking(t *testing.T, offFt float64) *overtaken {
	t.Helper()
	return &overtaken{swa1365: newSWA1365(t), aheadNM: 1.7, offFt: offFt, slowerKts: 30, others: map[string]float64{}}
}

// report is what is said after this long, with the traffic where it is by then.
func (o *overtaken) report(t *testing.T, after time.Duration) contract.Outcome {
	t.Helper()
	own, input := o.input.World.Ownship, o.input
	here := geo.At(own.LatitudeDeg, own.LongitudeDeg)
	track := func(id string, ahead float64) contract.Track {
		at := here.Destination(own.GroundTrackDeg, ahead)
		at = at.Ahead(own.GroundTrackDeg, own.GroundspeedKts-o.slowerKts, after)
		return contract.Track{ID: id, Class: contract.TrackParticipant, Motion: contract.MotionMoving, LatitudeDeg: at.LatitudeDeg, LongitudeDeg: at.LongitudeDeg,
			AltitudeFtMSL: own.AltitudeFtMSL + o.offFt, GroundTrackDeg: own.GroundTrackDeg, GroundspeedKts: own.GroundspeedKts - o.slowerKts}
	}
	input.World.Tracks = []contract.Track{track("slower", o.aheadNM)}
	for id, ahead := range o.others {
		input.World.Tracks = append(input.World.Tracks, track(id, ahead))
	}
	now := here.Ahead(own.GroundTrackDeg, own.GroundspeedKts, after)
	input.World.Ownship.LatitudeDeg, input.World.Ownship.LongitudeDeg = now.LatitudeDeg, now.LongitudeDeg
	input.Kind, input.OccurredAt = contract.InputWorldChanged, input.OccurredAt.Add(after)
	input.WorldEvent, input.EventID = &contract.WorldEvent{Kind: contract.WorldPositionReport}, "report-"+after.String()
	return o.reduce(t, input)
}

func (o *overtaken) word(t *testing.T, said *contract.Transmission, after time.Duration, played bool) {
	t.Helper()
	input := o.input
	input.Kind, input.OccurredAt = contract.InputDeliveryResult, input.OccurredAt.Add(after)
	input.Delivery = &contract.DeliveryResult{TransmissionID: said.ID, Delivered: played}
	if !played {
		input.Delivery.Reason = "aircraft_speech_unavailable"
	}
	o.reduce(t, input)
}

// urgent is the traffic a report gave an urgent alert for, empty for none.
func urgent(t *testing.T, outcome contract.Outcome) string {
	t.Helper()
	for _, event := range outcome.Events {
		if event.Kind == eventSafetyAlert {
			payload, err := contract.DecodeEvent[safetyAlert](contract.RoleApproach, event)
			require.NoError(t, err)
			if payload.urgent() {
				return payload.TrackID
			}
		}
	}
	return ""
}

func TestAnUrgentAlertThatDidNotPlayIsGivenAgain(t *testing.T) {
	for name, offFt := range map[string]float64{"with no level": 300, "with a climb": -300} {
		t.Run(name, func(t *testing.T) {
			o := overtaking(t, offFt)
			var at []time.Duration
			var texts []string
			for after := time.Duration(0); after <= 100*time.Second; after += 5 * time.Second {
				outcome := o.report(t, after)
				if outcome.Transmission == nil {
					continue
				}
				if urgent(t, outcome) != "" {
					at, texts = append(at, after), append(texts, outcome.Transmission.Text)
					if first := len(at) == 1; first {
						assert.Equal(t, contract.CategorySafetyAlert, outcome.Transmission.Category)
					} else {
						assert.NotEqual(t, contract.CategorySafetyAlert, outcome.Transmission.Category, "ahead of nobody")
						assert.False(t, outcome.Transmission.Separates)
						assert.True(t, outcome.Transmission.OwedSince.IsZero())
					}
					assert.Equal(t, o.input.OccurredAt.Add(after+calledFor), outcome.Transmission.StaleAt)
				}
				o.word(t, outcome.Transmission, after+4*time.Second, false)
				assert.Equal(t, 9000, o.state.Assigned.AltitudeFt, "a climb nobody heard was not given")
			}
			require.GreaterOrEqual(t, len(at), 4)
			assert.Equal(t, 5*time.Second, at[1]-at[0], "as soon as it is known")
			for i := 2; i < len(at); i++ {
				assert.Equal(t, alertedAgainAfter, at[i]-at[i-1])
			}
			assert.Contains(t, texts[0], "traffic alert, twelve o'clock, two miles")
			assert.Contains(t, texts[len(texts)-1], "traffic alert, twelve o'clock, one mile", "where it is now")
		})
	}
}

func TestAnUrgentAlertThatPlayedIsNotGivenAgain(t *testing.T) {
	for name, unplayed := range map[string]int{"the first": 0, "the second": 1} {
		t.Run(name, func(t *testing.T) {
			o := overtaking(t, 300)
			alerts := 0
			for after := time.Duration(0); after <= 100*time.Second; after += 5 * time.Second {
				outcome := o.report(t, after)
				if urgent(t, outcome) != "" {
					alerts++
				}
				if outcome.Transmission != nil {
					o.word(t, outcome.Transmission, after+4*time.Second, urgent(t, outcome) == "" || alerts > unplayed)
				}
			}
			assert.Equal(t, unplayed+1, alerts)
			assert.Empty(t, o.state.UnplayedAlerts)
		})
	}
}

// One that did not play opens nothing again about traffic the pilot has heard of, and
// holds up no first alert for anybody else.
func TestAnUnplayedAlertIsForItsOwnTraffic(t *testing.T) {
	o := overtaking(t, 300)
	first := o.report(t, 0)
	require.Equal(t, "slower", urgent(t, first))
	o.others["another"] = 1.6
	second := o.report(t, 5*time.Second)
	require.Equal(t, "another", urgent(t, second))
	assert.Equal(t, contract.CategorySafetyAlert, second.Transmission.Category)
	o.word(t, second.Transmission, 8*time.Second, true)
	o.word(t, first.Transmission, 9*time.Second, false)
	assert.Equal(t, []string{"another"}, o.state.UrgentTracks)
	assert.Equal(t, "slower", urgent(t, o.report(t, 10*time.Second)))
}

func TestAnUnplayedAlertIsForgottenWithItsEncounter(t *testing.T) {
	o := overtaking(t, 300)
	said := o.report(t, 0)
	o.word(t, said.Transmission, 4*time.Second, false)
	require.NotEmpty(t, o.state.UnplayedAlerts)
	o.slowerKts = -200
	assert.Empty(t, urgent(t, o.report(t, 90*time.Second)))
	assert.Empty(t, o.state.UnplayedAlerts)
	assert.Empty(t, o.state.AlertedTracks)
}
