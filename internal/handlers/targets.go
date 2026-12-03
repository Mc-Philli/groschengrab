package handlers

import (
	"fmt"
	"math"
	"net/http"
	"net/url"
	"sort"
	"strings"

	"household-app/internal/models"
)

// Ziel-Aufteilung je Region (z. B. Welt 70 % / Schweiz 30 %): Abweichung
// von Ist zu Ziel und ein Vorschlag, wie der nächste Sparplan-Betrag
// verteilt werden sollte, damit die Abweichung kleiner wird – ohne zu
// verkaufen.

// targetTolerance: Bis zu so vielen Prozentpunkten gilt eine Region als
// „im Ziel".
const targetTolerance = 2.0

func (h *Handlers) loadRegionTargets() (map[string]float64, error) {
	rows, err := h.db.Query(`SELECT region, pct FROM region_targets`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	m := map[string]float64{}
	for rows.Next() {
		var r string
		var p float64
		if err := rows.Scan(&r, &p); err != nil {
			return nil, err
		}
		m[r] = p
	}
	return m, rows.Err()
}

// targetRow ist eine Region im Vergleich Ist/Ziel.
type targetRow struct {
	Region     string
	Color      string
	IstPct     float64
	ZielPct    float64
	DiffPP     float64 // Ist − Ziel in Prozentpunkten
	Status     string  // "ok", "under", "over"
	Buy        float64 // Vorschlag für den nächsten Sparplan in CHF
	PlanNow    float64 // so viel kauft der Sparplan heute in dieser Region
	ETFs       string  // ETFs dieser Region (aus Sparplänen und Depot)
	MissingETF bool    // Vorschlag > 0, aber kein ETF dieser Region bekannt
}

type targetView struct {
	Rows       []targetRow
	Monthly    float64 // Summe der aktiven Sparpläne pro Monat
	MaxDiffPP  float64
	InRange    bool
	Tolerance  float64
	FormValues []targetInput
}

type targetInput struct {
	Region string
	Value  string
}

// regionValues summiert den CHF-Wert je Region (wie im Ring-Diagramm) und
// merkt sich, welche ETFs zu welcher Region gehören.
func regionValues(depots []models.DepotView, saved map[string]string) (values map[string]float64, etfs map[string][]string) {
	values, etfs = map[string]float64{}, map[string][]string{}
	for _, d := range depots {
		for _, p := range d.Positions {
			r, _ := regionFor(saved, p.Ticker, p.Name)
			addETF(etfs, r, p.Ticker)
			if p.FXAvailable && p.ValueCHF > 0 {
				values[r] += p.ValueCHF
			}
		}
	}
	return values, etfs
}

func addETF(etfs map[string][]string, region, ticker string) {
	for _, t := range etfs[region] {
		if t == ticker {
			return
		}
	}
	etfs[region] = append(etfs[region], ticker)
}

// splitPurchase verteilt den Betrag amount auf die Regionen: zuerst dorthin,
// wo bis zum Ziel (nach dem Kauf) am meisten fehlt; was übrig bleibt, nach
// Ziel-Anteilen. targets in Prozent.
func splitPurchase(values, targets map[string]float64, amount float64) map[string]float64 {
	buy := map[string]float64{}
	if amount <= 0 {
		return buy
	}
	var total float64
	for _, v := range values {
		total += v
	}
	after := total + amount
	need := map[string]float64{}
	var sumNeed float64
	for r, pct := range targets {
		if n := pct/100*after - values[r]; n > 0 {
			need[r] = n
			sumNeed += n
		}
	}
	if sumNeed >= amount {
		for r, n := range need {
			buy[r] = amount * n / sumNeed
		}
		return buy
	}
	rest := amount - sumNeed
	for r, pct := range targets {
		buy[r] = need[r] + rest*pct/100
	}
	return buy
}

// buildTargetView vergleicht Ist und Ziel; nil, wenn kein Ziel gesetzt ist.
func buildTargetView(values map[string]float64, etfs map[string][]string, targets map[string]float64, plans []models.SavingsPlan, saved map[string]string, colors map[string]string) *targetView {
	if len(targets) == 0 {
		return nil
	}
	v := &targetView{Tolerance: targetTolerance, InRange: true}
	planNow := map[string]float64{}
	// Region eines Sparplan-ETFs: wie die Position im Depot, sonst aus dem
	// Namen.
	tickerRegion := map[string]string{}
	for r, list := range etfs {
		for _, t := range list {
			tickerRegion[t] = r
		}
	}
	for _, p := range plans {
		if !p.Active {
			continue
		}
		v.Monthly += p.Amount
		var weights float64
		for _, it := range p.Items {
			weights += it.Weight
		}
		for _, it := range p.Items {
			r, ok := tickerRegion[it.Ticker]
			if !ok {
				r, _ = regionFor(saved, it.Ticker, it.Name)
				addETF(etfs, r, it.Ticker)
			}
			if weights > 0 {
				planNow[r] += p.Amount * it.Weight / weights
			}
		}
	}
	var total float64
	for _, x := range values {
		total += x
	}
	buy := splitPurchase(values, targets, v.Monthly)

	seen := map[string]bool{}
	add := func(r string) {
		if seen[r] {
			return
		}
		seen[r] = true
		row := targetRow{Region: r, ZielPct: targets[r], Buy: buy[r], PlanNow: planNow[r], Color: colors[r]}
		if row.Color == "" {
			row.Color = "#9aa0a8"
		}
		if total > 0 {
			row.IstPct = values[r] / total * 100
		}
		row.DiffPP = row.IstPct - row.ZielPct
		switch {
		case math.Abs(row.DiffPP) < targetTolerance:
			row.Status = "ok"
		case row.DiffPP < 0:
			row.Status = "under"
		default:
			row.Status = "over"
		}
		if math.Abs(row.DiffPP) > v.MaxDiffPP {
			v.MaxDiffPP = math.Abs(row.DiffPP)
		}
		sort.Strings(etfs[r])
		row.ETFs = strings.Join(etfs[r], ", ")
		row.MissingETF = row.Buy >= 0.5 && len(etfs[r]) == 0
		v.Rows = append(v.Rows, row)
	}
	for r := range targets {
		add(r)
	}
	for r, x := range values {
		if x > 0 {
			add(r)
		}
	}
	v.InRange = v.MaxDiffPP < targetTolerance
	sort.Slice(v.Rows, func(i, j int) bool {
		a, b := v.Rows[i], v.Rows[j]
		if a.ZielPct != b.ZielPct {
			return a.ZielPct > b.ZielPct
		}
		if a.IstPct != b.IstPct {
			return a.IstPct > b.IstPct
		}
		return a.Region < b.Region
	})
	return v
}

// targetInputs sind die Felder des Formulars „Ziel festlegen": alle
// Regionen, die gesetzten mit ihrem Wert.
func targetInputs(targets map[string]float64) []targetInput {
	var list []targetInput
	for _, r := range regions {
		in := targetInput{Region: r}
		if p, ok := targets[r]; ok {
			in.Value = trimNumber(p)
		}
		list = append(list, in)
	}
	return list
}

func trimNumber(f float64) string {
	s := fmt.Sprintf("%.1f", f)
	return strings.TrimSuffix(s, ".0")
}

// SaveRegionTargets speichert die Ziel-Aufteilung (POST /depot/targets).
// Alle Felder leer = Ziel entfernen.
func (h *Handlers) SaveRegionTargets(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return
	}
	targets := map[string]float64{}
	var sum float64
	for _, reg := range regions {
		s := strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(r.FormValue("target_"+reg)), "%"))
		if s == "" {
			continue
		}
		p, err := parseAmount(s)
		if err != nil || p < 0 || p > 100 {
			targetsRedirect(w, r, "error", "Ziel für "+reg+" ist keine Zahl zwischen 0 und 100.")
			return
		}
		if p > 0 {
			targets[reg] = p
			sum += p
		}
	}
	if len(targets) > 0 && math.Abs(sum-100) > 0.05 {
		targetsRedirect(w, r, "error",
			fmt.Sprintf("Die Ziele ergeben zusammen %s %%, es müssen 100 %% sein.", trimNumber(sum)))
		return
	}
	tx, err := h.db.Begin()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM region_targets`); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for reg, p := range targets {
		if _, err := tx.Exec(`INSERT INTO region_targets (region, pct) VALUES (?, ?)`, reg, p); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	if err := tx.Commit(); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	msg := "Ziel-Aufteilung gespeichert."
	if len(targets) == 0 {
		msg = "Ziel-Aufteilung entfernt."
	}
	targetsRedirect(w, r, "success", msg)
}

func targetsRedirect(w http.ResponseWriter, r *http.Request, kind, msg string) {
	http.Redirect(w, r, "/depot?"+kind+"="+url.QueryEscape(msg)+"#aufteilung", http.StatusSeeOther)
}
