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

func fake(t *testing.T, answer string) (*Client, *[]string) {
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
	c := NewClient(server.URL, "test-agent", "bg")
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
		if got.Address != "ул. Пирин 5, Еленово, Благоевград" || got.Lat != 42.020912345 {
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
	c, asked := fake(t, `[`+building+`,{"lat":"1","lon":"2","display_name":"Някъде","address":{}}]`)
	got, err := c.Search(context.Background(), "  ул. Пирин   5 ", &Near{Lat: 42.02, Lng: 23.09})
	if err != nil || len(got) != 2 {
		t.Fatalf("got %+v, %v", got, err)
	}
	if got[0].Lat != 42.0209 || got[1].Address != "Някъде" {
		t.Fatalf("got %+v", got)
	}
	if q := (*asked)[0]; !strings.Contains(q, "viewbox=22.8%2C41.7%2C23.4%2C42.3") {
		t.Fatalf("asked %s", q)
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
	for name, c := range map[string]*Client{
		"switched off": NewClient("", "", ""), "down": NewClient("http://127.0.0.1:1", "", ""), "busy": busy,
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
