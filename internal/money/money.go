// Package money holds the only money arithmetic in the app.
//
// Rules (PLAN.md §1.5, §4, §7):
//   - Amounts are int64 minor units (tetri / cents). Never float64.
//   - FX rates are int64 micros: GEL per 1 unit of foreign currency × 1 000 000.
//   - Every rounding is half-even (banker's rounding).
//   - Decimal input (user entry, NBG JSON numbers) is parsed from strings.
package money

import (
	"errors"
	"fmt"
	"math/big"
	"strings"
)

// Minor is an amount in minor units (1/100 of the major unit for GEL, USD, EUR).
type Minor int64

// Currency is an ISO 4217 code.
type Currency string

const (
	GEL Currency = "GEL"
	USD Currency = "USD"
	EUR Currency = "EUR"
)

// MicrosPerUnit is the fixed-point scale of FX rates.
const MicrosPerUnit = 1_000_000

// Supported lists the currencies the app accepts for entries.
var Supported = []Currency{GEL, USD, EUR}

var (
	ErrUnsupportedCurrency = errors.New("money: unsupported currency")
	ErrInvalidAmount       = errors.New("money: invalid decimal amount")
	ErrOverflow            = errors.New("money: amount overflows int64")
	ErrInvalidRate         = errors.New("money: invalid rate")
)

// ParseCurrency validates and normalises a currency code.
func ParseCurrency(s string) (Currency, error) {
	c := Currency(strings.ToUpper(strings.TrimSpace(s)))
	for _, s := range Supported {
		if c == s {
			return c, nil
		}
	}
	return "", fmt.Errorf("%w: %q", ErrUnsupportedCurrency, s)
}

// Symbol returns the display symbol for a currency.
func (c Currency) Symbol() string {
	switch c {
	case GEL:
		return "₾"
	case USD:
		return "$"
	case EUR:
		return "€"
	}
	return string(c)
}

// Exponent returns the number of minor-unit decimals. All supported currencies use 2.
func (c Currency) Exponent() int { return 2 }

// ParseDecimal parses a decimal string ("12", "12.5", "-3,40", "1 234.56") into
// a fixed-point integer with `scale` decimals, rounding half-even when the input
// has more decimals than scale. Both '.' and ',' are accepted as the decimal
// separator; spaces, NBSP and '_' are ignored as group separators. When both '.'
// and ',' appear, the last one is the decimal separator and the other is a group
// separator.
func ParseDecimal(s string, scale int) (int64, error) {
	s = strings.TrimSpace(s)
	s = strings.NewReplacer(" ", "", " ", "", " ", "", "_", "").Replace(s)
	if s == "" {
		return 0, ErrInvalidAmount
	}
	lastDot, lastComma := strings.LastIndex(s, "."), strings.LastIndex(s, ",")
	switch {
	case lastDot >= 0 && lastComma >= 0:
		if lastDot > lastComma {
			s = strings.ReplaceAll(s, ",", "")
		} else {
			s = strings.ReplaceAll(s, ".", "")
			s = strings.Replace(s, ",", ".", 1)
		}
	case lastComma >= 0:
		if strings.Count(s, ",") > 1 {
			return 0, ErrInvalidAmount
		}
		s = strings.Replace(s, ",", ".", 1)
	}
	r, ok := new(big.Rat).SetString(s)
	if !ok || strings.ContainsAny(s, "eE/") {
		return 0, fmt.Errorf("%w: %q", ErrInvalidAmount, s)
	}
	scaled := new(big.Rat).Mul(r, new(big.Rat).SetInt(pow10(scale)))
	return ratHalfEven(scaled)
}

// ParseMinor parses a major-unit decimal string into minor units for currency c.
func ParseMinor(s string, c Currency) (Minor, error) {
	v, err := ParseDecimal(s, c.Exponent())
	return Minor(v), err
}

// RateMicros converts an NBG quote ("rate" GEL per "quantity" units) into
// micros per single unit, half-even. rate is the decimal string of the JSON number.
func RateMicros(rate string, quantity int64) (int64, error) {
	if quantity <= 0 {
		return 0, fmt.Errorf("%w: quantity %d", ErrInvalidRate, quantity)
	}
	r, ok := new(big.Rat).SetString(strings.TrimSpace(rate))
	if !ok || r.Sign() <= 0 {
		return 0, fmt.Errorf("%w: %q", ErrInvalidRate, rate)
	}
	r.Mul(r, big.NewRat(MicrosPerUnit, quantity))
	return ratHalfEven(r)
}

// ToGEL converts an amount in a foreign currency to GEL minor units using a rate
// in micros (GEL per 1 unit). Both currencies have 2 decimals, so
// gel_minor = amount_minor × micros / 1e6, half-even. GEL→GEL is the identity.
func ToGEL(amount Minor, rateMicros int64) (Minor, error) {
	if rateMicros <= 0 {
		return 0, fmt.Errorf("%w: %d micros", ErrInvalidRate, rateMicros)
	}
	r := new(big.Rat).SetFrac(
		new(big.Int).Mul(big.NewInt(int64(amount)), big.NewInt(rateMicros)),
		big.NewInt(MicrosPerUnit),
	)
	v, err := ratHalfEven(r)
	return Minor(v), err
}

// FromGEL converts GEL minor units into a foreign currency at rateMicros, half-even.
func FromGEL(gel Minor, rateMicros int64) (Minor, error) {
	if rateMicros <= 0 {
		return 0, fmt.Errorf("%w: %d micros", ErrInvalidRate, rateMicros)
	}
	r := new(big.Rat).SetFrac(
		new(big.Int).Mul(big.NewInt(int64(gel)), big.NewInt(MicrosPerUnit)),
		big.NewInt(rateMicros),
	)
	v, err := ratHalfEven(r)
	return Minor(v), err
}

// Convert converts between any two currencies given GEL-per-unit micros for each
// (pass MicrosPerUnit for GEL). It goes through GEL with exact rational math and
// rounds once, half-even.
func Convert(amount Minor, fromMicros, toMicros int64) (Minor, error) {
	if fromMicros <= 0 || toMicros <= 0 {
		return 0, ErrInvalidRate
	}
	r := new(big.Rat).SetFrac(
		new(big.Int).Mul(big.NewInt(int64(amount)), big.NewInt(fromMicros)),
		big.NewInt(toMicros),
	)
	v, err := ratHalfEven(r)
	return Minor(v), err
}

// Add returns a+b or ErrOverflow.
func Add(a, b Minor) (Minor, error) {
	s := a + b
	if (b > 0 && s < a) || (b < 0 && s > a) {
		return 0, ErrOverflow
	}
	return s, nil
}

// MulDiv returns a × num / den rounded half-even (shares, pace, forecasts).
func MulDiv(a Minor, num, den int64) (Minor, error) {
	if den == 0 {
		return 0, errors.New("money: division by zero")
	}
	r := new(big.Rat).SetFrac(new(big.Int).Mul(big.NewInt(int64(a)), big.NewInt(num)), big.NewInt(den))
	v, err := ratHalfEven(r)
	return Minor(v), err
}

// Decimal renders minor units as a plain machine decimal ("-1234.50").
func (m Minor) Decimal() string {
	neg := m < 0
	u := uint64(m)
	if neg {
		u = uint64(-m) // works for MinInt64 via two's complement
	}
	s := fmt.Sprintf("%d.%02d", u/100, u%100)
	if neg {
		return "-" + s
	}
	return s
}

// Format renders an amount for display (PLAN.md §6.1):
//
//	ka: "3 572,60 ₾", "$3 572,60"   (NBSP group separator, comma decimals)
//	en: "3,572.60 ₾", "$3,572.60"
//
// GEL's ₾ is a suffix; $ and € are prefixes. Negative amounts get a leading U+2212.
func Format(m Minor, c Currency, locale string) string {
	group, dec := ",", "."
	if locale == "ka" {
		group, dec = " ", ","
	}
	neg := m < 0
	u := uint64(m)
	if neg {
		u = uint64(-m)
	}
	whole := groupDigits(fmt.Sprintf("%d", u/100), group)
	body := fmt.Sprintf("%s%s%02d", whole, dec, u%100)
	sign := ""
	if neg {
		sign = "−"
	}
	if c == GEL || (c != USD && c != EUR) {
		return sign + body + " " + c.Symbol()
	}
	return sign + c.Symbol() + body
}

func groupDigits(s, sep string) string {
	if len(s) <= 3 {
		return s
	}
	var b strings.Builder
	pre := len(s) % 3
	if pre > 0 {
		b.WriteString(s[:pre])
	}
	for i := pre; i < len(s); i += 3 {
		if b.Len() > 0 {
			b.WriteString(sep)
		}
		b.WriteString(s[i : i+3])
	}
	return b.String()
}

func pow10(n int) *big.Int {
	return new(big.Int).Exp(big.NewInt(10), big.NewInt(int64(n)), nil)
}

// ratHalfEven rounds r to the nearest integer, ties to even, and checks int64 range.
func ratHalfEven(r *big.Rat) (int64, error) {
	num, den := r.Num(), r.Denom()
	q, rem := new(big.Int).QuoRem(num, den, new(big.Int)) // truncates toward zero
	if rem.Sign() != 0 {
		twice := new(big.Int).Mul(new(big.Int).Abs(rem), big.NewInt(2))
		cmp := twice.Cmp(den)
		if cmp > 0 || (cmp == 0 && q.Bit(0) == 1) {
			if num.Sign() < 0 {
				q.Sub(q, big.NewInt(1))
			} else {
				q.Add(q, big.NewInt(1))
			}
		}
	}
	if !q.IsInt64() {
		return 0, ErrOverflow
	}
	return q.Int64(), nil
}
