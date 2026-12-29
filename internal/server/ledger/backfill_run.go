package ledger

import (
	"context"
	"fmt"
	"net/http"

	"github.com/brendanv/float/internal/txlock"
)

// BackfillRunHeader is the request header with which a client marks the
// BackfillPrices calls of one run, one call per commodity. Those with the same
// value share one snapshot, for as long as no other write makes one in between.
const BackfillRunHeader = "Float-Backfill-Run"

// withBackfillRun puts a BackfillPrices write in its run's snapshot group.
func withBackfillRun(ctx context.Context, header http.Header, commodity, startDate, endDate string) context.Context {
	id := header.Get(BackfillRunHeader)
	if id == "" {
		return ctx
	}
	return txlock.WithGroup(ctx, txlock.Group{
		// Prefixed so a run can't share a group with a review session.
		ID:    "backfill:" + id,
		Items: []string{commodity},
		Message: func(commodities int) string {
			noun := "commodities"
			if commodities == 1 {
				noun = "commodity"
			}
			return fmt.Sprintf("backfill prices: %d %s %s to %s", commodities, noun, startDate, endDate)
		},
	})
}
