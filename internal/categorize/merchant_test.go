package categorize

import "testing"

func TestMerchantKey(t *testing.T) {
	tests := []struct{ raw, want string }{
		{"SQ *BLUE BOTTLE 0412", "blue bottle"},
		{"Blue Bottle #7", "blue bottle"},
		{"TST* Philz Coffee - 12", "philz coffee"},
		{"PAYPAL *SPOTIFY", "spotify"},
		{"AplPay SQ *BLUE  BOTTLE", "blue bottle"},
		{"POS DEBIT SAFEWAY #1234", "safeway"},
		{"CHECKCARD 0412 STARBUCKS STORE 00123", "starbucks store"},
		{"RECURRING PAYMENT AUTHORIZED ON 04/12 NETFLIX.COM", "netflix"},
		{"AMZN Mktp US*2K4RT6Y1", "amzn mktp us"},
		{"AMAZON.COM", "amazon"},
		{"SHELL57444", "shell"},
		{"SHELL OIL 57444721", "shell oil"},
		{"McDonald's F12345", "mcdonalds"},
		{"UBER TRIP 800-592-8996", "uber trip"},
		{"INTEREST NOV 2026", "interest"},
		{"INTEREST 12DEC", "interest"},
		{"MAY DEPARTMENT STORE", "may department store"},
		{"PAYMENT XXXX1234", "payment"},
		{"7-ELEVEN 33012", "eleven"},
		{"CAFÉ DE FLORE 12", "café de flore"},
		{"スターバックス 123", "スターバックス"},
		// Nothing identifying is left, so the text stays whole.
		{"PAYPAL *1234", "paypal *1234"},
		{"SQ *", "sq *"},
		{"0412  9981", "0412 9981"},
		{"***", "***"},
		{"", ""},
		{"  ", ""},
	}
	for _, tc := range tests {
		if got := merchantKey(tc.raw); got != tc.want {
			t.Errorf("merchantKey(%q) = %q, want %q", tc.raw, got, tc.want)
		}
	}
}
