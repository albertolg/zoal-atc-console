package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// Minneapolis Center as atc.dat files it: one boundary twice, the surface to
// 17,999 feet and FL180 to FL600, each with the same seventy-five channels.
// The first it lists is 118.05, which Aitkin publishes as Minneapolis
// Approach and Roscommon, in northern Michigan, as its ASOS.
func minneapolis(floor, ceiling float64) navdata.Facility {
	return navdata.Facility{
		Name: "MINNEAPOLIS", FacilityID: "KZMP", Role: contract.RoleCenter, Published: "ctr",
		Frequencies: []contract.FrequencyHz{118050000, 118825000, 118850000, 121050000},
		Airspace: []navdata.Volume{{FloorFt: floor, CeilingFt: ceiling, Points: []navdata.Point{
			{LatitudeDeg: 39.5, LongitudeDeg: -103}, {LatitudeDeg: 49.4, LongitudeDeg: -103},
			{LatitudeDeg: 49.4, LongitudeDeg: -82.2}, {LatitudeDeg: 39.5, LongitudeDeg: -82.2},
		}}},
	}
}

func minneapolisFields() map[string]*navdata.Airport {
	return map[string]*navdata.Airport{
		"KAIT": field("KAIT", 46.55, -93.68,
			navdata.Frequency{Hz: 118050000, Name: "MINNEAPOLIS APP/DEP", Service: navdata.ServiceApproach, Code: "1055"}),
		"KHTL": field("KHTL", 44.36, -84.67,
			navdata.Frequency{Hz: 118050000, Name: "ASOS", Service: navdata.ServiceATIS, Code: "1050"}),
		"I43": field("I43", 42.1, -84.9,
			navdata.Frequency{Hz: 118825000, Name: "AWOS 3", Service: navdata.ServiceATIS, Code: "1050"}),
		"KJMR": field("KJMR", 45.89, -93.27),
	}
}

// The block above FL180 is over the same fields as the one below it, and what
// they publish is evidence about its channels too. Asked at the surface it was
// over none of them, and told every aircraft at cruise across eight states to
// call 118.05, where the simulator played Roscommon's ASOS.
func TestACentresUpperBlockIsOverTheFieldsBeneathIt(t *testing.T) {
	facilities := []navdata.Facility{minneapolis(0, 17999), minneapolis(18000, 60000)}
	navdata.ClaimChannels(facilities, minneapolisFields())
	navdata.PlaceSectors(facilities, minneapolisFields(), map[string][]contract.FrequencyHz{
		"KJMR": {121050000},
	})

	for _, facility := range facilities {
		assert.Equal(t, []contract.FrequencyHz{118050000}, facility.ClaimedElsewhere, "Aitkin's approach")
		assert.Equal(t, contract.FrequencyHz(118850000), facility.Channel(),
			"not the approach's, nor a channel a field broadcasts its weather on")
		assert.Equal(t, "KZMP_CTR_121050", facility.PositionID(121050000), "Mora's sector, at either level")
	}
	_, channel := facilities[1].PositionAt(44.4, -84.7, 35000)
	assert.Equal(t, contract.FrequencyHz(118850000), channel, "over Roscommon at FL350")
}

// A recorded broadcast is nobody's position: a call on the channel still
// reaches the centre, and where every free channel is one, it is still named
// rather than nothing.
func TestABroadcastChannelIsTheCentresLastResort(t *testing.T) {
	facilities := []navdata.Facility{minneapolis(0, 60000)}
	facilities[0].Frequencies = []contract.FrequencyHz{118050000, 118825000}
	airports := minneapolisFields()
	delete(airports, "KAIT")
	navdata.ClaimChannels(facilities, airports)

	assert.Empty(t, facilities[0].ClaimedElsewhere)
	assert.Equal(t, []contract.FrequencyHz{118050000, 118825000}, facilities[0].Broadcast)
	assert.Equal(t, contract.FrequencyHz(118050000), facilities[0].Channel())
	assert.Equal(t, "KZMP_CTR", facilities[0].PositionID(118050000))
}
