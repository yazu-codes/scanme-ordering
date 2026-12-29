// Package geocode turns points on a map into addresses and back.
//
// There are two sources: OpenStreetMap through a Nominatim server, which is
// free and always there, and Google Maps once its keys are configured. Google
// only allows its addresses next to its own map, so the page says which map it
// shows and gets addresses from the same source.
//
// Guests' browsers go through this service instead of asking directly, so that
// limits are kept, answers can be remembered and the server key stays secret.
package geocode

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// ErrUnavailable means there is no answer right now: lookups are switched off,
// the server is down or too many guests are asking. Guests can always type
// their address instead.
var ErrUnavailable = errors.New("address lookup is not available")

// Precision says what a point stands for.
type Precision string

const (
	Building Precision = "building" // that very number
	Street   Precision = "street"   // the right street, somewhere on it
	Area     Precision = "area"     // a neighbourhood or a town
)

type Place struct {
	Address   string    `json:"address"`
	Lat       float64   `json:"lat"`
	Lng       float64   `json:"lng"`
	Precision Precision `json:"precision"`
	// A suggested street or district that still needs a number behind it.
	NeedsNumber bool `json:"needs_number,omitempty"`
}

// Near is where to look first. Places further away can still be found.
type Near struct{ Lat, Lng float64 }

type Geocoder interface {
	// Reverse returns the address at a point, or nil when there is none.
	Reverse(ctx context.Context, lat, lng float64) (*Place, error)
	// Search returns the places that match an address, best first.
	Search(ctx context.Context, query string, near *Near) ([]Place, error)
}

const maxPlaces = 5

// address writes an address the way people do, "ул. Пирин 5, Еленово,
// Благоевград", instead of the full name with region, postcode and country.
// Blocks of flats often have no street: "ж.к. Еленово бл. 205, Благоевград".
func address(street, number, quarter, town string) (string, Precision) {
	precision := Area
	switch {
	case street != "" && number != "":
		street, precision = street+" "+number, Building
	case street != "":
		precision = Street
	case quarter != "" && number != "":
		quarter, precision = quarter+" "+number, Building
	}
	var parts []string
	for _, part := range []string{street, quarter, town} {
		if part != "" && (len(parts) == 0 || parts[len(parts)-1] != part) {
			parts = append(parts, part)
		}
	}
	return strings.Join(parts, ", "), precision
}

// best leaves out repeated addresses, and places in other parts of the country
// when there are some around.
func best(places []Place, near *Near) []Place {
	const aroundKm = 60
	around := false
	if near != nil {
		for _, p := range places {
			around = around || distanceKm(*near, Near{p.Lat, p.Lng}) <= aroundKm
		}
	}
	seen := map[string]bool{}
	kept := []Place{}
	for _, p := range places {
		if seen[p.Address] || (around && distanceKm(*near, Near{p.Lat, p.Lng}) > aroundKm) {
			continue
		}
		seen[p.Address] = true
		if kept = append(kept, p); len(kept) == maxPlaces {
			break
		}
	}
	return kept
}

func distanceKm(a, b Near) float64 {
	const rad = math.Pi / 180
	dLat, dLng := (b.Lat-a.Lat)*rad, (b.Lng-a.Lng)*rad
	h := math.Pow(math.Sin(dLat/2), 2) + math.Cos(a.Lat*rad)*math.Cos(b.Lat*rad)*math.Pow(math.Sin(dLng/2), 2)
	return 2 * 6371 * math.Asin(math.Sqrt(h))
}

// getJSON sends the request and reads the answer. Its errors never contain the
// address of the request, which holds where the guest is and Google's key.
func getJSON(client *http.Client, req *http.Request, into any) error {
	resp, err := client.Do(req)
	if err != nil {
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("%w: status %d", ErrUnavailable, resp.StatusCode)
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(into); err != nil {
		return fmt.Errorf("%w: %w", ErrUnavailable, err)
	}
	return nil
}

// Five decimals are about a metre.
func coordinate(v float64) string { return strconv.FormatFloat(v, 'f', 5, 64) }
