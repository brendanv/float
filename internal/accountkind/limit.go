package accountkind

import (
	"fmt"
	"math/big"
	"regexp"
	"strings"
)

// Limit is a credit limit. Quantity is a positive decimal without thousands
// separators.
type Limit struct {
	Quantity  string
	Commodity string
}

// String is the float-credit-limit tag value, e.g. "15000 USD".
func (l Limit) String() string { return l.Quantity + " " + l.Commodity }

// SumLimits adds up limits in the same commodity and returns the quantity.
func SumLimits(limits []Limit) string {
	places := 0
	for _, l := range limits {
		_, frac, _ := strings.Cut(l.Quantity, ".")
		places = max(places, len(frac))
	}
	sum := new(big.Int)
	for _, l := range limits {
		whole, frac, _ := strings.Cut(l.Quantity, ".")
		n, _ := new(big.Int).SetString(whole+frac+strings.Repeat("0", places-len(frac)), 10)
		sum.Add(sum, n)
	}
	s := fmt.Sprintf("%0*d", places+1, sum)
	if places == 0 {
		return s
	}
	return s[:len(s)-places] + "." + s[len(s)-places:]
}

var (
	plainQuantityRe   = regexp.MustCompile(`^\d+(?:\.\d+)?$`)
	groupedQuantityRe = regexp.MustCompile(`^\d{1,3}(?:[,' ]\d{3})+(?:\.\d+)?$`)
	groupSeparators   = strings.NewReplacer(",", "", "'", "", " ", "")

	// limitCommodityRe allows what hledger allows in an unquoted commodity
	// symbol, minus the characters that would end the tag or start another.
	limitCommodityRe = regexp.MustCompile(`^[^\s\pZ\pC\d.,;:{}=@*"'+\-]+$`)

	limitTagRe = regexp.MustCompile(`^([\d.]+)\s*(\D+)$|^(\D+?)\s*([\d.]+)$`)
)

// ParseLimit validates a credit limit and drops thousands separators (commas,
// spaces or apostrophes between groups of three digits). The decimal mark is
// a period.
func ParseLimit(quantity, commodity string) (Limit, error) {
	q := strings.TrimSpace(quantity)
	if groupedQuantityRe.MatchString(q) {
		q = groupSeparators.Replace(q)
	}
	if !plainQuantityRe.MatchString(q) || !strings.ContainsAny(q, "123456789") {
		return Limit{}, fmt.Errorf("credit limit %q must be a positive number such as 15000 or 15,000.00", quantity)
	}
	c := strings.TrimSpace(commodity)
	if !limitCommodityRe.MatchString(c) {
		return Limit{}, fmt.Errorf("credit limit commodity %q must be a commodity symbol such as USD", commodity)
	}
	return Limit{Quantity: q, Commodity: c}, nil
}

// ParseLimitTag parses a float-credit-limit tag value, which may be hand
// written ("$15000"). It returns nil if the value is not a limit.
func ParseLimitTag(value string) *Limit {
	m := limitTagRe.FindStringSubmatch(strings.TrimSpace(value))
	if m == nil {
		return nil
	}
	l, err := ParseLimit(m[1]+m[4], m[2]+m[3])
	if err != nil {
		return nil
	}
	return &l
}
