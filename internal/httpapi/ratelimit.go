package httpapi

import (
	"math"
	"sync"
	"time"
)

const defaultRateLimiterMaxEntries = 10000

type bucket struct {
	tokens   float64
	lastSeen time.Time
}

// RateLimiter implementa un token bucket en memoria sin goroutines ni timers periódicos
// (respetando el reposo de Neon Free y la huella de Render Free).
type RateLimiter struct {
	mu         sync.Mutex
	ratePerSec float64
	burst      float64
	maxEntries int
	clock      func() time.Time
	buckets    map[string]*bucket
}

// NewRateLimiter crea un limitador de tasa con ráfaga burst y recarga ratePerMin solicitudes/minuto.
func NewRateLimiter(ratePerMin, burst int, clock func() time.Time) *RateLimiter {
	if ratePerMin < 1 {
		ratePerMin = 1
	}
	if burst < 1 {
		burst = ratePerMin
	}
	if clock == nil {
		clock = time.Now
	}
	return &RateLimiter{
		ratePerSec: float64(ratePerMin) / 60.0,
		burst:      float64(burst),
		maxEntries: defaultRateLimiterMaxEntries,
		clock:      clock,
		buckets:    make(map[string]*bucket),
	}
}

// Allow consume 1 token para key. Si supera la cuota, devuelve allowed=false y retryAfterSec >= 1.
func (rl *RateLimiter) Allow(key string) (allowed bool, retryAfterSec int) {
	now := rl.clock()
	rl.mu.Lock()
	defer rl.mu.Unlock()

	if len(rl.buckets) >= rl.maxEntries {
		rl.evictExpiredLocked(now)
	}

	b, exists := rl.buckets[key]
	if !exists {
		if len(rl.buckets) >= rl.maxEntries {
			// Defensa contra saturación: desalojar primero la entrada más antigua no agotada.
			rl.evictOldestNonExhaustedLocked(now)
		}
		if len(rl.buckets) >= rl.maxEntries {
			// Defensa contra saturación de memoria: si todas siguen activas y agotadas, rechazar sin crecer ilimitadamente.
			return false, 1
		}
		rl.buckets[key] = &bucket{
			tokens:   rl.burst - 1,
			lastSeen: now,
		}
		return true, 0
	}

	elapsed := now.Sub(b.lastSeen).Seconds()
	if elapsed > 0 {
		b.tokens = math.Min(rl.burst, b.tokens+elapsed*rl.ratePerSec)
		b.lastSeen = now
	}

	if b.tokens >= 1 {
		b.tokens -= 1
		return true, 0
	}

	deficit := 1 - b.tokens
	waitSec := int(math.Ceil(deficit / rl.ratePerSec))
	if waitSec < 1 {
		waitSec = 1
	}
	return false, waitSec
}

func (rl *RateLimiter) evictExpiredLocked(now time.Time) {
	ttl := time.Duration(math.Ceil(rl.burst/rl.ratePerSec)) * time.Second
	if ttl < time.Minute {
		ttl = time.Minute
	}
	for k, b := range rl.buckets {
		if now.Sub(b.lastSeen) >= ttl {
			delete(rl.buckets, k)
		}
	}
}

func (rl *RateLimiter) evictOldestNonExhaustedLocked(now time.Time) {
	var (
		victimKey  string
		victimTime time.Time
		found      bool
	)
	for k, b := range rl.buckets {
		elapsed := now.Sub(b.lastSeen).Seconds()
		effective := b.tokens
		if elapsed > 0 {
			effective = math.Min(rl.burst, b.tokens+elapsed*rl.ratePerSec)
		}
		if effective < 1 {
			continue
		}
		if !found || b.lastSeen.Before(victimTime) {
			victimKey = k
			victimTime = b.lastSeen
			found = true
		}
	}
	if found {
		delete(rl.buckets, victimKey)
	}
}
