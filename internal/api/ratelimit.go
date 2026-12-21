package api

import (
	"context"
	"time"

	"golang.org/x/time/rate"
)

// MinRequestInterval is 4chan's documented API limit: no more than one
// request per second per IP, ideally even for distinct endpoints.
const MinRequestInterval = time.Second

// RateLimiter gates every request that leaves for a.4cdn.org.
type RateLimiter interface {
	// Wait blocks until a request may be sent or ctx is done.
	Wait(ctx context.Context) error
}

// tokenBucketLimiter wraps x/time/rate with a burst of exactly one token, so
// two requests can never be fired in parallel: after an immediate first
// request, every further request waits for a full interval.
type tokenBucketLimiter struct {
	limiter *rate.Limiter
}

// NewRateLimiter returns a limiter that allows one immediate request and
// then one request per interval. A non-positive interval falls back to
// MinRequestInterval (one second), so production code can never accidentally
// disable the 4chan rate limit.
func NewRateLimiter(interval time.Duration) RateLimiter {
	if interval <= 0 {
		interval = MinRequestInterval
	}
	return &tokenBucketLimiter{limiter: rate.NewLimiter(rate.Every(interval), 1)}
}

// Wait implements RateLimiter.
func (l *tokenBucketLimiter) Wait(ctx context.Context) error {
	return l.limiter.Wait(ctx)
}
