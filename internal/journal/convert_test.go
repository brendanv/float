package journal

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// CSV rules can produce secondary dates and virtual postings; an import must
// write them as hledger read them.
func TestHledgerTxnToInputVirtualAndSecondaryDate(t *testing.T) {
	dir := setupWriteDir(t)
	c := mustHledgerClient(t, dir)
	csv, rules := filepath.Join(dir, "in.csv"), filepath.Join(dir, "in.rules")
	if err := os.WriteFile(csv, []byte("2026-01-05,2026-01-07,Shop,-10.00\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(rules, []byte(`fields date, date2, description, amount1
currency USD
account1 assets:checking
account2 expenses:food
account3 (memo:points)
amount3 1
`), 0o644); err != nil {
		t.Fatal(err)
	}
	txns, err := c.PrintCSV(t.Context(), csv, rules)
	if err != nil || len(txns) != 1 {
		t.Fatalf("PrintCSV: %v (%d transactions)", err, len(txns))
	}
	in, err := HledgerTxnToInput(txns[0])
	if err != nil {
		t.Fatal(err)
	}
	got, err := FormatViaHledger(t.Context(), c, in, "aa001100")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"2026-01-05=2026-01-07 (aa001100) Shop\n", "\n    (memo:points) "} {
		if !strings.Contains(got, want) {
			t.Errorf("text lacks %q:\n%s", want, got)
		}
	}
}
