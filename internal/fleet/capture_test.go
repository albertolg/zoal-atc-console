package fleet

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/aipilot/motion"
	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/flightplan"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/timetable"
)

// fakeSky answers with the facilities it was given, whatever the point, and
// says a point is in the terminal areas it names.
type fakeSky struct {
	covering  []navdata.Facility
	terminals map[string]bool
}

func (s *fakeSky) CoveringFacilities(context.Context, float64, float64, float64) ([]navdata.Facility, error) {
	return s.covering, nil
}

func (s *fakeSky) TerminalCovers(_ context.Context, airport string, _, _, _ float64) (bool, error) {
	return s.terminals[airport], nil
}

type fakePositions map[string]contract.StationView

func (p fakePositions) Resolve(_ context.Context, facility string, role contract.Role, _ contract.FrequencyHz) (contract.StationView, bool, error) {
	station, found := p[facility+"/"+string(role)]
	return station, found, nil
}

var (
	ottawaTower    = navdata.Facility{ICAO: "CYOW", Role: contract.RoleTower, Frequencies: []contract.FrequencyHz{118_800_000}}
	gatineauTower  = navdata.Facility{ICAO: "CYND", Role: contract.RoleTower, Frequencies: []contract.FrequencyHz{122_300_000}}
	ottawaTerminal = navdata.Facility{ICAO: "CYOW", Role: contract.RoleApproach, Frequencies: []contract.FrequencyHz{135_150_000}}
	montrealCentre = navdata.Facility{FacilityID: "CZUL", Role: contract.RoleCenter, Frequencies: []contract.FrequencyHz{132_450_000}}
	ottawaSeats    = fakePositions{
		"CYOW/departure": {ID: "CYOW_DEP", Role: contract.RoleDeparture, FrequencyHz: 128_175_000},
		"CYOW/approach":  {ID: "CYOW_APP", Role: contract.RoleApproach, FrequencyHz: 135_150_000},
	}
	toNewark = timetable.Flight{Callsign: "POE2331", Origin: "CYOW", Destination: "KEWR"}
	toOttawa = timetable.Flight{Callsign: "POE604", Origin: "CYYZ", Destination: "cyow"}
)

func capture(t *testing.T, sky fakeSky, f timetable.Flight, toward captureLeg) (captured, bool) {
	t.Helper()
	got, found, err := captureStation(context.Background(), &sky, ottawaSeats, f, motion.At(45.3, -75.7), 6000, toward)
	require.NoError(t, err)
	return got, found
}

// Out of Ottawa POE2331, bound for Newark, was caught climbing through Ottawa
// Tower's zone, tuned to the tower, and called it "inbound for a full stop"
// (#1184). A tower's zone takes an aircraft caught aloft only when the tower is
// its destination and it is arriving there.
func TestOnlyAnArrivalIsCaughtAloftInATowersZone(t *testing.T) {
	zone := fakeSky{covering: []navdata.Facility{ottawaTower, ottawaTerminal, montrealCentre}, terminals: map[string]bool{"CYOW": true}}
	_, found := capture(t, zone, toNewark, legDeparting)
	assert.False(t, found, "a departure in its origin's zone")

	got, found := capture(t, zone, toOttawa, legArriving)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, got.Role, "an arrival in its destination's zone")

	satellite := fakeSky{covering: []navdata.Facility{gatineauTower, ottawaTerminal, montrealCentre}}
	_, found = capture(t, satellite, toNewark, legDeparting)
	assert.False(t, found, "passing over a satellite's zone")
}

// Who a captured flight is talking to is who its own pilot would be: its
// origin's Departure climbing out, its destination's Approach coming in, the
// centre in between, not whichever volume over it is smallest (#1181).
func TestAFlightCaughtAloftIsOnTheChannelOfItsLeg(t *testing.T) {
	terminal := fakeSky{covering: []navdata.Facility{ottawaTerminal, montrealCentre}, terminals: map[string]bool{"CYOW": true}}

	got, found := capture(t, terminal, toNewark, legDeparting)
	require.True(t, found)
	assert.Equal(t, captured{ID: "CYOW_DEP", Role: contract.RoleDeparture, Channel: 128_175_000, Leg: legDeparting}, got,
		"climbing out of its origin's terminal area")

	got, found = capture(t, terminal, toOttawa, legArriving)
	require.True(t, found)
	assert.Equal(t, "CYOW_APP", got.ID, "coming down into its destination's")

	// Over Ottawa's terminal area at 6,000 feet, from Toronto to Montreal: the
	// centre, which has nothing to land it on.
	overflight := timetable.Flight{Callsign: "ACA401", Origin: "CYYZ", Destination: "CYUL"}
	got, found = capture(t, terminal, overflight, legArriving)
	require.True(t, found)
	assert.Equal(t, "CZUL_CTR", got.ID, "a third field's terminal area is overflown on the centre")

	// VTS2830, Hermosillo to Laredo at 10,497 feet inside Nuevo Laredo's
	// approach: neither of its fields, so not the channel a tower there
	// answers.
	laredo := timetable.Flight{Callsign: "VTS2830", Origin: "MMHO", Destination: "KLRD"}
	nuevoLaredo := navdata.Facility{ICAO: "MMNL", Role: contract.RoleApproach, Frequencies: []contract.FrequencyHz{118_300_000}}
	monterrey := navdata.Facility{FacilityID: "MMTY", Role: contract.RoleCenter, Frequencies: []contract.FrequencyHz{125_400_000}}
	got, found = capture(t, fakeSky{covering: []navdata.Facility{nuevoLaredo, monterrey}}, laredo, legArriving)
	require.True(t, found)
	assert.Equal(t, "MMTY_CTR", got.ID)

	// AMX949 at FL232 in a volume filed as Mexico City's tower: arriving, so
	// the tower's own zone takes it — the data is wrong, not the rule (#1181,
	// filed separately).
	mexico := timetable.Flight{Callsign: "AMX949", Origin: "MMMY", Destination: "MMMX"}
	mexicoTower := navdata.Facility{ICAO: "MMMX", Role: contract.RoleTower, Frequencies: []contract.FrequencyHz{118_100_000}}
	got, found = capture(t, fakeSky{covering: []navdata.Facility{mexicoTower, monterrey}}, mexico, legArriving)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, got.Role)

	// Where nothing over it is a centre's, the smallest volume that is not a
	// tower's.
	got, found = capture(t, fakeSky{covering: []navdata.Facility{ottawaTerminal}}, overflight, legDeparting)
	require.True(t, found)
	assert.Equal(t, "CYOW_APP", got.ID)
}

// A field that publishes no Departure falls through to the sky's owner.
func TestAFieldWithNoSeatForTheLegLeavesItToTheCentre(t *testing.T) {
	terminal := fakeSky{covering: []navdata.Facility{ottawaTerminal, montrealCentre}, terminals: map[string]bool{"CYOW": true}}
	got, found, err := captureStation(context.Background(), &terminal, fakePositions{}, toNewark, motion.At(45.3, -75.7), 6000, legDeparting)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CZUL_CTR", got.ID)
}

func TestTheLegIsTheVerticalSpeedAndThenTheRoute(t *testing.T) {
	vs := func(fpm int) *int { return &fpm }
	ottawa, newark := motion.At(45.3225, -75.6692), motion.At(40.6925, -74.1687)
	path := []motion.Point{ottawa, newark}
	nearOttawa := motion.Destination(ottawa, motion.BearingDeg(ottawa, newark), 40)

	assert.Equal(t, legDeparting, leg(path, nearOttawa, nil), "level, nearer the origin")
	assert.Equal(t, legArriving, leg(path, nearOttawa, vs(-1500)), "descending is arriving wherever it is")
	assert.Equal(t, legDeparting, leg(path, motion.Destination(newark, 0, 30), vs(2000)), "climbing is departing")
	assert.Equal(t, legArriving, leg(path, motion.Destination(newark, 0, 30), vs(-200)), "nearly level, nearer the destination")

	// A route that loops far north before turning south: the great circle
	// says the aircraft is barely out of Ottawa, the route says most of its
	// flight is behind it.
	north := motion.At(52.0, -70.0)
	dogleg := capturePath(&ottawa, &newark, []flightplan.Fix{{Ident: "NORTH", LatDeg: north.LatitudeDeg, LonDeg: north.LongitudeDeg}})
	comingBack := motion.Destination(north, motion.BearingDeg(north, newark), 0.4*motion.DistanceNM(north, newark))
	assert.Equal(t, legDeparting, leg(path, comingBack, nil), "by the great circle it is still nearer Ottawa")
	assert.Equal(t, legArriving, leg(dogleg, comingBack, nil), "by the route it is nearer Newark")
}

func TestProgressAlongAPath(t *testing.T) {
	a, b := motion.At(45, -75), motion.At(45, -73)
	length := motion.DistanceNM(a, b)
	flown, remaining := progressNM([]motion.Point{a, b}, motion.Destination(a, motion.BearingDeg(a, b), length/4))
	assert.InDelta(t, length/4, flown, 1)
	assert.InDelta(t, 3*length/4, remaining, 1)

	flown, remaining = progressNM([]motion.Point{a}, a)
	assert.Zero(t, flown+remaining, "no path is no progress")
}
