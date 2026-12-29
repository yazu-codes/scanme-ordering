// Package streets knows the streets, districts and building numbers around the
// restaurants, so that an address can be completed while it is typed.
//
// The free address services don't allow a request for every letter. So the
// streets around a restaurant are downloaded once from OpenStreetMap, kept in
// the database, and searched here.
package streets

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"unicode"
)

type Point struct{ Lat, Lng float64 }

// Road is a street, or a district whose buildings are numbered.
type Road struct {
	Name     string           // "ул. Пирин"
	Town     string           // "Благоевград"
	District bool             // "ж.к. Еленово"
	At       Point            // somewhere in the middle
	Numbers  map[string]Point // "5А" -> where it is
}

type Index struct {
	Roads []Road
	words [][]string // of each road's name
	towns [][]string // of each road's town
}

func NewIndex(roads []Road) *Index {
	x := &Index{Roads: roads, words: make([][]string, len(roads)), towns: make([][]string, len(roads))}
	for i, r := range roads {
		x.words[i], x.towns[i] = tokens(r.Name), tokens(r.Town)
	}
	return x
}

// Match is an address. Exact ones have a point on that very building.
type Match struct {
	Road   *Road
	Number string // as the guest or the map writes it, "" for only the street
	At     Point
	Exact  bool
}

func (m Match) Address() string {
	parts := m.Road.Name
	if m.Number != "" {
		parts += " " + blockNumber(m.Road, m.Number)
	}
	if m.Road.Town != "" && m.Road.Town != m.Road.Name {
		parts += ", " + m.Road.Town
	}
	return parts
}

// In a district the numbers are of blocks of flats.
func blockNumber(r *Road, number string) string {
	if r.District && number[0] >= '0' && number[0] <= '9' {
		return "бл. " + number
	}
	return number
}

const maxMatches = 6

type candidate struct {
	road   int
	score  int // of the worst word, then of all together
	total  int
	first  bool // the name begins with what was typed
	km     float64
	number string
}

// Search completes what has been typed so far, best first. near breaks ties.
func (x *Index) Search(query string, near Point) []Match {
	typed := tokens(query)
	if len(typed) == 0 {
		return nil
	}
	var found []candidate
	for i := range x.Roads {
		if c, ok := x.fit(i, typed); ok {
			c.km = distanceKm(near, x.Roads[i].At)
			found = append(found, c)
		}
	}
	slices.SortStableFunc(found, func(a, b candidate) int {
		return cmp.Or(
			compareBool(a.score == similar, b.score == similar), // no slips first
			cmp.Compare(b.total, a.total),
			compareBool(b.first, a.first),
			compareBool(x.Roads[a.road].District, x.Roads[b.road].District),
			cmp.Compare(a.km, b.km),
		)
	})

	matches := []Match{}
	for _, c := range found {
		if len(matches) >= maxMatches {
			break
		}
		road := &x.Roads[c.road]
		if c.number == "" {
			matches = append(matches, Match{Road: road, At: road.At})
			continue
		}
		matches = append(matches, road.number(c.number)...)
	}
	return matches[:min(len(matches), maxMatches)]
}

// fit compares the typed words with one road. Every word has to be in its name
// or town; what is left over and starts with a number is the house number.
func (x *Index) fit(i int, typed []string) (candidate, bool) {
	c := candidate{road: i, score: exact}
	name, town := x.words[i], x.towns[i]
	used := make([]bool, len(name))
	inName := 0
	for n := 0; n < len(typed); n++ {
		word := typed[n]
		best, at := no, -1
		for j, w := range name {
			if f := fits(word, w); f > best && !used[j] {
				best, at = f, j
			}
		}
		if best > no {
			used[at] = true
			inName++
			c.first = c.first || (n == 0 && at == 0)
			c.score, c.total = min(c.score, best), c.total+best
			continue
		}
		if isNumber(word) {
			if c.number != "" || inName == 0 {
				return c, false
			}
			c.number = word
			// "5 а" and "5а" are one number, but not the first letter of a town.
			if n+1 < len(typed) && len([]rune(typed[n+1])) == 1 && !isNumber(typed[n+1]) {
				n++
				c.number += typed[n]
			}
			continue
		}
		for _, w := range town {
			best = max(best, fits(word, w))
		}
		if best == no {
			return c, false
		}
		c.score = min(c.score, best)
	}
	return c, inName > 0
}

// number finds a building on the road, and others that begin the same. When it
// isn't on the map, the nearest number is about where it should be.
func (r *Road) number(typed string) []Match {
	var same, longer []Match
	for number, at := range r.Numbers {
		key := numberKey(number)
		switch {
		case key == typed:
			same = append(same, Match{Road: r, Number: number, At: at, Exact: true})
		case strings.HasPrefix(key, typed):
			longer = append(longer, Match{Road: r, Number: number, At: at, Exact: true})
		}
	}
	slices.SortFunc(longer, func(a, b Match) int {
		return cmp.Or(cmp.Compare(leading(numberKey(a.Number)), leading(numberKey(b.Number))), cmp.Compare(a.Number, b.Number))
	})
	if len(same) == 0 {
		same = []Match{{Road: r, Number: strings.ToUpper(typed), At: r.about(typed)}}
	}
	return append(same[:1], longer[:min(len(longer), 2)]...)
}

func (r *Road) about(typed string) Point {
	want := leading(typed)
	at, off := r.At, math.MaxInt
	for number, p := range r.Numbers {
		n := leading(numberKey(number))
		distance := max(n-want, want-n) * 2
		if n%2 != want%2 {
			distance++ // the other side of the street
		}
		if distance < off {
			at, off = p, distance
		}
	}
	return at
}

// numberKey writes "бл. 5 А" as "5а", the way typed numbers end up.
func numberKey(number string) string { return strings.Join(tokens(number), "") }

func leading(key string) (n int) {
	for _, r := range key {
		if !unicode.IsDigit(r) || n > 1e6 {
			break
		}
		n = n*10 + int(r-'0')
	}
	return n
}

// Nearest returns the numbered building closest to a point, if it is within
// that many metres.
func (x *Index) Nearest(p Point, metres float64) *Match {
	var best *Match
	limit := metres / 1000
	for i := range x.Roads {
		for number, at := range x.Roads[i].Numbers {
			if math.Abs(at.Lat-p.Lat) > 0.001 { // cheap way to skip most
				continue
			}
			if km := distanceKm(p, at); km <= limit {
				limit = km
				best = &Match{Road: &x.Roads[i], Number: number, At: at, Exact: true}
			}
		}
	}
	return best
}

func compareBool(a, b bool) int {
	switch {
	case a == b:
		return 0
	case b:
		return -1
	}
	return 1
}

func distanceKm(a, b Point) float64 {
	const rad = math.Pi / 180
	dLat, dLng := (b.Lat-a.Lat)*rad, (b.Lng-a.Lng)*rad
	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Pow(math.Sin(dLng/2), 2)
	return 2 * 6371 * math.Asin(math.Sqrt(h))
}
