package routing_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/routing"
)

// published stands in for the navdata dataset, with the identifiers the dataset
// itself would assign.
type published []navdata.PublishedStation

func (p published) PublishedStations(_ context.Context, icaos ...string) ([]navdata.PublishedStation, error) {
	wanted := map[string]bool{}
	for _, icao := range icaos {
		wanted[icao] = true
	}
	var out []navdata.PublishedStation
	for _, station := range p {
		if len(wanted) == 0 || wanted[station.Airport] {
			out = append(out, station)
		}
	}
	return out, nil
}

func dataset(stations ...navdata.PublishedStation) published {
	return navdata.IdentifyStations(stations)
}

// The real frequencies X-Plane publishes for these fields.
func canada() published {
	return dataset(
		navdata.PublishedStation{Airport: "CYOW", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "GND"},
		navdata.PublishedStation{Airport: "CYOW", Role: contract.RoleTower, FrequencyHz: 118800000, Name: "TWR"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118350000, Name: "Tower South"},
	)
}

func directory(t *testing.T, p published) *routing.Directory {
	t.Helper()
	d, err := routing.NewDirectory(p, routing.DirectoryConfig{})
	require.NoError(t, err)
	return d
}

// A facility exists where a pilot is. Nothing declares it.
func TestAPositionIsStaffedWhereverThePilotIs(t *testing.T) {
	d := directory(t, canada())
	station, found, err := d.Addressee(context.Background(), "CYOW", 121900000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYOW_GND", station.ID)
	assert.Equal(t, contract.RoleGround, station.Role)
	assert.Equal(t, "CYOW", station.Facility)
}

// Two airports on one frequency is the normal case, not a conflict.
func TestTheSameFrequencyAtTwoAirportsReachesTheRightOne(t *testing.T) {
	d := directory(t, canada())
	ottawa, found, err := d.Addressee(context.Background(), "CYOW", 121900000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYOW_GND", ottawa.ID)

	toronto, found, err := d.Addressee(context.Background(), "CYYZ", 121900000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYYZ_GND", toronto.ID)
}

// An aircraft the world picture cannot place is genuinely ambiguous, and
// putting its words in front of a guess is worse than silence.
func TestAnAircraftWithNoAirportReachesNobody(t *testing.T) {
	d := directory(t, canada())
	_, found, err := d.Addressee(context.Background(), "", 121900000)
	require.NoError(t, err)
	assert.False(t, found)
}

func TestAChannelNobodyPublishesReachesNobody(t *testing.T) {
	d := directory(t, canada())
	_, found, err := d.Addressee(context.Background(), "CYOW", 122800000)
	require.NoError(t, err)
	assert.False(t, found)
}

// A field publishing one frequency for two roles is one controller working
// both. The pilot reaches one of them, and the earlier link in the chain
// answers: somebody calling a combined ground and tower channel wants to taxi.
func TestACombinedPositionAnswersFromTheEarlierRole(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "CYND", Role: contract.RoleTower, FrequencyHz: 122300000, Name: "TWR"},
		navdata.PublishedStation{Airport: "CYND", Role: contract.RoleGround, FrequencyHz: 122300000, Name: "GND"},
	))
	station, found, err := d.Addressee(context.Background(), "CYND", 122300000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleGround, station.Role)

	// Both roles stay independently addressable; only the initial call is bound.
	tower, found, err := d.Resolve(context.Background(), "CYND", contract.RoleTower, 0)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.FrequencyHz(122300000), tower.FrequencyHz)
}

func TestPositionsAreListedPerAirport(t *testing.T) {
	d := directory(t, canada())
	stations, err := d.At(context.Background(), "cyow")
	require.NoError(t, err)
	var published int
	for _, station := range stations {
		assert.Equal(t, "CYOW", station.Facility)
		if station.CombinedWith == "" {
			published++
		}
	}
	assert.Equal(t, 2, published, "airport identifiers are matched without case")
}

// Toronto, which is where this was found.
//
// CYYZ publishes Ground South on 121.900, Ground North on 121.650 and Ground
// Center on 119.100, in that order. A pilot on any but the first used to be
// resolved to the first, and a controller may address a flight only where the
// radio fact matches its staffed frequency — so the role decided correctly and
// then refused to transmit.
func TestResolveAnswersWithThePositionTheAircraftIsTunedTo(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121650000, Name: "Ground North"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 119100000, Name: "Ground Center"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118350000, Name: "Tower South"},
	))

	for _, one := range []struct {
		name    string
		tunedTo contract.FrequencyHz
		want    contract.FrequencyHz
	}{
		{"the first published", 121900000, 121900000},
		{"the second", 121650000, 121650000},
		{"the third, which is the case that broke", 119100000, 119100000},
	} {
		t.Run(one.name, func(t *testing.T) {
			station, found, err := d.Resolve(context.Background(), "CYYZ", contract.RoleGround, one.tunedTo)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, one.want, station.FrequencyHz)
			assert.Equal(t, contract.RoleGround, station.Role)
		})
	}
}

// A frequency this role does not publish is still worked by the position the
// console staffs. Answering "no such station" would stop the role being told
// anything at all, and a role that cannot address a pilot already says so for
// itself — which is a different and recoverable outcome from silence.
func TestResolveFallsBackToTheFirstPublishedPosition(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 121900000, Name: "Ground South"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 119100000, Name: "Ground Center"},
	))

	for _, one := range []struct {
		name    string
		tunedTo contract.FrequencyHz
	}{
		{"nothing reported yet", 0},
		{"tuned to another facility entirely", 124700000},
		{"tuned to this field's Tower", 118350000},
	} {
		t.Run(one.name, func(t *testing.T) {
			station, found, err := d.Resolve(context.Background(), "CYYZ", contract.RoleGround, one.tunedTo)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, contract.FrequencyHz(121900000), station.FrequencyHz)
		})
	}
}

// The frequency selects among one role's positions and never across roles. A
// pilot on Ground's frequency asking for Tower's station gets Tower.
func TestTheFrequencyNeverChoosesADifferentRole(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleGround, FrequencyHz: 119100000, Name: "Ground Center"},
		navdata.PublishedStation{Airport: "CYYZ", Role: contract.RoleTower, FrequencyHz: 118350000, Name: "Tower South"},
	))

	station, found, err := d.Resolve(context.Background(), "CYYZ", contract.RoleTower, 119100000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, station.Role)
	assert.Equal(t, contract.FrequencyHz(118350000), station.FrequencyHz)
}

// withSky adds the airspace half: the facilities whose sky the aircraft is in.
type withSky struct {
	published
	sky []navdata.PublishedStation
}

func (w *withSky) EnrouteStations(context.Context, float64, float64, float64) ([]navdata.PublishedStation, error) {
	return w.sky, nil
}

// A channel a field under a centre publishes as its own position reaches that
// position, not the centre. Flown into Montreal: the pilot called Montreal
// Arrival on 118.9 from over a small field, Montreal Centre lists 118.9 among
// its channels, and the centre answered — "radar contact", "stand by" to an
// ILS request, and never a runway.
func TestAChannelAFieldClaimsReachesThatFieldsPosition(t *testing.T) {
	d, err := routing.NewDirectory(&withSky{
		published: dataset(navdata.PublishedStation{
			Airport: "CYUL", Role: contract.RoleApproach, FrequencyHz: 118900000, Name: "MONTREAL ARR",
		}),
		sky: []navdata.PublishedStation{
			{Airport: "CZUL", Role: contract.RoleCenter, FrequencyHz: 118475000, Name: "MONTREAL"},
			{Airport: "CZUL", Role: contract.RoleCenter, FrequencyHz: 118900000, Name: "MONTREAL", ClaimedBy: "CYUL"},
		},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)

	arrival, found, err := d.AddresseeAloft(context.Background(), "CSE4", 118900000, at(45.3, -74.2, 10000))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleApproach, arrival.Role)
	assert.Equal(t, "CYUL", arrival.Facility)

	centre, found, err := d.AddresseeAloft(context.Background(), "CSE4", 118475000, at(45.3, -74.2, 10000))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleCenter, centre.Role, "the centre's own channel is still the centre's")
}

// withFields adds the airport list, with where each field is and what it
// publishes.
type withFields struct {
	published
	fields []navdata.AirportSummary
}

func (w *withFields) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return w.fields, nil
}

// A call on a channel a nearby controlled field publishes reaches that field,
// even when the simulator's nearest airport is another one. On final to CYUL
// the nearest airport was a small field, and "Montreal Tower, AC21, ILS 06L,
// with you" on 119.3 reached nobody.
func TestACallReachesTheControlledFieldItIsNear(t *testing.T) {
	cyul := navdata.AirportSummary{ICAO: "CYUL", LatitudeDeg: 45.4706, LongitudeDeg: -73.7408,
		Frequencies: []navdata.Frequency{{Hz: 119300000, Service: navdata.ServiceTower, Name: "MONTREAL TWR"}}}
	d, err := routing.NewDirectory(&withFields{
		published: dataset(navdata.PublishedStation{
			Airport: "CYUL", Role: contract.RoleTower, FrequencyHz: 119300000, Name: "MONTREAL TWR",
		}),
		fields: []navdata.AirportSummary{cyul},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)

	// Eight miles southwest of Trudeau, over a grass strip.
	tower, found, err := d.AddresseeAloft(context.Background(), "CSX3", 119300000, at(45.37, -73.87, 3000))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, tower.Role)
	assert.Equal(t, "CYUL", tower.Facility)

	// Forty miles away it is not the field being called.
	_, found, err = d.AddresseeAloft(context.Background(), "CSX3", 119300000, at(45.0, -74.4, 3000))
	require.NoError(t, err)
	assert.False(t, found)
}

// A satellite field lists its terminal controller's frequency, and a call on it
// reaches that controller — the primary airport's approach control (AIM 3-2-4).
// Near Gatineau, 128.175 is Ottawa Departure; Gatineau publishes it as OTTAWA
// TRML, and as the simulator's nearest airport it was answered by an approach
// position nobody works.
func TestASatellitesTerminalChannelReachesThePrimary(t *testing.T) {
	cyow := navdata.AirportSummary{ICAO: "CYOW", LatitudeDeg: 45.3225, LongitudeDeg: -75.6692,
		Frequencies: []navdata.Frequency{
			{Hz: 118800000, Service: navdata.ServiceTower, Name: "TWR"},
			{Hz: 128175000, Service: navdata.ServiceDeparture, Name: "DEP"},
		}}
	cynd := navdata.AirportSummary{ICAO: "CYND", LatitudeDeg: 45.5217, LongitudeDeg: -75.5636,
		Frequencies: []navdata.Frequency{
			{Hz: 122300000, Service: navdata.ServiceAdvisory, Name: "CTAF"},
			{Hz: 128175000, Service: navdata.ServiceApproach, Name: "OTTAWA TRML"},
		}}
	d, err := routing.NewDirectory(&withFields{
		published: dataset(
			navdata.PublishedStation{Airport: "CYOW", Role: contract.RoleTower, FrequencyHz: 118800000, Name: "TWR"},
			navdata.PublishedStation{Airport: "CYOW", Role: contract.RoleDeparture, FrequencyHz: 128175000, Name: "DEP"},
			navdata.PublishedStation{Airport: "CYND", Role: contract.RoleApproach, FrequencyHz: 128175000, Name: "OTTAWA TRML"},
		),
		fields: []navdata.AirportSummary{cyow, cynd},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)

	departure, found, err := d.AddresseeAloft(context.Background(), "CYND", 128175000, at(45.41, -75.44, 9900))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYOW", departure.Facility)
	assert.Equal(t, contract.RoleDeparture, departure.Role)
}

// at is an aircraft at a point, with no track to project.
func at(latitude, longitude, altitudeFt float64) contract.AircraftState {
	return contract.AircraftState{LatitudeDeg: latitude, LongitudeDeg: longitude, AltitudeFtMSL: altitudeFt}
}

// boundarySky is two centres either side of a meridian, the way Edmonton and
// Vancouver meet at about 115.15 west at flight level three eight zero.
type boundarySky struct {
	published
	boundaryLon float64
}

func (b *boundarySky) EnrouteStations(_ context.Context, _, longitude, _ float64) ([]navdata.PublishedStation, error) {
	if longitude > b.boundaryLon {
		return []navdata.PublishedStation{
			{Airport: "CZEG", Role: contract.RoleCenter, FrequencyHz: 123700000, Name: "EDMONTON"},
		}, nil
	}
	return []navdata.PublishedStation{
		{Airport: "CZVR", Role: contract.RoleCenter, FrequencyHz: 120675000, Name: "VANCOUVER"},
	}, nil
}

func westbound(longitude float64) contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: 49.5, LongitudeDeg: longitude, AltitudeFtMSL: 38300,
		HeadingDeg: 270, GroundspeedKts: 440,
	}
}

// Edmonton handed AC21 to Vancouver a minute short of the line, as a handoff
// should be, and the check-in was keyed up still in Edmonton's sky. It reached
// nobody, because only the centre over the aircraft was asked.
func TestACheckInBeforeTheBoundaryReachesTheCentreAhead(t *testing.T) {
	d, err := routing.NewDirectory(&boundarySky{published: dataset(), boundaryLon: -115.15}, routing.DirectoryConfig{})
	require.NoError(t, err)

	vancouver, found, err := d.AddresseeAloft(context.Background(), "XCBP3", 120675000, westbound(-115.117))
	require.NoError(t, err)
	require.True(t, found, "Vancouver Centre is a minute ahead")
	assert.Equal(t, "CZVR", vancouver.Facility)
	assert.Equal(t, contract.RoleCenter, vancouver.Role)

	edmonton, found, err := d.AddresseeAloft(context.Background(), "XCBP3", 123700000, westbound(-115.117))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CZEG", edmonton.Facility, "the centre overhead is still asked first")
}

// The readback to the centre just left, keyed up a few seconds over the line,
// is still that centre's.
func TestAReadbackJustPastTheBoundaryReachesTheCentreBehind(t *testing.T) {
	d, err := routing.NewDirectory(&boundarySky{published: dataset(), boundaryLon: -115.15}, routing.DirectoryConfig{})
	require.NoError(t, err)

	edmonton, found, err := d.AddresseeAloft(context.Background(), "XCBP3", 123700000, westbound(-115.2))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CZEG", edmonton.Facility)
}

// Further than two minutes from the line, a centre's channel is not who was
// called, and a stationary aircraft has no track to look along.
func TestACentreFarFromTheAircraftIsNotWhoWasCalled(t *testing.T) {
	d, err := routing.NewDirectory(&boundarySky{published: dataset(), boundaryLon: -115.15}, routing.DirectoryConfig{})
	require.NoError(t, err)

	_, found, err := d.AddresseeAloft(context.Background(), "XCBP3", 120675000, westbound(-113.0))
	require.NoError(t, err)
	assert.False(t, found)

	_, found, err = d.AddresseeAloft(context.Background(), "XCBP3", 120675000, at(49.5, -115.117, 38300))
	require.NoError(t, err)
	assert.False(t, found)
}

// Center hands an arrival to the terminal controller at fifty miles, so the
// check-in has to reach it from there. Into Vancouver, "Vancouver Approach,
// AC21 with you" on 133.1 from thirty-four miles at 13,266 feet — above the
// terminal volume — reached nobody. A tower's channel still reaches only as
// far as its own zone and the approach to it.
func TestAnApproachChannelReachesAsFarAsTheArrivalIsHandedOver(t *testing.T) {
	cyvr := navdata.AirportSummary{ICAO: "CYVR", LatitudeDeg: 49.1947, LongitudeDeg: -123.1825,
		Frequencies: []navdata.Frequency{
			{Hz: 118700000, Service: navdata.ServiceTower, Name: "TWR South"},
			{Hz: 133100000, Service: navdata.ServiceApproach, Name: "Arrival Low Inner"},
		}}
	d, err := routing.NewDirectory(&withFields{
		published: dataset(
			navdata.PublishedStation{Airport: "CYVR", Role: contract.RoleTower, FrequencyHz: 118700000, Name: "TWR South"},
			navdata.PublishedStation{Airport: "CYVR", Role: contract.RoleApproach, FrequencyHz: 133100000, Name: "Arrival Low Inner"},
		),
		fields: []navdata.AirportSummary{cyvr},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)

	// Where AC21 was: over CBQ2, thirty-four miles east-northeast.
	arrival, found, err := d.AddresseeAloft(context.Background(), "CBQ2", 133100000, at(49.3908, -122.3739, 13266))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "CYVR", arrival.Facility)
	assert.Equal(t, contract.RoleApproach, arrival.Role)

	_, found, err = d.AddresseeAloft(context.Background(), "CBQ2", 118700000, at(49.3908, -122.3739, 13266))
	require.NoError(t, err)
	assert.False(t, found, "thirty-four miles out is not the tower being called")
}

// LaGuardia publishes 120.4 as "NEW YORK APP" and no departure position, so
// the dataset gives New York's approach control a departure position on the
// same channel. A call nobody handed goes to the earlier link in the chain,
// Departure; a pilot a centre handed to Approach is talking to Approach, and
// one Tower handed to Departure to Departure.
func TestASharedTerminalChannelIsAnsweredByTheRoleThePilotWasSentTo(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "KLGA", Role: contract.RoleApproach, FrequencyHz: 120400000, Name: "NEW YORK APP"},
		navdata.PublishedStation{Airport: "KLGA", Role: contract.RoleDeparture, FrequencyHz: 120400000, Name: "NEW YORK DEP"},
		navdata.PublishedStation{Airport: "KLGA", Role: contract.RoleTower, FrequencyHz: 118700000, Name: "TWR"},
	))
	ctx := context.Background()
	called, found, err := d.Addressee(ctx, "KLGA", 120400000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleDeparture, called.Role, "nobody handed: the earlier link answers")

	assert.Equal(t, contract.RoleApproach, d.SentTo(ctx, called, contract.RoleApproach).Role,
		"a centre handed the arrival to Approach")
	assert.Equal(t, contract.RoleDeparture, d.SentTo(ctx, called, contract.RoleDeparture).Role,
		"Tower handed the departure to Departure")
	assert.Equal(t, contract.RoleDeparture, d.SentTo(ctx, called, contract.RoleCenter).Role,
		"a role this channel does not have changes nothing")

	tower, _, err := d.Addressee(ctx, "KLGA", 118700000)
	require.NoError(t, err)
	assert.Equal(t, contract.RoleTower, d.SentTo(ctx, tower, contract.RoleDeparture).Role,
		"a channel only one role works is that role's whoever was handed where")
}

// Hanoi Noi Bai as the simulator publishes it: Delivery, two Tower positions
// and Approach, and no Ground.
func noiBai() published {
	return dataset(
		navdata.PublishedStation{Airport: "VVNB", Role: contract.RoleDelivery, FrequencyHz: 119250000, Name: "DEL"},
		navdata.PublishedStation{Airport: "VVNB", Role: contract.RoleTower, FrequencyHz: 118400000, Name: "TWR"},
		navdata.PublishedStation{Airport: "VVNB", Role: contract.RoleApproach, FrequencyHz: 125100000, Name: "APP"},
	)
}

// A towered field that publishes no Ground is one whose tower works ground
// control itself (FAA JO 7210.3 combined positions). Into Hanoi, Tower sent a
// landed aircraft to "contact Ground." with no number because there was none
// (T38). Ground is still its own controller, bound to the tower's position.
func TestATowerWorksGroundWhereTheFieldPublishesNone(t *testing.T) {
	d := directory(t, noiBai())

	ground, found, err := d.Resolve(context.Background(), "VVNB", contract.RoleGround, 118400000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.FrequencyHz(118400000), ground.FrequencyHz)
	assert.Equal(t, contract.RoleTower, ground.CombinedWith)
	assert.NotEqual(t, "VVNB_TWR", ground.ID, "two roles, one position: each keeps its own record")

	delivery, found, err := d.Resolve(context.Background(), "VVNB", contract.RoleDelivery, 119250000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Empty(t, delivery.CombinedWith, "a published Delivery is left alone")
}

// A call nobody handed on the tower's channel is the tower's. Ground working
// that channel too must not answer an aircraft on final calling the tower.
func TestAnUnhandedCallOnACombinedTowerChannelIsTheTowers(t *testing.T) {
	d := directory(t, noiBai())

	station, found, err := d.Addressee(context.Background(), "VVNB", 118400000)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, station.Role)
}

// An untowered field has no ground control to combine with anything.
func TestAnUntoweredFieldGetsNoGround(t *testing.T) {
	d := directory(t, dataset(
		navdata.PublishedStation{Airport: "CYND", Role: contract.RoleApproach, FrequencyHz: 128175000, Name: "APP"},
	))
	stations, err := d.At(context.Background(), "CYND")
	require.NoError(t, err)
	require.Len(t, stations, 1)
}

// The same claim decides who reaches the aircraft from the other side. After
// Montreal Centre handed AC4552 to Montreal Arrival on 118.9, every radar
// update asked whether the centre still reached the pilot on 118.9, was told
// yes because its list includes it, and the centre transmitted over Approach.
func TestACentreDoesNotReachAnAircraftOnAChannelAFieldClaims(t *testing.T) {
	d, err := routing.NewDirectory(&withSky{
		published: dataset(navdata.PublishedStation{
			Airport: "CYUL", Role: contract.RoleApproach, FrequencyHz: 118900000, Name: "MONTREAL ARR",
		}),
		// One facility, every channel under one ID, as EnrouteStations
		// publishes a centre: identified one at a time so neither is numbered.
		sky: append(
			navdata.IdentifyStations([]navdata.PublishedStation{
				{Airport: "CZUL", Role: contract.RoleCenter, FrequencyHz: 118475000, Name: "MONTREAL"},
			}),
			navdata.IdentifyStations([]navdata.PublishedStation{
				{Airport: "CZUL", Role: contract.RoleCenter, FrequencyHz: 118900000, Name: "MONTREAL", ClaimedBy: "CYUL"},
			})...),
	}, routing.DirectoryConfig{})
	require.NoError(t, err)
	ownship := at(45.6, -74.1, 3000)

	_, found, err := d.Reaches(context.Background(), "CZUL_CTR", 118900000, ownship)
	require.NoError(t, err)
	assert.False(t, found, "118.9 is Montreal Arrival's, whatever the centre lists")

	own, found, err := d.Reaches(context.Background(), "CZUL_CTR", 118475000, ownship)
	require.NoError(t, err)
	require.True(t, found, "the centre's own channel still reaches the pilot")
	assert.Equal(t, "CZUL_CTR", own.ID)
}
