package reports

import (
	"testing"
	"time"

	"github.com/google/uuid"

	"budgetting/internal/money"
)

func i64(v int64) *int64 { return &v }

func TestSharePctAndDeltaPct(t *testing.T) {
	cases := []struct{ part, total, want int64 }{
		{9000, 17000, 53}, {2000, 17000, 12}, {1500, 17000, 9}, {1, 200, 0}, {3, 200, 2}, {0, 0, 0}, {5, 0, 0}, {100, 100, 100},
	}
	for _, c := range cases {
		if got, err := SharePct(money.Minor(c.part), money.Minor(c.total)); err != nil || got != c.want {
			t.Errorf("share %d/%d = %d (%v), want %d", c.part, c.total, got, err, c.want)
		}
	}
	deltas := []struct {
		cur, prev int64
		want      *int64
	}{
		{62200, 2000, i64(3010)}, {700, 2000, i64(-65)}, {100, 0, nil}, {0, 0, nil}, {0, 500, i64(-100)},
		{1005, 1000, i64(0)}, {1015, 1000, i64(2)}, {985, 1000, i64(-2)}, // half-even: 0.5 → 0, 1.5 → 2, −1.5 → −2
	}
	for _, d := range deltas {
		got, err := DeltaPct(money.Minor(d.cur), money.Minor(d.prev))
		if err != nil || ptr(got) != ptr(d.want) || (got == nil) != (d.want == nil) {
			t.Errorf("delta %d vs %d = %v, want %v", d.cur, d.prev, got, d.want)
		}
	}
}

func testCats() (map[uuid.UUID]CatInfo, uuid.UUID, uuid.UUID, uuid.UUID) {
	g, d, h := uuid.New(), uuid.New(), uuid.New()
	return map[uuid.UUID]CatInfo{
		g: {ID: &g, Slug: "groceries", ColorSlot: 1, NameKa: "სურსათი", NameEn: "Groceries", Sort: 1},
		d: {ID: &d, Slug: "dining", ColorSlot: 4, NameKa: "კვება", NameEn: "Dining", Sort: 4},
		h: {ID: &h, Slug: "health", ColorSlot: 6, NameKa: "ჯანმრთელობა", NameEn: "Health", Sort: 6},
	}, g, d, h
}

func TestComputeCategoryMonths(t *testing.T) {
	cats, g, d, h := testCats()
	ps := MonthsEnding(per("2026-12"), 3)
	if got := periodStrings(ps); len(got) != 3 || got[0] != "2026-10" || got[2] != "2026-12" {
		t.Fatalf("months %v", got)
	}
	rows := []CatMonthRow{
		{"2026-10", &g, 1000}, {"2026-12", &g, 2500},
		{"2026-11", &d, 3000},
		{"2026-12", nil, 500}, // uncategorised
		{"2026-11", &h, 3000}, // ties with dining → category sort order
		{"2026-09", &h, 9999}, // outside the window
		{"2026-12", &h, 0},
	}
	series, totals, err := ComputeCategoryMonths(ps, cats, rows)
	if err != nil {
		t.Fatal(err)
	}
	order := []string{"groceries", "dining", "health", "other"} // dining and health tie → category sort order
	if len(series) != len(order) {
		t.Fatalf("series %+v", series)
	}
	for i, s := range series {
		if s.Slug != order[i] || len(s.Months) != 3 {
			t.Errorf("%d: %s (%d months), want %s", i, s.Slug, len(s.Months), order[i])
		}
	}
	gro := series[0]
	if gro.TotalMinor != 3500 || gro.Months[0].SpentMinor != 1000 || gro.Months[1].SpentMinor != 0 || gro.Months[2].SpentMinor != 2500 ||
		gro.Months[1].Month != "2026-11" || gro.NameEn != "Groceries" || *gro.ID != g {
		t.Errorf("groceries %+v", gro)
	}
	other := series[3]
	if other.ID != nil || other.ColorSlot != OtherColorSlot || other.NameEn != OtherNameEn || other.TotalMinor != 500 {
		t.Errorf("other %+v", other)
	}
	want := []int64{1000, 6000, 3000}
	for i, w := range want {
		if int64(totals[i].SpentMinor) != w || totals[i].Month != ps[i].String() {
			t.Errorf("total %d: %+v, want %d", i, totals[i], w)
		}
	}
	// No rows: no series, zero totals (never nil).
	series, totals, _ = ComputeCategoryMonths(ps, cats, nil)
	if series == nil || len(series) != 0 || len(totals) != 3 {
		t.Errorf("empty: %v %v", series, totals)
	}
}

func TestComputeTopMerchants(t *testing.T) {
	at := func(d int) time.Time { return time.Date(2026, 12, d, 12, 0, 0, 0, time.UTC) }
	rows := []MerchantRow{
		{Key: "carrefour", LastMerchant: "Carrefour", LastAt: at(2), CategorySlug: "groceries", Count: 2, Spent: 8000},
		{Key: "carrefour", LastMerchant: "carrefour", LastAt: at(4), CategorySlug: "dining", Count: 1, Spent: 1000},
		{Key: "bolt", LastMerchant: "Bolt", LastAt: at(7), CategorySlug: "transport", Count: 1, Spent: 1500},
		// tie on count → larger spend wins the category
		{Key: "aversi", LastMerchant: "Aversi", LastAt: at(5), CategorySlug: "groceries", Count: 1, Spent: 500},
		{Key: "aversi", LastMerchant: "AVERSI", LastAt: at(3), CategorySlug: "health", Count: 1, Spent: 1500},
		{Key: "  ", LastMerchant: "", LastAt: at(1), CategorySlug: "dining", Count: 9, Spent: 99999},
	}
	items, err := ComputeTopMerchants(rows, 17000, 8)
	if err != nil {
		t.Fatal(err)
	}
	want := []MerchantItem{
		{Merchant: "carrefour", Count: 3, SpentMinor: 9000, CategorySlug: "groceries", SharePct: 53},
		{Merchant: "Aversi", Count: 2, SpentMinor: 2000, CategorySlug: "health", SharePct: 12},
		{Merchant: "Bolt", Count: 1, SpentMinor: 1500, CategorySlug: "transport", SharePct: 9},
	}
	if len(items) != len(want) {
		t.Fatalf("items %+v", items)
	}
	for i := range want {
		if items[i] != want[i] {
			t.Errorf("%d: %+v, want %+v", i, items[i], want[i])
		}
	}
	if items, _ = ComputeTopMerchants(rows, 17000, 1); len(items) != 1 || items[0].Merchant != "carrefour" {
		t.Errorf("limit 1: %+v", items)
	}
	if items, _ = ComputeTopMerchants(nil, 0, 8); items == nil || len(items) != 0 {
		t.Errorf("empty: %+v", items)
	}
	// Equal count and spend → slug alphabetically; equal spend → more transactions first.
	tie := []MerchantRow{
		{Key: "x", LastMerchant: "X", LastAt: at(1), CategorySlug: "tickets", Count: 1, Spent: 100},
		{Key: "x", LastMerchant: "X", LastAt: at(1), CategorySlug: "dining", Count: 1, Spent: 100},
		{Key: "y", LastMerchant: "Y", LastAt: at(1), CategorySlug: "health", Count: 5, Spent: 200},
	}
	items, _ = ComputeTopMerchants(tie, 0, 8)
	if items[0].Merchant != "Y" || items[1].CategorySlug != "dining" || items[0].SharePct != 0 {
		t.Errorf("ties: %+v", items)
	}
}

func TestComputeCompareWindow(t *testing.T) {
	at := func(s string) time.Time {
		v, err := time.ParseInLocation("2006-01-02", s, tbs)
		if err != nil {
			panic(err)
		}
		return v
	}
	cases := []struct {
		p, now                   string
		today                    int
		toDate                   bool
		days                     int
		cf, ct, pf, pt, previous string
	}{
		{"2026-12", "2026-12", 13, true, 13, "2026-12-01", "2026-12-14", "2026-11-01", "2026-11-14", "2026-11"},
		{"2026-11", "2026-12", 13, false, 30, "2026-11-01", "2026-12-01", "2026-10-01", "2026-11-01", "2026-10"},
		{"2027-03", "2027-03", 31, true, 31, "2027-03-01", "2027-04-01", "2027-02-01", "2027-03-01", "2027-02"}, // capped at Feb
		{"2027-03", "2027-03", 29, true, 29, "2027-03-01", "2027-03-30", "2027-02-01", "2027-03-01", "2027-02"},
		{"2027-01", "2027-01", 1, true, 1, "2027-01-01", "2027-01-02", "2026-12-01", "2026-12-02", "2026-12"}, // across the year
		{"2027-02", "2026-12", 13, false, 28, "2027-02-01", "2027-03-01", "2027-01-01", "2027-02-01", "2027-01"},
	}
	for _, c := range cases {
		w := ComputeCompareWindow(per(c.p), per(c.now), c.today, tbs)
		if w.ToDate != c.toDate || w.Days != c.days || w.Previous.String() != c.previous ||
			!w.CurFrom.Equal(at(c.cf)) || !w.CurTo.Equal(at(c.ct)) || !w.PrevFrom.Equal(at(c.pf)) || !w.PrevTo.Equal(at(c.pt)) {
			t.Errorf("%s @%s/%d: %+v", c.p, c.now, c.today, w)
		}
	}
}

func TestComputeCompare(t *testing.T) {
	cats, g, d, h := testCats()
	cur := map[uuid.UUID]money.Minor{g: 15000, d: 25500, h: 700, uuid.Nil: 0}
	prev := map[uuid.UUID]money.Minor{h: 2000, g: 0}
	items, tot, err := ComputeCompare(cats, cur, prev)
	if err != nil {
		t.Fatal(err)
	}
	if tot.CurrentMinor != 41200 || tot.PreviousMinor != 2000 || ptr(tot.DeltaPct) != int64(1960) {
		t.Fatalf("total %+v", tot)
	}
	if len(items) != 3 || items[0].Slug != "dining" || items[1].Slug != "groceries" || items[2].Slug != "health" {
		t.Fatalf("items %+v", items)
	}
	if items[0].DeltaPct != nil || ptr(items[2].DeltaPct) != int64(-65) || items[2].PreviousMinor != 2000 {
		t.Errorf("deltas %+v", items)
	}
	// Only previous spending still lists the category; nothing at all → [] and null delta.
	items, tot, _ = ComputeCompare(cats, nil, map[uuid.UUID]money.Minor{d: 100})
	if len(items) != 1 || items[0].CurrentMinor != 0 || ptr(items[0].DeltaPct) != int64(-100) || ptr(tot.DeltaPct) != int64(-100) {
		t.Errorf("prev only %+v %+v", items, tot)
	}
	items, tot, _ = ComputeCompare(cats, nil, nil)
	if items == nil || len(items) != 0 || tot.DeltaPct != nil {
		t.Errorf("empty %+v %+v", items, tot)
	}
}

func TestComputeGoalPoints(t *testing.T) {
	ps := MonthsEnding(per("2026-12"), 4) // Sep … Dec
	created := time.Date(2026, 9, 10, 12, 0, 0, 0, tbs)
	contrib := map[string]money.Minor{"2026-09": 10000, "2026-10": 15000, "2026-11": 10000, "2026-12": -5000}
	pts, err := ComputeGoalPoints(ps, 30000, created, contrib, tbs)
	if err != nil {
		t.Fatal(err)
	}
	want := []int64{10000, 25000, 35000, 30000}
	for i, w := range want {
		if int64(pts[i].SavedMinor) != w || pts[i].Month != ps[i].String() {
			t.Errorf("%d: %+v, want %d", i, pts[i], w)
		}
	}
	// Created in November: earlier months are 0; an opening amount without
	// contributions shows from creation on; the last point is always saved.
	pts, _ = ComputeGoalPoints(ps, 20000, time.Date(2026, 11, 20, 0, 0, 0, 0, tbs), map[string]money.Minor{"2026-11": 15000}, tbs)
	for i, w := range []int64{0, 0, 20000, 20000} {
		if int64(pts[i].SavedMinor) != w {
			t.Errorf("late goal %d: %+v, want %d", i, pts[i], w)
		}
	}
	// Created exactly at the end of October (00:00 Nov 1 Tbilisi) → October is 0.
	pts, _ = ComputeGoalPoints(ps, 500, time.Date(2026, 11, 1, 0, 0, 0, 0, tbs), nil, tbs)
	if pts[1].SavedMinor != 0 || pts[2].SavedMinor != 500 {
		t.Errorf("boundary %+v", pts)
	}
	// Inconsistent history never goes below 0.
	pts, _ = ComputeGoalPoints(ps, 100, created, map[string]money.Minor{"2026-12": 1000}, tbs)
	if pts[2].SavedMinor != 0 || pts[3].SavedMinor != 100 {
		t.Errorf("clamp %+v", pts)
	}
}
