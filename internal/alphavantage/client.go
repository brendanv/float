package alphavantage

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"time"
)

const productionBaseURL = "https://www.alphavantage.co/query"

// WeeklyPrice holds one week's closing price for a commodity.
type WeeklyPrice struct {
	Date     string // "YYYY-MM-DD" — week-ending date
	Close    string // e.g. "188.63"
	Currency string // e.g. "USD"
}

// Quote is the latest price of a commodity.
type Quote struct {
	Date     string // "YYYY-MM-DD" — latest trading day
	Price    string // e.g. "188.63"
	Currency string // e.g. "USD"
}

// ErrNoQuote means Alpha Vantage answered but has no price for the symbol.
// Any other error from FetchQuote (network, rate limit, API key) would affect
// every symbol.
var ErrNoQuote = errors.New("no quote available")

// Option configures a Client.
type Option func(*Client)

// WithBaseURL overrides the API endpoint. Used in tests to point at an httptest.Server.
func WithBaseURL(url string) Option {
	return func(c *Client) { c.baseURL = url }
}

// Client fetches market data from Alpha Vantage.
type Client struct {
	apiKey     string
	baseURL    string
	httpClient *http.Client
}

func NewClient(apiKey string, opts ...Option) *Client {
	c := &Client{
		apiKey:     apiKey,
		baseURL:    productionBaseURL,
		httpClient: &http.Client{Timeout: 15 * time.Second},
	}
	for _, opt := range opts {
		opt(c)
	}
	return c
}

// FetchWeeklyPrices returns weekly closing prices for symbol in [startDate, endDate] inclusive.
// startDate and endDate are "YYYY-MM-DD". Results are sorted ascending by date.
func (c *Client) FetchWeeklyPrices(ctx context.Context, symbol, startDate, endDate string) ([]WeeklyPrice, error) {
	start, err := time.Parse("2006-01-02", startDate)
	if err != nil {
		return nil, fmt.Errorf("alphavantage: invalid start_date %q: %w", startDate, err)
	}
	end, err := time.Parse("2006-01-02", endDate)
	if err != nil {
		return nil, fmt.Errorf("alphavantage: invalid end_date %q: %w", endDate, err)
	}

	var body struct {
		WeeklyTimeSeries map[string]struct {
			Close string `json:"4. close"`
		} `json:"Weekly Time Series"`
	}
	if err := c.get(ctx, "TIME_SERIES_WEEKLY", symbol, &body); err != nil {
		return nil, err
	}
	if len(body.WeeklyTimeSeries) == 0 {
		return nil, fmt.Errorf("alphavantage: no weekly data returned for %q (invalid symbol or rate limit exceeded)", symbol)
	}

	var results []WeeklyPrice
	for dateStr, entry := range body.WeeklyTimeSeries {
		d, err := time.Parse("2006-01-02", dateStr)
		if err != nil {
			continue
		}
		if (d.Equal(start) || d.After(start)) && (d.Equal(end) || d.Before(end)) {
			results = append(results, WeeklyPrice{Date: dateStr, Close: entry.Close, Currency: "USD"})
		}
	}

	slices.SortFunc(results, func(a, b WeeklyPrice) int {
		return cmp.Compare(a.Date, b.Date)
	})

	return results, nil
}

// FetchQuote returns the latest price for symbol. It returns an error wrapping
// ErrNoQuote when the problem is limited to this symbol.
func (c *Client) FetchQuote(ctx context.Context, symbol string) (Quote, error) {
	var body struct {
		GlobalQuote struct {
			Price string `json:"05. price"`
			Date  string `json:"07. latest trading day"`
		} `json:"Global Quote"`
		// Alpha Vantage reports failures with status 200 and one of these.
		Information  string `json:"Information"` // rate limit, premium-only endpoint
		Note         string `json:"Note"`        // rate limit (older form)
		ErrorMessage string `json:"Error Message"`
	}
	if err := c.get(ctx, "GLOBAL_QUOTE", symbol, &body); err != nil {
		return Quote{}, err
	}
	if msg := cmp.Or(body.Information, body.Note); msg != "" {
		return Quote{}, fmt.Errorf("alphavantage: request refused: %s", c.redact(msg))
	}
	if msg := body.ErrorMessage; msg != "" {
		if strings.Contains(strings.ToLower(msg), "apikey") {
			return Quote{}, fmt.Errorf("alphavantage: request refused: %s", c.redact(msg))
		}
		return Quote{}, fmt.Errorf("alphavantage: %q: %w: %s", symbol, ErrNoQuote, c.redact(msg))
	}
	q := body.GlobalQuote
	price, err := strconv.ParseFloat(q.Price, 64)
	if err != nil || price <= 0 {
		return Quote{}, fmt.Errorf("alphavantage: %q: %w", symbol, ErrNoQuote)
	}
	if _, err := time.Parse("2006-01-02", q.Date); err != nil {
		return Quote{}, fmt.Errorf("alphavantage: %q: %w", symbol, ErrNoQuote)
	}
	return Quote{Date: q.Date, Price: q.Price, Currency: "USD"}, nil
}

// get calls an API function for symbol and decodes the JSON response into out.
func (c *Client) get(ctx context.Context, function, symbol string, out any) error {
	params := url.Values{"function": {function}, "symbol": {symbol}, "apikey": {c.apiKey}}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, c.baseURL+"?"+params.Encode(), nil)
	if err != nil {
		return fmt.Errorf("alphavantage: build request: %w", err)
	}
	resp, err := c.httpClient.Do(req)
	if err != nil {
		// url.Error quotes the request URL, which contains the API key.
		var urlErr *url.Error
		if errors.As(err, &urlErr) {
			err = urlErr.Err
		}
		return fmt.Errorf("alphavantage: request failed: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("alphavantage: unexpected status %d", resp.StatusCode)
	}
	if err := json.NewDecoder(resp.Body).Decode(out); err != nil {
		return fmt.Errorf("alphavantage: decode response: %w", err)
	}
	return nil
}

// redact removes the API key, which Alpha Vantage echoes in its messages.
func (c *Client) redact(msg string) string {
	if c.apiKey == "" {
		return msg
	}
	return strings.ReplaceAll(msg, c.apiKey, "<api key>")
}
