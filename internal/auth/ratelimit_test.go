package auth

import (
	"strconv"
	"sync"
	"testing"
	"time"
)

// clock is a stepped clock for deterministic rate-limit tests (no real sleeps).
type clock struct {
	mu sync.Mutex
	t  time.Time
}

func newClock() *clock { return &clock{t: time.Unix(1_700_000_000, 0)} }

func (c *clock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.t
}

func (c *clock) advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.t = c.t.Add(d)
}

// newTestLimiter builds a Limiter wired to clk with small, explicit tuning.
func newTestLimiter(clk *clock, cfg LimiterConfig) *Limiter {
	l := NewLimiter(cfg)
	l.now = clk.now
	return l
}

func TestLimiterAllowsBurstThenBlocks(t *testing.T) {
	clk := newClock()
	// Per-IP burst 3, refill one token / 5s. Global kept large so the per-IP
	// bucket is what trips.
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 3, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})

	for i := 0; i < 3; i++ {
		if ok, _ := l.Allow("1.2.3.4"); !ok {
			t.Fatalf("attempt %d: blocked, want allowed", i+1)
		}
	}
	ok, retry := l.Allow("1.2.3.4")
	if ok {
		t.Fatal("4th attempt allowed, want blocked")
	}
	if retry <= 0 {
		t.Fatalf("retryAfter = %v, want > 0", retry)
	}
}

func TestLimiterRefillsAfterWindow(t *testing.T) {
	clk := newClock()
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 2, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})

	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("ip"); !ok {
			t.Fatalf("attempt %d blocked", i+1)
		}
	}
	if ok, _ := l.Allow("ip"); ok {
		t.Fatal("3rd attempt allowed, want blocked")
	}

	// Not enough time for a refill yet.
	clk.advance(4 * time.Second)
	if ok, _ := l.Allow("ip"); ok {
		t.Fatal("allowed after 4s, want still blocked (refill is 5s)")
	}
	// One more second completes a refill.
	clk.advance(2 * time.Second)
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("blocked after refill window, want allowed")
	}
}

func TestLimiterDistinctKeysIndependent(t *testing.T) {
	clk := newClock()
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 2, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})

	// Exhaust key A.
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("A"); !ok {
			t.Fatalf("A attempt %d blocked", i+1)
		}
	}
	if ok, _ := l.Allow("A"); ok {
		t.Fatal("A over limit allowed")
	}
	// B has its own independent bucket.
	for i := 0; i < 2; i++ {
		if ok, _ := l.Allow("B"); !ok {
			t.Fatalf("B attempt %d blocked, want independent of A", i+1)
		}
	}
}

func TestLimiterGlobalCapTrips(t *testing.T) {
	clk := newClock()
	// Per-IP burst high so no single IP trips it; global burst 5. Many distinct
	// IPs each make one request; the global bucket must stop them after 5.
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 100, PerIPEverySeconds: 1,
		GlobalBurst: 5, GlobalEverySeconds: 60,
	})

	allowed := 0
	for i := 0; i < 20; i++ {
		key := "10.0.0." + string(rune('a'+i)) // 20 distinct keys
		if ok, _ := l.Allow(key); ok {
			allowed++
		}
	}
	if allowed != 5 {
		t.Fatalf("global allowed %d, want 5 (global burst cap)", allowed)
	}
}

func TestLimiterCancelsIPWhenGlobalBlocks(t *testing.T) {
	clk := newClock()
	// Global trips first (burst 1); per-IP burst is generous. After the global
	// block, the per-IP bucket must NOT have been drained, so once the global
	// bucket refills the same IP is allowed again.
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 10, PerIPEverySeconds: 1,
		GlobalBurst: 1, GlobalEverySeconds: 10,
	})

	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("first allow blocked")
	}
	// Global now empty: next call blocked.
	if ok, _ := l.Allow("ip"); ok {
		t.Fatal("second allow passed, want global-blocked")
	}
	// Refill the global bucket; the IP bucket should still have budget because
	// the blocked attempt's reservation was cancelled.
	clk.advance(10 * time.Second)
	if ok, _ := l.Allow("ip"); !ok {
		t.Fatal("blocked after global refill; per-IP token was wrongly consumed")
	}
}

func TestLimiterStaleEviction(t *testing.T) {
	clk := newClock()
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 2, PerIPEverySeconds: 5,
		GlobalBurst: 1000, GlobalEverySeconds: 1,
	})

	l.Allow("stale")
	if got := l.keyCount(); got != 1 {
		t.Fatalf("key count = %d, want 1", got)
	}

	// Advance past the TTL and the sweep interval, then touch a different key
	// to trigger the on-access sweep.
	clk.advance(keyTTL + sweepInterval + time.Second)
	l.Allow("fresh")

	if l.hasKey("stale") {
		t.Fatal("stale key not evicted")
	}
	if !l.hasKey("fresh") {
		t.Fatal("fresh key missing")
	}
}

func TestLimiterBoundsMapSize(t *testing.T) {
	clk := newClock()
	l := newTestLimiter(clk, LimiterConfig{
		PerIPBurst: 2, PerIPEverySeconds: 5,
		GlobalBurst: 1_000_000, GlobalEverySeconds: 1,
	})

	// Push well past maxKeys with distinct keys; the table must stay bounded.
	// Keep the clock still so the TTL sweep never runs and eviction-on-insert
	// is what enforces the bound.
	for i := 0; i < maxKeys+500; i++ {
		l.Allow(uniqueKey(i))
	}
	if got := l.keyCount(); got > maxKeys {
		t.Fatalf("key count = %d, want <= %d", got, maxKeys)
	}
}

func TestLimiterNilAllowsEverything(t *testing.T) {
	var l *Limiter
	for i := 0; i < 100; i++ {
		if ok, retry := l.Allow("whatever"); !ok || retry != 0 {
			t.Fatal("nil limiter should allow everything")
		}
	}
	if got := l.ClientIP("1.2.3.4:5678", "9.9.9.9"); got != "1.2.3.4" {
		t.Fatalf("nil ClientIP = %q, want 1.2.3.4 (XFF never trusted)", got)
	}
}

func TestClientIP(t *testing.T) {
	tests := []struct {
		name       string
		trustProxy bool
		remoteAddr string
		xff        string
		want       string
	}{
		{name: "host:port", remoteAddr: "203.0.113.5:44321", want: "203.0.113.5"},
		{name: "ipv6", remoteAddr: "[2001:db8::1]:443", want: "2001:db8::1"},
		{name: "no port", remoteAddr: "203.0.113.5", want: "203.0.113.5"},
		{name: "xff ignored by default", remoteAddr: "10.0.0.1:9000", xff: "1.1.1.1", want: "10.0.0.1"},
		{name: "xff used when trusted", trustProxy: true, remoteAddr: "10.0.0.1:9000", xff: "1.1.1.1, 2.2.2.2", want: "1.1.1.1"},
		{name: "trusted but empty xff", trustProxy: true, remoteAddr: "10.0.0.1:9000", xff: "", want: "10.0.0.1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			l := NewLimiter(LimiterConfig{TrustProxy: tt.trustProxy})
			if got := l.ClientIP(tt.remoteAddr, tt.xff); got != tt.want {
				t.Fatalf("ClientIP = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestLimiterDefaults(t *testing.T) {
	l := NewLimiter(LimiterConfig{})
	if l.perIPBurst != defaultPerIPBurst {
		t.Errorf("perIPBurst = %d, want %d", l.perIPBurst, defaultPerIPBurst)
	}
	if l.perIPLimit != everyOrDefault(0, defaultPerIPEverySeconds) {
		t.Errorf("perIPLimit = %v, want default", l.perIPLimit)
	}
}

// test helpers reaching into unexported state (same package).

func (l *Limiter) keyCount() int {
	l.mu.Lock()
	defer l.mu.Unlock()
	return len(l.keys)
}

func (l *Limiter) hasKey(k string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	_, ok := l.keys[k]
	return ok
}

func uniqueKey(i int) string {
	return "key-" + strconv.Itoa(i)
}
