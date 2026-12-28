package categorize

import (
	"regexp"
	"strings"
	"unicode"
)

// processorPrefix matches what card networks and payment processors put in
// front of the merchant's name.
var processorPrefix = regexp.MustCompile(`^(?:` +
	`(?:sq|sqc|tst|toast|paypal|pp|sp|py|ic|in|bt|wpy)\s*\*` +
	`|(?:aplpay|gglpay)\s` +
	`|(?:pos|debit card|credit card|card) (?:debit|purchase)\s` +
	`|pos\s` +
	`|checkcard\s+\d+\s` +
	`|recurring (?:card )?payment\s` +
	`|(?:purchase )?authorized on \d{1,2}/\d{1,2}\s` +
	`)\s*`)

var (
	cardMask     = regexp.MustCompile(`^x{2,}\d*$`)
	wordAndStore = regexp.MustCompile(`^(\p{L}{4,})\d+$`) // "shell57444"
)

var noiseWords = map[string]bool{
	"com": true, "www": true, "http": true, "https": true,
	"inc": true, "llc": true, "ltd": true,
}

var months = map[string]bool{
	"jan": true, "feb": true, "mar": true, "apr": true, "may": true, "jun": true,
	"jul": true, "aug": true, "sep": true, "sept": true, "oct": true, "nov": true, "dec": true,
	"january": true, "february": true, "march": true, "april": true, "june": true, "july": true,
	"august": true, "september": true, "october": true, "november": true, "december": true,
}

// merchantKey reduces a raw bank description to the part that identifies the
// merchant, so "SQ *BLUE BOTTLE 0412" and "Blue Bottle #7" share a key. A
// description with nothing left (e.g. "PAYPAL *1234") keeps its full text: an
// empty or generic key would match unrelated transactions. Only a blank
// description has an empty key.
func merchantKey(raw string) string {
	text := strings.Join(strings.Fields(strings.ToLower(raw)), " ")
	name := text
	for {
		rest := processorPrefix.ReplaceAllString(name, "")
		if rest == name {
			break
		}
		name = rest
	}
	name = strings.NewReplacer("'", "", "’", "").Replace(name)
	words := strings.FieldsFunc(name, func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r)
	})

	var kept []string
	for i, w := range words {
		switch digits := countDigits(w); {
		case digits == len([]rune(w)), noiseWords[w], cardMask.MatchString(w):
			continue
		case digits > 0:
			if m := wordAndStore.FindStringSubmatch(w); m != nil {
				w = m[1]
			} else if digits > 1 {
				continue // a reference code or a date like 12dec
			}
		case months[w] && (i > 0 && countDigits(words[i-1]) > 0 || i+1 < len(words) && countDigits(words[i+1]) > 0):
			continue
		}
		kept = append(kept, w)
	}
	if len(kept) == 0 {
		return text
	}
	return strings.Join(kept, " ")
}

func countDigits(s string) int {
	n := 0
	for _, r := range s {
		if unicode.IsDigit(r) {
			n++
		}
	}
	return n
}

func payeeKey(payee string) string {
	return strings.Join(strings.Fields(strings.ToLower(payee)), " ")
}

// tokenSet returns the distinct words used to measure how alike two
// transactions are. One- and two-letter words match by accident too often.
func tokenSet(keys ...string) map[string]bool {
	set := make(map[string]bool)
	for _, key := range keys {
		for _, w := range strings.FieldsFunc(key, func(r rune) bool {
			return !unicode.IsLetter(r) && !unicode.IsMark(r) && !unicode.IsDigit(r)
		}) {
			if len([]rune(w)) > 2 {
				set[w] = true
			}
		}
	}
	return set
}
