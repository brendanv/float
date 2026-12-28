package journal

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/brendanv/float/internal/hledger"
	"github.com/brendanv/float/internal/testgen"
)

func TestListAccountDeclarations(t *testing.T) {
	t.Run("no_accounts_file", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 100, NumTxns: 1})
		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatalf("ListAccountDeclarations: %v", err)
		}
		if len(decls) != 0 {
			t.Errorf("expected empty slice, got %d declarations", len(decls))
		}
	})

	t.Run("parses_directives", func(t *testing.T) {
		dir := t.TempDir()
		// Legacy files with aid comments are silently ignored (backward compat).
		content := "; float: account declarations\n" +
			"account assets:checking  ; aid:a1b2c3d4\n" +
			"account expenses:food  ; aid:e5f6a7b8\n" +
			"account income:salary\n"
		if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatalf("ListAccountDeclarations: %v", err)
		}
		if len(decls) != 3 {
			t.Fatalf("expected 3 declarations, got %d", len(decls))
		}

		want := []string{"assets:checking", "expenses:food", "income:salary"}
		for i, name := range want {
			if decls[i].Name != name {
				t.Errorf("[%d] Name = %q, want %q", i, decls[i].Name, name)
			}
		}
	})
}

func TestAppendAccountDeclaration(t *testing.T) {
	t.Run("repairs_missing_final_newline", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte("include accounts.journal\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte("account assets:checking"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := AppendAccountDeclaration(dir, "assets:savings"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(dir, "accounts.journal"))
		if err != nil {
			t.Fatal(err)
		}
		if want := "account assets:checking\naccount assets:savings\n"; string(got) != want {
			t.Errorf("accounts.journal = %q, want %q", got, want)
		}
	})

	t.Run("creates_accounts_file", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 110, NumTxns: 1})

		if err := AppendAccountDeclaration(dir, "assets:newaccount"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatalf("ListAccountDeclarations: %v", err)
		}
		if len(decls) != 1 {
			t.Fatalf("expected 1 declaration, got %d", len(decls))
		}
		if decls[0].Name != "assets:newaccount" {
			t.Errorf("Name = %q, want assets:newaccount", decls[0].Name)
		}
	})

	t.Run("no_aid_in_file", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 115, NumTxns: 1})

		if err := AppendAccountDeclaration(dir, "assets:checking"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		data, err := os.ReadFile(filepath.Join(dir, "accounts.journal"))
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(data), "aid:") {
			t.Errorf("accounts.journal should not contain aid comments, got:\n%s", data)
		}
	})

	t.Run("include_prepended_in_main", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 111, NumTxns: 1})

		if err := AppendAccountDeclaration(dir, "assets:newaccount"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		mainData, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatalf("read main.journal: %v", err)
		}
		lines := strings.Split(string(mainData), "\n")

		accountsIdx, monthIdx := -1, -1
		for i, line := range lines {
			if strings.TrimSpace(line) == "include accounts.journal" {
				accountsIdx = i
			}
			if strings.HasPrefix(strings.TrimSpace(line), "include 20") && monthIdx == -1 {
				monthIdx = i
			}
		}
		if accountsIdx == -1 {
			t.Fatal("include accounts.journal not found in main.journal")
		}
		if monthIdx != -1 && accountsIdx > monthIdx {
			t.Errorf("accounts include (line %d) should appear before month includes (line %d)", accountsIdx, monthIdx)
		}
	})

	t.Run("idempotent_main_include", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 112, NumTxns: 1})

		for i := range 3 {
			if err := AppendAccountDeclaration(dir, "assets:newaccount"); err != nil {
				t.Fatalf("AppendAccountDeclaration #%d: %v", i+1, err)
			}
		}

		mainData, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatalf("read main.journal: %v", err)
		}
		count := strings.Count(string(mainData), "include accounts.journal")
		if count != 1 {
			t.Errorf("expected 1 accounts include, found %d", count)
		}
	})

	t.Run("include_before_prices", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 113, NumTxns: 1})

		// Add a price first (so prices include gets prepended).
		if _, err := AppendPrice(dir, "2026-01-01", "BTC", "45000.00", "USD"); err != nil {
			t.Fatalf("AppendPrice: %v", err)
		}

		// Now declare an account — accounts include must still come before prices.
		if err := AppendAccountDeclaration(dir, "assets:btc"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		mainData, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatalf("read main.journal: %v", err)
		}
		lines := strings.Split(string(mainData), "\n")

		accountsIdx, pricesIdx := -1, -1
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "include accounts.journal" {
				accountsIdx = i
			}
			if trimmed == "include prices.journal" {
				pricesIdx = i
			}
		}
		if accountsIdx == -1 {
			t.Fatal("include accounts.journal not found in main.journal")
		}
		if pricesIdx == -1 {
			t.Fatal("include prices.journal not found in main.journal")
		}
		if accountsIdx > pricesIdx {
			t.Errorf("accounts include (line %d) should appear before prices include (line %d)", accountsIdx, pricesIdx)
		}
	})

	t.Run("prices_after_accounts_when_price_added_after", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 114, NumTxns: 1})

		// Add account first.
		if err := AppendAccountDeclaration(dir, "assets:btc"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		// Now add a price — prices include must come after accounts.
		if _, err := AppendPrice(dir, "2026-01-01", "BTC", "45000.00", "USD"); err != nil {
			t.Fatalf("AppendPrice: %v", err)
		}

		mainData, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatalf("read main.journal: %v", err)
		}
		lines := strings.Split(string(mainData), "\n")

		accountsIdx, pricesIdx := -1, -1
		for i, line := range lines {
			trimmed := strings.TrimSpace(line)
			if trimmed == "include accounts.journal" {
				accountsIdx = i
			}
			if trimmed == "include prices.journal" {
				pricesIdx = i
			}
		}
		if accountsIdx == -1 {
			t.Fatal("include accounts.journal not found in main.journal")
		}
		if pricesIdx == -1 {
			t.Fatal("include prices.journal not found in main.journal")
		}
		if accountsIdx > pricesIdx {
			t.Errorf("accounts include (line %d) should appear before prices include (line %d)", accountsIdx, pricesIdx)
		}
	})
}

func TestDeleteAccountDeclaration(t *testing.T) {
	t.Run("removes_declaration", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 120, NumTxns: 1})

		if err := AppendAccountDeclaration(dir, "assets:checking"); err != nil {
			t.Fatalf("AppendAccountDeclaration 1: %v", err)
		}
		if err := AppendAccountDeclaration(dir, "assets:savings"); err != nil {
			t.Fatalf("AppendAccountDeclaration 2: %v", err)
		}

		if err := DeleteAccountDeclaration(dir, "assets:checking"); err != nil {
			t.Fatalf("DeleteAccountDeclaration: %v", err)
		}

		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatalf("ListAccountDeclarations after delete: %v", err)
		}
		if len(decls) != 1 {
			t.Fatalf("expected 1 declaration after delete, got %d", len(decls))
		}
		if decls[0].Name != "assets:savings" {
			t.Errorf("remaining Name = %q, want assets:savings", decls[0].Name)
		}
	})

	t.Run("deletes_legacy_aid_line", func(t *testing.T) {
		// Backward compat: delete works on lines that still have the old ; aid:xxx comment.
		dir := t.TempDir()
		content := "; float: account declarations\n" +
			"account assets:checking  ; aid:a1b2c3d4\n" +
			"account assets:savings\n"
		if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}

		if err := DeleteAccountDeclaration(dir, "assets:checking"); err != nil {
			t.Fatalf("DeleteAccountDeclaration: %v", err)
		}

		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatalf("ListAccountDeclarations after delete: %v", err)
		}
		if len(decls) != 1 || decls[0].Name != "assets:savings" {
			t.Errorf("expected [assets:savings], got %v", decls)
		}
	})

	t.Run("not_found", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 121, NumTxns: 1})

		if err := AppendAccountDeclaration(dir, "assets:checking"); err != nil {
			t.Fatalf("AppendAccountDeclaration: %v", err)
		}

		err := DeleteAccountDeclaration(dir, "assets:nonexistent")
		if err == nil {
			t.Fatal("expected error for non-existent account, got nil")
		}
		if !errors.Is(err, ErrNotFound) {
			t.Errorf("expected ErrNotFound, got: %v", err)
		}
	})

	t.Run("no_accounts_file", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 122, NumTxns: 1})

		err := DeleteAccountDeclaration(dir, "assets:checking")
		if err == nil {
			t.Fatal("expected error when accounts.journal absent, got nil")
		}
	})
}

func TestEnsureAccountsInclude(t *testing.T) {
	t.Run("idempotent", func(t *testing.T) {
		dir := testgen.GenerateDataDir(t, testgen.Options{Seed: 130, NumTxns: 1})

		for i := range 3 {
			if _, err := EnsureAccountsInclude(dir); err != nil {
				t.Fatalf("EnsureAccountsInclude #%d: %v", i+1, err)
			}
		}

		mainData, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatal(err)
		}
		count := strings.Count(string(mainData), "include accounts.journal")
		if count != 1 {
			t.Errorf("expected 1 accounts include, found %d", count)
		}
	})
}

func TestSetDirectiveTag(t *testing.T) {
	const closed, kind = hledger.ClosedAccountTag, hledger.KindAccountTag
	set := func(v string) *string { return &v }
	tests := []struct {
		name  string
		line  string // may include comment lines under the directive
		tag   string
		value *string // nil removes the tag
		want  string
	}{
		{name: "close bare", line: "account assets:old", tag: closed, value: set(""), want: "account assets:old  ; float-closed:"},
		{name: "close with type tag", line: "account assets:old  ; type: A", tag: closed, value: set(""), want: "account assets:old  ; type: A, float-closed:"},
		{name: "close already closed", line: "account assets:old  ; float-closed:", tag: closed, value: set(""), want: "account assets:old  ; float-closed:"},
		{name: "reopen only tag", line: "account assets:old  ; float-closed:", tag: closed, want: "account assets:old"},
		{name: "reopen keeps other tags", line: "account assets:old  ; type: A, float-closed:", tag: closed, want: "account assets:old  ; type: A"},
		{name: "reopen tag first", line: "account assets:old  ; float-closed:, type: A", tag: closed, want: "account assets:old  ; type: A"},
		{name: "reopen open account", line: "account assets:old  ; type: A", tag: closed, want: "account assets:old  ; type: A"},
		{name: "reopen bare", line: "account assets:old", tag: closed, want: "account assets:old"},

		{name: "set value", line: "account a", tag: kind, value: set("cash"), want: "account a  ; float-kind: cash"},
		{name: "replace in place", line: "account a  ; type: A, float-kind: cash, float-liquid: yes", tag: kind, value: set("vehicle"), want: "account a  ; type: A, float-kind: vehicle, float-liquid: yes"},
		{name: "same value keeps the line", line: "account a    ;float-kind:cash ", tag: kind, value: set("cash"), want: "account a    ;float-kind: cash"},
		{name: "replace drops repeats", line: "account a  ; float-kind: x, float-kind: y", tag: kind, value: set("cash"), want: "account a  ; float-kind: cash"},
		{name: "remove keeps text before the tag", line: "account a  ; joint account float-kind: cash, type: A", tag: kind, want: "account a  ; joint account, type: A"},
		{name: "replace keeps text before the tag", line: "account a  ; joint account float-kind: cash", tag: kind, value: set("vehicle"), want: "account a  ; joint account float-kind: vehicle"},
		{name: "add after free text", line: "account a  ; joint account", tag: kind, value: set("cash"), want: "account a  ; joint account, float-kind: cash"},
		{name: "tag name inside another tag's value", line: "account a  ; note: was float-kind: cash", tag: kind, want: "account a  ; note: was float-kind: cash"},
		{name: "longer tag name", line: "account a  ; xfloat-kind: cash", tag: kind, value: set("cash"), want: "account a  ; xfloat-kind: cash, float-kind: cash"},
		{name: "empty comment", line: "account a  ;", tag: kind, value: set("cash"), want: "account a  ; float-kind: cash"},
		{name: "semicolon in the name", line: "account a ; b", tag: kind, value: set("cash"), want: "account a ; b  ; float-kind: cash"},
		{name: "keeps CRLF", line: "account a  ; type: A\r", tag: kind, value: set("cash"), want: "account a  ; type: A, float-kind: cash\r"},

		{name: "comment lines are left alone", line: "account a\n    ; opened 2019, branch 12", tag: kind, value: set("cash"), want: "account a  ; float-kind: cash\n    ; opened 2019, branch 12"},
		{name: "replace on a comment line", line: "account a  ; type: A\n    ; float-kind: cash, note: x", tag: kind, value: set("vehicle"), want: "account a  ; type: A\n    ; float-kind: vehicle, note: x"},
		{name: "remove from every line", line: "account a  ; float-kind: x\n\t; float-kind: y\n\t; note: z", tag: kind, want: "account a\n\t; note: z"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := strings.Join(setDirectiveTag(strings.Split(tt.line, "\n"), tt.tag, tt.value), "\n")
			if got != tt.want {
				t.Errorf("setDirectiveTag(%q, %s) = %q, want %q", tt.line, tt.tag, got, tt.want)
			}
		})
	}
}

func TestSetAccountMetadata(t *testing.T) {
	const initial = `; my accounts
account assets:bank  ; type: A
    ; opened 2019
account assets:house  ; float-kind: vehicle, float-closed:

account liabilities:amex
`
	p := func(v string) *string { return &v }
	tests := []struct {
		name    string
		account string
		meta    AccountMetadata
		want    string // text replacing initial; "" = unchanged
	}{
		{
			name: "set all", account: "liabilities:amex",
			meta: AccountMetadata{Kind: p("credit-card"), Liquid: p("yes"), CreditLimit: p("15000 USD")},
			want: strings.Replace(initial, "liabilities:amex", "liabilities:amex  ; float-kind: credit-card, float-liquid: yes, float-credit-limit: 15000 USD", 1),
		},
		{
			name: "keeps other tags and comment lines", account: "assets:bank",
			meta: AccountMetadata{Kind: p("cash"), Liquid: p("yes")},
			want: strings.Replace(initial, "type: A\n", "type: A, float-kind: cash, float-liquid: yes\n", 1),
		},
		{
			name: "nil leaves a tag, empty removes it", account: "assets:house",
			meta: AccountMetadata{Kind: p(""), Liquid: p("no")},
			want: strings.Replace(initial, "float-kind: vehicle, float-closed:", "float-closed:, float-liquid: no", 1),
		},
		{name: "same value", account: "assets:house", meta: AccountMetadata{Kind: p("vehicle")}},
		{name: "nothing given", account: "assets:house"},
		{
			name: "undeclared account is declared", account: "assets:new",
			meta: AccountMetadata{Kind: p("cash"), CreditLimit: p("")},
			want: initial + "account assets:new  ; float-kind: cash\n",
		},
		{name: "clearing an undeclared account", account: "assets:new", meta: AccountMetadata{Kind: p("")}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for name, text := range map[string]string{"main.journal": "include accounts.journal\n", "accounts.journal": initial} {
				if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			changed, err := SetAccountMetadata(dir, tt.account, tt.meta)
			if err != nil {
				t.Fatal(err)
			}
			got, err := os.ReadFile(filepath.Join(dir, "accounts.journal"))
			if err != nil {
				t.Fatal(err)
			}
			want := tt.want
			if want == "" {
				want = initial
			}
			if string(got) != want {
				t.Errorf("accounts.journal =\n%s\nwant\n%s", got, want)
			}
			if changed != (tt.want != "") {
				t.Errorf("changed = %v, want %v", changed, tt.want != "")
			}
		})
	}
}

func TestSetAccountMetadata_RejectsUnsafeText(t *testing.T) {
	p := func(v string) *string { return &v }
	dir := t.TempDir()
	for _, tt := range []struct {
		account string
		meta    AccountMetadata
	}{
		{"assets:a", AccountMetadata{Kind: p("cash, type: X")}},
		{"assets:a", AccountMetadata{Kind: p("cash\naccount b")}},
		{"assets:a", AccountMetadata{CreditLimit: p("15,000 USD")}},
		{"assets:a", AccountMetadata{Liquid: p("yes; no")}},
		{"", AccountMetadata{Kind: p("cash")}},
		{" assets:a", AccountMetadata{Kind: p("cash")}},
		{"assets:a  ; type: X", AccountMetadata{Kind: p("cash")}},
		{"assets:a ; type: X", AccountMetadata{Kind: p("cash")}},
		{"assets:a\naccount b", AccountMetadata{Kind: p("cash")}},
		{"assets:a\tb", AccountMetadata{Kind: p("cash")}},
	} {
		if _, err := SetAccountMetadata(dir, tt.account, tt.meta); err == nil {
			t.Errorf("SetAccountMetadata(%q, %+v) accepted unsafe text", tt.account, tt.meta)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "accounts.journal")); !os.IsNotExist(err) {
		t.Errorf("a rejected call wrote accounts.journal (err %v)", err)
	}
}

func TestAccountDeclarationMetadata(t *testing.T) {
	dir := t.TempDir()
	text := `account assets:bank  ; float-kind: cash, float-liquid: yes
account assets:bank:cd  ; float-kind:
    ; float-liquid: no
account liabilities:amex  ; float-credit-limit: 15000 USD
`
	if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	show := func(v *string) string {
		if v == nil {
			return "-"
		}
		return "[" + *v + "]"
	}
	list := func() string {
		t.Helper()
		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, d := range decls {
			out = append(out, strings.Join([]string{d.Name, show(d.Kind), show(d.Liquid), show(d.CreditLimit)}, " "))
		}
		return strings.Join(out, "\n")
	}
	if got, want := list(), "assets:bank [cash] [yes] -\nassets:bank:cd [] [no] -\nliabilities:amex - - [15000 USD]"; got != want {
		t.Errorf("declarations =\n%s\nwant\n%s", got, want)
	}

	// Renames keep the tags; deleting takes the comment lines along instead of
	// leaving them to the directive above.
	if err := RenameAccountDeclaration(dir, "assets:bank", "assets:chase"); err != nil {
		t.Fatal(err)
	}
	if err := DeleteAccountDeclaration(dir, "assets:chase:cd"); err != nil {
		t.Fatal(err)
	}
	if got, want := list(), "assets:chase [cash] [yes] -\nliabilities:amex - - [15000 USD]"; got != want {
		t.Errorf("after rename and delete =\n%s\nwant\n%s", got, want)
	}
}

func TestSetAccountClosed(t *testing.T) {
	writeAccounts := func(t *testing.T, content string) string {
		t.Helper()
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.journal"), []byte("include accounts.journal\n"), 0644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
		return dir
	}
	readAccounts := func(t *testing.T, dir string) string {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(dir, "accounts.journal"))
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	t.Run("close and reopen declared account", func(t *testing.T) {
		dir := writeAccounts(t, "account assets:checking\naccount assets:old  ; type: A\n")
		if err := SetAccountClosed(dir, "assets:old", true); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:checking\naccount assets:old  ; type: A, float-closed:\n"; got != want {
			t.Errorf("after close:\n%q\nwant\n%q", got, want)
		}
		decls, err := ListAccountDeclarations(dir)
		if err != nil {
			t.Fatal(err)
		}
		if decls[0].Closed || !decls[1].Closed {
			t.Errorf("Closed flags = %v, %v; want false, true", decls[0].Closed, decls[1].Closed)
		}
		if err := SetAccountClosed(dir, "assets:old", false); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:checking\naccount assets:old  ; type: A\n"; got != want {
			t.Errorf("after reopen:\n%q\nwant\n%q", got, want)
		}
	})

	t.Run("close undeclared account declares it", func(t *testing.T) {
		dir := writeAccounts(t, "account assets:checking\n")
		if err := SetAccountClosed(dir, "assets:old", true); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:checking\naccount assets:old  ; float-closed:\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("reopen undeclared account is a no-op", func(t *testing.T) {
		dir := writeAccounts(t, "account assets:checking\n")
		if err := SetAccountClosed(dir, "assets:old", false); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:checking\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("close undeclared account when file lacks final newline", func(t *testing.T) {
		dir := writeAccounts(t, "account assets:checking")
		if err := SetAccountClosed(dir, "assets:old", true); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:checking\naccount assets:old  ; float-closed:\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})

	t.Run("close with no accounts file creates it and the include", func(t *testing.T) {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "main.journal"), nil, 0644); err != nil {
			t.Fatal(err)
		}
		if err := SetAccountClosed(dir, "assets:old", true); err != nil {
			t.Fatal(err)
		}
		if got := readAccounts(t, dir); !strings.HasSuffix(got, "account assets:old  ; float-closed:\n") {
			t.Errorf("accounts.journal = %q, want closed declaration appended", got)
		}
		mainJournal, err := os.ReadFile(filepath.Join(dir, "main.journal"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(mainJournal), "include accounts.journal") {
			t.Errorf("main.journal = %q, want accounts include", mainJournal)
		}
	})

	t.Run("reopen with no accounts file is a no-op", func(t *testing.T) {
		dir := t.TempDir()
		if err := SetAccountClosed(dir, "assets:old", false); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Stat(filepath.Join(dir, "accounts.journal")); !os.IsNotExist(err) {
			t.Errorf("accounts.journal should not be created, stat err = %v", err)
		}
	})

	t.Run("rename preserves closed tag", func(t *testing.T) {
		dir := writeAccounts(t, "account assets:old  ; float-closed:\naccount assets:old:sub\n")
		if err := RenameAccountDeclaration(dir, "assets:old", "assets:legacy"); err != nil {
			t.Fatal(err)
		}
		if got, want := readAccounts(t, dir), "account assets:legacy  ; float-closed:\naccount assets:legacy:sub\n"; got != want {
			t.Errorf("got %q, want %q", got, want)
		}
	})
}

func TestListAccountDeclarationsClosedDetection(t *testing.T) {
	tests := []struct {
		name string
		line string
		want bool
	}{
		{name: "only tag", line: "account a  ; float-closed:", want: true},
		{name: "after comma and space", line: "account a  ; type: A, float-closed:", want: true},
		{name: "after comma no space", line: "account a  ; type: A,float-closed:", want: true},
		{name: "with value", line: "account a  ; float-closed: 2026-01-01", want: true},
		{name: "no comment", line: "account a", want: false},
		{name: "other tag", line: "account a  ; type: A", want: false},
		{name: "prefixed tag name", line: "account a  ; not-float-closed:", want: false},
		{name: "mentioned in value", line: "account a  ; note: was float-closed", want: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, "accounts.journal"), []byte(tt.line+"\n"), 0644); err != nil {
				t.Fatal(err)
			}
			decls, err := ListAccountDeclarations(dir)
			if err != nil {
				t.Fatal(err)
			}
			if len(decls) != 1 || decls[0].Closed != tt.want {
				t.Errorf("decls = %+v, want one with Closed=%v", decls, tt.want)
			}
		})
	}
}
