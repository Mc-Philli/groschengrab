package handlers

import (
	"math"
	"reflect"
	"testing"
	"time"
)

func TestDayChange(t *testing.T) {
	h := newDepotTestHandlers(t)
	h.market = fakeMarket{
		prices: map[string]float64{"CHFETF.SW": 100, "USDETF": 50},
		cur:    map[string]string{"CHFETF.SW": "CHF", "USDETF": "USD"},
		fx:     map[string]float64{"USD": 0.8},
		prev:   map[string]float64{"CHFETF.SW": 98, "USDETF": 52},
	}
	today := time.Now().Format("2006-01-02")
	mustExec(t, h, `INSERT INTO holdings (ticker, quantity, purchase_price, purchase_date, depot) VALUES
		('CHFETF.SW', 10, 90, '2026-01-05', 'WillBe'),
		('CHFETF.SW', 5, 100, ?, 'WillBe'),
		('USDETF', 4, 40, '2026-01-05', 'WillBe')`, today)
	holdings, _ := h.loadHoldings()
	depots, _, _, _ := h.buildDepotViews(holdings)
	if len(depots) != 1 {
		t.Fatalf("depots = %d", len(depots))
	}
	byTicker := map[string]float64{}
	for _, p := range depots[0].Positions {
		if !p.HasDayChange {
			t.Fatalf("%s ohne Tagesveränderung", p.Ticker)
		}
		byTicker[p.Ticker] = p.DayChangeCHF
	}
	// CHF-ETF: nur die 10 alten Anteile × 2 CHF; der heutige Kauf zählt nicht.
	// USD-ETF: 4 × (50 − 52) USD × 0.8 = −6.40 CHF.
	if math.Abs(byTicker["CHFETF.SW"]-20) > 1e-9 || math.Abs(byTicker["USDETF"]+6.4) > 1e-9 {
		t.Errorf("Tagesveränderung = %v", byTicker)
	}
	sum := summarizeDayChange(depots, time.Now())
	// Wert jetzt 1500 + 160 = 1660, Veränderung 13.60 → Basis 1646.40.
	if !sum.Known || math.Abs(sum.CHF-13.6) > 1e-9 || math.Abs(sum.Pct-13.6/1646.4*100) > 1e-9 || sum.Label != "Heute" {
		t.Errorf("Summe = %+v", sum)
	}
}

func TestLatestTradingDay(t *testing.T) {
	in := []string{"2026-12-02 00:00", "2026-12-02 21:55", "2026-12-03 00:00", "2026-12-03 09:00", "2026-12-03 09:05"}
	want := []string{"2026-12-03 00:00", "2026-12-03 09:00", "2026-12-03 09:05"}
	if got := latestTradingDay(in); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
}

func TestDayLabel(t *testing.T) {
	now := time.Date(2026, 12, 3, 10, 0, 0, 0, time.Local)
	cases := map[time.Time]string{
		time.Date(2026, 12, 3, 9, 0, 0, 0, time.Local):    "heute",
		time.Date(2026, 12, 2, 17, 30, 0, 0, time.Local):  "gestern",
		time.Date(2026, 11, 27, 17, 30, 0, 0, time.Local): "Fr",
		time.Date(2026, 11, 14, 17, 30, 0, 0, time.Local): "14.11.",
		{}: "heute",
	}
	for in, want := range cases {
		if got := dayLabel(in, now); got != want {
			t.Errorf("dayLabel(%v) = %q, want %q", in, got, want)
		}
	}
}
