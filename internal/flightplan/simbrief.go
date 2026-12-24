package flightplan

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// SimBriefEndpoint is SimBrief's public OFP fetcher, in its JSON form.
const SimBriefEndpoint = "https://www.simbrief.com/api/xml.fetcher.php"

// SimBriefConfig tunes the fetcher. The zero value asks SimBrief itself.
type SimBriefConfig struct {
	Endpoint string
	HTTP     interface {
		Do(*http.Request) (*http.Response, error)
	}
	Now func() time.Time
}

// SimBrief fetches the plan the pilot actually filed.
//
// This and the weather service are what the console fetches from the public
// internet, and it is worth being explicit about why that is acceptable here when transcription
// deliberately is not. A transcript is the pilot's voice and there is a local
// model that can do the work; a filed flight plan is a document the pilot
// uploaded to a third party themselves, and no amount of local computation can
// produce it. The identity sent is the pilot's own SimBrief ID and nothing else
// — no callsign, no position, no transcript.
type SimBrief struct{ cfg SimBriefConfig }

func NewSimBrief(cfg SimBriefConfig) *SimBrief {
	if strings.TrimSpace(cfg.Endpoint) == "" {
		cfg.Endpoint = SimBriefEndpoint
	}
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 20 * time.Second}
	}
	if cfg.Now == nil {
		cfg.Now = func() time.Time { return time.Now().UTC() }
	}
	return &SimBrief{cfg: cfg}
}

// text is a string field in SimBrief's answer, decoded defensively.
//
// That JSON is converted from SimBrief's XML, and an element with no content
// converts to an empty object rather than an empty string: a private flight
// with no airline comes back as "icao_airline":{}. Decoding that into a Go
// string fails, and because a decode failure fails the whole document, one
// empty element costs the pilot their entire flight plan — which is exactly
// what happened the first time this console asked for a real one.
//
// So anything that is not a string reads as what it means rather than as an
// error: an object, an array or a null is an element with nothing in it, and a
// number or a boolean is carried through as written, because several of these
// fields are numeric strings that this console parses itself.
type text string

func (t *text) UnmarshalJSON(data []byte) error {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		*t = ""
		return nil
	}
	switch trimmed[0] {
	case '"':
		var value string
		if err := json.Unmarshal(trimmed, &value); err != nil {
			return err
		}
		*t = text(value)
	case '{', '[', 'n':
		*t = ""
	default:
		*t = text(trimmed)
	}
	return nil
}

// ofp is the subset of SimBrief's answer this console reads. Everything else in
// it is a flight-planning document rather than something ATC says.
//
// Every string here is a text and not a string, for the reason above. One field
// that can be empty is enough to lose the document.
type ofp struct {
	Fetch struct {
		Status text `json:"status"`
	} `json:"fetch"`
	Origin struct {
		ICAOCode text `json:"icao_code"`
		PlanRwy  text `json:"plan_rwy"`
	} `json:"origin"`
	Destination struct {
		ICAOCode text `json:"icao_code"`
		PlanRwy  text `json:"plan_rwy"`
		PosLat   text `json:"pos_lat"`
		PosLong  text `json:"pos_long"`
	} `json:"destination"`
	General struct {
		InitialAltitude text `json:"initial_altitude"`
		Route           text `json:"route"`
		ICAOAirline     text `json:"icao_airline"`
		FlightNumber    text `json:"flight_number"`
	} `json:"general"`
	ATC struct {
		Callsign text `json:"callsign"`
	} `json:"atc"`
	Aircraft struct {
		ICAOCode text `json:"icaocode"`
	} `json:"aircraft"`
	Navlog struct {
		Fix []struct {
			Ident   text `json:"ident"`
			Type    text `json:"type"`
			PosLat  text `json:"pos_lat"`
			PosLong text `json:"pos_long"`
		} `json:"fix"`
	} `json:"navlog"`
}

func (s *SimBrief) Fetch(ctx context.Context, pilotID string) (Plan, error) {
	pilotID = strings.TrimSpace(pilotID)
	if pilotID == "" {
		return Plan{}, fmt.Errorf("simbrief: a pilot ID is required")
	}
	params := url.Values{"json": {"1"}, "userid": {pilotID}}
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, s.cfg.Endpoint+"?"+params.Encode(), nil)
	if err != nil {
		return Plan{}, fmt.Errorf("simbrief: build request: %w", err)
	}
	response, err := s.cfg.HTTP.Do(request)
	if err != nil {
		return Plan{}, fmt.Errorf("simbrief: %w", err)
	}
	defer func() { _ = response.Body.Close() }()
	if response.StatusCode != http.StatusOK {
		return Plan{}, fmt.Errorf("simbrief: answered %d", response.StatusCode)
	}
	var decoded ofp
	if err := json.NewDecoder(response.Body).Decode(&decoded); err != nil {
		return Plan{}, fmt.Errorf("simbrief: decode: %w", err)
	}
	if !strings.EqualFold(strings.TrimSpace(string(decoded.Fetch.Status)), "Success") {
		// SimBrief answers 200 with a status of its own for "this pilot has no
		// plan", which is the ordinary case for somebody who has not filed one
		// today and must not read as a broken console.
		return Plan{}, fmt.Errorf("simbrief: %s", strings.TrimSpace(string(decoded.Fetch.Status)))
	}

	cruise, _ := strconv.ParseFloat(strings.TrimSpace(string(decoded.General.InitialAltitude)), 64)
	lat, _ := strconv.ParseFloat(strings.TrimSpace(string(decoded.Destination.PosLat)), 64)
	lon, _ := strconv.ParseFloat(strings.TrimSpace(string(decoded.Destination.PosLong)), 64)
	return Plan{
		Callsign:        filedCallsign(decoded),
		Origin:          strings.ToUpper(strings.TrimSpace(string(decoded.Origin.ICAOCode))),
		Destination:     strings.ToUpper(strings.TrimSpace(string(decoded.Destination.ICAOCode))),
		DestLatDeg:      lat,
		DestLonDeg:      lon,
		CruiseAltFt:     cruise,
		AircraftICAO:    strings.ToUpper(strings.TrimSpace(string(decoded.Aircraft.ICAOCode))),
		Route:           strings.TrimSpace(string(decoded.General.Route)),
		Fixes:           realFixes(decoded),
		DepartureRunway: strings.ToUpper(strings.TrimSpace(string(decoded.Origin.PlanRwy))),
		ArrivalRunway:   strings.ToUpper(strings.TrimSpace(string(decoded.Destination.PlanRwy))),
		PilotID:         pilotID,
		FiledAt:         s.cfg.Now(),
		Source:          "simbrief",
	}, nil
}

// filedCallsign is what this flight will be called on the radio.
//
// SimBrief's own `atc.callsign` first, because that is the field a dispatcher
// fills in for exactly this purpose. Failing that, the airline and the flight
// number joined, which is how a callsign is built when nobody wrote one down.
// Neither is a guess: both come from the plan the pilot filed.
func filedCallsign(decoded ofp) string {
	if filed := strings.ToUpper(strings.TrimSpace(string(decoded.ATC.Callsign))); filed != "" {
		return filed
	}
	airline := strings.ToUpper(strings.TrimSpace(string(decoded.General.ICAOAirline)))
	number := strings.ToUpper(strings.TrimSpace(string(decoded.General.FlightNumber)))
	if airline == "" || number == "" {
		return ""
	}
	return airline + number
}

// realFixes keeps the navlog points that are places.
//
// SimBrief writes top-of-climb, top-of-descent and step-climb rows into the
// navlog as latitude/longitude points of type "ltlg". They are arithmetic on a
// fuel burn, not fixes, and clearing an aircraft direct to one would send it to
// a position that exists in nobody's database — including the pilot's own FMS.
func realFixes(decoded ofp) []Fix {
	fixes := make([]Fix, 0, len(decoded.Navlog.Fix))
	for _, row := range decoded.Navlog.Fix {
		ident := strings.ToUpper(strings.TrimSpace(string(row.Ident)))
		kind := strings.ToLower(strings.TrimSpace(string(row.Type)))
		lat, latErr := strconv.ParseFloat(strings.TrimSpace(string(row.PosLat)), 64)
		lon, lonErr := strconv.ParseFloat(strings.TrimSpace(string(row.PosLong)), 64)
		if ident == "" || kind == "ltlg" || latErr != nil || lonErr != nil {
			continue
		}
		if lat < -90 || lat > 90 || lon < -180 || lon > 180 || (lat == 0 && lon == 0) {
			// The same rule surveillance applies to a position report. Null
			// island is not a fix anybody filed.
			continue
		}
		fixes = append(fixes, Fix{Ident: ident, LatDeg: lat, LonDeg: lon, Kind: kind})
	}
	return fixes
}
