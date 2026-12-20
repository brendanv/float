package middleware

import "net/http"

// SecurityHeaders wraps next so every response carries the headers that stop
// a browser from reinterpreting or embedding what floatd serves:
//
//   - X-Content-Type-Options: nosniff: a response is only ever treated as the
//     type floatd declared (never sniffed into HTML or script).
//   - X-Frame-Options: DENY: the UI and API can't be framed (the CSP's
//     frame-ancestors says the same for browsers that read it).
//   - Referrer-Policy: same-origin: no URL (hash routes carry account names
//     and document IDs) is sent to other sites.
//
// It only sets headers before calling next and doesn't wrap the
// ResponseWriter, so streaming, trailers and h2c keep working.
func SecurityHeaders(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h := w.Header()
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("X-Frame-Options", "DENY")
		h.Set("Referrer-Policy", "same-origin")
		next.ServeHTTP(w, r)
	})
}
