package ledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"

	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// errDocumentNotFound marks a document ID that is well-formed but absent from
// documents.json. documentErr maps it to CodeNotFound.
var errDocumentNotFound = errors.New("document not found")

// requireDocument checks that id is a valid document ID and that the
// document exists in documents.json. The error wraps documents.ErrInvalidID
// or errDocumentNotFound (see documentErr). Call it inside the write lock
// before linking, so a concurrent DeleteDocument can't leave a dangling link.
func requireDocument(dataDir, id string) error {
	if !documents.ValidID(id) {
		return fmt.Errorf("document %q: %w", id, documents.ErrInvalidID)
	}
	docs, err := documents.Load(dataDir)
	if err != nil {
		return fmt.Errorf("load documents: %w", err)
	}
	if _, ok := documents.Find(docs, id); !ok {
		return fmt.Errorf("document %q: %w", id, errDocumentNotFound)
	}
	return nil
}

// documentLinks maps document ID -> sorted fids of transactions whose
// float-docs tag lists it. Read-only; pass the cached unfiltered transactions.
func documentLinks(txns []hledger.Transaction) map[string][]string {
	out := make(map[string][]string)
	for _, t := range txns {
		if t.FID == "" {
			continue
		}
		for _, id := range documents.Links(t.FloatMeta) {
			out[id] = append(out[id], t.FID)
		}
	}
	for id, fids := range out {
		slices.Sort(fids)
		out[id] = slices.Compact(fids)
	}
	return out
}

// attachDocument / detachDocument add or remove docID in the float-docs tag of
// each fid's transaction. Must be called inside a txlock callback. They return
// the fids actually changed (no-ops skipped), sorted. An unknown fid is an
// error wrapping journal.ErrNotFound (map it to NotFound). All other hidden
// float-* meta (float-import, float-stripe-txn, ...) is preserved: see
// rewriteTransactions.
//
// They do not check that docID exists in documents.json; callers that link a
// client-supplied ID check it first with requireDocument.
func (h *Handler) attachDocument(ctx context.Context, docID string, fids []string) ([]string, error) {
	if !documents.ValidID(docID) {
		return nil, fmt.Errorf("attach document %q: %w", docID, documents.ErrInvalidID)
	}
	return h.editDocumentLinks(ctx, fids, func(meta map[string]string) bool {
		return documents.AddLink(meta, docID)
	})
}

func (h *Handler) detachDocument(ctx context.Context, docID string, fids []string) ([]string, error) {
	return h.editDocumentLinks(ctx, fids, func(meta map[string]string) bool {
		return documents.RemoveLink(meta, docID)
	})
}

// editDocumentLinks applies edit to each fid's FloatMeta through
// rewriteTransactions and returns the changed fids, sorted.
func (h *Handler) editDocumentLinks(ctx context.Context, fids []string, edit func(meta map[string]string) bool) ([]string, error) {
	changed, err := h.rewriteTransactions(ctx, fids, func(_ hledger.Transaction, in *journal.TransactionInput) (bool, error) {
		return edit(in.FloatMeta), nil
	})
	if err != nil {
		return nil, fmt.Errorf("document links: %w", err)
	}
	slices.Sort(changed)
	return changed, nil
}

// rewriteTransactions is the shared core of in-place transaction edits (bulk
// edit, document links). It reads each fid's transaction from hledger — the
// on-disk journal, not the cache, whose generation may be stale inside the
// lock — and calls edit with it and a TransactionInput built from it.
// in.FloatMeta is a non-nil copy, so edit may change it freely; other hidden
// float-* keys are carried over unchanged. Transactions for which edit reports
// a change get a fresh float-updated-at stamp (as journal.WriteTransaction
// does) and are formatted through hledger in one call, then replaced in place
// with one read+write per journal file; the rest are left untouched.
//
// Duplicate fids are processed once. An empty or unknown fid wraps
// journal.ErrNotFound; any error (including one from edit) leaves the journal
// unwritten. Returns the changed fids in request order (first occurrence).
// Must be called inside a txlock callback.
func (h *Handler) rewriteTransactions(ctx context.Context, fids []string, edit func(t hledger.Transaction, in *journal.TransactionInput) (changed bool, err error)) ([]string, error) {
	unique := make([]string, 0, len(fids))
	seen := make(map[string]bool, len(fids))
	for _, fid := range fids {
		if fid == "" {
			return nil, fmt.Errorf("empty fid: %w", journal.ErrNotFound)
		}
		if !seen[fid] {
			seen[fid] = true
			unique = append(unique, fid)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}

	txns, err := h.hl.Transactions(ctx, journal.BuildFIDQuery(unique))
	if err != nil {
		return nil, fmt.Errorf("lookup fids: %w", err)
	}
	byFID := make(map[string]hledger.Transaction, len(txns))
	countByFID := make(map[string]int, len(txns))
	for _, t := range txns {
		byFID[t.FID] = t
		countByFID[t.FID]++
	}

	var (
		changed []string
		inputs  []journal.TransactionInput
		srcs    []journal.SourceLocation
	)
	for _, fid := range unique {
		t, ok := byFID[fid]
		if !ok {
			return nil, fmt.Errorf("no transaction found with fid %q: %w", fid, journal.ErrNotFound)
		}
		if countByFID[fid] > 1 {
			return nil, fmt.Errorf("fid %q matched %d transactions (corrupt journal — run audit)", fid, countByFID[fid])
		}
		if len(t.SourcePos) == 0 || t.SourcePos[0].File == "" {
			return nil, fmt.Errorf("fid %q has no source position", fid)
		}
		input, err := journal.InputFromTransaction(t)
		if err != nil {
			return nil, fmt.Errorf("fid %q: %w", fid, err)
		}
		// InputFromTransaction shares t's FloatMeta map; copy it so edit
		// changes this input only.
		input.FloatMeta = maps.Clone(input.FloatMeta)
		if input.FloatMeta == nil {
			input.FloatMeta = make(map[string]string)
		}
		edited, err := edit(t, &input)
		if err != nil {
			return nil, fmt.Errorf("fid %q: %w", fid, err)
		}
		if !edited {
			continue
		}
		journal.StampUpdatedAt(input.FloatMeta)
		changed = append(changed, fid)
		inputs = append(inputs, input)
		srcs = append(srcs, journal.SourceLocation{File: t.SourcePos[0].File, Line: t.SourcePos[0].Line})
	}
	if len(changed) == 0 {
		return nil, nil
	}

	texts, err := journal.BatchFormatViaHledger(ctx, h.hl, inputs, changed)
	if err != nil {
		return nil, fmt.Errorf("batch format: %w", err)
	}
	byFile := make(map[string][]journal.BatchReplacement)
	for i, src := range srcs {
		byFile[src.File] = append(byFile[src.File], journal.BatchReplacement{
			HeaderLine: src.Line,
			FID:        changed[i],
			NewText:    texts[i],
		})
	}
	for file, reps := range byFile {
		if err := journal.BatchReplaceTransactions(file, reps); err != nil {
			return nil, fmt.Errorf("batch replace in %s: %w", file, err)
		}
	}
	return changed, nil
}
