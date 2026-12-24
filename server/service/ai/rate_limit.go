package ai

import (
	"context"
	"sync"
	"time"
)

type toolRateLimiter struct {
	mu          sync.Mutex
	minInterval time.Duration
	last        map[string]time.Time
}

func newToolRateLimiter(minInterval time.Duration) *toolRateLimiter {
	return &toolRateLimiter{
		minInterval: minInterval,
		last:        make(map[string]time.Time),
	}
}

func (l *toolRateLimiter) Allow(tool string) bool {
	return l.acquire(tool) == 0
}

// acquire claims a slot or returns the time until the next one opens.
func (l *toolRateLimiter) acquire(tool string) time.Duration {
	l.mu.Lock()
	defer l.mu.Unlock()

	now := time.Now()
	if previous, ok := l.last[tool]; ok {
		if remaining := l.minInterval - now.Sub(previous); remaining > 0 {
			return remaining
		}
	}

	l.last[tool] = now
	return 0
}

func (l *toolRateLimiter) wait(ctx context.Context, tool string) error {
	for ctx.Err() == nil {
		delay := l.acquire(tool)
		if delay == 0 {
			return nil
		}
		select {
		case <-ctx.Done():
		case <-time.After(delay):
		}
	}
	return ctx.Err()
}
