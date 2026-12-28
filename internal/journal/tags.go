package journal

import (
	"fmt"
	"slices"
	"strings"
)

// A tag may occur more than once on a transaction ("p:1, p:2"). The API and
// TransactionInput.Tags show only the last value, so the methods here make sure
// an edit made through that view can't drop the others unnoticed.

// tagValues returns every value to write for a key in t.Tags.
func (t *TransactionInput) tagValues(key string) []string {
	if vals := t.repeatedTags[key]; len(vals) > 0 && vals[len(vals)-1] == t.Tags[key] {
		return vals
	}
	return []string{t.Tags[key]}
}

// AddTag sets the tag key to value. If key is repeated, value is added to its
// values instead, unless it is already one of them.
func (t *TransactionInput) AddTag(key, value string) {
	if t.Tags == nil {
		t.Tags = make(map[string]string)
	}
	if vals := t.repeatedTags[key]; len(vals) > 0 {
		if slices.Contains(vals, value) {
			return
		}
		t.repeatedTags[key] = append(vals, value)
	}
	t.Tags[key] = value
}

// RemoveTag removes every value of the tag key.
func (t *TransactionInput) RemoveTag(key string) {
	delete(t.Tags, key)
	delete(t.repeatedTags, key)
}

// ReplaceTags makes tags the complete set of user-visible tags. A repeated tag
// keeps all its values if tags has the last one (what the API shows), and is
// removed if tags doesn't have the key. Any other value for it is refused with
// ErrWouldLoseData, since it is unclear what should happen to the rest.
func (t *TransactionInput) ReplaceTags(tags map[string]string) error {
	for key, vals := range t.repeatedTags {
		v, ok := tags[key]
		if !ok {
			delete(t.repeatedTags, key)
			continue
		}
		if v != vals[len(vals)-1] {
			return fmt.Errorf("%w: tag %q has %d values (%s), so it can't be changed to %q; remove the tag first, then set it",
				ErrWouldLoseData, key, len(vals), strings.Join(vals, ", "), v)
		}
	}
	t.Tags = tags
	return nil
}
