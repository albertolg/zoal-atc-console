package routing_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// facilities is a dataset that knows whose sky is whose, and every position by
// its name. With fail set, none of it can be read.
type facilities struct {
	published
	nested   []navdata.Facility
	enroute  []navdata.PublishedStation
	airports []navdata.AirportSummary
	inside   string
	fail     error
	// skyFails is the airspace alone being unreadable.
	skyFails error
}

func (f *facilities) PublishedStations(ctx context.Context, icaos ...string) ([]navdata.PublishedStation, error) {
	if f.fail != nil {
		return nil, f.fail
	}
	return f.published.PublishedStations(ctx, icaos...)
}

func (f *facilities) ControllingFacility(context.Context, float64, float64, float64) (navdata.Facility, bool, error) {
	if f.fail != nil || len(f.nested) == 0 {
		return navdata.Facility{}, false, f.fail
	}
	return f.nested[0], true, nil
}

func (f *facilities) CoveringFacilities(context.Context, float64, float64, float64) ([]navdata.Facility, error) {
	return f.nested, f.fail
}

// EnrouteStations is an aircraft in nobody's sky: the positions are found by
// name alone.
func (f *facilities) EnrouteStations(context.Context, float64, float64, float64) ([]navdata.PublishedStation, error) {
	return nil, errors.Join(f.fail, f.skyFails)
}

func (f *facilities) EnroutePosition(_ context.Context, id string, channel contract.FrequencyHz) (navdata.PublishedStation, bool, error) {
	for _, station := range f.enroute {
		if station.ID() == id && station.FrequencyHz == channel {
			return station, true, f.fail
		}
	}
	return navdata.PublishedStation{}, false, f.fail
}

func (f *facilities) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return f.airports, f.fail
}

func (f *facilities) TerminalCovers(_ context.Context, airport string, _, _, altitudeFt float64) (bool, error) {
	return airport == f.inside && altitudeFt < 10000, f.fail
}

func over(t *testing.T, f *facilities) *routing.Directory {
	t.Helper()
	d, err := routing.NewDirectory(f, routing.DirectoryConfig{})
	require.NoError(t, err)
	return d
}

// Airspace nests, and the smallest volume is who works the aircraft. A
// facility that publishes no channel cannot be named to anybody.
func TestTheSkyIsWorkedByTheSmallestFacilityWithAChannel(t *testing.T) {
	terminal := navdata.Facility{Name: "TORONTO", FacilityID: "CYYZ", Role: contract.RoleApproach, Country: "CAN",
		Frequencies: []contract.FrequencyHz{124475000}}
	centre := navdata.Facility{Name: "TORONTO", FacilityID: "CZYZ", Role: contract.RoleCenter, Country: "CAN",
		Frequencies: []contract.FrequencyHz{119700000, 132650000}, ClaimedElsewhere: []contract.FrequencyHz{119700000}}
	mute := navdata.Facility{Name: "FIR", FacilityID: "CZZZ", Role: contract.RoleOceanic}

	d := over(t, &facilities{nested: []navdata.Facility{terminal, mute, centre}})
	owner, found, err := d.Controller(t.Context(), 43.7, -79.6, 5000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYYZ", owner.Facility)
	assert.Equal(t, contract.RoleApproach, owner.Role)
	assert.Equal(t, contract.FrequencyHz(124475000), owner.FrequencyHz)
	assert.Equal(t, "CAN", owner.Country)

	covering, err := d.Covering(t.Context(), 43.7, -79.6, 5000)
	require.NoError(t, err)
	require.Len(t, covering, 2, "the one with no channel is nobody's to call")
	assert.Equal(t, owner, covering[0], "one name for one position, whichever way it is asked")
	assert.Equal(t, contract.FrequencyHz(132650000), covering[1].FrequencyHz, "Hamilton publishes 119.7 as its own")

	_, found, err = over(t, &facilities{nested: []navdata.Facility{mute}}).Controller(t.Context(), 43.7, -79.6, 5000)
	require.NoError(t, err)
	assert.False(t, found)
}

// A console with no airspace data routes around airports without it.
func TestWithNoAirspaceDataTheSkyIsNobodys(t *testing.T) {
	d := directory(t, canada())
	_, found, err := d.Controller(t.Context(), 45.3, -75.7, 5000)
	require.NoError(t, err)
	assert.False(t, found)
	covering, err := d.Covering(t.Context(), 45.3, -75.7, 5000)
	require.NoError(t, err)
	assert.Empty(t, covering)
	inside, err := d.InTerminalArea(t.Context(), "CYOW", 45.3, -75.7, 5000)
	require.NoError(t, err)
	assert.False(t, inside)

	_, err = routing.NewDirectory(nil, routing.DirectoryConfig{})
	assert.Error(t, err, "but not without the positions themselves")
}

func TestATerminalAreaIsTheOneTheAirportPublishes(t *testing.T) {
	d := over(t, &facilities{inside: "CYOW"})
	for _, one := range []struct {
		airport    string
		altitudeFt float64
		inside     bool
	}{{"CYOW", 5000, true}, {"CYOW", 20000, false}, {"CYUL", 5000, false}} {
		inside, err := d.InTerminalArea(t.Context(), one.airport, 45.3, -75.7, one.altitudeFt)
		require.NoError(t, err)
		assert.Equal(t, one.inside, inside, "%s at %.0f", one.airport, one.altitudeFt)
	}
}

// assigned is a handoff that names the channel as well as the position.
type assigned struct {
	handoffs
	channel contract.FrequencyHz
}

func (a *assigned) HandedContact(context.Context, string) (string, contract.FrequencyHz, error) {
	return a.handed, a.channel, nil
}

// Past a boundary whose centre refused the offer, the pilot is still talking to
// the last controller they were sent to, though they have left its sky.
func TestAPilotPastTheBoundaryStillReachesWhoTheyWereSentTo(t *testing.T) {
	d := over(t, &facilities{enroute: navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "CZEG", Role: contract.RoleCenter, FrequencyHz: 123700000, Name: "EDMONTON"}})})
	sent := &assigned{handoffs: handoffs{handed: "CZEG_CTR"}, channel: 123700000}

	edmonton, found, err := d.Calling(t.Context(), sent, "flight-a", "", 123700000, westbound(-118))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CZEG_CTR", edmonton.ID)
	assert.Equal(t, contract.RoleCenter, edmonton.Role)

	_, found, err = d.Calling(t.Context(), sent, "flight-a", "", 120675000, westbound(-118))
	require.NoError(t, err)
	assert.False(t, found, "on another channel they are not calling Edmonton")

	parked := westbound(-118)
	parked.OnGround = true
	_, found, err = d.Calling(t.Context(), sent, "flight-a", "", 123700000, parked)
	require.NoError(t, err)
	assert.False(t, found, "nor is an aircraft that has since landed")
}

// "Nobody staffs this channel" drops the call and a failed read must not be
// taken for it: the error is what has the transcript tried again.
func TestADatasetThatCannotBeReadIsNotAnEmptyChannel(t *testing.T) {
	down := errors.New("redis is down")
	broken := over(t, &facilities{published: canada(), fail: down})
	ctx, airborne := t.Context(), at(45.4, -75.6, 5000)
	parked := airborne
	parked.OnGround = true

	for name, ask := range map[string]func() (contract.StationView, bool, error){
		"at a field": func() (contract.StationView, bool, error) { return broken.Addressee(ctx, "CYOW", ottawaGround) },
		"parked": func() (contract.StationView, bool, error) {
			return broken.AddresseeAloft(ctx, "CYOW", ottawaGround, parked)
		},
		"in the air": func() (contract.StationView, bool, error) {
			return broken.AddresseeAloft(ctx, "CYOW", ottawaTower, airborne)
		},
		"nobody handed them": func() (contract.StationView, bool, error) {
			return broken.Calling(ctx, &handoffs{}, "f", "CYOW", ottawaTower, airborne)
		},
		"a field worked them": func() (contract.StationView, bool, error) {
			return broken.Calling(ctx, &handoffs{worked: []string{"CYOW_TWR"}}, "f", "CYOW", ottawaTower, airborne)
		},
		"one role's channel": func() (contract.StationView, bool, error) { return broken.Resolve(ctx, "CYOW", contract.RoleTower, 0) },
		"who owns the sky":   func() (contract.StationView, bool, error) { return broken.Controller(ctx, 45.4, -75.6, 5000) },
		"the sky alone fails": func() (contract.StationView, bool, error) {
			return over(t, &facilities{published: canada(), skyFails: down}).AddresseeAloft(ctx, "CYOW", unicom, airborne)
		},
	} {
		t.Run(name, func(t *testing.T) {
			_, found, err := ask()
			require.ErrorIs(t, err, down)
			assert.False(t, found)
		})
	}
	_, err := broken.Covering(ctx, 45.4, -75.6, 5000)
	assert.ErrorIs(t, err, down)
}
