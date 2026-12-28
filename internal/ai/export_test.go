package ai

import "time"

// WithRetryDelay shortens the wait before a retry so tests stay fast.
func WithRetryDelay(d time.Duration) Option {
	return func(c *Client) { c.retryDelay = d }
}

var ParseRetryAfter = parseRetryAfter
