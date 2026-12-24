package approach

import (
	"context"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// An aircraft passing through.
//
// A terminal position's sky is crossed by aircraft that are not landing at its
// field: departures climbing out of a neighbour, overflights under the centre.
// They are worked the way a departure position works its own departures (FAA JO
// 7110.65 5-4-5): identified, called traffic, kept separated, and handed to
// whoever owns the sky they are flying into. They are never sequenced. Out of
// Incheon on 1 November AC21, climbing southwest for Chengdu, was handed by
// Seoul Departure to Osan Approach, whose published airspace runs from the
// ground to 14,500 feet out over the Yellow Sea. Osan answered "expect ILS
// runway zero niner left approach" (A34).

// eventPassingThrough is this position learning the aircraft is not its arrival.
const eventPassingThrough = "approach.passing_through"

// departureHandoff is the kind a departure position hands an aircraft on with.
// Departure hands on nothing but departures.
const departureHandoff = "departure.handoff"

// satelliteNM is how far from this position's field a destination may be and
// still be an arrival this position works: a satellite under the terminal area
// rather than somewhere the aircraft is going past on the way to.
const satelliteNM = 40

// handOnwardLead is how far ahead an aircraft passing through is looked for in
// the next controller's sky, so it is handed over before it gets there rather
// than once it is inside.
const handOnwardLead = time.Minute

type passingThrough struct {
	Facility    string `json:"facility"`
	Destination string `json:"destination,omitempty"`
	Reason      string `json:"reason"`
}

// passing reports that this record says the aircraft is going past this field.
func passing(state State, facility string) bool {
	return state.Transit != "" && strings.EqualFold(state.Transit, facility)
}

// landsElsewhere reports that the aircraft is going somewhere this position
// does not work: not its field, and not a satellite under it.
//
// The strip first, because it is the clearance the aircraft is flying and the
// record every position after Delivery works from; then the plan the pilot
// filed. A local VFR strip goes nowhere and is nobody's transit.
func (m *Module) landsElsewhere(ctx context.Context, input contract.Input, field contract.Airport) (string, string, bool) {
	destination, source := "", ""
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found {
			if !strip.IFR && strip.VFR == "local" {
				return "", "", false
			}
			destination, source = strip.DestinationICAO, "strip"
		}
	}
	if strings.TrimSpace(destination) == "" && m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			destination, source = plan.Destination, "flight_plan"
		}
	}
	destination = strings.ToUpper(strings.TrimSpace(destination))
	if destination == "" || strings.EqualFold(destination, field.ICAO) {
		return "", "", false
	}
	if m.airports != nil {
		fieldPosition := field.Position()
		if there, known, err := m.airports.Airport(ctx, destination); err == nil && known {
			if position := there.Position(); position.Usable() && fieldPosition.Usable() &&
				fieldPosition.DistanceNM(position) <= satelliteNM {
				return "", "", false
			}
		}
	}
	return destination, source, true
}

// handOnward hands an aircraft passing through to whoever owns the sky it is
// in or about to be in: one minute ahead along its track, and the level above
// it while it still has a climb to make.
func (m *Module) handOnward(ctx context.Context, rec *recorder, state State, input contract.Input) (contract.Outcome, bool, error) {
	if state.HandedTo != "" || m.airspace == nil {
		return contract.Outcome{}, false, nil
	}
	if outcome, handed, err := m.toDestinationApproach(ctx, rec, state, input); handed || err != nil {
		return outcome, handed, err
	}
	next, found := m.onward(ctx, input)
	if !found {
		return contract.Outcome{}, false, nil
	}
	words := contactWords(input.Flight.Callsign, literal(stationWords(next)), next.FrequencyHz, m.standard(ctx, input))
	if outcome, handled, proceed, err := m.offerFirst(rec, state, input, next, words); !proceed {
		return outcome, handled, err
	}
	outcome, err := m.transferOnward(ctx, rec, input, next, words)
	return outcome, true, err
}

// transferOnward is the handoff of an aircraft passing through: the record,
// the coordination that tells the next position it is theirs, and "contact".
func (m *Module) transferOnward(ctx context.Context, rec *recorder, input contract.Input, next contract.StationView, words contract.Words) (contract.Outcome, error) {
	rec.Add(eventHandedOff, handedOff{To: next.Role, FrequencyHz: next.FrequencyHz})
	rec.coordinate(coordinationHandoff, next.Role, next.ID, handoff{
		Callsign: input.Flight.Callsign, AltitudeFt: int(m.assignedLevel(ctx, input)),
	})
	return rec.instruct(input, contract.CategoryInstruction, words,
		contract.ContactElements(next.ID, next.FrequencyHz, input.Station.FrequencyHz))
}

// onward is who an aircraft passing through would be handed to now: whoever
// owns the sky it is in or about to be in. It is also the question an offer
// made to this position is answered with (handoff_offer.go).
func (m *Module) onward(ctx context.Context, input contract.Input) (contract.StationView, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if !ownshipPosition.Usable() {
		return contract.StationView{}, false
	}
	type probe struct{ latitude, longitude, altitude float64 }
	probes := []probe{{ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL}}
	if ownship.GroundspeedKts > 0 {
		there := ownship.Ahead(handOnwardLead)
		probes = append(probes, probe{there.LatitudeDeg, there.LongitudeDeg, ownship.AltitudeFtMSL})
	}
	if wanted := max(m.assignedLevel(ctx, input), m.wantedLevel(ctx, input)); wanted > ownship.AltitudeFtMSL+levelStepFt {
		probes = append(probes, probe{ownship.LatitudeDeg, ownship.LongitudeDeg, ownship.AltitudeFtMSL + levelStepFt})
	}
	for _, at := range probes {
		if m.ownSkyAt(ctx, input, at.latitude, at.longitude, at.altitude) {
			// Still this position's sky there, whoever else's volume overlaps
			// it (FAA JO 7110.65 2-1-14, 5-4-5).
			continue
		}
		next, found, err := m.airspace.Controller(ctx, at.latitude, at.longitude, at.altitude)
		if err != nil || !found || next.FrequencyHz == 0 || next.ID == input.Station.ID ||
			strings.EqualFold(next.Facility, input.Station.Facility) {
			continue
		}
		switch next.Role {
		case contract.RoleTower, contract.RoleGround, contract.RoleDelivery:
			// A field's surface area under the aircraft is not where it is
			// going.
			continue
		}
		return next, true
	}
	return contract.StationView{}, false
}

// wantedLevel is the level an aircraft passing through has further to climb
// to: the cruise on its strip or its filed plan, and the level set in its
// altitude window. This position gives a transit no climb, so an aircraft
// that wants to go higher than its sky is the next controller's to climb.
// Out of Seville on 30 November MML101, cleared to flight level two four zero
// and filed for three five zero, levelled a hundred feet under the top of the
// Seville TMA and stayed there: the level above was looked at only when this
// position had assigned it, and nobody had.
func (m *Module) wantedLevel(ctx context.Context, input contract.Input) float64 {
	wanted := 0.0
	if m.strips != nil {
		if strip, found, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && found {
			wanted = max(wanted, float64(strip.CruiseAltitudeFt), float64(strip.AltitudeFt))
		}
	}
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			wanted = max(wanted, plan.CruiseAltitudeFt)
		}
	}
	if cockpit := input.World.Ownship.Cockpit; cockpit != nil && cockpit.SelectedAltitudeFt != nil {
		wanted = max(wanted, *cockpit.SelectedAltitudeFt)
	}
	return wanted
}

// levelStepFt is one thousand feet, the step a climb is looked ahead by.
const levelStepFt = 1000

// assignedLevel is the level standing for this flight, whoever gave it.
func (m *Module) assignedLevel(ctx context.Context, input contract.Input) float64 {
	if m.levels == nil {
		return 0
	}
	assignment, found, err := m.levels.Assigned(ctx, input.Flight.ID)
	if err != nil || !found {
		return 0
	}
	return float64(assignment.AltitudeFt)
}

// stationWords is the name a position is called on the radio: its published
// name, with the role added when the name does not already say it.
func stationWords(station contract.StationView) string {
	role := ""
	switch station.Role {
	case contract.RoleCenter:
		role = "Center"
	case contract.RoleOceanic:
		role = "Oceanic"
	case contract.RoleApproach:
		role = "Approach"
	case contract.RoleDeparture:
		role = "Departure"
	}
	var words []string
	named := false
	for word := range strings.FieldsSeq(strings.ToLower(station.Name)) {
		switch word {
		case "center", "centre", "control", "approach", "departure", "radar", "oceanic", "terminal":
			named = true
		}
		words = append(words, strings.ToUpper(word[:1])+word[1:])
	}
	if !named && role != "" {
		words = append(words, role)
	}
	if len(words) == 0 {
		return "Center"
	}
	return strings.Join(words, " ")
}

// ownSkyAt reports that some volume containing a point is this position's own:
// this position, a position of its own facility, or one another field files
// under this position's channel — the same controller listed twice.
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
		if station.Role != contract.RoleApproach && station.Role != contract.RoleDeparture {
			continue
		}
		if strings.EqualFold(station.Facility, input.Station.Facility) || m.publishesMyChannel(ctx, station, input.Station) {
			return true
		}
	}
	return false
}

// publishesMyChannel reports that the field a volume is filed under publishes
// this position's own frequency for a terminal position.
func (m *Module) publishesMyChannel(ctx context.Context, there, station contract.StationView) bool {
	return contract.PublishesChannel(ctx, m.stations, there.Facility, station.FrequencyHz, contract.RoleDeparture, contract.RoleApproach)
}
