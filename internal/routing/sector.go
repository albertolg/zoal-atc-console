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
// split in the names it gives them, as Toronto does:
//
//	1053 121900 Ground South
//	1053 121650 Ground North
//	1053 119100 Ground Center
//
// Ground's positions are placed by area first (ground_area.go). The names of
// the rest, and of a Ground no area was found for, are read by a model rather
// than matched against a table of compass points, because fields also name
// positions "Apron Control", "Ramp", "Inner Ground" or "Terminal 3".
//
// Three rules keep it safe. It is asked only where the field publishes several
// different frequencies for the role. It answers about a published fact and
// authorizes nothing: a wrong answer still names a real frequency of the right
// role at the right field, which this console answers on because routing
// assigns a transcript by the frequency the pilot keyed up on. And it fails to
// false, which the caller turns into the channel it would have named anyway.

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

// SectorPromptVersion changes whenever sectorPrompt changes, so a new
// prompt is a new question rather than an old cached answer.
const SectorPromptVersion = "sector-v1"

// bearingPoints is how coarse the question is. The aircraft's position reaches
// the model as one of sixteen compass points and one of three distance bands
// rather than as a coordinate. No field publishes a finer boundary, and a
// coarse question is what makes the answer cacheable: two aircraft on the same
// apron ask the same one.
var bearingPoints = []string{
	"north", "north-northeast", "northeast", "east-northeast",
	"east", "east-southeast", "southeast", "south-southeast",
	"south", "south-southwest", "southwest", "west-southwest",
	"west", "west-northwest", "northwest", "north-northwest",
}

// Working is contract.Sectors.
func (d *Directory) Working(ctx context.Context, query contract.SectorQuery) (contract.StationView, bool, error) {
	if d.fields == nil {
		return contract.StationView{}, false, nil
	}
	facility, role, at := strings.ToUpper(strings.TrimSpace(query.Facility)), query.Role, query.At
	if facility == "" {
		return contract.StationView{}, false, nil
	}
	stations, err := d.At(ctx, facility)
	if err != nil {
		return contract.StationView{}, false, err
	}
	candidates := forRole(stations, role)
	if len(candidates) < 2 {
		// One position, or none: nothing to choose between.
		return contract.StationView{}, false, nil
	}
	if role == contract.RoleApproach {
		// Already told one: that one, open or not.
		if told, ok := d.toldApproach(ctx, query.Flight, candidates); ok {
			return told, true, nil
		}
	}
	if role == contract.RoleDeparture && query.Handoff && query.Cleared != 0 {
		return d.departureByLoad(ctx, facility, query, candidates)
	}
	// Only the positions open now are named. Combined, one controller works
	// every sector on the first published frequency, wherever the aircraft is.
	published := candidates
	candidates = d.staffed(ctx, facility, role, candidates)
	if len(candidates) == 1 {
		return candidates[0], true, nil
	}
	if role == contract.RoleApproach && query.GoAround {
		if last, ok := d.lastApproach(ctx, query.Flight, candidates); ok {
			return last, true, nil
		}
	}
	airport, found, err := d.fields.Airport(ctx, facility)
	if err != nil || !found || airport == nil {
		return contract.StationView{}, false, err
	}
	if chosen, ok := d.byArrivalGate(ctx, *airport, role, candidates, at); ok {
		if query.Handoff {
			chosen = d.handedByLoad(ctx, query.Flight, *airport, candidates, chosen)
		}
		return chosen, true, nil
	}
	if role == contract.RoleGround {
		// The part of the field each position works, with no model to ask.
		if chosen, ok := d.byArea(ctx, facility, *airport, published, candidates, at); ok {
			return chosen, true, nil
		}
	}
	if chosen, ok := d.byName(ctx, facility, *airport, role, candidates, at); ok {
		return chosen, true, nil
	}
	if d.load == nil {
		return contract.StationView{}, false, nil
	}
	// Nothing published says which one works this aircraft, so any of them may.
	return d.quietest(ctx, *airport, candidates), true, nil
}

// byName is the position the field's published names give an aircraft, read by
// the model. It answers nothing for positions published alike, an aircraft too
// far out for the names to say anything about, a provider that is down, a reply
// that cannot be parsed, and names that carry no split.
func (d *Directory) byName(ctx context.Context, facility string, airport navdata.Airport, role contract.Role,
	candidates []contract.StationView, at contract.AircraftState) (contract.StationView, bool) {
	if d.model == nil || oneLabel(airport, candidates) {
		return contract.StationView{}, false
	}
	where, placed := placeAircraft(airport, at)
	if !placed {
		return contract.StationView{}, false
	}
	chosen, found, err := d.askSector(ctx, facility, airport, role, candidates, where)
	return chosen, found && err == nil
}

// forRole is the role's positions, one per distinct frequency, in the order the
// field published them.
//
// Distinct frequencies, because positions listed on one number are one position
// as far as a pilot is concerned.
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
		// Too far away for the field's own split to say anything about it.
		return aircraftPlace{}, false
	}
	place := aircraftPlace{OnGround: at.OnGround}
	if meters < centralMeters {
		// No bearing: in the middle of a large aerodrome a compass direction
		// only says which side of a building the aircraft is parked on, and the
		// model would read it as naming a "North" or "South" position rather
		// than the central one.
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
// of it rather than one side. A large field is about four kilometres across
// with its reference point between the terminals, so 600 m stays inside the
// central apron.
const centralMeters = 600

// sectorRangeMeters is how far from a field's reference point its own published
// split still applies. Beyond it the question is which airport, not which
// apron.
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
// before it is asked again. Answers are cached by the model layer and failures
// are not, so without this every aircraft would wait out the timeout of a
// provider that is down, and hold its controller while it did.
const sectorRetry = time.Minute

// sectorQuestionID identifies the question rather than the aircraft. The model
// layer fingerprints a request by its id, role, task, prompt version and
// prompt, and caches the canonical answer in Redis across instances, so every
// later aircraft in the same part of the same field is answered without calling
// the provider.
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
// of them back. Some models answer with a bare JSON number and others quote it,
// as the schema line does. Both are the same answer.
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

// sectorConfidence is the gate. Below it the field's names did not say which
// position works this aircraft, and the caller falls back.
const sectorConfidence = 0.7

// readSector takes one published position out of the reply, or nothing.
//
// The answer names a frequency rather than an index, which a model can get
// right by luck, or a name, which would need a string comparison against text
// this console did not write. A frequency that is not one of the candidates is
// not an answer.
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
