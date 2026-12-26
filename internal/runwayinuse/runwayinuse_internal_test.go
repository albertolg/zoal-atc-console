package runwayinuse

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/event"
	"github.com/x-z7a/zoal-atc-console/internal/geo"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// shelf is a stored dataset of a few airports, as a console opens one.
type shelf struct {
	navdata.Store
	manifest navdata.Manifest
	chunks   map[string][]byte
}

func (s *shelf) Active(context.Context) (string, bool, error) {
	return s.manifest.DatasetID, true, nil
}

func (s *shelf) Manifest(context.Context, string) (navdata.Manifest, bool, error) {
	return s.manifest, true, nil
}

func (s *shelf) Chunk(_ context.Context, _ string, ref navdata.ChunkRef) ([]byte, bool, error) {
	body, found := s.chunks[ref.Key]
	return body, found, nil
}

func stored(t *testing.T, airports ...*navdata.Airport) *navdata.Dataset {
	t.Helper()
	sources := []navdata.Fingerprint{{Kind: navdata.KindAirports, Label: "test"}}
	s := &shelf{chunks: map[string][]byte{}, manifest: navdata.Manifest{
		DatasetID:     navdata.DatasetID(navdata.Cycle{}, sources),
		ParserVersion: navdata.ParserVersion, SchemaVersion: navdata.SchemaVersion, Sources: sources,
	}}
	put := func(key string, value any) {
		body, ref, err := navdata.EncodeChunk(navdata.KindAirports, key, value)
		require.NoError(t, err)
		s.chunks[key] = body
		s.manifest.Chunks = append(s.manifest.Chunks, ref)
	}
	index := []navdata.AirportSummary{}
	for _, airport := range airports {
		put(airport.ICAO, airport)
		index = append(index, navdata.AirportSummary{ICAO: airport.ICAO})
	}
	put("index", map[string]any{"airports": index})
	dataset, err := navdata.Open(t.Context(), s)
	require.NoError(t, err)
	return dataset
}

// pearson is Toronto with a flow for each half of the compass.
func pearson() *navdata.Airport {
	airport := toronto()
	airport.Flows[0].Winds = []navdata.FlowWind{{FromDeg: 330, ToDeg: 150}}
	airport.Flows = append(airport.Flows, navdata.Flow{Name: "SW Flow", Winds: []navdata.FlowWind{{FromDeg: 150, ToDeg: 330}},
		Runways: []navdata.FlowRule{
			{Runway: "23", FrequencyHz: 128800000, Operations: []string{"arrivals", "departures"}},
			{Runway: "24R", FrequencyHz: 127575000, Operations: []string{"departures"}},
		}})
	return airport
}

// sky is the latest observation, which a test moves on.
type sky struct {
	observation contract.Observation
	reported    bool
	fail        error
}

func (s *sky) Observed(context.Context, string) (contract.Observation, bool, error) {
	return s.observation, s.reported, s.fail
}

func reporting(minute, from, speed int) *sky {
	return &sky{observation: windAt(minute, from, speed), reported: true}
}

// journal is a stream somebody else reads.
type journal struct {
	streams   []string
	envelopes []event.Envelope
	fail      error
}

func (j *journal) Publish(_ context.Context, stream string, envelope event.Envelope) (string, error) {
	if j.fail != nil {
		return "", j.fail
	}
	j.streams, j.envelopes = append(j.streams, stream), append(j.envelopes, envelope)
	return "1-0", nil
}

func fields(t *testing.T, weather contract.Weather, decisions Decisions, cfg Config, airports ...*navdata.Airport) *Fields {
	t.Helper()
	f, err := New(stored(t, airports...), weather, decisions, cfg, nil)
	require.NoError(t, err)
	return f
}

func TestAConsoleMissingWhatDecidesARunwayIsRefused(t *testing.T) {
	dataset := stored(t)
	for name, build := range map[string]func() (*Fields, error){
		"no dataset":      func() (*Fields, error) { return New(nil, &sky{}, &memoryDecisions{}, Config{}, nil) },
		"no observations": func() (*Fields, error) { return New(dataset, nil, &memoryDecisions{}, Config{}, nil) },
		"no decisions":    func() (*Fields, error) { return New(dataset, &sky{}, nil, Config{}, nil) },
	} {
		t.Run(name, func(t *testing.T) {
			_, err := build()
			assert.Error(t, err)
		})
	}
}

// The field has one runway in use, and an aircraft asking gets the runway of
// that configuration for what it is doing, with the frequency published for it.
func TestTheFieldsRunwayAndTheAircraftsComeFromOneFlow(t *testing.T) {
	f := fields(t, reporting(0, 60, 12), &memoryDecisions{}, Config{}, pearson())

	field, found, err := f.InUse(t.Context(), "cyyz", contract.RunwayQuery{})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "05", field.Runway)
	assert.Equal(t, "NE Flow", field.Flow)
	assert.Equal(t, contract.FrequencyHz(128800000), field.DepartureFrequencyHz)

	rampH := geo.At(43.682352, -79.599087)
	departure, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{Operation: contract.RunwayDeparture, Position: &rampH})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "06L", departure.Runway)
	assert.Equal(t, "NE Flow", departure.Flow)
	assert.Equal(t, contract.FrequencyHz(127575000), departure.DepartureFrequencyHz, "06L's own departure position")

	arrival, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{Operation: contract.RunwayArrival, Runway: "06R", FlightID: "ACA1"})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "06R", arrival.Runway)
	assert.Equal(t, contract.FrequencyHz(128800000), arrival.DepartureFrequencyHz, "an arrival does not change who departures call")
}

// The type is what a flow's published classes are weighed against, through
// whatever the console was given to classify it.
func TestAHeavyIsNotSentToARunwayPublishedForProps(t *testing.T) {
	airport := pearson()
	airport.Flows[0].Runways[1].Classes = []string{"props"}
	f := fields(t, reporting(0, 60, 12), &memoryDecisions{}, Config{Classes: func(_ context.Context, designator string) string {
		return map[string]string{"B77W": "heavy", "C172": "props"}[designator]
	}}, airport)
	rampH := geo.At(43.682352, -79.599087)
	for designator, runway := range map[string]string{" B77W ": "05", "C172": "06L"} {
		inUse, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{
			Operation: contract.RunwayDeparture, Position: &rampH, AircraftType: designator})
		require.NoError(t, err)
		require.True(t, found)
		assert.Equal(t, runway, inUse.Runway, designator)
	}
}

func TestAFieldWithNothingToChooseFromHasNoRunwayInUse(t *testing.T) {
	decisions := &memoryDecisions{}
	silent := fields(t, &sky{}, decisions, Config{}, pearson(), &navdata.Airport{ICAO: "CXXX"})
	for icao, why := range map[string]string{
		"KJFK": "a field the dataset does not have",
		"CXXX": "a field with no runways",
		"CYYZ": "a field nobody has observed",
	} {
		_, found, err := silent.InUse(t.Context(), icao, contract.RunwayQuery{Operation: contract.RunwayDeparture})
		require.NoError(t, err)
		assert.False(t, found, why)
	}
	assert.Zero(t, decisions.revision, "and nothing was recorded for any of them")
}

// A report that expires does not close the runway everybody is using.
func TestAFieldKeepsItsRunwayWhenTheReportExpires(t *testing.T) {
	weather := reporting(0, 240, 12)
	f := fields(t, weather, &memoryDecisions{}, Config{}, pearson())
	_, _, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
	require.NoError(t, err)

	weather.observation, weather.reported = contract.Observation{}, false
	inUse, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "23", inUse.Runway)
}

// refusing cannot be read, or cannot be written.
type refusing struct {
	memoryDecisions
	read, write error
}

func (r *refusing) Decided(ctx context.Context, icao string) (Decision, int64, bool, error) {
	if r.read != nil {
		return Decision{}, 0, false, r.read
	}
	return r.memoryDecisions.Decided(ctx, icao)
}

func (r *refusing) Decide(context.Context, string, int64, Decision) (bool, error) {
	return false, r.write
}

// A runway answered from a failed read could disagree with the one every other
// console is using, so the failure is said instead.
func TestARunwayThatCouldNotBeDecidedIsAnError(t *testing.T) {
	down := errors.New("redis is down")
	blind := reporting(0, 60, 12)
	blind.fail = down
	for name, one := range map[string]struct {
		weather   contract.Weather
		decisions Decisions
	}{
		"the weather cannot be read":      {blind, &memoryDecisions{}},
		"the decision cannot be read":     {reporting(0, 60, 12), &refusing{read: down}},
		"the decision cannot be recorded": {reporting(0, 60, 12), &refusing{write: down}},
	} {
		t.Run(name, func(t *testing.T) {
			_, found, err := fields(t, one.weather, one.decisions, Config{}, pearson()).
				InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
			require.ErrorIs(t, err, down)
			assert.False(t, found)
		})
	}
}

// A console that loses every race still answers the aircraft in front of it,
// and announces nothing, because it recorded nothing.
func TestAConsoleThatNeverWinsTheRaceStillAnswers(t *testing.T) {
	announced := 0
	f := fields(t, reporting(0, 60, 12), &refusing{}, Config{Changed: func(context.Context, Change) { announced++ }}, pearson())
	inUse, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "05", inUse.Runway)
	assert.Zero(t, announced)
}

// Two consoles on one record: the field turning is one event, whichever of
// them weighed the report first.
func TestAFieldTurningRoundIsPublishedOnce(t *testing.T) {
	weather, decisions, stream := reporting(0, 60, 12), &memoryDecisions{}, &journal{}
	cfg := Config{Changed: PublishChanges(stream, nil)}
	consoles := []*Fields{fields(t, weather, decisions, cfg, pearson()), fields(t, weather, decisions, cfg, pearson())}
	ask := func(runway string) {
		for _, console := range consoles {
			inUse, found, err := console.InUse(t.Context(), "cyyz", contract.RunwayQuery{})
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, runway, inUse.Runway)
		}
	}
	ask("05")
	assert.Empty(t, stream.envelopes, "a first decision is not a change")

	weather.observation = windAt(30, 240, 15)
	ask("23")
	require.Len(t, stream.envelopes, 1)
	assert.Equal(t, []string{"field-runway-changed"}, stream.streams)
	turned := stream.envelopes[0]
	change, ok := event.Read[Change](turned, event.TypeFieldRunwayChanged)
	require.True(t, ok)
	assert.Equal(t, "CYYZ", change.Airport)
	assert.Equal(t, "05", change.From)
	assert.Equal(t, "23", change.To)
	assert.Equal(t, "SW Flow", change.Flow)
	assert.True(t, change.At.Equal(weather.observation.ObservedAt))
	assert.Equal(t, change.ID(), turned.ID, "the change's own identity, so a repeat is deduplicated")
	assert.True(t, turned.OccurredAt.Equal(time.Date(2026, 11, 29, 14, 30, 0, 0, time.UTC)))
}

// The decision stands though nobody could be warned of it.
func TestAChangeThatCannotBePublishedStillTurnsTheField(t *testing.T) {
	weather, decisions := reporting(0, 60, 12), &memoryDecisions{}
	f := fields(t, weather, decisions, Config{Changed: PublishChanges(&journal{fail: errors.New("full")}, nil)}, pearson())
	_, _, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
	require.NoError(t, err)

	weather.observation = windAt(30, 240, 15)
	inUse, found, err := f.InUse(t.Context(), "CYYZ", contract.RunwayQuery{})
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "23", inUse.Runway)
	assert.Equal(t, "23", decisions.decision.Ident)
}

// apt.dat's words for a type. Weight comes before the engine: a 777 is a
// heavy and not one of the jets.
func TestATypeIsClassedByItsWakeAndThenItsEngine(t *testing.T) {
	wake := contract.WakeCategoriesFunc(func(_ context.Context, designator string) (contract.WakeCategory, bool) {
		category, found := map[string]contract.WakeCategory{
			"A388": contract.WakeSuper, "B77W": contract.WakeHeavy, "A320": contract.WakeMedium,
		}[designator]
		return category, found
	})
	sizes := contract.AircraftSizesFunc(func(_ context.Context, designator string) (contract.AircraftSize, bool) {
		engine, found := map[string]string{
			"A388": "jet", "B77W": "jet", "A320": "jet", "DH8D": "turboprop", "C172": "piston", "EC35": "turboshaft", "GLID": "none",
		}[designator]
		return contract.AircraftSize{Engine: engine}, found
	})
	classes := AircraftClasses(wake, sizes)
	for designator, class := range map[string]string{
		"A388": "heavy", "B77W": "heavy", "A320": "jets", "DH8D": "turboprops", "C172": "props", "EC35": "helos",
		"GLID": "", "ZZZZ": "",
	} {
		assert.Equal(t, class, classes(t.Context(), designator), designator)
	}
	assert.Equal(t, "heavy", AircraftClasses(wake, nil)(t.Context(), "B77W"))
	assert.Empty(t, AircraftClasses(wake, nil)(t.Context(), "A320"), "a medium with no known engine is not guessed at")
	assert.Equal(t, "jets", AircraftClasses(nil, sizes)(t.Context(), "B77W"))
}

// A flow that names a frequency only on a use that does not depart still says
// who works the chosen runway, and says nothing about another runway.
func TestAFrequencyOnTheChosenRunwayAnswersWhereNoDepartureUseNamesOne(t *testing.T) {
	flows := []navdata.Flow{{Name: "West", Runways: []navdata.FlowRule{
		{Runway: "24R", FrequencyHz: 120425000, Operations: []string{"arrivals"}},
		{Runway: "24L", Operations: []string{"departures"}},
	}}}
	assert.Equal(t, contract.FrequencyHz(120425000), departureFrequency(flows, "West", "24R"))
	assert.Zero(t, departureFrequency(flows, "West", "24L"))
}
