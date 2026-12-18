package ledger

import (
	"context"
	"fmt"
	"maps"
	"slices"
	"time"

	"github.com/brendanv/float/internal/documents"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// documentLinks maps document ID -> sorted fids of transactions whose
// float-docs tag lists it. Read-only; pass the cached unfiltered transactions.
func documentLinks(txns []hledger.Transaction) map[string][]string {
	links := make(map[string][]string)
	for _, t := range txns {
		if t.FID == "" {
			continue
		}
		for _, id := range documents.Links(t.FloatMeta) {
			links[id] = append(links[id], t.FID)
		}
	}
	for id, fids := range links {
		slices.Sort(fids)
		links[id] = slices.Compact(fids)
	}
	return links
}

// attachDocument adds docID to the float-docs tag of each fid's transaction.
// Must be called inside a txlock callback. Returns the fids actually changed
// (already-linked transactions are skipped). An unknown fid is an error
// wrapping journal.ErrNotFound, and nothing is written. All other hidden
// float-* meta is preserved.
func (h *Handler) attachDocument(ctx context.Context, docID string, fids []string) ([]string, error) {
	return h.editDocumentLinks(ctx, docID, fids, documents.AddLink)
}

// detachDocument removes docID from the float-docs tag of each fid's
// transaction (deleting the tag when it empties). Must be called inside a
// txlock callback. Returns the fids actually changed (transactions not linked
// to docID are skipped). An unknown fid is an error wrapping
// journal.ErrNotFound, and nothing is written. All other hidden float-* meta
// is preserved.
func (h *Handler) detachDocument(ctx context.Context, docID string, fids []string) ([]string, error) {
	return h.editDocumentLinks(ctx, docID, fids, documents.RemoveLink)
}

// editDocumentLinks applies edit (documents.AddLink or RemoveLink) to the
// FloatMeta of each fid's transaction, read fresh from disk with one hledger
// query (never the cache: this runs inside the lock), and rewrites only the
// transactions whose meta changed, batched per journal file. Changed
// transactions get a fresh float-updated-at stamp, as journal.WriteTransaction
// does for every other edit.
func (h *Handler) editDocumentLinks(ctx context.Context, docID string, fids []string, edit func(map[string]string, string) bool) ([]string, error) {
	if !documents.ValidID(docID) {
		return nil, fmt.Errorf("document links: %w %q", documents.ErrInvalidID, docID)
	}
	want := slices.Clone(fids)
	slices.Sort(want)
	want = slices.Compact(want)
	if len(want) == 0 {
		return nil, nil
	}

	txns, err := h.hl.Transactions(ctx, journal.BuildFIDQuery(want))
	if err != nil {
		return nil, fmt.Errorf("document links: lookup fids: %w", err)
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
	now := time.Now().UTC().Format(time.RFC3339)
	for _, fid := range want {
		t, ok := byFID[fid]
		if !ok {
			return nil, fmt.Errorf("document links: no transaction found with fid %q: %w", fid, journal.ErrNotFound)
		}
		if countByFID[fid] > 1 {
			return nil, fmt.Errorf("document links: fid %q matched %d transactions (corrupt journal — run audit)", fid, countByFID[fid])
		}
		if len(t.SourcePos) == 0 || t.SourcePos[0].File == "" {
			return nil, fmt.Errorf("document links: fid %q has no source position", fid)
		}
		meta := maps.Clone(t.FloatMeta)
		if meta == nil {
			meta = make(map[string]string)
		}
		if !edit(meta, docID) {
			continue
		}
		meta[hledger.HiddenMetaPrefix+"updated-at"] = now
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
		return nil, fmt.Errorf("document links: format: %w", err)
	}
	byFile := make(map[string][]journal.BatchReplacement)
	var files []string
	for i, src := range srcs {
		if _, seen := byFile[src.File]; !seen {
			files = append(files, src.File)
		}
		byFile[src.File] = append(byFile[src.File], journal.BatchReplacement{
			HeaderLine: src.Line,
			FID:        changed[i],
			NewText:    texts[i],
		})
	}
	for _, file := range files {
		if err := journal.BatchReplaceTransactions(file, byFile[file]); err != nil {
			return nil, fmt.Errorf("document links: replace in %s: %w", file, err)
		}
	}
	return changed, nil
}
