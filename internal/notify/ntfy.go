// Package notify sends push notifications about float errors through an ntfy
// server (https://ntfy.sh or self-hosted).
package notify

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/brendanv/float/internal/config"
)

// DefaultServerURL is used when the config names no server.
const DefaultServerURL = "https://ntfy.sh"

// maxMessageBytes stays under ntfy's 4096-byte limit, above which it turns the
// message into an attachment.
const maxMessageBytes = 3500

var topicRE = regexp.MustCompile(`^[-_A-Za-z0-9]{1,64}$`)

// Message is one notification.
type Message struct {
	Title string
	Body  string
}

// ServerURL returns the ntfy server cfg publishes to.
func ServerURL(cfg config.NotificationsConfig) string {
	if cfg.ServerURL == "" {
		return DefaultServerURL
	}
	return cfg.ServerURL
}

// Validate reports whether cfg can be saved. An empty topic is valid: it turns
// notifications off.
func Validate(cfg config.NotificationsConfig) error {
	if cfg.Topic != "" && !topicRE.MatchString(cfg.Topic) {
		return errors.New("topic must be 1-64 letters, digits, hyphens or underscores")
	}
	if cfg.Priority < 0 || cfg.Priority > 5 {
		return errors.New("priority must be 1-5, or 0 for the default")
	}
	u, err := url.Parse(ServerURL(cfg))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return errors.New("server URL must be an http:// or https:// URL")
	}
	if u.User != nil || strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" {
		return errors.New("server URL must be only the server's address, without a topic, path or credentials")
	}
	if strings.ContainsAny(cfg.AccessToken, "\r\n") {
		return errors.New("access token must be a single line")
	}
	return nil
}

var httpClient = &http.Client{
	Timeout: 10 * time.Second,
	// Following a redirect (typically http to https) would turn the POST into
	// a GET that succeeds without publishing anything; report it instead.
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

// Send publishes msg to the configured topic.
func Send(ctx context.Context, cfg config.NotificationsConfig, msg Message) error {
	if cfg.Topic == "" {
		return errors.New("no ntfy topic configured")
	}
	// Publishing as JSON to the server root (rather than to /<topic> with
	// headers) keeps non-ASCII titles intact.
	payload, err := json.Marshal(struct {
		Topic    string   `json:"topic"`
		Title    string   `json:"title"`
		Message  string   `json:"message"`
		Priority int      `json:"priority,omitempty"`
		Tags     []string `json:"tags"`
	}{cfg.Topic, msg.Title, truncate(msg.Body, maxMessageBytes), cfg.Priority, []string{"float"}})
	if err != nil {
		return fmt.Errorf("ntfy: encode: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(ServerURL(cfg), "/")+"/", bytes.NewReader(payload))
	if err != nil {
		return fmt.Errorf("ntfy: %w", err)
	}
	req.Header.Set("Content-Type", "application/json")
	if cfg.AccessToken != "" {
		req.Header.Set("Authorization", "Bearer "+cfg.AccessToken)
	}
	resp, err := httpClient.Do(req)
	if err != nil {
		return fmt.Errorf("ntfy: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	switch {
	case resp.StatusCode >= 200 && resp.StatusCode < 300:
		return nil
	case resp.StatusCode >= 300 && resp.StatusCode < 400:
		return fmt.Errorf("ntfy: server redirects to %q; use that address as the server URL", resp.Header.Get("Location"))
	}
	var body struct {
		Error string `json:"error"`
	}
	if json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body) == nil && body.Error != "" {
		return fmt.Errorf("ntfy: %s: %s", resp.Status, body.Error)
	}
	return fmt.Errorf("ntfy: %s", resp.Status)
}

// truncate cuts s to at most limit bytes without splitting a character.
func truncate(s string, limit int) string {
	if len(s) <= limit {
		return s
	}
	const ellipsis = "…"
	return strings.ToValidUTF8(s[:limit-len(ellipsis)], "") + ellipsis
}
