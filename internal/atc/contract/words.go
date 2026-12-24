package contract

import (
	"fmt"
	"strings"
)

// Words is something a role says, in whichever language it is asked for.
//
// A role builds one from its messages and the values it decided, and says
// it twice: once in English, which is the transmission's Text and what every
// check in this console reads, and once in the pilot's language, which is
// what they hear (Transmission.Spoken). The decision is made once; only the
// words differ.
type Words func(Language) string

// In is these words in a language; nil words are nothing.
func (w Words) In(language Language) string {
	if w == nil {
		return ""
	}
	return w(language.Or())
}

// The mechanics of building Words that every seat with messages repeated:
// a sentence with its values filled in, a value said in the language asked
// for, words said one after another, and words kept with the state. None of
// it holds a role's vocabulary; the sentences are the role's own, in its
// messages.

// Line is one sentence of the messages, its placeholders filled from name,
// value pairs. A value is a string, the same in every language (a published
// name), or Words, said in the language asked for.
func (m *Messages) Line(key string, args ...any) Words {
	if len(args)%2 != 0 {
		panic(fmt.Sprintf("messages: %q given an odd number of arguments", key))
	}
	return func(language Language) string {
		pairs := make([]string, 0, len(args))
		for index := 0; index < len(args); index += 2 {
			pairs = append(pairs, args[index].(string))
			switch value := args[index+1].(type) {
			case string:
				pairs = append(pairs, value)
			case Words:
				pairs = append(pairs, value.In(language))
			default:
				panic(fmt.Sprintf("messages: %q given a %T", key, value))
			}
		}
		return m.Say(language, key, pairs...)
	}
}

// Thousands is the thousands of an altitude in the language asked for
// (Language.Thousands).
func Thousands(count int) Words {
	return func(language Language) string { return language.Thousands(count) }
}

// Speaking is the language a seat with these messages speaks to a pilot who
// chose language: theirs, where every sentence is written in it, and English
// otherwise.
func (m *Messages) Speaking(language Language) Language {
	if m.Speaks(language) {
		return language.Or()
	}
	return LanguageEnglish
}

// SpokenFor is an input whose flight speaks the language a seat with these
// messages will answer it in.
func (m *Messages) SpokenFor(input Input) Input {
	input.Flight.Language = m.Speaking(input.Flight.Language)
	return input
}

// HeardIn is words in the language a seat with these messages speaks to this
// pilot in, or nothing where that is English: what a readback button says back.
func (m *Messages) HeardIn(input Input, words Words) string {
	language := m.Speaking(input.Flight.Language)
	if language.English() {
		return ""
	}
	return words.In(language)
}

// EveryLanguage is words in each language other than English these messages
// speaks, for words kept with the state and said again later.
func (m *Messages) EveryLanguage(words Words) map[Language]string {
	said := map[Language]string{}
	for _, language := range Languages {
		if language.English() || !m.Speaks(language) {
			continue
		}
		said[language] = words.In(language)
	}
	return said
}

// SaidDigits is a value said a digit at a time, in the language asked for.
func SaidDigits(value string) Words {
	return func(language Language) string { return language.Digits(value) }
}

// SaidFrequency is a channel said in the language asked for, under a
// standard.
func SaidFrequency(channel FrequencyHz, standard Standard) Words {
	return func(language Language) string { return language.Frequency(channel, standard) }
}

// Joined is words said one after another, separated as given; words that say
// nothing are left out. The separators are punctuation and a space, which
// every language here writes the same way.
func Joined(separator string, parts ...Words) Words {
	return func(language Language) string {
		said := make([]string, 0, len(parts))
		for _, part := range parts {
			if words := part.In(language); words != "" {
				said = append(said, words)
			}
		}
		return strings.Join(said, separator)
	}
}

// Then is words followed by a suffix that is the same in every language, or
// nothing when the words say nothing.
func Then(words Words, suffix string) Words {
	return func(language Language) string {
		said := words.In(language)
		if said == "" {
			return ""
		}
		return said + suffix
	}
}

// Lowercased is words in lower case: a position's name in the middle of a
// sentence.
func Lowercased(words Words) Words {
	return func(language Language) string { return strings.ToLower(words.In(language)) }
}

// Kept is words held with the state: their English, and what else they were
// said as.
func Kept(english string, others map[Language]string) Words {
	return func(language Language) string {
		if said, found := others[language.Or()]; found && said != "" {
			return said
		}
		return english
	}
}

// Addressed is words with who they are for in front: "AC21, roger." With no
// callsign the words are still said, capitalised, because a transmission to
// one aircraft over a fenced connection is better without a name than not at
// all.
func Addressed(callsign string, words Words) Words {
	callsign = strings.TrimSpace(callsign)
	return func(language Language) string {
		said := words.In(language)
		if callsign == "" {
			return Capitalised(said)
		}
		if said == "" {
			return callsign
		}
		return callsign + ", " + said
	}
}

// Unaddressed is words with the callsign they were said to taken off the
// front, so they can be said again to the same aircraft.
func Unaddressed(callsign string, words Words) Words {
	return func(language Language) string {
		return strings.TrimSpace(strings.TrimPrefix(words.In(language), callsign+", "))
	}
}

// Words is a transmission's words in every language it was said in, for words
// that are repeated as they went out.
func (t *Transmission) Words() Words {
	if t.Spoken == "" {
		return Literal(t.Text)
	}
	return Kept(t.Text, map[Language]string{t.Language: t.Spoken})
}

// EveryOther is words in every language other than English, for words kept
// with the state and said again later by a seat whose messages are not to
// hand.
func EveryOther(words Words) map[Language]string {
	said := map[Language]string{}
	for _, language := range Languages {
		if !language.English() {
			said[language] = words.In(language)
		}
	}
	return said
}

// Phrase is words kept with a role's state: their English, which every check
// reads, and the same words in every other language, so an instruction
// repeated, corrected or reminded is said as it went out in whichever
// language the pilot hears. Embedded where a record used to hold a Text
// string, it keeps that field's JSON.
type Phrase struct {
	Text string              `json:"text"`
	Said map[Language]string `json:"said,omitempty"`
}

// PhraseOf is words kept with the state.
func PhraseOf(words Words) Phrase {
	return Phrase{Text: words.In(LanguageEnglish), Said: EveryOther(words)}
}

// Words is the phrase in whichever language it is asked for.
func (p *Phrase) Words() Words { return Kept(p.Text, p.Said) }

// Together is one transmission said from parts that were each written to
// stand alone. The callsign opens it once and the parts run on as one
// sentence: "AC21, radar contact, one mile west, climb and maintain one two
// thousand", where the parts on their own would say "AC21, radar contact.
// AC21, climb and maintain".
func Together(callsign string, parts ...Words) Words {
	callsign = strings.TrimSpace(callsign)
	return func(language Language) string {
		var said []string
		for i, part := range parts {
			text := strings.TrimSpace(part.In(language))
			if i > 0 && callsign != "" {
				text = strings.TrimPrefix(text, callsign+", ")
			}
			text = strings.TrimRight(text, ". ")
			if text == "" {
				continue
			}
			said = append(said, text)
		}
		if len(said) == 0 {
			return ""
		}
		return strings.Join(said, ", ") + "."
	}
}

// Prefaced puts a clause between the callsign and the rest of a transmission
// already worded, where it is heard first and is not part of what is read back:
// "TEST123, roger mayday, runway two five, cleared to land."
func Prefaced(words, preface Words) Words {
	if preface == nil {
		return words
	}
	return func(language Language) string {
		text, said := words.In(language), preface.In(language)
		if callsign, rest, addressed := strings.Cut(text, ", "); addressed {
			return callsign + ", " + said + ", " + rest
		}
		return said + ", " + text
	}
}
