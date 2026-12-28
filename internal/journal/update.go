package journal

import (
	"context"
	"fmt"
	"time"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/slogctx"
)

// UpdateTransaction replaces the description, date, comment, and postings of the
// transaction identified by fid, preserving the original fid, status, and hidden meta.
// If newDate is empty, the existing transaction date is kept.
// If tags is non-nil, it replaces all user-visible tags; if nil, existing tags are preserved.
// If newStatus is non-empty, it overrides the current status in the same write.
// Callers must wrap in txlock.Do().
// UpdateTransaction rewrites the transaction with code fid. A nil comment keeps
// the existing free-text comment and a nil tags map keeps the existing
// user-visible tags; non-nil values (including "" and an empty map) replace
// them. The secondary date is always kept.
//
// The edit is refused with ErrWouldLoseData if the transaction has virtual or
// marked postings and postings doesn't state every Type or Status, or if tags
// changes a repeated tag (see ReplaceTags).
func UpdateTransaction(ctx context.Context, client *hledger.Client, dataDir, fid, description, newDate string, comment *string, tags map[string]string, postings []PostingInput, newStatus string) (hledger.Transaction, error) {
	txns, err := client.Transactions(ctx, "code:"+fid)
	if err != nil {
		return hledger.Transaction{}, fmt.Errorf("journal: update: lookup fid %q: %w", fid, err)
	}
	switch len(txns) {
	case 0:
		return hledger.Transaction{}, fmt.Errorf("journal: update: no transaction found with fid %q: %w", fid, ErrNotFound)
	case 1:
		// expected
	default:
		return hledger.Transaction{}, fmt.Errorf("journal: update: fid %q matched %d transactions (corrupt journal — run audit)", fid, len(txns))
	}

	t := txns[0]
	if len(t.SourcePos) == 0 || t.SourcePos[0].File == "" {
		return hledger.Transaction{}, fmt.Errorf("journal: update: fid %q has no source position", fid)
	}
	src := &SourceLocation{File: t.SourcePos[0].File, Line: t.SourcePos[0].Line}

	input, err := InputFromTransaction(t)
	if err != nil {
		return hledger.Transaction{}, fmt.Errorf("journal: update: %w", err)
	}

	// Apply requested changes.
	input.Description = description
	if comment != nil {
		input.Comment = *comment
	}
	if tags != nil {
		if err := input.ReplaceTags(tags); err != nil {
			return hledger.Transaction{}, fmt.Errorf("journal: update: fid %q: %w", fid, err)
		}
	}
	if err := checkPostingsStated(input.Postings, postings); err != nil {
		return hledger.Transaction{}, fmt.Errorf("journal: update: fid %q: %w", fid, err)
	}
	input.Postings = postings
	if newDate != "" {
		parsedDate, parseErr := time.Parse("2006-01-02", newDate)
		if parseErr != nil {
			return hledger.Transaction{}, fmt.Errorf("journal: update: invalid date %q: must be YYYY-MM-DD: %w", newDate, ErrInvalidDate)
		}
		input.Date = parsedDate
	}
	if newStatus != "" && t.Status != newStatus {
		input.Status = newStatus
	}

	if _, err := WriteTransaction(ctx, client, dataDir, input, src); err != nil {
		return hledger.Transaction{}, fmt.Errorf("journal: update: write: %w", err)
	}

	updated, err := client.Transactions(ctx, "code:"+fid)
	if err != nil {
		return hledger.Transaction{}, fmt.Errorf("journal: update: re-fetch fid %q: %w", fid, err)
	}
	if len(updated) != 1 {
		return hledger.Transaction{}, fmt.Errorf("journal: update: re-fetch fid %q returned %d transactions", fid, len(updated))
	}

	slogctx.FromContext(ctx).Info("journal: transaction updated", "fid", fid)
	return updated[0], nil
}

// checkPostingsStated returns ErrWouldLoseData if old has virtual or marked
// postings and one of its replacements leaves Type or Status empty: a client
// that doesn't know about them would otherwise turn virtual postings into real
// ones (which still balance, so hledger accepts them) or drop the marks.
func checkPostingsStated(old, replacements []PostingInput) error {
	var virtual, marked bool
	for _, p := range old {
		virtual = virtual || p.Type != hledger.RealPosting
		marked = marked || p.Status != hledger.StatusUnmarked
	}
	for i, p := range replacements {
		if virtual && p.Type == "" {
			return fmt.Errorf("%w: the transaction has virtual postings, so every posting must state its type; posting %d (%s) does not", ErrWouldLoseData, i, p.Account)
		}
		if marked && p.Status == "" {
			return fmt.Errorf("%w: the transaction has postings with their own status, so every posting must state its status (empty for none); posting %d (%s) does not", ErrWouldLoseData, i, p.Account)
		}
	}
	return nil
}
