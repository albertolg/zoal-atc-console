package approach

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/test/scenario"
)

// These tests fly arrivals into Washington National's runway 19 under this
// controller and the flight model the console's own aircraft fly with, on one
// channel that takes as long as the words do.

// potomac is the channel, the sky and the clock.
type potomac struct {
	t        *testing.T
	now      time.Time
	aircraft []*inbound
	levels   recordedLevels
	waiting  []*call
	busy     time.Time

	said, alerts, traffic, stale int
	worstWait                    time.Duration
	// closest is the least distance between two aircraft in the air less than
	// a thousand feet apart, neither yet Tower's.
	closest float64
}

type inbound struct {
	callsign string
	enters   time.Time
	h        *scenario.Harness
	flight   *motion.Flight
	checked  bool
	handed   bool
	landed   bool
}

type call struct {
	to    *inbound
	said  *contract.Transmission
	since time.Time
	// asked is when the wait began: since, but for a turn onto final, a turn back out
	// and "contact Tower", whose places in line are earlier than they were decided
	// (placeInLine, contactPlace).
	asked  time.Time
	seq    int
	onAir  time.Time
	spoken bool
}

type recordedLevels map[string]contract.LevelAssignment

func (l recordedLevels) Assign(_ context.Context, a contract.LevelAssignment) error {
	l[a.FlightID] = a
	return nil
}

func (l recordedLevels) Assigned(_ context.Context, id string) (contract.LevelAssignment, bool, error) {
	a, found := l[id]
	return a, found, nil
}

// national is the field as the aircraft's own navigation has it.
type national struct{}

func (*national) Runway(string, string) (motion.Runway, bool) {
	from, to := motion.At(kdca19.LatitudeDeg, kdca19.LongitudeDeg), motion.At(kdca01.LatitudeDeg, kdca01.LongitudeDeg)
	return motion.Runway{Ident: "19", Threshold: from, CourseDeg: motion.BearingDeg(from, to), ElevationFt: 15}, true
}
func (*national) Fix(string, motion.Point) (motion.Point, bool) { return motion.Point{}, false }
func (*national) Procedure(_, name, _ string) ([]motion.Leg, bool) {
	var out []motion.Leg
	for _, leg := range rnavY19.Segments[0].Legs {
		if at, found := kdcaFixes[leg.Fix]; found {
			out = append(out, motion.Leg{Path: leg.Path, Fix: motion.At(at[0], at[1]), HasFix: true})
		}
	}
	return out, name == rnavY19.Ident
}
func (*national) ApproachFrom(string, string, string, string) ([]motion.Leg, bool)       { return nil, false }
func (*national) MissedApproach(string, string, string) ([]motion.Leg, bool)             { return nil, false }
func (*national) HoldShort(string, []motion.Point, []string) []motion.Point              { return nil }
func (*national) Variation(motion.Point) float64                                         { return -11 }
func (*national) Exit(string, string, motion.Point, float64, motion.Size) []motion.Point { return nil }

// readsBack is a pilot who checks in and reads everything back correctly.
func readsBack() contract.LanguageModel {
	checkedIn := false
	return contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		body := `{"intent":"readback","confidence":0.95,"slots":{}}`
		switch {
		case request.Task == contract.ModelTaskReadback:
			body = `{"verdict":"correct","confidence":0.95}`
		case !checkedIn:
			checkedIn = true
			body = `{"intent":"check_in","confidence":0.95,"slots":{}}`
		}
		return contract.ModelResponse{RequestID: request.ID, Task: request.Task, Text: body, Provider: "test", Model: "fixed", CompletedAt: time.Now()}, nil
	})
}

func newPotomac(t *testing.T) *potomac {
	return &potomac{t: t, now: time.Date(2026, 1, 1, 12, 0, 0, 0, time.UTC), levels: recordedLevels{}, closest: 99}
}

// add is an arrival to come onto the channel, outNM from the field on a
// bearing, flying at it.
func (p *potomac) add(after time.Duration, bearing, outNM, altitudeFt float64) {
	field := contract.Airport{
		ICAO: "KDCA", Name: "Ronald Reagan Washington National", City: "Washington", Country: "United States",
		LatitudeDeg: 38.8521, LongitudeDeg: -77.0377, ElevationFt: 15, TransitionAltitudeFt: 18000,
		MagneticVariationDeg: -11, MagneticVariationKnown: true, Procedures: []contract.Procedure{rnavY19},
	}
	module := New(Dependencies{
		Model: readsBack(), Fixes: dcaFixes(), Levels: p.levels,
		Jurisdictions: contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return []contract.StationView{{ID: "KDCA_APP", Facility: "KDCA", Role: contract.RoleApproach}}, nil
		}),
		Airports: contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) { return field, true, nil }),
		Surfaces: contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
			return contract.Surface{AirportID: "KDCA", Runways: []contract.Runway{{Ends: []contract.RunwayEnd{kdca01, kdca19}}}}, true, nil
		}),
		Stations: contract.StationsFunc(func(context.Context, string) ([]contract.StationView, error) {
			return []contract.StationView{{ID: "KDCA_TWR", Facility: "KDCA", Role: contract.RoleTower, FrequencyHz: 119100000}}, nil
		}),
		Weather: contract.WeatherFunc(func(context.Context, string) (contract.Observation, bool, error) {
			return contract.Observation{Station: "KDCA", ObservedAt: p.now, VisibilityMeters: 3200,
				Clouds: []contract.CloudLayer{{Cover: "OVC", BaseFtAGL: 800}}}, true, nil
		}),
		Field: contract.ConfigurationFunc(func(context.Context, string) (contract.RunwayInUse, bool, error) {
			return contract.RunwayInUse{Runway: "19"}, true, nil
		}),
	})
	h, err := scenario.New(module)
	require.NoError(p.t, err)
	callsign := fmt.Sprintf("N%d", 101+len(p.aircraft))
	h.Flight(contract.FlightView{ID: "ai:" + callsign, Callsign: callsign})
	h.Station(contract.StationView{ID: "KDCA_APP", Facility: "KDCA", Name: "Potomac Approach", FrequencyHz: 119850000})
	h.Tune(119850000)
	at := motion.Destination(motion.At(field.LatitudeDeg, field.LongitudeDeg), bearing, outNM)
	p.aircraft = append(p.aircraft, &inbound{callsign: callsign, h: h, enters: p.now.Add(after),
		flight: motion.Airborne(motion.State{Position: at, AltitudeFt: altitudeFt, HeadingDeg: math.Mod(bearing+180, 360), GroundspeedKts: 230},
			motion.PerformanceOf("E75L"))})
}

func (p *potomac) here(a *inbound) bool { return !p.now.Before(a.enters) && !a.landed }

// sees is the sky as a controller sees it round one aircraft.
func (p *potomac) sees(a *inbound) contract.WorldView {
	s := a.flight.State
	world := contract.WorldView{Ownship: contract.AircraftState{
		LatitudeDeg: s.Position.LatitudeDeg, LongitudeDeg: s.Position.LongitudeDeg, AltitudeFtMSL: s.AltitudeFt,
		GroundspeedKts: s.GroundspeedKts, HeadingDeg: s.HeadingDeg, GroundTrackDeg: s.HeadingDeg, GroundTrackKnown: true,
		IndicatedAirspeedKts: s.GroundspeedKts, AircraftType: "E75L",
	}}
	for _, b := range p.aircraft {
		if b == a || !p.here(b) {
			continue
		}
		o := b.flight.State
		world.Tracks = append(world.Tracks, contract.Track{
			ID: "participant:ai:" + b.callsign, FlightID: "ai:" + b.callsign, Callsign: b.callsign, AircraftType: "E75L",
			Class: contract.TrackParticipant, Motion: contract.MotionMoving,
			LatitudeDeg: o.Position.LatitudeDeg, LongitudeDeg: o.Position.LongitudeDeg, AltitudeFtMSL: o.AltitudeFt,
			GroundTrackDeg: o.HeadingDeg, GroundspeedKts: o.GroundspeedKts, VerticalSpeedFpm: o.VerticalSpeedFPM,
		})
	}
	return world
}

func (p *potomac) queue(a *inbound, said *contract.Transmission, decided ...contract.DomainEvent) {
	if said == nil {
		return
	}
	since := p.now
	if !said.OwedSince.IsZero() && said.OwedSince.Before(since) {
		since = said.OwedSince
	}
	asked := since
	if said.Category == contract.CategoryClearance || turnsBackOut(contract.Outcome{Events: decided}) ||
		slices.ContainsFunc(said.Elements, func(e contract.Element) bool { return e.Kind == contract.ElementContact }) {
		asked = p.now
	}
	p.waiting = append(p.waiting, &call{to: a, said: said, since: since, asked: asked, seq: p.said + p.stale + len(p.waiting)})
}

// rank is the transmission queue's order (internal/transmission).
func (c *call) rank() int {
	switch {
	case c.said.Category == contract.CategorySafetyAlert:
		return 0
	case c.said.Category == contract.CategoryAdvisory && !c.said.StaleAt.IsZero():
		return 3
	}
	return 2
}

// radio says the next thing waiting, and has the pilot do it.
func (p *potomac) radio() {
	ctx := context.Background()
	for !p.now.Before(p.busy) && len(p.waiting) > 0 {
		sort.SliceStable(p.waiting, func(i, j int) bool {
			if a, b := p.waiting[i].rank(), p.waiting[j].rank(); a != b {
				return a < b
			}
			return p.waiting[i].since.Before(p.waiting[j].since)
		})
		next := p.waiting[0]
		p.waiting = p.waiting[1:]
		if next.said.Stale(p.now) {
			p.stale++
			_, err := next.to.h.Delivery(ctx, contract.DeliveryResult{TransmissionID: next.said.ID, Reason: contract.DeliveryStale})
			require.NoError(p.t, err)
			continue
		}
		p.said++
		p.worstWait = max(p.worstWait, p.now.Sub(next.asked))
		if strings.Contains(next.said.Text, "traffic alert") {
			p.alerts++
		} else if strings.Contains(next.said.Text, "traffic,") {
			p.traffic++
		}
		p.t.Logf("%s %3.0fs %s", p.now.Format("15:04:05"), p.now.Sub(next.asked).Seconds(), next.said.Text)
		// The words, and the readback of them.
		p.busy = p.now.Add(time.Duration(float64(len(strings.Fields(next.said.Text)))/2.6*2*float64(time.Second)) + 2*time.Second)
		_, err := next.to.h.Delivery(ctx, contract.DeliveryResult{TransmissionID: next.said.ID, Delivered: true})
		require.NoError(p.t, err)
		next.to.flight.Obey(next.said.Elements, "KDCA", &national{})
		for _, element := range next.said.Elements {
			if element.Kind == contract.ElementContact {
				next.to.handed = true
				next.to.flight.Obey([]contract.Element{{Kind: contract.ElementClearedLand, Runway: "19"}}, "KDCA", &national{})
			}
		}
		if next.said.RequiresReadback && !next.to.handed {
			back, err := next.to.h.Pilot(ctx, strings.TrimSuffix(strings.TrimPrefix(next.said.Text, next.to.callsign+", "), ".")+", "+next.to.callsign)
			require.NoError(p.t, err)
			p.queue(next.to, back.Transmission)
		}
	}
}

// fly runs the evening until everybody has landed or the minutes are up, and
// says how many reached Tower.
func (p *potomac) fly(minutes int) int {
	ctx := context.Background()
	for second := range minutes * 60 {
		for _, a := range p.aircraft {
			if !p.here(a) {
				continue
			}
			a.flight.Advance(1)
			a.landed = a.flight.State.OnGround
		}
		p.now = p.now.Add(time.Second)
		for i, a := range p.aircraft {
			a.h.Advance(time.Second)
			if !p.here(a) {
				continue
			}
			for _, b := range p.aircraft[i+1:] {
				if p.here(b) && !(a.handed && b.handed) && math.Abs(a.flight.State.AltitudeFt-b.flight.State.AltitudeFt) < 900 {
					p.closest = min(p.closest, motion.DistanceNM(a.flight.State.Position, b.flight.State.Position))
				}
			}
			if a.handed {
				continue
			}
			a.h.World(p.sees(a))
			if !a.checked {
				a.checked = true
				result, err := a.h.Pilot(ctx, "Potomac approach, "+a.callsign+" with you")
				require.NoError(p.t, err)
				p.queue(a, result.Transmission)
			} else if (second+i)%4 == 0 {
				result, err := a.h.WorldChanged(ctx, contract.WorldPositionReport, "")
				require.NoError(p.t, err)
				p.queue(a, result.Transmission, result.Events...)
			}
		}
		p.radio()
	}
	handed := 0
	for _, a := range p.aircraft {
		if a.handed {
			handed++
		} else {
			p.t.Logf("%s never reached Tower: %v at %.0f ft", a.callsign, a.flight.State.Position, a.flight.State.AltitudeFt)
		}
	}
	body, _ := json.Marshal(map[string]any{"arrivals": len(p.aircraft), "to_tower": handed, "said": p.said, "alerts": p.alerts,
		"traffic": p.traffic, "stale": p.stale, "worst_wait_s": p.worstWait.Seconds(), "closest_nm": math.Round(p.closest*10) / 10})
	p.t.Log(string(body))
	return handed
}

// Arrivals five miles behind one another from every side, as the fleet starts
// them, are each turned onto the final and handed to Tower. One alert is
// allowed, because whether a stream has one turns on seconds.
func TestAMeteredStreamIntoWashingtonAllReachTower(t *testing.T) {
	p := newPotomac(t)
	for i, bearing := range []float64{300, 60, 340, 250, 20, 110} {
		p.add(time.Duration(i)*100*time.Second, bearing, 30, 7000)
	}
	assert.Equal(t, 6, p.fly(45))
	assert.LessOrEqual(t, p.alerts, 1)
	assert.Greater(t, p.closest, 1.5, "never inside what an alert is for")
	assert.Less(t, p.worstWait, 90*time.Second)
}

// Five arrivals put in the air in the same second are all still landed.
func TestFiveArrivalsAtOnceIntoWashingtonAllReachTower(t *testing.T) {
	p := newPotomac(t)
	p.add(0, 310, 18, 6000)
	p.add(0, 45, 21, 6000)
	p.add(0, 200, 16, 5000)
	p.add(0, 270, 25, 7000)
	p.add(0, 100, 28, 7000)
	assert.Equal(t, 5, p.fly(45))
	assert.LessOrEqual(t, p.alerts, 2)
}
