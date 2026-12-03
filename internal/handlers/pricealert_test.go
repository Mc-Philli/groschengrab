package handlers

import (
	"strings"
	"testing"
	"time"

	"household-app/internal/models"
)

func pos(ticker, name string, pct, chf float64, day string) models.PositionView {
	return models.PositionView{Ticker: ticker, Name: name, Quantity: 1, FXAvailable: true, ValueCHF: 1000,
		HasDayChange: true, DayChangePct: pct, DayChangeCHF: chf, DayLabel: day}
}

func TestPriceAlerts(t *testing.T) {
	now := time.Date(2026, 12, 3, 15, 0, 0, 0, time.Local)
	depot := func(ps ...models.PositionView) []models.DepotView {
		d := models.DepotView{Positions: ps}
		for _, p := range ps {
			d.DayChangeCHF += p.DayChangeCHF
			d.DayBaseCHF += p.ValueCHF - p.DayChangeCHF
		}
		return []models.DepotView{d}
	}

	// Alles ruhig: keine Nachricht.
	if a := priceAlerts(depot(pos("A", "", 1.2, 12, "heute"), pos("B", "", -0.5, -5, "heute")), 3, now); len(a) != 0 {
		t.Errorf("ruhig: %+v", a)
	}

	// Eine Position fällt stark, das Depot insgesamt nicht.
	a := priceAlerts(depot(pos("EIMI.L", "iShares Core MSCI EM IMI", -4.26, -42, "heute"), pos("B", "", 0.4, 4, "heute"), pos("C", "", 0.1, 1, "heute")), 3, now)
	if len(a) != 1 || a[0].Direction != "down" || a[0].Message.Title != "📉 iShares Core MSCI EM IMI −4.3 %" {
		t.Fatalf("eine Position: %+v", a)
	}

	// Ganzes Depot steigt: Titel mit Depot, Positionen im Text.
	a = priceAlerts(depot(pos("A", "Welt-ETF", 3.5, 35, "heute"), pos("B", "", 3.1, 31, "heute")), 3, now)
	if len(a) != 1 || a[0].Direction != "up" || !strings.HasPrefix(a[0].Message.Title, "📈 Depot heute +3.") ||
		!strings.Contains(a[0].Message.Body, "Welt-ETF +3.5 %") || !strings.Contains(a[0].Message.Body, "+CHF 66.00") {
		t.Fatalf("Depot: %+v", a)
	}

	// Kurse vom letzten Handelstag (Wochenende) lösen nichts aus.
	if a := priceAlerts(depot(pos("A", "", -5, -50, "Fr")), 3, now); len(a) != 0 {
		t.Errorf("alter Handelstag: %+v", a)
	}

	// Beide Richtungen gleichzeitig: zwei Nachrichten.
	if a := priceAlerts(depot(pos("A", "", 4, 40, "heute"), pos("B", "", -4, -40, "heute")), 3, now); len(a) != 2 {
		t.Errorf("beide Richtungen: %+v", a)
	}
}

func TestCheckPriceAlertsOncePerDay(t *testing.T) {
	h := newDepotTestHandlers(t)
	h.market = fakeMarket{
		prices: map[string]float64{"CHFETF.SW": 100},
		cur:    map[string]string{"CHFETF.SW": "CHF"},
		prev:   map[string]float64{"CHFETF.SW": 95},
	}
	mustExec(t, h, `INSERT INTO holdings (ticker, quantity, purchase_price, purchase_date) VALUES ('CHFETF.SW', 10, 90, '2026-01-01')`)
	now := time.Now()
	h.checkPriceAlerts(now)
	if v, _ := h.getSetting("notified_pricealert_up"); v != now.Format("2006-01-02") {
		t.Fatalf("nicht gemeldet: %q", v)
	}
	if v, ok := h.getSetting("notified_pricealert_down"); ok {
		t.Errorf("falsche Richtung gemeldet: %q", v)
	}

	// Abgeschaltet: nichts.
	h2 := newDepotTestHandlers(t)
	h2.market = h.market
	mustExec(t, h2, `INSERT INTO holdings (ticker, quantity, purchase_price, purchase_date) VALUES ('CHFETF.SW', 10, 90, '2026-01-01')`)
	if err := h2.setSetting("notify_pricealert", "0"); err != nil {
		t.Fatal(err)
	}
	h2.checkPriceAlerts(now)
	if _, ok := h2.getSetting("notified_pricealert_up"); ok {
		t.Error("trotz abgeschaltetem Kursalarm gemeldet")
	}
}

func TestParseThreshold(t *testing.T) {
	for in, want := range map[string]float64{"3": 3, "2.5 %": 2.5, "1,25": 1.3, "50": 50} {
		if got, ok := parseThreshold(in); !ok || got != want {
			t.Errorf("parseThreshold(%q) = %v, %v", in, got, ok)
		}
	}
	for _, in := range []string{"0", "0.2", "abc", "51", "-3"} {
		if _, ok := parseThreshold(in); ok {
			t.Errorf("parseThreshold(%q) sollte ungültig sein", in)
		}
	}
	if !marketHours(time.Date(2026, 12, 3, 10, 0, 0, 0, time.Local)) || marketHours(time.Date(2026, 12, 5, 10, 0, 0, 0, time.Local)) ||
		marketHours(time.Date(2026, 12, 3, 23, 30, 0, 0, time.Local)) {
		t.Error("Börsenzeiten")
	}
}
