package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/rules"
	"github.com/brendanv/float/internal/slogctx"
)

// fetchByFIDs returns the transactions matching fids, selected in Go from the
// full cached transaction list rather than a per-FID or per-batch hledger
// query. Write RPCs use this for their post-write re-read: it costs the same
// full parse as a "code:" query would, but populates the transactions:(nil)
// cache entry for the new generation as a side effect, and shares that load
// with any concurrent request via cache/singleflight.
//
// Do not use this for in-lock re-checks (e.g. Stripe dedup) — the journal is
// mid-mutation there and the cache generation is stale until the write
// commits; those call sites must keep using h.hl.Transactions directly.
func (h *Handler) fetchByFIDs(ctx context.Context, fids []string) ([]hledger.Transaction, error) {
	all, err := cachedTransactions(ctx, h.cache, h.hl, nil)
	if err != nil {
		return nil, err
	}
	want := make(map[string]bool, len(fids))
	for _, fid := range fids {
		want[fid] = true
	}
	out := make([]hledger.Transaction, 0, len(fids))
	for _, t := range all {
		if want[t.FID] {
			out = append(out, t)
		}
	}
	return out, nil
}

// importedTransactionProtos re-reads the transactions an import just wrote
// (via fetchByFIDs, so a single shared full fetch rather than one hledger
// process per FID) and returns them in fids order. It is best-effort: FIDs
// that are not found are skipped, and a fetch error is logged and yields no
// transactions, since the write itself has already committed.
func (h *Handler) importedTransactionProtos(ctx context.Context, fids []string) []*floatv1.Transaction {
	if len(fids) == 0 {
		return nil
	}
	txns, err := h.fetchByFIDs(ctx, fids)
	if err != nil {
		slogctx.FromContext(ctx).WarnContext(ctx, "re-read imported transactions failed", "count", len(fids), "error", err)
		return nil
	}
	byFID := make(map[string]hledger.Transaction, len(txns))
	for _, t := range txns {
		byFID[t.FID] = t
	}
	out := make([]*floatv1.Transaction, 0, len(fids))
	for _, fid := range fids {
		if t, ok := byFID[fid]; ok {
			out = append(out, toProtoTransaction(t))
		}
	}
	return out
}

func paginate[T any](items []T, offset, limit int32) ([]T, int32, bool) {
	total := int32(len(items))
	if offset > 0 {
		if int(offset) >= len(items) {
			items = nil
		} else {
			items = items[offset:]
		}
	}
	hasNext := false
	if limit > 0 && int(limit) < len(items) {
		items = items[:limit]
		hasNext = true
	}
	return items, total, hasNext
}

func (h *Handler) ListTransactions(ctx context.Context, req *connect.Request[floatv1.ListTransactionsRequest]) (*connect.Response[floatv1.ListTransactionsResponse], error) {
	txns, err := filteredTransactions(ctx, h.cache, h.hl, req.Msg.Query)
	if err != nil {
		return nil, rpcErr(ctx, err, "hledger transactions failed")
	}
	txns, total, hasNext := paginate(txns, req.Msg.Offset, req.Msg.Limit)
	proto := make([]*floatv1.Transaction, len(txns))
	for i, t := range txns {
		proto[i] = toProtoTransaction(t)
	}
	return connect.NewResponse(&floatv1.ListTransactionsResponse{Transactions: proto, Total: total, HasNext: hasNext}), nil
}

func (h *Handler) DeleteTransaction(ctx context.Context, req *connect.Request[floatv1.DeleteTransactionRequest]) (*connect.Response[floatv1.DeleteTransactionResponse], error) {
	fid := req.Msg.Fid
	if fid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fid is required"))
	}
	err := h.lock.Do(ctx, fmt.Sprintf("delete transaction %s", fid), func() error {
		return journal.DeleteTransaction(ctx, h.hl, h.dataDir, fid)
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, rpcErr(ctx, err, "delete transaction failed", "fid", fid)
	}
	return connect.NewResponse(&floatv1.DeleteTransactionResponse{}), nil
}

func (h *Handler) ModifyTags(ctx context.Context, req *connect.Request[floatv1.ModifyTagsRequest]) (*connect.Response[floatv1.ModifyTagsResponse], error) {
	fid := req.Msg.Fid
	if fid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fid is required"))
	}
	err := h.lock.Do(ctx, fmt.Sprintf("modify tags on transaction %s", fid), func() error {
		return journal.ModifyTags(ctx, h.hl, h.dataDir, fid, req.Msg.Tags)
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, rpcErr(ctx, err, "modify tags failed", "fid", fid)
	}
	return connect.NewResponse(&floatv1.ModifyTagsResponse{}), nil
}

func (h *Handler) UpdateTransactionDate(ctx context.Context, req *connect.Request[floatv1.UpdateTransactionDateRequest]) (*connect.Response[floatv1.UpdateTransactionDateResponse], error) {
	fid := req.Msg.Fid
	if fid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fid is required"))
	}
	if req.Msg.NewDate == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("new_date is required"))
	}
	var updated hledger.Transaction
	err := h.lock.Do(ctx, fmt.Sprintf("update date on transaction %s", fid), func() error {
		var e error
		updated, e = journal.UpdateTransactionDate(ctx, h.hl, h.dataDir, fid, req.Msg.NewDate)
		return e
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		if errors.Is(err, journal.ErrInvalidDate) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, rpcErr(ctx, err, "update transaction date failed", "fid", fid)
	}
	return connect.NewResponse(&floatv1.UpdateTransactionDateResponse{
		Transaction: toProtoTransaction(updated),
	}), nil
}

func (h *Handler) AddTransaction(ctx context.Context, req *connect.Request[floatv1.AddTransactionRequest]) (*connect.Response[floatv1.AddTransactionResponse], error) {
	if req.Msg.Description == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("description is required"))
	}
	if len(req.Msg.Postings) < 2 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("at least 2 postings are required"))
	}
	for i, p := range req.Msg.Postings {
		if p.Account == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("posting %d: account is required", i))
		}
	}
	// Unset status keeps the historical default of "Cleared" (the web UI's
	// manual entry); automated clients send "" to leave it for review.
	status := "Cleared"
	if req.Msg.Status != nil {
		if err := validateTxStatus(*req.Msg.Status); err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		status = *req.Msg.Status
	}

	var date time.Time
	if req.Msg.Date == "" {
		date = time.Now().UTC().Truncate(24 * time.Hour)
	} else {
		var err error
		date, err = time.Parse("2006-01-02", req.Msg.Date)
		if err != nil {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid date %q: must be YYYY-MM-DD", req.Msg.Date))
		}
	}

	postings, err := protoToJournalPostings(req.Msg.Postings)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}
	desc := req.Msg.Description
	if req.Msg.Payee != "" {
		desc = req.Msg.Payee + " | " + desc
	}
	tx := journal.TransactionInput{
		Date:        date,
		Description: desc,
		Comment:     req.Msg.Comment,
		Tags:        req.Msg.Tags,
		Postings:    postings,
		Status:      status,
	}

	var fid string
	err = h.lock.Do(ctx, fmt.Sprintf("add transaction: %s", desc), func() error {
		var e error
		fid, e = journal.AppendTransaction(ctx, h.hl, h.dataDir, tx)
		return e
	})
	if err != nil {
		return nil, rpcErr(ctx, err, "add transaction failed")
	}

	txns, err := h.fetchByFIDs(ctx, []string{fid})
	if err != nil {
		return nil, rpcErr(ctx, err, "fetch new transaction failed", "fid", fid)
	}
	if len(txns) == 0 {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("transaction %s not found after add", fid))
	}
	return connect.NewResponse(&floatv1.AddTransactionResponse{
		Transaction: toProtoTransaction(txns[0]),
	}), nil
}

func (h *Handler) UpdateTransaction(ctx context.Context, req *connect.Request[floatv1.UpdateTransactionRequest]) (*connect.Response[floatv1.UpdateTransactionResponse], error) {
	fid := req.Msg.Fid
	if fid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fid is required"))
	}
	if req.Msg.Description == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("description is required"))
	}
	if len(req.Msg.Postings) < 2 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("at least 2 postings are required"))
	}
	for i, p := range req.Msg.Postings {
		if p.Account == "" {
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("posting %d: account is required", i))
		}
	}

	postings, err := protoToJournalPostings(req.Msg.Postings)
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	desc := req.Msg.Description
	if req.Msg.Payee != "" {
		desc = req.Msg.Payee + " | " + desc
	}

	// Proto3 can't tell an unset comment/map from an empty one, so empty
	// values keep the existing comment/tags unless replace_* asks to clear.
	var comment *string
	if req.Msg.Comment != "" || req.Msg.ReplaceComment {
		comment = &req.Msg.Comment
	}
	tags := req.Msg.Tags
	if len(tags) == 0 {
		tags = nil
		if req.Msg.ReplaceTags {
			tags = map[string]string{}
		}
	}

	var updated hledger.Transaction
	err = h.lock.Do(ctx, fmt.Sprintf("update transaction %s", fid), func() error {
		var e error
		updated, e = journal.UpdateTransaction(ctx, h.hl, h.dataDir, fid, desc, req.Msg.Date, comment, tags, postings, req.Msg.Status)
		return e
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		if errors.Is(err, journal.ErrInvalidDate) {
			return nil, connect.NewError(connect.CodeInvalidArgument, err)
		}
		return nil, rpcErr(ctx, err, "update transaction failed", "fid", fid)
	}
	return connect.NewResponse(&floatv1.UpdateTransactionResponse{
		Transaction: toProtoTransaction(updated),
	}), nil
}

func (h *Handler) UpdateTransactionStatus(ctx context.Context, req *connect.Request[floatv1.UpdateTransactionStatusRequest]) (*connect.Response[floatv1.UpdateTransactionStatusResponse], error) {
	fid := req.Msg.Fid
	if fid == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fid is required"))
	}
	switch req.Msg.Status {
	case "", "Pending", "Cleared":
		// valid
	default:
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid status %q: must be \"\", \"Pending\", or \"Cleared\"", req.Msg.Status))
	}
	var statusMsg string
	switch req.Msg.Status {
	case "Cleared":
		statusMsg = "mark transaction " + fid + " as cleared"
	case "Pending":
		statusMsg = "mark transaction " + fid + " as pending"
	case "":
		statusMsg = "unmark transaction " + fid
	}
	err := h.lock.Do(ctx, statusMsg, func() error {
		return journal.UpdateTransactionStatus(ctx, h.hl, h.dataDir, fid, req.Msg.Status)
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return nil, connect.NewError(connect.CodeNotFound, err)
		}
		return nil, rpcErr(ctx, err, "update transaction status failed", "fid", fid)
	}
	txns, err := h.fetchByFIDs(ctx, []string{fid})
	if err != nil {
		return nil, rpcErr(ctx, err, "fetch transaction after status update failed", "fid", fid)
	}
	if len(txns) == 0 {
		return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("transaction %s not found after status update", fid))
	}
	return connect.NewResponse(&floatv1.UpdateTransactionStatusResponse{
		Transaction: toProtoTransaction(txns[0]),
	}), nil
}

func (h *Handler) BulkEditTransactions(ctx context.Context, req *connect.Request[floatv1.BulkEditTransactionsRequest]) (*connect.Response[floatv1.BulkEditTransactionsResponse], error) {

	if len(req.Msg.Fids) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("fids must not be empty"))
	}
	if len(req.Msg.Operations) == 0 {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("operations must not be empty"))
	}
	deleteOp := false
	for i, op := range req.Msg.Operations {
		switch v := op.Operation.(type) {
		case *floatv1.BulkEditOperation_MarkReviewed:
			// no additional validation needed
		case *floatv1.BulkEditOperation_AddTag:
			if v.AddTag.Key == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: add_tag key must not be empty", i))
			}
			if strings.HasPrefix(v.AddTag.Key, hledger.HiddenMetaPrefix) {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: add_tag key must not use reserved prefix %q", i, hledger.HiddenMetaPrefix))
			}
		case *floatv1.BulkEditOperation_RemoveTag:
			if v.RemoveTag.Key == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: remove_tag key must not be empty", i))
			}
		case *floatv1.BulkEditOperation_SetPayee:
			if v.SetPayee.Payee == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: set_payee payee must not be empty", i))
			}
		case *floatv1.BulkEditOperation_ClearPayee:
			// no additional validation needed
		case *floatv1.BulkEditOperation_UpdateUnknownAccount:
			if v.UpdateUnknownAccount.Account == "" {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: update_unknown_account account must not be empty", i))
			}
		case *floatv1.BulkEditOperation_SetCategoryAccount:
			account := v.SetCategoryAccount.GetAccount()
			if err := journal.ValidateAccountName(account); err != nil {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: set_category_account: %w", i, err))
			}
			// An asset or liability account would leave the transaction with
			// no category posting, so the operation couldn't be applied again
			// to undo it.
			if rules.IsAssetOrLiabilityAccount(account) {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: set_category_account account %q must not be an asset or liability account", i, account))
			}
		case *floatv1.BulkEditOperation_Delete:
			deleteOp = true
		case *floatv1.BulkEditOperation_AttachDocument:
			if !documents.ValidID(v.AttachDocument.GetDocumentId()) {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: attach_document: %w %q", i, documents.ErrInvalidID, v.AttachDocument.GetDocumentId()))
			}
		case *floatv1.BulkEditOperation_DetachDocument:
			if !documents.ValidID(v.DetachDocument.GetDocumentId()) {
				return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: detach_document: %w %q", i, documents.ErrInvalidID, v.DetachDocument.GetDocumentId()))
			}
		default:
			return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("operation %d: unrecognized or missing operation type", i))
		}
	}
	if deleteOp {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("use BulkDeleteTransactions for bulk delete operations"))
	}

	err := h.lock.Do(ctx, bulkEditMessage(req.Msg.Fids, req.Msg.Operations), func() error {
		// Attaching needs the document to exist; check under the lock (so a
		// concurrent DeleteDocument can't leave a dangling link) and before
		// writing anything. Detaching only needs a valid ID, so a link to a
		// document that is already gone can still be cleaned up.
		for _, op := range req.Msg.Operations {
			if v, ok := op.Operation.(*floatv1.BulkEditOperation_AttachDocument); ok {
				if err := requireDocument(h.dataDir, v.AttachDocument.DocumentId); err != nil {
					return fmt.Errorf("bulk-edit: attach_document: %w", err)
				}
			}
		}

		// The edit always reports a change, so every requested transaction
		// is rewritten and stamped, even if an operation was a no-op for it.
		_, err := h.rewriteTransactions(ctx, req.Msg.Fids, func(t hledger.Transaction, input *journal.TransactionInput) (bool, error) {
			return true, applyBulkEditOps(t, input, req.Msg.Operations)
		})
		if err != nil {
			return fmt.Errorf("bulk-edit: %w", err)
		}
		return nil
	})
	if err != nil {
		return nil, documentErr(ctx, err, "bulk edit transactions failed")
	}

	editedTxns, err := h.fetchByFIDs(ctx, req.Msg.Fids)
	if err != nil {
		return nil, rpcErr(ctx, err, "bulk edit: fetch after update failed")
	}
	editedByFID := make(map[string]*floatv1.Transaction, len(editedTxns))
	for _, t := range editedTxns {
		editedByFID[t.FID] = toProtoTransaction(t)
	}
	results := make([]*floatv1.Transaction, 0, len(req.Msg.Fids))
	for _, fid := range req.Msg.Fids {
		t, ok := editedByFID[fid]
		if !ok {
			return nil, connect.NewError(connect.CodeInternal, fmt.Errorf("transaction %s not found after bulk edit", fid))
		}
		results = append(results, t)
	}
	return connect.NewResponse(&floatv1.BulkEditTransactionsResponse{Transactions: results}), nil
}

// applyBulkEditOps applies validated bulk edit operations, in order, to input,
// which was built from t. input.FloatMeta must be non-nil. The error, if any,
// is a Connect error naming the transaction.
func applyBulkEditOps(t hledger.Transaction, input *journal.TransactionInput, ops []*floatv1.BulkEditOperation) error {
	for _, op := range ops {
		switch v := op.Operation.(type) {
		case *floatv1.BulkEditOperation_MarkReviewed:
			if v.MarkReviewed.Reviewed {
				input.Status = "Cleared"
			} else {
				input.Status = ""
			}
		case *floatv1.BulkEditOperation_AddTag:
			input.AddTag(v.AddTag.Key, v.AddTag.Value)
		case *floatv1.BulkEditOperation_RemoveTag:
			input.RemoveTag(v.RemoveTag.Key)
		case *floatv1.BulkEditOperation_SetPayee:
			note := t.Description // no "|": preserve full description as note
			if t.Note != nil {
				note = *t.Note
			}
			input.Description = v.SetPayee.Payee + " | " + note
		case *floatv1.BulkEditOperation_ClearPayee:
			// No "|" means no payee: leave the description untouched.
			if t.Note != nil {
				input.Description = *t.Note
			}
		case *floatv1.BulkEditOperation_UpdateUnknownAccount:
			newAcct := v.UpdateUnknownAccount.Account
			for i, p := range input.Postings {
				if strings.Contains(strings.ToLower(p.Account), "unknown") {
					input.Postings[i].Account = newAcct
				}
			}
			input.Status = "Cleared"
		case *floatv1.BulkEditOperation_SetCategoryAccount:
			// Look at input, not t: an earlier operation may have changed the
			// accounts. input leaves out postings hledger generated, but they
			// count here as they do in rules.CategoryPostingIndex.
			idx := -1
			if len(input.Postings) == len(t.Postings) {
				idx = rules.InputCategoryPostingIndex(input.Postings)
			}
			if idx < 0 {
				return connect.NewError(connect.CodeFailedPrecondition, fmt.Errorf(
					"set_category_account: transaction %s has no single category posting (it is a split, or a transfer between assets and liabilities)", t.FID))
			}
			input.Postings[idx].Account = v.SetCategoryAccount.Account
		case *floatv1.BulkEditOperation_AttachDocument:
			documents.AddLink(input.FloatMeta, v.AttachDocument.DocumentId) // no-op if already linked
		case *floatv1.BulkEditOperation_DetachDocument:
			documents.RemoveLink(input.FloatMeta, v.DetachDocument.DocumentId) // no-op if not linked
		}
	}
	return nil
}

func (h *Handler) BulkDeleteTransactions(
	ctx context.Context,
	req *connect.Request[floatv1.BulkDeleteTransactionsRequest],
	stream *connect.ServerStream[floatv1.BulkDeleteTransactionsResponse],
) error {
	if len(req.Msg.Fids) == 0 {
		return connect.NewError(connect.CodeInvalidArgument, errors.New("fids must not be empty"))
	}

	total := int32(len(req.Msg.Fids))
	var deleted int32

	err := h.lock.Do(ctx, fmt.Sprintf("delete %d transactions", len(req.Msg.Fids)), func() error {
		return journal.BatchDeleteTransactions(ctx, h.hl, req.Msg.Fids, func(d, _ int32) {
			deleted = d
			_ = stream.Send(&floatv1.BulkDeleteTransactionsResponse{
				Payload: &floatv1.BulkDeleteTransactionsResponse_Progress{
					Progress: &floatv1.BulkDeleteTransactionsProgress{
						Deleted: deleted,
						Total:   total,
					},
				},
			})
		})
	})
	if err != nil {
		if errors.Is(err, journal.ErrNotFound) {
			return connect.NewError(connect.CodeNotFound, err)
		}
		return rpcErr(ctx, err, "bulk delete transactions failed")
	}

	return stream.Send(&floatv1.BulkDeleteTransactionsResponse{
		Payload: &floatv1.BulkDeleteTransactionsResponse_Result{
			Result: &floatv1.BulkDeleteTransactionsResult{DeletedCount: deleted},
		},
	})
}

func bulkEditMessage(fids []string, ops []*floatv1.BulkEditOperation) string {
	if msg, ok := approveMessage(fids, ops); ok {
		return msg
	}
	if len(fids) == 1 && len(ops) == 1 {
		fid := fids[0]
		switch v := ops[0].Operation.(type) {
		case *floatv1.BulkEditOperation_MarkReviewed:
			if v.MarkReviewed.Reviewed {
				return "mark transaction " + fid + " as reviewed"
			}
			return "unmark transaction " + fid + " as reviewed"
		case *floatv1.BulkEditOperation_AddTag:
			return fmt.Sprintf("add tag %q to transaction %s", v.AddTag.Key, fid)
		case *floatv1.BulkEditOperation_RemoveTag:
			return fmt.Sprintf("remove tag %q from transaction %s", v.RemoveTag.Key, fid)
		case *floatv1.BulkEditOperation_SetPayee:
			return fmt.Sprintf("set payee on transaction %s", fid)
		case *floatv1.BulkEditOperation_ClearPayee:
			return "clear payee on transaction " + fid
		case *floatv1.BulkEditOperation_Delete:
			return "delete transaction " + fid
		case *floatv1.BulkEditOperation_UpdateUnknownAccount:
			return fmt.Sprintf("update unknown account to %q in transaction %s", v.UpdateUnknownAccount.Account, fid)
		case *floatv1.BulkEditOperation_SetCategoryAccount:
			return fmt.Sprintf("set category to %q in transaction %s", v.SetCategoryAccount.Account, fid)
		case *floatv1.BulkEditOperation_AttachDocument:
			return fmt.Sprintf("attach document %s to transaction %s", v.AttachDocument.DocumentId, fid)
		case *floatv1.BulkEditOperation_DetachDocument:
			return fmt.Sprintf("detach document %s from transaction %s", v.DetachDocument.DocumentId, fid)
		}
	}
	if len(ops) == 1 {
		if _, ok := ops[0].Operation.(*floatv1.BulkEditOperation_Delete); ok {
			return fmt.Sprintf("delete %d transactions", len(fids))
		}
		switch v := ops[0].Operation.(type) {
		case *floatv1.BulkEditOperation_UpdateUnknownAccount:
			return fmt.Sprintf("update unknown account to %q in %d transactions", v.UpdateUnknownAccount.Account, len(fids))
		case *floatv1.BulkEditOperation_SetCategoryAccount:
			return fmt.Sprintf("set category to %q in %d transactions", v.SetCategoryAccount.Account, len(fids))
		case *floatv1.BulkEditOperation_AttachDocument:
			return fmt.Sprintf("attach document %s to %d transactions", v.AttachDocument.DocumentId, len(fids))
		case *floatv1.BulkEditOperation_DetachDocument:
			return fmt.Sprintf("detach document %s from %d transactions", v.DetachDocument.DocumentId, len(fids))
		}
	}
	return fmt.Sprintf("bulk edit %d transactions", len(fids))
}

// approveMessage is the snapshot message for set_category_account combined
// with mark_reviewed, in either order: how the web UI's review page approves a
// transaction, and takes an approval back.
func approveMessage(fids []string, ops []*floatv1.BulkEditOperation) (string, bool) {
	if len(ops) != 2 {
		return "", false
	}
	var category *floatv1.SetCategoryAccountOperation
	var review *floatv1.MarkReviewedOperation
	for _, op := range ops {
		switch v := op.Operation.(type) {
		case *floatv1.BulkEditOperation_SetCategoryAccount:
			category = v.SetCategoryAccount
		case *floatv1.BulkEditOperation_MarkReviewed:
			review = v.MarkReviewed
		}
	}
	if category == nil || review == nil {
		return "", false
	}
	target := fmt.Sprintf("%d transactions", len(fids))
	if len(fids) == 1 {
		target = "transaction " + fids[0]
	}
	if review.Reviewed {
		return fmt.Sprintf("approve %s as %q", target, category.Account), true
	}
	return fmt.Sprintf("return %s to review as %q", target, category.Account), true
}

// protoToJournalPostings converts and validates client postings. A type or
// status the client left unset stays empty (see journal.PostingInput).
func protoToJournalPostings(in []*floatv1.PostingInput) ([]journal.PostingInput, error) {
	out := make([]journal.PostingInput, len(in))
	for i, p := range in {
		pi := journal.PostingInput{
			Account:          p.Account,
			Commodity:        p.Commodity,
			Quantity:         p.Quantity,
			Comment:          p.Comment,
			Cost:             protoToJournalCost(p.Cost),
			CostBasis:        protoToJournalCostBasis(p.CostBasis),
			BalanceAssertion: protoToJournalAssertion(p.BalanceAssertion),
		}
		switch p.Type {
		case floatv1.PostingType_POSTING_TYPE_UNSPECIFIED:
		case floatv1.PostingType_POSTING_TYPE_REAL:
			pi.Type = hledger.RealPosting
		case floatv1.PostingType_POSTING_TYPE_VIRTUAL:
			pi.Type = hledger.VirtualPosting
		case floatv1.PostingType_POSTING_TYPE_BALANCED_VIRTUAL:
			pi.Type = hledger.BalancedVirtualPosting
		default:
			return nil, fmt.Errorf("posting %d: unknown type %d", i, p.Type)
		}
		// Brackets around the account are hledger's syntax for the type.
		if account, typ := unbracketAccount(p.Account); typ != "" {
			if pi.Type != "" && pi.Type != typ {
				return nil, fmt.Errorf("posting %d: the brackets around account %q contradict its type", i, p.Account)
			}
			pi.Account, pi.Type = account, typ
		}
		if p.Status != nil {
			if err := validateTxStatus(*p.Status); err != nil {
				return nil, fmt.Errorf("posting %d: %w", i, err)
			}
			pi.Status = *p.Status
			if pi.Status == "" {
				pi.Status = hledger.StatusUnmarked
			}
		}
		out[i] = pi
	}
	return out, nil
}

// unbracketAccount splits "(name)" and "[name]" into the account name and the
// virtual posting type the brackets stand for. For other names the type is "".
func unbracketAccount(account string) (name, postingType string) {
	a := strings.TrimSpace(account)
	if len(a) > 2 {
		switch inner := a[1 : len(a)-1]; {
		case a[0] == '(' && a[len(a)-1] == ')':
			return inner, hledger.VirtualPosting
		case a[0] == '[' && a[len(a)-1] == ']':
			return inner, hledger.BalancedVirtualPosting
		}
	}
	return account, ""
}

func protoToJournalCost(c *floatv1.Cost) *journal.CostInput {
	if c == nil {
		return nil
	}
	return &journal.CostInput{
		Commodity: c.Commodity,
		Quantity:  c.Quantity,
		IsTotal:   c.IsTotal,
	}
}

func protoToJournalCostBasis(cb *floatv1.CostBasis) *journal.CostBasisInput {
	if cb == nil {
		return nil
	}
	out := &journal.CostBasisInput{
		Date:  cb.Date,
		Label: cb.Label,
	}
	if cb.Cost != nil {
		out.Commodity = cb.Cost.Commodity
		out.Quantity = cb.Cost.Quantity
	}
	return out
}

// protoToJournalAssertion converts a proto BalanceAssertion to the journal
// input form. The gRPC API only exposes the simple = form, so Inclusive
// and Total are always false here.
func protoToJournalAssertion(ba *floatv1.BalanceAssertion) *journal.BalanceAssertionInput {
	if ba == nil || ba.Amount == nil {
		return nil
	}
	return &journal.BalanceAssertionInput{
		Commodity: ba.Amount.Commodity,
		Quantity:  ba.Amount.Quantity,
	}
}
