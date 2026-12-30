package ground_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/ground"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// sendBound gives one of two its taxi, to a runway of its own.
func (b *bound) sendBound(t *testing.T, runway string, zones *authority, third passing, other *bound) *ground.TaxiInstruction {
	t.Helper()
	b.h = denverFor(t, b.callsign, "runway "+runway, &runway, zones)
	taxi := issuedTaxi(t, b.h, b.view(other, third, scenarioNow))
	b.flight.Taxi(taxi.Taxi.Route, nil)
	if taxi.Taxi.GiveWayAt != nil {
		b.flight.GiveWay(*taxi.Taxi.GiveWayAt)
	}
	return taxi
}

func (b *bound) rolls(knots float64) *bound {
	b.flight = motion.Parked(b.at, b.heading, 14, motion.Performance{})
	b.flight.State.GroundspeedKts = knots
	return b
}

// OUT116 had its taxi 60 metres from the way of OUT113, which had the junction ahead. It was
// told to hold only once it rolled, and stopped in the way.
func TestOneThatStartsBesideAnothersWayIsStoppedBeforeItRolls(t *testing.T) {
	first := (&bound{callsign: "OUT113", kind: "B737", at: geo.At(39.86131, -104.66923), heading: 271}).rolls(15)
	second := (&bound{callsign: "OUT116", kind: "A319", at: geo.At(39.86196, -104.67204), heading: 249}).rolls(0)
	zones := newAuthority()
	heard(t, first.h, first.sendBound(t, "34L", zones, nobody, second).ID)
	taxi := second.sendBound(t, "34R", zones, nobody, first)
	for now := scenarioNow; now.Before(scenarioNow.Add(24 * time.Second)); now = now.Add(2 * time.Second) {
		first.flight.Advance(2)
		for i, b := range []*bound{first, second} {
			b.h.Advance(2 * time.Second)
			if out := tick(t, b.h, b.view([]*bound{second, first}[i], nobody, now)); out.Transmission != nil {
				b.words = append(b.words, out.Transmission.Text)
				b.said = out.Transmission
			}
		}
	}
	assert.Empty(t, first.words)
	require.Len(t, second.words, 1, "with its taxi still to be heard")
	assert.Contains(t, second.words[0], "hold position")
	assert.True(t, second.said.Separates, "with the taxi, ahead of routine calls")

	// The two are heard one after the other, and it is sent on once the way is clear.
	heard(t, second.h, taxi.ID)
	heard(t, second.h, second.said.ID)
	second.flight.HoldPosition()
	nearest := taxiOn(t, 4, nobody, first, second)
	t.Log(nearest, first.words, second.words)
	require.GreaterOrEqual(t, len(second.words), 2)
	assert.Contains(t, second.words[1], "continue taxi")
	assert.Greater(t, nearest, 45.0)
}

// OUT165 gave way short of Hotel and was sent on once OUT160 stood there for it. Its pilot
// waited for OUT160 all the same: nothing said that one was holding.
func TestOneSentOnIsToldWhoHoldsForIt(t *testing.T) {
	hotel := &bound{callsign: "OUT160", kind: "B738", at: geo.At(39.86014, -104.68105), heading: 271}
	alpha := &bound{callsign: "OUT165", kind: "A321", at: geo.At(39.85282, -104.68056), heading: 271}
	zones := newAuthority()
	twoBound(t, "34L", zones, nobody, hotel, alpha)
	require.NotNil(t, groundState(t, alpha.h).Taxi.Taxi.GiveWayAt)
	for _, zone := range contract.ZonesAlong("KDEN", "OUT156", "taxi", scenarioNow.Add(time.Hour), []string{"n293", "n135", "n136", "n133"}) {
		zones.give(zone)
	}
	alpha.stopsAt(39.85292, -104.68157, 280)
	ahead := true
	third := func(now time.Time) []contract.Track {
		if !ahead {
			return nil
		}
		track := stopped("OUT156", 39.85270, -104.68215, now)
		track.Identification, track.GroundTrackDeg = contract.IdentificationReported, 250
		return []contract.Track{track}
	}
	say := func(b, other *bound, now time.Time) *contract.Transmission {
		b.h.Advance(3 * time.Second)
		out := tick(t, b.h, b.view(other, third, now))
		if out.Transmission != nil {
			heard(t, b.h, out.Transmission.ID)
		}
		return out.Transmission
	}
	held := say(alpha, hotel, scenarioNow)
	require.NotNil(t, held)
	require.Contains(t, held.Text, "hold position")
	alpha.stopsAt(39.85292, -104.68157, 293)
	alpha.flight.State.GroundspeedKts, ahead = 0, false
	hotel.stopsAt(39.853485, -104.68204, 181)
	hotel.flight.State.GroundspeedKts = 0

	for now := scenarioNow; now.Before(scenarioNow.Add(time.Minute)); now = now.Add(3 * time.Second) {
		if said := say(alpha, hotel, now); said != nil {
			require.Contains(t, said.Text, "continue taxi")
			assert.Equal(t, "OUT160", said.Elements[0].Passing)
			assert.Equal(t, groundState(t, alpha.h).Taxi.Taxi.GiveWayAt, said.Elements[0].GiveWayAt)
			return
		}
	}
	t.Fatal("never sent on")
}

// OUT211 was sent on after a hold, and heard it 100 seconds later. OUT214 had taken the junction
// meanwhile, and OUT211 rolled into its way.
func TestOneSentOnIntoAnothersWayIsStoppedBeforeItRolls(t *testing.T) {
	hotel := &bound{callsign: "OUT214", kind: "B738", at: geo.At(39.85700, -104.68200), heading: 181}
	alpha := &bound{callsign: "OUT211", kind: "B738", at: geo.At(39.85282, -104.68009), heading: 271}
	twoBound(t, "34L", newAuthority(), nobody, hotel, alpha)
	alpha.stopsAt(39.85283, -104.68112, 274)
	ahead := []contract.Track{stopped("OUT183", 39.85283, -104.68160, scenarioNow)}
	ahead[0].Identification, ahead[0].GroundTrackDeg = contract.IdentificationReported, 270
	now := scenarioNow
	report := func(b, other *bound) string {
		b.h.Advance(2 * time.Second)
		for i := range ahead {
			ahead[i].ObservedAt = now
		}
		view := b.view(other, func(time.Time) []contract.Track { return ahead }, now)
		if other == hotel && now.Before(scenarioNow.Add(30*time.Second)) {
			view.Tracks = ahead
		}
		out := tick(t, b.h, view)
		if out.Transmission == nil {
			return ""
		}
		heard(t, b.h, out.Transmission.ID)
		return out.Transmission.Text
	}
	require.Contains(t, report(alpha, hotel), "hold position")
	alpha.flight.State.GroundspeedKts, ahead = 0, nil
	sentOn := ""
	for ; sentOn == "" && now.Before(scenarioNow.Add(30*time.Second)); now = now.Add(2 * time.Second) {
		sentOn = report(alpha, hotel)
	}
	require.Contains(t, sentOn, "continue taxi")

	now = scenarioNow.Add(100 * time.Second)
	alpha.h.Advance(70 * time.Second)
	hotel.h.Advance(90 * time.Second)
	said := ""
	for ; said == "" && now.Before(scenarioNow.Add(130*time.Second)); now = now.Add(2 * time.Second) {
		hotel.flight.Advance(2)
		assert.Empty(t, report(hotel, alpha))
		said = report(alpha, hotel)
	}
	assert.Contains(t, said, "hold position", "before it moves")
}

// OUT159 had the junction of Whiskey Alpha and Golf when OUT156 was 218 metres from it on the
// other side. OUT156 was told only at 156 metres, the channel was busy, and the hold was dropped
// as too late. They passed 11 metres apart.
func TestTheSecondIsToldAsSoonAsTheFirstHasTheJunction(t *testing.T) {
	first := &bound{callsign: "OUT159", kind: "A319", at: geo.At(39.85224, -104.68259), heading: 251}
	second := &bound{callsign: "OUT156", kind: "B738", at: geo.At(39.85720, -104.68514), heading: 181}
	twoBound(t, "34L", newAuthority(), nobody, first, second)
	second.stopsAt(39.85402, -104.68518, 181)
	second.flight.State.GroundspeedKts = 15
	assert.Nil(t, tick(t, first.h, first.view(second, nobody, scenarioNow)).Transmission)
	said := tick(t, second.h, second.view(first, nobody, scenarioNow)).Transmission
	require.NotNil(t, said)
	assert.Contains(t, said.Text, "hold position")
	assert.Greater(t, said.StaleAt.Sub(scenarioNow), 20*time.Second, "with time to be heard on a busy channel")
}
