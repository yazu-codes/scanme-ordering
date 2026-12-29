package geocode

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

func fake(t *testing.T, answer string) (*Nominatim, *[]string) {
	t.Helper()
	var mu sync.Mutex
	asked := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		asked = append(asked, r.URL.String()+" "+r.UserAgent())
		mu.Unlock()
		w.Write([]byte(answer))
	}))
	t.Cleanup(server.Close)
	c := NewNominatim(server.URL, "test-agent", "bg", "bg")
	c.interval = 0
	return c, &asked
}

const building = `{"lat":"42.0209","lon":"23.0943","display_name":"long name, България",
  "address":{"road":"ул. Пирин","house_number":"5","suburb":"Еленово","city":"Благоевград","country":"България"}}`

func TestReverse(t *testing.T) {
	c, asked := fake(t, building)
	for range 3 {
		got, err := c.Reverse(context.Background(), 42.020912345, 23.094311111)
		if err != nil {
			t.Fatal(err)
		}
		if got.Address != "ул. Пирин 5, Еленово, Благоевград" || got.Lat != 42.020912345 || got.Precision != Building {
			t.Fatalf("got %+v", got)
		}
	}
	if len(*asked) != 1 {
		t.Fatalf("the same point was looked up %d times", len(*asked))
	}
	if q := (*asked)[0]; !strings.Contains(q, "lat=42.02091&") || !strings.Contains(q, "accept-language=bg") || !strings.HasSuffix(q, "test-agent") {
		t.Fatalf("asked %s", q)
	}
}

func TestReverseWithNothingThere(t *testing.T) {
	c, _ := fake(t, `{"error":"Unable to geocode"}`)
	if got, err := c.Reverse(context.Background(), 43, 30); got != nil || err != nil {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestSearch(t *testing.T) {
	c, asked := fake(t, `[`+building+`,`+building+`,{"lat":"42.02","lon":"23.09","display_name":"Някъде","address":{}},
		{"lat":"43.2","lon":"27.9","address":{"road":"ул. Пирин","city":"Варна"}}]`)
	got, err := c.Search(context.Background(), "  ул. Пирин   5, ет. 2 ", &Near{Lat: 42.02, Lng: 23.09})
	// Without the repeated one and the one in Varna.
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].Lat != 42.0209 || got[0].Precision != Building || got[1].Address != "Някъде" || got[1].Precision != Area {
		t.Fatalf("got %+v", got)
	}
	q := (*asked)[0]
	if !strings.Contains(q, "viewbox=22.8%2C41.7%2C23.4%2C42.3") || !strings.Contains(q, "countrycodes=bg") || !strings.Contains(q, "q=%D1%83%D0%BB.+%D0%9F%D0%B8%D1%80%D0%B8%D0%BD+5&") {
		t.Fatalf("asked %s", q)
	}
	if len(*asked) != 1 {
		t.Fatalf("asked %d times", len(*asked))
	}
	// Somebody looking for Varna from Blagoevgrad still finds it.
	if far, _ := c.Search(context.Background(), "ул. Пирин 5", &Near{Lat: 10, Lng: 10}); len(far) != 3 {
		t.Fatalf("got %+v", far)
	}
}

// answers replies by the text that is searched for.
func answers(t *testing.T, byQuery map[string]string) (*Nominatim, *[]string) {
	asked := []string{}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query().Get("q")
		asked = append(asked, q)
		if a, ok := byQuery[q]; ok {
			w.Write([]byte("[" + a + "]"))
			return
		}
		w.Write([]byte("[]"))
	}))
	t.Cleanup(server.Close)
	c := NewNominatim(server.URL, "", "", "")
	c.interval = 0
	return c, &asked
}

func TestSearchTriesOtherWays(t *testing.T) {
	const street = `{"lat":"42.02","lon":"23.09","address":{"road":"ул. Рила","city":"Благоевград"}}`
	const town = `{"lat":"42.01","lon":"23.08","address":{"city":"Благоевград"}}`
	c, asked := answers(t, map[string]string{
		"ул. Рила": street, "ул. рила": street, "Благоевград": town,
	})
	got, err := c.Search(context.Background(), "ул. Рила 99", nil)
	if err != nil || len(got) != 1 || got[0].Address != "ул. Рила, Благоевград" || got[0].Precision != Street {
		t.Fatalf("number not on the map: got %+v, %v", got, err)
	}
	got, err = c.Search(context.Background(), "ul. Rila 99", nil)
	if err != nil || len(got) != 1 || got[0].Precision != Street {
		t.Fatalf("in Latin letters: got %+v, %v (asked %q)", got, err, *asked)
	}
	got, err = c.Search(context.Background(), "Благоевград", nil)
	if err != nil || len(got) != 1 || got[0].Precision != Area {
		t.Fatalf("a town: got %+v, %v", got, err)
	}
	if got, err := c.Search(context.Background(), "няма такава", nil); err != nil || got == nil || len(got) != 0 {
		t.Fatalf("nothing: got %+v, %v", got, err)
	}
}

func TestBlockWithoutStreet(t *testing.T) {
	c, _ := fake(t, `{"lat":"42","lon":"23","address":{"house_number":"бл. 205","suburb":"ж.к. Еленово","city":"Благоевград"}}`)
	got, err := c.Reverse(context.Background(), 42, 23)
	if err != nil || got.Address != "ж.к. Еленово бл. 205, Благоевград" || got.Precision != Building {
		t.Fatalf("got %+v, %v", got, err)
	}
}

func TestOneRequestASecond(t *testing.T) {
	c, asked := fake(t, building)
	c.interval = 100 * time.Millisecond
	start := time.Now()
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() { c.Reverse(context.Background(), float64(i), 0) })
	}
	wg.Wait()
	if took := time.Since(start); took < 300*time.Millisecond || len(*asked) != 4 {
		t.Fatalf("%d requests in %s", len(*asked), took)
	}
}

func TestUnavailable(t *testing.T) {
	busy, _ := fake(t, building)
	busy.next = time.Now().Add(time.Minute)
	for name, c := range map[string]*Nominatim{
		"switched off": NewNominatim("", "", "", ""), "down": NewNominatim("http://127.0.0.1:1", "", "", ""), "busy": busy,
	} {
		_, err := c.Reverse(context.Background(), 42.12345, 23.54321)
		if !errors.Is(err, ErrUnavailable) {
			t.Fatalf("%s: got %v", name, err)
		}
		if strings.Contains(err.Error(), "42.12345") {
			t.Fatalf("%s: the error reveals where the guest is: %v", name, err)
		}
	}
}
