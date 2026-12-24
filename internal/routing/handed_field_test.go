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

// seoul is Incheon and Gimpo both publishing Seoul Approach on 119.75, as
// X-Plane's apt.dat does.
func seoul(t *testing.T) *routing.Directory {
	t.Helper()
	rksi := navdata.AirportSummary{ICAO: "RKSI", LatitudeDeg: 37.4625, LongitudeDeg: 126.4392,
		Frequencies: []navdata.Frequency{
			{Hz: 119100000, Service: navdata.ServiceApproach, Name: "SEOUL APP"},
			{Hz: 119750000, Service: navdata.ServiceApproach, Name: "SEOUL APP"},
		}}
	rkss := navdata.AirportSummary{ICAO: "RKSS", LatitudeDeg: 37.5583, LongitudeDeg: 126.7906,
		Frequencies: []navdata.Frequency{
			{Hz: 119750000, Service: navdata.ServiceApproach, Name: "SEOUL APP"},
		}}
	d, err := routing.NewDirectory(&withFields{
		published: dataset(
			navdata.PublishedStation{Airport: "RKSI", Role: contract.RoleApproach, FrequencyHz: 119100000, Name: "SEOUL APP"},
			navdata.PublishedStation{Airport: "RKSI", Role: contract.RoleApproach, FrequencyHz: 119750000, Name: "SEOUL APP"},
			navdata.PublishedStation{Airport: "RKSS", Role: contract.RoleApproach, FrequencyHz: 119750000, Name: "SEOUL APP"},
		),
		fields: []navdata.AirportSummary{rksi, rkss},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)
	return d
}

// Incheon Control handed AC21, bound for Incheon, to "Seoul Approach one one
// niner point seven five": Incheon's listing, RKSI_APP_2. The check-in on
// 119.75 was resolved by distance from RK52, Gimpo was nearer, and Gimpo's
// approach answered "radar contact, southeast of Gimpo" and refused an
// approach to Incheon's runway (A32). The pilot was calling who they were
// sent to.
func TestACallOnTheHandedChannelReachesTheAirportPositionNamed(t *testing.T) {
	d := seoul(t)
	inbound := at(37.372, 127.422, 22514)

	unnamed, found, err := d.AddresseeAloft(context.Background(), "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSS", unnamed.Facility, "without the handoff the nearer field answers")

	incheon, found, err := d.HandedAtField(context.Background(), "RKSI_APP_2", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSI_APP_2", incheon.ID)
	assert.Equal(t, "RKSI", incheon.Facility)
}

// The handoff is still checked against where the aircraft is and what it
// called on: an hour away, or on another channel, it is not that position.
func TestTheHandedAirportPositionMustBeInReach(t *testing.T) {
	d := seoul(t)

	_, found, err := d.HandedAtField(context.Background(), "RKSI_APP_2", 119750000, at(35.5, 129.5, 30000))
	require.NoError(t, err)
	assert.False(t, found, "far beyond the terminal area")

	_, found, err = d.HandedAtField(context.Background(), "RKSI_APP_2", 119100000, at(37.372, 127.422, 22514))
	require.NoError(t, err)
	assert.False(t, found, "not the channel it was handed on")
}

// handoffs is who has been working one flight, as activation records it.
type handoffs struct {
	role     contract.Role
	awaiting contract.Role
	on       contract.FrequencyHz
	handed   string
	worked   []string
	failing  bool
}

func (h *handoffs) HandedTo(context.Context, string) (contract.Role, bool, error) {
	return h.role, h.role != "", nil
}

func (h *handoffs) AwaitingReply(context.Context, string) (contract.Role, contract.FrequencyHz, bool, error) {
	return h.awaiting, h.on, h.awaiting != "", nil
}

func (h *handoffs) HandedContact(context.Context, string) (string, contract.FrequencyHz, error) {
	return h.handed, 0, nil
}

func (h *handoffs) WorkedStations(context.Context, string) ([]string, error) {
	if h.failing {
		return nil, assert.AnError
	}
	return h.worked, nil
}

// One question, custody first. A pilot calling Seoul Approach on 119.75 that
// Incheon's approach has been working reaches Incheon's, with no handoff on
// record and Gimpo nearer; a call nobody handed and nobody has worked is
// placed by where the aircraft is.
func TestACallReachesWhoeverHasBeenWorkingThePilot(t *testing.T) {
	d := seoul(t)
	inbound := at(37.372, 127.422, 22514)

	worked, found, err := d.Calling(context.Background(), &handoffs{worked: []string{"RKSI_APP_2"}},
		"flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSI_APP_2", worked.ID)

	cold, found, err := d.Calling(context.Background(), &handoffs{}, "flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSS", cold.Facility, "nobody holds it: the nearest field publishing the channel")

	unread, found, err := d.Calling(context.Background(), &handoffs{failing: true}, "flight-a", "RK52", 119750000, inbound)
	require.NoError(t, err, "an unreadable record costs custody, not the call")
	require.True(t, found)
	assert.Equal(t, "RKSS", unread.Facility)
}

// Airborne, the airport underneath is one field among those in reach and not
// asked first. Over RKSI's own field at 3,000 feet with Gimpo named nearest,
// a call on a channel only Incheon publishes is Incheon's.
func TestAirborneTheNearestAirportIsNotAskedFirst(t *testing.T) {
	d := seoul(t)

	station, found, err := d.AddresseeAloft(context.Background(), "RKSS", 119100000, at(37.46, 126.44, 3000))
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, "RKSI_APP", station.ID)
}

// Noi Bai's published positions.
var (
	noiBaiDelivery = navdata.PublishedStation{Airport: "VVNB", Role: contract.RoleDelivery, FrequencyHz: 119250000, Name: "DEL"}
	noiBaiTower    = navdata.PublishedStation{Airport: "VVNB", Role: contract.RoleTower, FrequencyHz: 118400000, Name: "TWR"}
)

// parkedAtNoiBai is a directory of Noi Bai publishing these positions, and an
// aircraft parked there.
func parkedAtNoiBai(t *testing.T, stations ...navdata.PublishedStation) (*routing.Directory, contract.AircraftState) {
	t.Helper()
	vvnb := navdata.AirportSummary{ICAO: "VVNB", LatitudeDeg: 21.2212, LongitudeDeg: 105.8072,
		Frequencies: []navdata.Frequency{{Hz: 118400000, Service: navdata.ServiceTower, Name: "TWR"}}}
	d, err := routing.NewDirectory(&withFields{
		published: dataset(stations...),
		fields:    []navdata.AirportSummary{vvnb},
	}, routing.DirectoryConfig{})
	require.NoError(t, err)
	return d, contract.AircraftState{LatitudeDeg: 21.2212, LongitudeDeg: 105.8072, OnGround: true}
}

// Noi Bai publishes no Ground, so its tower works ground control on 118.4. A
// landed pilot Tower told "remain this frequency" and handed to Ground is
// talking to Ground on the next call, though Tower is the position they have
// been working (T38).
func TestALandedPilotOnACombinedChannelReachesTheRoleTheyWereSentTo(t *testing.T) {
	d, parked := parkedAtNoiBai(t, noiBaiDelivery, noiBaiTower)

	tower, found, err := d.Calling(context.Background(), &handoffs{worked: []string{"VVNB_TWR"}},
		"flight-a", "VVNB", 118400000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, tower.Role, "nobody has been handed anywhere yet")

	ground, found, err := d.Calling(context.Background(), &handoffs{role: contract.RoleGround, worked: []string{"VVNB_TWR"}},
		"flight-a", "VVNB", 118400000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleGround, ground.Role)
	assert.Equal(t, contract.FrequencyHz(118400000), ground.FrequencyHz)
}

// Queenstown, 10 November 2026: Ground on the tower's channel gave a taxi and
// offered the aircraft to Tower a second later. The readback is Ground's,
// whoever the aircraft was handed to since; a wait said on another channel
// claims nothing here.
func TestAReadbackOnACombinedChannelReachesTheSeatThatSaidIt(t *testing.T) {
	d, parked := parkedAtNoiBai(t, noiBaiTower)

	readback, found, err := d.Calling(context.Background(), &handoffs{
		role: contract.RoleTower, awaiting: contract.RoleGround, on: 118400000, worked: []string{"VVNB_TWR_GND"},
	}, "flight-a", "VVNB", 118400000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleGround, readback.Role)

	elsewhere, found, err := d.Calling(context.Background(), &handoffs{
		role: contract.RoleTower, awaiting: contract.RoleGround, on: 121900000, worked: []string{"VVNB_TWR_GND"},
	}, "flight-a", "VVNB", 118400000, parked)
	require.NoError(t, err)
	require.True(t, found)
	assert.Equal(t, contract.RoleTower, elsewhere.Role, "a wait on another channel is not this call")
}

// Noi Bai's tower works ground control on 118.4. A press of Ground's button
// on that channel reaches Ground whoever the call would otherwise have
// reached, because the key is Ground's; a role not on the channel is not
// reached by naming it, and asking for the menu asks both roles.
func TestAPressOnACombinedChannelReachesTheRoleWhoseButtonItWas(t *testing.T) {
	d, parked := parkedAtNoiBai(t, noiBaiDelivery, noiBaiTower)
	tower, found, err := d.Calling(context.Background(), &handoffs{worked: []string{"VVNB_TWR"}},
		"flight-a", "VVNB", 118400000, parked)
	require.NoError(t, err)
	require.True(t, found)
	require.Equal(t, contract.RoleTower, tower.Role)

	ground := d.Pressed(context.Background(), tower, contract.RoleGround)
	assert.Equal(t, contract.RoleGround, ground.Role, "Ground's button is Ground's")
	assert.Equal(t, contract.FrequencyHz(118400000), ground.FrequencyHz)

	delivery := d.Pressed(context.Background(), tower, contract.RoleDelivery)
	assert.Equal(t, contract.RoleTower, delivery.Role, "Delivery is not on 118.4, so naming it changes nothing")
	assert.Equal(t, contract.RoleTower, d.Pressed(context.Background(), tower, "").Role)

	var roles []contract.Role
	for _, position := range d.Sharing(context.Background(), tower) {
		roles = append(roles, position.Role)
	}
	assert.Equal(t, contract.RoleTower, roles[0], "the call's own position first")
	assert.ElementsMatch(t, []contract.Role{contract.RoleTower, contract.RoleGround}, roles)
}

// The seats a tower works on its own channel are that tower's: one person,
// one voice. A published position is its own host.
func TestACombinedPositionIsHostedByThePublishedOne(t *testing.T) {
	d, err := routing.NewDirectory(&withFields{
		published: dataset(navdata.PublishedStation{Airport: "NZQN", Role: contract.RoleTower, FrequencyHz: 118100000, Name: "TWR"}),
	}, routing.DirectoryConfig{})
	require.NoError(t, err)
	stations, err := d.At(context.Background(), "NZQN")
	require.NoError(t, err)
	var tower string
	for _, station := range stations {
		if station.Role == contract.RoleTower {
			tower = station.ID
		}
	}
	require.NotEmpty(t, tower)
	for _, station := range stations {
		assert.Equal(t, tower, d.Host(context.Background(), "NZQN", station.ID), "station %s", station.ID)
	}
	assert.Len(t, stations, 3, "tower, and the ground and delivery it works")
}
