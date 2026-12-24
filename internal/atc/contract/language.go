package contract

import (
	"strconv"
	"strings"
)

// Language is the language a pilot chose to be spoken to in, an ISO 639-1
// code.
//
// It is the pilot's choice, made in the cockpit and sent on the hello, and it
// applies on every channel: a pilot who picked French hears French at JFK as
// well as at Paris. That is a choice about the person in the seat rather than
// a fact about the station, so it travels on the flight (FlightView.Language)
// and never on the station.
//
// The empty Language is English, the language of international aviation
// radiotelephony (ICAO Annex 10 Volume II, 5.2.1.2), and so is any code this
// console has no words for: a pilot is never answered in silence because they
// asked for a language nobody wrote.
//
// What each role says in a language is the role's own, in its messages
// (Messages). What is here is only what every seat says identically in that
// language — digits, a frequency, a callsign — the same rule as the English
// mechanics beside it.
type Language string

const (
	LanguageEnglish Language = "en"
	LanguageSpanish Language = "es"
	LanguageFrench  Language = "fr"
	LanguageItalian Language = "it"
)

// Languages is every language this console has words for, English first.
var Languages = []Language{LanguageEnglish, LanguageSpanish, LanguageFrench, LanguageItalian}

// LanguageOf is the language a client's code names: "fr", "FR" and "fr-CA" are
// French. Anything this console has no words for is English.
func LanguageOf(code string) Language {
	code = strings.ToLower(strings.TrimSpace(code))
	if primary, _, found := strings.Cut(code, "-"); found {
		code = primary
	}
	if primary, _, found := strings.Cut(code, "_"); found {
		code = primary
	}
	for _, language := range Languages {
		if string(language) == code {
			return language
		}
	}
	return LanguageEnglish
}

// Or is this language, or English where it is empty or unknown.
func (l Language) Or() Language { return LanguageOf(string(l)) }

// English reports whether this is English, which an empty Language is.
func (l Language) English() bool { return l.Or() == LanguageEnglish }

// Code is the ISO 639-1 code, never empty.
func (l Language) Code() string { return string(l.Or()) }

var languageDigitWords = map[Language][10]string{
	LanguageSpanish: {"cero", "uno", "dos", "tres", "cuatro", "cinco", "seis", "siete", "ocho", "nueve"},
	LanguageFrench:  {"zéro", "un", "deux", "trois", "quatre", "cinq", "six", "sept", "huit", "neuf"},
	LanguageItalian: {"zero", "uno", "due", "tre", "quattro", "cinque", "sei", "sette", "otto", "nove"},
}

// DigitWord is one digit said in this language: English's "niner", Spanish's
// "nueve", French's "neuf", Italian's "nove".
func (l Language) DigitWord(char rune) string {
	if char < '0' || char > '9' {
		return ""
	}
	if words, found := languageDigitWords[l.Or()]; found {
		return words[char-'0']
	}
	return spokenDigitWords[char-'0']
}

// Digits is every digit in value said one at a time, in this language.
func (l Language) Digits(value string) string {
	words := make([]string, 0, len(value))
	for _, char := range value {
		if word := l.DigitWord(char); word != "" {
			words = append(words, word)
		}
	}
	return strings.Join(words, " ")
}

// Thousands is the thousands of an altitude, as the {digits} of a seat's
// "thousands" sentence.
//
// English, Spanish and French say the count a digit at a time before their
// word for a thousand ("one two thousand"), so this is the digits and the
// sentence has the word. Italian says the whole number as one word,
// "dodicimila", and one thousand alone is "mille" (ENAC circular ATM-08B, GM1
// SERA.14035 a)2)), so this is that word and the Italian sentence is nothing
// else.
func (l Language) Thousands(count int) string {
	if l.Or() != LanguageItalian || count <= 0 || count >= 100 {
		return l.Digits(strconv.Itoa(count))
	}
	if count == 1 {
		return "mille"
	}
	return italianNumber(count) + "mila"
}

var (
	italianUnder20 = [20]string{"", "uno", "due", "tre", "quattro", "cinque", "sei", "sette", "otto",
		"nove", "dieci", "undici", "dodici", "tredici", "quattordici", "quindici", "sedici",
		"diciassette", "diciotto", "diciannove"}
	italianTens = [10]string{"", "", "venti", "trenta", "quaranta", "cinquanta", "sessanta", "settanta",
		"ottanta", "novanta"}
)

// italianNumber is a whole number from 1 to 99 in Italian. The ten loses its
// last vowel before uno and otto: ventuno, ventotto.
func italianNumber(value int) string {
	if value < 20 {
		return italianUnder20[value]
	}
	ten, unit := italianTens[value/10], value%10
	if unit == 1 || unit == 8 {
		ten = ten[:len(ten)-1]
	}
	return ten + italianUnder20[unit]
}

// Frequency is a channel said in this language under a state's order.
//
// English keeps its own rules (FrequencyHz.SpokenUnder). Spanish and French
// say every digit and the separator as "decimal" and "décimal", which is how
// ENAIRE and the DGAC say it and is ICAO's word too (Annex 10 5.2.1.4.1.4).
// Italian's separator is the plural "decimali" (ENAC circular ATM-08B, GM5
// SERA.14035).
func (l Language) Frequency(channel FrequencyHz, standard Standard) string {
	if l.English() {
		return channel.SpokenUnder(standard)
	}
	if channel == 0 {
		return ""
	}
	megahertz := strconv.FormatFloat(float64(channel)/1e6, 'f', 3, 64)
	whole, fraction, _ := strings.Cut(megahertz, ".")
	fraction = strings.TrimRight(fraction, "0")
	if fraction == "" {
		fraction = "0"
	}
	separator := "decimal"
	switch l.Or() {
	case LanguageFrench:
		separator = "décimal"
	case LanguageItalian:
		separator = "decimali"
	}
	return l.Digits(whole) + " " + separator + " " + l.Digits(fraction)
}

// Callsign is how a written callsign is said in this language.
//
// The operator's telephony and the ICAO alphabet are the same in every
// language; only the numbers change. English groups a flight number the FAA
// way ("Delta one forty-one"); every other language says it a digit at a
// time ("Delta uno cuatro uno"), which is ICAO's form and needs no grammar of
// tens.
func (l Language) Callsign(telephony Telephony, written string) string {
	if l.English() {
		return RadioCallsign(telephony, written)
	}
	compact := strings.ToUpper(strings.NewReplacer(" ", "", "-", "").Replace(strings.TrimSpace(written)))
	if compact == "" || telephony == nil {
		return written
	}
	if len(compact) > 3 && callsignLettersOnly(compact[:3]) && callsignDigitsOnly(compact[3:4]) {
		if spoken, published := telephony.Telephony(compact[:3]); published {
			return TitleWords(spoken) + " " + l.spell(compact[3:])
		}
	}
	return l.spell(compact)
}

// spell is SpellOut with this language's digits.
func (l Language) spell(value string) string {
	words := make([]string, 0, len(value))
	for _, char := range strings.ToUpper(value) {
		switch {
		case char >= 'A' && char <= 'Z':
			words = append(words, callsignAlphabet[char-'A'])
		case char >= '0' && char <= '9':
			words = append(words, l.DigitWord(char))
		}
	}
	return strings.Join(words, " ")
}
