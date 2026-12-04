package handlers

import (
	"testing"
	"time"
)

func TestDashboardData(t *testing.T) {
	h := newDepotTestHandlers(t)
	h.market = fakeMarket{
		prices: map[string]float64{"CHFETF.SW": 102},
		cur:    map[string]string{"CHFETF.SW": "CHF"},
		prev:   map[string]float64{"CHFETF.SW": 100},
	}
	mustExec(t, h, `UPDATE accounts SET balance = 1000 WHERE id = 1`)
	mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, category, description, kind) VALUES
		(1, 1, 5000, '2026-12-01', 'Lohn', 'Lohn', 'income'),
		(1, 1, 120, '2026-12-02', 'Lebensmittel', 'Coop', 'expense'),
		(1, 1, 300, '2026-12-03', 'Sparplan', 'ETF', 'expense'),
		(1, 1, 999, '2026-11-30', 'Wohnen', 'Miete', 'expense'),
		(1, 1, 1, '2026-12-03', '', 'a', 'expense'),
		(1, 1, 1, '2026-12-03', '', 'b', 'expense'),
		(1, 1, 1, '2026-12-03', '', 'c', 'expense'),
		(1, 1, 1, '2026-12-03', '', 'd', 'expense')`)
	mustExec(t, h, `INSERT INTO holdings (ticker, quantity, purchase_price, purchase_date) VALUES ('CHFETF.SW', 10, 90, '2026-01-01')`)
	mustExec(t, h, `INSERT INTO other_assets (name, type, current_value) VALUES ('Säule 3a', 'pension', 5000)`)

	v, err := h.dashboardData(time.Date(2026, 12, 4, 12, 0, 0, 0, time.Local))
	if err != nil {
		t.Fatal(err)
	}
	if v.MonthName != "Dezember" || v.MonthKey != "2026-12" || v.MonthIncome != 5000 || v.MonthExpense != 124 {
		t.Errorf("Monat: %s %s rein %v aus %v (Sparplan zählt nicht als Ausgabe)", v.MonthName, v.MonthKey, v.MonthIncome, v.MonthExpense)
	}
	if !v.HasDepot || v.DepotTotal != 1020 || !v.DepotDay.Known || v.DepotDay.Pct < 1.99 || v.DepotDay.Pct > 2.01 {
		t.Errorf("Depot: %v %+v", v.DepotTotal, v.DepotDay)
	}
	if v.AssetCount != 1 || v.OtherAssetsTotal != 5000 || v.AccountCount != 3 {
		t.Errorf("Assets/Konten: %+v", v)
	}
	if v.TotalAssets != v.AccountsTotal+1020+5000 {
		t.Errorf("Total: %v", v.TotalAssets)
	}
	if len(v.Transactions) != dashboardRecent {
		t.Errorf("%d Buchungen statt %d", len(v.Transactions), dashboardRecent)
	}
}

func TestFormatCHFRounded(t *testing.T) {
	for in, want := range map[float64]string{47819.6: "CHF 47'820", 0: "CHF 0", -1234.4: "-CHF 1'234", 999.5: "CHF 1'000"} {
		if got := FormatCHFRounded(in); got != want {
			t.Errorf("FormatCHFRounded(%v) = %q, want %q", in, got, want)
		}
	}
}
