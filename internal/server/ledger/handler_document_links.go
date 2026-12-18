package ledger

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"time"

	"connectrpc.com/connect"

	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// errDocumentNotFound marks a document ID that is well-formed but absent from
// documents.json. documentRPCErr maps it to CodeNotFound.
var errDocumentNotFound = errors.New("document not found")

// requireDocument checks that id is a valid document ID and that the
// document exists in documents.json. The error wraps documents.ErrInvalidID
// or errDocumentNotFound (see documentRPCErr). Call it inside the write lock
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

// documentRPCErr maps the document errors returned by requireDocument to a
// Connect error (InvalidArgument / NotFound). It returns nil for any other
// error so callers can fall through to their own mapping.
func documentRPCErr(err error) *connect.Error {
	switch {
	case errors.Is(err, documents.ErrInvalidID):
		return connect.NewError(connect.CodeInvalidArgument, err)
	case errors.Is(err, errDocumentNotFound):
		return connect.NewError(connect.CodeNotFound, err)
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
// the fids actually changed (no-ops skipped). An unknown fid is an error
// wrapping journal.ErrNotFound (map it to NotFound). All other hidden float-*
// meta (float-import, float-stripe-txn, ...) is preserved: each transaction's
// current FloatMeta is re-read from hledger, edited with
// documents.AddLink/RemoveLink, and written back in one batch.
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

// editDocumentLinks applies edit to a copy of each fid's FloatMeta and
// rewrites only the transactions whose meta changed, formatting them through
// hledger in a single call. Duplicate fids are ignored. Returns the changed
// fids, sorted. Must be called inside a txlock callback.
func (h *Handler) editDocumentLinks(ctx context.Context, fids []string, edit func(meta map[string]string) bool) ([]string, error) {
	unique := make([]string, 0, len(fids))
	seen := make(map[string]bool, len(fids))
	for _, fid := range fids {
		if fid == "" {
			return nil, fmt.Errorf("document links: empty fid: %w", journal.ErrNotFound)
		}
		if !seen[fid] {
			seen[fid] = true
			unique = append(unique, fid)
		}
	}
	if len(unique) == 0 {
		return nil, nil
	}

	// Read the on-disk journal directly, not the cache: we are inside the
	// write lock and the cache generation may be stale.
	txns, err := h.hl.Transactions(ctx, journal.BuildFIDQuery(unique))
	if err != nil {
		return nil, fmt.Errorf("document links: lookup fids: %w", err)
	}
	byFID := make(map[string]hledger.Transaction, len(txns))
	countByFID := make(map[string]int, len(txns))
	for _, t := range txns {
		byFID[t.FID] = t
		countByFID[t.FID]++
	}

	now := time.Now().UTC().Format(time.RFC3339)
	var (
		changed []string
		inputs  []journal.TransactionInput
		srcs    []journal.SourceLocation
	)
	for _, fid := range unique {
		t, ok := byFID[fid]
		if !ok {
			return nil, fmt.Errorf("document links: no transaction found with fid %q: %w", fid, journal.ErrNotFound)
		}
		if countByFID[fid] > 1 {
			return nil, fmt.Errorf("document links: fid %q matched %d transactions (corrupt journal — run audit)", fid, countByFID[fid])
		}
		meta := maps.Clone(t.FloatMeta)
		if meta == nil {
			meta = make(map[string]string)
		}
		if !edit(meta) {
			continue
		}
		meta[hledger.HiddenMetaPrefix+"updated-at"] = now
		if len(t.SourcePos) == 0 || t.SourcePos[0].File == "" {
			return nil, fmt.Errorf("document links: fid %q has no source position", fid)
		}
		input, err := journal.InputFromTransaction(t)
		if err != nil {
			return nil, fmt.Errorf("document links: fid %q: %w", fid, err)
		}
		input.FloatMeta = meta
		changed = append(changed, fid)
		inputs = append(inputs, input)
		srcs = append(srcs, journal.SourceLocation{File: t.SourcePos[0].File, Line: t.SourcePos[0].Line})
	}
	if len(changed) == 0 {
		return nil, nil
	}

	texts, err := journal.BatchFormatViaHledger(ctx, h.hl, inputs, changed)
	if err != nil {
		return nil, fmt.Errorf("document links: batch format: %w", err)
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
			return nil, fmt.Errorf("document links: batch replace in %s: %w", file, err)
		}
	}
	slices.Sort(changed)
	return changed, nil
}
