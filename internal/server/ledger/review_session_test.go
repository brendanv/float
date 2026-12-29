package ledger_test

import (
	"slices"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	serverledger "github.com/brendanv/float/internal/server/ledger"
)

func inSession[T any](id string, msg *T) *connect.Request[T] {
	req := connect.NewRequest(msg)
	req.Header().Set(serverledger.ReviewSessionHeader, id)
	return req
}

func TestReviewSession(t *testing.T) {
	c, dir := undoClient(t, 805)
	fids := listFids(t, c)[:3]
	before := journalText(t, dir)

	snapshots := func() []string {
		t.Helper()
		resp, err := c.ListSnapshots(t.Context(), connect.NewRequest(&floatv1.ListSnapshotsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, s := range resp.Msg.Snapshots {
			if s.Message == "seed" {
				break
			}
			out = append(out, strings.TrimSpace(s.Message))
		}
		return out
	}
	var reviewed string // the last tag's ReviewedTrailer
	tag := func(session, fid, key string) string {
		t.Helper()
		resp, err := c.BulkEditTransactions(t.Context(), inSession(session, &floatv1.BulkEditTransactionsRequest{
			Fids: []string{fid},
			Operations: []*floatv1.BulkEditOperation{{Operation: &floatv1.BulkEditOperation_AddTag{
				AddTag: &floatv1.AddTagOperation{Key: key, Value: "1"},
			}}},
		}))
		if err != nil {
			t.Fatal(err)
		}
		reviewed = resp.Trailer().Get(serverledger.ReviewedTrailer)
		return resp.Trailer().Get(serverledger.SnapshotTrailer)
	}

	first := tag("s1", fids[0], "one")
	last := tag("s1", fids[1], "two")
	if reviewed != "2" {
		t.Errorf("%s = %q, want 2", serverledger.ReviewedTrailer, reviewed)
	}
	if got, want := snapshots(), []string{"review 2 transactions"}; !slices.Equal(got, want) {
		t.Fatalf("snapshots = %q, want %q", got, want)
	}

	// The snapshot of an earlier write is gone; the newest undoes them all.
	_, err := c.UndoSnapshot(t.Context(), connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: first}))
	if connect.CodeOf(err) != connect.CodeFailedPrecondition {
		t.Errorf("undo of a replaced snapshot: %v, want FailedPrecondition", err)
	}
	if _, err := c.UndoSnapshot(t.Context(), connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: last})); err != nil {
		t.Fatal(err)
	}
	if got := journalText(t, dir); got != before {
		t.Errorf("journal after undoing the session:\n%s\nwant:\n%s", got, before)
	}

	// A delete is a snapshot of its own, also from the review page.
	tag("s2", fids[0], "one")
	del, err := c.DeleteTransaction(t.Context(), inSession("s2", &floatv1.DeleteTransactionRequest{Fid: fids[2]}))
	if err != nil {
		t.Fatal(err)
	}
	if got := del.Trailer().Get(serverledger.ReviewedTrailer); got != "" {
		t.Errorf("delete: %s = %q, want none", serverledger.ReviewedTrailer, got)
	}
	tag("s2", fids[1], "two")
	if reviewed != "1" {
		t.Errorf("after a delete: %s = %q, want 1", serverledger.ReviewedTrailer, reviewed)
	}
	got := snapshots()
	if len(got) != 5 || !strings.HasPrefix(got[1], "delete transaction") || got[3] != "undo: review 2 transactions" {
		t.Errorf("snapshots = %q, want edit, delete, edit, undo, review", got)
	}
}
