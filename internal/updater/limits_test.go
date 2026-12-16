package updater

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"testing/synctest"
	"time"
)

type releaseRoundTrip func(*http.Request) (*http.Response, error)

func (f releaseRoundTrip) RoundTrip(req *http.Request) (*http.Response, error) { return f(req) }

func TestReleaseRateLimit(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		hits := 0
		retry := time.Now().Add(90 * time.Second)
		hc := &http.Client{Transport: releaseRoundTrip(func(r *http.Request) (*http.Response, error) {
			hits++
			w := httptest.NewRecorder()
			if hits == 1 {
				w.Header().Set("X-RateLimit-Remaining", "0")
				w.Header().Set("X-RateLimit-Reset", strconv.FormatInt(retry.Unix(), 10))
				w.WriteHeader(403)
			} else {
				if hits != 2 || time.Now().Before(retry) {
					t.Fatal("API request escaped cooldown", hits)
				}
				json.NewEncoder(w).Encode([]GitHubRelease{previewRelease("0.2.0-rc.1")})
			}
			return w.Result(), nil
		})}
		c := New(Options{OS: "windows", Arch: "amd64", CurrentVersion: "0.2.0-beta.1", EndpointURL: "https://example.org/releases/latest", HTTPClient: hc})
		c.SetPreview(true)
		check := func() {
			t.Helper()
			info, ok, err := c.Check(t.Context(), "")
			var limit *APIAccessError
			if info != nil || ok || !errors.As(err, &limit) || !limit.RetryAt.Equal(retry) || hits != 1 || strings.Contains(err.Error(), strconv.FormatInt(retry.Unix(), 10)) {
				t.Fatal(info, ok, err, hits)
			}
			limit.RetryAt = time.Time{} // a caller cannot clear the client's cooldown
		}
		check()
		time.Sleep(89 * time.Second)
		check()
		if _, err := c.fetchAPIRelease(t.Context(), false); err == nil || hits != 1 {
			t.Fatal("enrichment requested", err, hits)
		}
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		if _, _, err := c.Check(ctx, ""); !errors.Is(err, context.Canceled) {
			t.Fatal(err)
		}
		time.Sleep(time.Second)
		if info, ok, err := c.Check(t.Context(), ""); err != nil || !ok || info == nil || info.Version != "0.2.0-rc.1" || hits != 2 {
			t.Fatal(info, ok, err, hits)
		}
	})
}

func TestReleaseRetryHeaders(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reset := strconv.FormatInt(time.Now().Add(30*time.Minute).Unix(), 10)
		date := time.Now().Add(4 * time.Minute).UTC().Format(http.TimeFormat)
		for _, tt := range []struct {
			status                  int
			retry, remaining, reset string
			want                    time.Duration
		}{
			{429, "5", "", "", 5 * time.Second},
			{403, date, "7", reset, 4 * time.Minute},
			{403, "", "7", reset, 0},
			{403, "", "0", reset, 30 * time.Minute},
			{403, "6", "0", reset, 30 * time.Minute},
			{403, "3600", "0", reset, time.Hour},
			{429, "9223372036854775807", "", "", time.Minute},
			{429, "", "0", "1", time.Minute},
			{403, "", "", "", 0},
		} {
			resp := &http.Response{StatusCode: tt.status, Header: http.Header{}}
			resp.Header.Set("Retry-After", tt.retry)
			resp.Header.Set("X-RateLimit-Remaining", tt.remaining)
			resp.Header.Set("X-RateLimit-Reset", tt.reset)
			c := New(Options{})
			var e *APIAccessError
			err := c.apiDenied(resp)
			if !errors.As(err, &e) || e.StatusCode != tt.status || (tt.want == 0) != e.RetryAt.IsZero() || (tt.want > 0 && time.Until(e.RetryAt) != tt.want) {
				t.Fatal(tt, err)
			}
			if (c.apiCooldown(t.Context()) == nil) != (tt.want == 0) {
				t.Fatal(tt, "unexpected cache")
			}
		}
	})
}
