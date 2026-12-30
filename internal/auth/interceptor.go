package auth

import (
	"context"
	"errors"
	"net/http"
	"strings"
	"sync"

	"connectrpc.com/connect"
)

var errUnauthenticated = connect.NewError(
	connect.CodeUnauthenticated,
	errors.New("authentication required: provide an Authorization: Bearer credential or log in at /api/login"),
)

var errRateLimited = connect.NewError(
	connect.CodeResourceExhausted,
	errors.New("too many authentication attempts; slow down and try again"),
)

// NewServerInterceptor returns a ConnectRPC interceptor that rejects requests
// lacking a valid credential with CodeUnauthenticated. It accepts an
// Authorization: Bearer header (passphrase or session token) or a
// float_session cookie. When auth is disabled it passes everything through.
//
// lim rate-limits brute-force attempts: a present-but-invalid bearer
// credential consumes budget keyed by the peer IP, and once exhausted the RPC
// is rejected with CodeResourceExhausted before any further compare. Requests
// with no bearer credential do not consume budget, and a valid credential
// always passes. A nil lim disables throttling.
func NewServerInterceptor(a *Auth, lim *Limiter) connect.Interceptor {
	return &serverInterceptor{a: a, lim: lim}
}

type serverInterceptor struct {
	a   *Auth
	lim *Limiter
}

// check returns the error to reject the request with, or nil to allow it.
// peerAddr is the RPC peer address (host:port), used as the rate-limit key.
func (si *serverInterceptor) check(h http.Header, peerAddr string) error {
	if !si.a.Enabled() {
		return nil
	}
	bearer, hasBearer := strings.CutPrefix(h.Get("Authorization"), "Bearer ")
	if hasBearer && si.a.VerifyCredential(bearer) {
		return nil
	}
	// Reuse net/http cookie parsing for the Cookie header.
	if c, err := (&http.Request{Header: h}).Cookie(CookieName); err == nil {
		if si.a.VerifyToken(c.Value) {
			return nil
		}
	}
	// A present-but-invalid bearer is a brute-force attempt: consume budget.
	// Requests with no bearer at all (ordinary pre-login traffic) do not.
	if hasBearer {
		key := si.lim.ClientIP(peerAddr, h.Get("X-Forwarded-For"))
		if ok, _ := si.lim.Allow(key); !ok {
			return errRateLimited
		}
	}
	return errUnauthenticated
}

func (si *serverInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		if err := si.check(req.Header(), req.Peer().Addr); err != nil {
			return nil, err
		}
		return next(ctx, req)
	}
}

func (si *serverInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return func(ctx context.Context, conn connect.StreamingHandlerConn) error {
		if err := si.check(conn.RequestHeader(), conn.Peer().Addr); err != nil {
			return err
		}
		return next(ctx, conn)
	}
}

func (si *serverInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return next
}

// TokenSource holds a bearer credential that can be set after the client is
// constructed (e.g. once the user has entered the passphrase). Safe for
// concurrent use.
type TokenSource struct {
	mu    sync.Mutex
	token string
}

// NewTokenSource returns a TokenSource seeded with token (may be empty).
func NewTokenSource(token string) *TokenSource {
	return &TokenSource{token: token}
}

// Set replaces the credential.
func (ts *TokenSource) Set(token string) {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	ts.token = token
}

// Get returns the current credential, or "" if none is set.
func (ts *TokenSource) Get() string {
	ts.mu.Lock()
	defer ts.mu.Unlock()
	return ts.token
}

// NewClientInterceptor returns a ConnectRPC interceptor that attaches the
// TokenSource's credential as an Authorization: Bearer header on every
// request. Requests are sent without the header while the source is empty.
func NewClientInterceptor(src *TokenSource) connect.Interceptor {
	return &clientInterceptor{src: src}
}

type clientInterceptor struct {
	src *TokenSource
}

func (ci *clientInterceptor) setHeader(h http.Header) {
	if token := ci.src.Get(); token != "" {
		h.Set("Authorization", "Bearer "+token)
	}
}

func (ci *clientInterceptor) WrapUnary(next connect.UnaryFunc) connect.UnaryFunc {
	return func(ctx context.Context, req connect.AnyRequest) (connect.AnyResponse, error) {
		ci.setHeader(req.Header())
		return next(ctx, req)
	}
}

func (ci *clientInterceptor) WrapStreamingClient(next connect.StreamingClientFunc) connect.StreamingClientFunc {
	return func(ctx context.Context, spec connect.Spec) connect.StreamingClientConn {
		conn := next(ctx, spec)
		ci.setHeader(conn.RequestHeader())
		return conn
	}
}

func (ci *clientInterceptor) WrapStreamingHandler(next connect.StreamingHandlerFunc) connect.StreamingHandlerFunc {
	return next
}
