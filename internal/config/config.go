package config

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/BurntSushi/toml"
)

type ServerConfig struct {
	Port int `toml:"port"` // default 8080 if zero
	// HledgerConcurrency caps how many hledger processes may run at once.
	// Each invocation parses the whole journal, so unbounded concurrency
	// thrashes memory/CPU on small hardware under bursty concurrent RPCs.
	// 0 (default) uses the client's built-in default (2).
	HledgerConcurrency int `toml:"hledger_concurrency"`

	// Authentication rate-limit tuning. These throttle login and bearer-auth
	// attempts so the shared passphrase cannot be brute-forced at full speed.
	// Zero values take built-in defaults, so an existing config.toml is
	// unaffected.
	//
	// LoginRate* bound attempts per client IP; GlobalRate* bound all attempts
	// in aggregate, which is what protects a deployment behind a reverse proxy
	// where every request shares the proxy's IP.
	LoginRateBurst         int `toml:"login_rate_burst"`          // per-IP burst (default 5)
	LoginRateEverySeconds  int `toml:"login_rate_every_seconds"`  // per-IP refill, one token every N seconds (default 3)
	GlobalRateBurst        int `toml:"global_rate_burst"`         // global burst (default 20)
	GlobalRateEverySeconds int `toml:"global_rate_every_seconds"` // global refill, one token every N seconds (default 1)
	// TrustProxy, when true, derives the client IP from the left-most
	// X-Forwarded-For entry instead of the connection's remote address. Leave
	// off unless floatd sits behind a trusted proxy that sets XFF: the header
	// is client-spoofable and would otherwise let an attacker evade per-IP
	// limiting. The global cap still applies either way.
	TrustProxy bool `toml:"trust_proxy"`
}

type BankProfile struct {
	Name      string `toml:"name"`
	RulesFile string `toml:"rules_file"` // relative to data dir
	SkipRules bool   `toml:"skip_rules"`
}

type AlphaVantageConfig struct {
	APIKey string `toml:"api_key"`
	// PriceUpdates lists the commodities whose prices the daily update keeps
	// current.
	PriceUpdates []PriceUpdate `toml:"price_updates"`
}

// Values of PriceUpdate.Interval.
const (
	PriceUpdateDaily    = "daily"
	PriceUpdateWeekly   = "weekly"
	PriceUpdateBiweekly = "biweekly"
	PriceUpdateMonthly  = "monthly"
)

type PriceUpdate struct {
	Commodity string `toml:"commodity"`
	// Interval is how old the newest price may get before a new one is fetched.
	Interval      string `toml:"interval"`
	LastCheckedAt string `toml:"last_checked_at"` // RFC3339; empty if never checked
}

// IntervalDays returns Interval in days, or 0 if it is not a known value.
func (p PriceUpdate) IntervalDays() int {
	switch p.Interval {
	case PriceUpdateDaily:
		return 1
	case PriceUpdateWeekly:
		return 7
	case PriceUpdateBiweekly:
		return 14
	case PriceUpdateMonthly:
		return 30
	}
	return 0
}

type AIConfig struct {
	Model  string `toml:"model"`  // OpenRouter model ID; empty = use default
	Prompt string `toml:"prompt"` // User-defined guidelines prepended to AI system prompts
	// DecisionModel is the OpenRouter ID of the decision model asked for category
	// suggestions; empty = off, so no transactions are sent to one.
	DecisionModel string `toml:"decision_model"`
}

type StripeLinkedAccount struct {
	StripeAccountID string `toml:"stripe_account_id"`
	HledgerAccount  string `toml:"hledger_account"`
	DisplayName     string `toml:"display_name"`
	LastFetchedAt   string `toml:"last_fetched_at"` // RFC3339; last import time, empty if never imported
	// ImportFrom (YYYY-MM-DD) is the earliest transaction date float fetches or
	// imports for this account; empty means no cutoff. Set it after relinking
	// an account, whose transactions come back under new Stripe IDs.
	ImportFrom string `toml:"import_from"`
}

type StripeConfig struct {
	CustomerID         string                `toml:"customer_id"`
	DailyImportEnabled bool                  `toml:"daily_import_enabled"`
	LastDailyImportAt  string                `toml:"last_daily_import_at"` // RFC3339; empty if never run
	LinkedAccounts     []StripeLinkedAccount `toml:"linked_accounts"`
}

type PortfolioConfig struct {
	ExcludedSymbols         []string `toml:"excluded_symbols"`
	ExcludedAccountPrefixes []string `toml:"excluded_account_prefixes"`
}

// TransfersConfig configures the unmatched-transfer check. Each side of a
// transfer posts between its account and Account, so a complete pair nets
// Account to zero.
type TransfersConfig struct {
	Account string `toml:"account"` // clearing account; empty = "equity:transfers"
}

// NotificationsConfig configures error notifications through ntfy. They are off
// while Topic is empty.
type NotificationsConfig struct {
	ServerURL   string `toml:"server_url"` // empty = "https://ntfy.sh"
	Topic       string `toml:"topic"`
	AccessToken string `toml:"access_token"` // for protected topics
	Priority    int    `toml:"priority"`     // 1 (min) to 5 (max); 0 = ntfy's default
	// IncludeDetails adds error text, which can quote account names and
	// transactions, to notifications.
	IncludeDetails bool `toml:"include_details"`
	// IncludeRequestErrors also notifies about failed API requests, not only
	// background work.
	IncludeRequestErrors bool `toml:"include_request_errors"`
}

type Config struct {
	Server        ServerConfig        `toml:"server"`
	BankProfiles  []BankProfile       `toml:"bank_profiles"`
	AlphaVantage  AlphaVantageConfig  `toml:"alpha_vantage"`
	AI            AIConfig            `toml:"ai"`
	Stripe        StripeConfig        `toml:"stripe"`
	Portfolio     PortfolioConfig     `toml:"portfolio"`
	Transfers     TransfersConfig     `toml:"transfers"`
	Notifications NotificationsConfig `toml:"notifications"`
	// Timezone is an IANA timezone name (e.g. "America/New_York") used when
	// converting Stripe transaction timestamps to calendar dates. Defaults to
	// UTC when empty. Set this to your local timezone to avoid off-by-one-day
	// errors for transactions that occur in the evening in your local time.
	Timezone string `toml:"timezone"`
}

// Location returns the configured timezone as a *time.Location.
// Returns time.UTC if Timezone is empty or unrecognized.
func (c *Config) Location() *time.Location {
	if c == nil || c.Timezone == "" {
		return time.UTC
	}
	loc, err := time.LoadLocation(c.Timezone)
	if err != nil {
		return time.UTC
	}
	return loc
}

// Load parses config.toml at path and returns a *Config.
// Returns error if the file doesn't exist or is not valid TOML.
func Load(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("config: read %s: %w", path, err)
	}
	var cfg Config
	if _, err := toml.Decode(string(data), &cfg); err != nil {
		return nil, fmt.Errorf("config: parse %s: %w", path, err)
	}
	return &cfg, nil
}

// Save encodes cfg as TOML and atomically writes it to path (write to temp, then rename).
func Save(path string, cfg *Config) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, ".config-*.toml.tmp")
	if err != nil {
		return fmt.Errorf("config: create temp: %w", err)
	}
	tmpPath := f.Name()
	if err := toml.NewEncoder(f).Encode(cfg); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: encode %s: %w", path, err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: close temp: %w", err)
	}
	if err := os.Rename(tmpPath, path); err != nil {
		_ = os.Remove(tmpPath)
		return fmt.Errorf("config: rename %s -> %s: %w", tmpPath, path, err)
	}
	return nil
}
