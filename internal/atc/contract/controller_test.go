package contract_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// The runtime routes on a definition: an input goes to the seat that subscribes
// to its kind, and state is read back under its schema number.
func TestASeatAnnouncesItselfOnceAndOnlyWithInputsThatExist(t *testing.T) {
	tower := func() contract.Definition {
		return contract.Definition{
			Role:          contract.RoleTower,
			Name:          "Toronto Tower",
			StateSchema:   3,
			Subscriptions: []contract.InputKind{contract.InputPilotTranscript, contract.InputWorldChanged},
		}
	}

	for _, test := range []struct {
		name  string
		wrong func(definition *contract.Definition)
		want  string
	}{
		{
			name:  "a seat that does not exist",
			wrong: func(definition *contract.Definition) { definition.Role = "area 51" },
			want:  `atc contract: unknown controller role "area 51"`,
		}, {
			// The name is what an operator reads on the dashboard.
			name:  "a seat with no name",
			wrong: func(definition *contract.Definition) { definition.Name = "" },
			want:  `atc contract: tower controller name is required`,
		}, {
			// State with no schema number could not be read back by a later
			// version of the console.
			name:  "state with no schema number",
			wrong: func(definition *contract.Definition) { definition.StateSchema = 0 },
			want:  `atc contract: tower state schema must be non-zero`,
		}, {
			// A seat that subscribes to nothing is never woken.
			name:  "a seat that listens for nothing",
			wrong: func(definition *contract.Definition) { definition.Subscriptions = nil },
			want:  `atc contract: tower has no subscriptions`,
		}, {
			name: "an input the runtime does not publish",
			wrong: func(definition *contract.Definition) {
				definition.Subscriptions = append(definition.Subscriptions, contract.InputKind("pilot_sang"))
			},
			want: `atc contract: tower subscribes to unknown input "pilot_sang"`,
		}, {
			// Subscribing twice would wake the seat twice for one fact.
			name: "the same input subscribed twice",
			wrong: func(definition *contract.Definition) {
				definition.Subscriptions = append(definition.Subscriptions, contract.InputWorldChanged)
			},
			want: `atc contract: tower subscribes to world_changed twice`,
		},
	} {
		t.Run(test.name, func(t *testing.T) {
			definition := tower()
			test.wrong(&definition)
			assert.EqualError(t, definition.Validate(), test.want)
		})
	}

	complete := tower()
	assert.NoError(t, complete.Validate())
}
