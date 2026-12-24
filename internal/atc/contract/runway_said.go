package contract

import "strings"

// SaidRunway is a runway designator walked character by character: its digits
// in the language asked for, and the seat's own words for the side. "07L" is
// "zero seven" and whatever left is. What is not a designator is said as it is
// written.
func SaidRunway(ident string, left, right, center Words) Words {
	normalized := NormalizeRunway(ident)
	if normalized == "" {
		return Literal(ident)
	}
	sides := map[rune]Words{'L': left, 'R': right, 'C': center}
	return func(language Language) string {
		var said []string
		for _, char := range normalized {
			if side, isSide := sides[char]; isSide {
				said = append(said, side.In(language))
			} else if digit := language.DigitWord(char); digit != "" {
				said = append(said, digit)
			}
		}
		return strings.Join(said, " ")
	}
}
