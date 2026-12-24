package fleet

import (
	"context"
	"fmt"
	"math"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// TestMeasureHearingRing asks what a pilot in cruise hears under each way of
// choosing which of the day's flights are flown: the 30 NM bubble flown today
// (spawnNM), wider discs, and a hearing ring that flies everything
// within 30 NM plus whatever within a wider radius would be tuned to the
// pilot's own channel. Timetable flights stand in for the pilot, flown along
// their recorded track; every other flight is tuned where the spawner would
// tune it (captureStation), minute by minute. A measurement, not a check: it
// reads the live dataset (read only) and the routed timetable.
//
//	ZOAL_ATC_MEASURE_RING=1 ZOAL_ATC_REDIS=<address> [ZOAL_ATC_TIMETABLE=<file>]
//
// The address is always given: the dataset is the live console's, and nothing
// reads the store pilots are flying on without being told to.
//
// What is counted, on the pilot's channel only, because that is all a pilot
// hears:
//   - a check-in from an aircraft that flew into the ring ("edge"), and one
//     from an aircraft that was already inside it when it was first flown
//     ("fill": the first minute, or the pilot just changed channel);
//   - a check-in after a handoff onto the channel, and the "contact" and its
//     readback for one handed off it while still flown;
//   - a level change made on the channel;
//   - an aircraft that stops being flown while still on the channel, which a
//     pilot hears nothing of and a real frequency never does.
//
// And what each rule costs: how many aircraft are flown at once.
func TestMeasureHearingRing(t *testing.T) {
	if os.Getenv("ZOAL_ATC_MEASURE_RING") == "" {
		t.Skip("ZOAL_ATC_MEASURE_RING=1 measures what a pilot in cruise hears under each traffic ring")
	}
	ctx := t.Context()
	dataset, directory, day := measuredWorld(t)

	m := &ringMeasure{ctx: ctx, dataset: dataset, directory: directory, day: day,
		fixes: map[int64][]flightplan.Fix{}, tracks: map[int64]timetable.Track{}, points: map[string]*motion.Point{}}

	routes := [][2]string{
		{"KJFK", "KLAX"}, {"KLAX", "KJFK"}, {"KATL", "KORD"}, {"KDEN", "KSEA"}, {"KSEA", "KDEN"},
		{"KORD", "KLGA"}, {"KDFW", "KORD"}, {"KBOS", "KMIA"},
		{"EDDF", "LEMD"}, {"EGLL", "LEMD"}, {"EHAM", "LIRF"},
		{"CYYZ", "CYVR"}, {"CYUL", "CYVR"},
	}
	totals := map[string]*ringTally{}
	var b strings.Builder
	for _, route := range routes {
		flights, err := day.Departing(ctx, route[0], measureDate, measureDate.Add(timetable.Day))
		require.NoError(t, err)
		var mine []timetable.Flight
		for _, f := range flights {
			if airportID(f.Destination) == route[1] {
				mine = append(mine, f)
			}
		}
		if len(mine) == 0 {
			_, _ = fmt.Fprintf(&b, "%s-%s: no flights\n", route[0], route[1])
			continue
		}
		picks := []timetable.Flight{mine[len(mine)/4]}
		if len(mine) > 1 {
			picks = append(picks, mine[3*len(mine)/4])
		}
		for _, f := range picks {
			tallies := m.fly(f)
			if tallies == nil {
				continue
			}
			_, _ = fmt.Fprintf(&b, "%s %s-%s %s, %.0f cruise minutes\n", f.Callsign, f.Origin, f.Destination,
				measureDate.Add(f.Takeoff).Format("15:04Z"), tallies[0].minutes)
			for _, tally := range tallies {
				_, _ = fmt.Fprintf(&b, "  %s\n", tally)
				if totals[tally.rule] == nil {
					totals[tally.rule] = &ringTally{rule: tally.rule}
				}
				totals[tally.rule].add(tally)
			}
		}
	}
	_, _ = fmt.Fprintf(&b, "\nAll pilots, per hour of cruise:\n")
	for _, rule := range ringRules {
		if tally := totals[rule.name]; tally != nil {
			_, _ = fmt.Fprintf(&b, "  %s\n", tally)
		}
	}
	t.Log("\n" + b.String())
}

// ringRule is one way of choosing which flights are flown: spawn is whether a
// flight not flown starts being, keep whether a flown one goes on being, each
// from its distance from the pilot and whether it is tuned to the pilot's
// channel.
type ringRule struct {
	name  string
	spawn func(distanceNM float64, onChannel bool) bool
	keep  func(distanceNM float64, onChannel bool) bool
}

func discRule(radius float64) ringRule {
	return ringRule{name: fmt.Sprintf("disc %3.0f NM", radius),
		spawn: func(d float64, _ bool) bool { return d <= radius },
		keep:  func(d float64, _ bool) bool { return d <= radius+despawnNM-spawnNM }}
}

func hearingRule(radius float64) ringRule {
	hysteresis := despawnNM - spawnNM
	return ringRule{name: fmt.Sprintf("hear %3.0f NM", radius),
		spawn: func(d float64, on bool) bool { return d <= spawnNM || (on && d <= radius) },
		keep: func(d float64, on bool) bool {
			return d <= despawnNM || (on && d <= radius+hysteresis)
		}}
}

var ringRules = []ringRule{discRule(spawnNM), discRule(60), discRule(80), hearingRule(80), hearingRule(120)}

// ringTally is what one rule gave one pilot, or all of them.
type ringTally struct {
	rule                                     string
	minutes                                  float64
	edge, fill, handIn, handOut, level, gone float64
	flownSum                                 float64
	flownMax                                 int
	onChannelSum                             float64
	quiet                                    float64 // minutes with nobody flown on the pilot's channel
	burst                                    int     // most check-ins heard in one minute
}

func (r *ringTally) add(o *ringTally) {
	r.minutes += o.minutes
	r.edge, r.fill, r.handIn, r.handOut, r.level, r.gone = r.edge+o.edge, r.fill+o.fill, r.handIn+o.handIn, r.handOut+o.handOut, r.level+o.level, r.gone+o.gone
	r.flownSum += o.flownSum
	r.flownMax = max(r.flownMax, o.flownMax)
	r.onChannelSum += o.onChannelSum
	r.quiet += o.quiet
	r.burst = max(r.burst, o.burst)
}

func (r *ringTally) String() string {
	hour := func(n float64) float64 { return n * 60 / math.Max(r.minutes, 1) }
	exchanges := r.edge + r.fill + r.handIn + r.handOut + r.level
	checkIns := r.edge + r.fill + r.handIn
	share := 0.0
	if exchanges > 0 {
		share = checkIns / exchanges * 100
	}
	return fmt.Sprintf("%s: heard %4.1f/h (check-in edge %4.1f, fill %4.1f, after handoff %4.1f; handoff out %4.1f; level %4.1f) check-ins %3.0f%% | burst %2d | vanished on channel %4.1f/h | on channel %4.1f, quiet %3.0f%% | flown %5.1f (max %3d)",
		r.rule, hour(exchanges), hour(r.edge), hour(r.fill), hour(r.handIn), hour(r.handOut), hour(r.level), share,
		r.burst, hour(r.gone), r.onChannelSum/math.Max(r.minutes, 1), r.quiet/math.Max(r.minutes, 1)*100,
		r.flownSum/math.Max(r.minutes, 1), r.flownMax)
}

type ringMeasure struct {
	ctx       context.Context
	dataset   *navdata.Dataset
	directory *routing.Directory
	day       *timetable.Timetable
	fixes     map[int64][]flightplan.Fix
	tracks    map[int64]timetable.Track
	points    map[string]*motion.Point
}

// sighting is one flight at one minute: where, how high, and the channel the
// spawner would tune it to (0 where it would not be caught).
type sighting struct {
	distanceNM float64
	altitudeFt float64
	channel    int64
}

// flown is one rule's record of one flight it flies.
type flownRecord struct {
	channel  int64
	altFt    float64
	changing bool // climbing or descending at 500 fpm or more
}

func (m *ringMeasure) point(icao string) *motion.Point {
	if at, seen := m.points[icao]; seen {
		return at
	}
	var at *motion.Point
	if field, found, err := m.dataset.Airport(m.ctx, icao); err == nil && found && field != nil {
		p := motion.At(field.LatitudeDeg, field.LongitudeDeg)
		at = &p
	}
	m.points[icao] = at
	return at
}

func (m *ringMeasure) track(id int64) (timetable.Track, bool) {
	if tr, seen := m.tracks[id]; seen {
		return tr, tr != nil
	}
	tr, err := m.day.Track(m.ctx, id)
	if err != nil {
		tr = nil
	}
	m.tracks[id] = tr
	return tr, tr != nil
}

// channel is the channel the spawner would tune f to at p (captureStation).
func (m *ringMeasure) channel(f timetable.Flight, p timetable.Point) int64 {
	at := motion.At(p.LatDeg, p.LonDeg)
	fixes, seen := m.fixes[f.ID]
	if !seen {
		ends := routeEnds{Origin: f.Origin, Destination: f.Destination, DepartureRunway: f.DepartureRunway, ArrivalRunway: f.ArrivalRunway}
		from := at
		if origin := m.point(f.Origin); origin != nil {
			from = *origin
		}
		fixes = filedRouteFixes(m.ctx, m.dataset, from, f.Route, ends)
		m.fixes[f.ID] = fixes
	}
	toward := leg(capturePath(m.point(f.Origin), m.point(f.Destination), fixes), at, p.VerticalSpeedFPM)
	tuned, found, err := captureStation(m.ctx, m.dataset, m.directory, f, at, float64(*p.AltFt), toward)
	if err != nil || !found {
		return 0
	}
	return int64(tuned.Channel)
}

// fly flies one pilot's cruise and every rule beside it, nil when the flight
// has no cruise to measure.
func (m *ringMeasure) fly(pilot timetable.Flight) []*ringTally {
	track, ok := m.track(pilot.ID)
	if !ok {
		return nil
	}
	origin, destination := m.point(pilot.Origin), m.point(pilot.Destination)
	if origin == nil || destination == nil {
		return nil
	}
	widest := 0.0
	for _, rule := range ringRules {
		for d := 0.0; d <= 200; d += 5 {
			if rule.spawn(d, true) {
				widest = math.Max(widest, d)
			}
		}
	}
	widest += despawnNM - spawnNM

	tallies := make([]*ringTally, len(ringRules))
	flown := make([]map[int64]flownRecord, len(ringRules))
	for i, rule := range ringRules {
		tallies[i] = &ringTally{rule: rule.name}
		flown[i] = map[int64]flownRecord{}
	}
	var pilotChannel int64
	first := true
	for since := time.Duration(0); since < pilot.Duration; since += time.Minute {
		p, ok := track.At(since)
		if !ok || p.AltFt == nil || p.GroundspeedKts == nil {
			continue
		}
		here := motion.At(p.LatDeg, p.LonDeg)
		if *p.AltFt < 18000 || motion.DistanceNM(here, *origin) < 60 || motion.DistanceNM(here, *destination) < 60 {
			if !first {
				break // the cruise is over; descending is the terminal's
			}
			continue
		}
		mine := m.channel(pilot, p)
		retuned := !first && mine != pilotChannel
		pilotChannel = mine

		at := measureDate.Add(pilot.Takeoff + since)
		tod := timetable.TimeOfDay(at)
		airborne, err := m.day.Airborne(m.ctx, at, timetable.CellsWithin(p.LatDeg, p.LonDeg, widest))
		if err != nil {
			continue
		}
		seen := map[int64]sighting{}
		for _, f := range airborne {
			if f.ID == pilot.ID {
				continue
			}
			tr, ok := m.track(f.ID)
			if !ok {
				continue
			}
			after := ((tod-f.Takeoff)%timetable.Day + timetable.Day) % timetable.Day
			q, ok := tr.At(after)
			if !ok || q.AltFt == nil || q.GroundspeedKts == nil || *q.AltFt < 1500 {
				continue
			}
			d := motion.DistanceNM(here, motion.At(q.LatDeg, q.LonDeg))
			if d > widest {
				continue
			}
			s := sighting{distanceNM: d, altitudeFt: float64(*q.AltFt)}
			if mine != 0 {
				s.channel = m.channel(f, q)
			}
			seen[f.ID] = s
		}

		for i, rule := range ringRules {
			tally, fleet := tallies[i], flown[i]
			tally.minutes++
			checkIns := 0
			// Leaving first: an aircraft no longer kept goes, heard or not.
			for id, rec := range fleet {
				s, there := seen[id]
				on := there && s.channel != 0 && s.channel == mine
				if there && s.channel != 0 && rule.keep(s.distanceNM, on) {
					continue
				}
				if rec.channel == mine && mine != 0 && !retuned {
					if there && s.channel != 0 && s.channel != mine {
						tally.handOut++ // handed off as it left: "contact", read back
					} else {
						tally.gone++
					}
				}
				delete(fleet, id)
			}
			for id, s := range seen {
				if s.channel == 0 {
					continue
				}
				on := mine != 0 && s.channel == mine
				rec, flying := fleet[id]
				if !flying {
					if !rule.spawn(s.distanceNM, on) {
						continue
					}
					fleet[id] = flownRecord{channel: s.channel, altFt: s.altitudeFt}
					if on {
						if first || retuned {
							tally.fill++
						} else {
							tally.edge++
						}
						checkIns++
					}
					continue
				}
				// A climb or descent is one instruction, given when a level
				// aircraft starts it, however many feet it then passes.
				changing := math.Abs(s.altitudeFt-rec.altFt) >= 500
				switch {
				case retuned:
				case rec.channel != mine && on:
					tally.handIn++
					checkIns++
				case rec.channel == mine && !on:
					tally.handOut++
				case on && changing && !rec.changing:
					tally.level++
				}
				rec.altFt, rec.changing = s.altitudeFt, changing
				rec.channel = s.channel
				fleet[id] = rec
			}
			onChannel := 0
			for _, rec := range fleet {
				if mine != 0 && rec.channel == mine {
					onChannel++
				}
			}
			tally.flownSum += float64(len(fleet))
			tally.flownMax = max(tally.flownMax, len(fleet))
			tally.onChannelSum += float64(onChannel)
			if onChannel == 0 {
				tally.quiet++
			}
			tally.burst = max(tally.burst, checkIns)
		}
		first = false
	}
	if tallies[0].minutes == 0 {
		return nil
	}
	return tallies
}
