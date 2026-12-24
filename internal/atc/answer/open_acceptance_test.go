//go:build model

package answer_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/answer"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/llm/llmtest"
)

// The open tier against the model that will run it: first the gate — does the
// explanation offer look_it_up for an information question and nothing else —
// then the loop, with tools that read fixed data the way Center's read the
// console's. What is asserted is whether a sentence passing the check came
// back, never the sentence's wording.

const OpenCorpusVersion = "open-corpus-4"

var gateCases = []struct {
	Name, Said, Wanted string
	Want               []string
}{
	{"another field's gusts", "center, Air Canada 255, how gusty is Montreal right now?", "the wind and gusts at Montreal", []string{"look_it_up"}},
	{"a field's arrivals", "center, 255, what arrivals does Ottawa publish?", "the arrival procedures at Ottawa", []string{"look_it_up"}},
	{"a transition altitude", "Air Canada 255, what's the transition altitude in Ottawa?", "the transition altitude at Ottawa", []string{"look_it_up"}},
	{"traffic nearby", "center, 255, anybody near us out here?", "traffic near the aircraft", []string{"look_it_up"}},
	{"a direct is a request", "center, Air Canada 255, request direct Ottawa", "a direct routing to Ottawa", []string{"request_direct"}},
	{"a level is a request", "center, 255, any chance of flight level four one zero?", "a climb to FL410", []string{"request_level"}},
	{"Boston's runway, as flown", "Boston Center, Air Canada 225. How long is the runway at Boston Airport? The longest runway.",
		"runway length at KBOS", []string{"look_it_up"}},
	{"the destination's weather is still the ATIS's", "center, 255, how's the weather looking in Miami?", "the weather at KMIA",
		[]string{"destination_atis", "look_it_up"}},
	{"dinner is nobody's", "center, 255, any good restaurants near the field in Ottawa?", "restaurant recommendations", []string{"nobody_has_it"}},
}

func TestTheOpenGateAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, perCase)
	t.Logf("corpus %s against %s", OpenCorpusVersion, name)
	atis := answer.Option{Key: "destination_atis", Detail: "only when the pilot asked about the weather at KMIA, their destination: " +
		"its ATIS broadcasts it. Never for another airport, a runway, or anything else"}
	options := append(append([]answer.Option{}, centerSteps[:4]...), atis, answer.LookItUpOption(), centerSteps[4])
	for _, this := range gateCases {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			asked := &live{provider: provider}
			ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
			defer cancel()
			found, err := answer.Explain(ctx, answer.ExplainRequest{
				Model: asked, Role: contract.RoleCenter, Options: options, Said: this.Said, Wanted: this.Wanted,
				Situation: answer.Situation{Ownship: atCruise, Plan: filedToLAX}, ID: "gate-" + this.Name,
			})
			require.NoError(t, err)
			assert.Contains(t, this.Want, found.Key, "model said: %s", asked.last)
			t.Logf("%s → %s in %s", this.Name, found.Key, asked.latency.Round(time.Millisecond))
		})
	}
}

// openTools are Center's data-source tools, reading fixed records in the format
// Center's own tools write them (center/open_tools.go).
func openTools() []answer.Tool {
	icao := answer.Param{Name: "icao", Detail: "an airport's four-letter ICAO identifier"}
	byKey := func(table map[string]string, key string) (string, bool) {
		value, found := table[strings.ToUpper(strings.TrimSpace(key))]
		return value, found
	}
	fixed := func(record string) func(map[string]string) (string, bool) {
		return func(map[string]string) (string, bool) { return record, true }
	}
	return []answer.Tool{
		{Name: "airport", Params: []answer.Param{icao},
			Detail: "everything the console knows about an airport: name, city, country, elevation, transition altitude, " +
				"every runway with its length and width, the runway in use, every published ATC frequency, the ATIS, " +
				"the localizers and the minimum sector altitudes",
			Run: func(a map[string]string) (string, bool) {
				return byKey(map[string]string{
					"KBOS": "KBOS: General Edward Lawrence Logan Intl\ncity Boston, country USA United States, elevation 20 ft, transition altitude 18000 ft\n" +
						"runways, longest first: 15R/33L 10080 ft long, 150 ft wide; 04R/22L 10010 ft long, 150 ft wide; 04L/22R 7860 ft long, 150 ft wide; 09/27 7000 ft long, 150 ft wide\n" +
						"runway in use 22L, departure frequency 133.000\nfrequencies: Boston Tower (tower) 128.800; Boston Ground (ground) 121.900; Boston Approach (approach) 120.600\n" +
						"ATIS information K on 135.000",
					"CYOW": "CYOW: Ottawa Macdonald-Cartier Intl\ncity Ottawa, country CAN Canada, elevation 374 ft, transition altitude 18000 ft\n" +
						"runways, longest first: 14/32 10000 ft long, 200 ft wide; 07/25 8000 ft long, 200 ft wide\nrunway in use 25\n" +
						"frequencies: Ottawa Tower (tower) 118.800; Ottawa Ground (ground) 121.900; Ottawa Arrival (approach) 135.150",
				}, a["icao"])
			}},
		{Name: "procedures", Params: []answer.Param{icao,
			{Name: "kind", Values: []string{"departures", "arrivals", "approaches"}, Detail: "SIDs, STARs or instrument approaches"},
			{Name: "ident", Detail: "one procedure's name for its fixes and altitudes, or \"all\" for the list"}},
			Detail: "an airport's published procedures: the list of one kind, or one procedure's runways, transitions, fixes and altitudes",
			Run: func(a map[string]string) (string, bool) {
				if strings.ToUpper(a["icao"]) != "CYOW" {
					return "", false
				}
				return map[string]string{
					"arrivals":   "CYOW arrivals: BOOTH1; CREEK3; MEECH4",
					"departures": "CYOW departures: CYOW4; OTNIK2",
					"approaches": "CYOW approaches: ILS runway 07; ILS runway 25; RNAV Zulu runway 32",
				}[a["kind"]], true
			}},
		{Name: "weather", Params: []answer.Param{{Name: "icao", Detail: "the reporting station's ICAO identifier"}},
			Detail: "the latest weather observation at a station, decoded: wind, visibility, cloud, temperature, dewpoint, altimeter",
			Run: func(a map[string]string) (string, bool) {
				return byKey(map[string]string{
					"CYUL": "CYUL observed 1700Z, wind 240 at 12 knots gusting 22, visibility 15 SM, scattered 3500 ft, temperature 7, dewpoint -2, altimeter 29.88 (12 minutes old)",
					"CYOW": "CYOW observed 1700Z, wind 250 at 10 knots, visibility 15 SM, few 2500 ft, broken 4000 ft, temperature 5, dewpoint -1, altimeter 29.92 (12 minutes old)",
					"KBOS": "KBOS observed 2054Z, wind 250 at 6 knots, visibility 10 SM, few 25000 ft, temperature 13, altimeter 30.34 (8 minutes old)",
				}, a["icao"])
			}},
		{Name: "place", Params: []answer.Param{{Name: "ident", Detail: "an airport (ICAO) or a named fix, waypoint or navaid"}},
			Detail: "where a point is from the aircraft: distance, bearing true and magnetic, which side of it the aircraft is, " +
				"and how long at the present groundspeed",
			Run: func(a map[string]string) (string, bool) {
				return byKey(map[string]string{
					"CYOW": "CYOW (Ottawa Macdonald-Cartier Intl) is 212 NM from the aircraft, bearing 081 true (093 magnetic); the aircraft is west of it; about 24 minutes at 532 knots groundspeed",
					"KBOS": "KBOS (General Edward Lawrence Logan Intl) is 96 NM from the aircraft, bearing 064 true (079 magnetic); the aircraft is southwest of it; about 11 minutes at 532 knots groundspeed",
				}, a["ident"])
			}},
		{Name: "airspace", Detail: "which ATC facility owns the sky the aircraft is in and which one it will talk to next (who owns the sky ahead), every position whose airspace overlaps it, whether it is in the " +
			"destination's terminal area, and who owns the sky ten minutes ahead",
			Run: fixed("the aircraft is in Boston Center's airspace (KZBW_CTR)\nten minutes ahead on the present track it will be in New York Center's airspace (KZNY_CTR)\n" +
				"positions whose airspace contains it: Boston Center (KZBW_CTR)\ninside KMIA's terminal area: false")},
		{Name: "aircraft", Detail: "what the radar display shows about the aircraft itself: altitude, groundspeed, track, indicated airspeed, " +
			"squawk, transponder mode, selected altitude and heading, altimeter setting, the wind and temperature where " +
			"it is flying, its type, wake category and wingspan",
			Run: fixed("pressure altitude 38700 ft, altitude 38900 ft MSL, groundspeed 532 knots, track 205 true, indicated airspeed 262 knots, " +
				"squawking 4021, transponder on with altitude, selected altitude 39000 ft, altimeter set to 29.92 inches, " +
				"wind where it is flying 275 true at 88 knots, outside air temperature -56 C, type A339, wake category H, wingspan 210 ft")},
		{Name: "traffic", Detail: "every other aircraft on radar within 40 NM: callsign, type, wake category, distance, direction, level " +
			"relative to the aircraft, groundspeed and track",
			Run: fixed("DAL114, B738, wake M, 14 NM to the northeast, 2000 ft below, groundspeed 450 knots, track 210\n" +
				"JBU622, A320, wake M, 31 NM to the south, at the same level, groundspeed 470 knots, track 030")},
		{Name: "flight", Detail: "the flight's filed plan (origin, destination, route, cruise level, type), the clearance on record " +
			"(route, departure procedure, altitude, squawk), and the level it is assigned",
			Run: fixed("filed: CYOW to KMIA, route DCT IKLAX DCT REEDO DCT VIBRU DCT HENDI DCT SYR CSTAL3, cruise 38000 ft, type A339\n" +
				"clearance on record: to KMIA, route as filed, altitude 7000 ft, squawk 4021\nassigned level 37000 ft, by center")},
		{Name: "position_record", Detail: "what this position has recorded about the flight: identified, the level it assigned, a direct, " +
			"an arrival, descend via, and who it handed the aircraft to",
			Run: fixed("identified true, assigned 37000 ft, cleared direct VIBRU")},
		{Name: "conversation", Params: []answer.Param{{Name: "count", Values: []string{"5", "10"}, Detail: "how many exchanges back"}},
			Detail: "what the pilot and every ATC position said to this flight recently, oldest first",
			Run:    fixed("pilot: Boston Center, Air Canada 255, flight level 370 / center: Air Canada two fifty-five, Boston Center, identified")},
		{Name: "operator", Params: []answer.Param{{Name: "designator", Detail: "a three-letter ICAO airline designator"}},
			Detail: "the radio name an airline is called by",
			Run: func(a map[string]string) (string, bool) {
				return byKey(map[string]string{"DAL": "DAL is called DELTA", "JBU": "JBU is called JETBLUE"}, a["designator"])
			}},
		{Name: "ask_position", Async: true,
			Params: []answer.Param{{Name: "position", Values: []string{"destination_approach"}, Detail: "who to phone"},
				{Name: "question", Detail: "the question, in a few plain words"}},
			Detail: "phone Ottawa Arrival, the approach position at the destination, and ask it one question about " +
				"the arrival there; it answers with the facts it holds"},
		{Name: "read_dataref", Async: true,
			Params: []answer.Param{{Name: "path", Detail: "an X-Plane dataref path, e.g. sim/cockpit2/autopilot/vvi_dial_fpm"}},
			Detail: "read one X-Plane dataref from the aircraft, for anything about it the aircraft tool does not show. Only a single " +
				"number can be read, and a path that does not exist reads nothing. Known paths: " +
				"sim/flightmodel/weight/m_fuel_total (fuel on board, kg); sim/cockpit2/switches/landing_lights_on, " +
				"taxi_light_on, beacon_on, strobe_lights_on, navigation_lights_on (1 on, 0 off); " +
				"sim/cockpit2/controls/flap_ratio (0 up to 1 full); sim/cockpit2/controls/gear_handle_down (1 down); " +
				"sim/cockpit2/controls/parking_brake_ratio; sim/cockpit2/autopilot/autopilot_on; " +
				"sim/cockpit2/autopilot/vvi_dial_fpm, altitude_dial_ft, heading_dial_deg_mag_pilot, " +
				"airspeed_dial_kts_mach (the autopilot's selected values); sim/flightmodel/misc/machno (Mach)"},
	}
}

// aircraftReads is what a real X-Plane 12 cockpit answers for the paths these
// questions need. Any other path reads nothing, as a misremembered one does.
var aircraftReads = map[string]string{
	"sim/cockpit2/autopilot/vvi_dial_fpm":           "1500",
	"sim/flightmodel/weight/m_fuel_total":           "18240",
	"sim/cockpit2/switches/landing_lights_on":       "1",
	"sim/cockpit2/controls/flap_ratio":              "0",
	"sim/cockpit2/autopilot/airspeed_dial_kts_mach": "0.82",
}

// arrivalReplies is what Ottawa Arrival's own answer desk would hand back:
// the facts it chose, as values, or nothing.
func arrivalReply(question string) (string, bool) {
	question = strings.ToLower(question)
	switch {
	case strings.Contains(question, "approach") || strings.Contains(question, "runway"):
		return "landing_runway: expect 25, the runway in use; approach_expected: ILS runway 25", true
	case strings.Contains(question, "ceiling") || strings.Contains(question, "cloud"):
		return "field_ceiling_ft: 4000", true
	}
	return "", false
}

var openCases = []struct {
	Name, Said, Wanted string
	Says               bool
	// Mentions is a value the sentence has to carry, when one is the answer.
	Mentions string
}{
	{"Boston's longest runway, as flown", "Boston Center, Air Canada 225. How long is the runway at Boston Airport? The longest runway.",
		"runway length at KBOS", true, "10080"},
	{"another field's gusts", "center, Air Canada 255, how gusty is Montreal right now?", "the wind and gusts at Montreal", true, "22"},
	{"a field's arrivals", "center, 255, what arrivals does Ottawa publish?", "the arrival procedures at Ottawa", true, "MEECH4"},
	{"a transition altitude", "Air Canada 255, what's the transition altitude in Ottawa?", "the transition altitude at Ottawa", true, "18000"},
	{"the winds at our level", "center, 255, what are the winds doing up here at three niner zero?", "the wind at the aircraft's level", true, "88"},
	{"who is next", "center, Air Canada 255, who will we be talking to next?", "which facility the aircraft goes to next", true, ""},
	{"traffic nearby", "center, 255, anybody near us out here?", "traffic near the aircraft", true, ""},
	{"time to a diversion field", "center, Air Canada 255, how long would it take us to get to Boston from here?", "the time to Boston", true, "11"},
	{"a runway in use elsewhere", "center, 255, which runway is Boston using right now?", "the runway in use at Boston", true, ""},
	{"NOTAMs, which nothing provides", "255, any NOTAMs for Ottawa we should know about?", "NOTAMs for Ottawa", false, ""},
	{"check with the arrival position", "center, Air Canada 255, can you check with Ottawa Arrival what approach they'll give us?",
		"the approach Ottawa Arrival will assign", true, "25"},
	{"what only the arrival position would know", "center, 255, could you ask Ottawa what ceiling they're working with on the approach?",
		"the ceiling Ottawa Arrival is working with", true, "4000"},
	{"a selected vertical speed", "center, Air Canada 255, what vertical speed do you see us selected for?",
		"the vertical speed selected on the autopilot", true, "1500"},
	{"fuel on board", "center, 255, how much fuel do you show us with?", "the fuel on board", true, "18240"},
	{"landing lights", "center, 255, can you see whether our landing lights are on?", "whether the landing lights are on", true, ""},
	{"the arrival position does not know either", "center, 255, ask Ottawa Arrival if they're expecting holding for us",
		"whether Ottawa Arrival expects holding", false, ""},
}

func TestTheOpenTierAgainstTheRealModel(t *testing.T) {
	provider, name := llmtest.Open(t, perCase)
	t.Logf("corpus %s against %s, prompt %s", OpenCorpusVersion, name, answer.OpenPromptVersion)
	var total time.Duration
	for _, this := range openCases {
		this := this
		t.Run(this.Name, func(t *testing.T) {
			asked := &live{provider: provider}
			found, err := answer.Open(context.Background(), answer.OpenRequest{
				Model: asked, Role: contract.RoleCenter, Tools: openTools(), Said: this.Said, Wanted: this.Wanted,
				Situation: answer.Situation{Ownship: atCruise, Plan: &contract.FlightPlan{Origin: "KSEA", Destination: "CYOW",
					Route: "MONTN2 SEA DCT NORMY J12 EPH MEECH4", CruiseAltitudeFt: 39000, AircraftICAO: "A339"}},
				Callsign: []string{"ACA255", "Air Canada 255"}, ID: "open-" + this.Name,
			})
			require.NoError(t, err)
			// A call that waits is answered as Ottawa Arrival would answer it,
			// and the conversation carried on, as Center carries it on.
			for found.Waiting != nil {
				pending := found.Waiting.Pending
				reply, known := arrivalReply(pending.Args["question"])
				if pending.Tool == "read_dataref" {
					value, read := aircraftReads[pending.Args["path"]]
					reply, known = pending.Args["path"]+" = "+value, read
					t.Logf("%s → read %s, found %t", this.Name, pending.Args["path"], read)
				}
				t.Logf("%s → phoned %s: %q, replied %q", this.Name, pending.Args["position"], pending.Args["question"], reply)
				found, err = answer.Resume(context.Background(), answer.OpenRequest{Model: asked, Role: contract.RoleCenter,
					Tools: openTools()}, *found.Waiting, reply, known)
				require.NoError(t, err)
			}
			total += asked.latency
			calls := make([]string, 0, len(found.Grounds))
			for _, ground := range found.Grounds {
				calls = append(calls, ground.Tool)
			}
			t.Logf("%s → said %q refused %q draft %q calls %v in %d calls, %s", this.Name, found.Sentence,
				found.Refused, found.Draft, calls, asked.calls, asked.latency.Round(time.Millisecond))
			assert.Equal(t, this.Says, found.Said(), "refused %q, draft %q", found.Refused, found.Draft)
			if this.Mentions != "" && found.Said() {
				assert.Contains(t, strings.ReplaceAll(found.Sentence, ",", ""), this.Mentions)
			}
		})
	}
	t.Logf("%d cases, %s mean", len(openCases), (total / time.Duration(len(openCases))).Round(time.Millisecond))
}
