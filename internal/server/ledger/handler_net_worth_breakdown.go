package ledger

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/accountkind"
	"github.com/brendanv/float/internal/hledger"
)

// Most periods one GetNetWorthBreakdown call may ask for: over a year of days,
// over 7 years of weeks, 100 years of months.
const (
	maxBreakdownDaysOrWeeks = 400
	maxBreakdownMonths      = 1200
)

func fromProtoInterval(i floatv1.ReportInterval) (hledger.Interval, error) {
	switch i {
	case floatv1.ReportInterval_REPORT_INTERVAL_UNSPECIFIED, floatv1.ReportInterval_REPORT_INTERVAL_MONTH:
		return hledger.IntervalMonth, nil
	case floatv1.ReportInterval_REPORT_INTERVAL_WEEK:
		return hledger.IntervalWeek, nil
	case floatv1.ReportInterval_REPORT_INTERVAL_DAY:
		return hledger.IntervalDay, nil
	default:
		return "", fmt.Errorf("unknown interval %d", i)
	}
}

// checkBreakdownRange rejects invalid ranges and those with too many periods.
// An open bound is the journal's own first or last date. For months that is
// acceptable, but the other bound must be within reach of today.
func checkBreakdownRange(begin, end string, interval hledger.Interval, today time.Time) error {
	if err := hledger.ValidateRange(begin, end); err != nil {
		return err
	}
	if interval != hledger.IntervalMonth && (begin == "" || end == "") {
		return fmt.Errorf("begin and end are required for %s periods", interval)
	}
	from, to := today, today
	if begin != "" {
		from, _ = time.Parse(time.DateOnly, begin)
	}
	if end != "" {
		to, _ = time.Parse(time.DateOnly, end)
	}
	days := int(to.Sub(from).Hours() / 24)
	periods, limit := days, maxBreakdownDaysOrWeeks
	switch interval {
	case hledger.IntervalWeek:
		periods = (days + 6) / 7
	case hledger.IntervalMonth:
		periods = 12*(to.Year()-from.Year()) + int(to.Month()-from.Month())
		limit = maxBreakdownMonths
	}
	if periods > limit {
		return fmt.Errorf("range has more than %d %s periods; ask for a shorter range or a longer interval", limit, interval)
	}
	return nil
}

func (h *Handler) GetNetWorthBreakdown(ctx context.Context, req *connect.Request[floatv1.GetNetWorthBreakdownRequest]) (*connect.Response[floatv1.GetNetWorthBreakdownResponse], error) {
	begin, end := req.Msg.Begin, req.Msg.End
	interval, err := fromProtoInterval(req.Msg.Interval)
	if err == nil {
		err = checkBreakdownRange(begin, end, interval, time.Now())
	}
	if err != nil {
		return nil, connect.NewError(connect.CodeInvalidArgument, err)
	}

	var b *hledger.NetWorthBreakdown
	if interval == hledger.IntervalMonth && canSliceTimeseries(begin, end) {
		b, err = cachedNetWorthBreakdown(ctx, h.cache, h.hl, "", "", interval)
		if err == nil {
			b = sliceNetWorthBreakdown(b, begin, end)
		}
	} else {
		b, err = cachedNetWorthBreakdown(ctx, h.cache, h.hl, begin, end, interval)
	}
	if err != nil {
		return nil, rpcErr(ctx, err, "hledger net worth breakdown failed")
	}
	resp, err := toProtoNetWorthBreakdown(b)
	if err != nil {
		return nil, rpcErr(ctx, err, "convert net worth breakdown failed")
	}
	return connect.NewResponse(resp), nil
}

// sliceNetWorthBreakdown is sliceBalanceSheetTimeseries for the monthly
// full-history breakdown.
func sliceNetWorthBreakdown(b *hledger.NetWorthBreakdown, begin, end string) *hledger.NetWorthBreakdown {
	if begin == "" && end == "" {
		return b
	}
	out := &hledger.NetWorthBreakdown{
		BalanceSheetTimeseries: *sliceBalanceSheetTimeseries(&b.BalanceSheetTimeseries, begin, end),
	}
	if b.Liquid == nil {
		return out
	}
	liquid := make([][]hledger.Amount, len(out.Periods))
	for j, i := range periodSources(b.Periods, out.Periods, true) {
		liquid[j] = pick(b.Liquid, i)
	}
	// hledger has an amount, if only a zero, from the first posting onwards.
	if slices.ContainsFunc(liquid, func(amts []hledger.Amount) bool { return len(amts) > 0 }) {
		out.Liquid = liquid
	}
	return out
}

func toProtoNetWorthBreakdown(b *hledger.NetWorthBreakdown) (*floatv1.GetNetWorthBreakdownResponse, error) {
	resp := &floatv1.GetNetWorthBreakdownResponse{}
	if len(b.Periods) == 1 && b.Periods[0] == "" {
		return resp, nil // empty journal and no range: one dateless period
	}
	for i, start := range b.Periods {
		end, err := time.Parse(time.DateOnly, b.PeriodEnds[i])
		if err != nil {
			return nil, fmt.Errorf("period %s has no end date: %w", start, err)
		}
		resp.Periods = append(resp.Periods, &floatv1.NetWorthPeriod{
			StartDate: start,
			AsOfDate:  end.AddDate(0, 0, -1).Format(time.DateOnly),
		})
	}
	for _, sub := range b.Subreports {
		var section floatv1.AccountSection
		switch sub.Name {
		case "Assets":
			section = floatv1.AccountSection_ACCOUNT_SECTION_ASSETS
			resp.Assets = toProtoAmountLists(sub.Totals)
		case "Liabilities":
			section = floatv1.AccountSection_ACCOUNT_SECTION_LIABILITIES
			resp.Liabilities = toProtoAmountLists(sub.Totals)
		default:
			return nil, errors.New("unexpected balance sheet section " + sub.Name)
		}
		for _, row := range slices.SortedStableFunc(slices.Values(sub.Rows), compareKindRows) {
			resp.Rows = append(resp.Rows, &floatv1.NetWorthBreakdownRow{
				Section:          section,
				Kind:             row.Name,
				PerPeriodAmounts: toProtoAmountLists(row.Amounts),
			})
		}
	}
	resp.NetWorth = toProtoAmountLists(b.NetWorth)
	resp.HasLiquidAccounts = b.Liquid != nil
	liquid := b.Liquid
	if liquid == nil {
		liquid = make([][]hledger.Amount, len(b.Periods))
	}
	resp.LiquidNetWorth = toProtoAmountLists(liquid)
	return resp, nil
}

// compareKindRows sorts catalog kinds in display order, then other tag values
// by name, then accounts without a kind.
func compareKindRows(a, b hledger.BSRow) int {
	kinds := accountkind.Catalog()
	rank := func(slug string) int {
		if slug == "" {
			return len(kinds) + 1
		}
		if i := slices.IndexFunc(kinds, func(k accountkind.Kind) bool { return k.Slug == slug }); i >= 0 {
			return i
		}
		return len(kinds)
	}
	return cmp.Or(cmp.Compare(rank(a.Name), rank(b.Name)), cmp.Compare(a.Name, b.Name))
}
