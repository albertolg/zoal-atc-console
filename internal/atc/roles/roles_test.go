package roles_test

import (
	"reflect"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/atc/roles"
)

// radioNames is contract.Telephony under another name, because its one method
// is called Telephony too and an embedded field of that name would hide it.
type radioNames = contract.Telephony

// everyPort is a console that offers everything, each port an adapter of its
// own so one handed over in another's place is seen.
func everyPort() roles.Dependencies {
	return roles.Dependencies{
		Model:         &struct{ contract.LanguageModel }{},
		Surfaces:      &struct{ contract.Surfaces }{},
		Airports:      &struct{ contract.Airports }{},
		Nearby:        &struct{ contract.NearbyAirports }{},
		Stations:      &struct{ contract.Stations }{},
		Sectors:       &struct{ contract.Sectors }{},
		Weather:       &struct{ contract.Weather }{},
		Runways:       &struct{ contract.Runways }{},
		Airspace:      &struct{ contract.Airspace }{},
		Terminal:      &struct{ contract.TerminalAreas }{},
		Jurisdictions: &struct{ contract.Jurisdictions }{},
		Field:         &struct{ contract.Configuration }{},
		Plans:         &struct{ contract.FlightPlans }{},
		Strips:        &struct{ contract.Strips }{},
		Codes:         &struct{ contract.BeaconCodes }{},
		Zones:         &struct{ contract.SurfaceZones }{},
		Fixes:         &struct{ contract.Fixes }{},
		Declination:   &struct{ contract.Declination }{},
		Wake:          &struct{ contract.WakeCategories }{},
		Sizes:         &struct{ contract.AircraftSizes }{},
		Stands:        &struct{ contract.Stands }{},
		Telephony:     &struct{ radioNames }{},
		Levels:        &struct{ contract.Levels }{},
		Landing:       &struct{ contract.LandingOrder }{},
		Terrain:       &struct{ contract.Terrain }{},
		ATIS:          &struct{ contract.ATIS }{},
		Exchanges:     &struct{ contract.Exchanges }{},
		Settings:      &struct{ contract.Settings }{},
	}
}

// ports is the adapter behind each port a struct holds, by the port's type.
// Zero is a port it declares and holds nothing for.
func ports(holder reflect.Value) map[reflect.Type]uintptr {
	held := map[reflect.Type]uintptr{}
	for index := range holder.NumField() {
		field := holder.Field(index)
		if field.Kind() != reflect.Interface {
			continue
		}
		held[field.Type()] = 0
		if !field.IsNil() {
			held[field.Type()] = field.Elem().Pointer()
		}
	}
	return held
}

// A controller treats an absent port as a console without that fact, so a port
// left out of the wiring causes no failure anywhere else.
func TestEveryPortARoleDeclaresIsTheOneTheConsoleOffers(t *testing.T) {
	t.Parallel()
	deps := everyPort()
	offered := ports(reflect.ValueOf(deps))
	for port, adapter := range offered {
		require.NotZero(t, adapter, "everyPort offers no %s", port)
	}
	for index, module := range roles.Modules(contract.Roles, deps) {
		role := contract.Roles[index]
		t.Run(string(role), func(t *testing.T) {
			t.Parallel()
			declared := ports(reflect.ValueOf(module).Elem())
			require.NotEmpty(t, declared)
			for port, adapter := range declared {
				assert.Equal(t, offered[port], adapter, "%s was not handed the console's %s", role, port)
			}
		})
	}
}

// Shared authority has one owner. A second role holding the runway or the code
// pool could give away what the first had already promised.
func TestSharedAuthorityIsHandedOnlyToTheRoleThatExercisesIt(t *testing.T) {
	t.Parallel()
	holders := map[reflect.Type][]contract.Role{}
	for index, module := range roles.Modules(contract.Roles, everyPort()) {
		for port, adapter := range ports(reflect.ValueOf(module).Elem()) {
			if adapter != 0 {
				holders[port] = append(holders[port], contract.Roles[index])
			}
		}
	}
	assert.Equal(t, []contract.Role{contract.RoleTower}, holders[reflect.TypeFor[contract.Runways]()])
	assert.Equal(t, []contract.Role{contract.RoleGround}, holders[reflect.TypeFor[contract.SurfaceZones]()])
	assert.Equal(t, []contract.Role{contract.RoleGround}, holders[reflect.TypeFor[contract.Stands]()])
	assert.Equal(t, []contract.Role{contract.RoleDelivery}, holders[reflect.TypeFor[contract.BeaconCodes]()])
	assert.ElementsMatch(t, []contract.Role{contract.RoleDeparture, contract.RoleApproach, contract.RoleCenter},
		holders[reflect.TypeFor[contract.Levels]()], "the radar positions, and no other, separate by assigned level")
	assert.Equal(t, []contract.Role{contract.RoleApproach}, holders[reflect.TypeFor[contract.LandingOrder]()])
}

func TestModulesAreTheRolesAskedForInTheOrderAsked(t *testing.T) {
	t.Parallel()
	asked := []contract.Role{contract.RoleCenter, contract.RoleDelivery, contract.RoleTower}
	var built []contract.Role
	for _, module := range roles.Modules(asked, roles.Dependencies{}) {
		definition := module.Definition()
		built = append(built, definition.Role)
	}
	assert.Equal(t, asked, built)
	assert.Empty(t, roles.Modules(nil, roles.Dependencies{}))
}
