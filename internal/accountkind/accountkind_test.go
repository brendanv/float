package accountkind_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/accountkind"
	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/journal"
)

// parityAccounts exercises how hledger reads tags from account directives:
// per-tag inheritance, empty overrides, repeated declarations, comment lines
// under a directive, and text that only looks like a tag.
const parityAccounts = `; account declarations
account assets:bank  ; float-kind: cash, float-liquid: yes
account assets:bank:cd  ; matures 2031 float-liquid: no
account assets:bank:unset  ; float-kind:, float-liquid:
account assets:bank:unset:deep  ; float-liquid: yes
account assets:house  ; type: A, float-kind: real-estate, float-liquid: no
account assets:twice  ; float-kind: cash
account assets:twice  ; float-kind: vehicle, float-liquid: yes
account assets:repeat  ; float-kind: cash, float-kind: vehicle
account assets:below
    ; float-kind: retirement
	; float-liquid: yes
account assets:gap  ; float-kind: cash

    ; float-liquid: yes
account assets:tab	; float-kind: cash
account assets:tabs		; float-kind: cash
account assets:value  ; note: see float-kind: cash
account assets:prefix  ; xfloat-kind: cash, //float-liquid: yes
account assets:case  ; Float-Kind: cash, float-liquid: Yes
account assets:custom  ; float-kind: my own kind, float-liquid: maybe
account assets:spaced name  ; float-kind: cash
account assets:closed  ; float-closed:, float-kind: cash, float-liquid: yes
account liabilities:cards  ; float-kind: credit-card, float-liquid: yes, float-credit-limit: 15000 USD
account liabilities:cards:store  ; float-credit-limit: 500 USD
`

var parityPostings = []string{
	"assets:bank", "assets:bank:checking", "assets:bank:cd", "assets:bank:cd:one",
	"assets:bank:unset", "assets:bank:unset:deep", "assets:bank:unset:other",
	"assets:house", "assets:twice", "assets:repeat", "assets:below", "assets:below:sub",
	"assets:gap", "assets:tab", "assets:tabs", "assets:value", "assets:prefix", "assets:case",
	"assets:custom", "assets:spaced name", "assets:spaced name:sub", "assets:closed",
	"assets:undeclared", "assets:banking", "liabilities:cards", "liabilities:cards:store:x",
}

// TestResolveMatchesHledger compares the resolver with hledger's own view of
// the tags, on a report pivoted the way the net worth reports are.
func TestResolveMatchesHledger(t *testing.T) {
	dir := t.TempDir()
	var main strings.Builder
	main.WriteString("include accounts.journal\n\n2026-01-01 opening\n")
	for _, a := range parityPostings {
		main.WriteString("    " + a + "  1 USD\n")
	}
	main.WriteString("    equity:opening\n")
	for name, text := range map[string]string{"main.journal": main.String(), "accounts.journal": parityAccounts} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	hl, err := hledger.New("hledger", filepath.Join(dir, "main.journal"))
	if err != nil {
		t.Skipf("hledger unavailable: %v", err)
	}
	stdout, stderr, _, err := hl.RunRaw(t.Context(), "bal", "-f", filepath.Join(dir, "main.journal"),
		"--pivot", "acct:float-kind:float-liquid:float-credit-limit", "--format", "%(account)", "-N")
	if err != nil {
		t.Fatalf("hledger: %v\n%s", err, stderr)
	}
	// Each row is "<account>:<kind>:<liquid>:<limit>"; no value in the fixture
	// contains a colon.
	type values struct {
		kind   string
		liquid bool
		limit  string
	}
	want := map[string]values{}
	for line := range strings.Lines(string(stdout)) {
		parts := strings.Split(strings.TrimSpace(line), ":")
		n := len(parts) - 3
		want[strings.Join(parts[:n], ":")] = values{parts[n], parts[n+1] == "yes", parts[n+2]}
	}

	decls, err := journal.ListAccountDeclarations(dir)
	if err != nil {
		t.Fatal(err)
	}
	r := accountkind.NewResolver(decls)
	for _, a := range parityPostings {
		m := r.Resolve(a)
		got := values{kind: m.Kind, liquid: m.Liquid}
		if m.CreditLimit != nil {
			got.limit = m.CreditLimit.String()
		}
		if w, ok := want[a]; !ok || got != w {
			t.Errorf("Resolve(%q) = %+v, hledger has %+v (found %v)", a, got, w, ok)
		}
	}
}

func TestResolveLimitsAndUnparsable(t *testing.T) {
	s := func(v string) *string { return &v }
	r := accountkind.NewResolver([]journal.AccountDeclaration{
		{Name: "liabilities:cards", AccountMetadata: journal.AccountMetadata{CreditLimit: s("15000 USD")}},
		{Name: "liabilities:cards:odd", AccountMetadata: journal.AccountMetadata{CreditLimit: s("lots")}},
	})
	if got := r.Resolve("liabilities:cards:visa").CreditLimit; got == nil || *got != (accountkind.Limit{Quantity: "15000", Commodity: "USD"}) {
		t.Errorf("inherited limit = %v, want 15000 USD", got)
	}
	if got := r.Resolve("liabilities:cards:visa").CreditLimitAccount; got != "liabilities:cards" {
		t.Errorf("inherited limit is set on %q, want liabilities:cards", got)
	}
	if got := r.Resolve("liabilities:cards:odd"); got.CreditLimit != nil || got.CreditLimitAccount != "" {
		t.Errorf("unparsable limit = %v on %q, want none", got.CreditLimit, got.CreditLimitAccount)
	}
}

func TestCatalog(t *testing.T) {
	seen := map[string]bool{}
	for _, k := range accountkind.Catalog() {
		if k.Slug == "" || k.Label == "" || k.Section == accountkind.SectionNone || seen[k.Slug] {
			t.Errorf("bad catalog entry %+v", k)
		}
		if strings.ContainsAny(k.Slug, " ,;:") {
			t.Errorf("slug %q would not survive as a tag value or pivot row", k.Slug)
		}
		seen[k.Slug] = true
		if got, ok := accountkind.Lookup(k.Slug); !ok || got != k {
			t.Errorf("Lookup(%q) = %+v, %v", k.Slug, got, ok)
		}
	}
	if _, ok := accountkind.Lookup("yacht"); ok {
		t.Error("Lookup accepted an unknown slug")
	}
}

func TestParseLimit(t *testing.T) {
	tests := []struct {
		quantity, commodity, want string // want "" = error
	}{
		{"15000", "USD", "15000 USD"},
		{" 15,000.50 ", " USD ", "15000.50 USD"},
		{"1,234,567", "EUR", "1234567 EUR"},
		{"15 000", "€", "15000 €"},
		{"15'000", "CHF", "15000 CHF"},
		{"0.5", "BTC", "0.5 BTC"},
		{"0", "USD", ""},
		{"0.00", "USD", ""},
		{"-5", "USD", ""},
		{"+5", "USD", ""},
		{"15,00", "USD", ""},
		{"1500,000", "USD", ""},
		{"1.5.0", "USD", ""},
		{"1e5", "USD", ""},
		{"", "USD", ""},
		{"abc", "USD", ""},
		{"5\n6", "USD", ""},
		{"5", "", ""},
		{"5", "US D", ""},
		{"5", "USD, type: X", ""},
		{"5", "USD;x", ""},
		{"5", "USD\n", "5 USD"},
		{"5", "US\nD", ""},
		{"5", "VT2", ""},
	}
	for _, tt := range tests {
		got, err := accountkind.ParseLimit(tt.quantity, tt.commodity)
		if (err != nil) != (tt.want == "") || (err == nil && got.String() != tt.want) {
			t.Errorf("ParseLimit(%q, %q) = %q, %v; want %q", tt.quantity, tt.commodity, got, err, tt.want)
		}
	}
}

func TestSumLimits(t *testing.T) {
	tests := []struct {
		quantities []string
		want       string
	}{
		{nil, "0"},
		{[]string{"15000"}, "15000"},
		{[]string{"15000", "500.50", "0.125"}, "15500.625"},
		{[]string{"0.01", "0.02"}, "0.03"},
		{[]string{"9007199254740993", "9223372036854775807.1"}, "9232379236109516800.1"},
	}
	for _, tt := range tests {
		var limits []accountkind.Limit
		for _, q := range tt.quantities {
			limits = append(limits, accountkind.Limit{Quantity: q, Commodity: "USD"})
		}
		if got := accountkind.SumLimits(limits); got != tt.want {
			t.Errorf("SumLimits(%q) = %q, want %q", tt.quantities, got, tt.want)
		}
	}
}

func TestParseLimitTag(t *testing.T) {
	for value, want := range map[string]string{
		"15000 USD": "15000 USD", "$15000": "15000 $", "15000.50USD": "15000.50 USD", "USD 5": "5 USD",
		"": "", "15000": "", "lots": "", "-5 USD": "", "0 USD": "", "1 2 USD": "",
	} {
		got := ""
		if l := accountkind.ParseLimitTag(value); l != nil {
			got = l.String()
		}
		if got != want {
			t.Errorf("ParseLimitTag(%q) = %q, want %q", value, got, want)
		}
	}
}
