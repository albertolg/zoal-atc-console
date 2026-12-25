package navdata

import (
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestAnAirportsNameIsSaidWithoutXPlanesMark(t *testing.T) {
	for published, want := range map[string]string{
		"[S] Horseneck": "Horseneck", "[H] Mercy Hospital": "Mercy Hospital", "[X] Meigs": "Meigs",
		" Ottawa MacDonald-Cartier Intl ": "Ottawa MacDonald-Cartier Intl", "[S]": "[S]", "": "",
	} {
		assert.Equal(t, want, plainName(published))
	}
}
