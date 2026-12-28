package ledger

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/accountkind"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/txlock"
)

func (h *Handler) ListAccountKinds(context.Context, *connect.Request[floatv1.ListAccountKindsRequest]) (*connect.Response[floatv1.ListAccountKindsResponse], error) {
	var kinds []*floatv1.AccountKind
	for _, k := range accountkind.Catalog() {
		kinds = append(kinds, &floatv1.AccountKind{
			Slug:          k.Slug,
			Label:         k.Label,
			Section:       toProtoAccountSection(k.Section),
			DefaultLiquid: k.DefaultLiquid,
		})
	}
	return connect.NewResponse(&floatv1.ListAccountKindsResponse{Kinds: kinds}), nil
}

// accountMetadataWrite is a validated AccountMetadataUpdate: the tags to write
// and what they require of the account's type.
type accountMetadataWrite struct {
	account string
	tags    journal.AccountMetadata
	kind    accountkind.Kind // zero unless a kind is being set
}

// parseAccountMetadataUpdate checks everything about an update that doesn't
// depend on the journal. Its error is a description for the client.
func parseAccountMetadataUpdate(u *floatv1.AccountMetadataUpdate) (accountMetadataWrite, error) {
	w := accountMetadataWrite{account: strings.TrimSpace(u.GetAccount())}
	if err := journal.ValidateAccountName(w.account); err != nil {
		return w, err
	}
	liquidTag := func(liquid bool) *string {
		v := hledger.LiquidNo
		if liquid {
			v = hledger.LiquidYes
		}
		return &v
	}
	if u.Kind != nil {
		w.tags.Kind = u.Kind
		if *u.Kind == "" {
			// The liquidity normally came with the kind, so it goes with it.
			w.tags.Liquid = new(string)
		} else {
			kind, ok := accountkind.Lookup(*u.Kind)
			if !ok {
				return w, fmt.Errorf("%s: unknown account kind %q", w.account, *u.Kind)
			}
			w.kind = kind
			// Written out so hledger reports can total liquid accounts.
			w.tags.Liquid = liquidTag(kind.DefaultLiquid)
		}
	}
	if u.Liquidity != nil {
		switch *u.Liquidity {
		case floatv1.Liquidity_LIQUIDITY_UNSPECIFIED:
			w.tags.Liquid = new(string)
		case floatv1.Liquidity_LIQUIDITY_LIQUID:
			w.tags.Liquid = liquidTag(true)
		case floatv1.Liquidity_LIQUIDITY_NOT_LIQUID:
			w.tags.Liquid = liquidTag(false)
		default:
			return w, fmt.Errorf("%s: unknown liquidity %d", w.account, *u.Liquidity)
		}
	}
	if l := u.CreditLimit; l != nil {
		value := ""
		if strings.TrimSpace(l.Quantity) != "" {
			limit, err := accountkind.ParseLimit(l.Quantity, l.Commodity)
			if err != nil {
				return w, fmt.Errorf("%s: %w", w.account, err)
			}
			value = limit.String()
		}
		w.tags.CreditLimit = &value
	}
	return w, nil
}

// checkSection verifies that the values being set (not cleared) fit an account
// in the given section.
func (w accountMetadataWrite) checkSection(section accountkind.Section) error {
	isSet := func(v *string) bool { return v != nil && *v != "" }
	switch {
	case w.kind.Slug != "" && w.kind.Section != section:
		return fmt.Errorf("%s: %q can only be set on accounts under %s", w.account, w.kind.Slug, w.kind.Section)
	case isSet(w.tags.CreditLimit) && section != accountkind.SectionLiabilities:
		return fmt.Errorf("%s: only liability accounts can have a credit limit", w.account)
	case isSet(w.tags.Liquid) && section == accountkind.SectionNone:
		return fmt.Errorf("%s: only asset and liability accounts can be liquid", w.account)
	}
	return nil
}

func (h *Handler) UpdateAccountMetadata(ctx context.Context, req *connect.Request[floatv1.UpdateAccountMetadataRequest]) (*connect.Response[floatv1.UpdateAccountMetadataResponse], error) {
	invalid := func(err error) error { return connect.NewError(connect.CodeInvalidArgument, err) }
	if len(req.Msg.Updates) == 0 {
		return nil, invalid(errors.New("at least one update is required"))
	}
	writes := make([]accountMetadataWrite, len(req.Msg.Updates))
	seen := make(map[string]bool, len(writes))
	for i, u := range req.Msg.Updates {
		w, err := parseAccountMetadataUpdate(u)
		if err != nil {
			return nil, invalid(err)
		}
		if seen[w.account] {
			return nil, invalid(fmt.Errorf("%s: more than one update for the same account", w.account))
		}
		seen[w.account] = true
		writes[i] = w
	}

	msg := fmt.Sprintf("update account type: %s", writes[0].account)
	if len(writes) > 1 {
		msg = fmt.Sprintf("update account types: %d accounts", len(writes))
	}
	err := h.lock.Do(ctx, msg, func() error {
		changed := false
		for _, w := range writes {
			c, err := journal.SetAccountMetadata(h.dataDir, w.account, w.tags)
			if err != nil {
				return err
			}
			changed = changed || c
		}
		// Ask hledger for the account types after the write: an account that
		// was only declared by it has a type then too. An error reverts it.
		nodes, err := h.hl.Accounts(ctx, false)
		if err != nil {
			return err
		}
		sections := make(map[string]accountkind.Section, len(nodes))
		for _, n := range nodes {
			sections[n.FullName] = accountkind.SectionOf(n.Type)
		}
		for _, w := range writes {
			if err := w.checkSection(sections[w.account]); err != nil {
				return invalid(err)
			}
		}
		if !changed {
			return txlock.ErrNoChanges
		}
		return nil
	})
	if err != nil {
		var ce *connect.Error
		if errors.As(err, &ce) {
			return nil, ce
		}
		return nil, rpcErr(ctx, err, "update account metadata failed", "accounts", len(writes))
	}
	return connect.NewResponse(&floatv1.UpdateAccountMetadataResponse{}), nil
}
