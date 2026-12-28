package ledger_test

import (
	"reflect"
	"strings"
	"testing"

	"connectrpc.com/connect"
	floatv1 "github.com/brendanv/float/gen/float/v1"
)

func creditUtilization(t *testing.T, accounts, txns string) []string {
	t.Helper()
	h := mustRealHandler(t, accountsDataDir(t, accounts, txns))
	resp, err := h.GetCreditUtilization(t.Context(), connect.NewRequest(&floatv1.GetCreditUtilizationRequest{}))
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, u := range resp.Msg.Utilization {
		out = append(out, amountText(u.Used)+" of "+amountText([]*floatv1.Amount{u.Limit}))
		for _, l := range u.Lines {
			line := "  " + l.Account + " " + amountText([]*floatv1.Amount{l.Limit}) + ":"
			for _, a := range l.Accounts {
				line += " " + a.Account + "=" + amountText(a.Used)
			}
			out = append(out, line)
		}
	}
	return out
}

func TestGetCreditUtilization(t *testing.T) {
	const visa = "account liabilities:visa  ; float-credit-limit: 15000 USD\n"
	tests := []struct {
		name, accounts, txns string
		want                 []string
	}{
		{name: "empty journal"},
		{
			name:     "no limits",
			accounts: "account liabilities:visa\n",
			txns:     "2026-01-01 x\n  liabilities:visa  -5 USD\n  equity\n",
		},
		{
			name:     "limit without a balance",
			accounts: visa,
			want:     []string{" of 15000 USD", "  liabilities:visa 15000 USD:"},
		},
		{
			name: "own limits, an overpaid card, and accounts without a limit",
			accounts: visa + "account liabilities:amex  ; float-credit-limit: 500.50 USD\n" +
				"account liabilities:mortgage  ; float-kind: mortgage\n",
			txns: "2026-01-01 x\n  liabilities:visa  -200.25 USD\n  liabilities:amex  20 USD\n  liabilities:mortgage  -9000 USD\n  equity\n",
			want: []string{"180.25 USD of 15500.50 USD",
				"  liabilities:amex 500.50 USD: liabilities:amex=-20 USD",
				"  liabilities:visa 15000 USD: liabilities:visa=200.25 USD"},
		},
		{
			name: "a parent's limit is shared, except by a sub-account with its own",
			accounts: "account liabilities:cards  ; float-credit-limit: 1000 USD\n" +
				"account liabilities:cards:store  ; float-credit-limit: 100 USD\n",
			txns: "2026-01-01 x\n  liabilities:cards:a  -10 USD\n  liabilities:cards:b  -20 USD\n  liabilities:cards:store  -30 USD\n  liabilities:cards2  -7 USD\n  equity\n",
			want: []string{"60 USD of 1100 USD",
				"  liabilities:cards 1000 USD: liabilities:cards:a=10 USD liabilities:cards:b=20 USD",
				"  liabilities:cards:store 100 USD: liabilities:cards:store=30 USD"},
		},
		{
			name: "empty and unparsable limits count neither as limit nor as used",
			accounts: visa + "account liabilities:visa:empty  ; float-credit-limit:\n" +
				"account liabilities:odd  ; float-credit-limit: lots\n",
			txns: "2026-01-01 x\n  liabilities:visa  -1 USD\n  liabilities:visa:empty  -2 USD\n  liabilities:odd  -4 USD\n  equity\n",
			want: []string{"1 USD of 15000 USD", "  liabilities:visa 15000 USD: liabilities:visa=1 USD"},
		},
		{
			name: "closed accounts and assets are left out",
			accounts: visa + "account liabilities:visa:old  ; float-closed:\n" +
				"account liabilities:gone  ; float-closed:, float-credit-limit: 700 USD\n" +
				"account assets:bank  ; float-credit-limit: 900 USD\n",
			txns: "2026-01-01 x\n  liabilities:visa  -1 USD\n  liabilities:visa:old  -2 USD\n  liabilities:gone:sub  -4 USD\n  assets:bank  -8 USD\n  equity\n",
			want: []string{"1 USD of 15000 USD", "  liabilities:visa 15000 USD: liabilities:visa=1 USD"},
		},
		{
			name: "limits in two currencies are totalled apart, each valued in its own",
			accounts: "account liabilities:euro  ; float-credit-limit: 2000 EUR\n" + visa +
				"account liabilities:travel  ; float-credit-limit: 300 USD\n",
			txns: "P 2026-01-01 EUR 2 USD\n2026-01-01 x\n  liabilities:euro  -100 EUR\n  liabilities:euro  -50 USD\n  equity\n" +
				"2026-01-02 x\n  liabilities:travel  -10 EUR\n  liabilities:travel  -3 XYZ\n  equity\n",
			want: []string{"20 USD, 3 XYZ of 15300 USD",
				"  liabilities:travel 300 USD: liabilities:travel=20 USD, 3 XYZ",
				"  liabilities:visa 15000 USD:",
				"125 EUR of 2000 EUR",
				"  liabilities:euro 2000 EUR: liabilities:euro=125 EUR"},
		},
		{
			name:     "account names are matched literally",
			accounts: "account liabilities:a+b (x|y) 'z  ; float-credit-limit: 10 USD\n",
			txns:     "2026-01-01 x\n  liabilities:a+b (x|y) 'z  -1 USD\n  liabilities:aab x  -2 USD\n  equity\n",
			want:     []string{"1 USD of 10 USD", "  liabilities:a+b (x|y) 'z 10 USD: liabilities:a+b (x|y) 'z=1 USD"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := creditUtilization(t, tt.accounts, tt.txns); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(tt.want, "\n"))
			}
		})
	}
}
