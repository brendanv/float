package txlock

import "context"

// Group makes the writes of one sitting share a snapshot. While the newest
// snapshot is the group's own, its next write is folded into that snapshot
// instead of adding another. Once any other write has made a snapshot, the
// group starts a new one.
type Group struct {
	// ID identifies the group: writes with the same ID belong together.
	ID string
	// Items names what this write changes, e.g. transaction codes.
	Items []string
	// Message is the snapshot's message once it covers more than one write,
	// given the number of distinct items. A single write keeps its own.
	Message func(items int) string
}

type groupKey struct{}

// WithGroup returns a context whose writes belong to g.
func WithGroup(ctx context.Context, g Group) context.Context {
	return context.WithValue(ctx, groupKey{}, g)
}

// openGroup is the snapshot group writes can still be folded into. It is kept
// in memory only: after a restart a group starts a new snapshot.
type openGroup struct {
	id       string
	snapshot string // the group's snapshot, as last amended
	items    map[string]bool
}

// snapshot commits the worktree and returns the snapshot's hash ("" if there
// was nothing to commit). Callers hold l.mu.
func (l *TxLock) snapshot(ctx context.Context, msg string) (string, error) {
	g, ok := ctx.Value(groupKey{}).(Group)
	if !ok || g.ID == "" {
		return l.snap.CommitHash(ctx, msg)
	}

	// The hash decides whether the group is still open: a snapshot made since,
	// inside or outside this lock, moved HEAD.
	head, err := l.snap.Head()
	if err != nil {
		return "", err
	}
	amend := l.group.id == g.ID && l.group.snapshot == head
	items := map[string]bool{}
	if amend {
		for item := range l.group.items {
			items[item] = true
		}
	}
	for _, item := range g.Items {
		items[item] = true
	}

	var hash string
	if amend {
		hash, err = l.snap.AmendHash(ctx, g.Message(len(items)))
	} else {
		hash, err = l.snap.CommitHash(ctx, msg)
	}
	if err != nil {
		return "", err
	}
	if hash != "" {
		l.group = openGroup{id: g.ID, snapshot: hash, items: items}
	}
	return hash, nil
}
