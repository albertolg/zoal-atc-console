package contract

import (
	"fmt"
	"io/fs"
	"path"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

// Messages is a role's sentences, written once per language.
//
// A role keeps one file per language, messages/en.txt and messages/fr.txt
// beside it, each line a key and the words for it:
//
//	say_again = say again.
//	departure_frequency = departure frequency {frequency}.
//
// The words are written ahead of time and reviewed, like a phrasebook, and
// nothing generates them. A placeholder in braces is a value the role fills
// in, already said in the language it is filling in for (Language.Digits,
// Language.Frequency): Messages never learns what a value means, so it
// can neither invent a number nor drop one. Every translation must use exactly
// the placeholders its English sentence uses, which is checked when the
// files are read rather than discovered on the radio.
//
// English is the canonical language and must hold every key. A language may
// be incomplete while it is being written; Speaks says whether it is finished,
// and a role speaks only a finished language. A key a language is missing is
// said in English rather than not said.
//
// It holds no role vocabulary and authorizes nothing: the role writes every
// sentence, and Messages hands back the one asked for.
type Messages struct {
	books map[Language]map[string]string
}

var namedPlaceholder = regexp.MustCompile(`\{([a-z][a-z0-9_]*)\}`)

// ParseMessages reads one language's file. Lines beginning "#" and blank
// lines are ignored, and a key is lowercase letters, digits and underscores.
func ParseMessages(text string) (map[string]string, error) {
	book := map[string]string{}
	for number, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		key, words, found := strings.Cut(line, " = ")
		key = strings.TrimSpace(key)
		if !found || !messageKey(key) {
			return nil, fmt.Errorf("messages line %d: want \"key = words\"", number+1)
		}
		if _, duplicate := book[key]; duplicate {
			return nil, fmt.Errorf("messages line %d: %s twice", number+1, key)
		}
		book[key] = strings.TrimSpace(words)
	}
	return book, nil
}

func messageKey(key string) bool {
	if key == "" {
		return false
	}
	for _, char := range key {
		if !(char >= 'a' && char <= 'z') && !(char >= '0' && char <= '9') && char != '_' {
			return false
		}
	}
	return true
}

// NewMessages checks a set of books against English: every language may only
// hold keys English holds, each with exactly English's placeholders.
func NewMessages(books map[Language]map[string]string) (Messages, error) {
	english, found := books[LanguageEnglish]
	if !found || len(english) == 0 {
		return Messages{}, fmt.Errorf("messages: no English")
	}
	for language, book := range books {
		if LanguageOf(string(language)) != language {
			return Messages{}, fmt.Errorf("messages: %q is not a language this console speaks", language)
		}
		for key, words := range book {
			canonical, known := english[key]
			if !known {
				return Messages{}, fmt.Errorf("messages %s: %s is not an English key", language, key)
			}
			if want, got := placeholdersOf(canonical), placeholdersOf(words); !slices.Equal(want, got) {
				return Messages{}, fmt.Errorf("messages %s: %s has placeholders %v, English has %v", language, key, got, want)
			}
		}
	}
	return Messages{books: books}, nil
}

// MustMessages reads every messages/<language>.txt in an embedded directory,
// where a mistake is the build's and not the pilot's.
func MustMessages(files fs.FS, dir string) Messages {
	books := map[Language]map[string]string{}
	entries, err := fs.ReadDir(files, dir)
	if err != nil {
		panic(fmt.Errorf("messages: %w", err))
	}
	for _, entry := range entries {
		name := entry.Name()
		code, isText := strings.CutSuffix(name, ".txt")
		if !isText {
			continue
		}
		text, err := fs.ReadFile(files, path.Join(dir, name))
		if err != nil {
			panic(fmt.Errorf("messages %s: %w", name, err))
		}
		book, err := ParseMessages(string(text))
		if err != nil {
			panic(fmt.Errorf("messages %s: %w", name, err))
		}
		books[Language(code)] = book
	}
	messages, err := NewMessages(books)
	if err != nil {
		panic(err)
	}
	return messages
}

func placeholdersOf(words string) []string {
	var names []string
	for _, match := range namedPlaceholder.FindAllStringSubmatch(words, -1) {
		names = append(names, match[1])
	}
	slices.Sort(names)
	return slices.Compact(names)
}

// Speaks reports whether every English key has words in this language.
// English always does.
func (m *Messages) Speaks(language Language) bool {
	language = language.Or()
	if language == LanguageEnglish {
		return true
	}
	book := m.books[language]
	for key := range m.books[LanguageEnglish] {
		if _, found := book[key]; !found {
			return false
		}
	}
	return true
}

// Missing is every English key a language has no words for, sorted.
func (m *Messages) Missing(language Language) []string {
	var missing []string
	book := m.books[language.Or()]
	for key := range m.books[LanguageEnglish] {
		if _, found := book[key]; !found {
			missing = append(missing, key)
		}
	}
	slices.Sort(missing)
	return missing
}

// Keys is every key the messages have, sorted.
func (m *Messages) Keys() []string {
	keys := make([]string, 0, len(m.books[LanguageEnglish]))
	for key := range m.books[LanguageEnglish] {
		keys = append(keys, key)
	}
	slices.Sort(keys)
	return keys
}

// Say is the sentence for a key in a language, its placeholders filled from
// name, value pairs. A key the language lacks is said in English. A key
// English lacks is a mistake in the role and panics, because the alternative
// is a pilot hearing the key.
func (m *Messages) Say(language Language, key string, args ...string) string {
	words, found := m.books[language.Or()][key]
	if !found {
		words, found = m.books[LanguageEnglish][key]
	}
	if !found {
		panic(fmt.Sprintf("messages: no sentence %q", key))
	}
	if len(args)%2 != 0 {
		panic(fmt.Sprintf("messages: %q given an odd number of arguments", key))
	}
	values := map[string]string{}
	for index := 0; index < len(args); index += 2 {
		values[args[index]] = args[index+1]
	}
	return namedPlaceholder.ReplaceAllStringFunc(words, func(match string) string {
		name := match[1 : len(match)-1]
		value, given := values[name]
		if !given {
			panic(fmt.Sprintf("messages: %q needs {%s}", key, name))
		}
		return value
	})
}

// Literal is words that are the same in every language: text the role holds
// already said, such as a clearance repeated as it went out.
func Literal(text string) Words { return func(Language) string { return text } }

// Capitalised is text with its first letter upper-cased, whichever script it
// is in: "écoutez" is "Écoutez".
func Capitalised(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return string(unicode.ToUpper(first)) + text[size:]
}

// Uncapitalised is text with its first letter lower-cased.
func Uncapitalised(text string) string {
	first, size := utf8.DecodeRuneInString(text)
	if size == 0 {
		return text
	}
	return string(unicode.ToLower(first)) + text[size:]
}

// Placeholders is every placeholder a sentence uses, sorted.
func (m *Messages) Placeholders(key string) []string {
	return placeholdersOf(m.books[LanguageEnglish][key])
}
