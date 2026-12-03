package handlers

import (
	"database/sql"
	"encoding/json"
	"net/http"
	"sort"
	"sync"
	"time"

	"household-app/internal/models"
	"household-app/internal/stocks"
)

// ChartPoint ist ein einzelner Datenpunkt für ein Zeitreihen-Diagramm.
type ChartPoint struct {
	Label string  `json:"label"`
	Value float64 `json:"value"`
}

func respondJSON(w http.ResponseWriter, data interface{}) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	json.NewEncoder(w).Encode(data)
}

// startDateForRange bildet eine UI-Zeitraum-Auswahl auf ein Startdatum ab.
func startDateForRange(uiRange string, earliestTransactionDate string) time.Time {
	now := time.Now()
	switch uiRange {
	case "1d":
		return now.AddDate(0, 0, -1)
	case "1m":
		return now.AddDate(0, -1, 0)
	case "3m":
		return now.AddDate(0, -3, 0)
	case "6m":
		return now.AddDate(0, -6, 0)
	case "1y":
		return now.AddDate(-1, 0, 0)
	case "max":
		if earliestTransactionDate != "" {
			if t, err := time.Parse("2006-01-02", earliestTransactionDate); err == nil {
				return t
			}
		}
		return now
	default:
		return now.AddDate(0, -3, 0)
	}
}

// NetWorthHistory liefert die Entwicklung des Gesamtvermögens (Summe aller
// Kontosalden) für den angefragten Zeitraum. Wird komplett aus dem
// bestehenden Buchungsverlauf rekonstruiert – Transfers zählen dabei nicht
// mit, da sie netto keine Auswirkung auf das Gesamtvermögen haben.
func (h *Handlers) NetWorthHistory(w http.ResponseWriter, r *http.Request) {
	uiRange := r.URL.Query().Get("range")
	if uiRange == "" {
		uiRange = "3m"
	}

	var earliest sql.NullString
	if err := h.db.QueryRow(`SELECT MIN(booked_at) FROM transactions`).Scan(&earliest); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	start := startDateForRange(uiRange, earliest.String)

	points, err := h.computeNetWorthHistory(start)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	respondJSON(w, struct {
		Points []ChartPoint `json:"points"`
	}{Points: points})
}

func (h *Handlers) computeNetWorthHistory(start time.Time) ([]ChartPoint, error) {
	var currentTotal float64
	if err := h.db.QueryRow(`SELECT COALESCE(SUM(balance), 0) FROM accounts`).Scan(&currentTotal); err != nil {
		return nil, err
	}

	startStr := start.Format("2006-01-02")
	rows, err := h.db.Query(
		`SELECT booked_at, kind, amount FROM transactions WHERE booked_at >= ? ORDER BY booked_at ASC`,
		startStr,
	)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	effectByDate := map[string]float64{}
	for rows.Next() {
		var date, kind string
		var amount float64
		if err := rows.Scan(&date, &kind, &amount); err != nil {
			return nil, err
		}
		switch kind {
		case "income":
			effectByDate[date] += amount
		case "expense":
			effectByDate[date] -= amount
			// transfer: kein Effekt auf das Gesamtvermögen
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}

	today := time.Now()
	var dates []string
	for d := start; !d.After(today); d = d.AddDate(0, 0, 1) {
		dates = append(dates, d.Format("2006-01-02"))
	}
	if len(dates) == 0 {
		dates = []string{today.Format("2006-01-02")}
	}

	// Sonstige Assets (Immobilie, Säule 3a, Schulden, ...) je Tag mit ihrer
	// zu diesem Zeitpunkt gültigen Bewertung.
	assetValues, err := h.assetValuesByDate(dates)
	if err != nil {
		return nil, err
	}

	// Depot je Tag (in CHF) zum damaligen Kurs und Wechselkurs.
	depotValues, err := h.depotValuesByDate(dates)
	if err != nil {
		return nil, err
	}

	points := make([]ChartPoint, len(dates))
	var futureEffect float64
	for i := len(dates) - 1; i >= 0; i-- {
		points[i] = ChartPoint{Label: dates[i], Value: currentTotal - futureEffect + assetValues[i] + depotValues[i]}
		futureEffect += effectByDate[dates[i]]
	}

	return points, nil
}

// DepotHistory liefert die Wertentwicklung aller Depots in CHF für den
// angefragten Zeitraum, basierend auf historischen Kursen und Wechselkursen.
func (h *Handlers) DepotHistory(w http.ResponseWriter, r *http.Request) {
	uiRange := r.URL.Query().Get("range")
	if uiRange == "" {
		uiRange = "3m"
	}
	yahooRange, yahooInterval := stocks.MapUIRange(uiRange)

	holdings, err := h.loadHoldings()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}

	series := loadTickerSeries(holdings, func(t string) (stocks.Series, string, error) {
		return stocks.SeriesFor(t, yahooRange, yahooInterval)
	}, func(cur string) (stocks.Series, float64, bool, error) {
		return stocks.CHFRateSeries(cur, yahooRange, yahooInterval)
	})

	labelSet := map[string]bool{}
	for _, ts := range series {
		for _, l := range ts.prices.Labels {
			labelSet[l] = true
		}
	}
	labels := make([]string, 0, len(labelSet))
	for l := range labelSet {
		labels = append(labels, l)
	}
	sort.Strings(labels)

	var reference float64
	if uiRange == "1d" {
		labels = latestTradingDay(labels)
	}
	points := make([]ChartPoint, 0, len(labels))
	for _, label := range labels {
		v := depotValueAt(holdings, series, label)
		display := label
		if uiRange == "1d" && len(label) == 16 {
			// "2026-12-03 00:00" ist der Vortagesschluss, sonst nur die Uhrzeit.
			display = label[11:]
			if display == "00:00" {
				display = "Vortag"
				reference = v
			}
		}
		points = append(points, ChartPoint{Label: display, Value: v})
	}

	var change *periodChange
	if len(labels) >= 2 {
		c := computePeriodChange(holdings, series, labels[0], labels[len(labels)-1], points[0].Value, points[len(points)-1].Value)
		change = &c
	}

	respondJSON(w, struct {
		Points             []ChartPoint  `json:"points"`
		Reference          float64       `json:"reference,omitempty"` // Vortagesschluss (1T)
		Change             *periodChange `json:"change,omitempty"`
		HasForeignCurrency bool          `json:"hasForeignCurrency"`
	}{Points: points, Reference: reference, Change: change, HasForeignCurrency: missingSeries(holdings, series)})
}

// periodChange ist die Wertentwicklung des Depots im gewählten Zeitraum,
// ohne Einzahlungen: Käufe im Zeitraum (auch per Sparplan) erhöhen den Wert,
// sind aber kein Gewinn und werden abgezogen.
type periodChange struct {
	CHF     float64 `json:"chf"`     // Gewinn/Verlust durch Kursbewegung
	Pct     float64 `json:"pct"`     // bezogen auf Anfangswert + Einzahlungen
	Inflows float64 `json:"inflows"` // Käufe im Zeitraum in CHF
}

// computePeriodChange rechnet aus Anfangs- und Endwert die Rendite. Käufe
// zählen mit ihrem Kaufpreis zum Wechselkurs des Kauftags.
func computePeriodChange(holdings []models.Holding, series map[string]tickerSeries, startLabel, endLabel string, startValue, endValue float64) periodChange {
	startDay, endDay := startLabel, endLabel
	if len(startDay) > 10 {
		startDay = startDay[:10]
	}
	if len(endDay) > 10 {
		endDay = endDay[:10]
	}
	var c periodChange
	for _, hd := range holdings {
		if hd.PurchaseDate <= startDay || hd.PurchaseDate > endDay {
			continue // schon im Anfangswert oder erst nach dem Zeitraum
		}
		ts, ok := series[hd.Ticker]
		if !ok {
			continue
		}
		rate, ok := rateAt(ts.rates, ts.constant, ts.ratesSeries, hd.PurchaseDate)
		if !ok {
			continue
		}
		c.Inflows += hd.Quantity * hd.PurchasePrice * rate
	}
	c.CHF = endValue - startValue - c.Inflows
	if base := startValue + c.Inflows; base > 0 {
		c.Pct = c.CHF / base * 100
	}
	return c
}

// latestTradingDay behält nur die Intraday-Labels des jüngsten Handelstags
// (Börsen mit anderen Zeiten liefern sonst noch Kurse vom Vortag mit).
func latestTradingDay(labels []string) []string {
	latest := ""
	for _, l := range labels {
		if len(l) >= 10 && l[:10] > latest {
			latest = l[:10]
		}
	}
	out := labels[:0:0]
	for _, l := range labels {
		if len(l) >= 10 && l[:10] == latest {
			out = append(out, l)
		}
	}
	return out
}

// tickerSeries enthält Kurs- und CHF-Faktor-Reihe eines Tickers.
type tickerSeries struct {
	prices      stocks.Series
	rates       stocks.Series
	constant    float64
	ratesSeries bool
}

// loadTickerSeries lädt Kurs- und Wechselkursreihen aller Ticker parallel.
// Ticker ohne verfügbare Daten fehlen in der Ergebnis-Map.
func loadTickerSeries(holdings []models.Holding,
	prices func(ticker string) (stocks.Series, string, error),
	rates func(currency string) (stocks.Series, float64, bool, error),
) map[string]tickerSeries {
	result := map[string]tickerSeries{}
	var mu sync.Mutex
	var wg sync.WaitGroup
	for _, t := range tickerSuggestions(holdings) {
		wg.Add(1)
		go func(t string) {
			defer wg.Done()
			ps, cur, err := prices(t)
			if err != nil {
				return
			}
			rs, constant, isSeries, err := rates(cur)
			if err != nil {
				return
			}
			mu.Lock()
			result[t] = tickerSeries{prices: ps, rates: rs, constant: constant, ratesSeries: isSeries}
			mu.Unlock()
		}(t)
	}
	wg.Wait()
	return result
}

// depotValueAt berechnet den Depotwert in CHF zu einem Zeitpunkt. Es zählen
// nur Tranchen, die zu diesem Zeitpunkt schon gekauft waren.
func depotValueAt(holdings []models.Holding, series map[string]tickerSeries, label string) float64 {
	datePart := label
	if len(label) > 10 {
		datePart = label[:10]
	}
	var total float64
	for _, hd := range holdings {
		if hd.PurchaseDate > datePart {
			continue
		}
		ts, ok := series[hd.Ticker]
		if !ok {
			continue
		}
		price, ok := ts.prices.At(label)
		if !ok {
			continue
		}
		rate, ok := rateAt(ts.rates, ts.constant, ts.ratesSeries, label)
		if !ok {
			continue
		}
		total += hd.Quantity * price * rate
	}
	return total
}

func missingSeries(holdings []models.Holding, series map[string]tickerSeries) bool {
	for _, hd := range holdings {
		if _, ok := series[hd.Ticker]; !ok {
			return true
		}
	}
	return false
}

// depotValuesByDate liefert den Depotwert in CHF für jeden der Tage
// (YYYY-MM-DD, aufsteigend) – für die Vermögensentwicklung.
func (h *Handlers) depotValuesByDate(dates []string) ([]float64, error) {
	result := make([]float64, len(dates))
	holdings, err := h.loadHoldings()
	if err != nil || len(holdings) == 0 || len(dates) == 0 {
		return result, err
	}
	from, err := time.Parse("2006-01-02", dates[0])
	if err != nil {
		return nil, err
	}
	from = from.AddDate(0, 0, -10) // Vorlauf für Wochenenden/Feiertage
	series := loadTickerSeries(holdings, func(t string) (stocks.Series, string, error) {
		return h.market.Daily(t, from)
	}, func(cur string) (stocks.Series, float64, bool, error) {
		return h.market.CHFRateDaily(cur, from)
	})
	for i, d := range dates {
		result[i] = depotValueAt(holdings, series, d)
	}
	return result, nil
}
