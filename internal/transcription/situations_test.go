package transcription

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flight"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// library is a stored dataset of the airports it is given. An airport with no
// name is one the dataset lists and lost the chunk of. Only the reading half of
// the store is here, because nothing in these tests builds.
type library struct {
	navdata.Store
	manifest navdata.Manifest
	chunks   map[string][]byte
}

func (l *library) Manifest(context.Context, string) (navdata.Manifest, bool, error) {
	return l.manifest, true, nil
}

func (l *library) Chunk(_ context.Context, _ string, ref navdata.ChunkRef) ([]byte, bool, error) {
	body, found := l.chunks[ref.Key]
	return body, found, nil
}

func datasetOf(t *testing.T, airports ...navdata.Airport) *navdata.Dataset {
	t.Helper()
	sources := []navdata.Fingerprint{{Kind: navdata.KindAirports, Path: "apt.dat", SHA256: "test"}}
	store := &library{chunks: map[string][]byte{}, manifest: navdata.Manifest{
		DatasetID: navdata.DatasetID(navdata.Cycle{}, sources), Sources: sources,
		ParserVersion: navdata.ParserVersion, SchemaVersion: navdata.SchemaVersion,
	}}
	put := func(key string, value any, lost bool) {
		body, ref, err := navdata.EncodeChunk(navdata.KindAirports, key, value)
		require.NoError(t, err)
		store.manifest.Chunks = append(store.manifest.Chunks, ref)
		if !lost {
			store.chunks[key] = body
		}
	}
	index := map[string][]navdata.AirportSummary{"airports": {}}
	for _, airport := range airports {
		index["airports"] = append(index["airports"], navdata.AirportSummary{ICAO: airport.ICAO, Name: airport.Name})
		put(airport.ICAO, airport, airport.Name == "")
	}
	put("index", index, false)
	dataset, err := navdata.OpenDataset(t.Context(), store, store.manifest.DatasetID)
	require.NoError(t, err)
	return dataset
}

// positions is what the fields publish, and where they are.
type positions struct {
	stations []navdata.PublishedStation
	fields   []navdata.AirportSummary
	err      error
}

func (p *positions) PublishedStations(_ context.Context, icaos ...string) ([]navdata.PublishedStation, error) {
	var out []navdata.PublishedStation
	for _, station := range p.stations {
		if len(icaos) == 0 || station.Airport == icaos[0] {
			out = append(out, station)
		}
	}
	return navdata.IdentifyStations(out), p.err
}

func (p *positions) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return p.fields, p.err
}

func directoryOf(t *testing.T, published *positions) *routing.Directory {
	t.Helper()
	directory, err := routing.NewDirectory(published, routing.DirectoryConfig{})
	require.NoError(t, err)
	return directory
}

// plans is the plan every flight filed.
type plans struct {
	plan flightplan.Plan
	err  error
}

func (p *plans) Get(context.Context, string) (flightplan.Plan, bool, error) {
	return p.plan, p.plan.Destination != "", p.err
}

// telephony is the one operator these flights belong to.
type telephony struct{}

func (*telephony) Telephony(designator string) (string, bool) {
	return "AIR CANADA", designator == "ACA"
}

func runway(ends ...string) contract.Surface {
	var out contract.Runway
	for _, ident := range ends {
		out.Ends = append(out.Ends, contract.RunwayEnd{Ident: ident})
	}
	return contract.Surface{Runways: []contract.Runway{out}}
}

func toronto() navdata.Airport {
	return navdata.Airport{ICAO: "CYYZ", City: "Toronto", Name: "Lester B Pearson Intl", Surface: runway("05", "23"),
		Procedures: []contract.Procedure{{Kind: contract.ProcedureSID, Ident: "DEDKI5"}}}
}

func montreal() navdata.Airport {
	return navdata.Airport{ICAO: "CYUL", City: "Montreal", Name: "Pierre Elliott Trudeau Intl", Surface: runway("06L", "24R"),
		Procedures: []contract.Procedure{{Kind: contract.ProcedureSTAR, Ident: "HABBS7"}}}
}

func ontarioAndQuebec() *positions {
	return &positions{stations: []navdata.PublishedStation{
		{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
		{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118350000, Name: "TWR"},
		{Airport: "CYUL", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Montreal Ground"},
	}}
}

// aca21 is parked at one end or the other of its flight from Toronto to
// Montreal.
func aca21(at string) *flying {
	return &flying{records: []flight.Record{{ID: "flight-1", Callsign: " aca21 ", AirportID: at,
		Ownship: contract.AircraftState{OnGround: true}}}}
}

func torontoToMontreal() *plans {
	return &plans{plan: flightplan.Plan{Origin: "CYYZ", Destination: "CYUL", Route: "DEDKI5 MIGLO HABBS7"}}
}

// Everything the console holds about the flight that a model of English does
// not, for the channel the pilot is on.
func TestADepartureIsPrimedWithBothEndsOfItsFlight(t *testing.T) {
	situations := NewSituations(aca21("CYYZ"), SituationsConfig{
		Plans: torontoToMontreal(), Dataset: datasetOf(t, toronto(), montreal()),
		Directory: directoryOf(t, ontarioAndQuebec()), Telephony: &telephony{},
	})
	got, err := situations.Situation(t.Context(), "flight-1", 121900000)
	require.NoError(t, err)
	assert.Equal(t, "ACA21", got.Callsign)
	assert.Equal(t, "AIR CANADA", got.Telephony)
	assert.Equal(t, "Ground South", got.Station, "the position on the channel they keyed")
	assert.Subset(t, got.Stations, []string{"Ground South", "Tower"}, "with the next one, whose channel is read back")
	assert.Subset(t, got.Frequencies, []string{"121.9", "118.35"})
	assert.NotContains(t, got.Stations, "Montreal Ground")
	assert.Equal(t, []string{"Toronto", "Lester B Pearson Intl", "Montreal", "Pierre Elliott Trudeau Intl"}, got.Places)
	assert.Equal(t, []string{"05", "23", "06L", "24R"}, got.Runways)
	assert.Equal(t, []string{"DEDKI5 departure", "MIGLO", "HABBS7 arrival"}, got.Route)
}

// On arrival the field left behind is still a place to name, and its runways
// are no longer any the pilot will be given.
func TestAnArrivalIsNotPrimedWithTheRunwaysItLeft(t *testing.T) {
	situations := NewSituations(aca21("CYUL"), SituationsConfig{
		Plans: torontoToMontreal(), Dataset: datasetOf(t, toronto(), montreal()),
		Directory: directoryOf(t, ontarioAndQuebec()),
	})
	got, err := situations.Situation(t.Context(), "flight-1", 121900000)
	require.NoError(t, err)
	assert.Equal(t, "Montreal Ground", got.Station)
	assert.Equal(t, []string{"06L", "24R"}, got.Runways)
	assert.Contains(t, got.Places, "Toronto")
}

// sentTo is a pilot told to contact a position.
type sentTo struct {
	station string
	channel contract.FrequencyHz
}

func (*sentTo) HandedTo(context.Context, string) (contract.Role, bool, error) { return "", false, nil }
func (s *sentTo) HandedContact(context.Context, string) (string, contract.FrequencyHz, error) {
	return s.station, s.channel, nil
}
func (*sentTo) WorkedStations(context.Context, string) ([]string, error) { return nil, nil }

// Incheon and Gimpo publish Seoul Approach on one channel. After a handoff
// into Incheon the prompt names Incheon, because that is who routing gives the
// turn to; it used to name the field the simulator thought nearest.
func TestThePromptNamesTheStationThePilotWasSentTo(t *testing.T) {
	const approach contract.FrequencyHz = 119750000
	seoul := &positions{
		stations: []navdata.PublishedStation{
			{Airport: "RKSI", Role: contract.RoleApproach, FrequencyHz: approach, Name: "Incheon Approach"},
			{Airport: "RKSS", Role: contract.RoleApproach, FrequencyHz: approach, Name: "Gimpo Approach"},
		},
		fields: []navdata.AirportSummary{
			{ICAO: "RKSI", LatitudeDeg: 37.469, LongitudeDeg: 126.451},
			{ICAO: "RKSS", LatitudeDeg: 37.558, LongitudeDeg: 126.791},
		},
	}
	overGimpo := &flying{records: []flight.Record{{ID: "flight-1", AirportID: "RKSS",
		Ownship: contract.AircraftState{LatitudeDeg: 37.55, LongitudeDeg: 126.78, AltitudeFtMSL: 6000}}}}
	got, err := NewSituations(overGimpo, SituationsConfig{
		Directory: directoryOf(t, seoul), Handoffs: &sentTo{station: "RKSI_APP", channel: approach},
	}).Situation(t.Context(), "flight-1", approach)
	require.NoError(t, err)
	assert.Equal(t, "Incheon Approach", got.Station)
	assert.Contains(t, got.Stations, "Incheon Approach", "and the positions are that field's")
	assert.NotContains(t, got.Stations, "Gimpo Approach")
}

// A console with no navdata, no plans and no telephony still knows the
// callsign, and a field the dataset has never heard of is left out.
func TestAPromptIsMadeOfWhateverIsKnown(t *testing.T) {
	got, err := NewSituations(aca21("CYYZ"), SituationsConfig{}).Situation(t.Context(), "flight-1", 121900000)
	require.NoError(t, err)
	assert.Equal(t, Situation{Callsign: "ACA21"}, got)

	got, err = NewSituations(aca21("CYYZ"), SituationsConfig{
		Plans: torontoToMontreal(), Dataset: datasetOf(t, montreal()),
	}).Situation(t.Context(), "flight-1", 0)
	require.NoError(t, err)
	assert.Equal(t, []string{"Montreal", "Pierre Elliott Trudeau Intl"}, got.Places)
	assert.Equal(t, []string{"DEDKI5", "MIGLO", "HABBS7 arrival"}, got.Route)
}

// A source that failed is an error and not a thinner situation: the pusher
// would send the thinner prompt over the good one the cockpit already has.
func TestASituationThatCouldNotBeReadIsNotASmallerOne(t *testing.T) {
	down := errors.New("redis down")
	lost := toronto()
	lost.Name = ""
	unlisted, unfiled, unpublished := aca21("CYYZ"), torontoToMontreal(), ontarioAndQuebec()
	unlisted.err, unfiled.err, unpublished.err = down, down, down
	for name, tc := range map[string]struct {
		flights *flying
		cfg     SituationsConfig
		channel contract.FrequencyHz
	}{
		"the flight":        {unlisted, SituationsConfig{}, 0},
		"the plan":          {aca21("CYYZ"), SituationsConfig{Plans: unfiled}, 0},
		"who was called":    {aca21("CYYZ"), SituationsConfig{Directory: directoryOf(t, unpublished)}, 121900000},
		"the field's seats": {aca21("CYYZ"), SituationsConfig{Directory: directoryOf(t, unpublished)}, 0},
		"the airport":       {aca21("CYYZ"), SituationsConfig{Dataset: datasetOf(t, lost)}, 0},
	} {
		t.Run(name, func(t *testing.T) {
			got, err := NewSituations(tc.flights, tc.cfg).Situation(t.Context(), "flight-1", tc.channel)
			require.Error(t, err)
			assert.Equal(t, Situation{}, got)
		})
	}
}

// A long-haul plan's navlog is a hundred points. The first ones are kept and
// the rest left out, so they do not crowd everything else from the prompt.
func TestALongNavlogIsCutShort(t *testing.T) {
	plan := flightplan.Plan{Origin: "CYYZ", Destination: "EGLL"}
	for letter := 'A'; letter <= 'Z'; letter++ {
		plan.Fixes = append(plan.Fixes, flightplan.Fix{Ident: "FIX" + string(letter)})
	}
	route := filedRoute(plan, nil)
	require.Len(t, route, routeFixLimit)
	assert.Equal(t, "FIXA", route[0])
}

// The plan AC21 filed from Toronto to Montreal, whose SID and STAR the generic
// prompt heard as "Delta Echo Delta Kilo India 5" and "HA BBS7".
func TestTheFiledRouteIsSaidAsProcedures(t *testing.T) {
	plan := flightplan.Plan{
		Origin: "CYYZ", Destination: "CYUL", Route: "DEDKI5 MIGLO/N0450F330 DCT HABBS7",
		Fixes: []flightplan.Fix{{Ident: "DEDKI"}, {Ident: "MIGLO"}, {Ident: "HABBS"}, {Ident: "CYUL"}},
	}
	airports := map[string]*navdata.Airport{
		"CYYZ": {Procedures: []contract.Procedure{{Kind: contract.ProcedureSID, Ident: "DEDKI5"}}},
		"CYUL": {Procedures: []contract.Procedure{{Kind: contract.ProcedureSTAR, Ident: "HABBS7"}}},
	}
	assert.Equal(t, []string{
		"DEDKI5 departure", "MIGLO", "HABBS7 arrival", "DEDKI", "MIGLO", "HABBS",
	}, filedRoute(plan, airports))
}

// A field the dataset does not know still has its route said, as filed.
func TestAnUnknownFieldsRouteIsSaidAsFiled(t *testing.T) {
	plan := flightplan.Plan{Origin: "ZZZZ", Destination: "YYYY", Route: "ABC1 DEF"}
	assert.Equal(t, []string{"ABC1", "DEF"}, filedRoute(plan, nil))
}

func TestAChannelIsWrittenTheWayItIsHeard(t *testing.T) {
	for hz, want := range map[contract.FrequencyHz]string{
		121_900_000: "121.9", 118_350_000: "118.35", 128_175_000: "128.175", 0: "",
	} {
		assert.Equal(t, want, spokenMHz(hz))
	}
}

// KMIA publishes its delivery as "CLNC DEL", and in whisper's prompt that
// turned "cleared to land" into "CLNC". Shorthand is said as the position is.
func TestAStationInShorthandIsPromptedAsItIsSaid(t *testing.T) {
	for name, want := range map[string]struct {
		station contract.StationView
		said    string
	}{
		"delivery":   {contract.StationView{Name: "CLNC DEL", Role: contract.RoleDelivery}, "Clearance Delivery"},
		"tower":      {contract.StationView{Name: "TWR", Role: contract.RoleTower}, "Tower"},
		"words kept": {contract.StationView{Name: "Ground South", Role: contract.RoleGround}, "Ground South"},
		"unnamed":    {contract.StationView{Role: contract.RoleApproach}, "Approach"},
	} {
		t.Run(name, func(t *testing.T) {
			if got := spokenStation(want.station); got != want.said {
				t.Fatalf("spokenStation(%q) = %q, want %q", want.station.Name, got, want.said)
			}
		})
	}
}
