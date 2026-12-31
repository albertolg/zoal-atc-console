package ground_test

import (
	"math"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// bound is one of two aircraft taxiing to a junction at Denver, with a Ground of its own:
// two consoles that share only the pavement.
type bound struct {
	callsign string
	// kind is its type designator, where the test needs its size.
	kind    string
	at      geo.Point
	heading float64
	h       *scenario.Harness
	flight  *motion.Flight
	// said is what Ground has told it that it has yet to act on, and from when.
	said  *contract.Transmission
	acts  time.Time
	words []string
	// ahead is its holds that go ahead of routine calls.
	ahead int
}

func (b *bound) track(now time.Time) contract.Track {
	s := b.flight.State
	track := stopped(b.callsign, s.Position.LatitudeDeg, s.Position.LongitudeDeg, now)
	track.Identification = contract.IdentificationReported
	if b.kind != "" {
		track.AircraftType = b.kind
	}
	// An aircraft that reports sends its heading as its track, standing too (surveillance/worker.go).
	track.GroundTrackDeg = s.HeadingDeg
	if s.GroundspeedKts > 1 {
		track.Motion, track.GroundspeedKts = contract.MotionMoving, s.GroundspeedKts
	}
	return track
}

// passing is a third aircraft, along the way it was recorded, or nothing.
type passing func(now time.Time) []contract.Track

func (b *bound) view(other *bound, third passing, now time.Time) contract.WorldView {
	s := b.flight.State
	view := standing(s.Position.LatitudeDeg, s.Position.LongitudeDeg, s.HeadingDeg, append(third(now), other.track(now))...)
	view.Ownship.GroundspeedKts, view.Ownship.AircraftType = s.GroundspeedKts, b.kind
	return view
}

// twoBound starts the two from where they were, each with the taxi it asks for.
func twoBound(t *testing.T, destination string, zones *authority, third passing, both ...*bound) {
	t.Helper()
	for _, b := range both {
		b.h = denverFor(t, b.callsign, "runway "+destination, &destination, zones)
		b.flight = motion.Parked(b.at, b.heading, 14, motion.Performance{})
		b.flight.State.GroundspeedKts = 15
	}
	for i, b := range both {
		taxi := issuedTaxi(t, b.h, b.view(both[1-i], third, scenarioNow))
		heard(t, b.h, taxi.ID)
		b.flight.Taxi(taxi.Taxi.Route, nil)
		if taxi.Taxi.GiveWayAt != nil {
			b.flight.GiveWay(*taxi.Taxi.GiveWayAt)
		}
	}
}

// taxiOn flies the two for some minutes, a report every two seconds, and gives how near they
// came to each other. A pilot has done what it is told nine seconds after it is said.
func taxiOn(t *testing.T, minutes int, third passing, both ...*bound) float64 {
	t.Helper()
	return taxiFrom(t, scenarioNow, minutes, third, both...)
}

func taxiFrom(t *testing.T, start time.Time, minutes int, third passing, both ...*bound) float64 {
	t.Helper()
	nearest := math.Inf(1)
	for now := start; now.Before(start.Add(time.Duration(minutes) * time.Minute)); now = now.Add(2 * time.Second) {
		for range 2 {
			a, b := both[0].flight.Neighbour(), both[1].flight.Neighbour()
			a.FlightID, b.FlightID = both[0].callsign, both[1].callsign
			both[0].flight.Traffic([]motion.Neighbour{b})
			both[1].flight.Traffic([]motion.Neighbour{a})
			both[0].flight.Advance(1)
			both[1].flight.Advance(1)
		}
		nearest = min(nearest, both[0].flight.State.Position.SurfaceMeters(both[1].flight.State.Position))
		for i, b := range both {
			b.h.Advance(2 * time.Second)
			if b.said != nil && !now.Before(b.acts) {
				b.flight.Obey(b.said.Elements, "KDEN", nil)
				heard(t, b.h, b.said.ID)
				b.said = nil
			}
			if out := tick(t, b.h, b.view(both[1-i], third, now.Add(2*time.Second))); out.Transmission != nil {
				b.said, b.acts = out.Transmission, now.Add(9*time.Second)
				b.words = append(b.words, now.Sub(start).String()+" "+out.Transmission.Text)
				if out.Transmission.Separates {
					b.ahead++
				}
			}
		}
	}
	return nearest
}

func nobody(time.Time) []contract.Track { return nil }

// southwest1445 is SWA1445 as it was recorded: stopped in the junction for one ahead of it,
// and on its way half a minute later.
func southwest1445(now time.Time) []contract.Track {
	seconds := now.Sub(scenarioNow).Seconds()
	track := stopped("SWA1445", 39.853017, -104.681956, now)
	track.Identification = contract.IdentificationReported
	for _, seen := range []struct{ after, latitude, longitude, track float64 }{
		{26, 39.852990, -104.682003, 222}, {34, 39.852657, -104.682061, 201}, {42, 39.852271, -104.682436, 248},
		{50, 39.852109, -104.683128, 254}, {58, 39.852055, -104.683842, 270}, {66, 39.852055, -104.684569, 270},
		{74, 39.852055, -104.685295, 269}, {82, 39.852046, -104.686022, 268}, {90, 39.852028, -104.686736, 268},
	} {
		if seconds >= seen.after {
			track.LatitudeDeg, track.LongitudeDeg, track.GroundTrackDeg = seen.latitude, seen.longitude, seen.track
			track.Motion, track.GroundspeedKts = contract.MotionMoving, 15
		}
	}
	if seconds > 95 {
		return nil
	}
	return []contract.Track{track}
}

// At a simulated Denver SWA2104 came down Hotel and FFT3294 along Alpha Sierra to where the two
// join. SWA2104 was told to hold for SWA1445, which stood in the junction, and FFT3294 for
// SWA2104. SWA1445 taxied on, and now FFT3294 was the one ahead of SWA2104. They stood 48 metres
// apart for 162 minutes, with 38 aircraft behind them.
func TestTwoBoundForOneJunctionDoNotBothHold(t *testing.T) {
	southwest := &bound{callsign: "SWA2104", at: geo.At(39.855923, -104.682005), heading: 180}
	frontier := &bound{callsign: "FFT3294", at: geo.At(39.852793, -104.677272), heading: 270}
	zones := newAuthority()
	for _, zone := range contract.ZonesAlong("KDEN", "SWA1445", "taxi", scenarioNow.Add(time.Hour), []string{"n140", "n591", "n293", "n135", "n136"}) {
		zones.give(zone)
	}
	twoBound(t, "34L", zones, southwest1445, southwest, frontier)
	require.Nil(t, groundState(t, frontier.h).Taxi.Taxi.GiveWayAt, "told to follow SWA1445, and so not to give way")

	nearest := taxiOn(t, 4, southwest1445, southwest, frontier)
	t.Log(nearest, southwest.words, frontier.words)
	assert.Equal(t, [2]int{1, 0}, [2]int{southwest.ahead, frontier.ahead}, "only the hold for the junction")
	junction := geo.At(39.853071, -104.682038)
	for _, b := range []*bound{southwest, frontier} {
		assert.Greater(t, junction.SurfaceMeters(b.flight.State.Position), 300.0, "%s is through: %v", b.callsign, b.words)
	}
	assert.Greater(t, nearest, 60.0)
}

// UAL2354 and SWA1755 stood 32 minutes where Kilo joins Alpha Alpha. Both had been told to give
// way there, UAL2354 to one long gone, and each stopped where the other had no room to pass.
// Now only UAL2354 is told.
func TestTwoBoundForAJunctionWhereOneGivesWayDoNotBothStand(t *testing.T) {
	united := &bound{callsign: "UAL2354", at: geo.At(39.85205, -104.66381), heading: 270}
	southwest := &bound{callsign: "SWA1755", at: geo.At(39.85502, -104.66585), heading: 180}
	zones, gone := newAuthority(), false
	for _, zone := range contract.ZonesAlong("KDEN", "UAL1490", "taxi", scenarioNow.Add(time.Hour), []string{"n142", "n275", "n274", "n1095"}) {
		zones.give(zone)
	}
	twoBound(t, "25", zones, func(now time.Time) []contract.Track {
		if gone {
			return nil
		}
		gone = true
		return []contract.Track{stopped("UAL1490", 39.852712, -104.665875, now)}
	}, united, southwest)
	require.NotNil(t, groundState(t, united.h).Taxi.Taxi.GiveWayAt)
	require.Nil(t, groundState(t, southwest.h).Taxi.Taxi.GiveWayAt)

	nearest := taxiOn(t, 4, nobody, united, southwest)
	t.Log(nearest, united.words, southwest.words)
	assert.Equal(t, 1, united.ahead+southwest.ahead, "one of them waits")
	junction := geo.At(39.852307, -104.666383)
	for _, b := range []*bound{united, southwest} {
		assert.Greater(t, junction.SurfaceMeters(b.flight.State.Position), 300.0, "%s is through: %v", b.callsign, b.words)
	}
	assert.Greater(t, nearest, 60.0)
}

// standAt puts the two where they stood, each seeing the other, for some minutes. The first
// report has them still rolling, so each is told to hold.
func standAt(t *testing.T, minutes int, both ...*bound) {
	t.Helper()
	standFrom(t, scenarioNow, minutes, both...)
}

func standFrom(t *testing.T, start time.Time, minutes int, both ...*bound) {
	t.Helper()
	for now := start; now.Before(start.Add(time.Duration(minutes) * time.Minute)); now = now.Add(3 * time.Second) {
		for i, b := range both {
			view := b.view(both[1-i], nobody, now)
			b.h.Advance(3 * time.Second)
			if out := tick(t, b.h, view); out.Transmission != nil {
				b.words = append(b.words, out.Transmission.Text)
				heard(t, b.h, out.Transmission.ID)
			}
		}
		for _, b := range both {
			b.flight.State.GroundspeedKts = 0
		}
	}
}

func (b *bound) stopsAt(latitudeDeg, longitudeDeg, headingDeg float64) {
	b.flight = motion.Parked(geo.At(latitudeDeg, longitudeDeg), headingDeg, 14, motion.Performance{})
	b.flight.State.GroundspeedKts = 5
}

// Where they stood neither had room to pass the other. SWA1755 had another way out.
func TestOfTwoLockedAtAJunctionOneGoesAnotherWay(t *testing.T) {
	united := &bound{callsign: "UAL2354", at: geo.At(39.85205, -104.66381), heading: 270}
	southwest := &bound{callsign: "SWA1755", at: geo.At(39.85502, -104.66585), heading: 180}
	twoBound(t, "25", newAuthority(), nobody, united, southwest)
	united.stopsAt(39.852258, -104.665742, 288)
	southwest.stopsAt(39.852638, -104.665912, 198)

	standAt(t, 4, united, southwest)
	require.Len(t, southwest.words, 2, "%v", southwest.words)
	assert.Contains(t, southwest.words[1], "traffic ahead, new route, taxi to runway two five via Alpha Sierra")
	assert.NotContains(t, groundState(t, southwest.h).Taxi.Path, "n274", "not by the junction")
	require.Len(t, united.words, 2, "%v", united.words)
	assert.Contains(t, united.words[1], "continue taxi")
}

// SWA2104 and FFT3294 had none: every way on goes by the other, nearer than the wings allow.
// Neither may be sent. That they never get there is the order they are given sooner.
func TestNeitherOfTwoLockedIsSentIntoTheOther(t *testing.T) {
	southwest := &bound{callsign: "SWA2104", at: geo.At(39.855923, -104.682005), heading: 180}
	frontier := &bound{callsign: "FFT3294", at: geo.At(39.852793, -104.677272), heading: 270}
	twoBound(t, "34L", newAuthority(), nobody, southwest, frontier)
	southwest.stopsAt(39.85332, -104.68204, 180)
	frontier.stopsAt(39.85296, -104.68173, 294)

	standAt(t, 10, southwest, frontier)
	assert.Len(t, southwest.words, 1, "%v", southwest.words)
	assert.Len(t, frontier.words, 1, "%v", frontier.words)
}

// One that is first and stands there all the same is sent on when it asks. "Stand by" left
// UAL2354 calling for half an hour, and "hold position" for the other would lock the two.
func TestTheFirstIsSentOnWhenItsPilotAsks(t *testing.T) {
	united := &bound{callsign: "UAL2354", at: geo.At(39.85205, -104.66381), heading: 270}
	southwest := &bound{callsign: "SWA1755", at: geo.At(39.85502, -104.66585), heading: 180}
	twoBound(t, "25", newAuthority(), nobody, united, southwest)
	menu, _, err := united.h.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, menu.Items[0].Readback)
	_, err = united.h.Press(t.Context(), menu.Items[0].Key)
	require.NoError(t, err)
	united.stopsAt(39.852258, -104.665742, 288)
	united.flight.State.GroundspeedKts = 0
	southwest.stopsAt(39.852986, -104.665883, 180)
	southwest.flight.State.GroundspeedKts = 0
	standAt(t, 1, united, southwest)
	require.Empty(t, united.words)

	answer, err := united.h.World(united.view(southwest, nobody, scenarioNow.Add(time.Minute))).Press(t.Context(), "holding_for_traffic")
	require.NoError(t, err)
	require.NotNil(t, answer.Transmission)
	assert.Contains(t, answer.Transmission.Text, "continue taxi")
}

// SKW5267 stood on Green at Denver behind a queue that had gone, and SKW5315 came along Charlie
// Sierra to the same junction. SKW5315 had been told to hold, but the words waited 47 seconds for
// the channel and it taxied on. SKW5267 was told "continue taxi", and the two stopped 14 metres
// apart. These are SKW5315's positions; it hears nothing.
func TestAStandingAircraftIsNotSentPastOneStillRolling(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	first, other := denverFor(t, "SKW5267", "runway 34R", &inUse, zones), denverFor(t, "SKW5315", "runway 34R", &inUse, zones)
	issuedTaxi(t, first, standing(39.86016, -104.68165, 298))
	issuedTaxi(t, other, standing(39.862012, -104.677078, 248))
	require.True(t, holds(t, zones, "SKW5315", "n401", "n403"), "both go by the junction")

	itsOwn, err := zones.Reserve(t.Context(), contract.ZonesAlong("KDEN", "UAL2329", "", scenarioNow.Add(time.Hour), []string{"n4", "s121"}))
	require.True(t, err == nil && itsOwn.Granted, "the leader is on a route of its own")
	leader := stopped("UAL2329", 39.860726, -104.682, scenarioNow)
	rolling := standing(39.86016, -104.68165, 298, leader)
	rolling.Ownship.GroundspeedKts = 6
	held := tick(t, first, rolling)
	require.NotNil(t, held.Transmission)
	heard(t, first, held.Transmission.ID)

	view := func(at geo.Point, now time.Time) contract.WorldView {
		seen := stopped("SKW5315", at.LatitudeDeg, at.LongitudeDeg, now)
		seen.Identification = contract.IdentificationReported
		seen.Motion, seen.GroundspeedKts, seen.GroundTrackDeg = contract.MotionMoving, 15, 270
		return standing(39.86016, -104.68165, 298, seen)
	}
	now := scenarioNow
	report := func(at geo.Point) atcruntime.Result {
		now = now.Add(6 * time.Second)
		first.Advance(6 * time.Second)
		return tick(t, first, view(at, now))
	}
	for _, east := range []float64{371, 308, 262, 215, 169, 123, 76, 30} {
		at := geo.At(39.861360, -104.682+east/85350)
		require.Nil(t, report(at).Transmission, "SKW5315 is %v metres off and rolling", east)
	}
	var said []string
	for _, west := range []float64{100, 200, 300, 400, 500, 600} {
		at := geo.At(39.861360, -104.682-west/85350)
		if out := report(at); out.Transmission != nil {
			said = append(said, out.Transmission.Text)
		}
	}
	require.Len(t, said, 1)
	assert.Contains(t, said[0], "continue taxi")
}

// OUT150 was round the corner from the ramp onto Hotel and OUT155 behind it. The way in runs
// back beside Hotel, so OUT150 was taken to be still before the corner and waited for the
// one behind, which waited for it.
func TestTheFirstRoundACornerDoesNotWaitForTheOneBehind(t *testing.T) {
	first := &bound{callsign: "OUT150", at: geo.At(39.860063, -104.667439), heading: 270}
	behind := &bound{callsign: "OUT155", at: geo.At(39.861933, -104.677342), heading: 247}
	twoBound(t, "25", newAuthority(), nobody, first, behind)
	first.stopsAt(39.860000, -104.681950, 183)
	behind.stopsAt(39.860584, -104.681950, 180)

	standAt(t, 4, first, behind)
	assert.Empty(t, first.words, "nobody is ahead of it")
	require.Len(t, behind.words, 1, "%v", behind.words)
	assert.Contains(t, behind.words[0], "hold position")
}

// At a simulated Denver SKW5267 stood on Hotel short of Charlie Sierra, behind a queue, and
// FFT3219 came along Charlie Sierra. FFT3219 was told to hold 175 metres before the junction and
// rolled 139 metres more: it stopped 36 metres short, where neither had room to pass the other.
// They stood there for 70 minutes. These are FFT3219's positions until it was told.
func TestOneThatComesToAnAircraftStandingAtAJunctionStopsClearOfIt(t *testing.T) {
	zones, inUse := newAuthority(), "34R"
	first, other := denverFor(t, "SKW5267", "runway 34R", &inUse, zones), denverFor(t, "FFT3219", "runway 34R", &inUse, zones)
	issuedTaxi(t, first, standing(39.86016, -104.68165, 298))
	issuedTaxi(t, other, standing(39.862012, -104.677078, 248))
	require.True(t, holds(t, zones, "SKW5267", "n402", "n401") && holds(t, zones, "FFT3219", "n401", "n403"), "both go by the junction")

	const junctionEast, rolled = 4.0, 139.0
	now := scenarioNow
	for _, east := range []float64{318, 302, 287, 271, 256, 240, 225, 210, 194, 179} {
		now = now.Add(2 * time.Second)
		other.Advance(2 * time.Second)
		stands := stopped("SKW5267", 39.861006, -104.681895, now)
		stands.Identification = contract.IdentificationReported
		view := standing(39.861360, -104.682+east/85400, 270, stands)
		view.Ownship.GroundspeedKts = 15
		if out := tick(t, other, view); out.Transmission != nil {
			assert.Contains(t, out.Transmission.Text, "hold position")
			assert.Greater(t, east-junctionEast-rolled, 45.0, "told %v metres east of Hotel", east)
			return
		}
	}
	t.Fatal("FFT3219 was never told to hold")
}

// SKW5267 and FFT3219 where they stood at Denver. FFT3219's way goes by SKW5267 at 41 metres,
// and half its wing, half SKW5267's length and the FAA's clearance are 40. SKW5267 would come
// within 36 of FFT3219, which is too near.
func lockedOnHotel(t *testing.T, frontierKind string) (skywest, frontier *bound) {
	skywest = &bound{callsign: "SKW5267", kind: "E75L", at: geo.At(39.86016, -104.68165), heading: 298}
	frontier = &bound{callsign: "FFT3219", kind: frontierKind, at: geo.At(39.862012, -104.677078), heading: 248}
	twoBound(t, "34R", newAuthority(), nobody, skywest, frontier)
	skywest.stopsAt(39.861005, -104.681895, 346.7)
	frontier.stopsAt(39.861376, -104.681537, 270.2)
	return skywest, frontier
}

func TestOfTwoLockedAtAJunctionTheOneWithRoomGoesPast(t *testing.T) {
	skywest, frontier := lockedOnHotel(t, "A20N")
	standAt(t, 4, skywest, frontier)
	require.Len(t, frontier.words, 2, "%v", frontier.words)
	assert.Contains(t, frontier.words[1], "continue taxi")
	assert.Len(t, skywest.words, 1, "%v", skywest.words)
	assert.Equal(t, []string{"SKW5267"}, groundState(t, frontier.h).Passes)

	// It goes past without being stopped again for the one it passes, and that one follows.
	frontier.flight.State.GroundspeedKts = 12
	for east := 30.0; east > -700; east -= 12 {
		frontier.flight.State.Position = geo.At(39.861377, -104.682+east/85400)
		for i, b := range []*bound{frontier, skywest} {
			b.h.Advance(2 * time.Second)
			out := tick(t, b.h, b.view([]*bound{skywest, frontier}[i], nobody, scenarioNow.Add(4*time.Minute+time.Duration((30-east)/6)*time.Second)))
			if out.Transmission != nil {
				b.words = append(b.words, out.Transmission.Text)
				heard(t, b.h, out.Transmission.ID)
			}
		}
	}
	for _, words := range frontier.words[2:] {
		assert.NotContains(t, words, "hold position")
	}
	require.GreaterOrEqual(t, len(skywest.words), 2)
	assert.Contains(t, skywest.words[1], "continue taxi")
}

// Where a size is not published nobody is sent past, and the record says that they are locked.
func TestTwoLockedWithNoWayOutAreRecorded(t *testing.T) {
	skywest, frontier := lockedOnHotel(t, "XXXX")
	standAt(t, 4, skywest, frontier)
	assert.Len(t, frontier.words, 1, "%v", frontier.words)
	assert.Len(t, skywest.words, 1, "%v", skywest.words)
	assert.Equal(t, "SKW5267", groundState(t, frontier.h).LockedWith)
	assert.Equal(t, "FFT3219", groundState(t, skywest.h).LockedWith)
}

// SKW4759 and SKW5608 stood 25 metres apart at Bravo Sierra. Neither has room to pass, and none
// is sent past the other.
func TestTwoTooNearToPassAreNotSentPastEachOther(t *testing.T) {
	eastward, westward, view := onEitherSideOfBravoSierra(t)
	now := scenarioNow.Add(3 * time.Minute)
	east, west := &bound{callsign: "SKW5608", kind: "CRJ7", h: eastward}, &bound{callsign: "SKW4759", kind: "CRJ7", h: westward}
	for _, b := range []*bound{east, west} {
		heard(t, b.h, tick(t, b.h, view(b.callsign, now)).Transmission.ID)
	}
	west.stopsAt(39.857367, -104.668751, 137.8)
	east.stopsAt(39.857243, -104.668507, 282.4)

	standFrom(t, now, 10, west, east)
	assert.Len(t, west.words, 1, "%v", west.words)
	assert.Len(t, east.words, 1, "%v", east.words)
	assert.Equal(t, "SKW5608", groundState(t, west.h).LockedWith)
	assert.Equal(t, "SKW4759", groundState(t, east.h).LockedWith)
}

// OUT169 reported traffic at a simulated Denver and was first. Its "continue taxi" was too old
// before the channel was free, and nobody said it again for 37 minutes.
func TestAContinueTheChannelHadNoRoomForIsSaidAgain(t *testing.T) {
	united := &bound{callsign: "UAL2354", at: geo.At(39.85205, -104.66381), heading: 270}
	southwest := &bound{callsign: "SWA1755", at: geo.At(39.85502, -104.66585), heading: 180}
	twoBound(t, "25", newAuthority(), nobody, southwest, united)
	menu, _, err := united.h.Menu(t.Context())
	require.NoError(t, err)
	require.True(t, menu.Items[0].Readback)
	_, err = united.h.Press(t.Context(), menu.Items[0].Key)
	require.NoError(t, err)
	united.stopsAt(39.852258, -104.665742, 288)
	united.flight.State.GroundspeedKts = 0
	southwest.stopsAt(39.852986, -104.665883, 180)
	southwest.flight.State.GroundspeedKts = 0
	standAt(t, 1, united, southwest)
	require.Empty(t, united.words)

	now := scenarioNow.Add(time.Minute)
	answer, err := united.h.World(united.view(southwest, nobody, now)).Press(t.Context(), "holding_for_traffic")
	require.NoError(t, err)
	said := answer.Transmission
	require.NotNil(t, said)
	require.Equal(t, "SWA1755", said.Elements[0].Passing)
	for range 2 {
		united.h.Advance(21 * time.Second)
		now = now.Add(21 * time.Second)
		require.True(t, said.Stale(now))
		_, err = united.h.Delivery(t.Context(), contract.DeliveryResult{TransmissionID: said.ID, Reason: contract.DeliveryStale})
		require.NoError(t, err)
		said = tick(t, united.h, united.view(southwest, nobody, now)).Transmission
		require.NotNil(t, said, "said again")
		assert.Contains(t, said.Text, "continue taxi")
		assert.Equal(t, "SWA1755", said.Elements[0].Passing)
		assert.False(t, said.OwedSince.IsZero(), "with the place in line it had")
	}
	heard(t, united.h, said.ID)
	united.h.Advance(4 * time.Second)
	assert.Nil(t, tick(t, united.h, united.view(southwest, nobody, now.Add(4*time.Second))).Transmission, "and once is enough")
}

// At a simulated Denver UAL405 stood 33 metres short of the junction of Hotel and Alpha Sierra,
// and SWA1661 got its taxi through it 400 metres away, to follow one past it. "Hold position"
// came at 228 metres and was heard 27 seconds later. SWA1661 stopped in the junction, neither
// had room to pass, and 34 aircraft stood there two hours later.
func TestATaxiSaysToGiveWayToOneStandingAtAJunctionBeforeTheLeader(t *testing.T) {
	united := &bound{callsign: "UAL405", at: geo.At(39.855923, -104.682005), heading: 180}
	southwest := &bound{callsign: "SWA1661", at: geo.At(39.8528, -104.677209), heading: 270}
	leaders := func(now time.Time) []contract.Track {
		leader := stopped("SKW5306", 39.852230, -104.682632, now)
		leader.AircraftType, leader.Identification, leader.GroundTrackDeg = "CRJ7", contract.IdentificationReported, 254
		return []contract.Track{leader}
	}
	zones, inUse := newAuthority(), "34L"
	for _, zone := range contract.ZonesAlong("KDEN", "SKW5306", "taxi", scenarioNow.Add(time.Hour), []string{"n293", "n135", "n136", "n133"}) {
		zones.give(zone)
	}
	for _, b := range []*bound{united, southwest} {
		b.h = denverFor(t, b.callsign, "runway 34L", &inUse, zones)
		b.flight = motion.Parked(b.at, b.heading, 14, motion.Performance{})
	}
	issuedTaxi(t, united.h, standing(united.at.LatitudeDeg, united.at.LongitudeDeg, united.heading))
	united.stopsAt(39.85337, -104.682043, 180)
	united.flight.State.GroundspeedKts = 0
	taxi := issuedTaxi(t, southwest.h, southwest.view(united, leaders, scenarioNow))
	junction := geo.At(39.853071, -104.682038)
	require.NotNil(t, taxi.Taxi.GiveWayAt)
	assert.Less(t, junction.SurfaceMeters(*taxi.Taxi.GiveWayAt), 5.0)
	assert.Contains(t, taxi.Phrase.Text, "give way to the B738")
	assert.NotContains(t, taxi.Phrase.Text, "follow")

	// It hears nothing more.
	southwest.flight.Taxi(taxi.Taxi.Route, nil)
	southwest.flight.GiveWay(*taxi.Taxi.GiveWayAt)
	fly := func(seconds int) {
		for range seconds {
			a, b := united.flight.Neighbour(), southwest.flight.Neighbour()
			a.FlightID, b.FlightID = united.callsign, southwest.callsign
			united.flight.Traffic([]motion.Neighbour{b})
			southwest.flight.Traffic([]motion.Neighbour{a})
			united.flight.Advance(1)
			southwest.flight.Advance(1)
		}
	}
	fly(120)
	assert.Zero(t, southwest.flight.State.GroundspeedKts)
	assert.Greater(t, junction.SurfaceMeters(southwest.flight.State.Position), 45.0, "UAL405 has room to pass")
	united.flight.Taxi(groundState(t, united.h).Taxi.Taxi.Route, nil)
	fly(180)
	for _, b := range []*bound{united, southwest} {
		assert.Greater(t, junction.SurfaceMeters(b.flight.State.Position), 300.0, "%s is through", b.callsign)
	}
}

// One that stands clear of the way in is not one to give way to: it waits for its turn itself.
func TestATaxiFollowsPastOneStandingClearOfItsWay(t *testing.T) {
	zones, inUse := newAuthority(), "34L"
	leader, clear := stopped("SKW5306", 39.852230, -104.682632, scenarioNow), stopped("UAL405", 39.85380, -104.682043, scenarioNow)
	leader.Identification, leader.GroundTrackDeg = contract.IdentificationReported, 254
	clear.Identification, clear.GroundTrackDeg = contract.IdentificationReported, 180
	for _, zone := range contract.ZonesAlong("KDEN", "SKW5306", "taxi", scenarioNow.Add(time.Hour), []string{"n293", "n135", "n136", "n133"}) {
		zones.give(zone)
	}
	issuedTaxi(t, denverFor(t, "UAL405", "runway 34L", &inUse, zones), standing(39.855923, -104.682005, 180))
	taxi := issuedTaxi(t, denverFor(t, "SWA1661", "runway 34L", &inUse, zones),
		standing(39.8528, -104.677209, 270, clear, leader))
	assert.Nil(t, taxi.Taxi.GiveWayAt)
	assert.Contains(t, taxi.Phrase.Text, "follow")
}
