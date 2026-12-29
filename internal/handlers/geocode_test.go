package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
)

func TestGeocodeEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	osm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"lat":"42","lon":"23","address":{"road":"ул. Пирин","house_number":"5","city":"Благоевград"}}]`))
	}))
	defer osm.Close()

	serve := func(cfg config.Geocoding) func(path, body string) (int, string) {
		cfg.URL = osm.URL
		h := newGeocodeHandler(cfg)
		router := gin.New()
		router.GET("/geocode/config", h.Config)
		router.POST("/geocode/search", h.Search)
		router.POST("/geocode/suggest", h.Suggest)
		router.POST("/geocode/place", h.Place)
		return func(path, body string) (int, string) {
			method := http.MethodPost
			if body == "" {
				method = http.MethodGet
			}
			w := httptest.NewRecorder()
			router.ServeHTTP(w, httptest.NewRequest(method, path, bytes.NewBufferString(body)))
			if !json.Valid(w.Body.Bytes()) {
				t.Fatalf("%s: not JSON: %s", path, w.Body)
			}
			return w.Code, w.Body.String()
		}
	}

	free := serve(config.Geocoding{})
	if _, got := free("/geocode/config", ""); got != `{"map":"osm"}` {
		t.Fatalf("got %s", got)
	}
	// Also when the page asks for Google's, for example right after its keys
	// were taken away.
	if code, got := free("/geocode/search", `{"query":"ул. Пирин 5","map":"google"}`); code != 200 || !strings.Contains(got, `"precision":"building"`) {
		t.Fatalf("got %d %s", code, got)
	}
	for _, path := range []string{"/geocode/suggest", "/geocode/place"} {
		if code, _ := free(path, `{"query":"ул. Пирин","id":"abcde"}`); code != 503 {
			t.Fatalf("%s without google: got %d", path, code)
		}
	}
	for _, bad := range []string{`{"query":"ab"}`, `{"query":"abc","lat":42}`, `{"query":"abc","lat":100,"lng":0}`, `{"query":"abc","session":"` + strings.Repeat("a", 37) + `"}`} {
		if code, _ := free("/geocode/search", bad); code != 400 {
			t.Fatalf("%s: got %d", bad, code)
		}
	}

	if _, got := serve(config.Geocoding{GoogleServerKey: "server-secret"})("/geocode/config", ""); got != `{"map":"osm"}` {
		t.Fatalf("half configured: got %s", got)
	}
	google := serve(config.Geocoding{GoogleServerKey: "server-secret", GoogleBrowserKey: "browser"})
	if _, got := google("/geocode/config", ""); got != `{"key":"browser","map":"google"}` {
		t.Fatalf("got %s", got)
	}
	// A page that shows OpenStreetMap never gets Google's addresses.
	if code, got := google("/geocode/search", `{"query":"ул. Пирин 5","map":"osm"}`); code != 200 || !strings.Contains(got, "Пирин") {
		t.Fatalf("got %d %s", code, got)
	}
}
