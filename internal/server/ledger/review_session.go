package ledger

import (
	"context"
	"fmt"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/txlock"
)

// ReviewSessionHeader is the request header with which the web UI's review
// page marks its writes. Those with the same value share one snapshot, for as
// long as no other write makes one in between.
const ReviewSessionHeader = "Float-Review-Session"

// ReviewedTrailer comes with SnapshotTrailer on the writes of a review
// session: how many transactions the session's snapshot covers, i.e. how many
// undoing it reverts.
const ReviewedTrailer = "Float-Reviewed-Transactions"

// withReviewSession puts a write of the review page in its session's snapshot
// group. Deletes stay out of it: the page can't undo one, so it needs a
// snapshot of its own to be restored from.
func withReviewSession(ctx context.Context, req connect.AnyRequest) context.Context {
	id := req.Header().Get(ReviewSessionHeader)
	if id == "" {
		return ctx
	}
	var fids []string
	switch msg := req.Any().(type) {
	case *floatv1.BulkEditTransactionsRequest:
		fids = msg.Fids
	case *floatv1.UpdateTransactionRequest:
		fids = []string{msg.Fid}
	case *floatv1.UploadDocumentRequest:
		fids = msg.AttachFids
	default:
		return ctx
	}
	return txlock.WithGroup(ctx, txlock.Group{ID: id, Items: fids, Message: reviewMessage})
}

func reviewMessage(transactions int) string {
	if transactions == 1 {
		return "review 1 transaction"
	}
	return fmt.Sprintf("review %d transactions", transactions)
}
