package contract_test

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAPositionIsCalledByItsPublishedName(t *testing.T) {
	for published, spoken := range map[string]string{
		"":                     "Center",
		"MONTREAL":             "Montreal Center",
		"OTTAWA TERMINAL":      "Ottawa Terminal",
		"Montreal Arr":         "Montreal Arrival",
		"Toronto Terminal APP": "Toronto Terminal",
	} {
		station := contract.StationView{Name: published}
		assert.Equal(t, spoken, station.SpokenName("Center"), "%q", published)
	}
	station := contract.StationView{Name: "MONTREAL"}
	assert.Equal(t, "Montreal", station.SpokenName(""), "a role with no word adds nothing")
}

func TestTheFirstPointOfARouteIsAFixAndNothingElse(t *testing.T) {
	assert.Equal(t, "TUKIR", contract.FirstRouteFix("cyow dct tukir q806 ilusi ticat1"))
	assert.Equal(t, "", contract.FirstRouteFix("CYOW DCT Q806 TICAT1 KMIA"))
}

func TestAFieldThatCannotBeLookedUpSaysWhy(t *testing.T) {
	ottawa := contract.StationView{Facility: "CYOW"}
	answering := func(found bool, err error) contract.Airports {
		return contract.AirportsFunc(func(context.Context, string) (contract.Airport, bool, error) {
			return contract.Airport{ICAO: "CYOW"}, found, err
		})
	}
	for want, look := range map[string]struct {
		airports contract.Airports
		station  contract.StationView
	}{
		"":                           {answering(true, nil), ottawa},
		"no_airport_source":          {nil, ottawa},
		"station_names_no_airport":   {answering(true, nil), contract.StationView{}},
		"airport_lookup_failed":      {answering(false, errors.New("down")), ottawa},
		"no_airport_record_for_CYOW": {answering(false, nil), ottawa},
	} {
		_, issue := contract.AirportOf(t.Context(), look.airports, look.station)
		assert.Equal(t, want, issue)
	}
	_, issue := contract.SurfaceOf(t.Context(), contract.SurfacesFunc(func(context.Context, string) (contract.Surface, bool, error) {
		return contract.Surface{}, false, nil
	}), ottawa)
	assert.Equal(t, "no_diagram_for_CYOW", issue)
}

func TestAnUnreadableReplyIsAskedAgainAndAFailedCallIsNot(t *testing.T) {
	var asked []string
	replies := []string{"prose", "answer"}
	model := contract.LanguageModelFunc(func(_ context.Context, request contract.ModelRequest) (contract.ModelResponse, error) {
		asked = append(asked, request.ID)
		return contract.ModelResponse{Text: replies[len(asked)-1]}, nil
	})
	read := func(text string) (string, error) {
		if text != "answer" {
			return "", errors.New("unreadable " + text)
		}
		return text, nil
	}

	got, err := contract.InvokeReadable(t.Context(), model, contract.ModelRequest{ID: "turn"}, 2, read)
	require.NoError(t, err)
	assert.Equal(t, "answer", got)
	assert.Equal(t, []string{"turn", "turn:again:1"}, asked)

	asked = nil
	_, err = contract.InvokeReadable(t.Context(), model, contract.ModelRequest{ID: "turn"}, 1, read)
	require.EqualError(t, err, "unreadable prose")

	calls := 0
	_, err = contract.InvokeReadable(t.Context(), contract.LanguageModelFunc(
		func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			calls++
			return contract.ModelResponse{}, errors.New("timeout")
		}), contract.ModelRequest{ID: "turn"}, 2, read)
	require.EqualError(t, err, "timeout")
	assert.Equal(t, 1, calls)
}

func TestAStateOfAnotherSchemaIsRefused(t *testing.T) {
	type state struct{ Schema uint16 }
	schemaOf := func(s *state) uint16 { return s.Schema }
	raw := contract.EncodeState(contract.RoleTower, state{Schema: 2})

	read, err := contract.DecodeState(contract.RoleTower, raw, 2, schemaOf)
	require.NoError(t, err)
	assert.Equal(t, state{Schema: 2}, read)

	_, err = contract.DecodeState(contract.RoleTower, raw, 3, schemaOf)
	require.EqualError(t, err, "tower: state schema 2, want 3")
	_, err = contract.DecodeState(contract.RoleTower, json.RawMessage("{"), 2, schemaOf)
	require.ErrorContains(t, err, "tower: decode private state")
}

func TestOnlyAWholeHundredFeetInTheBandIsAnAltitude(t *testing.T) {
	for said, want := range map[string]int{"12,000": 12000, "35000 feet": 35000, "": 0, "climb": 0, "500": 0, "12050": 0, "99999999999999999999": 0} {
		feet, ok := contract.SaidFeet(said, 1000, 60000)
		assert.Equal(t, want, feet, said)
		assert.Equal(t, want != 0, ok, said)
	}
}

func TestAPrefaceGoesBehindTheCallsign(t *testing.T) {
	words := contract.Literal("TEST123, runway two five, cleared to land.")
	assert.Equal(t, "TEST123, roger mayday, runway two five, cleared to land.",
		contract.Prefaced(words, contract.Literal("roger mayday")).In(contract.LanguageEnglish))
	assert.Equal(t, "roger, go", contract.Prefaced(contract.Literal("go"), contract.Literal("roger")).In(contract.LanguageEnglish))
	assert.Equal(t, "go", contract.Prefaced(contract.Literal("go"), nil).In(contract.LanguageEnglish))
}
