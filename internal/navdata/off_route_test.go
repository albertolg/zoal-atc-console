package navdata_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestTheGridMinimumIsFoundByItsSouthWestCorner(t *testing.T) {
	root := installation(t, smallField)
	require.NoError(t, os.WriteFile(filepath.Join(root, "Custom Data", "earth_mora.dat"), []byte(`I
1150 Version

-45 +168 119 UNK 087
99
`), 0o600))
	store := newMemoryStore()
	build(t, root, store, "console-a")
	dataset, err := navdata.Open(t.Context(), store)
	require.NoError(t, err)

	feet, found, err := dataset.OffRouteMinimum(t.Context(), -45, 168)
	require.NoError(t, err)
	assert.True(t, found)
	assert.Equal(t, 11_900, feet)

	_, found, err = dataset.OffRouteMinimum(t.Context(), -45, 169)
	require.NoError(t, err)
	assert.False(t, found, "a square the grid leaves out is unknown, not sea level")
}
