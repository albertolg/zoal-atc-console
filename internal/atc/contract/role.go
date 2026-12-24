package contract

import (
	"fmt"
	"slices"
)

// Role is an independently implemented aircraft-facing controller policy.
type Role string

const (
	RoleDelivery  Role = "delivery"
	RoleGround    Role = "ground"
	RoleTower     Role = "tower"
	RoleDeparture Role = "departure"
	RoleApproach  Role = "approach"
	RoleCenter    Role = "center"
	RoleOceanic   Role = "oceanic"
)

// Roles is the complete aircraft-facing control chain. The order is for stable
// presentation only; routing must use an explicit assignment.
var Roles = []Role{
	RoleDelivery,
	RoleGround,
	RoleTower,
	RoleDeparture,
	RoleApproach,
	RoleCenter,
	RoleOceanic,
}

// Valid reports whether the role is one the runtime knows how to host.
func (r Role) Valid() bool {
	return slices.Contains(Roles, r)
}

// Validate returns a descriptive error for an unknown role.
func (r Role) Validate() error {
	if !r.Valid() {
		return fmt.Errorf("atc contract: unknown controller role %q", r)
	}
	return nil
}
