package streets

import (
	"strings"
	"unicode"
)

// Words that say what something is, not what it's called. People leave them
// out, shorten them or write them in full.
var kinds = map[string]bool{
	"ул": true, "улица": true, "бул": true, "булевард": true, "пл": true, "площад": true, "ж": true, "к": true, "жк": true,
	"кв": true, "квартал": true, "комплекс": true, "жилищен": true, "бл": true, "блок": true, "гр": true, "град": true,
	"с": true, "село": true, "no": true,
}

// Latin letters as people type Bulgarian with them; longest first.
var cyrillic = strings.NewReplacer(
	"sht", "щ", "sh", "ш", "ch", "ч", "zh", "ж", "ts", "ц", "yu", "ю", "ya", "я",
	"a", "а", "b", "б", "v", "в", "w", "в", "g", "г", "d", "д", "e", "е", "z", "з", "i", "и", "y", "й", "j", "й",
	"k", "к", "l", "л", "m", "м", "n", "н", "o", "о", "p", "п", "r", "р", "s", "с", "t", "т", "u", "у", "f", "ф",
	"h", "х", "c", "ц", "x", "кс", "q", "я",
)

// Sounds that are written in more than one way, above all in Latin letters:
// "Aleksandar" is "Александър", "Mariya" and "Maria" are "Мария".
var alike = strings.NewReplacer("щ", "шт", "я", "иа", "ю", "иу", "й", "и", "ь", "и", "ъ", "а", "ѝ", "и", "ё", "е")

func fold(word string) string {
	word = alike.Replace(cyrillic.Replace(word))
	return strings.ReplaceAll(word, "ии", "и")
}

// tokens splits a text into comparable words and numbers: "ул. „Пирин“ 5А"
// gives "пирин", "5", "а".
func tokens(text string) []string {
	var (
		all   []string
		word  []rune
		digit bool
	)
	flush := func() {
		// After a number it is a part of that: "5К".
		if len(word) > 0 && (!kinds[string(word)] || (len(all) > 0 && isNumber(all[len(all)-1]))) {
			all = append(all, fold(string(word)))
		}
		word = word[:0]
	}
	for _, r := range strings.ToLower(text) {
		switch {
		case !unicode.IsLetter(r) && !unicode.IsDigit(r):
			flush()
			continue
		case len(word) > 0 && unicode.IsDigit(r) != digit:
			flush()
		}
		digit = unicode.IsDigit(r)
		word = append(word, r)
	}
	flush()
	return all
}

func isNumber(token string) bool { return token[0] >= '0' && token[0] <= '9' }

// How well a typed word fits one of a name.
const (
	no      = 0
	similar = 1 // one letter wrong
	begins  = 2
	exact   = 3
)

func fits(typed, word string) int {
	switch {
	case typed == word:
		return exact
	case isNumber(typed) || isNumber(word):
		return no
	case strings.HasPrefix(word, typed):
		return begins
	}
	// A slip in a word that is long enough to still be recognised.
	t, w := []rune(typed), []rune(word)
	if len(t) < 5 {
		return no
	}
	for _, n := range []int{len(t), len(t) - 1, len(t) + 1} {
		if n <= len(w) && oneEdit(t, w[:n]) {
			return similar
		}
	}
	return no
}

// oneEdit says whether one letter added, left out, changed or swapped with the
// next turns a into b.
func oneEdit(a, b []rune) bool {
	if len(a) > len(b) {
		a, b = b, a
	}
	i := 0
	for i < len(a) && a[i] == b[i] {
		i++
	}
	if len(a) < len(b) {
		return string(a[i:]) == string(b[i+1:])
	}
	if i == len(a) || string(a[i+1:]) == string(b[i+1:]) {
		return true
	}
	return i+1 < len(a) && a[i] == b[i+1] && a[i+1] == b[i] && string(a[i+2:]) == string(b[i+2:])
}
