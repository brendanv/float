package ledger_test

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
	floatv1connect "github.com/brendanv/float/gen/float/v1/floatv1connect"
	"github.com/brendanv/float/internal/accountkind"
	serverledger "github.com/brendanv/float/internal/server/ledger"
	"google.golang.org/protobuf/proto"
)

const metadataAccounts = `account assets:bank
account assets:bank:cd  ; type: A
account liabilities:amex  ; float-closed:
account wallet  ; type: C
account expenses:food
`

func metadataDataDir(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	for name, text := range map[string]string{
		"accounts.journal": metadataAccounts,
		"main.journal": `include accounts.journal

2026-01-01 (cc000001) Opening
    assets:bank:checking     100 USD
    assets:bank:cd            50 USD
    assets:cars:civic         10 USD
    liabilities:amex         -20 USD
    wallet                     5 USD
    expenses:food              1 USD
    equity:opening
`,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func readAccountsJournal(t *testing.T, dir string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, "accounts.journal"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func updateMetadata(t *testing.T, h floatv1connect.LedgerServiceHandler, updates ...*floatv1.AccountMetadataUpdate) error {
	t.Helper()
	_, err := h.UpdateAccountMetadata(t.Context(), connect.NewRequest(&floatv1.UpdateAccountMetadataRequest{Updates: updates}))
	return err
}

func TestListAccountKinds(t *testing.T) {
	h := mustRealHandler(t, metadataDataDir(t))
	resp, err := h.ListAccountKinds(t.Context(), connect.NewRequest(&floatv1.ListAccountKindsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	if got, want := len(resp.Msg.Kinds), len(accountkind.Catalog()); got != want {
		t.Fatalf("got %d kinds, want %d", got, want)
	}
	for _, k := range resp.Msg.Kinds {
		if k.Slug == "" || k.Label == "" || k.Section == floatv1.AccountSection_ACCOUNT_SECTION_UNSPECIFIED {
			t.Errorf("incomplete kind %v", k)
		}
	}
	// Taxable investments are liquid by default.
	if k := resp.Msg.Kinds[1]; k.Slug != "investments" || !k.DefaultLiquid {
		t.Errorf("kinds[1] = %v, want liquid investments", k)
	}
}

func TestUpdateAccountMetadata(t *testing.T) {
	dir := metadataDataDir(t)
	h := mustRealHandler(t, dir)

	// describe renders what ListAccounts reports as "kind liquid limit".
	describe := func() map[string]string {
		t.Helper()
		resp, err := h.ListAccounts(t.Context(), connect.NewRequest(&floatv1.ListAccountsRequest{}))
		if err != nil {
			t.Fatal(err)
		}
		out := map[string]string{}
		for _, a := range resp.Msg.Accounts {
			out[a.FullName] = strings.TrimSpace(fmt.Sprintf("%s %v %s %s", a.Kind, a.Liquid, a.CreditLimit.GetQuantity(), a.CreditLimit.GetCommodity()))
		}
		return out
	}
	expect := func(want map[string]string) {
		t.Helper()
		got := describe()
		for name, w := range want {
			if got[name] != w {
				t.Errorf("%s = %q, want %q", name, got[name], w)
			}
		}
	}

	err := updateMetadata(t, h,
		&floatv1.AccountMetadataUpdate{Account: "assets:bank", Kind: proto.String("cash")},
		// The CD only overrides liquidity and stays cash.
		&floatv1.AccountMetadataUpdate{Account: "assets:bank:cd", Liquidity: floatv1.Liquidity_LIQUIDITY_NOT_LIQUID.Enum()},
		// Neither declared nor posted to: gets declared.
		&floatv1.AccountMetadataUpdate{Account: "assets:cars", Kind: proto.String("vehicle"), Liquidity: floatv1.Liquidity_LIQUIDITY_LIQUID.Enum()},
		&floatv1.AccountMetadataUpdate{Account: " liabilities:amex ", Kind: proto.String("credit-card"), CreditLimit: &floatv1.Amount{Quantity: "15,000", Commodity: "USD"}},
		&floatv1.AccountMetadataUpdate{Account: "wallet", Kind: proto.String("cash")},
	)
	if err != nil {
		t.Fatalf("UpdateAccountMetadata: %v", err)
	}
	want := `account assets:bank  ; float-kind: cash, float-liquid: yes
account assets:bank:cd  ; type: A, float-liquid: no
account liabilities:amex  ; float-closed:, float-kind: credit-card, float-liquid: yes, float-credit-limit: 15000 USD
account wallet  ; type: C, float-kind: cash, float-liquid: yes
account expenses:food
account assets:cars  ; float-kind: vehicle, float-liquid: yes
`
	if got := readAccountsJournal(t, dir); got != want {
		t.Fatalf("accounts.journal =\n%s\nwant\n%s", got, want)
	}
	expect(map[string]string{
		"assets:bank":          "cash true",
		"assets:bank:checking": "cash true",
		"assets:bank:cd":       "cash false",
		"assets:cars:civic":    "vehicle true",
		"liabilities:amex":     "credit-card true 15000 USD",
		"expenses:food":        "false",
	})

	// Declarations report only what is set directly.
	decls, err := h.ListAccountDeclarations(t.Context(), connect.NewRequest(&floatv1.ListAccountDeclarationsRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range decls.Msg.Declarations {
		got := fmt.Sprintf("%s|%s|%s", d.Kind, d.Liquidity, d.CreditLimit.GetQuantity())
		w := map[string]string{
			"assets:bank":      "cash|LIQUIDITY_LIQUID|",
			"assets:bank:cd":   "|LIQUIDITY_NOT_LIQUID|",
			"assets:cars":      "vehicle|LIQUIDITY_LIQUID|",
			"liabilities:amex": "credit-card|LIQUIDITY_LIQUID|15000",
			"wallet":           "cash|LIQUIDITY_LIQUID|",
			"expenses:food":    "|LIQUIDITY_UNSPECIFIED|",
		}[d.Name]
		if got != w {
			t.Errorf("declaration %s = %q, want %q", d.Name, got, w)
		}
	}

	// Unset fields are unchanged, empty ones are cleared, and clearing the
	// kind takes the liquidity along.
	err = updateMetadata(t, h,
		&floatv1.AccountMetadataUpdate{Account: "assets:bank", Kind: proto.String("")},
		&floatv1.AccountMetadataUpdate{Account: "assets:bank:cd", Liquidity: floatv1.Liquidity_LIQUIDITY_UNSPECIFIED.Enum()},
		&floatv1.AccountMetadataUpdate{Account: "assets:cars", Kind: proto.String(""), Liquidity: floatv1.Liquidity_LIQUIDITY_LIQUID.Enum()},
		&floatv1.AccountMetadataUpdate{Account: "liabilities:amex", CreditLimit: &floatv1.Amount{}},
		&floatv1.AccountMetadataUpdate{Account: "wallet"},
		// Clearing is allowed on any account.
		&floatv1.AccountMetadataUpdate{Account: "expenses:food", Kind: proto.String(""), CreditLimit: &floatv1.Amount{}},
	)
	if err != nil {
		t.Fatalf("clearing: %v", err)
	}
	want = `account assets:bank
account assets:bank:cd  ; type: A
account liabilities:amex  ; float-closed:, float-kind: credit-card, float-liquid: yes
account wallet  ; type: C, float-kind: cash, float-liquid: yes
account expenses:food
account assets:cars  ; float-liquid: yes
`
	if got := readAccountsJournal(t, dir); got != want {
		t.Errorf("after clearing =\n%s\nwant\n%s", got, want)
	}
	expect(map[string]string{"assets:bank:checking": "false", "assets:cars:civic": "true"})
}

func TestUpdateAccountMetadata_Rejects(t *testing.T) {
	dir := metadataDataDir(t)
	h := mustRealHandler(t, dir)
	usd := func(q string) *floatv1.Amount { return &floatv1.Amount{Quantity: q, Commodity: "USD"} }
	kind := func(account, slug string) *floatv1.AccountMetadataUpdate {
		return &floatv1.AccountMetadataUpdate{Account: account, Kind: proto.String(slug)}
	}
	liquid := func(account string, l floatv1.Liquidity) *floatv1.AccountMetadataUpdate {
		return &floatv1.AccountMetadataUpdate{Account: account, Liquidity: l.Enum()}
	}
	limit := func(account string, a *floatv1.Amount) *floatv1.AccountMetadataUpdate {
		return &floatv1.AccountMetadataUpdate{Account: account, CreditLimit: a}
	}
	valid := kind("assets:bank", "cash")
	tests := []struct {
		name    string
		updates []*floatv1.AccountMetadataUpdate
		want    string // in the error
	}{
		{"empty batch", nil, "at least one"},
		{"blank account", []*floatv1.AccountMetadataUpdate{valid, kind("  ", "cash")}, "name is required"},
		{"duplicate account", []*floatv1.AccountMetadataUpdate{valid, kind(" assets:bank", "vehicle")}, "more than one update"},
		{"unknown kind", []*floatv1.AccountMetadataUpdate{valid, kind("assets:bank:cd", "yacht")}, `unknown account kind "yacht"`},
		{"kind with a tag in it", []*floatv1.AccountMetadataUpdate{kind("assets:bank", "cash, type: L")}, "unknown account kind"},
		{"liability kind on an asset", []*floatv1.AccountMetadataUpdate{valid, kind("assets:bank:cd", "mortgage")}, "under liabilities"},
		{"asset kind on a liability", []*floatv1.AccountMetadataUpdate{kind("liabilities:amex", "cash")}, "under assets"},
		{"kind on an expense", []*floatv1.AccountMetadataUpdate{kind("expenses:food", "cash")}, "under assets"},
		{"kind on an account hledger can't type", []*floatv1.AccountMetadataUpdate{valid, kind("asets:typo", "cash")}, "under assets"},
		{"liquid expense", []*floatv1.AccountMetadataUpdate{liquid("expenses:food", floatv1.Liquidity_LIQUIDITY_NOT_LIQUID)}, "can be liquid"},
		{"unknown liquidity", []*floatv1.AccountMetadataUpdate{liquid("assets:bank", 9)}, "unknown liquidity"},
		{"limit on an asset", []*floatv1.AccountMetadataUpdate{limit("assets:bank", usd("100"))}, "only liability accounts"},
		{"negative limit", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", usd("-100"))}, "positive number"},
		{"zero limit", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", usd("0.00"))}, "positive number"},
		{"limit with misplaced separator", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", usd("15,00"))}, "positive number"},
		{"limit without commodity", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", &floatv1.Amount{Quantity: "100"})}, "commodity"},
		{"commodity with a tag in it", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", &floatv1.Amount{Quantity: "100", Commodity: "USD, type: A"})}, "commodity"},
		{"commodity with a line break", []*floatv1.AccountMetadataUpdate{limit("liabilities:amex", &floatv1.Amount{Quantity: "100", Commodity: "USD\naccount assets:x"})}, "commodity"},
		{"account with a line break", []*floatv1.AccountMetadataUpdate{kind("assets:bank\naccount assets:x", "cash")}, "line breaks"},
		{"account with a comment", []*floatv1.AccountMetadataUpdate{kind("assets:new  ; type: L", "cash")}, "consecutive spaces"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := updateMetadata(t, h, tt.updates...)
			if connect.CodeOf(err) != connect.CodeInvalidArgument || !strings.Contains(err.Error(), tt.want) {
				t.Errorf("err = %v, want InvalidArgument containing %q", err, tt.want)
			}
			// All or nothing: the valid update in the batch isn't saved.
			if got := readAccountsJournal(t, dir); got != metadataAccounts {
				t.Errorf("accounts.journal changed:\n%s", got)
			}
		})
	}
}

func TestUpdateAccountMetadata_Undo(t *testing.T) {
	c, dir := undoClient(t, 830)
	// Declare the account first so the update edits an existing file.
	if _, err := c.DeclareAccount(t.Context(), connect.NewRequest(&floatv1.DeclareAccountRequest{Name: "assets:vault"})); err != nil {
		t.Fatal(err)
	}
	before := readAccountsJournal(t, dir)

	req := &floatv1.UpdateAccountMetadataRequest{Updates: []*floatv1.AccountMetadataUpdate{
		{Account: "assets:vault", Kind: proto.String("cash")},
		{Account: "liabilities:loan", Kind: proto.String("mortgage")},
	}}
	resp, err := c.UpdateAccountMetadata(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	after := readAccountsJournal(t, dir)
	want := strings.Replace(before, "account assets:vault", "account assets:vault  ; float-kind: cash, float-liquid: yes", 1) +
		"account liabilities:loan  ; float-kind: mortgage, float-liquid: no\n"
	if after != want {
		t.Fatalf("after update =\n%s\nwant\n%s", after, want)
	}
	snapshot := resp.Trailer().Get(serverledger.SnapshotTrailer)

	// Saving the same values again changes nothing: no snapshot, and the
	// first one stays undoable.
	again, err := c.UpdateAccountMetadata(t.Context(), connect.NewRequest(req))
	if err != nil {
		t.Fatal(err)
	}
	if got := again.Trailer().Get(serverledger.SnapshotTrailer); got != "" {
		t.Errorf("no-op update set trailer %q", got)
	}

	undo, err := c.UndoSnapshot(t.Context(), connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: snapshot}))
	if err != nil {
		t.Fatalf("undo: %v", err)
	}
	if got := readAccountsJournal(t, dir); got != before {
		t.Errorf("after undo =\n%s\nwant\n%s", got, before)
	}
	if want := "undo: update account types: 2 accounts"; undo.Msg.Message != want {
		t.Errorf("undo message = %q, want %q", undo.Msg.Message, want)
	}
	if _, err := c.UndoSnapshot(t.Context(), connect.NewRequest(&floatv1.UndoSnapshotRequest{Hash: undo.Msg.Snapshot})); err != nil {
		t.Fatalf("redo: %v", err)
	}
	if got := readAccountsJournal(t, dir); got != after {
		t.Errorf("after redo =\n%s\nwant\n%s", got, after)
	}
}
