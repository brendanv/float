package hledger

import (
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// FIDLen is the length in characters of a float transaction ID (fid tag).
const FIDLen = 8

// HiddenMetaPrefix is the tag key prefix reserved for float internal metadata.
// Tags with this prefix are stored in the journal but filtered from the gRPC API.
// Example: "float-import-id", "float-updated-at".
const HiddenMetaPrefix = "float-"

// ClosedAccountTag is the account-directive tag float uses to mark an account
// closed. hledger inherits account tags to sub-accounts, so `tag:float-closed`
// matches a closed account and everything beneath it. It has no effect on
// hledger's accounting.
const ClosedAccountTag = HiddenMetaPrefix + "closed"

// Account-directive tags classifying asset and liability accounts. Like
// ClosedAccountTag they don't affect accounting, but hledger can group by them
// (`--pivot float-kind`). Sub-accounts inherit each tag separately from the
// nearest ancestor that has it. Don't select by value: `tag:float-liquid=yes`
// also matches an account that overrides an inherited "yes" with "no".
const (
	// KindAccountTag holds an internal/accountkind slug, e.g. "cash".
	KindAccountTag = HiddenMetaPrefix + "kind"
	// LiquidAccountTag is LiquidYes or LiquidNo.
	LiquidAccountTag = HiddenMetaPrefix + "liquid"
	// CreditLimitAccountTag holds a limit such as "15000 USD". No thousands
	// separators: a comma ends a tag value.
	CreditLimitAccountTag = HiddenMetaPrefix + "credit-limit"
)

// LiquidAccountTag values. Anything but LiquidYes, including no tag, counts as
// not liquid.
const (
	LiquidYes = "yes"
	LiquidNo  = "no"
)

const (
	TagLotRole   = "_ptype"
	TagGenerated = "_generated-posting"
)

type AmountQuantity struct {
	DecimalMantissa int64   `json:"decimalMantissa"`
	DecimalPlaces   int     `json:"decimalPlaces"`
	FloatingPoint   float64 `json:"floatingPoint"`
}

// Format returns the quantity as a decimal string derived from
// DecimalMantissa and DecimalPlaces, avoiding float64 rounding errors.
func (q AmountQuantity) Format() string {
	if q.DecimalPlaces == 0 {
		return strconv.FormatInt(q.DecimalMantissa, 10)
	}
	sign := ""
	m := q.DecimalMantissa
	if m < 0 {
		sign = "-"
		m = -m
	}
	s := strconv.FormatInt(m, 10)
	if len(s) <= q.DecimalPlaces {
		return sign + "0." + strings.Repeat("0", q.DecimalPlaces-len(s)) + s
	}
	return sign + s[:len(s)-q.DecimalPlaces] + "." + s[len(s)-q.DecimalPlaces:]
}

func (q AmountQuantity) Add(o AmountQuantity) AmountQuantity {
	places := max(q.DecimalPlaces, o.DecimalPlaces)
	m := scaleMantissa(q.DecimalMantissa, places-q.DecimalPlaces) + scaleMantissa(o.DecimalMantissa, places-o.DecimalPlaces)
	return AmountQuantity{
		DecimalMantissa: m,
		DecimalPlaces:   places,
		FloatingPoint:   float64(m) / math.Pow10(places),
	}
}

// Neg returns the quantity with its sign flipped.
func (q AmountQuantity) Neg() AmountQuantity {
	q.DecimalMantissa = -q.DecimalMantissa
	q.FloatingPoint = -q.FloatingPoint
	return q
}

func scaleMantissa(m int64, places int) int64 {
	for ; places > 0; places-- {
		m *= 10
	}
	return m
}

type Amount struct {
	Commodity string           `json:"acommodity"`
	Quantity  AmountQuantity   `json:"aquantity"`
	Cost      *json.RawMessage `json:"acost"`
	CostBasis *CostBasis       `json:"acostbasis"`
}

type CostBasis struct {
	Date  *string `json:"cbDate"`
	Label *string `json:"cbLabel"`
	Cost  *Amount `json:"cbCost"`
}

// Posting.Real values. Virtual postings are written "(account)" and need not
// balance; balanced virtual ones "[account]" and balance among themselves.
// Account holds the name without the brackets.
const (
	RealPosting            = "RealPosting"
	VirtualPosting         = "VirtualPosting"
	BalancedVirtualPosting = "BalancedVirtualPosting"
)

// Transaction.Status and Posting.Status values. The two marks are independent
// in the journal text.
const (
	StatusUnmarked = "Unmarked"
	StatusPending  = "Pending" // !
	StatusCleared  = "Cleared" // *
)

type Posting struct {
	Account          string            `json:"paccount"`
	Amounts          []Amount          `json:"pamount"`
	Comment          string            `json:"pcomment"`
	Tags             [][2]string       `json:"ptags"`
	Status           string            `json:"pstatus"`
	Real             string            `json:"preal"`
	TransactionIndex string            `json:"ptransaction_"`
	Date             *string           `json:"pdate"`
	Date2            *string           `json:"pdate2"`
	BalanceAssertion *BalanceAssertion `json:"pbalanceassertion"`
}

func (p Posting) LotRole() string {
	for _, t := range p.Tags {
		if t[0] == TagLotRole {
			return t[1]
		}
	}
	return ""
}

func (p Posting) Generated() bool {
	for _, t := range p.Tags {
		if t[0] == TagGenerated {
			return true
		}
	}
	return false
}

// BalanceAssertion mirrors hledger's pbalanceassertion JSON object.
// Inclusive==true means =* (subaccount-inclusive); Total==true means
// == (sole-commodity total). Both false is the simple = form.
type BalanceAssertion struct {
	Amount    Amount `json:"baamount"`
	Inclusive bool   `json:"bainclusive"`
	Total     bool   `json:"batotal"`
}

// SourcePos is a file location emitted by hledger in its JSON output as
// {"sourceName": "/path/to/file.journal", "sourceLine": 6, "sourceColumn": 1}.
type SourcePos struct {
	File   string `json:"sourceName"`
	Line   int    `json:"sourceLine"`
	Column int    `json:"sourceColumn"`
}

type Transaction struct {
	Index            int         `json:"tindex"`
	Date             string      `json:"tdate"`
	Date2            *string     `json:"tdate2"`
	Description      string      `json:"tdescription"`
	Code             string      `json:"tcode"`
	Comment          string      `json:"tcomment"`
	Tags             [][2]string `json:"ttags"`
	Postings         []Posting   `json:"tpostings"`
	Status           string      `json:"tstatus"`
	PrecedingComment string      `json:"tprecedingcomment"`
	// SourcePos is the [start, end] source file position from hledger's
	// tsourcepos field. SourcePos[0] is the transaction header line;
	// SourcePos[1] is the line after the last posting. Always populated
	// when returned by Transactions() or PrintCSV(); zero-value for
	// programmatically constructed transactions.
	SourcePos [2]SourcePos `json:"tsourcepos"`

	// FID is the transaction code (e.g. "aa001100"), extracted from Code.
	// Empty string if no code is present.
	FID string `json:"-"`

	// Payee is the part before the first "|" in Description (trimmed).
	// Nil if no "|" is present.
	Payee *string `json:"-"`
	// Note is the part after the first "|" in Description (trimmed).
	// Nil if no "|" is present.
	Note *string `json:"-"`

	// FloatMeta contains tags whose keys start with HiddenMetaPrefix.
	// These are internal float metadata, not exposed via the gRPC API.
	// Nil if no hidden meta tags are present.
	FloatMeta map[string]string `json:"-"`
}

// RegisterRow is one row from `hledger reg -O json`.
// Each row is a heterogeneous 5-element JSON array — see parseRegisterRows.
// Date and Description are non-nil only for the first posting of each transaction.
type RegisterRow struct {
	Date        *string
	Date2       *string
	Description *string
	Posting     Posting
	Balance     []Amount
}

// AregisterRow is one row from `hledger areg <account> -O json`.
// Unlike RegisterRow (one row per posting), each AregisterRow corresponds to
// a single transaction that touches the focused account. The JSON wire format
// is a heterogeneous 6-element array — see parseAregisterRows.
type AregisterRow struct {
	// Transaction is the source transaction from element [0] of the hledger row.
	// FID/Payee/Note/FloatMeta are populated by the parser, matching the behavior
	// of Transactions().
	Transaction Transaction
	// OtherAccounts are the accounts in the transaction that are NOT in or under
	// the focused account (element [3] of the hledger row).
	OtherAccounts []string
	// Change is the signed net change to the focused account for this
	// transaction (element [4]).
	Change []Amount
	// Balance is the running balance of the focused account after this row
	// (element [5]).
	Balance []Amount
}

// BalanceRow is one account entry from `hledger bal -O json`.
// The JSON encodes each row as a heterogeneous 4-element array — see parseBalanceReport.
type BalanceRow struct {
	DisplayName string
	FullName    string
	Indent      int
	Amounts     []Amount
}

type BalanceReport struct {
	Rows  []BalanceRow
	Total []Amount
}

type LotRow struct {
	Account   string
	LotName   string
	Date      string
	Label     string
	Units     Amount
	UnitCost  *Amount
	TotalCost []Amount
}

// AccountType represents the hledger account type letter (A, L, E, R, X, C, V).
type AccountType string

const (
	AccountTypeAsset      AccountType = "A"
	AccountTypeLiability  AccountType = "L"
	AccountTypeEquity     AccountType = "E"
	AccountTypeRevenue    AccountType = "R"
	AccountTypeExpense    AccountType = "X"
	AccountTypeCash       AccountType = "C"
	AccountTypeConversion AccountType = "V"
)

// AccountNode is a node in the account tree.
// Returned by Accounts(tree=true) with children populated,
// or Accounts(tree=false) as a flat list with no children.
type AccountNode struct {
	Name     string      // short segment (e.g. "checking")
	FullName string      // full colon path (e.g. "assets:checking")
	Type     AccountType // hledger type letter; empty if unknown
	Children []*AccountNode
}

// BalanceSheetTimeseries is returned by hledger bs --monthly -O json.
type BalanceSheetTimeseries struct {
	// Periods[i] is the start date "YYYY-MM-DD" of period i (period end is exclusive).
	Periods []string
	// PeriodEnds[i] is the exclusive end date of period i.
	PeriodEnds []string
	// Subreports holds the per-section (e.g. "Assets", "Liabilities") totals.
	Subreports []BSSubreport
	// NetWorth[i] contains the net worth amounts for period i.
	NetWorth [][]Amount
}

// BSSubreport holds per-period totals for one section of the balance sheet.
// hledger shows liabilities as positive amounts owed here, unlike in `bal`.
type BSSubreport struct {
	Name string
	// Rows is only filled in by NetWorthBreakdown.
	Rows []BSRow
	// Totals[i] contains the total amounts for period i.
	Totals [][]Amount
}

// BSRow is one row of a balance sheet section or another multi-period report.
// In a balance sheet hledger leaves out rows that are zero in every period.
type BSRow struct {
	Name string `json:"prrName"`
	// Amounts[i] contains the amounts for period i, empty if there are none.
	Amounts [][]Amount `json:"prrAmounts"`
}

// Interval is the length of a report's periods.
type Interval string

const (
	IntervalDay   Interval = "day"
	IntervalWeek  Interval = "week"
	IntervalMonth Interval = "month"
)

// NetWorthBreakdown is a balance sheet with one row per account kind in each
// section, named by its KindAccountTag value ("" for accounts without one).
type NetWorthBreakdown struct {
	BalanceSheetTimeseries
	// Liquid[i] contains the net total of the accounts tagged
	// float-liquid: yes for period i. Liquid is nil if no such account has
	// postings before the end of the last period; a zero total is not nil.
	Liquid [][]Amount
}

// ISRow is one account row from `hledger is --monthly --tree -O json`.
type ISRow struct {
	DisplayName      string
	FullName         string
	Indent           int
	Section          string     // "Revenues" or "Expenses"
	PerPeriodAmounts [][]Amount // [period][commodity]
	TotalAmounts     []Amount   // total across all periods (from prrTotal)
}

// ISSubreport holds per-account rows and section totals for one section of
// the income statement (Revenue or Expenses).
type ISSubreport struct {
	Name   string
	Rows   []ISRow
	Totals [][]Amount // section totals per period (from prTotals.prrAmounts)
}

// IncomeStatementTimeseries is returned by hledger is --monthly -O json.
type IncomeStatementTimeseries struct {
	Periods    []string      // "YYYY-MM-DD" start date of each period
	Subreports []ISSubreport // "Revenue" then "Expenses"
	NetAmounts [][]Amount    // net income per period (from cbrTotals.prrAmounts)
}

// CostJSON is the parsed form of an hledger acost field.
// The hledger JSON encodes cost as {"tag": "UnitCost"|"TotalCost", "contents": <Amount>}.
type CostJSON struct {
	Tag      string `json:"tag"`
	Contents Amount `json:"contents"`
}

// ParseCost unmarshals the raw acost JSON field on an Amount, returning nil if no cost is set.
func (a Amount) ParseCost() (*CostJSON, error) {
	if a.Cost == nil {
		return nil, nil
	}
	raw := *a.Cost
	// hledger encodes "no cost" as the JSON null literal.
	if string(raw) == "null" {
		return nil, nil
	}
	var c CostJSON
	if err := json.Unmarshal(raw, &c); err != nil {
		return nil, fmt.Errorf("hledger: parse cost: %w", err)
	}
	return &c, nil
}

type CheckError struct {
	Output string
}

func (e *CheckError) Error() string { return e.Output }
