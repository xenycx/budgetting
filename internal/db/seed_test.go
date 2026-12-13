package db_test

import (
	"context"
	"testing"

	"budgetting/internal/db/dbq"
	"budgetting/internal/testdb"
)

func TestSeedCategories(t *testing.T) {
	pool, _ := testdb.New(t)
	q := dbq.New(pool)
	cats, err := q.ListCategories(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	want := []struct {
		slug, ka, en string
		slot         int16
	}{
		{"groceries", "სურსათი", "Groceries", 1},
		{"utilities", "კომუნალურები", "Utilities", 2},
		{"transport", "ტრანსპორტი", "Transport", 3},
		{"dining", "კვება", "Dining", 4},
		{"tickets", "ბილეთები და გართობა", "Tickets & Events", 5},
		{"health", "ჯანმრთელობა", "Health", 6},
	}
	if len(cats) != len(want) {
		t.Fatalf("got %d categories", len(cats))
	}
	for i, w := range want {
		c := cats[i]
		if c.Slug != w.slug || c.NameKa != w.ka || c.NameEn != w.en || c.ColorSlot != w.slot {
			t.Errorf("category %d = %+v, want %+v", i, c, w)
		}
	}
	h, err := q.GetHousehold(context.Background())
	if err != nil || h.PrimaryCurrency != "GEL" || h.DefaultLocale != "ka" {
		t.Fatalf("household %+v %v", h, err)
	}
}
