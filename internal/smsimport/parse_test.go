package smsimport

import (
	"testing"
	"time"

	"budgetting/internal/money"
)

var tbilisi = time.FixedZone("Asia/Tbilisi", 4*3600)
var now = time.Date(2026, 12, 13, 18, 0, 0, 0, tbilisi)

// These messages are made-up shapes of typical bank SMS (not verified TBC
// samples); they pin the generic rules: one amount, skip the balance.
func TestParsePayments(t *testing.T) {
	cases := []struct {
		name, text, kind, merchant, cat string
		minor                           int64
		cur                             money.Currency
		at                              string
	}{
		{"multiline en", "Payment: 12.50 GEL\nVISA ***1234\nWOLT TBILISI\n13/12/2026 14:22\nBalance: 523.10 GEL", "expense", "WOLT TBILISI", "dining", 1250, money.GEL, "2026-12-13T14:22"},
		{"balance first", "Balance 900.00 GEL; Purchase 45,30 GEL NIKORA 12.12.2026", "expense", "NIKORA", "groceries", 4530, money.GEL, "2026-12-12T18:00"},
		{"georgian", "გადახდა: 1 250,00 ₾\nბარათი ****5678\nობიექტი: SILKNET\nნაშთი: 3 000,00 ₾", "expense", "SILKNET", "utilities", 125000, money.GEL, ""},
		{"usd subscription", "Purchase USD 20.00 at CLAUDE.AI SUBSCRIPTION card *4321", "expense", "CLAUDE.AI SUBSCRIPTION", "", 2000, money.USD, ""},
		{"income", "თქვენს ანგარიშზე ჩაირიცხა 1,411.00 GEL\nნაშთი: 1 483.19 GEL", "income", "", "", 141100, money.GEL, ""},
	}
	for _, tc := range cases {
		p, reason, ok := Parse(tc.text, tbilisi, now)
		if !ok {
			t.Fatalf("%s: not parsed (%s)", tc.name, reason)
		}
		if p.Kind != tc.kind || p.AmountMinor != tc.minor || p.Currency != tc.cur || p.Merchant != tc.merchant || p.Category != tc.cat {
			t.Fatalf("%s: got %+v", tc.name, p)
		}
		got := ""
		if p.OccurredAt != nil {
			got = p.OccurredAt.Format("2006-01-02T15:04")
		}
		if got != tc.at {
			t.Fatalf("%s: date %q, want %q", tc.name, got, tc.at)
		}
	}
}

func TestParseRefuses(t *testing.T) {
	for text, want := range map[string]string{
		"Your code 482913 for payment 12.50 GEL at WOLT":             ReasonCode,
		"ერთჯერადი კოდი: 1234":                                       ReasonCode,
		"Transaction declined: 80.00 GEL NIKORA, insufficient funds": ReasonDeclined,
		"Dear client, new offers at TBC":                             ReasonNoAmount,
		"Balance: 523.10 GEL":                                        ReasonNoAmount,
		"QISA TEST":                                                  ReasonTest,
		"":                                                           ReasonTest,
	} {
		if _, reason, ok := Parse(text, tbilisi, now); ok || reason != want {
			t.Fatalf("%q: ok=%v reason=%s, want %s", text, ok, reason, want)
		}
	}
}

func TestOldDateIgnored(t *testing.T) {
	p, _, ok := Parse("Payment 5.00 GEL BOLT 01/01/2020 10:00", tbilisi, now)
	if !ok || p.OccurredAt != nil {
		t.Fatalf("old date must fall back to receipt time: %+v", p)
	}
}
