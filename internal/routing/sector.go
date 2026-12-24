package routing

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Which of a role's positions works an aircraft where it is.
//
// A large field splits one role across several positions and publishes the
// split in the names it gives them. Toronto:
//
//	1053 121900 Ground South
//	1053 121650 Ground North
//	1053 119100 Ground Center
//
// Until this existed, a controller holding that list had two bad answers and no
// good one. Naming no number sent a pilot to look the frequency up on a chart
// the simulator does not put in the cockpit; naming the first published sent
// every aircraft to Ground South whatever end of the field it was on. Both were
// tried on a live flight and the pilot asked about both.
//
// The split is in the words, so the words are what gets read. A deterministic
// table of compass points would cover "Ground South" and fall over on "Apron
// Control", "Ramp", "Inner Ground", "Terminal 3" and every other way a real
// field names a piece of itself — which is the reason this asks a model rather
// than matching strings, at the user's direction.
//
// Three rules keep it safe. It is asked only where the field publishes several
// genuinely different frequencies for the role, so the ordinary airport never
// reaches it. It answers about a published fact and authorizes nothing: the
// worst a wrong answer does is name a real frequency of the right role at the
// right field, which this console answers on anyway, because routing assigns a
// transcript by the frequency the pilot keyed up on. And it fails to `false`,
// which the caller turns back into the channel it would have named regardless.

// Fields is the airport half of the dataset: where a field is, so an aircraft
// can be placed relative to it. Optional, like Enroute and Owner.
type Fields interface {
	Airport(ctx context.Context, icao string) (*navdata.Airport, bool, error)
}

// Versioned names the dataset, so one reading of its published names is
// cacheable against the exact data that produced it.
type Versioned interface {
	Manifest() navdata.Manifest
}

// SectorPromptVersion changes whenever the wording below changes, so a new
// prompt is a new question rather than an old cached answer.
const SectorPromptVersion = "sector-v1"

// bearingPoints is how coarse the question is. The aircraft's position reaches
// the model as one of sixteen compass points and one of three distance bands
// rather than as a coordinate, which is not a loss of precision that matters —
// no field publishes a boundary finer than "the north half" — and is what makes
// the answer cacheable. Two aircraft on the same apron ask one question.
var bearingPoints = []string{
	"north", "north-northeast", "northeast", "east-northeast",
	"east", "east-southeast", "southeast", "south-southeast",
	"south", "south-southwest", "southwest", "west-southwest",
	"west", "west-northwest", "northwest", "north-northwest",
}

// Working is contract.Sectors.
func (d *Directory) Working(ctx context.Context, facility string, role contract.Role, at contract.AircraftState) (contract.StationView, bool, error) {
	if d.fields == nil {
		return contract.StationView{}, false, nil
	}
	facility = strings.ToUpper(strings.TrimSpace(facility))
	if facility == "" {
		return contract.StationView{}, false, nil
	}
	stations, err := d.At(ctx, facility)
	if err != nil {
		return contract.StationView{}, false, err
	}
	candidates := forRole(stations, role)
	if len(candidates) < 2 {
		// One position, or none. There is nothing here to choose between and
		// the caller already has its answer.
		return contract.StationView{}, false, nil
	}
	// Only the positions open now are named (#1094). Combined, one controller
	// works every sector on the first published frequency, and that is the
	// answer wherever the aircraft is.
	candidates = d.staffed(ctx, facility, role, candidates)
	if len(candidates) == 1 {
		return candidates[0], true, nil
	}
	airport, found, err := d.fields.Airport(ctx, facility)
	if err != nil || !found || airport == nil {
		return contract.StationView{}, false, err
	}
	if chosen, ok := d.byArrivalGate(ctx, *airport, role, candidates, at); ok {
		return chosen, true, nil
	}
	if d.model == nil {
		return contract.StationView{}, false, nil
	}
	where, placed := placeAircraft(*airport, at)
	if !placed {
		return contract.StationView{}, false, nil
	}
	chosen, found, err := d.askSector(ctx, facility, *airport, role, candidates, where)
	if err != nil || !found {
		// A provider that is down, a reply this cannot parse, or a field whose
		// names carry no split. None of them is a reason to say nothing: the
		// caller names the channel it would have named anyway.
		return contract.StationView{}, false, nil
	}
	return chosen, true, nil
}

// forRole is the role's positions, one per distinct frequency, in the order the
// field published them.
//
// Distinct frequencies, because a field that lists one position per runway end
// on one number has published one position as far as a pilot is concerned, and
// asking which of two identical numbers works an aircraft is a question with no
// content.
func forRole(stations []contract.StationView, role contract.Role) []contract.StationView {
	var out []contract.StationView
	seen := map[contract.FrequencyHz]bool{}
	for _, station := range stations {
		if station.Role != role || station.FrequencyHz == 0 || seen[station.FrequencyHz] {
			continue
		}
		seen[station.FrequencyHz] = true
		out = append(out, station)
	}
	return out
}

// aircraftPlace is where the aeroplane is, in the words the question is asked
// in.
type aircraftPlace struct {
	Bearing  string
	Distance string
	OnGround bool
}

// placeAircraft puts the aircraft on the field in words, or reports that it
// cannot be placed at all.
func placeAircraft(airport navdata.Airport, at contract.AircraftState) (aircraftPlace, bool) {
	field := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	position := at.Position()
	if !position.Usable() || !field.Usable() {
		return aircraftPlace{}, false
	}
	meters := metersPerNauticalMile * field.DistanceNM(at.Position())
	if meters > sectorRangeMeters {
		// Far enough away that the field's own split says nothing useful about
		// it. A terminal position twenty miles out is not on anybody's apron.
		return aircraftPlace{}, false
	}
	place := aircraftPlace{OnGround: at.OnGround}
	if meters < centralMeters {
		// No bearing, deliberately.
		//
		// Inside the middle of a big aerodrome a compass direction is noise:
		// an aeroplane 300 metres from Toronto's reference point is in the
		// terminal complex, and "northeast" describes which side of a building
		// it is parked on. Handing that to the model got exactly the answer it
		// invited — Ground North for an aircraft that is plainly Ground
		// Center's — so the close band says where it is and stops.
		place.Distance = "in the middle of the field, close to the reference point"
		return place, true
	}
	point := geo.At(airport.LatitudeDeg, airport.LongitudeDeg)
	place.Bearing = bearingPoints[compassPoint(
		point.BearingTo(geo.At(at.LatitudeDeg, at.LongitudeDeg)))]
	if meters < 3000 {
		place.Distance = "out towards the edge of the field"
	} else {
		place.Distance = "beyond the field boundary"
	}
	return place, true
}

// centralMeters is how close to a field's reference point counts as the middle
// of it rather than one side. Toronto is about four kilometres across and its
// reference point sits between the terminals, so six hundred metres is inside
// the central apron at the largest field this is likely to meet.
const centralMeters = 600

// sectorRangeMeters is how far from a field's reference point its own published
// split is still about. Beyond it the question is which airport, not which
// apron, and that is somebody else's question.
const sectorRangeMeters = 9000

func compassPoint(degrees float64) int {
	step := 360.0 / float64(len(bearingPoints))
	index := int(math.Round(degrees/step)) % len(bearingPoints)
	if index < 0 {
		index += len(bearingPoints)
	}
	return index
}

// askSector puts the question to the model and reads one position out of the
// answer.
func (d *Directory) askSector(ctx context.Context, facility string, airport navdata.Airport,
	role contract.Role, candidates []contract.StationView, where aircraftPlace) (contract.StationView, bool, error) {

	id := d.sectorQuestionID(facility, role, candidates, where)
	if failed, ok := d.failedSectors.Load(id); ok && d.clock().Sub(failed.(time.Time)) < sectorRetry {
		return contract.StationView{}, false, nil
	}
	prompt := sectorPrompt(facility, airport, role, candidates, where)
	response, err := d.model.Invoke(ctx, contract.ModelRequest{
		ID:            id,
		Role:          role,
		Task:          contract.ModelTaskSector,
		PromptVersion: SectorPromptVersion,
		Prompt:        prompt,
	})
	if err != nil {
		if ctx.Err() == nil {
			// The provider's failure, not the caller giving up.
			d.failedSectors.Store(id, d.clock())
		}
		return contract.StationView{}, false, nil
	}
	d.failedSectors.Delete(id)
	return readSector(response.Text, candidates)
}

// sectorRetry is how long a question the provider failed keeps its fallback
// before it is asked again. An answer is cached and a failure was not, so on 6
// December every aircraft at Atlanta asked a provider that was timing out the
// same question again, 55 seconds each, and held its controller for all of it.
const sectorRetry = time.Minute

// sectorQuestionID is what makes this cheap. The model layer fingerprints a
// request by its id, role, task, prompt version and prompt, and caches the
// canonical answer in Redis across instances — so an id built from the question
// rather than from the aircraft means every later aeroplane in the same part of
// the same field is answered without calling the provider at all.
//
// The dataset id is in it because the published names are the dataset's: a
// rebuilt dataset that renames a position is a different question.
func (d *Directory) sectorQuestionID(facility string, role contract.Role,
	candidates []contract.StationView, where aircraftPlace) string {

	channels := make([]string, 0, len(candidates))
	for _, station := range candidates {
		channels = append(channels, fmt.Sprintf("%d", station.FrequencyHz))
	}
	sort.Strings(channels)
	return strings.Join([]string{
		"sector", d.datasetID(), facility, string(role),
		strings.Join(channels, "+"), where.Bearing, where.Distance,
	}, ":")
}

func (d *Directory) datasetID() string {
	if d.version == nil {
		return "unversioned"
	}
	return d.version.Manifest().DatasetID
}

// sectorAnswer is the whole of what the model may say.
type sectorAnswer struct {
	Frequency  spokenNumber `json:"frequency_hz"`
	Confidence float64      `json:"confidence"`
}

// spokenNumber is a frequency however the model chose to write it.
//
// The prompt shows the candidates as "frequency_hz 121900000" and asks for one
// of them back. The configured model answers with a bare JSON number; another
// will quote it, because the schema line asks for a string. Both are the same
// answer, and refusing one of them would have made a prompt the model was
// getting completely right look like a prompt that never worked — which is
// exactly what it looked like for one run of the live suite.
type spokenNumber string

func (n *spokenNumber) UnmarshalJSON(data []byte) error {
	*n = spokenNumber(strings.Trim(strings.TrimSpace(string(data)), `"`))
	return nil
}

// hz is the frequency this names, or nothing. Parsed as a number rather than
// compared as text, so 121900000 and 1.219e+08 are one answer.
func (n *spokenNumber) hz() (contract.FrequencyHz, bool) {
	text := strings.TrimSpace(string(*n))
	if text == "" || text == "null" {
		return 0, false
	}
	value, err := strconv.ParseFloat(text, 64)
	if err != nil || value <= 0 || value > math.MaxUint32*1000 {
		return 0, false
	}
	return contract.FrequencyHz(math.Round(value)), true
}

// sectorConfidence is the gate. Below it the field's names did not actually say
// which position works this aircraft and the caller falls back, which is the
// behaviour that existed before this did.
const sectorConfidence = 0.7

// readSector takes one published position out of the reply, or nothing.
//
// The frequency is what the answer names, rather than an index or a name: an
// index is a number a model will get right by luck, and a name is a string
// comparison against text this console did not write. A frequency that is not
// one of the candidates is not an answer.
func readSector(text string, candidates []contract.StationView) (contract.StationView, bool, error) {
	// The last object rather than the first, because a model that reasons
	// before it answers writes objects in its reasoning.
	objects := contract.JSONObjects(text)
	if len(objects) == 0 {
		return contract.StationView{}, false, nil
	}
	var answer sectorAnswer
	if err := json.Unmarshal([]byte(objects[len(objects)-1]), &answer); err != nil {
		return contract.StationView{}, false, nil
	}
	if answer.Confidence < sectorConfidence {
		return contract.StationView{}, false, nil
	}
	wanted, named := answer.Frequency.hz()
	if !named {
		return contract.StationView{}, false, nil
	}
	for _, station := range candidates {
		if station.FrequencyHz == wanted {
			return station, true, nil
		}
	}
	return contract.StationView{}, false, nil
}

const metersPerNauticalMile = 1852.0
