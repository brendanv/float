package auth

import (
	"net"
	"strings"
	"sync"
	"time"

	"golang.org/x/time/rate"
)

// Rate-limit defaults. These gate authentication attempts so the shared
// passphrase cannot be brute-forced at full speed. They are deliberately
// generous for the per-IP case (a human fumbling the passphrase should not be
// locked out) and tighter in aggregate via the global bucket, which is what
// actually protects a deployment behind a reverse proxy where every request
// shares the proxy's IP.
const (
	defaultPerIPBurst         = 5 // tokens available to one IP in a burst
	defaultPerIPEverySeconds  = 3 // one token refilled every 3s per IP
	defaultGlobalBurst        = 20
	defaultGlobalEverySeconds = 1 // one token refilled every 1s globally

	// maxKeys bounds the per-IP table so a flood of distinct source IPs (an
	// attacker rotating addresses) can't grow it without limit.
	maxKeys = 4096
	// keyTTL is how long an idle per-IP entry is kept before eviction.
	keyTTL = 10 * time.Minute
	// sweepInterval throttles the on-access TTL sweep so we don't walk the
	// whole table on every request.
	sweepInterval = time.Minute
)

// LimiterConfig tunes a Limiter. A zero field takes the corresponding default.
type LimiterConfig struct {
	PerIPBurst         int
	PerIPEverySeconds  int
	GlobalBurst        int
	GlobalEverySeconds int
	// TrustProxy, when true, lets ClientIP read the left-most X-Forwarded-For
	// entry. Off by default because XFF is client-spoofable and would let an
	// attacker trivially evade per-IP limiting.
	TrustProxy bool
}

func everyOrDefault(seconds, def int) rate.Limit {
	if seconds <= 0 {
		seconds = def
	}
	return rate.Every(time.Duration(seconds) * time.Second)
}

func burstOrDefault(burst, def int) int {
	if burst <= 0 {
		return def
	}
	return burst
}

type ipEntry struct {
	lim      *rate.Limiter
	lastSeen time.Time
}

// Limiter is a client-IP-keyed token-bucket rate limiter with an additional
// global bucket. A request is allowed only when both the per-IP bucket and the
// global bucket have budget. The zero value is not usable; call NewLimiter. A
// nil *Limiter is usable and allows everything (handy for tests and for the
// auth-disabled path).
type Limiter struct {
	mu        sync.Mutex
	keys      map[string]*ipEntry
	lastSweep time.Time

	global     *rate.Limiter
	perIPLimit rate.Limit
	perIPBurst int
	trustProxy bool

	now func() time.Time // injectable clock; defaults to time.Now
}

// NewLimiter builds a Limiter from cfg, filling zero fields with defaults.
func NewLimiter(cfg LimiterConfig) *Limiter {
	return &Limiter{
		keys:       make(map[string]*ipEntry),
		global:     rate.NewLimiter(everyOrDefault(cfg.GlobalEverySeconds, defaultGlobalEverySeconds), burstOrDefault(cfg.GlobalBurst, defaultGlobalBurst)),
		perIPLimit: everyOrDefault(cfg.PerIPEverySeconds, defaultPerIPEverySeconds),
		perIPBurst: burstOrDefault(cfg.PerIPBurst, defaultPerIPBurst),
		trustProxy: cfg.TrustProxy,
		now:        time.Now,
	}
}

// ClientIP derives the limiter key from a request's remote address and
// X-Forwarded-For header. It returns the host portion of remoteAddr by
// default; only when the Limiter trusts the proxy does it fall back to the
// left-most XFF entry. A nil Limiter never trusts XFF.
func (l *Limiter) ClientIP(remoteAddr, xff string) string {
	if l != nil && l.trustProxy && xff != "" {
		first := xff
		if i := strings.IndexByte(first, ','); i >= 0 {
			first = first[:i]
		}
		if first = strings.TrimSpace(first); first != "" {
			return first
		}
	}
	host, _, err := net.SplitHostPort(remoteAddr)
	if err != nil {
		// No port (or malformed); use the string as-is.
		return remoteAddr
	}
	return host
}

// Allow consumes one token from both the per-IP bucket for key and the global
// bucket. It returns ok=true only if both had budget; otherwise ok=false and
// retryAfter is a hint for how long to wait. A nil Limiter always allows.
func (l *Limiter) Allow(key string) (ok bool, retryAfter time.Duration) {
	if l == nil {
		return true, 0
	}
	now := l.now()

	l.mu.Lock()
	defer l.mu.Unlock()

	l.sweepLocked(now)

	e := l.keys[key]
	if e == nil {
		if len(l.keys) >= maxKeys {
			// Table full even after the sweep: drop the least-recently-seen
			// entry to make room rather than grow without bound.
			l.evictOldestLocked()
		}
		e = &ipEntry{lim: rate.NewLimiter(l.perIPLimit, l.perIPBurst)}
		l.keys[key] = e
	}
	e.lastSeen = now

	// Reserve on both buckets so that if either lacks budget we can cancel the
	// other and not consume it. ReserveN(now, 1) always returns OK for burst
	// >= 1; the delay is what tells us whether a token is available now.
	rIP := e.lim.ReserveN(now, 1)
	rGlobal := l.global.ReserveN(now, 1)
	ipDelay := rIP.DelayFrom(now)
	globalDelay := rGlobal.DelayFrom(now)

	if ipDelay == 0 && globalDelay == 0 {
		return true, 0
	}

	// Blocked by at least one bucket: cancel both reservations so neither
	// consumes a token, and report the longer wait.
	rIP.CancelAt(now)
	rGlobal.CancelAt(now)
	retryAfter = ipDelay
	if globalDelay > retryAfter {
		retryAfter = globalDelay
	}
	return false, retryAfter
}

// sweepLocked evicts entries not seen within keyTTL, at most once per
// sweepInterval. Caller holds l.mu.
func (l *Limiter) sweepLocked(now time.Time) {
	if now.Sub(l.lastSweep) < sweepInterval {
		return
	}
	l.lastSweep = now
	for k, e := range l.keys {
		if now.Sub(e.lastSeen) >= keyTTL {
			delete(l.keys, k)
		}
	}
}

// evictOldestLocked removes the least-recently-seen entry. Caller holds l.mu.
func (l *Limiter) evictOldestLocked() {
	var oldestKey string
	var oldestSeen time.Time
	first := true
	for k, e := range l.keys {
		if first || e.lastSeen.Before(oldestSeen) {
			oldestKey, oldestSeen, first = k, e.lastSeen, false
		}
	}
	if !first {
		delete(l.keys, oldestKey)
	}
}
