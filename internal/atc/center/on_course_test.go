package center_test

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// Out of Jakarta AC21 reported "direct to Papa Kilo Papa" after a deviation
// and was stood by, then told Center had no information on that (C71). A pilot
// back on course is answered with a roger.
func TestAPilotBackOnCourseIsRogered(t *testing.T) {
	h := enroute(t, judging("on_course", 0.92, map[string]string{}), departing(12000, 34000), flying(-74, 34000, 270))
	result, err := h.Pilot(context.Background(), "air canada two one is back on course")
	require.NoError(t, err)
	require.NotNil(t, result.Transmission)
	assert.Equal(t, "TEST123, roger.", result.Transmission.Text)
}
