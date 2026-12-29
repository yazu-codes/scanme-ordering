package geocode

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// Google asks Google Maps Platform (Places API New and Geocoding API). Nothing
// is remembered: its terms don't allow it.
type Google struct {
	key      string
	language string
	country  string
	http     *http.Client

	placesURL, geocodeURL string // changed in tests
}

func NewGoogle(key, language, country string) *Google {
	return &Google{
		key: key, language: language, country: country, http: &http.Client{Timeout: 5 * time.Second},
		placesURL: "https://places.googleapis.com/v1", geocodeURL: "https://maps.googleapis.com/maps/api/geocode/json",
	}
}

// Suggestion is a possible address for what has been typed so far. Its point is
// a separate, paid question: see Place.
type Suggestion struct {
	ID      string `json:"id"`
	Address string `json:"address"`
}

// Suggest completes an address while it is typed. session is a random id that
// the page keeps from the first letter until Place: Google bills them together.
func (g *Google) Suggest(ctx context.Context, input string, near *Near, session string) ([]Suggestion, error) {
	body := map[string]any{"input": input, "languageCode": g.language}
	if session != "" {
		body["sessionToken"] = session
	}
	if g.country != "" {
		body["includedRegionCodes"] = []string{g.country}
	}
	if near != nil {
		body["locationBias"] = map[string]any{"circle": map[string]any{
			"center": map[string]float64{"latitude": near.Lat, "longitude": near.Lng}, "radius": 20000.0,
		}}
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	var answer struct {
		Suggestions []struct {
			Place *struct {
				ID   string `json:"placeId"`
				Text struct {
					Text string `json:"text"`
				} `json:"text"`
			} `json:"placePrediction"`
		} `json:"suggestions"`
	}
	fields := "suggestions.placePrediction.placeId,suggestions.placePrediction.text.text"
	if err := g.places(ctx, http.MethodPost, "/places:autocomplete", fields, payload, &answer); err != nil {
		return nil, err
	}
	found := []Suggestion{}
	for _, s := range answer.Suggestions {
		if s.Place != nil {
			found = append(found, Suggestion{ID: s.Place.ID, Address: withoutCountry(s.Place.Text.Text)})
		}
	}
	return found, nil
}

var placeID = regexp.MustCompile(`^[A-Za-z0-9_-]{5,500}$`)

// Place returns the point of a suggestion.
func (g *Google) Place(ctx context.Context, id, session string) (*Place, error) {
	if !placeID.MatchString(id) {
		return nil, nil
	}
	var answer struct {
		Location struct {
			Lat float64 `json:"latitude"`
			Lng float64 `json:"longitude"`
		} `json:"location"`
		Address    string `json:"formattedAddress"`
		Components []struct {
			Text  string   `json:"longText"`
			Types []string `json:"types"`
		} `json:"addressComponents"`
	}
	params := url.Values{"languageCode": {g.language}}
	if session != "" {
		params.Set("sessionToken", session)
	}
	path := "/places/" + id + "?" + params.Encode()
	if err := g.places(ctx, http.MethodGet, path, "location,formattedAddress,addressComponents", nil, &answer); err != nil {
		return nil, err
	}
	parts := components{}
	for _, c := range answer.Components {
		parts.add(c.Text, c.Types)
	}
	place := parts.place(answer.Address, answer.Location.Lat, answer.Location.Lng)
	return &place, nil
}

func (g *Google) places(ctx context.Context, method, path, fields string, payload []byte, into any) error {
	req, err := http.NewRequestWithContext(ctx, method, g.placesURL+path, bytes.NewReader(payload))
	if err != nil {
		return errors.New("invalid geocoding address")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("X-Goog-Api-Key", g.key)
	req.Header.Set("X-Goog-FieldMask", fields)
	return getJSON(g.http, req, into)
}

func (g *Google) Reverse(ctx context.Context, lat, lng float64) (*Place, error) {
	places, err := g.geocode(ctx, url.Values{"latlng": {coordinate(lat) + "," + coordinate(lng)}})
	if err != nil || len(places) == 0 {
		return nil, err
	}
	place := places[0]
	for _, p := range places { // nearest first, but a number says more
		if p.Precision == Building {
			place = p
			break
		}
	}
	place.Lat, place.Lng = lat, lng
	return &place, nil
}

func (g *Google) Search(ctx context.Context, query string, near *Near) ([]Place, error) {
	params := url.Values{"address": {Clean(query)}}
	if g.country != "" {
		params.Set("components", "country:"+g.country)
	}
	if near != nil {
		const size = 0.3
		params.Set("bounds", fmt.Sprintf("%.3f,%.3f|%.3f,%.3f", near.Lat-size, near.Lng-size, near.Lat+size, near.Lng+size))
	}
	places, err := g.geocode(ctx, params)
	if err != nil {
		return nil, err
	}
	return best(places, near), nil
}

func (g *Google) geocode(ctx context.Context, params url.Values) ([]Place, error) {
	params.Set("language", g.language)
	params.Set("key", g.key)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, g.geocodeURL+"?"+params.Encode(), nil)
	if err != nil {
		return nil, errors.New("invalid geocoding address")
	}
	var answer struct {
		Status  string `json:"status"`
		Results []struct {
			Address    string `json:"formatted_address"`
			Components []struct {
				Text  string   `json:"long_name"`
				Types []string `json:"types"`
			} `json:"address_components"`
			Geometry struct {
				Location struct {
					Lat float64 `json:"lat"`
					Lng float64 `json:"lng"`
				} `json:"location"`
			} `json:"geometry"`
		} `json:"results"`
	}
	if err := getJSON(g.http, req, &answer); err != nil {
		return nil, err
	}
	if answer.Status != "OK" && answer.Status != "ZERO_RESULTS" {
		return nil, fmt.Errorf("%w: google says %s", ErrUnavailable, answer.Status)
	}
	places := []Place{}
	for _, r := range answer.Results {
		parts := components{}
		for _, c := range r.Components {
			parts.add(c.Text, c.Types)
		}
		places = append(places, parts.place(r.Address, r.Geometry.Location.Lat, r.Geometry.Location.Lng))
	}
	return places, nil
}

// components are the parts of an address by type.
type components map[string]string

func (c components) add(text string, types []string) {
	for _, t := range types {
		if c[t] == "" {
			c[t] = text
		}
	}
}

func (c components) first(types ...string) string {
	for _, t := range types {
		if c[t] != "" {
			return c[t]
		}
	}
	return ""
}

func (c components) place(formatted string, lat, lng float64) Place {
	text, precision := address(
		c["route"], c.first("street_number", "premise"),
		c.first("neighborhood", "sublocality", "sublocality_level_1"),
		c.first("locality", "postal_town", "administrative_area_level_2"),
	)
	if text == "" {
		text = withoutCountry(formatted)
	}
	return Place{Address: text, Lat: lat, Lng: lng, Precision: precision}
}

func withoutCountry(address string) string {
	for _, country := range []string{", България", ", Bulgaria"} {
		address = strings.TrimSuffix(address, country)
	}
	return address
}
