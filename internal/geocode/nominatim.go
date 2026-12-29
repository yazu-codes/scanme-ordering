package geocode

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

const (
	interval  = time.Second     // between two requests to the server
	maxWait   = 4 * time.Second // for a free slot
	cacheFor  = 7 * 24 * time.Hour
	cacheSize = 5000
)

// Nominatim asks a Nominatim server, OpenStreetMap's public one by default. Its
// usage policy wants one identified client that sends at most one request a
// second and remembers the answers, and forbids looking things up while
// somebody is still typing.
// https://operations.osmfoundation.org/policies/nominatim/
type Nominatim struct {
	baseURL   string
	userAgent string
	language  string
	country   string
	http      *http.Client
	interval  time.Duration

	mu    sync.Mutex
	next  time.Time // when the next request may be sent
	cache map[string]cached
}

type cached struct {
	places []Place
	at     time.Time
}

// NewNominatim returns a geocoder that always answers ErrUnavailable when
// baseURL is empty. country limits searches, like "bg"; empty is everywhere.
func NewNominatim(baseURL, userAgent, language, country string) *Nominatim {
	return &Nominatim{
		baseURL: strings.TrimRight(baseURL, "/"), userAgent: userAgent, language: language, country: country,
		http: &http.Client{Timeout: 5 * time.Second}, interval: interval, cache: map[string]cached{},
	}
}

func (c *Nominatim) Reverse(ctx context.Context, lat, lng float64) (*Place, error) {
	places, err := c.get(ctx, "/reverse", url.Values{
		"lat": {coordinate(lat)}, "lon": {coordinate(lng)}, "zoom": {"18"},
	})
	if err != nil || len(places) == 0 {
		return nil, err
	}
	// The guest's own point, not the middle of the building that was found.
	place := places[0]
	place.Lat, place.Lng = lat, lng
	return &place, nil
}

func (c *Nominatim) Search(ctx context.Context, query string, near *Near) ([]Place, error) {
	query = clean(query)
	attempts := []string{query, withoutNumber(query)}
	if other := inCyrillic(query); other != "" {
		attempts = []string{query, other, withoutNumber(other)}
	}
	found := []Place{}
	for i, attempt := range attempts {
		if attempt == "" || slices.Contains(attempts[:i], attempt) {
			continue
		}
		places, err := c.search(ctx, attempt, near)
		if err != nil {
			if len(found) > 0 {
				break
			}
			return nil, err
		}
		places = best(places, near)
		if len(found) == 0 || (len(places) > 0 && found[0].Precision == Area && places[0].Precision != Area) {
			found = places
		}
		// A town alone isn't what they were looking for: go on.
		if len(found) > 0 && found[0].Precision != Area {
			break
		}
	}
	return found, nil
}

func (c *Nominatim) search(ctx context.Context, query string, near *Near) ([]Place, error) {
	params := url.Values{"q": {query}, "limit": {"10"}}
	if c.country != "" {
		params.Set("countrycodes", c.country)
	}
	if near != nil {
		// Rounded, so that guests in the same town share the cache.
		const size = 0.3
		lat, lng := round1(near.Lat), round1(near.Lng)
		params.Set("viewbox", fmt.Sprintf("%.1f,%.1f,%.1f,%.1f", lng-size, lat-size, lng+size, lat+size))
	}
	return c.get(ctx, "/search", params)
}

func (c *Nominatim) get(ctx context.Context, path string, params url.Values) ([]Place, error) {
	if c.baseURL == "" {
		return nil, ErrUnavailable
	}
	params.Set("format", "jsonv2")
	params.Set("addressdetails", "1")
	if c.language != "" {
		params.Set("accept-language", c.language)
	}
	key := path + "?" + params.Encode()

	places, found, wait := c.reserve(key)
	if found {
		return places, nil
	}
	if wait > maxWait {
		return nil, ErrUnavailable
	}
	select {
	case <-time.After(wait):
	case <-ctx.Done():
		return nil, ErrUnavailable
	}

	places, err := c.fetch(ctx, path, key)
	if err != nil {
		return nil, err
	}
	c.remember(key, places)
	return places, nil
}

// reserve returns the remembered answer, or how long to wait before sending
// the request.
func (c *Nominatim) reserve(key string) (places []Place, found bool, wait time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	now := time.Now()
	if hit, ok := c.cache[key]; ok && now.Sub(hit.at) < cacheFor {
		return hit.places, true, 0
	}
	if c.next.Before(now) {
		c.next = now
	}
	wait = c.next.Sub(now)
	if wait <= maxWait {
		c.next = c.next.Add(c.interval)
	}
	return nil, false, wait
}

func (c *Nominatim) remember(key string, places []Place) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if len(c.cache) >= cacheSize {
		for k := range c.cache { // any one will do
			delete(c.cache, k)
			break
		}
	}
	c.cache[key] = cached{places: places, at: time.Now()}
}

type nominatimResult struct {
	Lat         string            `json:"lat"`
	Lng         string            `json:"lon"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
}

func (c *Nominatim) fetch(ctx context.Context, path, pathAndQuery string) ([]Place, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+pathAndQuery, nil)
	if err != nil {
		return nil, errors.New("invalid geocoding address")
	}
	req.Header.Set("User-Agent", c.userAgent)

	var results []nominatimResult
	if path == "/reverse" {
		// {"error": "Unable to geocode"} where there is nothing, like at sea.
		var one struct {
			nominatimResult
			Error any `json:"error"`
		}
		if err := getJSON(c.http, req, &one); err != nil {
			return nil, err
		}
		if one.Error == nil {
			results = append(results, one.nominatimResult)
		}
	} else if err := getJSON(c.http, req, &results); err != nil {
		return nil, err
	}

	places := []Place{}
	for _, r := range results {
		lat, latErr := strconv.ParseFloat(r.Lat, 64)
		lng, lngErr := strconv.ParseFloat(r.Lng, 64)
		if text, precision := r.short(); text != "" && latErr == nil && lngErr == nil {
			places = append(places, Place{Address: text, Lat: lat, Lng: lng, Precision: precision})
		}
	}
	return places, nil
}

func (r nominatimResult) short() (string, Precision) {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := r.Address[k]; v != "" {
				return v
			}
		}
		return ""
	}
	text, precision := address(
		first("road", "pedestrian", "footway", "path", "square"),
		r.Address["house_number"],
		first("place", "neighbourhood", "quarter", "suburb", "residential", "hamlet"),
		first("city", "town", "village", "municipality"),
	)
	if text == "" {
		return r.DisplayName, Area
	}
	return text, precision
}

func round1(v float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
	return r
}
