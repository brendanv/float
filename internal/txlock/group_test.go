package txlock_test

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/gitsnap"
	"github.com/brendanv/float/internal/txlock"
)

func TestGroup(t *testing.T) {
	type write struct{ group, item string } // no group: an ordinary write
	tests := []struct {
		name   string
		writes []write
		want   []string // new snapshots, newest first
	}{
		{"one write keeps its message", []write{{"a", "x"}}, []string{"write 0"}},
		{"same group is one snapshot", []write{{"a", "x"}, {"a", "y"}, {"a", "z"}}, []string{"group of 3"}},
		{"items are counted once", []write{{"a", "x"}, {"a", "x"}, {"a", "y"}}, []string{"group of 2"}},
		{"ordinary writes are never folded", []write{{"", ""}, {"", ""}}, []string{"write 1", "write 0"}},
		{"does not fold into an earlier ordinary write", []write{{"", ""}, {"a", "x"}, {"a", "y"}}, []string{"group of 2", "write 0"}},
		{"another write ends the snapshot", []write{{"a", "x"}, {"a", "y"}, {"", ""}, {"a", "z"}, {"a", "x"}}, []string{"group of 2", "write 2", "group of 2"}},
		{"so does another group", []write{{"a", "x"}, {"b", "x"}, {"a", "y"}}, []string{"write 2", "write 1", "write 0"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			lock, snap, dir := mustSnappedTxLock(t)
			before := messages(t, snap)
			for i, w := range tt.writes {
				ctx, r := txlock.WithReceipt(groupCtx(t.Context(), w.group, w.item))
				txn := fmt.Sprintf("\n2026-01-01 t%d\n    expenses:food  1 USD\n    assets:checking\n", i)
				if err := lock.Do(ctx, fmt.Sprintf("write %d", i), addMonthFile(dir, fmt.Sprintf("2026/%02d.journal", i+1), txn)); err != nil {
					t.Fatal(err)
				}
				head, _ := snap.Head()
				if got, ok := r.Undoable(); !ok || got != head {
					t.Errorf("write %d: Undoable() = %q, %v; want HEAD %q", i, got, ok, head)
				}
				if n, ok := r.GroupItems(); ok != (w.group != "") || (ok && n == 0) {
					t.Errorf("write %d: GroupItems() = %d, %v", i, n, ok)
				}
			}
			after := messages(t, snap)
			if got := after[:len(after)-len(before)]; !slices.Equal(got, tt.want) {
				t.Errorf("snapshots = %q, want %q", got, tt.want)
			}
		})
	}
}

func groupCtx(ctx context.Context, id, item string) context.Context {
	if id == "" {
		return ctx
	}
	return txlock.WithGroup(ctx, txlock.Group{
		ID:      id,
		Items:   []string{item},
		Message: func(n int) string { return fmt.Sprintf("group of %d", n) },
	})
}

func messages(t *testing.T, snap *gitsnap.Repo) []string {
	t.Helper()
	snaps, err := snap.List(t.Context(), 0)
	if err != nil {
		t.Fatal(err)
	}
	out := make([]string, len(snaps))
	for i, s := range snaps {
		out[i] = strings.TrimSpace(s.Message)
	}
	return out
}
