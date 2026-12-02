package api

import (
	"fmt"
	"net/http"
	"strconv"
	"sync"
	"time"
)

// AI plans are paid model requests, so the server limits them for all
// clients together: at most MaxAIInFlight run at once, and at most a set
// number start per hour (DefaultAIPlansPerHour unless the operator sets
// another). Requests over either limit get 429 with Retry-After.
const (
	MaxAIInFlight         = 2
	DefaultAIPlansPerHour = 60
	MaxAIPlansPerHour     = 3600

	// maxAIBurst is how many plans may start back to back before the
	// hourly pace applies.
	maxAIBurst = 10
	// busyRetry is the wait suggested while MaxAIInFlight plans run.
	busyRetry = 5 * time.Second
)

// planLimiter is a token bucket shared by every client, plus a cap on the
// plans in flight.
type planLimiter struct {
	perHour  int
	now      func() time.Time
	inFlight chan struct{}

	mu       sync.Mutex
	tokens   float64
	burst    float64
	interval time.Duration // time to earn back one plan
	last     time.Time
}

func newPlanLimiter(perHour int, now func() time.Time) *planLimiter {
	if perHour <= 0 {
		perHour = DefaultAIPlansPerHour
	}
	perHour = min(perHour, MaxAIPlansPerHour)
	burst := float64(min(perHour, maxAIBurst))
	return &planLimiter{
		perHour:  perHour,
		now:      now,
		inFlight: make(chan struct{}, MaxAIInFlight),
		tokens:   burst,
		burst:    burst,
		interval: time.Hour / time.Duration(perHour),
		last:     now(),
	}
}

// limit says why a plan may not start now.
type limit int

const (
	limitNone limit = iota
	limitBusy       // MaxAIInFlight plans are running
	limitRate       // the hourly allowance is used up
)

// acquire reserves room for one plan. On success it returns a release
// function to call once the plan is done; otherwise it returns why the plan
// may not start and how long to wait before trying again. A plan turned
// away for being busy does not use up the hourly allowance.
func (l *planLimiter) acquire() (release func(), why limit, wait time.Duration) {
	select {
	case l.inFlight <- struct{}{}:
	default:
		return nil, limitBusy, busyRetry
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	now := l.now()
	if elapsed := now.Sub(l.last); elapsed > 0 {
		l.tokens = min(l.burst, l.tokens+float64(elapsed)/float64(l.interval))
		l.last = now
	}
	if l.tokens < 1 {
		<-l.inFlight
		return nil, limitRate, time.Duration((1 - l.tokens) * float64(l.interval))
	}
	l.tokens--
	var once sync.Once
	return func() { once.Do(func() { <-l.inFlight }) }, limitNone, 0
}

// writeLimited answers 429 with a Retry-After header in whole seconds.
func writeLimited(w http.ResponseWriter, wait time.Duration, code, msg string) {
	w.Header().Set("Retry-After", strconv.Itoa(retrySeconds(wait)))
	writeError(w, &apiError{status: http.StatusTooManyRequests, Code: code, Message: msg})
}

// retrySeconds rounds a wait up to whole seconds, at least one.
func retrySeconds(wait time.Duration) int {
	return max(1, int((wait+time.Second-1)/time.Second))
}

// waitText says how long a wait is, in seconds under a minute and in
// minutes (rounded up) after that.
func waitText(wait time.Duration) string {
	if secs := retrySeconds(wait); secs < 60 {
		return plural(secs, "second")
	}
	return plural(int((wait+time.Minute-1)/time.Minute), "minute")
}

func plural(n int, unit string) string {
	if n == 1 {
		return "1 " + unit
	}
	return fmt.Sprintf("%d %ss", n, unit)
}
