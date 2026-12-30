package auth

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"
	"time"

	"connectrpc.com/connect"
)

// These are internal (package auth) tests so they can inject a stepped clock
// into the shared Limiter and avoid real sleeps.

func postLogin(t *testing.T, h http.Handler, remoteAddr, body string) *httptest.ResponseRecorder {
	t.Helper()
	req := httptest.NewRequest(http.MethodPost, "/api/login", strings.NewReader(body))
	req.RemoteAddr = remoteAddr
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestLoginHandlerRateLimit(t *testing.T) {
	clk := newClock()
	// Per-IP burst 3; global large so the per-IP bucket is what trips.
	lim := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 3, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})
	a := New("secret")
	h := a.LoginHandler(lim)

	const addr = "198.51.100.7:5000"

	// First three attempts (wrong passphrase) are let through to the verify
	// step and return 401.
	for i := 0; i < 3; i++ {
		rec := postLogin(t, h, addr, `{"passphrase":"wrong"}`)
		if rec.Code != http.StatusUnauthorized {
			t.Fatalf("attempt %d: status = %d, want 401", i+1, rec.Code)
		}
	}

	// Fourth attempt is throttled before verifying: 429 with Retry-After.
	rec := postLogin(t, h, addr, `{"passphrase":"wrong"}`)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("4th attempt status = %d, want 429", rec.Code)
	}
	ra := rec.Header().Get("Retry-After")
	if n, err := strconv.Atoi(ra); err != nil || n < 1 {
		t.Fatalf("Retry-After = %q, want positive integer seconds", ra)
	}
	if body := rec.Body.String(); strings.Contains(body, "wrong") || strings.Contains(body, "secret") {
		t.Fatalf("429 body leaked credential material: %q", body)
	}

	// After the refill window the same IP can try again (and succeed with the
	// correct passphrase).
	clk.advance(5 * time.Second)
	ok := postLogin(t, h, addr, `{"passphrase":"secret"}`)
	if ok.Code != http.StatusOK {
		t.Fatalf("after refill: status = %d, want 200", ok.Code)
	}
}

func TestLoginHandlerSuccessNotStarvedByFewFailures(t *testing.T) {
	clk := newClock()
	lim := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 5, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})
	a := New("secret")
	h := a.LoginHandler(lim)
	const addr = "198.51.100.8:5000"

	// Two typos then the real passphrase: under the burst, so success is not
	// starved.
	for i := 0; i < 2; i++ {
		if rec := postLogin(t, h, addr, `{"passphrase":"nope"}`); rec.Code != http.StatusUnauthorized {
			t.Fatalf("typo %d status = %d, want 401", i+1, rec.Code)
		}
	}
	if rec := postLogin(t, h, addr, `{"passphrase":"secret"}`); rec.Code != http.StatusOK {
		t.Fatalf("success after typos: status = %d, want 200", rec.Code)
	}
}

func TestLoginHandlerDisabledAuthNotRateLimited(t *testing.T) {
	clk := newClock()
	lim := newTestLimiter(clk, LimiterConfig{PerIPBurst: 1, PerIPEverySeconds: 60, GlobalBurst: 1, GlobalEverySeconds: 60})
	a := New("") // disabled
	h := a.LoginHandler(lim)
	// Many attempts from one IP: all pass with 200 and empty token because the
	// limiter is never consulted when auth is disabled.
	for i := 0; i < 10; i++ {
		rec := postLogin(t, h, "203.0.113.9:1", `{"passphrase":""}`)
		if rec.Code != http.StatusOK {
			t.Fatalf("disabled-auth attempt %d status = %d, want 200", i+1, rec.Code)
		}
	}
}

func TestInterceptorConsumesOnInvalidBearer(t *testing.T) {
	clk := newClock()
	lim := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 3, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})
	si := &serverInterceptor{a: New("secret"), lim: lim}
	const peer = "198.51.100.10:40000"

	invalid := http.Header{"Authorization": {"Bearer nope"}}

	// First three invalid attempts are plain unauthenticated.
	for i := 0; i < 3; i++ {
		if code := connect.CodeOf(si.check(invalid, peer)); code != connect.CodeUnauthenticated {
			t.Fatalf("attempt %d code = %v, want Unauthenticated", i+1, code)
		}
	}
	// Fourth trips the limiter.
	if code := connect.CodeOf(si.check(invalid, peer)); code != connect.CodeResourceExhausted {
		t.Fatalf("4th attempt code = %v, want ResourceExhausted", code)
	}
}

func TestInterceptorNoCredentialNeverConsumes(t *testing.T) {
	clk := newClock()
	// Tiny budget: burst 1. If no-credential requests consumed, the first
	// invalid bearer afterward would already be throttled.
	lim := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 1, PerIPEverySeconds: 60,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})
	si := &serverInterceptor{a: New("secret"), lim: lim}
	const peer = "198.51.100.11:40000"

	// Many requests with no credential at all.
	for i := 0; i < 50; i++ {
		if code := connect.CodeOf(si.check(http.Header{}, peer)); code != connect.CodeUnauthenticated {
			t.Fatalf("no-cred attempt %d code = %v, want Unauthenticated", i+1, code)
		}
	}
	// The per-IP bucket still has its one token: a single invalid bearer is
	// unauthenticated (consumes the token), and the next one is throttled.
	if code := connect.CodeOf(si.check(http.Header{"Authorization": {"Bearer x"}}, peer)); code != connect.CodeUnauthenticated {
		t.Fatalf("first invalid bearer code = %v, want Unauthenticated (budget intact)", code)
	}
	if code := connect.CodeOf(si.check(http.Header{"Authorization": {"Bearer x"}}, peer)); code != connect.CodeResourceExhausted {
		t.Fatalf("second invalid bearer code = %v, want ResourceExhausted", code)
	}
}

func TestInterceptorValidCredentialPasses(t *testing.T) {
	clk := newClock()
	// Budget exhausted by prior invalid attempts must not block a valid one.
	lim := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 1, PerIPEverySeconds: 600,
		GlobalBurst: 1, GlobalEverySeconds: 600,
	})
	a := New("secret")
	si := &serverInterceptor{a: a, lim: lim}
	const peer = "198.51.100.12:40000"

	// Drain the budget with invalid attempts.
	_ = si.check(http.Header{"Authorization": {"Bearer nope"}}, peer)
	_ = si.check(http.Header{"Authorization": {"Bearer nope"}}, peer)

	// A valid passphrase still passes.
	if err := si.check(http.Header{"Authorization": {"Bearer secret"}}, peer); err != nil {
		t.Fatalf("valid bearer rejected: %v", err)
	}
	// A valid session token (even via cookie) still passes.
	cookie := http.Header{"Cookie": {CookieName + "=" + a.Token()}}
	if err := si.check(cookie, peer); err != nil {
		t.Fatalf("valid cookie rejected: %v", err)
	}
}
