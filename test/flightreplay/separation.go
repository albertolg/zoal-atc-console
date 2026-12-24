package flightreplay

import (
	"math"
	"sort"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// How close the replayed aircraft came to each other.
//
// Measured from the telemetry each one actually flew, so it says what the sky
// looked like and nothing about what anybody was told: a copy flies its
// recording whatever a controller said to it. What it is for is putting the
// moments that needed a controller next to what the controllers said.

const (
	// terminalMinimumNM and enrouteMinimumNM are radar separation laterally:
	// three miles below flight level one eight zero, five above it (FAA JO
	// 7110.65 5-5-4).
	terminalMinimumNM = 3.0
	enrouteMinimumNM  = 5.0
	terminalCeilingFt = 18000
	// verticalMinimumFt is a thousand feet, which separates aircraft whatever
	// their lateral distance (4-5-1).
	verticalMinimumFt = 1000
	// sampleStale is how old a position may be and still stand for where an
	// aircraft is: telemetry is thinned to at most five seconds apart.
	sampleStale = 15 * time.Second
	// groundConflictMeters is two aircraft on the ground close enough that one
	// taxiing toward the other is a controller's problem: more than two
	// wingspans of the A330 the recording flew.
	groundConflictMeters = 150
	// gateAreaMeters is the apron around where a flight started: its gate, its
	// pushback and where it stood to start engines. Every copy starts there,
	// because the original did, so two copies being close inside it is the
	// harness and not traffic.
	gateAreaMeters = 200
)

// GroundConflict is a stretch of time two aircraft on the ground were within
// groundConflictMeters with at least one of them taxiing. Nothing inside the
// gate area counts: every copy starts on the gate its original did, pushes back
// onto the same spot and stands there, so a convoy is always on top of itself
// there and never anywhere a controller could have done something about it.
type GroundConflict struct {
	A, B          string
	From, To      time.Time
	ClosestMeters float64
}

// Fix is one aircraft somewhere at a moment.
type Fix struct {
	At           time.Time
	LatitudeDeg  float64
	LongitudeDeg float64
	AltitudeFt   float64
	OnGround     bool
	// GroundspeedKts is what the aircraft reported, which a paused simulator
	// keeps reporting while the position stands still.
	GroundspeedKts float64
}

// Closest is how near two aircraft came, airborne and on the ground.
type Closest struct {
	A, B string
	// Airborne is the closest the two came with both in the air, laterally,
	// and how far apart they were vertically then.
	AirborneAt         time.Time
	AirborneNM         float64
	AirborneVerticalFt float64
	// GroundMeters is the closest the two came on the ground with at least
	// one of them taxiing.
	GroundAt     time.Time
	GroundMeters float64
}

// Loss is a stretch of time two airborne aircraft were closer than the radar
// minimum laterally and the vertical minimum at once.
type Loss struct {
	A, B       string
	From, To   time.Time
	ClosestNM  float64
	VerticalFt float64
	MinimumNM  float64
}

// Separation is every pair's closest approach and every loss of separation
// between them.
type Separation struct {
	Closest         []Closest
	Losses          []Loss
	GroundConflicts []GroundConflict
}

// Measure measures how the flights were spaced, named by their callsigns.
func Measure(flights []*Flight) Separation {
	tracks := make([][]Fix, len(flights))
	names := make([]string, len(flights))
	for i, flight := range flights {
		tracks[i] = fixes(flight)
		names[i] = flight.FlightID()
		if flight.Plan != nil && flight.Plan.Callsign != "" {
			names[i] = flight.Plan.Callsign
		}
	}
	var result Separation
	for a := range flights {
		for b := a + 1; b < len(flights); b++ {
			closest, losses, conflicts := pair(names[a], names[b], tracks[a], tracks[b])
			result.Closest = append(result.Closest, closest)
			result.Losses = append(result.Losses, losses...)
			result.GroundConflicts = append(result.GroundConflicts, conflicts...)
		}
	}
	sort.SliceStable(result.Losses, func(i, j int) bool { return result.Losses[i].From.Before(result.Losses[j].From) })
	sort.SliceStable(result.GroundConflicts, func(i, j int) bool {
		return result.GroundConflicts[i].From.Before(result.GroundConflicts[j].From)
	})
	return result
}

func fixes(flight *Flight) []Fix {
	var out []Fix
	for _, envelope := range flight.Telemetry {
		reported, ok := Reported(envelope)
		if !ok {
			continue
		}
		latitude, okLat := reported.State["latitude_deg"].(float64)
		longitude, okLon := reported.State["longitude_deg"].(float64)
		if !okLat || !okLon {
			continue
		}
		altitude, _ := reported.State["altitude_ft_msl"].(float64)
		onGround, _ := reported.State["on_ground"].(bool)
		groundspeed, _ := reported.State["groundspeed_kts"].(float64)
		out = append(out, Fix{
			At: envelope.OccurredAt, LatitudeDeg: latitude, LongitudeDeg: longitude,
			AltitudeFt: altitude, OnGround: onGround, GroundspeedKts: groundspeed,
		})
	}
	sort.SliceStable(out, func(i, j int) bool { return out[i].At.Before(out[j].At) })
	return out
}

// at is where a track was at a moment: its last fix no older than sampleStale.
func at(track []Fix, moment time.Time) (Fix, bool) {
	i := sort.Search(len(track), func(i int) bool { return track[i].At.After(moment) })
	if i == 0 {
		return Fix{}, false
	}
	fix := track[i-1]
	if moment.Sub(fix.At) > sampleStale {
		return Fix{}, false
	}
	return fix, true
}

func pair(nameA, nameB string, a, b []Fix) (Closest, []Loss, []GroundConflict) {
	closest := Closest{A: nameA, B: nameB, AirborneNM: math.Inf(1), GroundMeters: math.Inf(1)}
	var losses []Loss
	var open *Loss
	var conflicts []GroundConflict
	var near *GroundConflict
	gateA, gateB := gateArea(a), gateArea(b)
	closeConflict := func() {
		if near != nil {
			conflicts = append(conflicts, *near)
			near = nil
		}
	}
	moments := make([]time.Time, 0, len(a)+len(b))
	for _, fix := range a {
		moments = append(moments, fix.At)
	}
	for _, fix := range b {
		moments = append(moments, fix.At)
	}
	sort.Slice(moments, func(i, j int) bool { return moments[i].Before(moments[j]) })

	closeLoss := func() {
		if open != nil {
			losses = append(losses, *open)
			open = nil
		}
	}
	for _, moment := range moments {
		first, okA := at(a, moment)
		second, okB := at(b, moment)
		if !okA || !okB {
			closeLoss()
			closeConflict()
			continue
		}
		lateralNM := nauticalMiles(first, second)
		if first.OnGround && second.OnGround {
			closeLoss()
			meters := lateralNM * 1852
			taxiing := first.GroundspeedKts > taxiMovingKts || second.GroundspeedKts > taxiMovingKts
			if !taxiing || gateA(first) || gateB(second) {
				closeConflict()
				continue
			}
			if meters < closest.GroundMeters {
				closest.GroundAt, closest.GroundMeters = moment, meters
			}
			if meters >= groundConflictMeters {
				closeConflict()
				continue
			}
			if near == nil {
				near = &GroundConflict{A: nameA, B: nameB, From: moment, ClosestMeters: meters}
			}
			near.To = moment
			near.ClosestMeters = math.Min(near.ClosestMeters, meters)
			continue
		}
		closeConflict()
		if first.OnGround || second.OnGround {
			closeLoss()
			continue
		}
		verticalFt := math.Abs(first.AltitudeFt - second.AltitudeFt)
		if lateralNM < closest.AirborneNM {
			closest.AirborneAt, closest.AirborneNM, closest.AirborneVerticalFt = moment, lateralNM, verticalFt
		}
		minimum := enrouteMinimumNM
		if first.AltitudeFt < terminalCeilingFt && second.AltitudeFt < terminalCeilingFt {
			minimum = terminalMinimumNM
		}
		if lateralNM >= minimum || verticalFt >= verticalMinimumFt {
			closeLoss()
			continue
		}
		if open == nil {
			open = &Loss{A: nameA, B: nameB, From: moment, ClosestNM: lateralNM,
				VerticalFt: verticalFt, MinimumNM: minimum}
		}
		open.To = moment
		if lateralNM < open.ClosestNM {
			open.ClosestNM, open.VerticalFt = lateralNM, verticalFt
		}
	}
	closeLoss()
	closeConflict()
	return closest, losses, conflicts
}

func nauticalMiles(a, b Fix) float64 {
	point := geo.At(a.LatitudeDeg, a.LongitudeDeg)
	return point.DistanceNM(geo.At(b.LatitudeDeg, b.LongitudeDeg))
}

// gateArea reports a fix inside the apron the track started on.
func gateArea(track []Fix) func(Fix) bool {
	if len(track) == 0 {
		return func(Fix) bool { return false }
	}
	start := track[0]
	return func(fix Fix) bool {
		return fix.OnGround && nauticalMiles(start, fix)*1852 < gateAreaMeters
	}
}
