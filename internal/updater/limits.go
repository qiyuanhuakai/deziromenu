package updater

import (
	"context"
	"fmt"
	"net/http"
	"strconv"
	"time"
)

// APIAccessError distinguishes a GitHub API cooldown from an access denial.
// A zero RetryAt means the server gave no indication of a rate limit.
type APIAccessError struct {
	StatusCode int
	RetryAt    time.Time
}

func (e *APIAccessError) Error() string {
	if e.RetryAt.IsZero() {
		return fmt.Sprintf("GitHub release API access denied (HTTP %d)", e.StatusCode)
	}
	return fmt.Sprintf("GitHub release API rate limit (HTTP %d)", e.StatusCode)
}

// Treat the two GitHub API endpoints as one quota. The stable web redirect
// and signed asset downloads remain available. No timer or polling is needed.
func (c *Client) apiCooldown(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	c.mu.Lock()
	saved := c.apiLimit
	c.mu.Unlock()
	if time.Now().Before(saved.RetryAt) {
		return &saved
	}
	return nil
}

// Manual checks bypass a previous limit for one request. Clear the
// shared cooldown only after a successful API reply, so cancellation or
// a broken connection cannot prematurely enable background retries.
func (c *Client) apiAccepted() {
	c.mu.Lock()
	c.apiLimit = APIAccessError{}
	c.mu.Unlock()
}

func (c *Client) apiDenied(resp *http.Response) error {
	now := time.Now()
	fail := APIAccessError{StatusCode: resp.StatusCode}
	h := resp.Header
	// A normal 403 can also carry the reset time of an unexhausted quota.
	// A Retry-After header can signal a secondary limit with quota remaining.
	remaining, after := h.Get("X-RateLimit-Remaining"), h.Get("Retry-After")
	reset := h.Get("X-RateLimit-Reset")
	exhausted := remaining == "0" || (remaining == "" && reset != "")
	if resp.StatusCode != http.StatusTooManyRequests && !exhausted && after == "" {
		return &fail
	}
	const maxWait = 24 * time.Hour
	if seconds, err := strconv.ParseInt(after, 10, 64); err == nil && seconds > 0 && seconds <= int64(maxWait/time.Second) {
		fail.RetryAt = now.Add(time.Duration(seconds) * time.Second)
	} else if date, err := http.ParseTime(after); err == nil && date.After(now) && date.Sub(now) <= maxWait {
		fail.RetryAt = date
	}
	if seconds, err := strconv.ParseInt(reset, 10, 64); err == nil && exhausted && seconds > now.Unix() && seconds <= now.Add(maxWait).Unix() {
		if t := time.Unix(seconds, 0); t.After(fail.RetryAt) {
			fail.RetryAt = t
		}
	}
	if fail.RetryAt.IsZero() {
		fail.RetryAt = now.Add(time.Minute)
	}
	c.mu.Lock()
	if fail.RetryAt.After(c.apiLimit.RetryAt) {
		c.apiLimit = fail
	} else {
		fail = c.apiLimit
	}
	c.mu.Unlock()
	return &fail
}
