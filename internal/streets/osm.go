package streets

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"slices"
	"strings"
)

// Overpass downloads streets from OpenStreetMap through an Overpass API server.
// Those are run by volunteers, so this is only done once in a long while for
// every restaurant (see Store). The data is © OpenStreetMap contributors, ODbL;
// the map next to the suggestions says so.
type Overpass struct {
	URL       string
	UserAgent string
	HTTP      *http.Client
}

const maxAnswer = 60 << 20

type element struct {
	Type   string  `json:"type"`
	Lat    float64 `json:"lat"`
	Lon    float64 `json:"lon"`
	Center *struct {
		Lat float64 `json:"lat"`
		Lon float64 `json:"lon"`
	} `json:"center"`
	Tags map[string]string `json:"tags"`
}

func (e element) at() Point {
	if e.Center != nil {
		return Point{e.Center.Lat, e.Center.Lon}
	}
	return Point{e.Lat, e.Lon}
}

// Around returns the streets and districts around a point.
func (o *Overpass) Around(ctx context.Context, p Point, km int) ([]Road, error) {
	around := fmt.Sprintf("(around:%d,%.4f,%.4f)", km*1000, p.Lat, p.Lng)
	query := `[out:json][timeout:90];` +
		`way` + around + `[highway][name];out tags center;` +
		`(way` + around + `["addr:housenumber"];rel` + around + `["addr:housenumber"];);out tags center;` +
		`node` + around + `["addr:housenumber"];out body;` +
		`node` + around + `[place~"^(city|town|village|hamlet|suburb|quarter|neighbourhood)$"][name];out body;` +
		`way` + around + `[place~"^(suburb|quarter|neighbourhood)$"][name];out tags center;`

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, o.URL, strings.NewReader(url.Values{"data": {query}}.Encode()))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	req.Header.Set("User-Agent", o.UserAgent)
	resp, err := o.HTTP.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("streets: status %d", resp.StatusCode)
	}
	var answer struct {
		Elements []element `json:"elements"`
		Remark   string    `json:"remark"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, maxAnswer)).Decode(&answer); err != nil {
		return nil, fmt.Errorf("streets: %w", err)
	}
	// Problems come with status 200 and whatever was found until then.
	if answer.Remark != "" {
		return nil, errors.New("streets: " + answer.Remark)
	}
	return build(answer.Elements), nil
}

// How far a place reaches, compared to the others: a street at the edge of a
// city can be closer to the middle of the next village.
var reach = map[string]float64{"city": 6, "town": 4, "village": 1.2, "hamlet": 0.6}

type settlement struct {
	name  string
	at    Point
	reach float64
}

func build(elements []element) []Road {
	var towns []settlement
	for _, e := range elements {
		if r, ok := reach[e.Tags["place"]]; ok {
			towns = append(towns, settlement{e.Tags["name"], e.at(), r})
		}
	}
	townAt := func(p Point) string {
		best, name := 0.0, ""
		for _, t := range towns {
			if near := t.reach / (distanceKm(p, t.at) + 0.05); near > best {
				best, name = near, t.name
			}
		}
		return name
	}

	type key struct{ name, town string }
	type gathered struct {
		Road
		points []Point
	}
	roads := map[key]*gathered{}
	get := func(name, town string, district bool) *gathered {
		// The same street is written differently on its buildings: "Пирин" and
		// "ул. Пирин".
		k := key{strings.Join(tokens(name), " "), strings.ToLower(town)}
		r := roads[k]
		if r == nil {
			r = &gathered{Road: Road{Name: name, Town: town, District: district, Numbers: map[string]Point{}}}
			roads[k] = r
		} else if len(name) > len(r.Name) {
			r.Name = name
		}
		return r
	}

	for _, e := range elements {
		name := strings.Join(strings.Fields(e.Tags["name"]), " ")
		switch place := e.Tags["place"]; {
		case name == "" || len(tokens(name)) == 0:
		case e.Tags["highway"] != "" && e.Tags["highway"] != "bus_stop":
			r := get(name, townAt(e.at()), false)
			r.points = append(r.points, e.at())
		case place != "":
			// Villages have addresses without streets, "с. Церово 12".
			_, town := reach[place]
			r := get(name, townAt(e.at()), !town)
			r.points = append(r.points, e.at())
		}
	}
	for _, e := range elements {
		number := strings.TrimSpace(e.Tags["addr:housenumber"])
		if number == "" || len(number) > 24 {
			continue
		}
		town := e.Tags["addr:city"]
		if town == "" {
			town = townAt(e.at())
		}
		name, district := e.Tags["addr:street"], false
		if name == "" {
			name, district = e.Tags["addr:place"], true
		}
		if name == "" {
			name = e.Tags["addr:suburb"]
		}
		if name == "" || len(tokens(name)) == 0 {
			continue
		}
		// Every number of "5, 7" or "5;7".
		r := get(name, town, district && !strings.EqualFold(name, town))
		for _, n := range strings.FieldsFunc(number, func(c rune) bool { return c == ',' || c == ';' }) {
			if n = strings.TrimSpace(n); n != "" && len(tokens(n)) > 0 {
				r.Numbers[n] = e.at()
			}
		}
		if len(r.points) == 0 {
			r.points = append(r.points, e.at())
		}
	}

	all := make([]Road, 0, len(roads))
	for _, r := range roads {
		r.At = middle(r.points)
		all = append(all, r.Road)
	}
	// Always in the same order, so that equal matches are too.
	slices.SortFunc(all, func(a, b Road) int { return strings.Compare(a.Name+"\x00"+a.Town, b.Name+"\x00"+b.Town) })
	return all
}

// middle is the one of the points that is closest to the average, so that it
// is on the street also when that is bent.
func middle(points []Point) Point {
	var mean Point
	for _, p := range points {
		mean.Lat += p.Lat / float64(len(points))
		mean.Lng += p.Lng / float64(len(points))
	}
	return slices.MinFunc(points, func(a, b Point) int {
		if distanceKm(a, mean) < distanceKm(b, mean) {
			return -1
		}
		return 1
	})
}
