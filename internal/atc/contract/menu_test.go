package contract_test

import (
	"context"
	"errors"
	"strconv"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/x-z7a/zoal-atc-console/internal/atc/contract"
)

// A menu is a projection of the role's state, so it is drawn from data no role
// has checked. These are the ways a menu can be wrong in the cockpit rather
// than in a test.

func option(key, sentence string) contract.MenuItem {
	return contract.MenuItem{Key: key, Label: key, Sentence: sentence}
}

func TestAMenuTheCockpitCouldNotDrawIsRefused(t *testing.T) {
	tests := []struct {
		name string
		menu contract.Menu
		want string
	}{
		{
			name: "an item with no key",
			menu: contract.Menu{Items: []contract.MenuItem{{Label: "Say again", Sentence: "say again"}}},
			want: "needs a key and a label",
		},
		{
			name: "an item with only spaces for a label",
			menu: contract.Menu{Items: []contract.MenuItem{{Key: "again", Label: "  ", Sentence: "say again"}}},
			want: "needs a key and a label",
		},
		{
			name: "an item that says nothing",
			menu: contract.Menu{Items: []contract.MenuItem{{Key: "again", Label: "Say again"}}},
			want: `"again" says nothing`,
		},
		{
			name: "the same key twice at the top",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "again", Label: "Say again", Sentence: "say again"},
				{Key: "again", Label: "Say it once more", Sentence: "say it once more"},
			}},
			want: `"again" is offered twice`,
		},
		{
			// The keys are one namespace, so a role cannot offer the same
			// call from two places and have the press land twice.
			name: "a key repeated inside a choice",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "level", Label: "Level", Sentence: "", Options: []contract.MenuItem{
					option("climb", "climb"),
					option("climb", "climb and maintain"),
				}},
			}},
			want: `"climb" is offered twice`,
		},
		{
			name: "a choice offered inside a choice",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "level", Label: "Level", Sentence: "", Options: []contract.MenuItem{
					{Key: "level_choice", Label: "Level", Options: []contract.MenuItem{option("a", "a")}},
				}},
			}},
			want: "nests options inside an option",
		},
		{
			name: "more choices than one button row reads",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "level", Label: "Level", Sentence: "", Options: func() []contract.MenuItem {
					options := make([]contract.MenuItem, 0, contract.MaxOptions+1)
					for index := range contract.MaxOptions + 1 {
						options = append(options, option(strconv.Itoa(index), "say"))
					}
					return options
				}()},
			}},
			want: "at most 8",
		},
		{
			name: "exactly as many choices as one row reads",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "level", Label: "Level", Sentence: "", Options: func() []contract.MenuItem {
					options := make([]contract.MenuItem, 0, contract.MaxOptions)
					for index := range contract.MaxOptions {
						options = append(options, option(strconv.Itoa(index), "say"))
					}
					return options
				}()},
			}},
		},
		{
			// A pilot pressing a choice presses its first, likeliest option,
			// so an option marked expected could never be reached by the
			// console's own pilots.
			name: "an option marked expected",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "level", Label: "Level", Sentence: "", Options: []contract.MenuItem{
					{Key: "climb", Label: "Climb", Sentence: "climb", Expected: true},
				}},
			}},
			want: `option "climb" is expected`,
		},
		{
			name: "two calls expected at once",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "a", Label: "A", Sentence: "a", Expected: true},
				{Key: "b", Label: "B", Sentence: "b", Expected: true},
			}},
			want: "a menu expects 2 calls, at most one",
		},
		{
			name: "nothing expected is a menu a silent pilot keeps",
			menu: contract.Menu{Items: []contract.MenuItem{
				{Key: "a", Label: "A", Sentence: "a"},
				{Key: "b", Label: "B", Sentence: "b"},
			}},
		},
	}
	for _, test := range tests {
		t.Run(test.name, func(t *testing.T) {
			menu := test.menu
			err := menu.Validate()
			if test.want == "" {
				assert.NoError(t, err)
				return
			}
			require.Error(t, err)
			assert.Contains(t, err.Error(), test.want)
		})
	}
}

func TestOneCallIsMarkedExpectedAndTheRestAreNot(t *testing.T) {
	menu := contract.Menu{Items: []contract.MenuItem{
		option("climb", "climb and maintain six thousand"),
		option("level", "level"),
	}}

	marked := menu.Expecting("level")

	// The role's own menu is untouched: expecting is a copy the role hands
	// to the cockpit, so a state that offers two menus keeps both.
	assert.False(t, menu.Items[1].Expected)
	assert.False(t, marked.Items[0].Expected)
	assert.True(t, marked.Items[1].Expected)

	// Expecting a key the menu does not offer marks nothing, which leaves the
	// pilot with nothing to say rather than the wrong call.
	unmarked := menu.Expecting("descend")
	assert.False(t, unmarked.Items[0].Expected)
	nothing, found := unmarked.Expected()
	assert.False(t, found)
	assert.Equal(t, contract.MenuItem{}, nothing)
}

func TestTheExpectedCallIsTheChoiceThePilotWouldPress(t *testing.T) {
	// A choice says nothing itself; the pilot presses one of its options, so
	// the expected call of an expected choice is its first, likeliest option.
	choice := contract.Menu{Items: []contract.MenuItem{
		option("request", "request"),
		{Key: "level", Label: "Level", Options: []contract.MenuItem{
			option("six_thousand", "climb and maintain six thousand"),
			option("eight_thousand", "climb and maintain eight thousand"),
		}},
	}}
	marked := choice.Expecting("level")

	expected, found := marked.Expected()
	require.True(t, found)
	assert.Equal(t, "six_thousand", expected.Key)
	assert.Equal(t, "climb and maintain six thousand", expected.Sentence)

	// Nothing expected at all is a pilot with nothing to say, not a wrong call.
	silent := contract.Menu{Items: []contract.MenuItem{option("a", "a")}}
	_, found = silent.Expected()
	assert.False(t, found)
}

func TestTheReadbackButtonIsTakenAwayUntilTheInstructionHeard(t *testing.T) {
	// Out of Ottawa a cockpit's auto-readback pressed "proceed direct TUKIR"
	// 67 ms after Center decided it and 21 seconds before the pilot heard it,
	// queued behind two transmissions still playing. The button is offered
	// only once the cockpit has reported the instruction played.
	menu := contract.Menu{Items: []contract.MenuItem{
		{Key: "readback", Label: "Read back", Sentence: "proceed direct TUKIR", Readback: true},
		option("again", "say again"),
	}}

	heard, found := menu.Readback()
	require.True(t, found)
	assert.Equal(t, "readback", heard.Key)

	without := menu.WithoutReadback()
	_, found = without.Readback()
	assert.False(t, found)
	require.Len(t, without.Items, 1)
	assert.Equal(t, "again", without.Items[0].Key)

	// It changes what is offered and nothing else: the role still recognises
	// the press, because the cockpit reads back on its own when it has heard.
	_, found = menu.Offered("readback")
	assert.True(t, found)
}

func TestAChoiceIsNotItselfACall(t *testing.T) {
	menu := contract.Menu{Items: []contract.MenuItem{
		option("again", "say again"),
		{Key: "level", Label: "Level", Options: []contract.MenuItem{
			option("climb", "climb and maintain six thousand"),
		}},
	}}

	// The choice's own key names no call, so a press of it is not one.
	_, found := menu.Offered("level")
	assert.False(t, found)

	// An option is a whole item and is a call like any other.
	pressed, found := menu.Offered("climb")
	require.True(t, found)
	assert.Equal(t, "climb and maintain six thousand", pressed.Sentence)

	_, found = menu.Offered("descend")
	assert.False(t, found)
}

func TestAPressOfSomethingNoLongerOfferedIsWordsAlone(t *testing.T) {
	menu := contract.Menu{Items: []contract.MenuItem{option("again", "say again")}}

	// A role recomputes its menu after every turn, so a key the cockpit is
	// still showing may be gone by the time the press arrives. It is then
	// only words, and nothing here says what to do with them.
	_, found := menu.Pressed(&contract.Transcript{Selection: &contract.Selection{Key: "again"}})
	assert.True(t, found)

	_, found = menu.Pressed(&contract.Transcript{Selection: &contract.Selection{Key: "level"}})
	assert.False(t, found)

	// No transcript, or one that pressed nothing: not a press.
	_, found = menu.Pressed(nil)
	assert.False(t, found)
	_, found = menu.Pressed(&contract.Transcript{Text: "say again"})
	assert.False(t, found)
}

func TestAQuestionByButtonNamesItsFact(t *testing.T) {
	asked := &contract.Transcript{Selection: &contract.Selection{Key: contract.AskKey("atitude")}}

	fact, ok := asked.Asked()
	require.True(t, ok)
	assert.Equal(t, "atitude", fact)
	assert.Equal(t, "ask:atitude", asked.Selection.Key)

	// The bare prefix names no fact, and is not a question.
	_, ok = (&contract.Transcript{Selection: &contract.Selection{Key: contract.AskPrefix}}).Asked()
	assert.False(t, ok)

	// Any other press is not a question, and neither is a transcript that
	// pressed nothing.
	_, ok = (&contract.Transcript{Selection: &contract.Selection{Key: contract.SayAgainKey}}).Asked()
	assert.False(t, ok)
	_, ok = (&contract.Transcript{}).Asked()
	assert.False(t, ok)
	_, ok = (*contract.Transcript)(nil).Asked()
	assert.False(t, ok)
}

func TestSayAgainIsOnePressAmongTheQuestions(t *testing.T) {
	assert.True(t, (&contract.Transcript{Selection: &contract.Selection{Key: contract.SayAgainKey}}).SayAgain())
	assert.False(t, (&contract.Transcript{Selection: &contract.Selection{Key: contract.AskKey("atitude")}}).SayAgain())
	assert.False(t, (&contract.Transcript{}).SayAgain())
	assert.False(t, (*contract.Transcript)(nil).SayAgain())
}

func exchangesOf(exchanges ...contract.Exchange) contract.Exchanges {
	return contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
		return exchanges, nil
	})
}

func TestSayAgainRepeatsWhatThisSeatLastSaid(t *testing.T) {
	// "Say again" repeats, so it must repeat what the pilot heard from this
	// position, not what the last position on the frequency said: how the
	// pilot got here is usually on a frequency they have left.
	recent := []contract.Exchange{
		{Pilot: "departure, AC21", Controller: "AC21, ground", By: contract.RoleGround},
		{Pilot: "ground", Controller: "AC21, taxi", By: contract.RoleGround},
		{Pilot: "departure", Controller: "AC21, contact tower 118.1", By: contract.RoleDeparture},
		{Pilot: "say again", Controller: "AC21, taxi to runway two five", By: contract.RoleTower},
	}
	for _, seat := range []struct {
		role contract.Role
		want string
	}{{contract.RoleTower, "AC21, taxi to runway two five"}, {contract.RoleGround, "AC21, taxi"}} {
		said, found := contract.LastSaid(t.Context(), exchangesOf(recent...), "AC21", seat.role)
		require.True(t, found)
		assert.Equal(t, seat.want, said)
	}

	// A seat that has said nothing in the last few exchanges repeats nothing
	// rather than something another seat said.
	_, found := contract.LastSaid(t.Context(), exchangesOf(recent...), "AC21", contract.RoleApproach)
	assert.False(t, found)

	// A record that cannot be read is not an empty record: the role is told
	// there is nothing to repeat rather than being handed a blank to say.
	broken := contract.ExchangesFunc(func(context.Context, string, int) ([]contract.Exchange, error) {
		return nil, errors.New("redis is away")
	})
	_, found = contract.LastSaid(t.Context(), broken, "AC21", contract.RoleTower)
	assert.False(t, found)
	_, found = contract.LastSaid(t.Context(), nil, "AC21", contract.RoleTower)
	assert.False(t, found)
}

func TestSayAgainIsSaidInTheLanguageThePilotHeardIt(t *testing.T) {
	recent := []contract.Exchange{{
		Controller: "AC21, climb and maintain six thousand",
		Spoken:     "AC21, montez et maintenez six mille",
		Language:   contract.LanguageFrench,
		By:         contract.RoleDeparture,
	}}

	// In English, which is what every check in this console reads.
	said, found := contract.LastSaid(t.Context(), exchangesOf(recent...), "AC21", contract.RoleDeparture)
	require.True(t, found)
	assert.Equal(t, "AC21, climb and maintain six thousand", said)

	// And in the language it was heard in, which is what is said back.
	words, found := contract.LastSaidWords(t.Context(), exchangesOf(recent...), "AC21", contract.RoleDeparture)
	require.True(t, found)
	assert.Equal(t, "AC21, montez et maintenez six mille", words.In(contract.LanguageFrench))
	// An unknown language falls back to what was kept, and then to English.
	assert.Equal(t, "AC21, climb and maintain six thousand", words.In(contract.LanguageItalian))

	// Said in English and nothing spoken: one language only.
	english := exchangesOf(contract.Exchange{Controller: "AC21, taxi", By: contract.RoleGround})
	words, found = contract.LastSaidWords(t.Context(), english, "AC21", contract.RoleGround)
	require.True(t, found)
	assert.Equal(t, "AC21, taxi", words.In(contract.LanguageFrench))
}

func TestAnExchangeWithNoWordsIsNotSaid(t *testing.T) {
	// A handoff on a timer and a reminder have no pilot behind them; what
	// matters here is a row with nothing in Controller, which a role must not
	// repeat as an empty transmission.
	recent := []contract.Exchange{
		{Pilot: "AC21", By: contract.RoleTower},
		{Controller: "  ", By: contract.RoleTower},
	}
	_, found := contract.LastSaid(t.Context(), exchangesOf(recent...), "AC21", contract.RoleTower)
	assert.False(t, found)
}

// The expected call of an expected call is the call itself; the expected call of
// an expected choice is the option the pilot would press, which
// TestTheExpectedCallIsTheChoiceThePilotWouldPress covers.
func TestTheExpectedCallOfAPlainItemIsItself(t *testing.T) {
	menu := contract.Menu{Items: []contract.MenuItem{
		option("hold_short", "hold short runway three three left"),
	}}

	marked := menu.Expecting("hold_short")
	expected, found := marked.Expected()
	require.True(t, found)
	assert.Equal(t, "hold_short", expected.Key)
	assert.Equal(t, "hold short runway three three left", expected.Sentence)
}
