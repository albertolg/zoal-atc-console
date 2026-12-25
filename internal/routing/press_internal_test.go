package routing

import (
	"context"
	"log/slog"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
	"github.com/x-z7a/zoal-atc-console/internal/turn"
)

type seville []navdata.PublishedStation

func (s seville) PublishedStations(context.Context, ...string) ([]navdata.PublishedStation, error) {
	return s, nil
}

type offered map[contract.Role]contract.Menu

func (o offered) OfferedMenu(_ context.Context, _ string, role contract.Role, _ string) (contract.Menu, bool, error) {
	menu, found := o[role]
	return menu, found, nil
}

// Seville's Approach and Departure work one channel, and both offer "Check in".
// The aircraft was handed to Departure, but the cockpit's one button was drawn
// from Approach's menu.
func TestAPressBothSeatsOfferedReachesTheSeatTheAircraftWasHandedTo(t *testing.T) {
	d, err := NewDirectory(seville(navdata.IdentifyStations([]navdata.PublishedStation{
		{Airport: "LEZL", Role: contract.RoleTower, FrequencyHz: 118100000, Name: "TWR"},
		{Airport: "LEZL", Role: contract.RoleApproach, FrequencyHz: 128500000, Name: "APP"},
		{Airport: "LEZL", Role: contract.RoleDeparture, FrequencyHz: 128500000, Name: "APP"},
	})), DirectoryConfig{})
	require.NoError(t, err)
	approach, found, err := d.Addressee(context.Background(), "LEZL", 128500000)
	require.NoError(t, err)
	require.True(t, found)
	departure := d.SentTo(context.Background(), approach, contract.RoleDeparture)
	require.Equal(t, contract.RoleDeparture, departure.Role, "Departure is bound beside Approach")

	menus := offered{
		contract.RoleApproach:  {Items: []contract.MenuItem{{Key: "check_in", Label: "Check in"}, {Key: "ask:atis", Label: "ATIS?"}}},
		contract.RoleDeparture: {Items: []contract.MenuItem{{Key: "check_in", Label: "Check in"}}},
	}
	w := &Worker{directory: d, menus: menus, log: slog.New(slog.DiscardHandler)}
	press := func(key string) (contract.StationView, string) {
		return w.pressedFor(context.Background(), turn.Completed{
			FlightID: "fd1deb", Source: turn.SourceMenu, Selection: key, SelectionRole: string(contract.RoleApproach),
		}, departure)
	}

	to, key := press("check_in")
	assert.Equal(t, contract.RoleDeparture, to.Role, "the call both offered is the handed seat's")
	assert.Equal(t, "check_in", key)

	to, key = press("ask:atis")
	assert.Equal(t, contract.RoleApproach, to.Role, "a call only Approach offered is Approach's")
	assert.Equal(t, "ask:atis", key)

	w.menus = nil
	to, _ = press("check_in")
	assert.Equal(t, contract.RoleApproach, to.Role, "with nothing kept, the button's seat, as before")
}
