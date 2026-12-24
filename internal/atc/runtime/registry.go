package runtime

import (
	"fmt"
	"slices"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// Registry is the explicit controller roster assembled by cmd/console.
// It intentionally avoids init-time registration.
type Registry struct {
	modules map[contract.Role]contract.Module
}

func NewRegistry(modules ...contract.Module) (*Registry, error) {
	registry := &Registry{modules: map[contract.Role]contract.Module{}}
	for _, module := range modules {
		if module == nil {
			return nil, fmt.Errorf("atc runtime: nil controller module")
		}
		definition := module.Definition()
		if err := definition.Validate(); err != nil {
			return nil, err
		}
		if _, exists := registry.modules[definition.Role]; exists {
			return nil, fmt.Errorf("atc runtime: duplicate %s controller", definition.Role)
		}
		registry.modules[definition.Role] = module
	}
	return registry, nil
}

func (r *Registry) Module(role contract.Role) (contract.Module, bool) {
	module, ok := r.modules[role]
	return module, ok
}

func (r *Registry) Roles() []contract.Role {
	roles := make([]contract.Role, 0, len(r.modules))
	for role := range r.modules {
		roles = append(roles, role)
	}
	slices.Sort(roles)
	return roles
}
