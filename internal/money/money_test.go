package money

import (
	"errors"
	"math"
	"testing"
)

func TestParseMinor(t *testing.T) {
	cases := []struct {
		in   string
		want Minor
		err  bool
	}{
		{"12", 1200, false},
		{"12.5", 1250, false},
		{"12,50", 1250, false},
		{"1 234.56", 123456, false},
		{"1,234.56", 123456, false},
		{"1.234,56", 123456, false},
		{"-3.40", -340, false},
		{"0.005", 0, false},  // tie → even (0)
		{"0.015", 2, false},  // tie → even (2)
		{"0.025", 2, false},  // tie → even (2)
		{"0.0251", 3, false}, // above tie
		{"-0.015", -2, false},
		{"-0.025", -2, false},
		{"", 0, true},
		{"abc", 0, true},
		{"1e5", 0, true},
		{"1,2,3", 0, true},
		{"99999999999999999999", 0, true},
	}
	for _, c := range cases {
		got, err := ParseMinor(c.in, GEL)
		if c.err {
			if err == nil {
				t.Errorf("ParseMinor(%q) expected error, got %d", c.in, got)
			}
			continue
		}
		if err != nil || got != c.want {
			t.Errorf("ParseMinor(%q) = %d, %v; want %d", c.in, got, err, c.want)
		}
	}
}

func TestRateMicros(t *testing.T) {
	cases := []struct {
		rate string
		qty  int64
		want int64
	}{
		{"2.7012", 1, 2_701_200},
		{"7.0449", 10, 704_490},
		{"7.1978", 1000, 7_198}, // 7197.8 → 7198
		{"0.0000025", 1, 2},     // 2.5 → 2 (even)
		{"0.0000035", 1, 4},     // 3.5 → 4 (even)
		{"2.9124000000000003", 1, 2_912_400},
	}
	for _, c := range cases {
		got, err := RateMicros(c.rate, c.qty)
		if err != nil || got != c.want {
			t.Errorf("RateMicros(%q,%d) = %d, %v; want %d", c.rate, c.qty, got, err, c.want)
		}
	}
	if _, err := RateMicros("2.7", 0); !errors.Is(err, ErrInvalidRate) {
		t.Errorf("zero quantity should fail")
	}
	if _, err := RateMicros("-1", 1); !errors.Is(err, ErrInvalidRate) {
		t.Errorf("negative rate should fail")
	}
}

func TestToGEL(t *testing.T) {
	// $10.00 at 2.7012 → 27.012 GEL → 27.01
	if got, _ := ToGEL(1000, 2_701_200); got != 2701 {
		t.Errorf("got %d", got)
	}
	// tie: 1 cent at 2.5 → 2.5 tetri → 2
	if got, _ := ToGEL(1, 2_500_000); got != 2 {
		t.Errorf("half-even tie got %d", got)
	}
	if got, _ := ToGEL(1, 3_500_000); got != 4 {
		t.Errorf("half-even tie got %d", got)
	}
	if got, _ := ToGEL(-1000, 2_701_200); got != -2701 {
		t.Errorf("negative got %d", got)
	}
	// identity
	if got, _ := ToGEL(12345, MicrosPerUnit); got != 12345 {
		t.Errorf("identity got %d", got)
	}
	// no int64 overflow in the intermediate product
	big := Minor(math.MaxInt64 / 2)
	if got, err := ToGEL(big, 5_000_000); err == nil {
		t.Errorf("expected overflow, got %d", got)
	}
	if got, err := ToGEL(Minor(math.MaxInt64/3), 2_000_000); err != nil || got != Minor(math.MaxInt64/3)*2 {
		t.Errorf("large product: %d %v", got, err)
	}
	if _, err := ToGEL(1, 0); err == nil {
		t.Errorf("zero rate should fail")
	}
}

func TestFromGELAndConvert(t *testing.T) {
	if got, _ := FromGEL(2701, 2_701_200); got != 1000 {
		t.Errorf("FromGEL got %d", got)
	}
	// USD→EUR via GEL: 100.00 USD @2.70 → 270 GEL → @3.00 → 90.00 EUR
	if got, _ := Convert(10000, 2_700_000, 3_000_000); got != 9000 {
		t.Errorf("Convert got %d", got)
	}
}

func TestAddMulDiv(t *testing.T) {
	if _, err := Add(math.MaxInt64, 1); !errors.Is(err, ErrOverflow) {
		t.Error("Add should overflow")
	}
	if _, err := Add(math.MinInt64, -1); !errors.Is(err, ErrOverflow) {
		t.Error("Add should underflow")
	}
	if got, _ := MulDiv(1000, 1, 3); got != 333 {
		t.Errorf("MulDiv got %d", got)
	}
	if got, _ := MulDiv(5, 1, 2); got != 2 { // 2.5 → 2
		t.Errorf("MulDiv tie got %d", got)
	}
}

func TestFormat(t *testing.T) {
	cases := []struct {
		m      Minor
		c      Currency
		locale string
		want   string
	}{
		{357260, GEL, "ka", "3 572,60 ₾"},
		{357260, GEL, "en", "3,572.60 ₾"},
		{357260, USD, "en", "$3,572.60"},
		{357260, EUR, "ka", "€3 572,60"},
		{-1250, GEL, "en", "−12.50 ₾"},
		{5, USD, "en", "$0.05"},
		{123456789, GEL, "en", "1,234,567.89 ₾"},
		{0, GEL, "ka", "0,00 ₾"},
	}
	for _, c := range cases {
		if got := Format(c.m, c.c, c.locale); got != c.want {
			t.Errorf("Format(%d,%s,%s) = %q; want %q", c.m, c.c, c.locale, got, c.want)
		}
	}
	if got := Minor(math.MinInt64).Decimal(); got != "-92233720368547758.08" {
		t.Errorf("MinInt64 decimal %q", got)
	}
	if got := Minor(-5).Decimal(); got != "-0.05" {
		t.Errorf("decimal %q", got)
	}
}

func TestParseCurrency(t *testing.T) {
	if c, err := ParseCurrency(" usd "); err != nil || c != USD {
		t.Errorf("got %v %v", c, err)
	}
	if _, err := ParseCurrency("RUB"); !errors.Is(err, ErrUnsupportedCurrency) {
		t.Error("RUB should be unsupported")
	}
}
