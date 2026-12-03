package handlers

import (
	"math"
	"testing"

	"household-app/internal/models"
	"household-app/internal/stocks"
)

func TestComputePeriodChangeExcludesInflows(t *testing.T) {
	series := map[string]tickerSeries{
		"CHF.SW": {prices: stocks.Series{Labels: []string{"2026-09-01"}, Values: []float64{100}}, constant: 1},
		"USD":    {prices: stocks.Series{Labels: []string{"2026-09-01"}, Values: []float64{10}}, rates: stocks.Series{Labels: []string{"2026-09-01", "2026-10-15"}, Values: []float64{0.9, 0.8}}, ratesSeries: true},
	}
	holdings := []models.Holding{
		{Ticker: "CHF.SW", Quantity: 10, PurchasePrice: 90, PurchaseDate: "2026-01-10"}, // vor dem Zeitraum
		{Ticker: "CHF.SW", Quantity: 5, PurchasePrice: 104, PurchaseDate: "2026-10-05"}, // Sparplan im Zeitraum
		{Ticker: "USD", Quantity: 20, PurchasePrice: 11, PurchaseDate: "2026-10-20"},    // im Zeitraum, USD zu 0.8
		{Ticker: "CHF.SW", Quantity: 1, PurchasePrice: 999, PurchaseDate: "2026-12-10"}, // nach dem Zeitraum
	}
	// Anfang 1'000, Ende 1'900: davon 520 + 176 = 696 Einzahlungen.
	c := computePeriodChange(holdings, series, "2026-09-03", "2026-12-02", 1000, 1900)
	if math.Abs(c.Inflows-696) > 1e-9 || math.Abs(c.CHF-204) > 1e-9 || math.Abs(c.Pct-204.0/1696*100) > 1e-9 {
		t.Fatalf("got %+v", c)
	}
	// Intraday-Labels: Käufe am selben Tag zählen nicht als Einzahlung.
	c = computePeriodChange(holdings, series, "2026-10-05 00:00", "2026-10-05 17:30", 1500, 1510)
	if c.Inflows != 0 || c.CHF != 10 {
		t.Fatalf("intraday: %+v", c)
	}
}
