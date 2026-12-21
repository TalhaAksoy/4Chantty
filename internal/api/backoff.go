package api

import (
	"errors"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// defaultRateLimitBackoff is used when a 429 response has no usable
// Retry-After header. It also matches the one-request-per-second API rule.
const defaultRateLimitBackoff = time.Second

// RateLimitError is returned when 4chan answers 429 Too Many Requests. It
// wraps ErrRateLimited so calls using errors.Is(err, ErrRateLimited) keep
// working, while carrying the parsed Retry-After delay for the UI.
type RateLimitError struct {
	// RetryAfter is how long the client must wait before another request to
	// a.4cdn.org. The provider also enforces this deadline internally, so
	// subsequent requests cannot bypass it.
	RetryAfter time.Duration
}

// Error implements error.
func (e *RateLimitError) Error() string {
	if e.RetryAfter > 0 {
		return fmt.Sprintf("rate limited by 4chan (429) — retry in %s", FormatRetryAfter(e.RetryAfter))
	}
	return "rate limited by 4chan (429)"
}

// Unwrap allows errors.Is(err, ErrRateLimited).
func (e *RateLimitError) Unwrap() error { return ErrRateLimited }

// FormatRetryAfter renders a delay as whole seconds, rounding up and never
// returning less than one second ("5s").
func FormatRetryAfter(d time.Duration) string {
	secs := int(math.Ceil(d.Seconds()))
	if secs < 1 {
		secs = 1
	}
	return fmt.Sprintf("%ds", secs)
}

// parseRetryAfter implements RFC 9110 Retry-After parsing for both forms:
// delay-seconds ("120") and an HTTP-date ("Wed, 21 Oct 2015 07:28:00 GMT").
// now is used to turn an HTTP-date into a relative delay.
func parseRetryAfter(value string, now time.Time) (time.Duration, bool) {
	v := strings.TrimSpace(value)
	if v == "" {
		return 0, false
	}
	if secs, err := strconv.Atoi(v); err == nil {
		if secs < 0 {
			secs = 0
		}
		return time.Duration(secs) * time.Second, true
	}
	if t, err := http.ParseTime(v); err == nil {
		d := t.Sub(now)
		if d < 0 {
			d = 0
		}
		return d, true
	}
	return 0, false
}

// AsRateLimitError extracts a *RateLimitError from err, if present.
func AsRateLimitError(err error) (*RateLimitError, bool) {
	var rl *RateLimitError
	if errors.As(err, &rl) {
		return rl, true
	}
	return nil, false
}
