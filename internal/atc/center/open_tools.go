package center

import (
	"context"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
)

// The open tier's tools, one per source of data rather than one per question
// (docs/architecture/lookups.md).
//
// Tools drawn around questions left every question nobody thought of with
// nothing to call: asked how long Boston's longest runway is, Center had eight
// tools and none could see a runway, though the airport diagrams that hold
// them are in the console. So each tool here is a source of data — an airport,
// the weather at a station, a place, the airspace, the aircraft, the traffic,
// the flight, this position's own record, the conversation, an operator — and
// returns the whole record, decoded, every field labelled, for the model to
// find its answer in and work out the rest: the longest of the runways, the
// time to a fix. The check on the sentence is unchanged, because every number
// it says still has to be one a tool returned.
//
// OpenReads says which port each tool reads, and a test holds every read-only
// port a controller is handed to appearing there: coverage by construction,
// rather than by somebody remembering.

// OpenReads is every port Center's open tier reads, and the tool that reads it.
func OpenReads() map[string]string {
	return map[string]string{
		"Airports": "airport", "Surfaces": "airport", "Field": "airport", "Stations": "airport",
		"Sectors": "airport", "ATIS": "airport",
		"Nearby":  "nearby_airports",
		"Weather": "weather",
		"Fixes":   "place", "Declination": "place",
		"Terrain":  "terrain",
		"Airspace": "airspace", "Jurisdictions": "airspace", "Terminal": "airspace",
		"Wake": "aircraft", "Sizes": "aircraft",
		"Plans": "flight", "Strips": "flight", "Levels": "flight",
		"Exchanges": "conversation",
		"Telephony": "operator",
	}
}

// tools are what the open tier may read for this flight.
func (m *Module) tools(ctx context.Context, state State, input contract.Input) []answer.Tool {
	icao := answer.Param{Name: "icao", Detail: "an airport's four-letter ICAO identifier"}
	tools := []answer.Tool{
		{Name: "airport", Params: []answer.Param{icao},
			Detail: "everything the console knows about an airport: name, city, country, elevation, transition altitude, " +
				"every runway with its length and width, the runway in use, every published ATC frequency, the ATIS, " +
				"the localizers and the minimum sector altitudes",
			Run: func(args map[string]string) (string, bool) { return m.airportRecord(ctx, input, args["icao"]) }},
		{Name: "procedures",
			Params: []answer.Param{icao, {Name: "kind", Values: []string{"departures", "arrivals", "approaches"},
				Detail: "SIDs, STARs or instrument approaches"},
				{Name: "ident", Detail: "one procedure's name for its fixes and altitudes, or \"all\" for the list"}},
			Detail: "an airport's published procedures: the list of one kind, or one procedure's runways, transitions, fixes and altitudes",
			Run: func(args map[string]string) (string, bool) {
				return m.proceduresRecord(ctx, args["icao"], args["kind"], args["ident"])
			}},
		{Name: "weather", Params: []answer.Param{{Name: "icao", Detail: "the reporting station's ICAO identifier"}},
			Detail: "the latest weather observation at a station, decoded: wind, visibility, cloud, temperature, dewpoint, altimeter",
			Run:    func(args map[string]string) (string, bool) { return m.weatherRecord(ctx, input, args["icao"]) }},
		{Name: "place", Params: []answer.Param{{Name: "ident", Detail: "an airport (ICAO) or a named fix, waypoint or navaid"}},
			Detail: "where a point is from the aircraft: distance, bearing true and magnetic, which side of it the aircraft is, " +
				"and how long at the present groundspeed",
			Run: func(args map[string]string) (string, bool) { return m.placeRecord(ctx, input, args["ident"]) }},
		{Name: "nearby_airports",
			Detail: "the ten airports nearest the aircraft, nearest first: identifier, name, distance and which way they are",
			Run:    func(map[string]string) (string, bool) { return m.nearbyRecord(ctx, input) }},
		{Name: "airspace",
			Detail: "which ATC facility owns the sky the aircraft is in and which one it will talk to next (who owns the sky ahead), every position whose airspace overlaps it, whether it is in the " +
				"destination's terminal area, and who owns the sky ten minutes ahead",
			Run: func(map[string]string) (string, bool) { return m.airspaceRecord(ctx, input) }},
		{Name: "aircraft",
			Detail: "what the radar display shows about the aircraft itself: altitude, groundspeed, track, indicated airspeed, " +
				"squawk, transponder mode, selected altitude and heading, altimeter setting, the wind and temperature where " +
				"it is flying, its type, wake category and wingspan",
			Run: func(map[string]string) (string, bool) { return m.aircraftRecord(ctx, input) }},
		{Name: "traffic",
			Detail: "every other aircraft on radar within 40 NM: callsign, type, wake category, distance, direction, level " +
				"relative to the aircraft, groundspeed and track",
			Run: func(map[string]string) (string, bool) { return m.trafficRecord(ctx, input) }},
		{Name: "flight",
			Detail: "the flight's filed plan (origin, destination, route, cruise level, type), the clearance on record " +
				"(route, departure procedure, altitude, squawk), and the level it is assigned",
			Run: func(map[string]string) (string, bool) { return m.flightRecord(ctx, input) }},
		{Name: "position_record",
			Detail: "what this position has recorded about the flight: identified, the level it assigned, a direct, " +
				"an arrival, descend via, and who it handed the aircraft to",
			Run: func(map[string]string) (string, bool) { return m.positionRecord(ctx, state, input) }},
		{Name: "conversation", Params: []answer.Param{{Name: "count", Values: []string{"5", "10"},
			Detail: "how many exchanges back"}},
			Detail: "what the pilot and every ATC position said to this flight recently, oldest first",
			Run:    func(args map[string]string) (string, bool) { return m.conversationRecord(ctx, input, args["count"]) }},
		{Name: "operator", Params: []answer.Param{{Name: "designator", Detail: "a three-letter ICAO airline designator"}},
			Detail: "the radio name an airline is called by",
			Run:    func(args map[string]string) (string, bool) { return m.operatorRecord(args["designator"]) }},
	}
	if m.terrain != nil {
		tools = append(tools, answer.Tool{Name: "terrain",
			Detail: "the ground under the aircraft and over the next three minutes of its present track: the highest ground, " +
				"and the lowest altitude a controller may assign over it",
			Run: func(map[string]string) (string, bool) { return m.terrainRecord(ctx, input) }})
	}
	// The tools that wait: the aircraft, and the landline where there is
	// somebody to phone.
	tools = append(tools, datarefTool())
	if ask, reachable := m.askTool(ctx, input); reachable {
		tools = append(tools, ask)
	}
	return tools
}

func feet(value float64) int { return int(math.Round(value)) }

// airportRecord is one airport, from every port that knows something about it.
func (m *Module) airportRecord(ctx context.Context, input contract.Input, value string) (string, bool) {
	icao, known := m.knownAirport(ctx, value)
	if !known {
		return "", false
	}
	field, _, _ := m.airports.Airport(ctx, icao)
	lines := []string{fmt.Sprintf("%s: %s", icao, field.Name)}
	var identity []string
	if field.City != "" {
		identity = append(identity, "city "+field.City)
	}
	if field.Country != "" {
		identity = append(identity, "country "+field.Country)
	}
	identity = append(identity, fmt.Sprintf("elevation %d ft", feet(field.ElevationFt)))
	if field.TransitionAltitudeFt > 0 {
		identity = append(identity, fmt.Sprintf("transition altitude %d ft", feet(field.TransitionAltitudeFt)))
	}
	if field.TransitionLevelFt > 0 {
		identity = append(identity, fmt.Sprintf("transition level %d ft", feet(field.TransitionLevelFt)))
	}
	lines = append(lines, strings.Join(identity, ", "))

	if m.surfaces != nil {
		if surface, found, err := m.surfaces.Surface(ctx, icao); err == nil && found && len(surface.Runways) > 0 {
			type strip struct {
				name          string
				length, width int
			}
			var strips []strip
			for _, runway := range surface.Runways {
				if len(runway.Ends) < 2 {
					continue
				}
				a := geo.At(runway.Ends[0].LatitudeDeg, runway.Ends[0].LongitudeDeg)
				b := geo.At(runway.Ends[1].LatitudeDeg, runway.Ends[1].LongitudeDeg)
				// Threshold to threshold, to the nearest ten feet: what the
				// diagram's two ends say, which is the runway as charted.
				length := int(math.Round(a.DistanceNM(b)*6076.12/10) * 10)
				strips = append(strips, strip{runway.Name(), length, feet(runway.WidthFt)})
			}
			sort.Slice(strips, func(i, j int) bool { return strips[i].length > strips[j].length })
			said := make([]string, 0, len(strips))
			for _, one := range strips {
				text := fmt.Sprintf("%s %d ft long", one.name, one.length)
				if one.width > 0 {
					text += fmt.Sprintf(", %d ft wide", one.width)
				}
				said = append(said, text)
			}
			lines = append(lines, "runways, longest first: "+strings.Join(said, "; "))
		}
	}
	if m.field != nil {
		if inUse, known, err := m.field.InUse(ctx, icao, contract.RunwayQuery{}); err == nil && known && inUse.Runway != "" {
			text := "runway in use " + inUse.Runway
			if landing, found, err := m.field.InUse(ctx, icao, contract.FiledQuery(ctx, m.plans, input.Flight.ID, icao, contract.ArrivalQuery(input))); err == nil && found &&
				landing.Runway != "" && landing.Runway != inUse.Runway {
				text += ", this aircraft would land runway " + landing.Runway
			}
			if inUse.DepartureFrequencyHz != 0 {
				text += ", departure frequency " + mhz(inUse.DepartureFrequencyHz)
			}
			lines = append(lines, text)
		}
	}
	if m.stations != nil {
		if positions, err := m.stations.At(ctx, icao); err == nil && len(positions) > 0 {
			said := make([]string, 0, len(positions))
			for _, station := range positions {
				if station.FrequencyHz == 0 {
					continue
				}
				said = append(said, fmt.Sprintf("%s (%s) %s", spokenPosition(m.calledAs(ctx, station)), station.Role, mhz(station.FrequencyHz)))
			}
			if len(said) > 0 {
				lines = append(lines, "frequencies: "+strings.Join(said, "; "))
			}
		}
	}
	if m.atis != nil {
		if broadcast, published, err := m.atis.Current(ctx, icao); err == nil && published {
			text := "ATIS"
			if broadcast.Letter != "" {
				text += " information " + broadcast.Letter
			}
			if broadcast.FrequencyHz != 0 {
				text += " on " + mhz(broadcast.FrequencyHz)
			}
			lines = append(lines, text)
		}
	}
	if len(field.Localizers) > 0 {
		said := make([]string, 0, len(field.Localizers))
		for _, localizer := range field.Localizers {
			course := localizer.CourseTrueDeg
			unit := "true"
			if field.MagneticVariationKnown {
				course, unit = course-field.MagneticVariationDeg, "magnetic"
			}
			text := fmt.Sprintf("runway %s %s course %03d %s", localizer.Runway, localizer.Ident,
				(int(math.Round(course))+360)%360, unit)
			if localizer.FrequencyHz != 0 {
				text += " on " + strconv.FormatFloat(float64(localizer.FrequencyHz)/1e6, 'f', 2, 64)
			}
			said = append(said, text)
		}
		lines = append(lines, "localizers: "+strings.Join(said, "; "))
	}
	for _, safe := range field.SafeAltitudes {
		said := make([]string, 0, len(safe.Sectors))
		for _, sector := range safe.Sectors {
			said = append(said, fmt.Sprintf("%d ft from bearing %03d within %d NM",
				sector.AltitudeFt, int(math.Round(sector.FromBearingDeg)), int(math.Round(sector.RadiusNM))))
		}
		lines = append(lines, "minimum sector altitudes: "+strings.Join(said, "; "))
	}
	return strings.Join(lines, "\n"), true
}

func (m *Module) proceduresRecord(ctx context.Context, value, kind, ident string) (string, bool) {
	icao, known := m.knownAirport(ctx, value)
	if !known {
		return "", false
	}
	field, _, _ := m.airports.Airport(ctx, icao)
	wanted := map[string]contract.ProcedureKind{"departures": contract.ProcedureSID,
		"arrivals": contract.ProcedureSTAR, "approaches": contract.ProcedureApproach}[kind]
	ident = strings.ToUpper(strings.TrimSpace(ident))
	var listed []string
	seen := map[string]bool{}
	var details []string
	for _, procedure := range field.Procedures {
		if procedure.Kind != wanted {
			continue
		}
		if ident != "" && ident != "ALL" {
			if !strings.EqualFold(procedure.Ident, ident) {
				continue
			}
			details = append(details, procedureDetail(procedure))
			continue
		}
		name := procedure.Ident
		if wanted == contract.ProcedureApproach {
			if spoken := procedure.SpokenName(); spoken != "" && len(procedure.Runways) > 0 {
				name = spoken + " runway " + strings.Join(procedure.Runways, ", ")
			}
		}
		if !seen[name] {
			seen[name] = true
			listed = append(listed, name)
		}
	}
	if len(details) > 0 {
		return strings.Join(details, "\n"), true
	}
	if len(listed) == 0 {
		return "", false
	}
	sort.Strings(listed)
	return fmt.Sprintf("%s %s: %s", icao, kind, strings.Join(listed, "; ")), true
}

func procedureDetail(procedure contract.Procedure) string {
	lines := []string{fmt.Sprintf("%s (%s)", procedure.Ident, procedure.Kind)}
	if len(procedure.Runways) > 0 {
		lines[0] += " runways " + strings.Join(procedure.Runways, ", ")
	}
	for _, segment := range procedure.Segments {
		name := string(segment.Kind)
		if segment.Transition != "" {
			name += " " + segment.Transition
		}
		var legs []string
		for _, leg := range segment.Legs {
			if leg.Fix == "" {
				continue
			}
			text := leg.Fix
			if leg.AltitudeFt > 0 {
				text += fmt.Sprintf(" %s%d ft", strings.TrimSpace(leg.AltitudeRule+" "), leg.AltitudeFt)
			}
			legs = append(legs, text)
		}
		if len(legs) > 0 {
			lines = append(lines, name+": "+strings.Join(legs, ", "))
		}
	}
	return strings.Join(lines, "\n")
}

func (m *Module) weatherRecord(ctx context.Context, input contract.Input, value string) (string, bool) {
	icao, known := m.knownAirport(ctx, value)
	if !known || m.weather == nil {
		return "", false
	}
	observation, found, err := m.weather.Observed(ctx, icao)
	if err != nil || !found {
		return "", false
	}
	text := weatherText(icao, observation)
	if !observation.ObservedAt.IsZero() && !input.OccurredAt.IsZero() {
		text += fmt.Sprintf(" (%d minutes old)", int(input.OccurredAt.Sub(observation.ObservedAt).Minutes()))
	}
	return text, true
}

func (m *Module) placeRecord(ctx context.Context, input contract.Input, value string) (string, bool) {
	own := input.World.Ownship
	if own.LatitudeDeg == 0 && own.LongitudeDeg == 0 {
		return "", false
	}
	name, known := m.knownPoint(ctx, input, value)
	if !known {
		return "", false
	}
	var place geo.Point
	label := name
	if airport, found, err := m.airports.Airport(ctx, name); err == nil && found {
		place = geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
		label = name + " (" + airport.Name + ")"
	} else if fix, found := m.fixAt(ctx, input, name); found {
		place = fix
	} else {
		return "", false
	}
	aircraft := geo.At(own.LatitudeDeg, own.LongitudeDeg)
	miles := aircraft.DistanceNM(place)
	bearing := aircraft.BearingTo(place)
	text := fmt.Sprintf("%s is %d NM from the aircraft, bearing %03d true", label,
		int(math.Round(miles)), (int(math.Round(bearing))+360)%360)
	if m.magnetic != nil {
		if variation, found, err := m.magnetic.Variation(ctx, own.LatitudeDeg, own.LongitudeDeg); err == nil && found {
			text += fmt.Sprintf(" (%03d magnetic)", (int(math.Round(bearing-variation))+360)%360)
		}
	}
	text += "; the aircraft is " + compass(place.BearingTo(aircraft)) + " of it"
	if own.GroundspeedKts > 60 {
		text += fmt.Sprintf("; about %d minutes at %d knots groundspeed",
			int(math.Round(miles/own.GroundspeedKts*60)), int(math.Round(own.GroundspeedKts)))
	}
	return text, true
}

func (m *Module) airspaceRecord(ctx context.Context, input contract.Input) (string, bool) {
	own := input.World.Ownship
	if own.LatitudeDeg == 0 && own.LongitudeDeg == 0 {
		return "", false
	}
	altitude := own.ReadoutFt(true)
	var lines []string
	if m.airspace != nil {
		if owner, found, err := m.airspace.Controller(ctx, own.LatitudeDeg, own.LongitudeDeg, altitude); err == nil && found {
			lines = append(lines, "the aircraft is in "+spokenPosition(m.calledAs(ctx, owner))+"'s airspace ("+owner.ID+")")
		}
		if own.GroundspeedKts > 60 {
			point := geo.At(own.LatitudeDeg, own.LongitudeDeg)
			ahead := point.Ahead(own.HeadingDeg, own.GroundspeedKts, 10*time.Minute)
			if owner, found, err := m.airspace.Controller(ctx, ahead.LatitudeDeg, ahead.LongitudeDeg, altitude); err == nil && found {
				lines = append(lines, "ten minutes ahead on the present track it will be in "+
					spokenPosition(m.calledAs(ctx, owner))+"'s airspace ("+owner.ID+")")
			}
		}
	}
	if m.covering != nil {
		if positions, err := m.covering.Covering(ctx, own.LatitudeDeg, own.LongitudeDeg, altitude); err == nil && len(positions) > 0 {
			names := make([]string, 0, len(positions))
			for _, position := range positions {
				names = append(names, spokenPosition(m.calledAs(ctx, position))+" ("+position.ID+")")
			}
			lines = append(lines, "positions whose airspace contains it: "+strings.Join(names, ", "))
		}
	}
	if m.terminal != nil {
		if field := m.destination(ctx, input); field != "" {
			if inside, err := m.terminal.InTerminalArea(ctx, field, own.LatitudeDeg, own.LongitudeDeg, altitude); err == nil {
				lines = append(lines, fmt.Sprintf("inside %s's terminal area: %t", field, inside))
			}
		}
	}
	if len(lines) == 0 {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

func (m *Module) aircraftRecord(ctx context.Context, input contract.Input) (string, bool) {
	own := input.World.Ownship
	var facts []string
	if own.PressureAltitudeKnown {
		facts = append(facts, fmt.Sprintf("pressure altitude %d ft", int(math.Round(own.PressureAltitudeFt/100)*100)))
	}
	facts = append(facts, fmt.Sprintf("altitude %d ft MSL", int(math.Round(own.AltitudeFtMSL/100)*100)))
	if own.OnGround {
		facts = append(facts, "on the ground")
	}
	facts = append(facts, fmt.Sprintf("groundspeed %d knots", int(math.Round(own.GroundspeedKts))),
		fmt.Sprintf("track %03d true", (int(math.Round(own.HeadingDeg))+360)%360))
	if own.IndicatedAirspeedKts > 0 {
		facts = append(facts, fmt.Sprintf("indicated airspeed %d knots", int(math.Round(own.IndicatedAirspeedKts))))
	}
	if own.SquawkCode > 0 {
		facts = append(facts, fmt.Sprintf("squawking %04d", own.SquawkCode))
	}
	if cockpit := own.Cockpit; cockpit != nil {
		if mode := cockpit.TransponderMode; mode != nil {
			if said := map[int]string{0: "off", 1: "standby", 2: "on without altitude", 3: "on with altitude",
				4: "test", 5: "on with altitude"}[*mode]; said != "" {
				facts = append(facts, "transponder "+said)
			}
		}
		if value := cockpit.SelectedAltitudeFt; value != nil {
			facts = append(facts, fmt.Sprintf("selected altitude %d ft", int(math.Round(*value/100)*100)))
		}
		if value := cockpit.SelectedHeadingDeg; value != nil {
			facts = append(facts, fmt.Sprintf("selected heading %03d", int(math.Round(*value))%360))
		}
		if value := cockpit.BaroSettingInHg; value != nil {
			facts = append(facts, fmt.Sprintf("altimeter set to %.2f inches", *value))
		}
		if direction, speed := cockpit.WindDirectionDeg, cockpit.WindSpeedKts; direction != nil && speed != nil {
			facts = append(facts, fmt.Sprintf("wind where it is flying %03d true at %d knots",
				(int(math.Round(*direction))+360)%360, int(math.Round(*speed))))
		}
		if value := cockpit.TemperatureC; value != nil {
			facts = append(facts, fmt.Sprintf("outside air temperature %d C", int(math.Round(*value))))
		}
	}
	if kind := strings.TrimSpace(own.AircraftType); kind != "" {
		facts = append(facts, "type "+kind)
		if m.wake != nil {
			if category, known := m.wake.WakeCategory(ctx, kind); known {
				facts = append(facts, "wake category "+string(category))
			}
		}
		if m.sizes != nil {
			if size, known := m.sizes.AircraftSize(ctx, kind); known && size.WingspanFt > 0 {
				facts = append(facts, fmt.Sprintf("wingspan %d ft", feet(size.WingspanFt)))
			}
		}
	}
	return strings.Join(facts, ", "), true
}

// terrainRecord is the ground under the aircraft, and ahead of it on its
// present track.
func (m *Module) terrainRecord(ctx context.Context, input contract.Input) (string, bool) {
	ownship := input.World.Ownship
	ownshipPosition := ownship.Position()
	if m.terrain == nil || !ownshipPosition.Usable() {
		return "", false
	}
	var lines []string
	for _, over := range []struct {
		where string
		path  []geo.Point
	}{
		{"under the aircraft", []geo.Point{ownship.Position()}},
		{"over the next three minutes", ownship.Vectored(trackOf(ownship)).For(contract.UnplannedVector)},
	} {
		if ground, found, err := m.terrain.Ground(ctx, over.path); err == nil && found {
			lines = append(lines, fmt.Sprintf("highest ground %s: %d ft", over.where, feet(ground)))
		}
		minimum, err := m.terrain.Minimum(ctx, contract.TerrainQuery{Path: over.path, Country: input.Station.Country})
		if err == nil && minimum.Known() {
			lines = append(lines, fmt.Sprintf("lowest altitude a controller may assign %s: %d ft", over.where, minimum.AltitudeFt))
		}
	}
	return strings.Join(lines, "\n"), len(lines) > 0
}

func (m *Module) trafficRecord(ctx context.Context, input contract.Input) (string, bool) {
	world := input.World
	own := world.Ownship
	aircraft := geo.At(own.LatitudeDeg, own.LongitudeDeg)
	type target struct {
		miles float64
		said  string
	}
	var near []target
	for _, track := range world.Tracks {
		place := geo.At(track.LatitudeDeg, track.LongitudeDeg)
		miles := aircraft.DistanceNM(place)
		if miles > 40 {
			continue
		}
		var parts []string
		if track.Callsign != "" {
			parts = append(parts, track.Callsign)
		}
		kind := track.AircraftType
		if kind == "" {
			kind = "unknown type"
		}
		parts = append(parts, kind)
		if m.wake != nil && track.AircraftType != "" {
			if category, known := m.wake.WakeCategory(ctx, track.AircraftType); known {
				parts = append(parts, "wake "+string(category))
			}
		}
		parts = append(parts, fmt.Sprintf("%d NM to the %s", int(math.Round(miles)), compass(aircraft.BearingTo(place))))
		if track.OnGround {
			parts = append(parts, "on the ground")
		} else {
			difference := int(math.Round((track.AltitudeFtMSL-own.AltitudeFtMSL)/100) * 100)
			switch {
			case difference > 0:
				parts = append(parts, fmt.Sprintf("%d ft above", difference))
			case difference < 0:
				parts = append(parts, fmt.Sprintf("%d ft below", -difference))
			default:
				parts = append(parts, "at the same level")
			}
		}
		if track.GroundspeedKts > 0 {
			parts = append(parts, fmt.Sprintf("groundspeed %d knots, track %03d",
				int(math.Round(track.GroundspeedKts)), (int(math.Round(track.GroundTrackDeg))+360)%360))
		}
		near = append(near, target{miles, strings.Join(parts, ", ")})
	}
	if len(near) == 0 {
		return "no traffic on radar within 40 NM", true
	}
	sort.Slice(near, func(i, j int) bool { return near[i].miles < near[j].miles })
	if len(near) > 8 {
		near = near[:8]
	}
	said := make([]string, 0, len(near))
	for _, one := range near {
		said = append(said, one.said)
	}
	return strings.Join(said, "\n"), true
}

func (m *Module) flightRecord(ctx context.Context, input contract.Input) (string, bool) {
	var lines []string
	if m.plans != nil {
		if plan, found, err := m.plans.FlightPlan(ctx, input.Flight.ID); err == nil && found {
			lines = append(lines, fmt.Sprintf("filed: %s to %s, route %s, cruise %d ft, type %s",
				plan.Origin, plan.Destination, plan.Route, int(plan.CruiseAltitudeFt), plan.AircraftICAO))
		}
	}
	if m.strips != nil {
		if strip, onTheBoard, err := m.strips.Strip(ctx, input.Flight.ID); err == nil && onTheBoard {
			text := "clearance on record: to " + strip.DestinationICAO
			if strip.Route != "" {
				text += ", route " + strip.Route
			}
			if strip.DepartureProcedure != "" {
				text += ", departure " + strip.DepartureProcedure
			}
			if strip.AltitudeFt > 0 {
				text += fmt.Sprintf(", altitude %d ft", strip.AltitudeFt)
			}
			if strip.SquawkCode != "" {
				text += ", squawk " + strip.SquawkCode
			}
			lines = append(lines, text)
		}
	}
	if m.levels != nil {
		if level, found, err := m.levels.Assigned(ctx, input.Flight.ID); err == nil && found && level.AltitudeFt > 0 {
			lines = append(lines, fmt.Sprintf("assigned level %d ft, by %s", level.AltitudeFt, level.Role))
		}
	}
	if len(lines) == 0 {
		return "", false
	}
	return strings.Join(lines, "\n"), true
}

func (m *Module) positionRecord(ctx context.Context, state State, input contract.Input) (string, bool) {
	facts := []string{fmt.Sprintf("identified %t", state.Identified)}
	if assigned := m.assignedAltitude(ctx, state, input); assigned > 0 {
		facts = append(facts, fmt.Sprintf("assigned %d ft", assigned))
	}
	if state.Direct != "" {
		facts = append(facts, "cleared direct "+state.Direct)
	}
	if state.Arrival != "" {
		text := "cleared via the " + state.Arrival + " arrival"
		if state.DescendVia {
			text += ", descend via"
		}
		facts = append(facts, text)
	}
	if state.HandedTo != "" {
		text := "handed to " + state.HandedTo
		if state.HandedFrequencyHz != 0 {
			text += " on " + mhz(state.HandedFrequencyHz)
		}
		facts = append(facts, text)
	}
	return strings.Join(facts, ", "), true
}

func (m *Module) conversationRecord(ctx context.Context, input contract.Input, count string) (string, bool) {
	if m.exchanges == nil {
		return "", false
	}
	wanted, _ := strconv.Atoi(count)
	recent, err := m.exchanges.Recent(ctx, input.Flight.ID, max(wanted, 1))
	if err != nil || len(recent) == 0 {
		return "", false
	}
	lines := make([]string, 0, len(recent))
	for _, exchange := range recent {
		line := ""
		if exchange.Pilot != "" {
			line += "pilot: " + exchange.Pilot
		}
		if exchange.Controller != "" {
			if line != "" {
				line += " / "
			}
			line += string(exchange.By) + ": " + exchange.Controller
		}
		lines = append(lines, line)
	}
	return strings.Join(lines, "\n"), true
}

func (m *Module) operatorRecord(designator string) (string, bool) {
	if m.telephony == nil {
		return "", false
	}
	designator = strings.ToUpper(strings.TrimSpace(designator))
	name, found := m.telephony.Telephony(designator)
	if !found {
		return "", false
	}
	return designator + " is called " + name, true
}

// nearbyRecord is the airports nearest the aircraft.
func (m *Module) nearbyRecord(ctx context.Context, input contract.Input) (string, bool) {
	const listed, withinNM = 10, 100
	own := input.World.Ownship
	ownPosition := own.Position()
	if m.nearby == nil || m.airports == nil || !ownPosition.Usable() {
		return "", false
	}
	fields, err := m.nearby.Near(ctx, own.Position(), withinNM)
	if err != nil || len(fields) == 0 {
		return "", false
	}
	var lines []string
	for _, near := range fields[:min(len(fields), listed)] {
		record := fmt.Sprintf("%s %s: %.0f nautical miles", near.ICAO, near.Name, near.DistanceNM)
		if field, found, err := m.airports.Airport(ctx, near.ICAO); err == nil && found {
			record += " " + compass(ownPosition.BearingTo(geo.At(field.LatitudeDeg, field.LongitudeDeg))) + " of the aircraft"
		}
		lines = append(lines, record)
	}
	return strings.Join(lines, "\n"), true
}
