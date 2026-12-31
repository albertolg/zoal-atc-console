package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// A centre is published as one block, one boundary and a flat list of channels
// with no names on them. The names are in apt.dat: Toronto Centre's first
// channel, 119.700, is published at Hamilton, inside CZYZ, as "Toronto Terminal
// APP". These tests cover the join in both directions: a name that denies the
// channel to the centre, and a name that confirms it.

// czyz is Toronto's shape: a box over southern Ontario and the first three
// channels the file actually lists.
func czyz(channels ...contract.FrequencyHz) navdata.Facility {
	return navdata.Facility{
		Name: "TORONTO", FacilityID: "CZYZ", Role: contract.RoleCenter, Published: "ctr",
		Frequencies: channels,
		Airspace: []navdata.Volume{{
			FloorFt: 0, CeilingFt: 60000,
			Points: []navdata.Point{
				{LatitudeDeg: 41.0, LongitudeDeg: -84.0},
				{LatitudeDeg: 41.0, LongitudeDeg: -74.0},
				{LatitudeDeg: 48.0, LongitudeDeg: -74.0},
				{LatitudeDeg: 48.0, LongitudeDeg: -84.0},
			},
		}},
	}
}

func field(icao string, lat, lon float64, frequencies ...navdata.Frequency) *navdata.Airport {
	return &navdata.Airport{
		ICAO: icao, LatitudeDeg: lat, LongitudeDeg: lon, Frequencies: frequencies,
	}
}

// Hamilton's rows, verbatim from apt.dat.
func hamilton() *navdata.Airport {
	return field("CYHM", 43.1736, -79.9350,
		navdata.Frequency{Hz: 119700000, Name: "Toronto Terminal APP", Service: navdata.ServiceApproach, Code: "1055"},
		navdata.Frequency{Hz: 119700000, Name: "Toronto Terminal DEP", Service: navdata.ServiceDeparture, Code: "1056"},
	)
}

func TestAChannelAFieldInsidePublishesAsTerminalIsNotTheCentres(t *testing.T) {
	facilities := []navdata.Facility{czyz(119700000, 124020000, 124070000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{"CYHM": hamilton()})

	assert.Equal(t, []contract.FrequencyHz{119700000}, facilities[0].ClaimedElsewhere)
	assert.Equal(t, contract.FrequencyHz(124020000), facilities[0].Channel(),
		"the first channel the file lists that nobody else has claimed")
}

// Sudbury publishes 135.500 as "CTR Toronto" and North Bay publishes 127.250 as
// "PALToronto Ctr". Those confirm the centre's own channels, so the names have
// to be read rather than the collisions counted.
func TestAChannelAFieldPublishesAsTheCentreIsStillTheCentres(t *testing.T) {
	facilities := []navdata.Facility{czyz(135500000, 127250000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		"CYSB": field("CYSB", 46.6250, -80.7989,
			navdata.Frequency{Hz: 135500000, Name: "CTR Toronto", Service: navdata.ServiceCenter, Code: "1054"}),
		"CYYB": field("CYYB", 46.3636, -79.4228,
			navdata.Frequency{Hz: 127250000, Name: "PALToronto Ctr", Service: navdata.ServiceCenter, Code: "1056"}),
	})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, contract.FrequencyHz(135500000), facilities[0].Channel())
}

// Toronto's own arrival position is on 132.800, published by CYYZ as
// "Arrivals". It is near the middle of CZYZ and it is not the centre.
func TestTheFieldsOwnArrivalPositionIsNotTheCentres(t *testing.T) {
	facilities := []navdata.Facility{czyz(132800000, 124020000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		"CYYZ": field("CYYZ", 43.6772, -79.6306,
			navdata.Frequency{Hz: 132800000, Name: "Arrivals", Service: navdata.ServiceApproach, Code: "1055"}),
	})

	assert.Equal(t, contract.FrequencyHz(124020000), facilities[0].Channel())
}

// A field outside the boundary says nothing, because VHF channels are reused
// all over the world.
func TestAFieldOutsideTheAirspaceClaimsNothing(t *testing.T) {
	facilities := []navdata.Facility{czyz(119700000, 124020000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		// Helsinki publishes 119.700 as its tower.
		"EFHK": field("EFHK", 60.3172, 24.9633,
			navdata.Frequency{Hz: 119700000, Name: "TWR", Service: navdata.ServiceTower, Code: "1054"}),
	})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, contract.FrequencyHz(119700000), facilities[0].Channel(),
		"unchanged, because nothing inside this airspace said otherwise")
}

// With every channel claimed there is no better answer than the first
// published.
func TestEveryChannelClaimedFallsBackToTheFirstPublished(t *testing.T) {
	facilities := []navdata.Facility{czyz(119700000, 132800000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		"CYHM": hamilton(),
		"CYYZ": field("CYYZ", 43.6772, -79.6306,
			navdata.Frequency{Hz: 132800000, Name: "Arrivals", Service: navdata.ServiceApproach, Code: "1055"}),
	})

	assert.Len(t, facilities[0].ClaimedElsewhere, 2)
	assert.Equal(t, contract.FrequencyHz(119700000), facilities[0].Channel())
}

// One channel is not a choice, so nothing is taken away. A facility published
// on one frequency that a field inside it also uses must not lose the only
// channel it has.
func TestASinglePublishedChannelIsNeverClaimed(t *testing.T) {
	facilities := []navdata.Facility{czyz(119700000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{"CYHM": hamilton()})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, contract.FrequencyHz(119700000), facilities[0].Channel())
}

// A facility with no boundary has no inside for a field to be in.
func TestAFacilityWithNoAirspaceClaimsNothing(t *testing.T) {
	facilities := []navdata.Facility{{
		Name: "TORONTO", FacilityID: "CZYZ", Role: contract.RoleCenter,
		Frequencies: []contract.FrequencyHz{119700000, 124020000},
	}}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{"CYHM": hamilton()})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, contract.FrequencyHz(119700000), facilities[0].Channel())
}

// A field at 0, 0 has no position, whatever its records say.
func TestAFieldWithNoPositionClaimsNothing(t *testing.T) {
	facilities := []navdata.Facility{czyz(119700000, 124020000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		"BROKEN": field("BROKEN", 0, 0,
			navdata.Frequency{Hz: 119700000, Name: "TWR", Service: navdata.ServiceTower, Code: "1054"}),
	})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
}

// An ATIS or a CTAF sharing a centre's channel is a data collision, not a
// position, so a call there is still the centre's. The simulator plays a
// field's recorded broadcast on its channel, so the centre does not send a
// pilot to one while it has another.
func TestAnUncontrolledServiceClaimsNothing(t *testing.T) {
	facilities := []navdata.Facility{czyz(128300000, 124020000)}
	navdata.ClaimChannels(facilities, map[string]*navdata.Airport{
		"CYIO": field("CYIO", 43.5, -79.0,
			navdata.Frequency{Hz: 128300000, Name: "AWOS", Service: navdata.ServiceATIS, Code: "1050"}),
	})

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, []contract.FrequencyHz{128300000}, facilities[0].Broadcast)
	assert.Equal(t, contract.FrequencyHz(124020000), facilities[0].Channel())
	assert.Equal(t, "CZYZ_CTR", facilities[0].PositionID(128300000), "a call there still reaches the centre")
}

func TestAFacilityWithNoChannelsAnswersNothing(t *testing.T) {
	require.Zero(t, (&navdata.Facility{}).Channel())
}

// A call on a claimed channel is routed to the field that claimed it, so which
// of several fields that is cannot depend on the build (#1438).
func TestTheSameFieldClaimsASharedChannelInEveryBuild(t *testing.T) {
	approach := navdata.Frequency{Hz: 119700000, Name: "Toronto Terminal APP", Service: navdata.ServiceApproach, Code: "1055"}
	for range 20 {
		airports := map[string]*navdata.Airport{}
		for _, icao := range []string{"CYTZ", "CYKF", "CYHM", "CYOO", "CYSN"} {
			airports[icao] = field(icao, 43.5, -79.9, approach)
		}
		facilities := []navdata.Facility{czyz(119700000, 124020000)}
		navdata.ClaimChannels(facilities, airports)
		require.Equal(t, "CYHM", facilities[0].ClaimedBy[119700000])
	}
}
