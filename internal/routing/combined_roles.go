package routing

import (
	"strings"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// absorbed is, for a role a towered field may not publish, the published role
// whose position works it there instead.
//
// A facility may combine positions on one controller and one frequency (FAA JO
// 7210.3), and a towered field that publishes no Ground is one whose tower does
// ground control itself. The simulator's data for Hanoi Noi Bai lists Tower,
// Approach and Delivery and no Ground, and Tower sent a landed aircraft to
// "contact Ground." with nothing to tune (T38). The role is still its own
// controller; only the position and the channel are shared, which is what a
// combined position already means here.
var absorbed = []struct{ missing, by contract.Role }{
	{contract.RoleGround, contract.RoleTower},
	{contract.RoleDelivery, contract.RoleGround},
	{contract.RoleDelivery, contract.RoleTower},
}

// withAbsorbedRoles adds, for each role the field does not publish, a binding
// of that role to each position of the role that works it instead. Only a
// field with a tower gets any: an untowered field has no ground control to
// combine with anything.
func withAbsorbedRoles(stations []contract.StationView) []contract.StationView {
	publishes := func(role contract.Role) bool {
		for _, station := range stations {
			if station.Role == role {
				return true
			}
		}
		return false
	}
	if !publishes(contract.RoleTower) {
		return stations
	}
	for _, rule := range absorbed {
		if publishes(rule.missing) {
			continue
		}
		var hosts []contract.StationView
		for _, station := range stations {
			if station.Role == rule.by {
				hosts = append(hosts, station)
			}
		}
		for _, host := range hosts {
			combined := host
			combined.ID = absorbedID(host, rule.missing)
			combined.Role = rule.missing
			combined.CombinedWith = host.Role
			if host.CombinedWith != "" {
				combined.CombinedWith = host.CombinedWith
			}
			stations = append(stations, combined)
		}
	}
	return stations
}

// absorbedID names the binding after the position that hosts it, with the
// role it adds: VVNB_TWR working ground control is VVNB_TWR_GND.
func absorbedID(host contract.StationView, role contract.Role) string {
	return host.ID + "_" + strings.ToUpper(shortRole(role))
}

func shortRole(role contract.Role) string {
	switch role {
	case contract.RoleDelivery:
		return "del"
	case contract.RoleGround:
		return "gnd"
	case contract.RoleTower:
		return "twr"
	default:
		return string(role)
	}
}
