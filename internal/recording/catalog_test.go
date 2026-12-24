//go:build catalog

package recording_test

import (
	"os"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/recording"
)

// TestCatalogCandidates prints the catalogue's work list from the recordings
// under ZOAL_ATC_RECORDINGS (make catalog-candidates).
func TestCatalogCandidates(t *testing.T) {
	dir := os.Getenv("ZOAL_ATC_RECORDINGS")
	require.NotEmpty(t, dir, "set ZOAL_ATC_RECORDINGS to the recordings directory")
	candidates, err := recording.Candidates(dir)
	require.NoError(t, err)
	t.Log("\n" + recording.Report(candidates))
}
