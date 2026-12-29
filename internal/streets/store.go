package streets

import (
	"bytes"
	"compress/gzip"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"sync"
	"time"

	"github.com/yazu-codes/scanme-ordering.git/internal/model"
	"gorm.io/gorm"
	"gorm.io/gorm/clause"
)

const (
	refreshAfter = 45 * 24 * time.Hour
	retryAfter   = 6 * time.Hour // also after a refusal: asking again makes it longer
	betweenLoads = 30 * time.Second
	loadTimeout  = 2 * time.Minute
	keepInMemory = 40 // areas
	minKm        = 4
	maxKm        = 10
	unlimitedKm  = 8
)

type source interface {
	Around(ctx context.Context, p Point, km int) ([]Road, error)
}

// Store has the streets around every restaurant that asked for them: in memory,
// in the database, or on their way from OpenStreetMap.
type Store struct {
	db     *gorm.DB
	source source // nil: only what is in the database

	mu    sync.Mutex
	areas map[string]*area
	now   func() time.Time
	pause time.Duration
	queue chan struct{} // one download at a time
}

type area struct {
	index    *Index // nil until loaded
	loadedAt time.Time
	usedAt   time.Time
	busy     bool
	retryAt  time.Time
}

func NewStore(db *gorm.DB, source source) *Store {
	return &Store{db: db, source: source, areas: map[string]*area{}, now: time.Now, pause: betweenLoads, queue: make(chan struct{}, 1)}
}

// Around returns the streets around a restaurant, or nil while they aren't
// there yet; asking starts loading them. radiusKm is how far it delivers, 0 for
// no limit.
func (s *Store) Around(p Point, radiusKm float64) *Index {
	km := unlimitedKm
	if radiusKm > 0 {
		// A little more, for guests just outside.
		km = int(math.Min(maxKm, math.Max(minKm, math.Ceil(radiusKm)+1)))
	}
	// Rounded to about a hundred metres: moving the pin a bit is the same area.
	p = Point{math.Round(p.Lat*1000) / 1000, math.Round(p.Lng*1000) / 1000}
	key := fmt.Sprintf("%.3f,%.3f,%d", p.Lat, p.Lng, km)

	s.mu.Lock()
	defer s.mu.Unlock()
	now := s.now()
	a := s.areas[key]
	if a == nil {
		s.makeRoom()
		a = &area{}
		s.areas[key] = a
	}
	a.usedAt = now
	old := a.index == nil || now.Sub(a.loadedAt) > refreshAfter
	if old && !a.busy && !now.Before(a.retryAt) {
		a.busy = true
		go s.load(key, a, p, km)
	}
	return a.index
}

func (s *Store) makeRoom() {
	if len(s.areas) < keepInMemory {
		return
	}
	oldest := ""
	for key, a := range s.areas {
		if !a.busy && (oldest == "" || a.usedAt.Before(s.areas[oldest].usedAt)) {
			oldest = key
		}
	}
	delete(s.areas, oldest)
}

func (s *Store) load(key string, a *area, p Point, km int) {
	set := func(roads []Road, at time.Time) {
		index := NewIndex(roads)
		s.mu.Lock()
		a.index, a.loadedAt = index, at
		s.mu.Unlock()
	}
	done := func(retry time.Duration) {
		s.mu.Lock()
		a.busy, a.retryAt = false, s.now().Add(retry)
		s.mu.Unlock()
	}

	if a.loadedAt.IsZero() {
		roads, at, err := s.saved(key)
		if err != nil {
			slog.Error("reading saved streets failed", "error", err)
		}
		if roads != nil {
			set(roads, at)
			if s.now().Sub(at) <= refreshAfter {
				done(0)
				return
			}
		}
	}
	if s.source == nil {
		done(retryAfter)
		return
	}

	s.queue <- struct{}{}
	defer func() {
		time.Sleep(s.pause)
		<-s.queue
	}()
	ctx, cancel := context.WithTimeout(context.Background(), loadTimeout)
	defer cancel()
	roads, err := s.source.Around(ctx, p, km)
	if err == nil && len(roads) == 0 {
		err = errors.New("no streets there")
	}
	if err != nil {
		slog.Warn("loading streets failed", "area", key, "error", err)
		done(retryAfter)
		return
	}
	now := s.now()
	set(roads, now)
	if err := s.save(key, roads, now); err != nil {
		slog.Error("saving streets failed", "error", err)
	}
	slog.Info("streets loaded", "area", key, "streets", len(roads))
	done(0)
}

func (s *Store) saved(key string) ([]Road, time.Time, error) {
	var row model.StreetArea
	err := s.db.First(&row, "area = ?", key).Error
	if errors.Is(err, gorm.ErrRecordNotFound) {
		return nil, time.Time{}, nil
	}
	if err != nil {
		return nil, time.Time{}, err
	}
	reader, err := gzip.NewReader(bytes.NewReader(row.Data))
	if err != nil {
		return nil, time.Time{}, err
	}
	var roads []Road
	if err := json.NewDecoder(reader).Decode(&roads); err != nil {
		return nil, time.Time{}, err
	}
	return roads, row.LoadedAt, nil
}

func (s *Store) save(key string, roads []Road, at time.Time) error {
	var data bytes.Buffer
	writer := gzip.NewWriter(&data)
	if err := json.NewEncoder(writer).Encode(roads); err != nil {
		return err
	}
	if err := writer.Close(); err != nil {
		return err
	}
	return s.db.Clauses(clause.OnConflict{UpdateAll: true}).
		Create(&model.StreetArea{Area: key, Data: data.Bytes(), LoadedAt: at}).Error
}
