package transmission_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/x-z7a/zoal-atc-console/internal/transmission"
)

func at(country, state string) transmission.Place {
	return transmission.Place{Country: country, State: state}
}

// A field sounds like where it is: Canada and the US American, the UK and the
// Commonwealth fields British, a French, Italian or Japanese field with that
// accent, and a field the dataset could not place the default rather than a
// guess.
func TestAFieldSoundsLikeItsCountry(t *testing.T) {
	assert.Equal(t, transmission.AccentAmerican, transmission.AccentOf(at("CAN Canada", "Ontario")))
	assert.Equal(t, transmission.AccentAmerican, transmission.AccentOf(at("USA United States", "Illinois")))
	assert.Equal(t, transmission.AccentBritish, transmission.AccentOf(at("GBR United Kingdom", "")))
	assert.Equal(t, transmission.AccentBritish, transmission.AccentOf(at("aus", "")))
	assert.Equal(t, transmission.AccentFrench, transmission.AccentOf(at("FRA France", "")))
	assert.Equal(t, transmission.AccentItalian, transmission.AccentOf(at("ITA Italy", "")))
	assert.Equal(t, transmission.AccentSpanish, transmission.AccentOf(at("MEX Mexico", "")))
	assert.Equal(t, transmission.AccentPortuguese, transmission.AccentOf(at("BRA Brazil", "")))
	assert.Equal(t, transmission.AccentHindi, transmission.AccentOf(at("IND India", "")))
	assert.Equal(t, transmission.AccentJapanese, transmission.AccentOf(at("JPN Japan", "")))
	assert.Equal(t, transmission.AccentMandarin, transmission.AccentOf(at("CHN China", "")))
	assert.Equal(t, transmission.AccentAmerican, transmission.AccentOf(at("PRI Puerto Rico", "")),
		"worked by the FAA")
	assert.Equal(t, transmission.AccentAmerican, transmission.AccentOf(at("", "")))
}

// Quebec's controllers are French-accented, though Canada is American.
func TestQuebecIsFrench(t *testing.T) {
	assert.Equal(t, transmission.AccentFrench, transmission.AccentOf(at("CAN Canada", "Quebec")))
	assert.Equal(t, transmission.AccentFrench, transmission.AccentOf(at("CAN Canada", "Québec")))
	assert.Equal(t, transmission.AccentAmerican, transmission.AccentOf(at("USA United States", "Quebec")),
		"a state named Quebec elsewhere is not the province")
}

// The pools are the plugin's catalogue by accent, and never overlap.
func TestThePoolsAreTheCatalogueByAccent(t *testing.T) {
	american := transmission.VoicesFor(transmission.AccentAmerican)
	assert.Len(t, american, 18)
	assert.Len(t, transmission.VoicesFor(transmission.AccentBritish), 8)
	assert.NotContains(t, american, 20, "am_santa is nobody's controller")
	assert.NotContains(t, american, 7, "af_nicole whispers")
	seen := map[int]transmission.Accent{}
	for _, accent := range []transmission.Accent{
		transmission.AccentAmerican, transmission.AccentBritish, transmission.AccentFrench,
		transmission.AccentSpanish, transmission.AccentItalian, transmission.AccentPortuguese,
		transmission.AccentHindi, transmission.AccentJapanese, transmission.AccentMandarin,
	} {
		pool := transmission.VoicesFor(accent)
		assert.NotEmpty(t, pool, accent)
		for _, voice := range pool {
			assert.True(t, voice >= 1 && voice <= 77, "voice %d is in the catalogue", voice)
			if other, taken := seen[voice]; taken {
				t.Errorf("voice %d is both %s and %s", voice, other, accent)
			}
			seen[voice] = accent
		}
	}
}
