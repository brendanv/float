package notify

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/logstream"
	"github.com/brendanv/float/internal/slogctx"
)

const (
	// batchWindow groups errors that belong to one failure (a Stripe outage
	// logs one per account plus a summary) into one notification.
	batchWindow = 5 * time.Second
	// cooldown is how long an already-notified error stays quiet, so a job
	// that retries every hour doesn't notify every hour.
	cooldown = 24 * time.Hour
	// maxDetailBytes caps one error's text so several fit in a notification.
	maxDetailBytes = 600
)

// Notifier turns error log entries into notifications.
type Notifier struct {
	cfg      func() config.NotificationsConfig
	window   time.Duration
	cooldown time.Duration
	sent     map[string]time.Time // error key -> last notified; sendLoop only
}

// New returns a Notifier that reads its settings from cfg for every entry, so
// changes apply without a restart.
func New(cfg func() config.NotificationsConfig) *Notifier {
	return &Notifier{cfg: cfg, window: batchWindow, cooldown: cooldown, sent: make(map[string]time.Time)}
}

// Run sends notifications for entries until ctx is cancelled. Errors still
// waiting to be sent then are dropped: most are caused by the shutdown.
func (n *Notifier) Run(ctx context.Context, entries <-chan logstream.Entry) {
	// Filtering is separate from sending so that a slow ntfy server doesn't
	// back up the log subscription, which drops entries when full.
	selected := make(chan logstream.Entry, 64)
	go n.sendLoop(ctx, selected)
	for {
		select {
		case <-ctx.Done():
			return
		case e := <-entries:
			cfg := n.cfg()
			if cfg.Topic == "" || !shouldNotify(e, cfg.IncludeRequestErrors) {
				continue
			}
			select {
			case selected <- e:
			default:
			}
		}
	}
}

func (n *Notifier) sendLoop(ctx context.Context, selected <-chan logstream.Entry) {
	for {
		var batch []logstream.Entry
		select {
		case <-ctx.Done():
			return
		case e := <-selected:
			batch = append(batch, e)
		}
		timer := time.NewTimer(n.window)
	collect:
		for {
			select {
			case <-ctx.Done():
				timer.Stop()
				return
			case e := <-selected:
				batch = append(batch, e)
			case <-timer.C:
				break collect
			}
		}
		n.notify(ctx, batch)
	}
}

// notify sends one notification for the errors in batch that are not in their
// cooldown.
func (n *Notifier) notify(ctx context.Context, batch []logstream.Entry) {
	now := time.Now()
	for key, at := range n.sent {
		if now.Sub(at) >= n.cooldown {
			delete(n.sent, key)
		}
	}
	var fresh []logstream.Entry
	keys := make(map[string]bool)
	for _, e := range batch {
		key := entryKey(e)
		if _, recent := n.sent[key]; recent || keys[key] {
			continue
		}
		keys[key] = true
		fresh = append(fresh, e)
	}
	cfg := n.cfg()
	if len(fresh) == 0 || cfg.Topic == "" {
		return
	}
	if err := Send(ctx, cfg, buildMessage(fresh, cfg.IncludeDetails)); err != nil {
		// Warn, not Error: an Error here would itself be notified. The keys
		// stay unrecorded, so the next occurrence tries again.
		slog.Warn("notify: send failed", "error", err)
		return
	}
	for key := range keys {
		n.sent[key] = now
	}
}

// serverFaultCodes are the RPC codes that mean float failed. The rest (bad
// input, not logged in, client went away) are the caller's doing, and anyone
// who can reach the server can trigger them.
var serverFaultCodes = map[string]bool{
	"unknown":            true,
	"deadline_exceeded":  true,
	"resource_exhausted": true,
	"internal":           true,
	"unavailable":        true,
	"data_loss":          true,
}

func shouldNotify(e logstream.Entry, includeRequestErrors bool) bool {
	if e.Level < slog.LevelError {
		return false
	}
	if e.Attrs[slogctx.UnattendedKey] == "true" {
		return true
	}
	if !includeRequestErrors || strings.Contains(e.Attrs["error"], context.Canceled.Error()) {
		return false
	}
	// A failed unary request logs its cause and then "request failed" with the
	// same error; keep the latter, which has the code. Streaming requests have
	// no request logger, so only the cause is logged.
	if e.Attrs["request_id"] == "" {
		return true
	}
	return e.Message == "request failed" && serverFaultCodes[e.Attrs["code"]]
}

// entryKey identifies an error for the cooldown. The error text of unattended
// work is left out because it can differ on every retry (Stripe puts a request
// ID in it).
func entryKey(e logstream.Entry) string {
	parts := []string{e.Message, e.Attrs["account"], e.Attrs["procedure"]}
	if e.Attrs[slogctx.UnattendedKey] != "true" {
		parts = append(parts, e.Attrs["error"])
	}
	return strings.Join(parts, "\x00")
}

func buildMessage(entries []logstream.Entry, details bool) Message {
	title := "float: error"
	if len(entries) > 1 {
		title = fmt.Sprintf("float: %d errors", len(entries))
	}
	lines := make([]string, len(entries))
	for i, e := range entries {
		line := e.Message
		if p := e.Attrs["procedure"]; p != "" {
			line += " (" + p[strings.LastIndex(p, "/")+1:] + ")"
		}
		if details {
			if a := e.Attrs["account"]; a != "" {
				line += " [" + a + "]"
			}
			if err := e.Attrs["error"]; err != "" {
				line += ": " + truncate(err, maxDetailBytes)
			}
		}
		lines[i] = line
	}
	body := strings.Join(lines, "\n")
	if !details {
		body += "\nSee the floatd logs for details."
	}
	return Message{Title: title, Body: body}
}
