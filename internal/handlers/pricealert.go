package handlers

import (
	"fmt"
	"log"
	"math"
	"sort"
	"strconv"
	"strings"
	"time"

	"household-app/internal/models"
	"household-app/internal/push"
)

// Kursalarm: Push-Nachricht, wenn das Depot oder eine einzelne Position an
// einem Handelstag mehr als die eingestellte Schwelle (Standard ±3 %) seit
// dem Vortagesschluss macht. Höchstens eine Nachricht pro Tag und Richtung.

const defaultPriceAlertThreshold = 3.0

// priceAlertEvery: so oft werden die Kurse während der Börsenzeiten geprüft
// (die Kurse sind ohnehin 15 Minuten zwischengespeichert).
const priceAlertEvery = 15 * time.Minute

func (h *Handlers) priceAlertThreshold() float64 {
	if v, ok := h.getSetting("pricealert_threshold"); ok {
		if f, err := strconv.ParseFloat(v, 64); err == nil && f > 0 {
			return f
		}
	}
	return defaultPriceAlertThreshold
}

// parseThreshold liest die Schwelle aus dem Formular (0.5 bis 50 %).
func parseThreshold(s string) (float64, bool) {
	s = strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(s), "%"))
	f, err := parseAmount(s)
	if err != nil || f < 0.5 || f > 50 {
		return 0, false
	}
	return math.Round(f*10) / 10, true
}

// marketHours: werktags von 9 bis 23 Uhr (Schweiz, Europa und USA).
func marketHours(now time.Time) bool {
	wd := now.Weekday()
	return wd != time.Saturday && wd != time.Sunday && now.Hour() >= 9 && now.Hour() < 23
}

// startPriceAlerts prüft während der Börsenzeiten regelmäßig die Kurse.
func (h *Handlers) startPriceAlerts() {
	go func() {
		time.Sleep(time.Minute)
		for {
			if now := time.Now(); marketHours(now) {
				h.checkPriceAlerts(now)
			}
			time.Sleep(priceAlertEvery)
		}
	}()
}

func (h *Handlers) checkPriceAlerts(now time.Time) {
	if !h.notifyEnabled("pricealert") {
		return
	}
	holdings, err := h.loadHoldings()
	if err != nil || len(holdings) == 0 {
		return
	}
	depots, _, _, _ := h.buildDepotViews(holdings)
	day := now.Format("2006-01-02")
	for _, a := range priceAlerts(depots, h.priceAlertThreshold(), now) {
		key := "notified_pricealert_" + a.Direction
		if v, _ := h.getSetting(key); v == day {
			continue
		}
		if err := h.setSetting(key, day); err != nil {
			log.Printf("Kursalarm: %v", err)
			continue
		}
		h.notify("pricealert", a.Message)
	}
}

// priceAlert ist eine Nachricht für eine Richtung ("up" oder "down").
type priceAlert struct {
	Direction string
	Message   push.Message
}

// priceAlerts sucht heutige Bewegungen über der Schwelle (in Prozent). Kurse
// eines früheren Handelstags (Wochenende, vor Börsenstart) lösen nichts aus.
func priceAlerts(depots []models.DepotView, threshold float64, now time.Time) []priceAlert {
	type move struct {
		label string
		pct   float64
	}
	var up, down []move
	seen := map[string]bool{}
	anyToday := false
	for _, d := range depots {
		for _, p := range d.Positions {
			if p.HasDayChange && p.DayLabel == "heute" {
				anyToday = true
			}
			if !p.HasDayChange || p.DayLabel != "heute" || seen[p.Ticker] || p.Quantity <= 0 {
				continue
			}
			seen[p.Ticker] = true
			if math.Abs(p.DayChangePct) < threshold {
				continue
			}
			label := p.Ticker
			if p.Name != "" {
				label = shorten(p.Name, 28)
			}
			m := move{label, p.DayChangePct}
			if p.DayChangePct > 0 {
				up = append(up, m)
			} else {
				down = append(down, m)
			}
		}
	}
	sort.Slice(up, func(i, j int) bool { return up[i].pct > up[j].pct })
	sort.Slice(down, func(i, j int) bool { return down[i].pct < down[j].pct })

	total := summarizeDayChange(depots, now)
	depotToday := anyToday && total.Known && total.Label == "Heute" && math.Abs(total.Pct) >= threshold

	var alerts []priceAlert
	for _, dir := range []string{"up", "down"} {
		moves, icon := up, "📈"
		if dir == "down" {
			moves, icon = down, "📉"
		}
		depotHit := depotToday && (total.Pct > 0) == (dir == "up")
		if !depotHit && len(moves) == 0 {
			continue
		}
		var lines []string
		var title string
		if depotHit {
			title = fmt.Sprintf("%s Depot heute %s", icon, signedPct(total.Pct))
			lines = append(lines, fmt.Sprintf("Depot %s%s seit dem Vortagesschluss", signChar(total.CHF), FormatCHF(math.Abs(total.CHF))))
		} else if len(moves) == 1 {
			title = fmt.Sprintf("%s %s %s", icon, moves[0].label, signedPct(moves[0].pct))
		} else {
			title = fmt.Sprintf("%s %d Positionen %s %s %%", icon, len(moves), map[string]string{"up": "über +", "down": "unter −"}[dir], formatThreshold(threshold))
		}
		if depotHit || len(moves) > 1 {
			for _, m := range moves {
				lines = append(lines, m.label+" "+signedPct(m.pct))
			}
		}
		alerts = append(alerts, priceAlert{Direction: dir, Message: push.Message{
			Title: title,
			Body:  joinLines(lines, 4),
			URL:   "/depot",
			Tag:   "pricealert-" + dir,
		}})
	}
	return alerts
}

func signChar(v float64) string {
	if v < 0 {
		return "−"
	}
	return "+"
}

// signedPct formatiert z. B. -3.456 als "−3.5 %".
func signedPct(p float64) string {
	return signChar(p) + fmt.Sprintf("%.1f %%", math.Abs(p))
}

func formatThreshold(f float64) string {
	return strings.TrimSuffix(fmt.Sprintf("%.1f", f), ".0")
}
