package routing_test

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// Toronto's published positions: three Ground positions on three frequencies,
// split by name.
//
//	1053 121900 Ground South
//	1053 121650 Ground North
//	1053 119100 Ground Center
//	1056 128800 Departures
//	1056 127575 Departures
//
// Both departure sectors are published under the same word, so those names
// carry no split and the answer has to be that there is none.

const (
	yyzLat = 43.6772
	yyzLon = -79.6306
)

type toronto struct{ published }

func (*toronto) Airport(_ context.Context, icao string) (*navdata.Airport, bool, error) {
	if strings.ToUpper(icao) != "CYYZ" {
		return nil, false, nil
	}
	return &navdata.Airport{
		ICAO: "CYYZ", Name: "Toronto Lester B Pearson Intl",
		LatitudeDeg: yyzLat, LongitudeDeg: yyzLon, ElevationFt: 569,
	}, true, nil
}

func (*toronto) Manifest() navdata.Manifest {
	return navdata.Manifest{DatasetID: "test-dataset"}
}

func pearson(more ...navdata.PublishedStation) *toronto {
	return &toronto{dataset(append([]navdata.PublishedStation{
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121650000, Name: "Ground North"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 119100000, Name: "Ground Center"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 128800000, Name: "Departures"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleDeparture, FrequencyHz: 127575000, Name: "Departures"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118350000, Name: "Tower South"},
	}, more...)...)}
}

// answering is a model that replies with one frequency, and records what it was
// asked so the question itself can be tested.
type answering struct {
	reply      string
	confidence float64
	prompts    []string
	ids        []string
	calls      int
	bare       bool
	fenced     bool
	fail       error
}

func (a *answering) Invoke(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
	a.calls++
	a.prompts = append(a.prompts, request.Prompt)
	a.ids = append(a.ids, request.ID)
	if a.fail != nil {
		return contract.ModelResponse{}, a.fail
	}
	body, err := json.Marshal(map[string]any{
		"frequency_hz": a.reply, "confidence": a.confidence,
	})
	if a.fenced {
		return contract.ModelResponse{
			RequestID: request.ID, Task: request.Task,
			Text:     fmt.Sprintf("```json\n{\"frequency_hz\": %s, \"confidence\": %v}\n```", a.reply, a.confidence),
			Provider: "test", Model: "sector", CompletedAt: time.Now(),
		}, nil
	}
	if a.bare {
		// A JSON number, not the string the schema line asks for.
		body = []byte(fmt.Sprintf(`{"frequency_hz": %s, "confidence": %v}`, a.reply, a.confidence))
		err = nil
	}
	if err != nil {
		return contract.ModelResponse{}, err
	}
	return contract.ModelResponse{
		RequestID: request.ID, Task: request.Task, Text: string(body),
		Provider: "test", Model: "sector", CompletedAt: time.Now(),
	}, nil
}

func sectored(t *testing.T, model contract.LanguageModel) *routing.Directory {
	t.Helper()
	d, err := routing.NewDirectory(pearson(), routing.DirectoryConfig{SectorModel: model})
	require.NoError(t, err)
	return d
}

// twoTowers is Toronto with both of its Tower positions. Ground's positions are
// placed by area with no model (ground_area_test.go); a Tower's names are still
// read by one, so the tests of the question are about Tower.
func twoTowers() *toronto {
	return pearson(navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118700000, Name: "Tower North"})
}

func towered(t *testing.T, model contract.LanguageModel) *routing.Directory {
	t.Helper()
	d, err := routing.NewDirectory(twoTowers(), routing.DirectoryConfig{SectorModel: model})
	require.NoError(t, err)
	return d
}

// A point that many metres on the given bearing from the field, which is how
// these place an aircraft on one end of Toronto or the other.
func offField(bearingDeg, meters float64, onGround bool) contract.AircraftState {
	const metersPerDegreeLat = 111320.0
	north := meters * cosDeg(bearingDeg) / metersPerDegreeLat
	east := meters * sinDeg(bearingDeg) / (metersPerDegreeLat * cosDeg(yyzLat))
	return contract.AircraftState{
		LatitudeDeg: yyzLat + north, LongitudeDeg: yyzLon + east, OnGround: onGround,
	}
}

func TestTheSouthApronIsGroundSouth(t *testing.T) {
	model := &answering{reply: "121900000", confidence: 0.92}
	station, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround, At: offField(180, 1500, true)})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.FrequencyHz(121900000), station.FrequencyHz)
	assert.Equal(t, "Ground South", station.Name)
	assert.Zero(t, model.calls, "a compass word in a Ground position's name needs no model")
}

// What the model is actually asked. The published names go in verbatim, and
// where the aeroplane is arrives as words rather than as coordinates.
func TestTheQuestionCarriesThePublishedNamesAndAPlace(t *testing.T) {
	model := &answering{reply: "118700000", confidence: 0.9}
	_, _, err := towered(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(0, 1500, true)})
	require.NoError(t, err)
	require.Len(t, model.prompts, 1)

	prompt := model.prompts[0]
	assert.Contains(t, prompt, `"Tower South"`)
	assert.Contains(t, prompt, `"Tower North"`)
	assert.Contains(t, prompt, "118350000")
	assert.Contains(t, prompt, "on the ground")
	assert.Contains(t, prompt, "north of the airport reference point")
	assert.NotContains(t, prompt, fmt.Sprintf("%f", yyzLat),
		"the geometry is done before the question, not inside it")
}

// Two aircraft in the same part of the same field ask one question. The id the
// model layer fingerprints is built from the question rather than from the
// aeroplane, which is what keeps a provider off the path of every handoff.
func TestTheSameCornerOfTheFieldAsksTheSameQuestion(t *testing.T) {
	model := &answering{reply: "118350000", confidence: 0.92}
	d := towered(t, model)
	_, _, err := d.Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(182, 1400, true)})
	require.NoError(t, err)
	_, _, err = d.Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(178, 1600, true)})
	require.NoError(t, err)

	require.Len(t, model.ids, 2)
	assert.Equal(t, model.ids[0], model.ids[1],
		"one cached answer serves both, because the id is the question")
	assert.Contains(t, model.ids[0], "test-dataset", "and a rebuilt dataset asks again")
	assert.Contains(t, model.ids[0], "CYYZ")
	assert.Contains(t, model.ids[0], "tower")
}

// The other end of the field is a different question.
func TestTheOtherEndOfTheFieldAsksADifferentQuestion(t *testing.T) {
	model := &answering{reply: "118350000", confidence: 0.92}
	d := towered(t, model)
	_, _, err := d.Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err)
	_, _, err = d.Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(0, 1500, true)})
	require.NoError(t, err)

	require.Len(t, model.ids, 2)
	assert.NotEqual(t, model.ids[0], model.ids[1])
}

// Toronto publishes both departure sectors as "Departures". The model reports
// no split with a low confidence, and that is no answer.
func TestNamesThatCarryNoSplitAnswerNothing(t *testing.T) {
	model := &answering{reply: "128800000", confidence: 0.1}
	_, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleDeparture, At: offField(90, 2000, false)})
	require.NoError(t, err)
	assert.False(t, found, "the caller falls back to the channel it would have named")
}

// A frequency that is not one of the published candidates is not an answer,
// however confidently it was said.
func TestAFrequencyThatIsNotPublishedIsNotAnAnswer(t *testing.T) {
	model := &answering{reply: "124025000", confidence: 0.99}
	_, found, err := towered(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err)
	assert.False(t, found)
}

// A provider that is down is not an error a controller has to handle: the
// caller has its fallback.
func TestAProviderThatFailsCostsNothing(t *testing.T) {
	model := &answering{fail: fmt.Errorf("ollama unreachable")}
	_, found, err := towered(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err, "a controller never sees this as a failure")
	assert.False(t, found)
}

// One position for the role is not a question, so nothing is asked.
func TestOnePositionIsNeverAskedAbout(t *testing.T) {
	model := &answering{reply: "118350000", confidence: 0.99}
	_, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err)
	assert.False(t, found)
	assert.Zero(t, model.calls, "no provider call at an ordinary field")
}

// With no model configured, nothing is asked.
func TestNoModelAsksNobody(t *testing.T) {
	d, err := routing.NewDirectory(twoTowers(), routing.DirectoryConfig{})
	require.NoError(t, err)
	_, found, err := d.Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err)
	assert.False(t, found)
}

// The field's own split says nothing about an aircraft well away from it.
func TestAnAircraftWellAwayFromTheFieldIsNotPlaced(t *testing.T) {
	model := &answering{reply: "121900000", confidence: 0.92}
	_, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround, At: offField(180, 40000, false)})
	require.NoError(t, err)
	assert.False(t, found)
	assert.Zero(t, model.calls)
}

// The positions this console must never treat as a location.
func TestABrokenPositionIsNotPlaced(t *testing.T) {
	model := &answering{reply: "121900000", confidence: 0.92}
	for _, broken := range []contract.AircraftState{
		{LatitudeDeg: 0, LongitudeDeg: 0, OnGround: true},
		{},
	} {
		_, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleGround, At: broken})
		require.NoError(t, err)
		assert.False(t, found)
	}
	assert.Zero(t, model.calls)
}

// A field the dataset does not have cannot place an aircraft.
func TestAnUnknownFieldAnswersNothing(t *testing.T) {
	model := &answering{reply: "121900000", confidence: 0.92}
	_, found, err := sectored(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYOW", Role: contract.RoleGround, At: offField(180, 1500, true)})
	require.NoError(t, err)
	assert.False(t, found)
	assert.Zero(t, model.calls)
}

func cosDeg(degrees float64) float64 { return math.Cos(degrees * math.Pi / 180) }
func sinDeg(degrees float64) float64 { return math.Sin(degrees * math.Pi / 180) }

// Some models answer with a bare number rather than the quoted string the
// schema line asks for.
func TestAFrequencyAnsweredAsANumberIsTheSameAnswer(t *testing.T) {
	model := &answering{reply: "118350000", confidence: 1.0, bare: true}
	station, found, err := towered(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.FrequencyHz(118350000), station.FrequencyHz)
}

// A reply fenced in markdown is still read, because the object is found by its
// braces.
func TestAFencedReplyIsStillRead(t *testing.T) {
	model := &answering{reply: "118700000", confidence: 0.95, fenced: true}
	station, found, err := towered(t, model).Working(context.Background(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(0, 1500, true)})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.FrequencyHz(118700000), station.FrequencyHz)
}

// A question the provider failed keeps its fallback for a while; another
// question is still asked.
func TestAQuestionTheProviderFailedIsNotAskedAgainAtOnce(t *testing.T) {
	model := &answering{fail: fmt.Errorf("deadline exceeded")}
	directory := towered(t, model)
	for range 3 {
		_, found, err := directory.Working(t.Context(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
		require.NoError(t, err)
		assert.False(t, found)
	}
	assert.Equal(t, 1, model.calls)

	_, _, err := directory.Working(t.Context(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(0, 1500, true)})
	require.NoError(t, err)
	assert.Equal(t, 2, model.calls, "the other end of the field is another question")
}

// A caller that gave up says nothing about the provider.
func TestAQuestionItsCallerAbandonedIsAskedAgain(t *testing.T) {
	model := &answering{fail: context.Canceled}
	directory := towered(t, model)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	_, _, _ = directory.Working(ctx, contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	_, _, _ = directory.Working(t.Context(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(180, 1500, true)})
	assert.Equal(t, 2, model.calls)
}

// Inside the terminal complex a compass point only says which side of a
// building the aircraft is parked on, so the question leaves it out.
func TestAnAircraftInTheMiddleOfTheFieldIsGivenNoCompassPoint(t *testing.T) {
	model := &answering{reply: "118350000", confidence: 0.9}
	station, found, err := towered(t, model).Working(t.Context(), contract.SectorQuery{Facility: "CYYZ", Role: contract.RoleTower, At: offField(45, 300, true)})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "Tower South", station.Name)
	require.Len(t, model.prompts, 1)
	assert.Contains(t, model.prompts[0], "in the middle of the field")
	assert.NotContains(t, model.prompts[0], "northeast")
}
