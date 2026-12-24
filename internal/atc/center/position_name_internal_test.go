package center

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

// A name that says only what kind of position and which sector is said with
// the field's city; one that already says where is left alone.
func TestAPlacelessPositionIsCalledByItsCity(t *testing.T) {
	assert.Equal(t, "Vancouver Arrival", cityName("Arrival Low Inner", "Vancouver"))
	assert.Equal(t, "Vancouver Arrival", cityName("Arrival High Outer", "Vancouver"))
	assert.Equal(t, "Vancouver Departure", cityName("Departure South", "Vancouver"))
	assert.Equal(t, "Toronto Ground", cityName("Ground South", "Toronto"))
	assert.Equal(t, "Vancouver Tower", cityName("TWR South", "Vancouver"))

	assert.Empty(t, cityName("Toronto Terminal APP", "Toronto"), "already says where")
	assert.Empty(t, cityName("MONTREAL", "Montreal"), "a centre's name is its place")
	assert.Empty(t, cityName("Arrival Low Inner", ""), "no city to say")
}
