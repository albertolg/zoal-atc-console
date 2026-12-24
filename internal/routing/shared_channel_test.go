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

// sharedChannelSky is Boston Center east of a meridian and New York Center west
// of it, both publishing 118.55 as X-Plane's atc.dat does, with State College
// airport listing New York's 118.55 as well.
type sharedChannelSky struct {
	published
	boundaryLon float64
}

func (s *sharedChannelSky) EnrouteStations(_ context.Context, _, longitude, _ float64) ([]navdata.PublishedStation, error) {
	if longitude > s.boundaryLon {
		return navdata.IdentifyStations([]navdata.PublishedStation{
			{Airport: "KZBW", Role: contract.RoleCenter, FrequencyHz: 118550000, Name: "BOSTON"},
		}), nil
	}
	return navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "KZNY", Role: contract.RoleCenter, FrequencyHz: 118550000, Name: "NEW YORK"},
	}), nil
}

func newYorkAndBoston(t *testing.T) *routing.Directory {
	t.Helper()
	d, err := routing.NewDirectory(&sharedChannelSky{
		published: dataset(navdata.PublishedStation{
			Airport: "KUNV", Role: contract.RoleCenter, FrequencyHz: 118550000, Name: "NEW YORK CTR",
		}),
		boundaryLon: -75.0,
	}, routing.DirectoryConfig{})
	require.NoError(t, err)
	return d
}

func southwestbound(longitude float64) contract.AircraftState {
	return contract.AircraftState{
		LatitudeDeg: 42.0, LongitudeDeg: longitude, AltitudeFtMSL: 38000,
		HeadingDeg: 250, GroundspeedKts: 450,
	}
}

// Out of CYUL, Boston said "contact New York Center one one eight point five
// five" a minute short of the line, and the check-in on 118.55, keyed up in
// Boston's sky as a transfer is (FAA JO 7110.65 5-4-5), was answered by Boston
// with "roger": Boston publishes 118.55 too. The pilot was calling who they
// were sent to.
func TestACallOnTheHandedChannelReachesThePositionNamed(t *testing.T) {
	d := newYorkAndBoston(t)
	inBoston := southwestbound(-74.9)

	unnamed, found, err := d.AddresseeAloft(context.Background(), "", 118550000, inBoston)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KZBW", unnamed.Facility, "without the handoff the sky overhead answers")

	newYork, found, err := d.Handed(context.Background(), "KZNY_CTR", 118550000, inBoston)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KZNY_CTR", newYork.ID)
	assert.Equal(t, contract.RoleCenter, newYork.Role)
}

// The handoff is checked against the sky. A position the aircraft is nowhere
// near, or a different channel from the one it was handed on, is not who it is
// calling.
func TestTheHandedPositionMustBeWhereTheAircraftIs(t *testing.T) {
	d := newYorkAndBoston(t)

	_, found, err := d.Handed(context.Background(), "KZNY_CTR", 118550000, southwestbound(-70.0))
	require.NoError(t, err)
	assert.False(t, found, "an hour from New York's sky")

	_, found, err = d.Handed(context.Background(), "KZNY_CTR", 132450000, southwestbound(-74.9))
	require.NoError(t, err)
	assert.False(t, found, "not the channel it was handed on")
}

// State College publishes New York Center's 118.55, and as the simulator's
// nearest airport its listing answered for New York Center — with none of New
// York's record, so it told the pilot four times to contact the frequency they
// were on. Airborne, the listing is the centre overhead.
func TestAnAirportsListingOfACentreIsThatCentre(t *testing.T) {
	d := newYorkAndBoston(t)

	aloft, found, err := d.AddresseeAloft(context.Background(), "KUNV", 118550000, southwestbound(-77.8))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KZNY_CTR", aloft.ID)

	parked := at(40.85, -77.85, 1200)
	parked.OnGround = true
	listing, found, err := d.AddresseeAloft(context.Background(), "KUNV", 118550000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KUNV", listing.Facility, "on the ground the field's listing is how it reaches the centre")
}

// stateCollegeClearance is New York Center over central Pennsylvania, with
// State College listing the centre's 118.55 as its clearance delivery, as
// KUNV, N47 and KDYL do in X-Plane's apt.dat.
type stateCollegeClearance struct {
	sharedChannelSky
	fields []navdata.AirportSummary
}

func (s *stateCollegeClearance) Airports(context.Context) ([]navdata.AirportSummary, error) {
	return s.fields, nil
}

// At FL360 over State College an airliner caught by the bubble checked in
// with New York Center on 118.55, and the call reached KUNV's clearance
// delivery: the nearest field publishing the channel. Delivery has nothing to
// say to an aircraft at cruise, so it never answered and the aircraft flew
// through on nobody's frequency. Airborne, the field's clearance listing of
// the centre's channel is the centre; on the ramp it is still the field's.
func TestAClearanceListingOfACentresChannelIsTheCentreAloft(t *testing.T) {
	d, err := routing.NewDirectory(&stateCollegeClearance{
		published: dataset(navdata.PublishedStation{
			Airport: "KUNV", Role: contract.RoleDelivery, FrequencyHz: 118550000, Name: "NEW YORK CTR CLNC DEL",
		}),
		boundaryLon: -75.0,
		fields: []navdata.AirportSummary{{ICAO: "KUNV", LatitudeDeg: 40.8493, LongitudeDeg: -77.8487,
			Frequencies: []navdata.Frequency{{Hz: 118550000, Service: navdata.ServiceDelivery, Name: "NEW YORK CTR CLNC DEL"}}}},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)

	cruising := contract.AircraftState{LatitudeDeg: 40.92, LongitudeDeg: -78.03, AltitudeFtMSL: 36000,
		HeadingDeg: 250, GroundspeedKts: 460}
	aloft, found, err := d.AddresseeAloft(context.Background(), "", 118550000, cruising)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "KZNY_CTR", aloft.ID)
	assert.Equal(t, contract.RoleCenter, aloft.Role)

	parked := at(40.85, -77.85, 1200)
	parked.OnGround = true
	listing, found, err := d.AddresseeAloft(context.Background(), "KUNV", 118550000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleDelivery, listing.Role, "on the ramp it is the field's clearance delivery")
}
