package handlers

import (
	"fmt"
	"html/template"
	"math"
	"sort"
	"strings"

	"household-app/internal/models"
)

// Aufteilung des Depots als Ring-Diagramm: nach ETF, nach Region (je ETF
// einstellbar, sonst aus dem Namen geraten) und nach Handelswährung.

var regions = []string{"Welt", "Schweiz", "USA", "Europa", "Schwellenländer", "Asien/Pazifik", "Anleihen", "Rohstoffe", "Sonstiges"}

const noRegion = "Nicht zugeordnet"

// regionGuesses: Stichwörter in Name oder Ticker → Region (erster Treffer).
var regionGuesses = []struct {
	region string
	kws    []string
}{
	{"Anleihen", []string{"bond", "anleihe", "obligation", "aggregate", "treasury", "govt", "corporate"}},
	{"Rohstoffe", []string{"gold", "silver", "silber", "commodit", "rohstoff"}},
	{"Schwellenländer", []string{"emerging", "schwellen", " em ", "em imi"}},
	{"Welt", []string{"world", "all-world", "all world", "acwi", "ftse all", "global", "welt"}},
	{"Schweiz", []string{"spi", "smi", "swiss", "schweiz", "switzerland", "chspi", "ch equity"}},
	{"USA", []string{"s&p 500", "s&p500", "sp500", "usa", "u.s.", "nasdaq", "russell", "dow jones", "msci us"}},
	{"Europa", []string{"europe", "europa", "euro stoxx", "stoxx", "emu", "eurozone", "euro area"}},
	{"Asien/Pazifik", []string{"pacific", "pazifik", "japan", "asia", "asien", "china"}},
}

// guessRegion schlägt eine Region aus Name und Ticker vor ("" = unklar).
func guessRegion(ticker, name string) string {
	s := " " + strings.ToLower(name+" "+ticker) + " "
	for _, g := range regionGuesses {
		for _, kw := range g.kws {
			if strings.Contains(s, kw) {
				return g.region
			}
		}
	}
	return ""
}

func (h *Handlers) loadRegions() map[string]string {
	m := map[string]string{}
	rows, err := h.db.Query(`SELECT ticker, region FROM ticker_info`)
	if err != nil {
		return m
	}
	defer rows.Close()
	for rows.Next() {
		var t, r string
		if rows.Scan(&t, &r) == nil {
			m[t] = r
		}
	}
	return m
}

func (h *Handlers) saveRegion(ticker, region string) error {
	if region == "" {
		_, err := h.db.Exec(`DELETE FROM ticker_info WHERE ticker = ?`, ticker)
		return err
	}
	_, err := h.db.Exec(`INSERT INTO ticker_info (ticker, region) VALUES (?, ?)
		ON CONFLICT(ticker) DO UPDATE SET region = excluded.region`, ticker, region)
	return err
}

// regionFor liefert die gespeicherte Region, sonst den Vorschlag.
func regionFor(saved map[string]string, ticker, name string) (region string, guessed bool) {
	if r, ok := saved[ticker]; ok {
		return r, false
	}
	if g := guessRegion(ticker, name); g != "" {
		return g, true
	}
	return noRegion, true
}

type allocSlice struct {
	Label string
	Sub   string // z. B. Ticker unter dem ETF-Namen
	CHF   float64
	Pct   float64
	Color string
}

type allocView struct {
	Key, Title string
	Slices     []allocSlice
	SVG        template.HTML
	Hint       string
	Default    bool // dieser Reiter ist beim Öffnen gewählt
	// Nur bei „Region": Ziel-Aufteilung und Formular dafür.
	Target     *targetView
	TargetForm []targetInput
}

var allocPalette = []string{"#4f5bd5", "#5fae94", "#e0a43a", "#d46a8c", "#3d7fa8", "#8aa04b", "#c7834a", "#8b6bc4", "#5b8f6a", "#d0574f"}

// buildAllocations rechnet die drei Aufteilungen aus den Positionen (nur
// solche mit Kurs und Wechselkurs).
func buildAllocations(depots []models.DepotView, saved map[string]string) []allocView {
	type agg struct {
		chf  float64
		name string
	}
	byETF := map[string]*agg{}
	byRegion := map[string]float64{}
	byCur := map[string]float64{}
	var total float64
	unassigned := 0
	for _, d := range depots {
		for _, p := range d.Positions {
			if !p.FXAvailable || p.ValueCHF <= 0 {
				continue
			}
			total += p.ValueCHF
			a := byETF[p.Ticker]
			if a == nil {
				a = &agg{}
				byETF[p.Ticker] = a
			}
			a.chf += p.ValueCHF
			if a.name == "" {
				a.name = p.Name
			}
			r, _ := regionFor(saved, p.Ticker, p.Name)
			if r == noRegion {
				unassigned++
			}
			byRegion[r] += p.ValueCHF
			byCur[p.Currency] += p.ValueCHF
		}
	}
	if total <= 0 {
		return nil
	}

	var etf []allocSlice
	for t, a := range byETF {
		label, sub := t, ""
		if a.name != "" {
			label, sub = a.name, t
		}
		etf = append(etf, allocSlice{Label: label, Sub: sub, CHF: a.chf})
	}
	toSlices := func(m map[string]float64) []allocSlice {
		var out []allocSlice
		for k, v := range m {
			out = append(out, allocSlice{Label: k, CHF: v})
		}
		return out
	}
	views := []allocView{
		{Key: "etf", Title: "ETF", Slices: finishSlices(etf, total)},
		{Key: "region", Title: "Region", Slices: finishSlices(toSlices(byRegion), total)},
		{Key: "currency", Title: "Währung", Slices: finishSlices(toSlices(byCur), total),
			Hint: "Handelswährung der ETFs. Was ein ETF intern hält, kann davon abweichen (ein Welt-ETF in CHF enthält trotzdem viele USD-Aktien)."},
	}
	if unassigned > 0 {
		views[1].Hint = "Region je ETF lässt sich unten bei der Position unter „bearbeiten“ einstellen."
	} else {
		views[1].Hint = "Region je ETF unten bei der Position unter „bearbeiten“ änderbar."
	}
	for i := range views {
		views[i].SVG = donutSVG(views[i].Slices)
	}
	return views
}

// finishSlices sortiert nach Größe, fasst ab dem 8. Eintrag zu „Übrige“
// zusammen und vergibt Anteile und Farben.
func finishSlices(s []allocSlice, total float64) []allocSlice {
	sort.Slice(s, func(i, j int) bool {
		if s[i].CHF != s[j].CHF {
			return s[i].CHF > s[j].CHF
		}
		return s[i].Label < s[j].Label
	})
	const max = 8
	if len(s) > max {
		rest := allocSlice{Label: "Übrige"}
		for _, x := range s[max-1:] {
			rest.CHF += x.CHF
		}
		s = append(s[:max-1:max-1], rest)
	}
	for i := range s {
		s[i].Pct = s[i].CHF / total * 100
		s[i].Color = allocPalette[i%len(allocPalette)]
		if s[i].Label == noRegion || s[i].Label == "Übrige" {
			s[i].Color = "#9aa0a8"
		}
	}
	return s
}

// donutSVG zeichnet einen Ring aus Kreisbögen (stroke-dasharray), mit
// kleinen Lücken zwischen den Stücken; in der Mitte steht das größte Stück.
func donutSVG(slices []allocSlice) template.HTML {
	if len(slices) == 0 {
		return ""
	}
	const r, w = 60.0, 22.0
	circ := 2 * math.Pi * r
	gap := 1.5
	if len(slices) == 1 {
		gap = 0
	}
	var b strings.Builder
	b.WriteString(`<svg class="donut" viewBox="0 0 160 160" role="img">`)
	offset := 0.0
	for _, s := range slices {
		l := s.Pct / 100 * circ
		seg := math.Max(l-gap, 0.5)
		// Start oben (−90°): Bogen im Uhrzeigersinn ab offset.
		fmt.Fprintf(&b, `<circle cx="80" cy="80" r="%.1f" fill="none" stroke="%s" stroke-width="%.0f" stroke-dasharray="%.2f %.2f" stroke-dashoffset="%.2f" transform="rotate(-90 80 80)"><title>%s: %.1f %%</title></circle>`,
			r, s.Color, w, seg, circ-seg, -offset, template.HTMLEscapeString(s.Label), s.Pct)
		offset += l
	}
	top := slices[0]
	fmt.Fprintf(&b, `<text x="80" y="78" class="donut-pct">%.0f %%</text><text x="80" y="97" class="donut-label">%s</text>`,
		top.Pct, template.HTMLEscapeString(shorten(top.Label, 16)))
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

func shorten(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}
