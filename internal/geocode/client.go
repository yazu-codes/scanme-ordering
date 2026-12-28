// Package geocode turns points on a map into addresses and back, using a
// Nominatim server (OpenStreetMap's public one by default).
//
// Guests' browsers go through this service instead of asking Nominatim
// directly because its usage policy wants one identified client that sends at
// most one request a second and remembers the answers.
// https://operations.osmfoundation.org/policies/nominatim/
package geocode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

// ErrUnavailable means there is no answer right now: lookups are switched off,
// the server is down or too many guests are asking. Guests can always type
// their address instead.
var ErrUnavailable = errors.New("address lookup is not available")

const (
	interval  = time.Second     // between two requests to the server
	maxWait   = 4 * time.Second // for a free slot
	cacheFor  = 7 * 24 * time.Hour
	cacheSize = 5000
)

type Place struct {
	Address string  `json:"address"`
	Lat     float64 `json:"lat"`
	Lng     float64 `json:"lng"`
}

type Client struct {
	baseURL   string
	userAgent string
	language  string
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

// NewClient returns a client that always answers ErrUnavailable when baseURL
// is empty.
func NewClient(baseURL, userAgent, language string) *Client {
	return &Client{
		baseURL: strings.TrimRight(baseURL, "/"), userAgent: userAgent, language: language,
		http: &http.Client{Timeout: 5 * time.Second}, interval: interval, cache: map[string]cached{},
	}
}

// Reverse returns the address at a point, or nil when there is none.
func (c *Client) Reverse(ctx context.Context, lat, lng float64) (*Place, error) {
	places, err := c.get(ctx, "/reverse", url.Values{
		"lat": {coordinate(lat)}, "lon": {coordinate(lng)}, "zoom": {"18"},
	})
	if err != nil || len(places) == 0 {
		return nil, err
	}
	// The guest's own point, not the middle of the building that was found.
	return &Place{Address: places[0].Address, Lat: lat, Lng: lng}, nil
}

// Near is where to look first. Places further away can still be found.
type Near struct{ Lat, Lng float64 }

// Search returns up to 4 places that match an address, best first.
func (c *Client) Search(ctx context.Context, query string, near *Near) ([]Place, error) {
	params := url.Values{"q": {strings.Join(strings.Fields(query), " ")}, "limit": {"4"}}
	if near != nil {
		// Rounded, so that guests in the same town share the cache.
		const size = 0.3
		lat, lng := round1(near.Lat), round1(near.Lng)
		params.Set("viewbox", fmt.Sprintf("%.1f,%.1f,%.1f,%.1f", lng-size, lat-size, lng+size, lat+size))
	}
	return c.get(ctx, "/search", params)
}

func (c *Client) get(ctx context.Context, path string, params url.Values) ([]Place, error) {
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
		return nil, fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	c.remember(key, places)
	return places, nil
}

// reserve returns the remembered answer, or how long to wait before sending
// the request.
func (c *Client) reserve(key string) (places []Place, found bool, wait time.Duration) {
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

func (c *Client) remember(key string, places []Place) {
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

type result struct {
	Lat         string            `json:"lat"`
	Lng         string            `json:"lon"`
	DisplayName string            `json:"display_name"`
	Address     map[string]string `json:"address"`
}

func (c *Client) fetch(ctx context.Context, path, pathAndQuery string) ([]Place, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+pathAndQuery, nil)
	if err != nil {
		return nil, errors.New("invalid geocoding address")
	}
	req.Header.Set("User-Agent", c.userAgent)
	resp, err := c.http.Do(req)
	if err != nil {
		// Without the address, which holds where the guest is.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("status %d", resp.StatusCode)
	}

	body := json.NewDecoder(io.LimitReader(resp.Body, 1<<20))
	var results []result
	if path == "/reverse" {
		// {"error": "Unable to geocode"} where there is nothing, like at sea.
		var one struct {
			result
			Error any `json:"error"`
		}
		if err := body.Decode(&one); err != nil {
			return nil, err
		}
		if one.Error == nil {
			results = []result{one.result}
		}
	} else if err := body.Decode(&results); err != nil {
		return nil, err
	}

	places := []Place{}
	for _, r := range results {
		lat, latErr := strconv.ParseFloat(r.Lat, 64)
		lng, lngErr := strconv.ParseFloat(r.Lng, 64)
		if address := r.short(); address != "" && latErr == nil && lngErr == nil {
			places = append(places, Place{Address: address, Lat: lat, Lng: lng})
		}
	}
	return places, nil
}

// short writes the address the way people do, "ул. Пирин 5, Еленово,
// Благоевград", instead of the full name with region, postcode and country.
func (r result) short() string {
	first := func(keys ...string) string {
		for _, k := range keys {
			if v := r.Address[k]; v != "" {
				return v
			}
		}
		return ""
	}
	street := first("road", "pedestrian", "footway", "path", "square")
	if number := r.Address["house_number"]; street != "" && number != "" {
		street += " " + number
	}

	var parts []string
	for _, part := range []string{
		street,
		first("neighbourhood", "quarter", "suburb", "residential", "hamlet"),
		first("city", "town", "village", "municipality"),
	} {
		if part != "" && (len(parts) == 0 || parts[len(parts)-1] != part) {
			parts = append(parts, part)
		}
	}
	if len(parts) == 0 {
		return r.DisplayName
	}
	return strings.Join(parts, ", ")
}

// Five decimals are about a metre.
func coordinate(v float64) string { return strconv.FormatFloat(v, 'f', 5, 64) }

func round1(v float64) float64 {
	r, _ := strconv.ParseFloat(strconv.FormatFloat(v, 'f', 1, 64), 64)
	return r
}
