package ledger

import (
	"cmp"
	"context"
	"maps"
	"regexp"
	"slices"
	"strings"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/accountkind"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// creditGroup holds the credit limits set in one commodity.
type creditGroup struct {
	limits   map[string]accountkind.Limit // by the account the limit is set on
	accounts map[string]string            // open account → the account its limit is set on
}

// GetCreditUtilization compares what is owed with the credit limits.
//
// The accounts are picked in Go rather than with tag:float-credit-limit, which
// also matches a limit that is empty or can't be parsed: their balances would
// count as used against no limit. hledger does the valuation and the total,
// once per commodity that limits are set in.
func (h *Handler) GetCreditUtilization(ctx context.Context, _ *connect.Request[floatv1.GetCreditUtilizationRequest]) (*connect.Response[floatv1.GetCreditUtilizationResponse], error) {
	nodes, err := cachedAccounts(ctx, h.cache, h.hl)
	if err != nil {
		return nil, rpcErr(ctx, err, "hledger accounts failed")
	}
	closed, err := cachedClosedAccounts(ctx, h.cache, h.hl)
	if err != nil {
		return nil, rpcErr(ctx, err, "hledger closed accounts failed")
	}
	decls, err := journal.ListAccountDeclarations(h.dataDir)
	if err != nil {
		return nil, rpcErr(ctx, err, "list account declarations failed")
	}

	metadata := accountkind.NewResolver(decls)
	groups := map[string]*creditGroup{}
	for _, n := range nodes {
		if n.Type != hledger.AccountTypeLiability || closed[n.FullName] {
			continue
		}
		m := metadata.Resolve(n.FullName)
		if m.CreditLimit == nil {
			continue
		}
		g := groups[m.CreditLimit.Commodity]
		if g == nil {
			g = &creditGroup{limits: map[string]accountkind.Limit{}, accounts: map[string]string{}}
			groups[m.CreditLimit.Commodity] = g
		}
		g.limits[m.CreditLimitAccount] = *m.CreditLimit
		g.accounts[n.FullName] = m.CreditLimitAccount
	}

	resp := &floatv1.GetCreditUtilizationResponse{}
	for _, commodity := range slices.SortedFunc(maps.Keys(groups), usdFirst) {
		g := groups[commodity]
		report, err := cachedBalancesValued(ctx, h.cache, h.hl, "now,"+commodity, hledger.BalanceOpts{}, []string{exactAccountsQuery(slices.Sorted(maps.Keys(g.accounts)))})
		if err != nil {
			return nil, rpcErr(ctx, err, "hledger credit balances failed")
		}
		resp.Utilization = append(resp.Utilization, g.toProto(commodity, report))
	}
	return connect.NewResponse(resp), nil
}

func usdFirst(a, b string) int {
	rank := func(c string) int {
		if c == "USD" {
			return 0
		}
		return 1
	}
	return cmp.Or(cmp.Compare(rank(a), rank(b)), strings.Compare(a, b))
}

// exactAccountsQuery is an hledger query for the postings of the given accounts,
// without their sub-accounts. hledger ignores case in queries.
func exactAccountsQuery(accounts []string) string {
	quoted := make([]string, len(accounts))
	for i, a := range accounts {
		quoted[i] = regexp.QuoteMeta(a)
	}
	return "acct:^(" + strings.Join(quoted, "|") + ")$"
}

func (g *creditGroup) toProto(commodity string, report *hledger.BalanceReport) *floatv1.CreditUtilization {
	lines := make(map[string]*floatv1.CreditLine, len(g.limits))
	for account, limit := range g.limits {
		lines[account] = &floatv1.CreditLine{Account: account, Limit: toProtoCreditLimit(&limit)}
	}
	for _, row := range report.Rows {
		if line := lines[g.accounts[row.FullName]]; line != nil {
			line.Accounts = append(line.Accounts, &floatv1.CreditLineAccount{Account: row.FullName, Used: toProtoOwed(row.Amounts)})
		}
	}
	out := &floatv1.CreditUtilization{
		Limit: &floatv1.Amount{Commodity: commodity, Quantity: accountkind.SumLimits(slices.Collect(maps.Values(g.limits)))},
		Used:  toProtoOwed(report.Total),
	}
	for _, account := range slices.Sorted(maps.Keys(lines)) {
		out.Lines = append(out.Lines, lines[account])
	}
	return out
}

// toProtoOwed turns a liability balance, negative in `hledger bal`, into a
// positive amount owed.
func toProtoOwed(amounts []hledger.Amount) []*floatv1.Amount {
	var out []*floatv1.Amount
	for _, a := range amounts {
		if a.Quantity.DecimalMantissa == 0 {
			continue
		}
		out = append(out, &floatv1.Amount{Commodity: a.Commodity, Quantity: a.Quantity.Neg().Format()})
	}
	return out
}
