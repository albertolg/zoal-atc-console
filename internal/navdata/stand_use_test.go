package navdata_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

// X-Plane 12.4.5 beta 1 changed the use of some ten thousand stands from
// "airline" or "general_aviation" to "none". That is the file not saying who
// uses the stand, the same as leaving it blank, and not a use of its own that
// matches no aircraft.
func TestAStandUsedByNoneIsAStandThatDoesNotSay(t *testing.T) {
	airports := map[string]*navdata.Airport{}
	navdata.ParseAirports(`1 100 0 0 TEST Test Field
1201 45.0000 -75.0000 both 0 a
1201 45.0010 -75.0000 both 1 b
1202 0 1 twoway taxiway_E A
1300 45.0001 -75.0005 90.0 gate jets Gate 1
1301 C none
1300 45.0005 -75.0005 90.0 gate jets Gate 2
1301 C airline aca
1300 45.0009 -75.0005 90.0 gate jets Gate 3
1301 C
99
`, navdata.Source{Kind: navdata.KindAirports, Origin: navdata.OriginGlobal}, airports)
	airport := airports["TEST"]
	require.NotNil(t, airport)

	uses := map[string]string{}
	for _, stand := range airport.Stands {
		uses[stand.Name] = stand.Operation
		assert.Equal(t, "C", stand.Width, stand.Name)
	}
	want := map[string]string{"Gate 1": "", "Gate 2": "airline", "Gate 3": ""}
	assert.Equal(t, want, uses)

	// Ground chooses a gate from the diagram, so it has to read the same there.
	onDiagram := map[string]string{}
	for _, node := range airport.Surface.Nodes {
		if _, isStand := want[node.Name]; isStand {
			onDiagram[node.Name] = node.Operation
		}
	}
	assert.Equal(t, want, onDiagram)
}
