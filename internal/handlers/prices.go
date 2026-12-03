package handlers

import (
	"net/http"
	"time"

	"household-app/internal/models"
	"household-app/internal/stocks"
)

var weekdaysShort = [...]string{"So", "Mo", "Di", "Mi", "Do", "Fr", "Sa"}

// marketTimeLabel beschreibt, von wann ein Kurs ist: "heute 17:30",
// "gestern 17:30", "Fr 17:30" (diese Woche) oder "14.11.2026".
func marketTimeLabel(t, now time.Time) string {
	if t.IsZero() {
		return ""
	}
	t = t.In(now.Location())
	y1, m1, d1 := t.Date()
	y2, m2, d2 := now.Date()
	day := time.Date(y1, m1, d1, 0, 0, 0, 0, now.Location())
	today := time.Date(y2, m2, d2, 0, 0, 0, 0, now.Location())
	switch days := int(today.Sub(day).Hours() / 24); {
	case days <= 0:
		return "heute " + t.Format("15:04")
	case days == 1:
		return "gestern " + t.Format("15:04")
	case days < 7:
		return weekdaysShort[t.Weekday()] + " " + t.Format("15:04")
	default:
		return t.Format("02.01.2006")
	}
}

// priceSummary fasst den Stand der Kurse einer Seite zusammen.
type priceSummary struct {
	FetchedAt  string // Uhrzeit der ältesten Abfrage, z. B. "20:45"
	MarketAsOf string // jüngster Börsenzeitpunkt, z. B. "heute 17:30"
}

func summarizePrices(depots []models.DepotView, now time.Time) priceSummary {
	var oldestFetch, newestMarket time.Time
	for _, d := range depots {
		for _, p := range d.Positions {
			if !p.PriceAvailable {
				continue
			}
			if oldestFetch.IsZero() || p.PriceFetchedAt.Before(oldestFetch) {
				oldestFetch = p.PriceFetchedAt
			}
			if p.PriceTime.After(newestMarket) {
				newestMarket = p.PriceTime
			}
		}
	}
	var s priceSummary
	if !oldestFetch.IsZero() {
		s.FetchedAt = oldestFetch.In(now.Location()).Format("15:04")
	}
	s.MarketAsOf = marketTimeLabel(newestMarket, now)
	return s
}

// RefreshPrices verwirft die zwischengespeicherten Kurse; die Depot-Seite
// fragt danach alles frisch ab.
func (h *Handlers) RefreshPrices(w http.ResponseWriter, r *http.Request) {
	stocks.ClearCache()
	redirectWithMessage(w, r, "/depot", "success", "Kurse aktualisiert.")
}

// dayLabel nennt den Handelstag eines Kurses kurz: "heute", "gestern",
// "Fr" (diese Woche) oder "14.11.".
func dayLabel(t, now time.Time) string {
	l := marketTimeLabel(t, now)
	switch {
	case l == "":
		return "heute"
	case len(l) > 6 && l[:6] == "heute ":
		return "heute"
	case len(l) > 8 && l[:8] == "gestern ":
		return "gestern"
	case len(l) == 10: // 14.11.2026
		return l[:6]
	}
	return l[:2] // "Fr 17:30" → "Fr"
}

// heldBefore zählt die Anteile, die vor dem Handelstag des Kurses gekauft
// wurden; nur sie haben die Veränderung seit dem Vortagesschluss mitgemacht.
func heldBefore(lots []models.Holding, marketTime time.Time) float64 {
	if marketTime.IsZero() {
		marketTime = time.Now()
	}
	day := marketTime.In(time.Local).Format("2006-01-02")
	var q float64
	for _, l := range lots {
		if l.PurchaseDate < day {
			q += l.Quantity
		}
	}
	return q
}

// dayChangeSummary ist die Tagesveränderung aller Depots zusammen.
type dayChangeSummary struct {
	Known bool
	CHF   float64
	Pct   float64
	Label string // "Heute" oder z. B. "Letzter Handelstag (Fr)"
}

func summarizeDayChange(depots []models.DepotView, now time.Time) dayChangeSummary {
	var s dayChangeSummary
	var base float64
	var newest time.Time
	for _, d := range depots {
		s.CHF += d.DayChangeCHF
		base += d.DayBaseCHF
		for _, p := range d.Positions {
			if p.HasDayChange {
				s.Known = true
				if p.PriceTime.After(newest) {
					newest = p.PriceTime
				}
			}
		}
	}
	if !s.Known {
		return s
	}
	if base > 0 {
		s.Pct = s.CHF / base * 100
	}
	s.Label = "Heute"
	if l := dayLabel(newest, now); l != "heute" {
		s.Label = "Letzter Handelstag (" + l + ")"
	}
	return s
}
