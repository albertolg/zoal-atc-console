package approach

import (
	"math"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The wind, remembered.
//
// A heading that makes good a track needs the drift the aircraft will have on
// that heading, not on the one it is leaving, so the wind itself is kept
// rather than the drift. It is the radar's track and groundspeed less the
// aircraft's own heading and airspeed. It is taken only from an aircraft
// flying straight, because the radar's track is drawn between two sweeps and
// trails the nose in a turn.

const (
	// straightDeg is how far the nose may move and the aircraft still be
	// flying straight. straightFor is how long it must have flown straight for
	// the radar's track to match its heading: two sweeps.
	straightDeg = 3.0
	straightFor = 10 * time.Second
	// windChangeKts is how far the wind must have changed for the new one to
	// be kept.
	windChangeKts = 5.0
	// aimAgainDeg is a turn long enough that where it ends is worth aiming
	// from, rather than where it starts.
	aimAgainDeg = 10.0
)

// Wind is the air an arrival was last found flying through: where it is
// blowing to, in knots.
type Wind struct {
	EastKts  float64 `json:"eastKts"`
	NorthKts float64 `json:"northKts"`
}

// Straight is the heading an arrival has been on, and since when.
type Straight struct {
	HeadingDeg float64   `json:"headingDeg"`
	Since      time.Time `json:"since"`
}

// windNoted updates either mark. Nil leaves that one alone.
type windNoted struct {
	Straight *Straight `json:"straight,omitempty"`
	Wind     *Wind     `json:"wind,omitempty"`
}

// noteWind keeps the wind an identified arrival is flying through.
func noteWind(rec *recorder, state State, input contract.Input) {
	ownship := input.World.Ownship
	if !ownship.GroundTrackKnown || ownship.IndicatedAirspeedKts <= 0 || ownship.OnGround {
		return
	}
	if state.Straight == nil || math.Abs(angleBetween(ownship.HeadingDeg, state.Straight.HeadingDeg)) > straightDeg {
		rec.Add(eventWindNoted, windNoted{Straight: &Straight{HeadingDeg: ownship.HeadingDeg, Since: input.Since()}})
		return
	}
	if input.Since().Sub(state.Straight.Since) < straightFor {
		return
	}
	// Clear the reported wind so that air derives it from the radar track.
	ownship.Cockpit = nil
	_, east, north := air(ownship)
	if state.Wind != nil && math.Hypot(east-state.Wind.EastKts, north-state.Wind.NorthKts) < windChangeKts {
		return
	}
	rec.Add(eventWindNoted, windNoted{Wind: &Wind{EastKts: east, NorthKts: north}})
}

// inWind is the aircraft with the wind this position last derived for it,
// where the aircraft reports none of its own. A reported wind of zero counts
// as none, because clients may send zero when they do not know it.
func inWind(ownship contract.AircraftState, wind *Wind) contract.AircraftState {
	if wind == nil {
		return ownship
	}
	cockpit := contract.Cockpit{}
	if ownship.Cockpit != nil {
		cockpit = *ownship.Cockpit
	}
	if cockpit.WindSpeedKts != nil && *cockpit.WindSpeedKts > 0 && cockpit.WindDirectionDeg != nil {
		return ownship
	}
	speed := math.Hypot(wind.EastKts, wind.NorthKts)
	from := math.Mod(math.Atan2(-wind.EastKts, -wind.NorthKts)*180/math.Pi+360, 360)
	cockpit.WindSpeedKts, cockpit.WindDirectionDeg = &speed, &from
	ownship.Cockpit = &cockpit
	return ownship
}

// air is how fast an aircraft is flying through the air and where the wind is
// carrying it, in knots. With no wind reported it is derived from the radar's
// track, and with no track there is none.
func air(ownship contract.AircraftState) (speedKts, eastKts, northKts float64) {
	ground := ownship.GroundspeedKts
	if ground <= 0 {
		return slowestVectoredKts, 0, 0
	}
	speedKts = trueAirspeed(ownship)
	if c := ownship.Cockpit; c != nil && c.WindDirectionDeg != nil && c.WindSpeedKts != nil && *c.WindSpeedKts > 0 {
		from := *c.WindDirectionDeg * math.Pi / 180
		return speedKts, -*c.WindSpeedKts * math.Sin(from), -*c.WindSpeedKts * math.Cos(from)
	}
	if !ownship.GroundTrackKnown {
		return ground, 0, 0
	}
	track, heading := ownship.GroundTrackDeg*math.Pi/180, ownship.HeadingDeg*math.Pi/180
	return speedKts, ground*math.Sin(track) - speedKts*math.Sin(heading),
		ground*math.Cos(track) - speedKts*math.Cos(heading)
}

// windOn is the wind an aircraft is in.
func windOn(ownship contract.AircraftState) *Wind {
	_, east, north := air(ownship)
	return &Wind{EastKts: east, NorthKts: north}
}

// trueAirspeed is the aircraft's speed through the air, from its indicated
// airspeed and the standard atmosphere at its altitude. Its groundspeed stands
// in where it reports no airspeed, or reports the groundspeed as one, as the
// aircraft this console flies do.
func trueAirspeed(ownship contract.AircraftState) float64 {
	indicated := ownship.IndicatedAirspeedKts
	if indicated <= 0 || math.Abs(indicated-ownship.GroundspeedKts) < 0.1 {
		return ownship.GroundspeedKts
	}
	density := math.Pow(1-6.8756e-6*math.Max(ownship.AltitudeFtMSL, 0), 4.2559)
	return indicated / math.Sqrt(density)
}

// makingGood is the true heading that flies a true track in the wind the
// aircraft is in.
func makingGood(ownship contract.AircraftState, trackDeg float64) float64 {
	speed, east, north := air(ownship)
	track := trackDeg * math.Pi / 180
	// How fast the wind carries it to the right of the track.
	right := east*math.Cos(track) - north*math.Sin(track)
	crab := math.Asin(math.Max(-1, math.Min(1, right/speed))) * 180 / math.Pi
	return math.Mod(trackDeg-crab+720, 360)
}
