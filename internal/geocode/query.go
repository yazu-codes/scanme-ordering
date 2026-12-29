package geocode

import (
	"regexp"
	"strings"
	"unicode"
)

// People write addresses for people. These turn them into what an address
// search understands.

// The entrance, floor and flat: "вх. Б, ет. 3, ап. 12". No map knows them and
// with them nothing is found. (\b only knows Latin letters.)
var insideBuilding = regexp.MustCompile(
	`(?i)(^|[\s,;]+)(вход|вх|етаж|ет|апартамент|апарт|ап|entrance|floor|apartment|apt)(\.\s*|\s+|)([0-9]{1,3}|[а-яa-z])([\s,;]|$)`)

var numberSign = regexp.MustCompile(`\s*(№|#)\s*`)

// Clean takes out what no map knows.
func Clean(query string) string {
	query = numberSign.ReplaceAllString(query, " ")
	for {
		// One at a time: neighbours share the comma between them.
		loc := insideBuilding.FindStringSubmatchIndex(query)
		if loc == nil {
			break
		}
		query = query[:loc[0]] + ", " + query[loc[10]:]
	}
	var parts []string
	for _, part := range strings.FieldsFunc(query, func(r rune) bool { return r == ',' || r == ';' }) {
		if part = strings.Join(strings.Fields(part), " "); part != "" {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", ")
}

// A house number at the end of a part: "ул. Пирин 5А", but not the 14 of "ул.
// 14-ти септември".
var houseNumber = regexp.MustCompile(`(?i)(\S)\s+(бл\.?\s*|блок\s+)?[0-9]+\s?[а-яa-z]?(,|$)`)

// withoutNumber finds at least the street when the number isn't on the map.
func withoutNumber(query string) string {
	loc := houseNumber.FindStringSubmatchIndex(query)
	if loc == nil {
		return query
	}
	return Clean(query[:loc[3]] + query[loc[6]:])
}

// Longest first; the official way to write Bulgarian in Latin letters, plus
// what people commonly type.
var cyrillic = strings.NewReplacer(
	"sht", "щ", "sh", "ш", "ch", "ч", "zh", "ж", "ts", "ц", "yu", "ю", "ya", "я",
	"a", "а", "b", "б", "v", "в", "w", "в", "g", "г", "d", "д", "e", "е", "z", "з", "i", "и", "y", "й", "j", "й",
	"k", "к", "l", "л", "m", "м", "n", "н", "o", "о", "p", "п", "r", "р", "s", "с", "t", "т", "u", "у", "f", "ф",
	"h", "х", "c", "ц", "x", "кс", "q", "я",
)

// inCyrillic writes "ul. Todor Aleksandrov" as "ул. тодор александров", or
// returns "" when the query isn't all Latin.
func inCyrillic(query string) string {
	latin := false
	for _, r := range query {
		if unicode.IsLetter(r) {
			if r > unicode.MaxASCII {
				return ""
			}
			latin = true
		}
	}
	if !latin {
		return ""
	}
	return cyrillic.Replace(strings.ToLower(query))
}
