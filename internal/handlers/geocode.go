package handlers

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/geocode"
	"github.com/yazu-codes/scanme-ordering.git/internal/menus"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
	"github.com/yazu-codes/scanme-ordering.git/internal/streets"
	"gorm.io/gorm"
)

// GeocodeHandler helps guests fill in a delivery address from the map. These
// are POST requests so that where a guest lives never ends up in an access log.
type GeocodeHandler struct {
	osm        geocode.Geocoder
	google     *geocode.Google // nil without keys
	browserKey string

	// The streets around the restaurants: suggestions for OpenStreetMap, and
	// the first place to look.
	streets *streets.Store // nil when switched off
	menus   *menus.Client
	mu      sync.Mutex
	places  map[string]restaurant // by the menu's url name
}

type restaurant struct {
	area *menus.DeliveryArea // nil when it isn't on the map
	at   time.Time
}

func newGeocodeHandler(cfg config.Geocoding, menuClient *menus.Client, db *gorm.DB) *GeocodeHandler {
	h := &GeocodeHandler{
		osm:   geocode.NewNominatim(cfg.URL, cfg.UserAgent, cfg.Language, cfg.Country),
		menus: menuClient, places: map[string]restaurant{},
	}
	if cfg.StreetsURL != "" {
		h.streets = streets.NewStore(db, &streets.Overpass{
			URL: cfg.StreetsURL, UserAgent: cfg.UserAgent, HTTP: &http.Client{},
		})
	}
	if cfg.Google() {
		h.google = geocode.NewGoogle(cfg.GoogleServerKey, cfg.Language, cfg.Country)
		h.browserKey = cfg.GoogleBrowserKey
	} else if cfg.GoogleServerKey != "" || cfg.GoogleBrowserKey != "" {
		slog.Warn("google maps is off: geocoding needs both google_server_key and google_browser_key")
	}
	return h
}

// A pin this close to the middle of a building is on it or at its door.
const atTheDoorM = 18

type geocodeRequest struct {
	// Which map the page shows. Google's addresses may only be used next to its
	// own map, so anything but "google" gets OpenStreetMap's.
	Map string `json:"map"`
	// The menu's url name: streets around that restaurant are looked at first.
	Menu    string   `json:"menu"`
	Query   string   `json:"query"`
	Lat     *float64 `json:"lat"`
	Lng     *float64 `json:"lng"`
	ID      string   `json:"id"`
	Session string   `json:"session"`
}

func (r geocodeRequest) near() *geocode.Near {
	if r.Lat == nil {
		return nil
	}
	return &geocode.Near{Lat: *r.Lat, Lng: *r.Lng}
}

// Config tells the page which map to show, and whether to ask for suggestions.
// It also starts loading the restaurant's streets, so that they are there when
// the guest begins to type.
func (h *GeocodeHandler) Config(c *gin.Context) {
	if h.google != nil {
		c.JSON(http.StatusOK, gin.H{"map": "google", "key": h.browserKey, "suggest": true})
		return
	}
	menu := c.Query("menu")
	h.around(c.Request.Context(), menu)
	c.JSON(http.StatusOK, gin.H{"map": "osm", "suggest": h.streets != nil && h.restaurant(c.Request.Context(), menu) != nil})
}

// restaurant returns where a menu's place is, or nil. Only the streets around
// real restaurants are ever downloaded, not around any point somebody sends.
func (h *GeocodeHandler) restaurant(ctx context.Context, menu string) *menus.DeliveryArea {
	const keepFor, keep = 5 * time.Minute, 1000
	if menu == "" || h.menus == nil {
		return nil
	}
	h.mu.Lock()
	known, ok := h.places[menu]
	h.mu.Unlock()
	if ok && time.Since(known.at) < keepFor {
		return known.area
	}
	found, err := h.menus.Get(ctx, menu)
	if err != nil && !errors.Is(err, menus.ErrNotFound) {
		return known.area // the menu service is away: as it was
	}
	known = restaurant{at: time.Now()}
	if err == nil {
		known.area = found.Area
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if len(h.places) >= keep {
		clear(h.places)
	}
	h.places[menu] = known
	return known.area
}

// around returns the streets around a restaurant, or nil without any (yet).
func (h *GeocodeHandler) around(ctx context.Context, menu string) *streets.Index {
	if h.streets == nil {
		return nil
	}
	area := h.restaurant(ctx, menu)
	if area == nil {
		return nil
	}
	return h.streets.Around(streets.Point{Lat: area.Lat, Lng: area.Lng}, area.RadiusKm)
}

// nearby completes an address with the streets around the restaurant. nil means
// that they aren't there.
func (h *GeocodeHandler) nearby(ctx context.Context, req geocodeRequest) []geocode.Place {
	index := h.around(ctx, req.Menu)
	if index == nil {
		return nil
	}
	var near streets.Point
	if req.Lat != nil {
		near = streets.Point{Lat: *req.Lat, Lng: *req.Lng}
	} else if area := h.restaurant(ctx, req.Menu); area != nil {
		near = streets.Point{Lat: area.Lat, Lng: area.Lng}
	}
	places := []geocode.Place{}
	for _, m := range index.Search(geocode.Clean(req.Query), near) {
		places = append(places, toPlace(m))
	}
	return places
}

func toPlace(m streets.Match) geocode.Place {
	precision := geocode.Street
	switch {
	case m.Exact:
		precision = geocode.Building
	case m.Number == "" && m.Road.District:
		precision = geocode.Area
	}
	return geocode.Place{
		Address: m.Address(), Lat: m.At.Lat, Lng: m.At.Lng, Precision: precision, NeedsNumber: m.Number == "",
	}
}

func (h *GeocodeHandler) source(req geocodeRequest) geocode.Geocoder {
	if req.Map == "google" && h.google != nil {
		return h.google
	}
	return h.osm
}

func (h *GeocodeHandler) Reverse(c *gin.Context) {
	req, ok := readGeocode(c, false)
	if !ok {
		return
	}
	if req.Lat == nil {
		badGeocode(c, "lat and lng are required")
		return
	}
	if req.Map != "google" || h.google == nil {
		if index := h.around(c.Request.Context(), req.Menu); index != nil {
			if m := index.Nearest(streets.Point{Lat: *req.Lat, Lng: *req.Lng}, atTheDoorM); m != nil {
				// The guest's own point, not the middle of the building.
				place := toPlace(*m)
				place.Lat, place.Lng = *req.Lat, *req.Lng
				answer(c, "place", &place, nil)
				return
			}
		}
	}
	place, err := h.source(req).Reverse(c.Request.Context(), *req.Lat, *req.Lng)
	answer(c, "place", place, err)
}

func (h *GeocodeHandler) Search(c *gin.Context) {
	req, ok := readGeocode(c, true)
	if !ok {
		return
	}
	source := h.source(req)
	var known []geocode.Place
	if source == h.osm {
		known = h.nearby(c.Request.Context(), req)
		if len(known) > 0 && known[0].Precision == geocode.Building {
			answer(c, "places", exact(known), nil)
			return
		}
	}
	places, err := source.Search(c.Request.Context(), req.Query, req.near())
	if len(known) > 0 && (err != nil || len(places) == 0 || places[0].Precision != geocode.Building) {
		// Neither knows the number. The street here is a better guess than one
		// anywhere in the country.
		places, err = known[:1], nil
	}
	answer(c, "places", places, err)
}

// exact keeps the buildings with the number that was asked for, not the ones
// whose number only begins with it: the guest has finished writing.
func exact(places []geocode.Place) []geocode.Place {
	number := func(p geocode.Place) string {
		road, _, _ := strings.Cut(p.Address, ",")
		return road[strings.LastIndex(road, " ")+1:]
	}
	kept := []geocode.Place{}
	for _, p := range places {
		if p.Precision == geocode.Building && number(p) == number(places[0]) {
			kept = append(kept, p)
		}
	}
	return kept
}

// Suggest completes an address while it is typed: Google's have an id and no
// point yet, OpenStreetMap's come with everything.
func (h *GeocodeHandler) Suggest(c *gin.Context) {
	req, ok := readGeocode(c, false)
	if !ok {
		return
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(req.Query)); n < 2 || n > 300 {
		badGeocode(c, "query must have 2 to 300 characters")
		return
	}
	if h.source(req) != h.osm {
		found, err := h.google.Suggest(c.Request.Context(), req.Query, req.near(), req.Session)
		answer(c, "suggestions", found, err)
		return
	}
	found := h.nearby(c.Request.Context(), req)
	if found == nil {
		answer(c, "suggestions", nil, geocode.ErrUnavailable)
		return
	}
	answer(c, "suggestions", found, nil)
}

// Place is where a suggestion is.
func (h *GeocodeHandler) Place(c *gin.Context) {
	req, ok := readGeocode(c, false)
	if !ok {
		return
	}
	if h.google == nil {
		answer(c, "place", nil, geocode.ErrUnavailable)
		return
	}
	place, err := h.google.Place(c.Request.Context(), req.ID, req.Session)
	answer(c, "place", place, err)
}

func readGeocode(c *gin.Context, withQuery bool) (req geocodeRequest, ok bool) {
	if !bind(c, &req) {
		return req, false
	}
	if !service.ValidPoint(req.Lat, req.Lng) {
		badGeocode(c, "lat and lng must be a point on the map")
		return req, false
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(req.Query)); withQuery && (n < 3 || n > 300) {
		badGeocode(c, "query must have 3 to 300 characters")
		return req, false
	}
	if len(req.Session) > 36 {
		badGeocode(c, "session must be a uuid")
		return req, false
	}
	return req, true
}

func badGeocode(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, gin.H{"code": "invalid", "error": message})
}

func answer(c *gin.Context, name string, value any, err error) {
	if err == nil {
		c.JSON(http.StatusOK, gin.H{name: value})
		return
	}
	if err != geocode.ErrUnavailable && errors.Is(err, geocode.ErrUnavailable) {
		slog.Warn("address lookup failed", "error", err)
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"code": "geocoding_unavailable", "error": geocode.ErrUnavailable.Error()})
}
