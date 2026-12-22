package ledger

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	"github.com/brendanv/float/internal/alphavantage"
	"github.com/brendanv/float/internal/config"
	"github.com/brendanv/float/internal/journal"
	"github.com/brendanv/float/internal/slogctx"
)

const (
	// priceCheckInterval limits each commodity to one request a day. It is a
	// little under 24h so hourly ticks don't push the check later every day.
	priceCheckInterval = 23 * time.Hour
	// defaultPriceFetchDelay keeps the update under Alpha Vantage's free-tier
	// limit of 5 requests a minute.
	defaultPriceFetchDelay = 12 * time.Second
)

var priceUpdateIntervals = map[floatv1.PriceUpdateInterval]string{
	floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_DAILY:    config.PriceUpdateDaily,
	floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_WEEKLY:   config.PriceUpdateWeekly,
	floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_BIWEEKLY: config.PriceUpdateBiweekly,
	floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_MONTHLY:  config.PriceUpdateMonthly,
}

func (h *Handler) ListPriceUpdateSchedules(_ context.Context, _ *connect.Request[floatv1.ListPriceUpdateSchedulesRequest]) (*connect.Response[floatv1.ListPriceUpdateSchedulesResponse], error) {
	cfg := h.loadCfg()
	if cfg == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server has no config loaded"))
	}
	resp := &floatv1.ListPriceUpdateSchedulesResponse{ApiKeyConfigured: cfg.AlphaVantage.APIKey != ""}
	for _, u := range cfg.AlphaVantage.PriceUpdates {
		for interval, name := range priceUpdateIntervals {
			if name == u.Interval {
				resp.Schedules = append(resp.Schedules, &floatv1.PriceUpdateSchedule{
					Commodity:     u.Commodity,
					Interval:      interval,
					LastCheckedAt: u.LastCheckedAt,
				})
			}
		}
	}
	slices.SortFunc(resp.Schedules, func(a, b *floatv1.PriceUpdateSchedule) int {
		return cmp.Compare(a.Commodity, b.Commodity)
	})
	return connect.NewResponse(resp), nil
}

func (h *Handler) SetPriceUpdateSchedule(ctx context.Context, req *connect.Request[floatv1.SetPriceUpdateScheduleRequest]) (*connect.Response[floatv1.SetPriceUpdateScheduleResponse], error) {
	commodity := req.Msg.Commodity
	if commodity == "" {
		return nil, connect.NewError(connect.CodeInvalidArgument, errors.New("commodity is required"))
	}
	if strings.ContainsAny(commodity, " \t\r\n\";") {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("invalid commodity %q", commodity))
	}
	interval, ok := priceUpdateIntervals[req.Msg.Interval]
	if !ok && req.Msg.Interval != floatv1.PriceUpdateInterval_PRICE_UPDATE_INTERVAL_UNSPECIFIED {
		return nil, connect.NewError(connect.CodeInvalidArgument, fmt.Errorf("unknown interval %d", req.Msg.Interval))
	}
	if h.loadCfg() == nil {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server has no config loaded"))
	}
	if h.configPath == "" {
		return nil, connect.NewError(connect.CodeFailedPrecondition, errors.New("server config path not set"))
	}

	err := h.lock.DoConfigPublish(ctx, "set price update schedule: "+commodity, []string{h.configPath}, func() (func(), error) {
		newCfg := *h.loadCfg()
		updates := slices.Clone(newCfg.AlphaVantage.PriceUpdates)
		i := slices.IndexFunc(updates, func(u config.PriceUpdate) bool { return u.Commodity == commodity })
		switch {
		case interval == "":
			updates = slices.DeleteFunc(updates, func(u config.PriceUpdate) bool { return u.Commodity == commodity })
		case i >= 0:
			updates[i].Interval = interval
		default:
			updates = append(updates, config.PriceUpdate{Commodity: commodity, Interval: interval})
		}
		newCfg.AlphaVantage.PriceUpdates = updates
		return h.saveCfg(&newCfg)
	})
	if err != nil {
		return nil, rpcErr(ctx, err, "set price update schedule failed", "commodity", commodity)
	}
	return connect.NewResponse(&floatv1.SetPriceUpdateScheduleResponse{}), nil
}

// maybeUpdatePrices fetches the latest price of every scheduled commodity
// whose newest price is at least its interval old, asking for each commodity
// at most once a day. Prices the user added count: only the date matters.
//
// A commodity Alpha Vantage has no quote for is logged and tried again the
// next day. Any other failure (network, rate limit, API key) would hit the
// remaining commodities too, so it ends the run; what was fetched is still
// written, and the rest stay due for the next tick.
func (h *Handler) maybeUpdatePrices(ctx context.Context, now time.Time) {
	logger := slogctx.FromContext(ctx)
	cfg := h.loadCfg()
	if cfg == nil || len(cfg.AlphaVantage.PriceUpdates) == 0 {
		return
	}
	if cfg.AlphaVantage.APIKey == "" {
		logger.WarnContext(ctx, "price update skipped: alpha_vantage.api_key is not configured")
		return
	}

	latest, err := h.latestPriceDates()
	if err != nil {
		logger.ErrorContext(ctx, "price update: list prices failed", "error", err)
		return
	}
	due := duePriceUpdates(cfg.AlphaVantage.PriceUpdates, latest, now.In(cfg.Location()))
	if len(due) == 0 {
		return
	}

	var opts []alphavantage.Option
	if h.AlphaVantageBaseURL != "" {
		opts = append(opts, alphavantage.WithBaseURL(h.AlphaVantageBaseURL))
	}
	av := alphavantage.NewClient(cfg.AlphaVantage.APIKey, opts...)

	checked := make(map[string]bool, len(due))
	quotes := make(map[string]alphavantage.Quote, len(due))
	for i, commodity := range due {
		if i > 0 {
			select {
			case <-ctx.Done():
				return
			case <-time.After(h.priceFetchDelay):
			}
		}
		quote, err := av.FetchQuote(ctx, commodity)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, alphavantage.ErrNoQuote) {
			logger.ErrorContext(ctx, "price update: no price for commodity", "commodity", commodity, "error", err)
			checked[commodity] = true
			continue
		}
		if err != nil {
			logger.ErrorContext(ctx, "price update: fetch failed; will retry next tick",
				"commodity", commodity, "remaining", len(due)-i, "error", err)
			break
		}
		checked[commodity] = true
		if quote.Date > latest[commodity] {
			quotes[commodity] = quote
		}
	}
	if len(checked) == 0 {
		return
	}

	added := 0
	fn := func() (func(), error) {
		// Re-read inside the lock: prices may have been added, or schedules
		// changed, while fetching.
		latest, err := h.latestPriceDates()
		if err != nil {
			return nil, err
		}
		newCfg := *h.loadCfg()
		updates := slices.Clone(newCfg.AlphaVantage.PriceUpdates)
		for i, u := range updates {
			if !checked[u.Commodity] {
				continue
			}
			updates[i].LastCheckedAt = now.UTC().Format(time.RFC3339)
			if q, ok := quotes[u.Commodity]; ok && q.Date > latest[u.Commodity] {
				if _, err := journal.AppendPrice(h.dataDir, q.Date, u.Commodity, q.Price, q.Currency); err != nil {
					return nil, err
				}
				latest[u.Commodity] = q.Date
				added++
			}
		}
		newCfg.AlphaVantage.PriceUpdates = updates
		return h.saveCfg(&newCfg)
	}
	if len(quotes) > 0 {
		err = h.lock.DoWithPublish(ctx, "daily price update", []string{h.configPath}, fn)
	} else {
		err = h.lock.DoConfigPublish(ctx, "daily price update (no new prices)", []string{h.configPath}, fn)
	}
	if err != nil {
		logger.ErrorContext(ctx, "price update: write failed", "error", err)
		return
	}
	logger.InfoContext(ctx, "price update finished", "checked", len(checked), "added", added)
}

// latestPriceDates returns the date of the newest price of each commodity.
func (h *Handler) latestPriceDates() (map[string]string, error) {
	prices, err := journal.ListPrices(h.dataDir)
	if err != nil {
		return nil, err
	}
	latest := make(map[string]string)
	for _, p := range prices {
		// hledger also accepts 2026/01/02.
		latest[p.Commodity] = max(latest[p.Commodity], strings.ReplaceAll(p.Date, "/", "-"))
	}
	return latest, nil
}

// duePriceUpdates returns the commodities to fetch, oldest price first so a
// run cut short by the rate limit doesn't starve any of them. The calendar
// date of now is taken in its own location.
func duePriceUpdates(updates []config.PriceUpdate, latest map[string]string, now time.Time) []string {
	var due []string
	for _, u := range updates {
		days := u.IntervalDays()
		if days == 0 {
			continue
		}
		if checked, err := time.Parse(time.RFC3339, u.LastCheckedAt); err == nil && now.Sub(checked) < priceCheckInterval {
			continue
		}
		if latest[u.Commodity] > now.AddDate(0, 0, -days).Format("2006-01-02") {
			continue
		}
		due = append(due, u.Commodity)
	}
	slices.SortStableFunc(due, func(a, b string) int { return cmp.Compare(latest[a], latest[b]) })
	return due
}
