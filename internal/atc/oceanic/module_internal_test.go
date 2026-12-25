package oceanic

import (
	"context"
	"encoding/json"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A stored record this position cannot read is refused, and nothing is decided
// or spoken from it.
func TestAStateThisPositionCannotReadIsRefused(t *testing.T) {
	m := &Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{}, false, nil
		}),
	}
	turn := contract.Turn{State: json.RawMessage("not a state")}
	_, err := m.Handle(context.Background(), turn)
	require.Error(t, err, "a turn carries it")
	_, err = m.Menu(context.Background(), turn)
	require.Error(t, err, "a menu is asked for it")

	// A state with another schema version is refused too. Guessing at its
	// contents could issue a level twice.
	stale := []byte(`{"schemaVersion":99}`)
	_, err = m.Handle(context.Background(), contract.Turn{State: stale})
	require.Error(t, err)
	_, err = m.Menu(context.Background(), contract.Turn{State: stale})
	require.Error(t, err)
}

// An event whose payload cannot be read is refused rather than dropped.
func TestAnEventThatFitsNoStateIsRefused(t *testing.T) {
	raw := encodeState(State{SchemaVersion: stateSchema})
	_, err := (&Module{}).Reduce(raw, []contract.DomainEvent{
		{Kind: eventLevelIssued, Payload: json.RawMessage("not a payload")},
	})
	require.Error(t, err)

	_, err = (&Module{}).Reduce([]byte("not a state"), nil)
	require.Error(t, err, "nor is a record this position did not write")
}

// An input this position does not subscribe to is refused. One can arrive when
// consoles running side by side disagree about what a role watches.
func TestAnInputThisPositionDoesNotTakeIsRefused(t *testing.T) {
	m := &Module{}
	for _, kind := range []contract.InputKind{contract.InputAircraftReading, contract.InputMenuWanted, ""} {
		_, err := m.dispatch(context.Background(), State{SchemaVersion: stateSchema},
			contract.Turn{Input: contract.Input{Kind: kind}})
		require.Error(t, err, "and %q is not one", kind)
	}
}

// With no published area, nobody owns the aircraft.
func TestWithoutAPublishedAreaNoOneOwnsTheAircraft(t *testing.T) {
	input := contract.Input{
		Flight:  contract.FlightView{ID: "f"},
		Station: contract.StationView{ID: "CZQX_OCA"},
		World:   contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 51, LongitudeDeg: -45, AltitudeFtMSL: 35000}},
	}

	_, known := (&Module{}).owner(context.Background(), input, 35000)
	assert.False(t, known, "no area port at all")

	_, known = (&Module{
		covering: contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return nil, nil
		}),
	}).owner(context.Background(), input, 35000)
	assert.False(t, known, "an area that says nothing")

	// Nor does anybody own an aircraft that has reported no position.
	nowhere := input
	nowhere.World.Ownship = contract.AircraftState{AltitudeFtMSL: 35000}
	_, known = (&Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{ID: "CZQX_OCA"}, true, nil
		}),
	}).owner(context.Background(), nowhere, 35000)
	assert.False(t, known, "no position in the world")
}

// When the area cannot be read, this position stays silent rather than assuming
// the airspace is its own.
func TestAnAreaThatCannotBeReadIsSilence(t *testing.T) {
	input := contract.Input{
		Flight:  contract.FlightView{ID: "f"},
		Station: contract.StationView{ID: "CZQX_OCA"},
		World:   contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 51, LongitudeDeg: -45, AltitudeFtMSL: 35000}},
	}
	broken := &Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return contract.StationView{}, false, errors.New("no map")
		}),
	}
	_, known := broken.owner(context.Background(), input, 35000)
	assert.False(t, known)

	broken.airspace = contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
		return contract.StationView{}, false, nil
	})
	_, known = broken.owner(context.Background(), input, 35000)
	assert.False(t, known, "the area simply does not reach here")
}

// Where the approach of a field the aircraft is not going to owns the airspace,
// the centre covering it takes the aircraft. Where no centre reaches, it stays
// with this position.
func TestAnotherFieldsApproachIsHandedOnlyToACentreThatReaches(t *testing.T) {
	gisborne := contract.StationView{ID: "NZGS_APP", Facility: "NZGS", Role: contract.RoleApproach, FrequencyHz: 118_200_000}
	m := &Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return gisborne, true, nil
		}),
		strips: boardFor("NZAA"),
	}
	input := contract.Input{
		Flight:  contract.FlightView{ID: "f"},
		Station: contract.StationView{ID: "NZZO_OCA", Facility: "NZZO", Role: contract.RoleOceanic},
		World:   contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: -37.25, LongitudeDeg: 170.6, AltitudeFtMSL: 39000}},
	}

	_, known := m.owner(context.Background(), input, 39000)
	assert.False(t, known, "nothing says who is under it")

	m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return nil, errors.New("no map")
	})
	_, known = m.owner(context.Background(), input, 39000)
	assert.False(t, known, "the map cannot be read")

	m.covering = contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
		return []contract.StationView{{ID: "NZGS_TMA", Facility: "NZGS", Role: contract.RoleTower, FrequencyHz: 120_000_000}}, nil
	})
	_, known = m.owner(context.Background(), input, 39000)
	assert.False(t, known, "no centre among them")
}

// When the covering areas cannot be read, the aircraft stays with this position
// rather than being handed to nobody.
func TestAnUnreadableMapLeavesTheAircraftWhereItIs(t *testing.T) {
	oceanic := contract.StationView{ID: "CZQX_OCA", Facility: "CZQX", Role: contract.RoleOceanic, FrequencyHz: 8831000}
	m := &Module{
		airspace: contract.AirspaceFunc(func(context.Context, float64, float64, float64) (contract.StationView, bool, error) {
			return oceanic, true, nil
		}),
		covering: contract.JurisdictionsFunc(func(context.Context, float64, float64, float64) ([]contract.StationView, error) {
			return nil, errors.New("no map")
		}),
	}
	input := contract.Input{
		Flight:  contract.FlightView{ID: "f"},
		Station: contract.StationView{ID: "CZQX_OCA"},
		World:   contract.WorldView{Ownship: contract.AircraftState{LatitudeDeg: 51, LongitudeDeg: -45, AltitudeFtMSL: 35000}},
	}
	next, known := m.owner(context.Background(), input, 35000)
	require.True(t, known)
	assert.Equal(t, "CZQX_OCA", next.ID)
}

// Whether a field is the destination comes from the strip. Where no strip is
// kept, or the board cannot be read, the aircraft is treated as going there,
// which leaves it with that field's own approach.
func TestADestinationNobodyCanBeAskedAboutIsAssumed(t *testing.T) {
	input := contract.Input{Flight: contract.FlightView{ID: "f"}}

	m := &Module{}
	assert.True(t, m.destinationIs(context.Background(), input, "NZAA"), "no strip board at all")

	m.strips = &boardThat{err: errors.New("board is shut")}
	assert.True(t, m.destinationIs(context.Background(), input, "NZAA"), "the board cannot be read")

	m.strips = &boardThat{}
	assert.True(t, m.destinationIs(context.Background(), input, "NZAA"), "the flight is not on the board")

	m.strips = boardFor("  ")
	assert.True(t, m.destinationIs(context.Background(), input, "NZAA"), "and the strip names no field")
}

// boardThat is a strip board that answers one way.
type boardThat struct {
	err    error
	strip  contract.Strip
	aboard bool
}

func (b *boardThat) Post(context.Context, contract.Strip) (bool, error) { return true, nil }
func (b *boardThat) Withdraw(context.Context, string, string) error     { return nil }
func (b *boardThat) Strip(context.Context, string) (contract.Strip, bool, error) {
	return b.strip, b.aboard, b.err
}
