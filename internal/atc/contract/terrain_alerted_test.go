package contract_test

import (
	"encoding/json"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

func TestAnAlertForTheGroundIsDueOnceAndAgainOnlyUnheard(t *testing.T) {
	input := contract.Input{EventID: "report"}
	tooLow := contract.TerrainFound{Verdict: contract.TerrainUnsafe, After: 12500 * time.Millisecond, AboveFt: -40.6, GroundFt: 2100.4}
	var none *contract.TerrainAlert

	alerted, due := none.Next(input, tooLow, 2)
	require.True(t, due)
	body, err := json.Marshal(alerted)
	require.NoError(t, err)
	at, err := json.Marshal(input.Since())
	require.NoError(t, err)
	assert.Equal(t, `{"alert":{"id":"report:tx","at":`+string(at)+`,"attempts":1},"inSeconds":12,"aboveFt":-41,"groundFt":2100}`,
		string(body), "the recorded shape")

	for _, verdict := range []contract.TerrainVerdict{contract.TerrainClear, contract.TerrainClose, contract.TerrainUnwatched} {
		_, due = none.Next(input, contract.TerrainFound{Verdict: verdict}, 2)
		assert.False(t, due, verdict)
	}
	_, due = (&contract.TerrainAlert{Attempts: 1}).Next(input, tooLow, 2)
	assert.False(t, due, "said once")
	alerted, due = (&contract.TerrainAlert{Attempts: 1, Unheard: true}).Next(input, tooLow, 2)
	require.True(t, due)
	assert.Equal(t, 2, alerted.Alert.Attempts)
	_, due = (&contract.TerrainAlert{Attempts: 2, Unheard: true}).Next(input, tooLow, 2)
	assert.False(t, due, "a cockpit that cannot speak is not sent one on every report")
}

func TestAnAlertForTheGroundStandsUntilTheAircraftIsClear(t *testing.T) {
	standing := &contract.TerrainAlert{ID: "said"}
	rec := &contract.Recorder{}

	for _, verdict := range []contract.TerrainVerdict{contract.TerrainUnsafe, contract.TerrainClose, contract.TerrainUnwatched} {
		assert.Same(t, standing, rec.StandingTerrainAlert("cleared", standing, contract.TerrainFound{Verdict: verdict}))
	}
	assert.Nil(t, rec.StandingTerrainAlert("cleared", nil, contract.TerrainFound{Verdict: contract.TerrainClear}))
	assert.Empty(t, rec.Events)

	assert.Nil(t, rec.StandingTerrainAlert("cleared", standing, contract.TerrainFound{Verdict: contract.TerrainClear}))
	require.Len(t, rec.Events, 1)
	assert.Equal(t, "cleared", rec.Events[0].Kind)
}
