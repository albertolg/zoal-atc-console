package routing

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
	"github.com/x-z7a/zoal-atc-console/internal/navdata"
)

func TestAFailedSectorQuestionIsAskedAgainAfterAMinute(t *testing.T) {
	calls, now := 0, noon
	directory := &Directory{
		now: func() time.Time { return now },
		model: contract.LanguageModelFunc(func(context.Context, contract.ModelRequest) (contract.ModelResponse, error) {
			calls++
			return contract.ModelResponse{}, errors.New("deadline exceeded")
		}),
	}
	ask := func() {
		_, _, _ = directory.askSector(t.Context(), "CYYZ", navdata.Airport{ICAO: "CYYZ"}, contract.RoleGround,
			torontoGround, aircraftPlace{Bearing: "south", Distance: "out towards the edge of the field"})
	}
	ask()
	now = now.Add(sectorRetry - time.Second)
	ask()
	assert.Equal(t, 1, calls)
	now = now.Add(time.Second)
	ask()
	assert.Equal(t, 2, calls)
}
