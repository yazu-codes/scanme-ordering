package geocode

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

// The answers have the shape of Google's documentation.
func fakeGoogle(t *testing.T, status int, answer string) (g *Google, asked *http.Request, body *string) {
	t.Helper()
	asked, body = new(http.Request), new(string)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		*asked = *r.Clone(context.Background())
		raw, _ := io.ReadAll(r.Body)
		*body = string(raw)
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	g = NewGoogle("secret-key", "bg", "bg")
	g.placesURL, g.geocodeURL = server.URL+"/v1", server.URL+"/geocode"
	return g, asked, body
}

func TestGoogleSuggest(t *testing.T) {
	g, asked, body := fakeGoogle(t, 200, `{"suggestions":[
		{"placePrediction":{"place":"places/abc","placeId":"abcde","text":{"text":"ул. Пирин 5, Благоевград, България"}}},
		{"queryPrediction":{"text":{"text":"пирин"}}}]}`)
	got, err := g.Suggest(context.Background(), "пир", &Near{42.02, 23.09}, "session-1")
	if err != nil || len(got) != 1 || got[0] != (Suggestion{ID: "abcde", Address: "ул. Пирин 5, Благоевград"}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if asked.Method != "POST" || asked.URL.Path != "/v1/places:autocomplete" || asked.Header.Get("X-Goog-Api-Key") != "secret-key" {
		t.Fatalf("asked %s %s", asked.Method, asked.URL)
	}
	for _, want := range []string{`"input":"пир"`, `"includedRegionCodes":["bg"]`, `"sessionToken":"session-1"`, `"latitude":42.02`, `"radius":20000`} {
		if !strings.Contains(*body, want) {
			t.Errorf("%s is missing in %s", want, *body)
		}
	}
}

func TestGooglePlace(t *testing.T) {
	g, asked, _ := fakeGoogle(t, 200, `{"location":{"latitude":42.0209,"longitude":23.0943},"formattedAddress":"ул. „Пирин“ 5, 2700, Благоевград, България",
		"addressComponents":[{"longText":"5","types":["street_number"]},{"longText":"ул. „Пирин“","types":["route"]},
		{"longText":"Еленово","types":["sublocality_level_1","sublocality","political"]},{"longText":"Благоевград","types":["locality","political"]}]}`)
	got, err := g.Place(context.Background(), "abcde", "session-1")
	if err != nil || *got != (Place{Address: "ул. „Пирин“ 5, Еленово, Благоевград", Lat: 42.0209, Lng: 23.0943, Precision: Building}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if asked.URL.Path != "/v1/places/abcde" || asked.URL.Query().Get("sessionToken") != "session-1" || asked.Header.Get("X-Goog-FieldMask") == "" {
		t.Fatalf("asked %s", asked.URL)
	}
	if got, err := g.Place(context.Background(), "../secrets?x=1", ""); got != nil || err != nil {
		t.Fatalf("bad id: got %+v, %v", got, err)
	}
}

const googleResults = `{"status":"OK","results":[
	{"formatted_address":"ул. Рила, Благоевград, България","geometry":{"location":{"lat":42.02,"lng":23.09}},
	 "address_components":[{"long_name":"ул. Рила","types":["route"]},{"long_name":"Благоевград","types":["locality","political"]}]},
	{"formatted_address":"ул. Рила 3, Благоевград, България","geometry":{"location":{"lat":42.021,"lng":23.091}},
	 "address_components":[{"long_name":"3","types":["street_number"]},{"long_name":"ул. Рила","types":["route"]},{"long_name":"Благоевград","types":["locality","political"]}]}]}`

func TestGoogleReverseAndSearch(t *testing.T) {
	g, asked, _ := fakeGoogle(t, 200, googleResults)
	got, err := g.Reverse(context.Background(), 42.0205, 23.0905)
	if err != nil || *got != (Place{Address: "ул. Рила 3, Благоевград", Lat: 42.0205, Lng: 23.0905, Precision: Building}) {
		t.Fatalf("got %+v, %v", got, err)
	}
	if asked.URL.Query().Get("latlng") != "42.02050,23.09050" || asked.URL.Query().Get("language") != "bg" {
		t.Fatalf("asked %s", asked.URL)
	}
	places, err := g.Search(context.Background(), "ул. Рила 3, вх. А", &Near{42, 23})
	if err != nil || len(places) != 2 || places[0].Precision != Street {
		t.Fatalf("got %+v, %v", places, err)
	}
	if q := asked.URL.Query(); q.Get("address") != "ул. Рила 3" || q.Get("components") != "country:bg" || q.Get("bounds") != "41.700,22.700|42.300,23.300" {
		t.Fatalf("asked %s", asked.URL)
	}
}

func TestGoogleProblems(t *testing.T) {
	none, _, _ := fakeGoogle(t, 200, `{"status":"ZERO_RESULTS","results":[]}`)
	if got, err := none.Reverse(context.Background(), 42, 23); got != nil || err != nil {
		t.Fatalf("nothing there: got %+v, %v", got, err)
	}
	denied, _, _ := fakeGoogle(t, 200, `{"status":"REQUEST_DENIED","error_message":"bad key","results":[]}`)
	refused, _, _ := fakeGoogle(t, 403, `{"error":{"message":"API key not valid"}}`)
	down := NewGoogle("secret-key", "bg", "")
	down.geocodeURL, down.placesURL = "http://127.0.0.1:1", "http://127.0.0.1:1"
	for name, g := range map[string]*Google{"denied": denied, "refused": refused, "down": down} {
		_, err := g.Reverse(context.Background(), 42.12345, 23)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: got %v", name, err)
		}
		if strings.Contains(err.Error(), "secret-key") || strings.Contains(err.Error(), "42.12345") {
			t.Fatalf("%s: the error says too much: %v", name, err)
		}
	}
	if _, err := refused.Suggest(context.Background(), "пир", nil, ""); !errors.Is(err, ErrUnavailable) {
		t.Fatalf("got %v", err)
	}
}
