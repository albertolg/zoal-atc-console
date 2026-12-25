package build

import (
	"bytes"
	"compress/zlib"
	"math"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/airline"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// A track is thinned to a sample every thinS, and one wherever the aircraft
// has turned or climbed this much since the last kept.
const (
	thinS       = 20
	thinTurnDeg = 10
	thinClimbFt = 1000
)

// row is one flight as the timetable stores it.
type row struct {
	id                           int64
	callsign, operator, icaoType string
	registration, hex            string
	origin, destination          string
	takeoff                      time.Time
	duration                     time.Duration
	cruiseFt                     int // -1 where no altitude was heard
	filed                        filed
	track                        []byte
	cells                        []timetable.Cell
	climbs                       []rate
}

// rate is how fast an aircraft was going in a climb or a descent.
type rate struct {
	band         band
	gsKts, vsFPM int
}

var airlineCallsign = regexp.MustCompile(`^([A-Z]{3})[0-9][0-9A-Z]{0,3}$`)

// newRow is a flight as the timetable stores it, false for one that is not an
// airliner's: no callsign, or a time and a speed no airliner flies.
func newRow(t *trace, f flown, c *charts) (row, bool) {
	address, err := strconv.ParseUint(t.Hex, 16, 24)
	if err != nil {
		return row{}, false // "~2a3b4c" is a ground station's own number, not an aircraft
	}
	first, last := &f.samples[0], &f.samples[len(f.samples)-1]
	takeoff := time.Unix(int64(whole(first.at)), 0).UTC()
	out := row{
		// The aircraft and the minute it left name a flight whichever build
		// recorded it: consoles claim a day's flights by this number.
		id:       takeoff.Unix()/60<<24 | int64(address),
		callsign: strings.ToUpper(callsignOf(f.samples)), icaoType: strings.ToUpper(strings.TrimSpace(t.Type)),
		registration: strings.TrimSpace(t.Registration), hex: t.Hex,
		origin: f.origin.icao, destination: f.destination.icao, takeoff: takeoff,
		duration: time.Unix(int64(whole(last.at)), 0).Sub(takeoff), cruiseFt: -1,
	}
	if out.callsign == "" || len(f.samples) < 2 || !plausible(out.duration, f.samples) {
		return row{}, false
	}
	if m := airlineCallsign.FindStringSubmatch(out.callsign); m != nil {
		if _, assigned := airline.Designators().Company(m[1]); assigned {
			out.operator = m[1]
		}
	}
	for i := range f.samples {
		if alt := f.samples[i].altFt; alt.ok {
			out.cruiseFt = max(out.cruiseFt, int(alt.v))
		}
	}
	if out.cruiseFt >= 0 {
		out.cruiseFt = int(math.RoundToEven(float64(out.cruiseFt)/1000)) * 1000
	}
	out.filed = c.file(f)
	kept := thinned(f.samples)
	out.track = packed(kept, float64(takeoff.Unix()))
	seen := map[timetable.Cell]bool{}
	for i := range kept {
		s := &kept[i]
		if cell := timetable.CellOf(s.lat, s.lon); !seen[cell] {
			seen[cell] = true
			out.cells = append(out.cells, cell)
		}
		if b, climbing := bandOf(out.icaoType, s); climbing {
			out.climbs = append(out.climbs, rate{b, whole(s.gsKts.v), whole(s.vsFPM.v)})
		}
	}
	return out, true
}

// callsignOf is the callsign most of the flight was flown under.
func callsignOf(samples []sample) string {
	count := map[string]int{}
	best := ""
	for i := range samples {
		if said := samples[i].callsign; said != "" {
			count[said]++
		}
	}
	for i := range samples { // in the order heard, so a tie is the first
		if said := samples[i].callsign; count[said] > count[best] {
			best = said
		}
	}
	return best
}

// plausible is whether an airliner could have flown this: ten minutes to
// eighteen hours, at 120 knots or better, or 300 where it took over four.
func plausible(duration time.Duration, samples []sample) bool {
	if duration < 10*time.Minute || duration > maxFlightS*time.Second {
		return false
	}
	var nm float64
	for i := 1; i < len(samples); i++ {
		from := geo.At(samples[i-1].lat, samples[i-1].lon)
		nm += from.DistanceNM(geo.At(samples[i].lat, samples[i].lon))
	}
	slowest := 120.0
	if duration > 4*time.Hour {
		slowest = 300
	}
	return nm/duration.Hours() >= slowest
}

// thinned is the samples worth keeping. The first and the last always are.
func thinned(samples []sample) []sample {
	kept := []sample{samples[0]}
	for i := 1; i < len(samples); i++ {
		s, last := &samples[i], &kept[len(kept)-1]
		if i == len(samples)-1 || s.at-last.at >= thinS ||
			s.trackDeg.ok && last.trackDeg.ok && turn(s.trackDeg.v, last.trackDeg.v) >= thinTurnDeg ||
			s.altFt.ok && last.altFt.ok && math.Abs(s.altFt.v-last.altFt.v) >= thinClimbFt {
			kept = append(kept, *s)
		}
	}
	return kept
}

func whole(v float64) int { return int(math.RoundToEven(v)) }

// packed is a track as timetable.Track reads it: zlib over rows of seconds
// since take-off, latitude, longitude, altitude, speed, track, vertical rate
// and selected altitude, null where the aircraft did not say.
func packed(samples []sample, takeoff float64) []byte {
	text := []byte{'['}
	for i := range samples {
		s := &samples[i]
		if i > 0 {
			text = append(text, ',')
		}
		text = append(text, '[')
		text = strconv.AppendInt(text, int64(whole(s.at-takeoff)), 10)
		for _, degrees := range []float64{s.lat, s.lon} {
			text = append(text, ',')
			text = strconv.AppendFloat(text, math.Round(degrees*1e6)/1e6, 'f', -1, 64)
		}
		for _, v := range []value{s.altFt, s.gsKts, s.trackDeg, s.vsFPM, s.selectedFt} {
			text = append(text, ',')
			if v.ok {
				text = strconv.AppendInt(text, int64(whole(v.v)), 10)
			} else {
				text = append(text, "null"...)
			}
		}
		text = append(text, ']')
	}
	text = append(text, ']')
	var out bytes.Buffer
	w := zlib.NewWriter(&out)
	_, _ = w.Write(text) // a bytes.Buffer takes everything
	_ = w.Close()
	return out.Bytes()
}
