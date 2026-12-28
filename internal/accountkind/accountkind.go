// Package accountkind classifies asset and liability accounts: the fixed
// catalog of kinds (cash, mortgage, ...), whether an account counts as liquid,
// and credit limits. The values are tags on `account` directives
// (hledger.KindAccountTag and friends); this package resolves which value
// applies to an account the way hledger does, so labels in the UI agree with
// reports hledger builds with `--pivot float-kind`. It never sums balances.
package accountkind

import (
	"strings"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// Section is the side of the balance sheet a kind belongs to.
type Section int

const (
	SectionNone Section = iota // neither, e.g. an expense account
	SectionAssets
	SectionLiabilities
)

func (s Section) String() string {
	switch s {
	case SectionAssets:
		return "assets"
	case SectionLiabilities:
		return "liabilities"
	default:
		return "none"
	}
}

// SectionOf returns the section of an account with the given hledger type.
// Cash is a subtype of asset.
func SectionOf(t hledger.AccountType) Section {
	switch t {
	case hledger.AccountTypeAsset, hledger.AccountTypeCash:
		return SectionAssets
	case hledger.AccountTypeLiability:
		return SectionLiabilities
	default:
		return SectionNone
	}
}

// Kind is one entry of the catalog.
type Kind struct {
	Slug          string // stored in the float-kind tag, e.g. "real-estate"
	Label         string // shown to the user, e.g. "Real estate"
	Section       Section
	DefaultLiquid bool // liquidity written when the kind is set without one
}

// catalog is in display order. Slugs are stored in journals, so an existing
// one must keep its meaning.
var catalog = []Kind{
	{"cash", "Cash", SectionAssets, true},
	{"investments", "Investments", SectionAssets, true},
	{"retirement", "Retirement", SectionAssets, false},
	{"real-estate", "Real estate", SectionAssets, false},
	{"vehicle", "Vehicle", SectionAssets, false},
	{"other-asset", "Other asset", SectionAssets, false},
	{"credit-card", "Credit card", SectionLiabilities, true},
	{"mortgage", "Mortgage", SectionLiabilities, false},
	{"auto-loan", "Auto loan", SectionLiabilities, false},
	{"student-loan", "Student loan", SectionLiabilities, false},
	{"other-debt", "Other debt", SectionLiabilities, false},
}

// Catalog returns every kind in display order, assets first.
func Catalog() []Kind {
	return append([]Kind(nil), catalog...)
}

// Lookup returns the kind with the given slug.
func Lookup(slug string) (Kind, bool) {
	for _, k := range catalog {
		if k.Slug == slug {
			return k, true
		}
	}
	return Kind{}, false
}

// Metadata is what applies to an account, whether set on it or inherited.
type Metadata struct {
	// Kind is the float-kind tag as written, "" if unclassified. A hand-edited
	// journal may hold a slug that is not in the catalog.
	Kind string
	// Liquid is true only for float-liquid: yes. An account without the tag is
	// not liquid.
	Liquid bool
	// CreditLimit is nil if there is no limit or it can't be parsed.
	CreditLimit *Limit
	// CreditLimitAccount is the account CreditLimit is set on: the account
	// itself or an ancestor, whose sub-accounts then share the limit. "" if
	// CreditLimit is nil.
	CreditLimitAccount string
}

// Resolver looks up the metadata that applies to an account.
type Resolver struct {
	declared map[string]journal.AccountMetadata
}

// NewResolver builds a Resolver over the declarations in accounts.journal.
func NewResolver(decls []journal.AccountDeclaration) *Resolver {
	r := &Resolver{declared: make(map[string]journal.AccountMetadata, len(decls))}
	for _, d := range decls {
		m := r.declared[d.Name]
		// hledger merges repeated declarations of an account; the first value
		// of a tag wins.
		m.Kind = firstSet(m.Kind, d.Kind)
		m.Liquid = firstSet(m.Liquid, d.Liquid)
		m.CreditLimit = firstSet(m.CreditLimit, d.CreditLimit)
		r.declared[d.Name] = m
	}
	return r
}

// Resolve returns the metadata that applies to account. Each tag is resolved
// on its own: the account's own value wins, else its nearest ancestor's. A tag
// that is present but empty also overrides an ancestor's.
func (r *Resolver) Resolve(account string) Metadata {
	var m journal.AccountMetadata
	var limitAccount string
	for name := account; ; {
		d := r.declared[name]
		m.Kind = firstSet(m.Kind, d.Kind)
		m.Liquid = firstSet(m.Liquid, d.Liquid)
		if m.CreditLimit == nil && d.CreditLimit != nil {
			m.CreditLimit, limitAccount = d.CreditLimit, name
		}
		i := strings.LastIndexByte(name, ':')
		if i < 0 {
			break
		}
		name = name[:i]
	}
	out := Metadata{Liquid: IsLiquid(m.Liquid)}
	if m.Kind != nil {
		out.Kind = *m.Kind
	}
	if m.CreditLimit != nil {
		if out.CreditLimit = ParseLimitTag(*m.CreditLimit); out.CreditLimit != nil {
			out.CreditLimitAccount = limitAccount
		}
	}
	return out
}

// IsLiquid reports whether a float-liquid tag value (nil if absent) counts as
// liquid.
func IsLiquid(value *string) bool {
	return value != nil && *value == hledger.LiquidYes
}

func firstSet(a, b *string) *string {
	if a != nil {
		return a
	}
	return b
}
