package handlers

import (
	"bytes"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/yazu-codes/scanme-ordering.git/internal/config"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
)

func TestGeocodeEndpoints(t *testing.T) {
	gin.SetMode(gin.TestMode)
	osm := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Write([]byte(`[{"lat":"42","lon":"23","address":{"road":"ул. Пирин","house_number":"5","city":"Благоевград"}}]`))
	}))
	defer osm.Close()

	serve := func(cfg config.Geocoding) func(path, body string) (int, string) {
		cfg.URL = osm.URL
		h := newGeocodeHandler(cfg, nil, nil)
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
	if _, got := free("/geocode/config", ""); got != `{"map":"osm","suggest":false}` {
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

	if _, got := serve(config.Geocoding{GoogleServerKey: "server-secret"})("/geocode/config", ""); got != `{"map":"osm","suggest":false}` {
		t.Fatalf("half configured: got %s", got)
	}
	google := serve(config.Geocoding{GoogleServerKey: "server-secret", GoogleBrowserKey: "browser"})
	if _, got := google("/geocode/config", ""); got != `{"key":"browser","map":"google","suggest":true}` {
		t.Fatalf("got %s", got)
	}
	// A page that shows OpenStreetMap never gets Google's addresses.
	if code, got := google("/geocode/search", `{"query":"ул. Пирин 5","map":"osm"}`); code != 200 || !strings.Contains(got, "Пирин") {
		t.Fatalf("got %d %s", code, got)
	}
}

// The whole way for a restaurant with a location: streets are loaded once and
// then answer suggestions, searches and points without asking anybody.
func TestGeocodeWithStreets(t *testing.T) {
	a := newAPI(t) // skips without a database
	a.menu["delivery_area"] = M{"lat": 42.5, "lng": 24.0, "radius_km": 3}
	var asked, looked atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			asked.Add(1)
			w.Write([]byte(`{"elements":[{"type":"node","lat":42.5,"lon":24.0,"tags":{"place":"town","name":"Тестово"}},
				{"type":"way","center":{"lat":42.501,"lon":24.001},"tags":{"highway":"residential","name":"ул. Пирин"}},
				{"type":"node","lat":42.5011,"lon":24.0011,"tags":{"addr:street":"ул. Пирин","addr:housenumber":"5"}},
				{"type":"node","lat":42.502,"lon":24.002,"tags":{"addr:street":"ул. Пирин","addr:housenumber":"52"}}]}`))
			return
		}
		looked.Add(1)
		w.Write([]byte(`[]`))
	}))
	defer server.Close()
	a.orders.Orders.DB.Where("true").Delete(&model.StreetArea{})
	h := newGeocodeHandler(config.Geocoding{URL: server.URL, StreetsURL: server.URL}, a.orders.Menus, a.orders.Orders.DB)
	router := gin.New()
	router.GET("/geocode/config", h.Config)
	router.POST("/geocode/search", h.Search)
	router.POST("/geocode/suggest", h.Suggest)
	router.POST("/geocode/reverse", h.Reverse)
	a.router = router

	if got := a.want(200, "", "GET", "/geocode/config?menu=babuch", "", nil); got["suggest"] != true {
		t.Fatalf("got %v", got)
	}
	if got := a.want(200, "", "GET", "/geocode/config?menu=unknown", "", nil); got["suggest"] != false {
		t.Fatalf("an unknown menu: got %v", got)
	}
	suggest := func(query string) (int, []any) {
		status, got := a.call("POST", "/geocode/suggest", "", M{"menu": "babuch", "map": "osm", "query": query})
		list, _ := got["suggestions"].([]any)
		return status, list
	}
	for range 200 {
		if status, _ := suggest("пи"); status == 200 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if status, list := suggest("pirin 5"); status != 200 || len(list) != 2 || list[0].(M)["address"] != "ул. Пирин 5, Тестово" || list[0].(M)["precision"] != "building" {
		t.Fatalf("got %d %v", status, list)
	}
	if _, list := suggest("пир"); len(list) != 1 || list[0].(M)["needs_number"] != true {
		t.Fatalf("a street alone: got %v", list)
	}
	search := func(query string) []any {
		return a.want(200, "", "POST", "/geocode/search", "", M{"menu": "babuch", "query": query})["places"].([]any)
	}
	if got := search("пирин 5, вх. А"); len(got) != 1 || got[0].(M)["address"] != "ул. Пирин 5, Тестово" || looked.Load() != 0 {
		t.Fatalf("got %v, looked elsewhere %d times", got, looked.Load())
	}
	// A number nobody knows: they are asked, but the street here is the answer.
	if got := search("пирин 77"); len(got) != 1 || got[0].(M)["precision"] != "street" || got[0].(M)["address"] != "ул. Пирин 77, Тестово" || looked.Load() == 0 {
		t.Fatalf("got %v", got)
	}
	got := a.want(200, "", "POST", "/geocode/reverse", "", M{"menu": "babuch", "lat": 42.50112, "lng": 24.00112})["place"].(M)
	if got["address"] != "ул. Пирин 5, Тестово" || got["lat"] != 42.50112 {
		t.Fatalf("got %v", got)
	}
	if asked.Load() != 1 {
		t.Fatalf("streets loaded %d times", asked.Load())
	}
}
