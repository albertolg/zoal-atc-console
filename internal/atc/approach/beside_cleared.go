package approach

import (
	"context"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The arrivals already cleared to a runway, whichever position cleared them.
//
// Another arrival's track does not say that it has been cleared, and one that has not
// turned in yet looks like one still waiting. So each position writes the clearances it
// has standing in the field's landing order, and none turns an arrival in beside one.

const (
	// clearedStands is how long a line stands after it was last written. Past the
	// handoff to Tower nobody writes it, and it has to last until the landing. One left
	// behind holds nobody: an aircraft on the ground, over the runway or gone is not
	// asked about, and one back with Approach has its line put right.
	clearedStands = 10 * time.Minute
	// clearedRenewed is how old a line is written again.
	clearedRenewed = 30 * time.Second
	// landingTries is how often a line is written against others writing. After that the
	// next report writes it.
	landingTries = 3
)

// besideCleared reports another arrival already cleared for the approach to this
// runway with less than finalGapNM between the two of them to go, whichever way it is
// flying. The one cleared waits for nobody, so two cannot be left waiting for each
// other.
func (m *Module) besideCleared(ctx context.Context, input contract.Input, f final) bool {
	if m.landing == nil {
		return false
	}
	places, _, err := m.landing.Landing(ctx, input.Station.Facility)
	return err == nil && clearedBeside(places, input, f)
}

// clearedForApproach reports another arrival with an approach clearance standing at this
// field, to any runway.
func (m *Module) clearedForApproach(ctx context.Context, input contract.Input, flightID string) bool {
	if m.landing == nil {
		return false
	}
	places, _, err := m.landing.Landing(ctx, input.Station.Facility)
	return err == nil && slices.ContainsFunc(places, func(place contract.LandingPlace) bool {
		return place.FlightID == flightID && place.Cleared && place.Until.After(input.Since())
	})
}

func clearedBeside(places []contract.LandingPlace, input contract.Input, f final) bool {
	cleared := map[string]bool{}
	for _, place := range places {
		if place.Cleared && place.FlightID != input.Flight.ID && place.Until.After(input.Since()) &&
			contract.NormalizeRunway(place.Runway) == contract.NormalizeRunway(f.runway) {
			cleared[place.FlightID] = true
		}
	}
	if len(cleared) == 0 {
		return false
	}
	for _, track := range input.World.Tracks {
		if track.OnGround || !cleared[track.FlightID] {
			continue
		}
		if out, _ := f.position(track.LatitudeDeg, track.LongitudeDeg); out > 0 &&
			(f.asFarToGo(input.World.Ownship, trackState(track)) || f.asFarOnceTurned(input.World.Ownship, track)) {
			return true
		}
	}
	return false
}

// asFarToGo reports this arrival and one cleared with less than finalGapNM between what
// each has to fly. One further out than the final may be joined is turning in from there or
// goes round by a downwind, and its track does not say which: as near by any count is near.
func (f *final) asFarToGo(own, cleared contract.AircraftState) bool {
	return math.Abs(f.ownMiles(own)-f.ownMiles(cleared)) < finalGapNM ||
		math.Abs(f.turnedInMiles(own)-f.turnedInMiles(cleared)) < finalGapNM ||
		math.Abs(f.turnedInMiles(own)-f.clearedMiles(cleared)) < finalGapNM
}

// clearedMiles is how far one cleared has to fly. Where the final may be joined it is
// turning in, whichever way it still points: a turn from a downwind takes a minute, and
// for the first half of it the aircraft flies away from the field.
func (f *final) clearedMiles(cleared contract.AircraftState) float64 {
	out, left := f.position(cleared.LatitudeDeg, cleared.LongitudeDeg)
	if out >= interceptMinNM && out <= interceptMaxNM && math.Abs(left) <= interceptLateralNM {
		return milesIn(out, left)
	}
	return f.turnedInMiles(cleared)
}

// asFarOnceTurned reports a turn onto final now that would roll out with less than
// finalGapNM between this arrival and one cleared. A turn from a downwind takes up to a
// minute and brings an arrival hardly nearer the runway, while the one cleared flies three
// miles. Each is taken onto its intercept from where it is and on down the final.
func (f *final) asFarOnceTurned(own contract.AircraftState, cleared contract.Track) bool {
	other := trackState(cleared)
	other.GroundspeedKts, other.GroundTrackDeg, other.GroundTrackKnown = cleared.GroundspeedKts, cleared.GroundTrackDeg, true
	if _, left := f.position(other.LatitudeDeg, other.LongitudeDeg); math.Abs(left) > interceptLateralNM ||
		own.GroundspeedKts <= 0 || other.GroundspeedKts <= 0 {
		return false
	}
	ownMiles, ownSeconds := f.onceTurned(own)
	miles, seconds := f.onceTurned(other)
	miles -= other.GroundspeedKts * (ownSeconds - seconds) / 3600
	return math.Abs(miles-ownMiles) < finalGapNM
}

// onceTurned is how far an aircraft given the intercept now has to fly once it is on it, and
// in how many seconds that is.
func (f *final) onceTurned(aircraft contract.AircraftState) (miles, seconds float64) {
	turn := math.Abs(angleBetween(f.interceptHeading(aircraft), aircraft.HeadingDeg)) * math.Pi / 180
	return milesIn(f.rolledOut(aircraft)), turnLeadSeconds + turn/f.turnFrom(aircraft).rate
}

// recordLanding keeps this arrival's line in the landing order as the outcome leaves
// it. The line is written before the words are said.
//
// Two positions can decide on turns at one moment, each before the other's line is
// there. The second to write is refused, and looks again: where the first is beside it,
// a turn decided from a report is not given, and the next report decides.
func (m *Module) recordLanding(ctx context.Context, state State, input contract.Input, outcome contract.Outcome) contract.Outcome {
	if m.landing == nil || !input.OnFrequency() || input.Flight.ID == "" {
		return outcome
	}
	turnedIn := false
	for _, event := range outcome.Events {
		if state.apply(event) != nil {
			return outcome
		}
		// The turn onto final has a heading in it. One already on the final is cleared
		// whoever is beside it.
		turnedIn = event.Kind == eventApproachCleared && state.Approach != nil && state.Approach.HeadingDeg != 0 || turnedIn
	}
	turnedIn = turnedIn && input.Kind == contract.InputWorldChanged && state.Emergency == nil
	for try := range landingTries {
		places, revision, err := m.landing.Landing(ctx, input.Station.Facility)
		if err != nil {
			return outcome
		}
		if try > 0 && turnedIn {
			if f, drawn := m.clearedFinal(ctx, state, input); drawn && clearedBeside(places, input, f) {
				withheld, _ := (&recorder{}).Silent("approach_turn_waits_for_one_just_cleared")
				return withheld
			}
		}
		next, changed := landingAfter(places, state, input)
		if !changed {
			return outcome
		}
		if won, err := m.landing.RecordLanding(ctx, input.Station.Facility, revision, next); won || err != nil {
			return outcome
		}
	}
	return outcome
}

// landingAfter is the order with this arrival's line as its state has it, and without
// the lines that have lapsed. The second return is false where nothing needs writing.
func landingAfter(places []contract.LandingPlace, state State, input contract.Input) ([]contract.LandingPlace, bool) {
	now := input.Since()
	own := slices.IndexFunc(places, func(place contract.LandingPlace) bool { return place.FlightID == input.Flight.ID })
	cleared := state.Approach != nil && strings.TrimSpace(state.Approach.Runway) != "" && !input.World.Ownship.OnGround
	if !cleared && own < 0 {
		return nil, false
	}
	if cleared && own >= 0 {
		if line := places[own]; line.Cleared && line.Runway == state.Approach.Runway &&
			line.StationID == input.Station.ID && now.Sub(line.At) < clearedRenewed {
			return nil, false
		}
	}
	next := slices.DeleteFunc(slices.Clone(places), func(place contract.LandingPlace) bool {
		return place.FlightID == input.Flight.ID || !place.Until.After(now)
	})
	if cleared {
		next = append(next, contract.LandingPlace{FlightID: input.Flight.ID, Runway: state.Approach.Runway,
			StationID: input.Station.ID, Cleared: true, At: now, Until: now.Add(clearedStands)})
	}
	return next, true
}
