package center

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// What the aircraft's instruments are set to, read off the radar display
// (docs/architecture/lookups.md, the cockpit).
//
// Mode S Enhanced Surveillance downlinks the selected altitude, the barometric
// setting and the selected heading to a centre's display, and controllers use
// them: "check selected altitude" is said when the downlinked level is not the
// cleared one. A pilot asking "what altitude do you see in our window?" or
// "can you check what altimeter we have set?" is asking for exactly that. The
// readings arrive with every telemetry frame, so the answer is read now, not
// fetched. Every value said here is what the aircraft reported; none of it is
// what the aircraft was told, which is the assigned level and stays its own
// fact.

const lookupReading = "aircraft_reading"

// reading is one thing the display shows about the aircraft: what the model
// reads it as, and whether this aircraft reported it.
type reading struct {
	item, means string
	shown       func(contract.AircraftState) bool
}

var readings = []reading{
	{"selected_altitude", "the altitude set in the autopilot window",
		func(own contract.AircraftState) bool {
			return own.Cockpit != nil && own.Cockpit.SelectedAltitudeFt != nil
		}},
	{"baro_setting", "the altimeter setting the pilot has set",
		func(own contract.AircraftState) bool { return own.Cockpit != nil && own.Cockpit.BaroSettingInHg != nil }},
	{"selected_heading", "the heading set on the autopilot",
		func(own contract.AircraftState) bool {
			return own.Cockpit != nil && own.Cockpit.SelectedHeadingDeg != nil
		}},
	{"transponder_mode", "whether the transponder is off, on standby, or on and reporting altitude",
		func(own contract.AircraftState) bool { return own.Cockpit != nil && own.Cockpit.TransponderMode != nil }},
	{"transponder_code", "the code the transponder is squawking",
		func(own contract.AircraftState) bool { return own.SquawkCode > 0 }},
	{"indicated_airspeed", "the indicated airspeed",
		func(own contract.AircraftState) bool { return own.IndicatedAirspeedKts > 0 }},
}

// readingLookup is the display as a lookup, offering only what this aircraft
// reported: an older client sends no selected altitude, and an item with
// nothing behind it is never offered.
func readingLookup(own contract.AircraftState) (answer.Lookup, bool) {
	var items, meanings []string
	for _, candidate := range readings {
		if candidate.shown(own) {
			items = append(items, candidate.item)
			meanings = append(meanings, candidate.item+" is "+candidate.means)
		}
	}
	if len(items) == 0 {
		return answer.Lookup{}, false
	}
	return answer.Lookup{Key: lookupReading, Args: []answer.Arg{{Name: "item", Values: items}},
		Detail: "what the aircraft's own instruments are set to, as the radar display shows it: " +
			strings.Join(meanings, "; ") + ". It is what the aircraft reports, not what it was told"}, true
}

// readingWords is one reading, said as seen on the display.
func readingWords(own contract.AircraftState, item string, standard contract.Standard) contract.Words {
	cockpit := own.Cockpit
	switch item {
	case "selected_altitude":
		if cockpit == nil || cockpit.SelectedAltitudeFt == nil {
			return nil
		}
		feet := int(math.Round(*cockpit.SelectedAltitudeFt/100) * 100)
		return line("reading_selected_altitude", "level", spokenAltitude(feet))
	case "baro_setting":
		if cockpit == nil || cockpit.BaroSettingInHg == nil {
			return nil
		}
		if standard.ICAOFamily() {
			hpa := int(math.Round(*cockpit.BaroSettingInHg * 33.8639))
			return line("reading_altimeter", "digits", digits(strconv.Itoa(hpa)))
		}
		return line("reading_altimeter", "digits", digits(fmt.Sprintf("%04d", int(math.Round(*cockpit.BaroSettingInHg*100)))))
	case "selected_heading":
		if cockpit == nil || cockpit.SelectedHeadingDeg == nil {
			return nil
		}
		degrees := int(math.Round(*cockpit.SelectedHeadingDeg)) % 360
		if degrees == 0 {
			degrees = 360
		}
		return line("reading_heading", "heading", digits(fmt.Sprintf("%03d", degrees)))
	case "transponder_mode":
		if cockpit == nil || cockpit.TransponderMode == nil {
			return nil
		}
		switch *cockpit.TransponderMode {
		case 0:
			return line("reading_transponder_off")
		case 1:
			return line("reading_transponder_standby")
		case 2:
			return line("reading_transponder_no_altitude")
		case 3, 5:
			return line("reading_transponder_altitude")
		case 4:
			return line("reading_transponder_test")
		}
		return nil
	case "transponder_code":
		if own.SquawkCode <= 0 {
			return nil
		}
		return line("reading_squawk", "code", digits(fmt.Sprintf("%04d", own.SquawkCode)))
	case "indicated_airspeed":
		if own.IndicatedAirspeedKts <= 0 {
			return nil
		}
		return line("reading_airspeed", "speed", digits(strconv.Itoa(int(math.Round(own.IndicatedAirspeedKts)))))
	}
	return nil
}
