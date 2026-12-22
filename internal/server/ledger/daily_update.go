package ledger

import (
	"context"
	"log/slog"
	"time"

	"github.com/brendanv/float/internal/slogctx"
)

const (
	dailyUpdateTick    = 1 * time.Hour
	dailyUpdateStartup = 30 * time.Second
)

// StartDailyUpdate runs the background jobs that bring in outside data: the
// Stripe auto-import and the commodity price update. Every tick each job
// checks for itself whether it is enabled and due; they don't depend on each
// other. It returns when ctx is canceled.
func (h *Handler) StartDailyUpdate(ctx context.Context) {
	jobCtx := func(component string) context.Context {
		return slogctx.WithLogger(ctx, slog.Default().With("component", component, slogctx.Unattended()))
	}
	run := func() {
		h.maybeRunDailyStripeImport(jobCtx("stripe_auto_import"))
		h.maybeUpdatePrices(jobCtx("price_update"), time.Now())
	}

	select {
	case <-ctx.Done():
		return
	case <-time.After(dailyUpdateStartup):
	}
	run()

	ticker := time.NewTicker(dailyUpdateTick)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			run()
		}
	}
}
