package departure

import (
	"context"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// worksTheTerminalArea reports a point this position may work an aircraft at:
// its own airspace, or its own airport's terminal area.
//
// The second half is not a convenience. A TRACON is one volume worked by
// approach and departure control together, and atc.dat types it as approach, so
// the boundary over a departing aircraft is very often published under the
// other role. A departure climbing inside the terminal area it was just handed
// into has not left anybody's airspace.
//
// But it is this airport's terminal area, and nobody else's. This used to count
// any approach or departure volume as its own, on the reasoning that which
// airport a volume is filed under is a fact about the file: Ottawa's terminal
// area was once filed under CYND across the river. Out of Haneda that made the
// volume X-Plane files under Narita, and then Yokota's, Tokyo Departure's own,
// all the way to 24,000 feet: no handoff, and climbs given in other
// controllers' sky (P44). A different airport's approach is a different
// controller with its own name and frequencies, however alike the two are.
//
// So the question is asked about this airport rather than about whoever owns
// the point: is it inside a terminal volume this field publishes? That is
// what keeps Pearson's sky Pearson's when Toronto's Class C is filed under
// Billy Bishop too and Billy Bishop's copy is the smallest owner there. Ottawa's
// volume is now filed under CYOW itself.
func (m *Module) worksTheTerminalArea(ctx context.Context, input contract.Input, there contract.StationView,
	latitude, longitude, altitudeFt float64) bool {
	station := input.Station
	if there.ID != "" && there.ID == station.ID {
		return true
	}
	switch there.Role {
	case contract.RoleDeparture, contract.RoleApproach:
	default:
		return false
	}
	if m.terminal == nil {
		return strings.EqualFold(there.Facility, station.Facility) || m.publishesMyChannel(ctx, there, station)
	}
	inside, err := m.terminal.InTerminalArea(ctx, station.Facility, latitude, longitude, altitudeFt)
	if err != nil {
		// A boundary that cannot be read is no reason to hand an aircraft to
		// somebody, nor to refuse it a climb.
		return true
	}
	return inside || m.publishesMyChannel(ctx, there, station)
}

// publishesMyChannel reports a terminal volume filed under another airport
// whose positions include the one this position is: the same controller,
// listed by both fields.
//
// A controller is its name and its frequency, not the airport a file put its
// sky under. Out of Incheon on 125.15, Seoul Departure handed AC21 to "Seoul
// Approach one one niner point zero five" at ten thousand feet and fourteen
// miles: the volume overhead is filed under Gimpo, and Gimpo's approach then
// told a departure to expect the ILS 14L (P45). Incheon and Gimpo publish the
// same Seoul Approach and Seoul Departure channels, 125.15 among them — one
// terminal control unit working both fields — so that sky was this position's
// own. A field that does not publish this position's channel is somebody
// else's, as P44 found at Haneda.
func (m *Module) publishesMyChannel(ctx context.Context, there, station contract.StationView) bool {
	return contract.PublishesChannel(ctx, m.stations, there.Facility, station.FrequencyHz, contract.RoleDeparture, contract.RoleApproach)
}

// beyondMyAirspace reports whether an altitude is in somebody else's airspace,
// and who they are when the boundary names them.
//
// The question is whether the level belongs to this position, and it used to be
// asked as whether the level is somewhere other than where the aircraft is
// right now. Those are different questions, and the second one refuses the
// first climb of every departure at every field: a tower's surface area
// contains an aircraft climbing out of it, so at check-in the volume the
// aircraft is in is the tower's — the position that handed it over seconds ago
// — and any level above the zone is therefore "somewhere else". The aircraft
// this was found on had been cleared to a level, was radar identified, and
// could not be given one foot of it.
//
// It went unseen because the acceptance boundary had no tower in it. The
// fixture drew a terminal area and a centre and nothing underneath, so a
// departure checking in below three thousand feet was already inside the
// terminal controller's volume in the test and never is in the air.
//
// So it asks about the level and the station, and the aircraft's present
// position does not enter into it. Which is also the answer to the aircraft
// climbing through the boundary: the level it asks for is inside this
// controller's airspace or it is not, wherever the aeroplane happens to be
// while it asks.
//
// With no airspace data at all it answers no: a console that cannot see a
// boundary has no basis to refuse a climb, and refusing every one of them would
// leave every aircraft at the altitude it checked in with.
func (m *Module) beyondMyAirspace(ctx context.Context, input contract.Input, altitudeFt int) (string, bool) {
	if m.airspace == nil {
		return "", false
	}
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return "", false
	}
	there, found, err := m.airspace.Controller(ctx,
		ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
	if err != nil || !found {
		return "", false
	}
	if m.worksTheTerminalArea(ctx, input, there, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt)) {
		return "", false
	}
	return spokenPosition(there), true
}

// assignableCeiling is the highest level this position may send the aircraft
// to, or zero when there is none to give.
//
// The airspace port answers who owns one point in the sky, so the top of a
// volume is found by asking about a column of them: step up a thousand feet at
// a time from just above the aircraft, and the last level this position still
// works is as high as it may clear anybody. It is asked over the aircraft's own
// position because that is the only column there is to ask about, and a
// departure climbing out of the zone is in it.
//
// Three things bound the walk. It starts above the aircraft, so what comes back
// is a climb rather than a level it is already at. It stops at the level the
// clearance already assigned, because nothing above that is this controller's
// business. And it stops after a fixed number of steps, so a dataset with no
// boundary over the field costs a bounded scan rather than a walk to the top of
// the atmosphere.
func (m *Module) assignableCeiling(ctx context.Context, input contract.Input, cleared int) int {
	if m.airspace == nil || cleared <= 0 {
		return 0
	}
	ownshipPosition := input.World.Ownship.Position()
	if !ownshipPosition.Usable() {
		return 0
	}
	highest := 0
	level := (int(input.World.Ownship.AltitudeFtMSL)/levelStepFt + 1) * levelStepFt
	for probe := 0; probe < maxCeilingProbes && level < cleared; probe++ {
		switch {
		case m.worksThisLevel(ctx, input, level):
			highest = level
		case highest > 0:
			// Out the top of the volume this position works. Everything above
			// belongs to whoever owns the sky there, and the walk is done.
			return highest
		}
		level += levelStepFt
	}
	return highest
}

// worksThisLevel reports whether this position positively works the sky at a
// level over the aircraft.
//
// Positively, and not "nobody said otherwise". beyondMyAirspace grants a climb
// where the dataset has no boundary at all, because a console that cannot see
// one has no basis for refusing what a pilot asked for. This is the other
// question — how high may this controller send somebody of its own accord — and
// an unpublished level is not an answer to it.
func (m *Module) worksThisLevel(ctx context.Context, input contract.Input, altitudeFt int) bool {
	ownship := input.World.Ownship
	there, found, err := m.airspace.Controller(ctx, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
	if err != nil || !found {
		return false
	}
	return m.worksTheTerminalArea(ctx, input, there, ownship.LatitudeDeg, ownship.LongitudeDeg, float64(altitudeFt))
}

// ownSkyAt reports that some volume containing a point is this position's own:
// filed under its airport, or under another airport publishing its channel.
func (m *Module) ownSkyAt(ctx context.Context, input contract.Input, latitude, longitude, altitudeFt float64) bool {
	if m.covering == nil {
		return false
	}
	covering, err := m.covering.Covering(ctx, latitude, longitude, altitudeFt)
	if err != nil {
		return false
	}
	for _, station := range covering {
		if station.ID == input.Station.ID {
			return true
		}
		switch station.Role {
		case contract.RoleDeparture, contract.RoleApproach:
			if strings.EqualFold(station.Facility, input.Station.Facility) ||
				m.publishesMyChannel(ctx, station, input.Station) {
				return true
			}
		}
	}
	return false
}
