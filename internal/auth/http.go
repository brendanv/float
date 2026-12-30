package auth

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// cookieMaxAge is one year; sessions are effectively permanent until the
// passphrase changes.
const cookieMaxAge = 365 * 24 * 60 * 60

// sessionCookie builds the session cookie. No Secure attribute: floatd serves
// plain h2c behind a trusted network.
func sessionCookie(token string, maxAge int) *http.Cookie {
	return &http.Cookie{
		Name:     CookieName,
		Value:    token,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		SameSite: http.SameSiteLaxMode,
	}
}

// StatusHandler serves GET /api/auth, reporting whether auth is enabled so
// clients know whether to show a login flow.
func (a *Auth) StatusHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		writeJSON(w, map[string]any{"enabled": a.Enabled()})
	})
}

// LoginHandler serves POST /api/login. On success it returns the session
// token and sets the session cookie; a wrong passphrase returns 401. When
// auth is disabled it returns an empty token.
//
// When auth is enabled, attempts are rate-limited per client IP (and globally)
// by lim before the passphrase is even checked, so the shared secret cannot be
// brute-forced at full speed. Budget is consumed on every attempt, with a
// generous per-IP burst so a few typos don't lock out a real user; over the
// limit returns 429 with a Retry-After header. A nil lim disables throttling.
func (a *Auth) LoginHandler(lim *Limiter) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		if a.Enabled() {
			key := lim.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
			if ok, retryAfter := lim.Allow(key); !ok {
				writeTooManyRequests(w, retryAfter)
				return
			}
		}
		var body struct {
			Passphrase string `json:"passphrase"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			http.Error(w, "invalid request body", http.StatusBadRequest)
			return
		}
		if !a.Enabled() {
			writeJSON(w, map[string]any{"token": ""})
			return
		}
		if !a.VerifyPassphrase(body.Passphrase) {
			http.Error(w, "incorrect passphrase", http.StatusUnauthorized)
			return
		}
		http.SetCookie(w, sessionCookie(a.Token(), cookieMaxAge))
		writeJSON(w, map[string]any{"token": a.Token()})
	})
}

// retryAfterSeconds rounds a retry hint up to whole seconds, never below 1.
func retryAfterSeconds(d time.Duration) int {
	s := int(math.Ceil(d.Seconds()))
	if s < 1 {
		s = 1
	}
	return s
}

// writeTooManyRequests responds 429 with a Retry-After header (seconds) and a
// small JSON body. It never echoes the attempted credential.
func writeTooManyRequests(w http.ResponseWriter, retryAfter time.Duration) {
	secs := retryAfterSeconds(retryAfter)
	w.Header().Set("Retry-After", strconv.Itoa(secs))
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusTooManyRequests)
	_ = json.NewEncoder(w).Encode(map[string]any{
		"error":       "too many attempts",
		"retry_after": secs,
	})
}

// LogoutHandler serves POST /api/logout, clearing the session cookie.
func (a *Auth) LogoutHandler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
			return
		}
		http.SetCookie(w, sessionCookie("", -1))
		w.WriteHeader(http.StatusNoContent)
	})
}

func writeJSON(w http.ResponseWriter, v any) {
	w.Header().Set("Content-Type", "application/json")
	_ = json.NewEncoder(w).Encode(v)
}

// LoginHTTP exchanges a passphrase for a session token via POST /api/login.
// baseURL is the server root, e.g. "http://localhost:8080".
func LoginHTTP(ctx context.Context, client *http.Client, baseURL, passphrase string) (string, error) {
	body, err := json.Marshal(map[string]string{"passphrase": passphrase})
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, baseURL+"/api/login", bytes.NewReader(body))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := client.Do(req)
	if err != nil {
		return "", err
	}
	defer func() { _ = resp.Body.Close() }()
	if resp.StatusCode == http.StatusUnauthorized {
		return "", fmt.Errorf("incorrect passphrase")
	}
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("login failed: %s", resp.Status)
	}
	var out struct {
		Token string `json:"token"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		return "", fmt.Errorf("login: decode response: %w", err)
	}
	return out.Token, nil
}

// RequireBearer wraps next so requests without a valid Authorization: Bearer
// credential (passphrase or session token) get 401 with a WWW-Authenticate
// challenge. The session cookie is deliberately not accepted: endpoints
// wrapped this way are for programmatic clients, and refusing ambient
// credentials keeps a browser page from driving them cross-site. When auth
// is disabled every request passes.
//
// A present-but-invalid bearer credential consumes rate-limit budget from lim
// (keyed by client IP); once exhausted the request gets 429 with a Retry-After
// header before any further credential compare. Requests with no bearer at all
// (ordinary pre-login traffic) do not consume budget. A valid credential
// always passes. A nil lim disables throttling.
func (a *Auth) RequireBearer(lim *Limiter, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if a.Enabled() {
			bearer, ok := strings.CutPrefix(r.Header.Get("Authorization"), "Bearer ")
			if !ok {
				unauthorizedBearer(w)
				return
			}
			if !a.VerifyCredential(bearer) {
				key := lim.ClientIP(r.RemoteAddr, r.Header.Get("X-Forwarded-For"))
				if allowed, retryAfter := lim.Allow(key); !allowed {
					writeTooManyRequests(w, retryAfter)
					return
				}
				unauthorizedBearer(w)
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func unauthorizedBearer(w http.ResponseWriter) {
	w.Header().Set("WWW-Authenticate", `Bearer realm="float"`)
	http.Error(w, "authentication required: send Authorization: Bearer <FLOAT_AUTH_PASSPHRASE>", http.StatusUnauthorized)
}
