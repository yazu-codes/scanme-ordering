package streets

import (
	"slices"
	"testing"
)

func blagoevgrad() *Index {
	el := func(kind string, lat, lng float64, tags ...string) element {
		e := element{Type: kind, Lat: lat, Lon: lng, Tags: map[string]string{}}
		for i := 0; i < len(tags); i += 2 {
			e.Tags[tags[i]] = tags[i+1]
		}
		return e
	}
	street := func(name string, lat, lng float64) element {
		return el("way", lat, lng, "highway", "residential", "name", name)
	}
	house := func(name, number string, lat, lng float64) element {
		return el("node", lat, lng, "addr:street", name, "addr:housenumber", number)
	}
	return NewIndex(build([]element{
		el("node", 42.0209, 23.0943, "place", "city", "name", "Благоевград"),
		el("node", 41.985, 23.05, "place", "village", "name", "Зелен дол"),
		el("node", 42.012, 23.110, "place", "suburb", "name", "ж.к. Еленово"),
		// One street in three pieces.
		street("ул. Пирин", 42.0200, 23.0900), street("ул. Пирин", 42.0205, 23.0910), street("ул. Пирин", 42.0210, 23.0920),
		street("ул. Пирин", 41.9851, 23.0501), // in the village
		street("ул. „Тодор Александров“", 42.0150, 23.0950),
		street("бул. Александър Стамболийски", 42.0180, 23.0990),
		street("ул. 14-ти септември", 42.0190, 23.0970),
		street("пл. Македония", 42.0205, 23.0940),
		el("node", 42.02, 23.09, "highway", "bus_stop", "name", "Спирка Пирин"),
		house("Пирин", "5", 42.0201, 23.0901), house("ул. Пирин", "5А", 42.0202, 23.0902), house("ул. Пирин", "52", 42.0209, 23.0919),
		house("ул. Пирин", "7, 9", 42.0203, 23.0904),
		el("way", 42.0121, 23.1101, "addr:place", "ж.к. Еленово", "addr:housenumber", "205"),
		el("way", 42.0125, 23.1105, "addr:place", "ж.к. Еленово", "addr:housenumber", "бл. 206"),
	}))
}

var center = Point{42.0209, 23.0943}

func addresses(matches []Match) []string {
	all := []string{}
	for _, m := range matches {
		all = append(all, m.Address())
	}
	return all
}

func TestSearch(t *testing.T) {
	x := blagoevgrad()
	const pirin, village = "ул. Пирин, Благоевград", "ул. Пирин, Зелен дол"
	for query, want := range map[string][]string{
		"пи":                   {pirin, village},
		"ул. пирин":            {pirin, village},
		"pirin":                {pirin, village},
		"пирин благ":           {pirin},
		"пирин зелен":          {village},
		"Pirin 5":              {"ул. Пирин 5, Благоевград", "ул. Пирин 5А, Благоевград", "ул. Пирин 52, Благоевград", "ул. Пирин 5, Зелен дол"},
		"улица Пирин №5 а":     {"ул. Пирин 5А, Благоевград", "ул. Пирин 5А, Зелен дол"},
		"пирин 9, благоевград": {"ул. Пирин 9, Благоевград"},
		"т александров":        {"ул. „Тодор Александров“, Благоевград"},
		"todor aleksandrov":    {"ул. „Тодор Александров“, Благоевград"},
		"Тодор Алексндров":     {"ул. „Тодор Александров“, Благоевград"}, // a letter left out
		"стамболиски 3":        {"бул. Александър Стамболийски 3, Благоевград"},
		"stamboliyski":         {"бул. Александър Стамболийски, Благоевград"},
		"14 септември 3":       {"ул. 14-ти септември 3, Благоевград"},
		"еленово":              {"ж.к. Еленово, Благоевград"},
		"жк Еленово бл 205":    {"ж.к. Еленово бл. 205, Благоевград"},
		"elenovo 206":          {"ж.к. Еленово бл. 206, Благоевград"},
		"македония":            {"пл. Македония, Благоевград"},
		"спирка":               {}, "хх": {}, "5": {}, "ул.": {}, "": {}, "пирин 5 7": {}, "пирин варна": {},
	} {
		if got := addresses(x.Search(query, center)); !slices.Equal(got, want) {
			t.Errorf("%q:\n got %q\nwant %q", query, got, want)
		}
	}
}

func TestSearchPoints(t *testing.T) {
	x := blagoevgrad()
	one := func(query string) Match {
		t.Helper()
		m := x.Search(query, center)
		if len(m) == 0 {
			t.Fatalf("%q: nothing", query)
		}
		return m[0]
	}
	if m := one("пирин 5"); !m.Exact || m.At != (Point{42.0201, 23.0901}) {
		t.Errorf("got %+v", m)
	}
	// 50 isn't on the map: about where 52 is, not where 7 is.
	if m := one("пирин 50"); m.Exact || m.At != (Point{42.0209, 23.0919}) {
		t.Errorf("got %+v", m)
	}
	if m := one("пирин"); m.Exact || m.At != (Point{42.0205, 23.0910}) {
		t.Errorf("not the middle of the street: %+v", m)
	}
	// The street in the village comes first for somebody there.
	if m := x.Search("пирин", Point{41.985, 23.05}); m[0].Road.Town != "Зелен дол" {
		t.Errorf("got %q", addresses(m))
	}
}

func TestNearest(t *testing.T) {
	x := blagoevgrad()
	if m := x.Nearest(Point{42.01211, 23.11012}, 18); m == nil || m.Address() != "ж.к. Еленово бл. 205, Благоевград" {
		t.Fatalf("got %+v", m)
	}
	if m := x.Nearest(Point{42.0110, 23.1101}, 18); m != nil {
		t.Fatalf("too far away: got %s", m.Address())
	}
}

func TestOneEdit(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want bool
	}{{"пирин", "пирин", true}, {"пирн", "пирин", true}, {"пиирин", "пирин", true}, {"перин", "пирин", true}, {"прини", "пирин", false}, {"приин", "пирин", true}, {"рила", "пирин", false}} {
		if got := oneEdit([]rune(c.a), []rune(c.b)); got != c.want {
			t.Errorf("%s %s: got %v", c.a, c.b, got)
		}
	}
}
