package middleware

import (
	"math"
	"net/http"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
)

// RateLimit allows each client address a burst of requests, refilled at
// perMinute. It counts in memory, so every replica of the service has its own
// count.
func RateLimit(perMinute float64, burst int) gin.HandlerFunc {
	type bucket struct {
		tokens float64
		last   time.Time
	}
	var (
		mu        sync.Mutex
		buckets   = map[string]*bucket{}
		lastSweep = time.Now()
		perSecond = perMinute / 60
		fullAfter = time.Duration(float64(burst) / perSecond * float64(time.Second))
	)
	return func(c *gin.Context) {
		now := time.Now()
		key := c.ClientIP()

		mu.Lock()
		if now.Sub(lastSweep) > time.Minute {
			// A bucket that has had time to fill up is the same as no bucket.
			for k, b := range buckets {
				if now.Sub(b.last) > fullAfter {
					delete(buckets, k)
				}
			}
			lastSweep = now
		}
		b := buckets[key]
		if b == nil {
			b = &bucket{tokens: float64(burst), last: now}
			buckets[key] = b
		}
		b.tokens = math.Min(float64(burst), b.tokens+now.Sub(b.last).Seconds()*perSecond)
		b.last = now
		allowed := b.tokens >= 1
		if allowed {
			b.tokens--
		}
		mu.Unlock()

		if !allowed {
			abort(c, http.StatusTooManyRequests, "too_many_requests", "too many requests, please wait a minute")
			return
		}
		c.Next()
	}
}
