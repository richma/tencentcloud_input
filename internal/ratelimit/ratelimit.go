package ratelimit

import (
	"context"
	"math/rand"
	"sync"
	"time"
)

// Bucket implements a leak-free, context-aware smooth token bucket rate limiter.
type Bucket struct {
	tokens chan struct{}
	stop   chan struct{}
	once   sync.Once
}

// New creates a smooth rate limiter allowing at most qps operations per second.
// Returns nil when qps <= 0 (limiting disabled).
func New(qps int) *Bucket {
	if qps <= 0 {
		return nil
	}
	interval := time.Second / time.Duration(qps)
	if interval < time.Millisecond {
		interval = time.Millisecond
	}
	burst := qps
	if burst > 5 {
		burst = 5
	}
	b := &Bucket{
		tokens: make(chan struct{}, burst),
		stop:   make(chan struct{}),
	}
	for i := 0; i < burst; i++ {
		b.tokens <- struct{}{}
	}
	go func() {
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-b.stop:
				return
			case <-ticker.C:
				select {
				case b.tokens <- struct{}{}:
				default:
				}
			}
		}
	}()
	return b
}

// Wait blocks until one token is available or ctx/bucket is closed.
func (b *Bucket) Wait(ctx context.Context) error {
	if b == nil {
		return nil
	}
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-b.stop:
		return context.Canceled
	case <-b.tokens:
		return nil
	}
}

// Close terminates the background refill goroutine.
func (b *Bucket) Close() {
	if b == nil {
		return
	}
	b.once.Do(func() {
		close(b.stop)
	})
}

// SleepBackoff sleeps with bounded exponential backoff + jitter, honoring ctx cancellation.
func SleepBackoff(ctx context.Context, attempt int) error {
	if attempt <= 0 {
		return nil
	}
	base := 250 * time.Millisecond << uint(attempt-1)
	if base > 3*time.Second {
		base = 3 * time.Second
	}
	jitter := time.Duration(rand.Intn(200)) * time.Millisecond
	t := time.NewTimer(base + jitter)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
