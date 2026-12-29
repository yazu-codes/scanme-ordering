package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/geocode"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

// GeocodeHandler helps guests fill in a delivery address from the map. These
// are POST requests so that where a guest lives never ends up in an access log.
type GeocodeHandler struct {
	osm        geocode.Geocoder
	google     *geocode.Google // nil without keys
	browserKey string
}

func newGeocodeHandler(cfg config.Geocoding) *GeocodeHandler {
	h := &GeocodeHandler{osm: geocode.NewNominatim(cfg.URL, cfg.UserAgent, cfg.Language, cfg.Country)}
	if cfg.Google() {
		h.google = geocode.NewGoogle(cfg.GoogleServerKey, cfg.Language, cfg.Country)
		h.browserKey = cfg.GoogleBrowserKey
	} else if cfg.GoogleServerKey != "" || cfg.GoogleBrowserKey != "" {
		slog.Warn("google maps is off: geocoding needs both google_server_key and google_browser_key")
	}
	return h
}

type geocodeRequest struct {
	// Which map the page shows. Google's addresses may only be used next to its
	// own map, so anything but "google" gets OpenStreetMap's.
	Map     string   `json:"map"`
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

// Config tells the page which map to show.
func (h *GeocodeHandler) Config(c *gin.Context) {
	if h.google == nil {
		c.JSON(http.StatusOK, gin.H{"map": "osm"})
		return
	}
	c.JSON(http.StatusOK, gin.H{"map": "google", "key": h.browserKey})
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
	place, err := h.source(req).Reverse(c.Request.Context(), *req.Lat, *req.Lng)
	answer(c, "place", place, err)
}

func (h *GeocodeHandler) Search(c *gin.Context) {
	req, ok := readGeocode(c, true)
	if !ok {
		return
	}
	places, err := h.source(req).Search(c.Request.Context(), req.Query, req.near())
	answer(c, "places", places, err)
}

// Suggest completes an address while it is typed, with Google only:
// OpenStreetMap's server doesn't allow it.
func (h *GeocodeHandler) Suggest(c *gin.Context) {
	req, ok := readGeocode(c, true)
	if !ok {
		return
	}
	if h.google == nil {
		answer(c, "suggestions", nil, geocode.ErrUnavailable)
		return
	}
	found, err := h.google.Suggest(c.Request.Context(), req.Query, req.near(), req.Session)
	answer(c, "suggestions", found, err)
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
