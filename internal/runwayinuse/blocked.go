package runwayinuse

import (
	"context"
	"math"
	"reflect"
	"slices"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/surveillance"
)

// A runway with an aircraft stopped on it is given to no new arrival.
//
// On 25 December at O'Hare UAL2465 landed on 27C, stopped behind another aircraft
// with its tail on the runway, and stayed there for the last 85 minutes of the
// flight. The field went on giving 27C to arrivals, Tower sent 28 approaches
// around for it, and nobody else landed there.
//
// What counts is what is seen: an aircraft that has been at speed on the runway,
// so it landed there or gave up its take-off, and has since stood still on it for
// blockedAfter without leaving. One lined up and waiting, or crossing, was never
// at speed on it, and one rolling out or slow to leave does not stand that long.
// Movement does not end it. Leaving the runway does.
//
// Arrivals already turned in to the runway keep it, and Tower sends them around if
// it is still blocked when they get there. The others are given another runway the
// field's flow lands on, and keep that one once the first is clear, so nobody is
// moved twice. Where the flow lands on no other, nothing changes.

const (
	// blockedAfter is how long an aircraft stands on a runway before the runway is
	// blocked. The longest anybody stood on one after landing and then left it, in
	// some thirty recorded flights, was 40 seconds.
	blockedAfter = 3 * time.Minute
	// lookEvery is how often a field's runways are looked at.
	lookEvery = 10 * time.Second
	// pictureFor is how old a traffic picture may be and still say who is on a
	// runway now.
	pictureFor = 30 * time.Second
	// atSpeedKts is faster than anybody taxis, and slow enough that a landing is
	// seen above it more than once.
	atSpeedKts = 60
	// besideM is how far off the edge of the pavement an aircraft is still on the
	// runway, its reported position being one point of it. Tower measures a stopped
	// aircraft the same way.
	besideM = 20.0
	// commonHalfWidthM is half the width of a runway that does not say.
	commonHalfWidthM = 22.5
)

// Turned in to a runway: on the approach side of its threshold, near its line, and
// heading for it or across to it. It holds everybody Approach would count as turned
// in, because an aircraft on a final must not be taken for one bound elsewhere.
const (
	turnedInNM       = 25.0
	turnedInAcrossNM = 5.0
	turnedInDeg      = 120.0
	metersPerNM      = 1852.0
)

// Pictures is the traffic around each field.
type Pictures interface {
	Picture(ctx context.Context, area string) (surveillance.Picture, bool, error)
}

// Pavement is what has been seen on a field's runways. It is part of the field's
// Decision, so every console reads one answer.
type Pavement struct {
	LookedAt time.Time `json:"looked_at,omitzero"`
	Rolled   []Rolled  `json:"rolled,omitempty"`
	Blocked  []Blocked `json:"blocked,omitempty"`
}

// Rolled is an aircraft that has been at speed on a runway and has not left it.
type Rolled struct {
	FlightID string `json:"flight_id"`
	Runway   string `json:"runway"`
	// Stopped is since when it has stood still; zero while it moves.
	Stopped time.Time `json:"stopped,omitzero"`
}

// Blocked is a runway an aircraft has stopped on, and which arrivals it changes
// nothing for.
type Blocked struct {
	// Runway is the whole pavement (contract.PavementName).
	Runway   string    `json:"runway"`
	FlightID string    `json:"flight_id"`
	Since    time.Time `json:"since"`
	// Bound are the aircraft turned in to it when it was blocked. Each is still
	// given it until it has gone past the threshold or been turned away.
	Bound []string `json:"bound,omitempty"`
	// Cleared is when the runway was clear again, and Moved the aircraft then in
	// the air that keep the runway they were given instead.
	Cleared time.Time `json:"cleared,omitzero"`
	Moved   []string  `json:"moved,omitempty"`
}

// avoids is whether this arrival is given another runway than the named pavement.
func (p *Pavement) avoids(runway, flightID string) bool {
	for _, blocked := range p.Blocked {
		if blocked.Runway != runway {
			continue
		}
		if blocked.Cleared.IsZero() {
			return !slices.Contains(blocked.Bound, flightID)
		}
		return slices.Contains(blocked.Moved, flightID)
	}
	return false
}

// seen is the pavement after a look at the traffic. landing is the ends the field's
// flow lands on.
func (p *Pavement) seen(airport *navdata.Airport, landing []string, tracks []surveillance.Track, now time.Time) Pavement {
	next := Pavement{LookedAt: now, Rolled: p.rolled(airport, tracks, now)}
	byFlight := map[string]surveillance.Track{}
	for _, track := range tracks {
		byFlight[track.FlightID] = track
	}
	for _, blocked := range p.Blocked {
		if blocked.Cleared.IsZero() {
			ends := endsLanded(airport, landing, blocked.Runway)
			blocked.Bound = kept(blocked.Bound, func(flightID string) bool {
				track, there := byFlight[flightID]
				return !there || turnedIn(airport, ends, track)
			})
			if slices.ContainsFunc(next.Rolled, func(r Rolled) bool { return r.Runway == blocked.Runway }) {
				next.Blocked = append(next.Blocked, blocked)
				continue
			}
			blocked.Cleared = now
			if len(ends) > 0 {
				for _, track := range tracks {
					if track.FlightID != "" && !slices.Contains(blocked.Bound, track.FlightID) {
						blocked.Moved = append(blocked.Moved, track.FlightID)
					}
				}
			}
			blocked.Bound = nil
		}
		blocked.Moved = kept(blocked.Moved, func(flightID string) bool {
			track, there := byFlight[flightID]
			return there && !track.OnGround
		})
		if len(blocked.Moved) > 0 {
			next.Blocked = append(next.Blocked, blocked)
		}
	}
	for _, rolled := range next.Rolled {
		if rolled.Stopped.IsZero() || now.Sub(rolled.Stopped) < blockedAfter || quiet(byFlight[rolled.FlightID], now) {
			continue
		}
		at := slices.IndexFunc(next.Blocked, func(b Blocked) bool { return b.Runway == rolled.Runway })
		var moved []string
		if at >= 0 {
			if next.Blocked[at].Cleared.IsZero() {
				continue
			}
			moved = next.Blocked[at].Moved
			next.Blocked = slices.Delete(next.Blocked, at, at+1)
		}
		blocked := Blocked{Runway: rolled.Runway, FlightID: rolled.FlightID, Since: rolled.Stopped}
		ends := endsLanded(airport, landing, rolled.Runway)
		for _, track := range tracks {
			if track.FlightID != "" && !slices.Contains(moved, track.FlightID) && turnedIn(airport, ends, track) {
				blocked.Bound = append(blocked.Bound, track.FlightID)
			}
		}
		next.Blocked = append(next.Blocked, blocked)
	}
	return next
}

// rolled is the aircraft on the runways that have been at speed there. One that has
// stopped reporting is where it was, and nobody can say whether it has moved.
func (p *Pavement) rolled(airport *navdata.Airport, tracks []surveillance.Track, now time.Time) []Rolled {
	var out []Rolled
	for _, track := range tracks {
		if !track.OnGround || track.FlightID == "" {
			continue
		}
		for _, runway := range airport.Surface.Runways {
			if !onPavement(&runway, track) {
				continue
			}
			on := Rolled{FlightID: track.FlightID, Runway: contract.PavementName(runway.Name())}
			at := slices.IndexFunc(p.Rolled, func(r Rolled) bool { return r.FlightID == on.FlightID && r.Runway == on.Runway })
			switch {
			case at >= 0:
				on = p.Rolled[at]
			case track.GroundspeedKts < atSpeedKts:
				continue
			}
			if !quiet(track, now) {
				if track.Motion != contract.MotionStopped {
					on.Stopped = time.Time{}
				} else if on.Stopped.IsZero() {
					on.Stopped = now
				}
			}
			out = append(out, on)
		}
	}
	return out
}

// quiet is an aircraft that has stopped reporting.
func quiet(track surveillance.Track, now time.Time) bool {
	return now.Sub(track.LastSeen) > surveillance.DefaultParticipantFreshness
}

func onPavement(runway *contract.Runway, track surveillance.Track) bool {
	half := runway.WidthFt * 0.3048 / 2
	if half <= 0 {
		half = commonHalfWidthM
	}
	meters, measured := runway.MetersFrom(contract.AircraftState{LatitudeDeg: track.LatitudeDeg, LongitudeDeg: track.LongitudeDeg})
	return measured && meters <= half+besideM
}

// endsLanded is the ends of one pavement the flow lands on.
func endsLanded(airport *navdata.Airport, landing []string, pavement string) []string {
	return kept(landing, func(end string) bool { return pavementOf(airport, end) == pavement })
}

// pavementOf is the whole runway an end belongs to.
func pavementOf(airport *navdata.Airport, end string) string {
	runway, found := airport.Surface.FindRunway(end)
	if !found {
		return ""
	}
	return contract.PavementName(runway.Name())
}

// turnedIn is whether an aircraft is on its way in to one of these ends.
func turnedIn(airport *navdata.Airport, ends []string, track surveillance.Track) bool {
	if track.OnGround {
		return false
	}
	for _, end := range ends {
		threshold, course, found := landing(airport, contract.NormalizeRunway(end))
		if !found || math.Abs(math.Mod(track.GroundTrackDeg-course+540, 360)-180) > turnedInDeg {
			continue
		}
		sin, cos := math.Sincos(course * math.Pi / 180)
		east, north := threshold.OffsetMeters(track.Position())
		out, across := -(east*sin+north*cos)/metersPerNM, (east*cos-north*sin)/metersPerNM
		if out >= 0 && out <= turnedInNM && math.Abs(across) <= turnedInAcrossNM {
			return true
		}
	}
	return false
}

func kept(from []string, keep func(string) bool) []string {
	var out []string
	for _, each := range from {
		if keep(each) {
			out = append(out, each)
		}
	}
	return out
}

// pavement is what is known of the field's runways, after a look at them where one
// is due. The console that records the look is the only one to make it, so a busy
// field's picture is read once in lookEvery however many ask.
//
// A look that cannot be made leaves what was known: the next is a few seconds away,
// and Tower still sends round whoever arrives at a blocked runway.
func (f *Fields) pavement(ctx context.Context, icao string, airport *navdata.Airport, decided Decision) Pavement {
	now := f.config.Now()
	if f.config.Pictures == nil || now.Sub(decided.Pavement.LookedAt) < lookEvery {
		return decided.Pavement
	}
	known, err := f.look(ctx, icao, airport, now)
	if err != nil {
		f.log.Warn("runways not looked at", "airport", icao, "error", err)
		return decided.Pavement
	}
	return known
}

func (f *Fields) look(ctx context.Context, icao string, airport *navdata.Airport, now time.Time) (Pavement, error) {
	current, revision, held, err := f.decisions.Decided(ctx, icao)
	if err != nil || !held || now.Sub(current.Pavement.LookedAt) < lookEvery {
		return current.Pavement, err
	}
	current.Pavement.LookedAt = now
	if mine, err := f.decisions.Decide(ctx, icao, revision, current); err != nil || !mine {
		return current.Pavement, err
	}
	picture, found, err := f.config.Pictures.Picture(ctx, surveillance.Cell(airport.LatitudeDeg, airport.LongitudeDeg))
	if err != nil || !found || now.Sub(picture.ObservedAt) > pictureFor {
		return current.Pavement, err
	}
	// Read again: a new observation may have been weighed meanwhile.
	current, revision, held, err = f.decisions.Decided(ctx, icao)
	if err != nil || !held {
		return current.Pavement, err
	}
	before := current.Pavement
	next := before.seen(airport, landedOn(airport, current.Flow), picture.Tracks, now)
	next.LookedAt = before.LookedAt
	if reflect.DeepEqual(before, next) {
		return before, nil
	}
	current.Pavement = next
	if recorded, err := f.decisions.Decide(ctx, icao, revision, current); err != nil || !recorded {
		return before, err
	}
	f.report(icao, before, next)
	return next, nil
}

// report logs each runway newly blocked or cleared.
func (f *Fields) report(icao string, before, after Pavement) {
	standing := func(p Pavement, runway string) bool {
		return slices.ContainsFunc(p.Blocked, func(b Blocked) bool { return b.Runway == runway && b.Cleared.IsZero() })
	}
	for _, blocked := range after.Blocked {
		if blocked.Cleared.IsZero() && !standing(before, blocked.Runway) {
			f.log.Warn("runway blocked: new arrivals get another where there is one", "airport", icao,
				"runway", blocked.Runway, "flight_id", blocked.FlightID, "stopped_at", blocked.Since, "still_bound", len(blocked.Bound))
		}
	}
	for _, blocked := range before.Blocked {
		if blocked.Cleared.IsZero() && !standing(after, blocked.Runway) {
			f.log.Info("runway clear again", "airport", icao, "runway", blocked.Runway, "blocked_since", blocked.Since)
		}
	}
}
