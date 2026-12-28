package handlers

import (
	"errors"
	"log/slog"
	"net/http"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/geocode"
	"github.com/yazu-codes/scanme-ordering.git/internal/service"
)

// GeocodeHandler helps guests fill in a delivery address from the map. These
// are POST requests so that where a guest lives never ends up in an access log.
type GeocodeHandler struct {
	Client *geocode.Client
}

type geocodeRequest struct {
	Query string   `json:"query"`
	Lat   *float64 `json:"lat"`
	Lng   *float64 `json:"lng"`
}

func (h *GeocodeHandler) Reverse(c *gin.Context) {
	req, ok := readPoint(c)
	if !ok {
		return
	}
	if req.Lat == nil {
		badGeocode(c, "lat and lng are required")
		return
	}
	place, err := h.Client.Reverse(c.Request.Context(), *req.Lat, *req.Lng)
	if err != nil {
		geocodeFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"place": place})
}

func (h *GeocodeHandler) Search(c *gin.Context) {
	req, ok := readPoint(c)
	if !ok {
		return
	}
	if n := utf8.RuneCountInString(strings.TrimSpace(req.Query)); n < 3 || n > 300 {
		badGeocode(c, "query must have 3 to 300 characters")
		return
	}
	var near *geocode.Near
	if req.Lat != nil {
		near = &geocode.Near{Lat: *req.Lat, Lng: *req.Lng}
	}
	places, err := h.Client.Search(c.Request.Context(), req.Query, near)
	if err != nil {
		geocodeFailed(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"places": places})
}

func readPoint(c *gin.Context) (req geocodeRequest, ok bool) {
	if !bind(c, &req) {
		return req, false
	}
	if !service.ValidPoint(req.Lat, req.Lng) {
		badGeocode(c, "lat and lng must be a point on the map")
		return req, false
	}
	return req, true
}

func badGeocode(c *gin.Context, message string) {
	c.JSON(http.StatusBadRequest, gin.H{"code": "invalid", "error": message})
}

func geocodeFailed(c *gin.Context, err error) {
	if err != geocode.ErrUnavailable && errors.Is(err, geocode.ErrUnavailable) {
		slog.Warn("address lookup failed", "error", err)
	}
	c.JSON(http.StatusServiceUnavailable, gin.H{"code": "geocoding_unavailable", "error": geocode.ErrUnavailable.Error()})
}
