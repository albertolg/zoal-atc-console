package approach

import (
	"context"
	"encoding/csv"
	"fmt"
	"math"
	"math/rand"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/aircraft"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	atcruntime "github.com/x-z7a/zoal-atc-console/internal/atc/runtime"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// O'Hare landing 27R, 27C and 28C under this controller at four positions, with the
// flight model the console's own aircraft fly with, each position's channel taking as
// long as the words do, and a simple Tower that sends an arrival around when the
// runway is not clear for it.
//
// ohare_measure_internal_test.go flies streams of arrivals through it and counts what
// became of them.

const (
	// ohareRunwayBusy is how long a landed arrival has the runway from its threshold: the
	// median was 82 to 89 seconds on the three runways of the simulated O'Hare flight of 26
	// December 2026.
	ohareRunwayBusy = 85 * time.Second
	// ohareTowerDecidesNM is how far out Tower clears an arrival to land or sends it
	// around for an aircraft on the runway, and ohareTowerLooksNM where it begins to look
	// for one beside or just ahead on the final.
	ohareTowerDecidesNM = 1.0
	ohareTowerLooksNM   = 6.0
	// ohareCallsBack is how long after "go around" the pilot is back with Approach: the
	// median of 17 in that flight, which took from 25 to 152 seconds.
	ohareCallsBack = 67 * time.Second
	// ohareBesideNM is how far beside its final an aircraft can be and be on it: under
	// half the way to the nearest parallel.
	ohareBesideNM = 0.35
	// oharePositions is how many Approach positions were open.
	oharePositions = 4
)

// ohareInbound is an aircraft as Approach first sees it.
type ohareInbound struct {
	enters                           time.Duration
	at                               motion.Point
	altitudeFt, headingDeg, speedKts float64
	runway                           string
	// aircraftType is its ICAO designator.
	aircraftType                string
	position, pictureLagSeconds int
}

type ohareAircraft struct {
	callsign string
	ohareInbound
	from      time.Time
	h         *scenario.Harness
	pilot     *oharePilot
	flight    *motion.Flight
	timers    map[string]contract.TimerChange
	checkedIn bool
	// withTower is from when it hears "contact Tower" until it goes around, and
	// callsBack when it is due to check in with Approach again.
	withTower bool
	callsBack time.Time
	// baseAt is when its last base was given, until it is sent somewhere else.
	baseAt time.Time
	// toLand is cleared to land.
	toLand bool
	// handedOver is Center's handoff, and seesFieldAt when it will report the field.
	handedOver  bool
	seesFieldAt time.Time
	cleared     bool
	landed      bool
	tally       ohareAircraftTally
}

// ohareOther is where an aircraft not landing here was at a moment.
type ohareOther struct {
	after time.Duration
	motion.State
}

type ohareCall struct {
	to    *ohareAircraft
	said  *contract.Transmission
	since time.Time
	rank  int
	seq   int
}

type ohareChannel struct {
	line []*ohareCall
	busy time.Time
	// separating is how many instructions for separation were said in a row.
	separating int
}

// ohareSky is the aircraft, the channels and the clock.
type ohareSky struct {
	t        *testing.T
	began    time.Time
	now      time.Time
	places   *oharePlaces
	field    contract.Airport
	surface  contract.Surface
	aircraft []*ohareAircraft
	// others is the aircraft that are not landing here, flown as they were flown whatever
	// the arrivals do.
	others   [][]ohareOther
	levels   recordedLevels
	landing  *landingOrder
	channels [oharePositions]ohareChannel
	seen     map[string][]motion.State
	// lastLanded is when an arrival last crossed each runway's threshold to land.
	lastLanded map[string]time.Time
	seq        int
	tally      *ohareTally
}

// oharePilot checks in when it comes on the channel, reads everything back correctly, and
// reports the field when it has been asked to look for it.
type oharePilot struct{ checksIn, seesField bool }

// ohareSeesFieldIn is how long a pilot takes to find the field once it is pointed out: the
// middle of what they took at O'Hare on 30 December.
const ohareSeesFieldIn = 40 * time.Second

func (p *oharePilot) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	body := `{"intent":"readback","confidence":0.95,"slots":{}}`
	switch {
	case request.Task == contract.ModelTaskReadback:
		body = `{"verdict":"correct","confidence":0.95}`
	case p.checksIn:
		p.checksIn = false
		body = `{"intent":"check_in","confidence":0.95,"slots":{}}`
	case p.seesField:
		p.seesField = false
		body = `{"intent":"field_in_sight","confidence":0.95,"slots":{}}`
	}
	return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: body, Provider: "test", Model: "fixed", CompletedAt: time.Now()}, nil
}

// oharePlaces is the field as the aircraft's own navigation has it.
type oharePlaces struct{ ends map[string]motion.Runway }

func (p *oharePlaces) Runway(_, ident string) (motion.Runway, bool) {
	end, found := p.ends[ident]
	return end, found
}
func (*oharePlaces) Fix(string, motion.Point) (motion.Point, bool)         { return motion.Point{}, false }
func (*oharePlaces) Procedure(string, string, string) ([]motion.Leg, bool) { return nil, false }
func (*oharePlaces) ApproachFrom(string, string, string, string) ([]motion.Leg, bool) {
	return nil, false
}
func (*oharePlaces) MissedApproach(string, string, string) ([]motion.Leg, bool) { return nil, false }
func (*oharePlaces) HoldShort(string, []motion.Point, []string) []motion.Point  { return nil }
func (*oharePlaces) Variation(motion.Point) float64                             { return -3 }
func (*oharePlaces) Exit(string, string, motion.Point, float64, motion.Size) []motion.Point {
	return nil
}

func newOhare(t *testing.T) *ohareSky {
	at := time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC)
	s := &ohareSky{t: t, began: at, now: at, places: &oharePlaces{ends: map[string]motion.Runway{}}, surface: contract.Surface{AirportID: "KORD"},
		levels: recordedLevels{}, landing: &landingOrder{}, seen: map[string][]motion.State{}, lastLanded: map[string]time.Time{}, tally: newOhareTally()}
	var approaches []contract.Procedure
	for _, end := range []struct{ ident, far string }{{"27R", "09L"}, {"27C", "09C"}, {"28C", "10C"}} {
		ends := ohareRunways()[end.ident]
		from, to := motion.At(ends[0].LatitudeDeg, ends[0].LongitudeDeg), motion.At(ends[1].LatitudeDeg, ends[1].LongitudeDeg)
		s.places.ends[end.ident] = motion.Runway{Ident: end.ident, Threshold: from, CourseDeg: motion.BearingDeg(from, to), ElevationFt: 670}
		s.surface.Runways = append(s.surface.Runways, contract.Runway{Ends: []contract.RunwayEnd{
			{Ident: end.ident, LatitudeDeg: from.LatitudeDeg, LongitudeDeg: from.LongitudeDeg},
			{Ident: end.far, LatitudeDeg: to.LatitudeDeg, LongitudeDeg: to.LongitudeDeg}}})
		approaches = append(approaches, contract.Procedure{
			Kind: contract.ProcedureApproach, Ident: "I" + end.ident, Approach: contract.ApproachILS, Runways: []string{end.ident},
			Segments: []contract.ProcedureSegment{{Kind: contract.SegmentFinal, Legs: []contract.ProcedureLeg{
				{Fix: "FAF" + end.ident, Path: "IF", AltitudeFt: 4000, AltitudeRule: "@"},
				{Fix: "RW" + end.ident, Path: "CF", CourseDeg: 273, AltitudeFt: 700, AltitudeRule: "@"},
			}}},
		})
	}
	s.field = contract.Airport{ICAO: "KORD", Name: "Chicago O'Hare", City: "Chicago", Country: "USA United States",
		LatitudeDeg: 41.9786, LongitudeDeg: -87.9048, ElevationFt: 680, TransitionAltitudeFt: 18000,
		MagneticVariationDeg: -3, MagneticVariationKnown: true, Procedures: approaches}
	return s
}

// InUse gives each arrival the runway its stream has for it, landing on all three.
func (s *ohareSky) InUse(_ context.Context, _ string, query contract.RunwayQuery) (contract.RunwayInUse, bool, error) {
	landing := []string{"27R", "27C", "28C"}
	for _, a := range s.aircraft {
		if a.id() == query.FlightID {
			return contract.RunwayInUse{Runway: a.runway, Arrivals: landing}, true, nil
		}
	}
	return contract.RunwayInUse{Runway: landing[1], Arrivals: landing}, true, nil
}

func (a *ohareAircraft) id() string { return "ai:" + a.callsign }

func (s *ohareSky) add(arrival ohareInbound) {
	station := contract.StationView{ID: "KORD_APP_" + strconv.Itoa(arrival.position+1), Facility: "KORD", Name: "Chicago Approach",
		Role: contract.RoleApproach, FrequencyHz: contract.FrequencyHz(119000000 + 50000*arrival.position)}
	a := &ohareAircraft{callsign: fmt.Sprintf("N%d", 101+len(s.aircraft)), ohareInbound: arrival, from: s.now.Add(arrival.enters),
		pilot: &oharePilot{checksIn: true}, timers: map[string]contract.TimerChange{},
		flight: motion.Airborne(motion.State{Position: arrival.at, AltitudeFt: arrival.altitudeFt, HeadingDeg: arrival.headingDeg,
			GroundspeedKts: arrival.speedKts}, motion.PerformanceOf(arrival.aircraftType))}
	approach := New(Dependencies{
		Model: a.pilot, Levels: s.levels, Field: s,
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) { return s.field, true, nil }),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) { return s.surface, true, nil }),
		// Without an engine class nobody is given a speed.
		Sizes: aircraft.FAACharacteristics(),
		Jurisdictions: contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return []contract.StationView{station}, nil
		}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{{ID: "KORD_TWR", Facility: "KORD", Role: contract.RoleTower, FrequencyHz: 121900000}}, nil
		}),
		Weather: contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			// Visual conditions, as they were: vectors for the visual, and a clearance for
			// the ILS where the pilot has not reported the field, which these never do.
			return contract.Observation{Station: "KORD", ObservedAt: s.now, VisibilityMeters: 16093,
				Clouds: []contract.CloudLayer{{Cover: "FEW", BaseFtAGL: 9000}}}, true, nil
		}),
	})
	if os.Getenv("ZOAL_ATC_OHARE_NO_ORDER") == "" {
		approach.landing = s.landing
	}
	h, err := scenario.New(approach)
	require.NoError(s.t, err)
	h.Flight(contract.FlightView{ID: a.id(), Callsign: a.callsign})
	h.Station(station)
	h.Tune(station.FrequencyHz)
	a.h = h
	s.aircraft = append(s.aircraft, a)
}

// squawk is a discrete code of this aircraft's own.
func (a *ohareAircraft) squawk() int {
	sum := 0
	for _, c := range a.callsign {
		sum = (sum*31 + int(c)) % 448
	}
	return 4101 + sum/64*100 + sum%64/8*10 + sum%7
}

func (s *ohareSky) flying(a *ohareAircraft) bool { return !s.now.Before(a.from) && !a.landed }

// sees is the sky as this aircraft's controller has it: itself now, and everybody
// else some seconds ago.
func (s *ohareSky) sees(a *ohareAircraft) contract.WorldView {
	now := a.flight.State
	world := contract.WorldView{ObservedAt: s.now, Ownship: contract.AircraftState{
		LatitudeDeg: now.Position.LatitudeDeg, LongitudeDeg: now.Position.LongitudeDeg, AltitudeFtMSL: now.AltitudeFt,
		GroundspeedKts: now.GroundspeedKts, HeadingDeg: now.HeadingDeg, GroundTrackDeg: now.HeadingDeg, GroundTrackKnown: true,
		IndicatedAirspeedKts: now.IndicatedKts(), AircraftType: a.aircraftType, VerticalSpeedFpm: now.VerticalSpeedFPM,
		SquawkCode: a.squawk(),
	}}
	for _, b := range s.aircraft {
		seen := s.seen[b.callsign]
		if b == a || !s.flying(b) || len(seen) <= a.pictureLagSeconds {
			continue
		}
		then := seen[len(seen)-1-a.pictureLagSeconds]
		world.Tracks = append(world.Tracks, contract.Track{
			ID: "participant:" + b.id(), FlightID: b.id(), Callsign: b.callsign, AircraftType: b.aircraftType,
			Class: contract.TrackParticipant, Motion: contract.MotionMoving,
			LatitudeDeg: then.Position.LatitudeDeg, LongitudeDeg: then.Position.LongitudeDeg, AltitudeFtMSL: then.AltitudeFt,
			GroundTrackDeg: then.HeadingDeg, GroundspeedKts: then.GroundspeedKts, VerticalSpeedFpm: then.VerticalSpeedFPM,
		})
	}
	for i, other := range s.others {
		if seen, flying := otherAt(other, s.now.Sub(s.began)-time.Duration(a.pictureLagSeconds)*time.Second); flying {
			id := fmt.Sprintf("ai:N%dX", 501+i)
			world.Tracks = append(world.Tracks, contract.Track{
				ID: "participant:" + id, FlightID: id, Callsign: strings.TrimPrefix(id, "ai:"), AircraftType: "E75L",
				Class: contract.TrackParticipant, Motion: contract.MotionMoving,
				LatitudeDeg: seen.Position.LatitudeDeg, LongitudeDeg: seen.Position.LongitudeDeg, AltitudeFtMSL: seen.AltitudeFt,
				GroundTrackDeg: seen.HeadingDeg, GroundspeedKts: seen.GroundspeedKts, VerticalSpeedFpm: seen.VerticalSpeedFPM,
			})
		}
	}
	return world
}

// otherAt is where an aircraft not landing here was, between the two reports around the
// moment.
func otherAt(reports []ohareOther, after time.Duration) (motion.State, bool) {
	i := slices.IndexFunc(reports, func(report ohareOther) bool { return report.after > after })
	if i <= 0 {
		return motion.State{}, false
	}
	was, next := reports[i-1], reports[i]
	if next.after-was.after > time.Minute {
		return motion.State{}, false
	}
	part := (after - was.after).Seconds() / (next.after - was.after).Seconds()
	at := was.State
	at.Position = motion.At(was.Position.LatitudeDeg+part*(next.Position.LatitudeDeg-was.Position.LatitudeDeg),
		was.Position.LongitudeDeg+part*(next.Position.LongitudeDeg-was.Position.LongitudeDeg))
	at.AltitudeFt += part * (next.AltitudeFt - was.AltitudeFt)
	at.VerticalSpeedFPM = (next.AltitudeFt - was.AltitudeFt) / (next.after - was.after).Minutes()
	return at, true
}

// decided takes in what the controller decided: its timers, its words, and what is
// counted of it.
func (s *ohareSky) decided(a *ohareAircraft, result atcruntime.Result, err error) {
	require.NoError(s.t, err)
	for _, change := range result.Timers {
		if change.Cancel {
			delete(a.timers, change.ID)
			continue
		}
		a.timers[change.ID] = change
	}
	s.tally.decided(s, a, result.Events)
	if result.Transmission != nil {
		s.queue(a, result.Transmission)
	}
}

// queue puts words in the channel's line in internal/transmission's order: alerts,
// instructions for separation with the aircraft's older ones just before them, routine
// calls, advisories.
func (s *ohareSky) queue(a *ohareAircraft, said *contract.Transmission) {
	channel := &s.channels[a.position]
	since := s.now
	if !said.OwedSince.IsZero() && said.OwedSince.Before(since) {
		since = said.OwedSince
	}
	c := &ohareCall{to: a, said: said, since: since, rank: 2, seq: s.seq}
	s.seq++
	switch {
	case said.Category == contract.CategorySafetyAlert:
		c.rank = 0
	case said.Separates:
		c.rank = 1
		for _, other := range channel.line {
			if other.to == a && other.rank > 1 {
				other.rank, other.since = 1, since
			}
		}
	case said.Category == contract.CategoryAdvisory && !said.StaleAt.IsZero():
		c.rank = 3
	}
	channel.line = append(channel.line, c)
}

func (s *ohareSky) unsaid(c *ohareCall, reason string) {
	s.tally.unsaid(c.said)
	result, err := c.to.h.Delivery(context.Background(), contract.DeliveryResult{TransmissionID: c.said.ID, Reason: reason})
	s.decided(c.to, result, err)
}

// next takes the next words off the line, which holds some.
func (c *ohareChannel) next() *ohareCall {
	slices.SortStableFunc(c.line, func(a, b *ohareCall) int {
		if a.rank != b.rank {
			return a.rank - b.rank
		}
		if order := a.since.Compare(b.since); order != 0 {
			return order
		}
		return a.seq - b.seq
	})
	at := 0
	if c.line[0].rank == 1 && c.separating >= 4 {
		at = max(0, slices.IndexFunc(c.line, func(call *ohareCall) bool { return call.rank == 2 }))
	}
	call := c.line[at]
	c.line = slices.Delete(c.line, at, at+1)
	return call
}

// speak says what is waiting on a channel while it is free, and has the pilots do it.
func (s *ohareSky) speak(channel *ohareChannel) {
	ctx := context.Background()
	for i := 0; i < len(channel.line); i++ {
		if c := channel.line[i]; c.said.Separates && c.said.Stale(s.now) {
			channel.line = slices.Delete(channel.line, i, i+1)
			i--
			s.unsaid(c, contract.DeliveryStale)
		}
	}
	for !s.now.Before(channel.busy) && len(channel.line) > 0 {
		c := channel.next()
		a := c.to
		if c.said.Stale(s.now) {
			s.unsaid(c, contract.DeliveryStale)
			continue
		}
		if a.withTower {
			s.unsaid(c, "aircraft_not_listening_on_frequency")
			continue
		}
		if c.rank == 1 {
			channel.separating++
		} else {
			channel.separating = 0
		}
		// The words and the readback of them.
		words := float64(len(strings.Fields(c.said.Text)))
		channel.busy = s.now.Add(time.Duration(words/2.6*2*float64(time.Second)) + 2*time.Second)
		s.tally.heard(s, a, c.said)
		result, err := a.h.Delivery(ctx, contract.DeliveryResult{TransmissionID: c.said.ID, Delivered: true})
		s.decided(a, result, err)
		if strings.Contains(c.said.Text, "report it in sight") && !strings.Contains(c.said.Text, "traffic") {
			a.seesFieldAt = s.now.Add(ohareSeesFieldIn)
		}
		a.flight.Obey(c.said.Elements, "KORD", s.places)
		if slices.ContainsFunc(c.said.Elements, func(e contract.Element) bool { return e.Kind == contract.ElementContact }) {
			a.withTower = true
			continue
		}
		if c.said.RequiresReadback {
			back, err := a.h.Pilot(ctx, strings.TrimSuffix(strings.TrimPrefix(c.said.Text, a.callsign+", "), ".")+", "+a.callsign)
			s.decided(a, back, err)
		}
	}
}

// onFinal is how far out along its own final an aircraft is, and whether it is on it.
func (a *ohareAircraft) onFinal() (float64, bool) {
	f := ohareFinal(a.runway)
	at := a.flight.State
	out, left := f.position(at.Position.LatitudeDeg, at.Position.LongitudeDeg)
	return out, out > 0 && math.Abs(left) < ohareBesideNM && math.Abs(angleBetween(at.HeadingDeg, f.trueCourse)) <= 20
}

// tower clears an arrival to land about a mile out, or sends it around: for a runway
// the last to land is still on, or for another arrival within a mile ahead of it on the
// final. Of two level, the one with the higher flight ID goes.
func (s *ohareSky) tower(a *ohareAircraft) {
	if a.toLand || a.callsBack.After(s.now) {
		return
	}
	out, aligned := a.onFinal()
	if !aligned || out > ohareTowerLooksNM {
		return
	}
	for _, b := range s.aircraft {
		if b == a || b.runway != a.runway || !s.flying(b) || !b.withTower || !b.callsBack.IsZero() {
			continue
		}
		ahead, also := b.onFinal()
		if behind := out - ahead; also && math.Abs(behind) < 1 && (behind > .1 || behind > -.1 && a.id() > b.id()) {
			s.goAround(a, ohareAroundArrival)
			return
		}
	}
	if out > ohareTowerDecidesNM {
		return
	}
	if last, landed := s.lastLanded[a.runway]; landed && s.now.Sub(last) < ohareRunwayBusy {
		s.goAround(a, ohareAroundRunway)
		return
	}
	a.toLand = true
	a.flight.Obey([]contract.Element{{Kind: contract.ElementClearedLand, Runway: a.runway}}, "KORD", s.places)
}

func (s *ohareSky) goAround(a *ohareAircraft, why string) {
	s.tally.around(a, why)
	a.cleared, a.toLand = false, false
	a.flight.Obey([]contract.Element{{Kind: contract.ElementGoAround}}, "KORD", s.places)
	a.callsBack = s.now.Add(ohareCallsBack)
	result, err := a.h.Coordination(context.Background(), contract.CoordinationEvent{Kind: towerHandoff, From: contract.RoleTower, To: contract.RoleApproach})
	s.decided(a, result, err)
}

// due runs the timers that have come due.
func (s *ohareSky) due(a *ohareAircraft) {
	var due []contract.TimerChange
	for _, change := range a.timers {
		if !change.Deadline.After(s.now) {
			due = append(due, change)
		}
	}
	slices.SortFunc(due, func(a, b contract.TimerChange) int { return strings.Compare(a.ID, b.ID) })
	for _, change := range due {
		delete(a.timers, change.ID)
		result, err := a.h.TimerID(context.Background(), change.ID, change.Kind)
		s.decided(a, result, err)
	}
}

// works has the aircraft's position look at it: its first call, or a report every four
// seconds.
func (s *ohareSky) works(a *ohareAircraft, second int) {
	ctx := context.Background()
	if a.withTower {
		if a.callsBack.IsZero() || s.now.Before(a.callsBack) {
			return
		}
		a.withTower, a.checkedIn, a.pilot.checksIn, a.callsBack = false, false, true, time.Time{}
	}
	a.h.World(s.sees(a))
	s.due(a)
	switch {
	case !a.checkedIn:
		a.checkedIn = true
		if !a.handedOver {
			a.handedOver = true
			result, err := a.h.Coordination(ctx, contract.CoordinationEvent{Kind: "center.handoff", From: contract.RoleCenter, To: contract.RoleApproach})
			s.decided(a, result, err)
		}
		a.tally.called(s.now)
		result, err := a.h.Pilot(ctx, "Chicago Approach, "+a.callsign+" with you")
		s.decided(a, result, err)
	case !a.seesFieldAt.IsZero() && !s.now.Before(a.seesFieldAt):
		a.seesFieldAt, a.pilot.seesField = time.Time{}, true
		result, err := a.h.Pilot(ctx, a.callsign+" field in sight")
		s.decided(a, result, err)
	case second%4 == 0:
		result, err := a.h.WorldChanged(ctx, contract.WorldPositionReport, "")
		s.decided(a, result, err)
	}
}

// fly runs the stream for some minutes, and answers with what was counted.
func (s *ohareSky) fly(minutes int) *ohareTally {
	for second := range minutes * 60 {
		s.now = s.now.Add(time.Second)
		for _, a := range s.aircraft {
			if !s.flying(a) {
				continue
			}
			before, _ := a.onFinal()
			a.flight.Advance(1)
			s.seen[a.callsign] = append(s.seen[a.callsign], a.flight.State)
			if after, _ := a.onFinal(); before > 0 && after <= 0 && a.withTower && a.callsBack.IsZero() {
				if a.toLand {
					s.lastLanded[a.runway] = s.now
				} else {
					s.goAround(a, ohareAroundUncleared)
				}
			}
			a.landed = a.flight.State.OnGround
		}
		for i, a := range s.aircraft {
			a.h.Advance(time.Second)
			if !s.flying(a) {
				continue
			}
			if a.withTower && a.callsBack.IsZero() {
				s.tower(a)
			}
			s.works(a, second+i)
		}
		for i := range s.channels {
			s.speak(&s.channels[i])
		}
		s.tally.second(s)
	}
	s.tally.finish(s)
	return s.tally
}

// ohareRecorded is the arrivals Approach vectored in the simulated O'Hare flight of 26
// December 2026 (run 22), each where and when it was first given a vector, with the
// runway and the position it had: before that it flew its published arrival. They are in
// the order of their flight IDs, which some rules choose by. Around them are the
// departures and overflights of that flight. The seed moves each arrival by up to a
// minute, and says how old each controller's picture is; seed 0 moves nobody.
func ohareRecorded(s *ohareSky, seed int64) {
	r := rand.New(rand.NewSource(seed))
	table, types := ohareTable(s.t, "testdata/ohare_arrivals.csv")
	for i, row := range table {
		moved := time.Duration((r.Float64()*2 - 1) * float64(time.Minute))
		if seed == 0 {
			moved = 0
		}
		s.add(ohareInbound{
			enters: max(0, time.Duration(row[0])*time.Second+moved), at: motion.At(row[1], row[2]),
			altitudeFt: row[3], headingDeg: row[4], speedKts: row[5],
			runway: []string{"27R", "27C", "28C"}[int(row[6])], position: int(row[7]), aircraftType: types[i], pictureLagSeconds: r.Intn(8),
		})
	}
	others, _ := ohareTable(s.t, "testdata/ohare_others.csv")
	for _, row := range others {
		if int(row[0]) == len(s.others) {
			s.others = append(s.others, nil)
		}
		s.others[int(row[0])] = append(s.others[int(row[0])], ohareOther{after: time.Duration(row[1]) * time.Second,
			State: motion.State{Position: motion.At(row[2], row[3]), AltitudeFt: row[4], HeadingDeg: row[5], GroundspeedKts: row[6]}})
	}
}

// ohareGenerated is a stream of n arrivals, one every so many seconds, from every side
// and shared over the runways and the positions by chance.
func ohareGenerated(s *ohareSky, seed int64, n int, every float64, positions int) {
	r := rand.New(rand.NewSource(seed*1000 + int64(n)))
	field := motion.At(41.9786, -87.9048)
	for i := range n {
		bearing := r.Float64() * 360
		s.add(ohareInbound{
			enters: time.Duration((float64(i) + r.Float64()*.8) * every * float64(time.Second)),
			at:     motion.Destination(field, bearing, 18+r.Float64()*16), altitudeFt: 5000 + 1000*float64(r.Intn(4)),
			headingDeg: math.Mod(bearing+180, 360), speedKts: 230,
			runway: []string{"27R", "27C", "28C"}[r.Intn(3)], position: i % positions, aircraftType: "E75L", pictureLagSeconds: r.Intn(8),
		})
	}
}

// ohareTable is the numbers in a file under a line of headings, and the word that ends
// each line where it has one.
func ohareTable(t *testing.T, path string) (numbers [][]float64, words []string) {
	file, err := os.Open(path)
	require.NoError(t, err)
	defer func() { _ = file.Close() }()
	lines, err := csv.NewReader(file).ReadAll()
	require.NoError(t, err)
	for _, line := range lines[1:] {
		var row []float64
		word := ""
		for i, cell := range line {
			value, err := strconv.ParseFloat(cell, 64)
			if err != nil {
				require.Equal(t, len(line)-1, i, "%s: %q is not a number", path, cell)
				word = cell
				continue
			}
			row = append(row, value)
		}
		numbers, words = append(numbers, row), append(words, word)
	}
	return numbers, words
}
