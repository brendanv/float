package journal

import (
	"context"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"

	"github.com/brendanv/float/internal/hledger"
)

// CostInput represents a cost annotation on a posting (@ or @@).
type CostInput struct {
	Commodity string
	Quantity  string
	IsTotal   bool // false = per-unit (@), true = total (@@)
}

// BalanceAssertionInput represents an hledger balance assertion on a posting.
// Inclusive==true renders as =* (subaccount-inclusive); Total==true renders
// as == (sole-commodity total). Both false is the simple = form, which is
// the only variant exposed via the gRPC API. The full struct is preserved
// internally so that operations that round-trip postings (ModifyTags,
// UpdateTransactionStatus, etc.) don't destroy assertions written by hand.
type BalanceAssertionInput struct {
	Commodity string
	Quantity  string
	Inclusive bool
	Total     bool
}

type CostBasisInput struct {
	Date      string
	Label     string
	Commodity string
	Quantity  string
}

// PostingInput represents one leg of a transaction.
type PostingInput struct {
	Account          string                 // e.g. "expenses:shopping"
	Commodity        string                 // e.g. "USD", "AAPL"; empty = auto-balance posting
	Quantity         string                 // e.g. "45.00"; empty = auto-balance posting
	Comment          string                 // optional inline comment text (without "; " prefix)
	Cost             *CostInput             // optional cost annotation
	CostBasis        *CostBasisInput        // optional lot selector / cost basis
	BalanceAssertion *BalanceAssertionInput // optional balance assertion (= / =* / == / ==*)

	// Type is hledger.RealPosting, VirtualPosting or BalancedVirtualPosting;
	// the latter two put brackets around Account. Empty means not stated:
	// Account is written as is, and UpdateTransaction refuses it when the
	// transaction has virtual postings.
	Type string
	// Status is the posting's own mark: hledger.StatusUnmarked, StatusPending
	// or StatusCleared. Empty means not stated: no mark is written, and
	// UpdateTransaction refuses it when the transaction has marked postings.
	Status string
}

// TransactionInput represents a transaction to be written.
type TransactionInput struct {
	Date        time.Time
	Date2       time.Time // optional secondary date (DATE=DATE2); zero means none
	Description string
	Comment     string            // optional transaction-level free-text comment (without "; " prefix)
	Tags        map[string]string // optional user-visible tags (keys must NOT have hledger.HiddenMetaPrefix)

	// repeatedTags holds every value, in order, of the tags in Tags that occur
	// more than once; Tags has their last one. Edit the tags of an existing
	// transaction with AddTag, RemoveTag and ReplaceTags, which keep the two
	// in step.
	repeatedTags map[string][]string

	Postings  []PostingInput
	FID       string            // optional; if empty, WriteTransaction mints a new fid
	Status    string            // "", "Pending" (!), or "Cleared" (*); empty means Unmarked
	FloatMeta map[string]string // optional internal metadata; keys must have hledger.HiddenMetaPrefix
}

// postingAmountString builds the hledger amount string for a posting.
// Uses "QUANTITY COMMODITY" format which hledger accepts universally and
// FormatViaHledger will canonicalize to the commodity directive's placement.
// Returns "" for auto-balance postings: no quantity. A commodity without a
// quantity (an editor that kept the commodity when the amount was blanked) is
// still auto-balance; writing it would leave "account  USD", which hledger
// can't parse.
func postingAmountString(p PostingInput) string {
	if p.Quantity == "" {
		return ""
	}
	s := p.Quantity + " " + p.Commodity
	if cb := costBasisString(p.CostBasis); cb != "" {
		s += " " + cb
	}
	if p.Cost != nil {
		op := "@"
		if p.Cost.IsTotal {
			op = "@@"
		}
		s += " " + op + " " + p.Cost.Quantity + " " + p.Cost.Commodity
	}
	return s
}

func costBasisString(cb *CostBasisInput) string {
	if cb == nil {
		return ""
	}
	var parts []string
	if cb.Date != "" {
		parts = append(parts, cb.Date)
	}
	if cb.Label != "" {
		parts = append(parts, `"`+cb.Label+`"`)
	}
	if cb.Quantity != "" || cb.Commodity != "" {
		parts = append(parts, cb.Quantity+" "+cb.Commodity)
	}
	if len(parts) == 0 {
		return ""
	}
	return "{" + strings.Join(parts, ", ") + "}"
}

// postingAssertionString builds the hledger balance-assertion suffix
// (e.g. " = $100", " =* $100", " == $100", " ==* $100"). The leading space
// lets callers concatenate it directly after the amount or account.
// Returns "" when no assertion is set.
func postingAssertionString(p PostingInput) string {
	if p.BalanceAssertion == nil {
		return ""
	}
	op := "="
	if p.BalanceAssertion.Total {
		op = "=="
	}
	if p.BalanceAssertion.Inclusive {
		op += "*"
	}
	return " " + op + " " + p.BalanceAssertion.Quantity + " " + p.BalanceAssertion.Commodity
}

// statusMark returns the hledger mark for a transaction or posting status,
// with a trailing space, or "" if it is unmarked.
func statusMark(status string) string {
	switch status {
	case hledger.StatusPending:
		return "! "
	case hledger.StatusCleared:
		return "* "
	}
	return ""
}

func postingAccountString(p PostingInput) string {
	switch p.Type {
	case hledger.VirtualPosting:
		return "(" + strings.TrimSpace(p.Account) + ")"
	case hledger.BalancedVirtualPosting:
		return "[" + strings.TrimSpace(p.Account) + "]"
	}
	return p.Account
}

// draftFormat renders a TransactionInput + fid as minimal hledger journal text.
// Output is valid for hledger to parse but not canonically formatted.
// Used internally as input to FormatViaHledger.
func draftFormat(tx TransactionInput, fid string) string {
	var b strings.Builder
	date := tx.Date.Format("2006-01-02")
	if !tx.Date2.IsZero() {
		date += "=" + tx.Date2.Format("2006-01-02")
	}
	fmt.Fprintf(&b, "%s %s(%s) %s\n", date, statusMark(tx.Status), fid, tx.Description)
	for _, line := range strings.Split(tx.Comment, "\n") {
		line = strings.TrimSpace(line)
		if line != "" {
			fmt.Fprintf(&b, "    ; %s\n", line)
		}
	}
	if len(tx.Tags) > 0 {
		keys := make([]string, 0, len(tx.Tags))
		for k := range tx.Tags {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			for _, v := range tx.tagValues(k) {
				fmt.Fprintf(&b, "    ; %s:%s\n", k, v)
			}
		}
	}
	if len(tx.FloatMeta) > 0 {
		keys := make([]string, 0, len(tx.FloatMeta))
		for k := range tx.FloatMeta {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		for _, k := range keys {
			fmt.Fprintf(&b, "    ; %s:%s\n", k, tx.FloatMeta[k])
		}
	}
	for _, p := range tx.Postings {
		amtStr := postingAmountString(p)
		// assertStr is "" or starts with a space (e.g. " = $100").
		// hledger requires the assertion to appear directly after the
		// amount and BEFORE any inline comment.
		assertStr := postingAssertionString(p)
		head := "    " + statusMark(p.Status) + postingAccountString(p)
		if amtStr != "" {
			head += "  " + amtStr
		}
		head += assertStr
		// A multi-line posting comment continues on following lines indented
		// deeper than the posting, as hledger reports it (pcomment "a\nb\n").
		var commentLines []string
		for _, line := range strings.Split(p.Comment, "\n") {
			if line = strings.TrimSpace(line); line != "" {
				commentLines = append(commentLines, line)
			}
		}
		if len(commentLines) > 0 {
			fmt.Fprintf(&b, "%s  ; %s\n", head, commentLines[0])
			for _, line := range commentLines[1:] {
				fmt.Fprintf(&b, "      ; %s\n", line)
			}
		} else {
			fmt.Fprintf(&b, "%s\n", head)
		}
	}
	return b.String()
}

// BatchFormatViaHledger formats multiple transactions in a single hledger subprocess call.
// Returns canonical hledger-formatted text for each transaction in the same order as inputs.
// Each returned string ends with "\n\n" (same format as FormatViaHledger).
func BatchFormatViaHledger(ctx context.Context, client *hledger.Client, inputs []TransactionInput, fids []string) ([]string, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	if len(inputs) != len(fids) {
		return nil, fmt.Errorf("journal: BatchFormatViaHledger: inputs/fids length mismatch")
	}

	var all strings.Builder
	for i, tx := range inputs {
		all.WriteString(draftFormat(tx, fids[i]))
		all.WriteString("\n") // blank line between transactions
	}

	f, err := os.CreateTemp("", "float-batch-*.journal")
	if err != nil {
		return nil, fmt.Errorf("journal: create temp file: %w", err)
	}
	tmpPath := f.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := f.WriteString(all.String()); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("journal: write temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("journal: close temp file: %w", err)
	}

	out, err := client.PrintText(ctx, tmpPath)
	if err != nil {
		return nil, fmt.Errorf("journal: batch format via hledger: %w", err)
	}

	// Split output into per-transaction blocks. hledger print separates
	// transactions with exactly one blank line; transactions never contain
	// internal blank lines.
	var result []string
	for _, block := range strings.Split(strings.TrimRight(out, "\n"), "\n\n") {
		block = strings.TrimSpace(block)
		if block != "" {
			result = append(result, block+"\n\n")
		}
	}

	if len(result) != len(inputs) {
		return nil, fmt.Errorf("journal: batch format: expected %d transactions, got %d", len(inputs), len(result))
	}
	return result, nil
}

// InputError reports which TransactionInput in a batch hledger rejected.
type InputError struct {
	Index int // position in the inputs slice
	Err   error
}

func (e *InputError) Error() string { return fmt.Sprintf("transaction %d: %v", e.Index, e.Err) }
func (e *InputError) Unwrap() error { return e.Err }

// ParseInputs renders inputs as draft journal text and parses them with hledger
// in a single subprocess, returning one hledger.Transaction per input in order,
// with amounts hledger inferred (auto-balanced postings) filled in. Nothing is
// written to the data directory. The FIDs of the returned transactions are
// throwaway placeholders.
//
// If hledger rejects the batch, each input is parsed on its own to find the
// first invalid one, and an *InputError naming its index is returned.
func ParseInputs(ctx context.Context, client *hledger.Client, inputs []TransactionInput) ([]hledger.Transaction, error) {
	if len(inputs) == 0 {
		return nil, nil
	}
	txns, err := parseDrafts(ctx, client, inputs)
	if err == nil {
		if len(txns) != len(inputs) {
			return nil, fmt.Errorf("journal: parse inputs: expected %d transactions, got %d", len(inputs), len(txns))
		}
		return txns, nil
	}
	if len(inputs) > 1 {
		for i := range inputs {
			if _, oneErr := parseDrafts(ctx, client, inputs[i:i+1]); oneErr != nil {
				return nil, &InputError{Index: i, Err: oneErr}
			}
		}
	}
	return nil, &InputError{Index: 0, Err: err}
}

func parseDrafts(ctx context.Context, client *hledger.Client, inputs []TransactionInput) ([]hledger.Transaction, error) {
	var all strings.Builder
	order := make(map[string]int, len(inputs))
	for i, tx := range inputs {
		fid := MintFID()
		for _, dup := order[fid]; dup; _, dup = order[fid] {
			fid = MintFID()
		}
		order[fid] = i
		all.WriteString(draftFormat(tx, fid))
		all.WriteString("\n")
	}

	f, err := os.CreateTemp("", "float-parse-*.journal")
	if err != nil {
		return nil, fmt.Errorf("journal: create temp file: %w", err)
	}
	tmpPath := f.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := f.WriteString(all.String()); err != nil {
		_ = f.Close()
		return nil, fmt.Errorf("journal: write temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return nil, fmt.Errorf("journal: close temp file: %w", err)
	}
	parsed, err := client.ParseJournalFile(ctx, tmpPath)
	if err != nil {
		return nil, err
	}
	if len(parsed) != len(inputs) {
		return parsed, nil
	}
	out := make([]hledger.Transaction, len(inputs))
	for _, t := range parsed {
		i, ok := order[t.FID]
		if !ok {
			return nil, fmt.Errorf("journal: parse inputs: unexpected transaction code %q", t.FID)
		}
		out[i] = t
	}
	return out, nil
}

// FormatViaHledger writes tx to a temp file, runs `hledger print -f <tmpfile>`,
// and returns the canonical hledger-formatted output.
func FormatViaHledger(ctx context.Context, client *hledger.Client, tx TransactionInput, fid string) (string, error) {
	draft := draftFormat(tx, fid)

	f, err := os.CreateTemp("", "float-txn-*.journal")
	if err != nil {
		return "", fmt.Errorf("journal: create temp file: %w", err)
	}
	tmpPath := f.Name()
	defer func() { _ = os.Remove(tmpPath) }()

	if _, err := f.WriteString(draft); err != nil {
		_ = f.Close()
		return "", fmt.Errorf("journal: write temp file: %w", err)
	}
	if err := f.Close(); err != nil {
		return "", fmt.Errorf("journal: close temp file: %w", err)
	}

	out, err := client.PrintText(ctx, tmpPath)
	if err != nil {
		return "", fmt.Errorf("journal: format via hledger: %w", err)
	}
	return out, nil
}
