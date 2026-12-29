package streets

import (
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/database"
	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/gorm"
)

func testDB(t *testing.T) *gorm.DB {
	t.Helper()
	dsn := os.Getenv("TEST_DATABASE_DSN")
	if dsn == "" {
		t.Skip("TEST_DATABASE_DSN is not set")
	}
	db, err := database.Connect(dsn)
	if err != nil {
		t.Fatal(err)
	}
	conn, _ := db.DB()
	t.Cleanup(func() { conn.Close() })
	return db
}

type fakeSource struct {
	asked atomic.Int32
	km    atomic.Int32
	fail  atomic.Bool
}

func (f *fakeSource) Around(_ context.Context, _ Point, km int) ([]Road, error) {
	f.asked.Add(1)
	f.km.Store(int32(km))
	if f.fail.Load() {
		return nil, errors.New("blocked")
	}
	return []Road{{Name: "ул. Пирин", Town: "Благоевград", At: Point{42, 23}, Numbers: map[string]Point{"5": {42, 23}}}}, nil
}

func wait(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for range 200 {
		if ok() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("still not: " + what)
}

func (s *Store) idle() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, a := range s.areas {
		if a.busy {
			return false
		}
	}
	return true
}

func TestStore(t *testing.T) {
	db := testDB(t)
	db.Where("true").Delete(&model.StreetArea{})
	place := Point{42.0209, 23.0943}
	source := &fakeSource{}
	s := NewStore(db, source)
	s.pause = 0

	if s.Around(place, 5) != nil {
		t.Fatal("there before it was loaded")
	}
	wait(t, "loaded", func() bool { return s.Around(place, 5) != nil })
	s.Around(Point{42.02093, 23.09428}, 5) // the pin was moved a few metres
	wait(t, "idle", s.idle)
	if n := source.asked.Load(); n != 1 || source.km.Load() != 6 {
		t.Fatalf("asked %d times, %d km", n, source.km.Load())
	}

	// After a restart they come from the database.
	again := NewStore(db, source)
	again.pause = 0
	wait(t, "read back", func() bool { return again.Around(place, 5) != nil })
	if got := again.Around(place, 5).Search("пирин 5", place); len(got) != 1 || !got[0].Exact {
		t.Fatalf("got %+v", got)
	}
	wait(t, "idle", again.idle)
	if n := source.asked.Load(); n != 1 {
		t.Fatalf("asked again: %d", n)
	}

	// Old ones are used while new ones are fetched. A refusal is not answered
	// with another request.
	source.fail.Store(true)
	later := time.Now().Add(refreshAfter + time.Hour)
	again.mu.Lock()
	again.now = func() time.Time { return later }
	again.mu.Unlock()
	for range 5 {
		if again.Around(place, 5) == nil {
			t.Fatal("old streets thrown away")
		}
		wait(t, "idle", again.idle)
	}
	if n := source.asked.Load(); n != 2 {
		t.Fatalf("asked %d times, want 2", n)
	}
}

func TestOverpass(t *testing.T) {
	var query, agent string
	answer := `{"elements":[
		{"type":"node","lat":42.02,"lon":23.09,"tags":{"place":"city","name":"Благоевград"}},
		{"type":"way","center":{"lat":42.021,"lon":23.091},"tags":{"highway":"residential","name":"ул. Пирин"}}]}`
	status := 200
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		form, _ := url.ParseQuery(string(body))
		query, agent = form.Get("data"), r.UserAgent()
		w.WriteHeader(status)
		w.Write([]byte(answer))
	}))
	defer server.Close()
	o := &Overpass{URL: server.URL, UserAgent: "test-agent", HTTP: server.Client()}
	roads, err := o.Around(context.Background(), Point{42.0209, 23.0943}, 6)
	if err != nil || len(roads) != 2 {
		t.Fatalf("got %+v, %v", roads, err)
	}
	if !strings.Contains(query, "way(around:6000,42.0209,23.0943)[highway][name]") || agent != "test-agent" {
		t.Fatalf("asked %s as %s", query, agent)
	}

	// What it says when it is busy, with status 200.
	answer = `{"elements":[],"remark":"runtime error: Query timed out"}`
	if _, err := o.Around(context.Background(), Point{}, 6); err == nil {
		t.Fatal("a problem was taken for an answer")
	}
	status, answer = 429, `<html>too many requests</html>`
	if _, err := o.Around(context.Background(), Point{}, 6); err == nil {
		t.Fatal("a refusal was taken for an answer")
	}
}
