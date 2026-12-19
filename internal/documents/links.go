package documents

import (
	"slices"
	"strings"

	"github.com/brendanv/float/internal/hledger"
)

// LinkMetaKey is the hidden transaction tag that links a transaction to
// documents: `; float-docs:abc12345 def67890`. Its value is a SPACE-separated
// list of document IDs (an hledger tag value ends at a comma), sorted and
// without duplicates. Query linked transactions with `tag:float-docs=<id>`.
const LinkMetaKey = hledger.HiddenMetaPrefix + "docs"

// ParseLinks parses a LinkMetaKey tag value into document IDs. Extra
// whitespace is tolerated, invalid IDs are dropped, and the result is sorted
// and deduplicated. Returns nil when there are no valid IDs.
func ParseLinks(value string) []string {
	var ids []string
	for _, f := range strings.Fields(value) {
		if ValidID(f) {
			ids = append(ids, f)
		}
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

// FormatLinks formats document IDs as a LinkMetaKey tag value: valid IDs
// only, sorted, deduplicated and space-joined.
func FormatLinks(ids []string) string {
	return strings.Join(ParseLinks(strings.Join(ids, " ")), " ")
}

// Links returns the document IDs linked from a transaction's FloatMeta.
func Links(meta map[string]string) []string {
	return ParseLinks(meta[LinkMetaKey])
}

// AddLink adds id to the LinkMetaKey entry of a transaction's FloatMeta map
// and reports whether the map changed. meta must be non-nil unless the call
// is a no-op (invalid or already-linked id). Invalid IDs are ignored.
func AddLink(meta map[string]string, id string) bool {
	if !ValidID(id) {
		return false
	}
	ids := Links(meta)
	if slices.Contains(ids, id) {
		return false
	}
	meta[LinkMetaKey] = FormatLinks(append(ids, id))
	return true
}

// RemoveLink removes id from the LinkMetaKey entry of a transaction's
// FloatMeta map and reports whether the map changed. The key is deleted when
// no links remain. A nil map is a no-op.
func RemoveLink(meta map[string]string, id string) bool {
	raw, ok := meta[LinkMetaKey]
	if !ok {
		return false
	}
	ids := ParseLinks(raw)
	kept := slices.DeleteFunc(slices.Clone(ids), func(s string) bool { return s == id })
	if len(kept) == len(ids) {
		return false
	}
	if len(kept) == 0 {
		delete(meta, LinkMetaKey)
	} else {
		meta[LinkMetaKey] = FormatLinks(kept)
	}
	return true
}
