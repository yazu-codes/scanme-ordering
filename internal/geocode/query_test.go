package geocode

import "testing"

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"  ул. Пирин   5 ": "ул. Пирин 5",
		"ул. Пирин № 5, вх. Б, ет. 3, ап. 12, Благоевград": "ул. Пирин 5, Благоевград",
		"ул. Пирин №5 вх.А ет.2 ап.7":                      "ул. Пирин 5",
		"ж.к. Еленово, бл. 205, вход В, етаж 4":            "ж.к. Еленово, бл. 205",
		"ж.к. Еленово бл.205 вхА Благоевград":              "ж.к. Еленово бл.205, Благоевград",
		"Pirin 5, entrance B, floor 3, apt. 12":            "Pirin 5",
		// Nothing to take out of these.
		"ул. Апостол Карамитев 3": "ул. Апостол Карамитев 3",
		"ул. Входна 5":            "ул. Входна 5",
		"ул. Етър 12":             "ул. Етър 12",
	} {
		if got := clean(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestWithoutNumber(t *testing.T) {
	for in, want := range map[string]string{
		"ул. Пирин 5":                     "ул. Пирин",
		"ул. Пирин 5А, Благоевград":       "ул. Пирин, Благоевград",
		"ж.к. Еленово бл. 205":            "ж.к. Еленово",
		"ж.к. Еленово, бл. 205":           "ж.к. Еленово",
		"ул. 14-ти септември 7":           "ул. 14-ти септември",
		"ул. 14 септември 7, Благоевград": "ул. 14 септември, Благоевград",
		"ул. Пирин":                       "ул. Пирин",
	} {
		if got := withoutNumber(in); got != want {
			t.Errorf("withoutNumber(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestInCyrillic(t *testing.T) {
	for in, want := range map[string]string{
		"ul. Todor Aleksandrov 23": "ул. тодор александров 23",
		// Not how it's written, but close enough for a search.
		"Zhelyo Shishkov, Shtastie": "желйо шишков, щастие",
		"ул. Pirin":                 "", "23": "",
	} {
		if got := inCyrillic(in); got != want {
			t.Errorf("inCyrillic(%q) = %q, want %q", in, got, want)
		}
	}
}
