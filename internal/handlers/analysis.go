package handlers

import (
	"fmt"
	"hash/fnv"
	"html/template"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"
)

// Analyse-Seite (/report): Monatsübersicht mit senkrechtem Sankey (Einnahmen
// → Ausgaben-Kategorien und Sparen), dazu Karten für Ausgaben, Einnahmen und
// Sparen mit dem Verlauf der letzten sechs Monate. Alle Grafiken werden hier
// als SVG gebaut; die Seite braucht kein JavaScript und keine Chart-Bibliothek.

const analysisMonths = 6

// Als „Sparen" zählen Ausgaben dieser Kategorien (Sparplan-Belastungen)
// und Umbuchungen vom Giro-/Bargeld auf Spar-, Depot- und sonstige Konten.
var savingsCategories = map[string]bool{"sparplan": true, "sparen": true, "investition": true, "investitionen": true}

func isSpendingAccount(accountType string) bool {
	return accountType == "Girokonto" || accountType == "Bar"
}

type analysisItem struct {
	ID          int64
	Date        string // TT.MM.
	Description string
	Amount      float64
}

type analysisCat struct {
	Name   string
	Icon   string
	Color  string
	Amount float64
	Pct    string // Anteil an den Einnahmen, z. B. „16%" oder „<1%"
	Items  []analysisItem
}

type monthTotals struct {
	Key                      string // 2026-09
	Label                    string // Sep
	Income, Expense, Savings float64
}

type analysisChart struct {
	Title  string
	Icon   string
	Amount string
	Extra  string // z. B. Sparquote
	SVG    template.HTML
}

var monthShort = []string{"Jan", "Feb", "Mär", "Apr", "Mai", "Jun", "Jul", "Aug", "Sep", "Okt", "Nov", "Dez"}
var monthLong = []string{"Januar", "Februar", "März", "April", "Mai", "Juni", "Juli", "August", "September", "Oktober", "November", "Dezember"}

// catIcons ordnet Kategorien über Stichwörter Symbol und Farbe zu (erster
// Treffer); unbekannte Kategorien bekommen eine feste Farbe aus der Palette.
var catIcons = []struct {
	icon, color string
	kws         []string
}{
	{"🏠", "#5b8f6a", []string{"wohn", "miete", "nebenkosten", "hypothek", "strom", "energie"}},
	{"🛒", "#4f9fb0", []string{"lebensmittel", "einkauf", "alltag", "supermarkt", "migros", "coop", "denner"}},
	{"🍽️", "#c7834a", []string{"restaurant", "essen", "ausgang", "café", "cafe", "take"}},
	{"❤️", "#d0574f", []string{"gesundheit", "arzt", "apotheke", "krankenkasse", "zahnarzt"}},
	{"🛡️", "#3d7fa8", []string{"versicherung"}},
	{"🏛️", "#6b7280", []string{"steuer", "abgabe", "gebühr", "gebuehr"}},
	{"🚆", "#8aa04b", []string{"mobil", "auto", "verkehr", "öv", "benzin", "tank", "sbb", "velo", "transport"}},
	{"☀️", "#e0a43a", []string{"freizeit", "reise", "ferien", "urlaub", "hobby"}},
	{"🏃", "#e07a3a", []string{"sport", "fitness"}},
	{"📱", "#5fae94", []string{"medien", "abo", "kommunikation", "handy", "internet", "streaming", "telefon"}},
	{"💝", "#d46a8c", []string{"familie", "kinder", "geschenk", "freunde", "spende"}},
	{"👕", "#8b6bc4", []string{"kleid", "shopping", "mode", "schuhe"}},
	{"🧺", "#7a8fb0", []string{"haushalt", "putz", "möbel", "moebel"}},
	{"📚", "#4a6fd1", []string{"bildung", "kurs", "schule", "buch"}},
	{"🐾", "#a0785a", []string{"tier", "hund", "katze"}},
	{"💼", "#4a6fd1", []string{"lohn", "gehalt", "salär", "salaer", "einkommen"}},
	{"🎁", "#d46a8c", []string{"bonus", "13."}},
	{"💹", "#5b8f6a", []string{"zins", "dividende", "ertrag"}},
	{"↩️", "#5fae94", []string{"rückerstattung", "rueckerstattung", "rückzahlung"}},
}

// Ruhige Farben, die auf hellem und dunklem Hintergrund funktionieren.
var catPalette = []string{"#5b8f6a", "#4f9fb0", "#6b7280", "#3d7fa8", "#d0574f", "#e0a43a",
	"#8aa04b", "#5fae94", "#d46a8c", "#8b6bc4", "#c7834a", "#4a6fd1"}

const savingsColor = "#4fa3a0"

func categoryStyle(name string) (icon, color string) {
	lower := strings.ToLower(name)
	if strings.HasPrefix(lower, "sonstige") {
		return "📦", "#8a8f98"
	}
	for _, c := range catIcons {
		if containsAnyWord(lower, c.kws) {
			return c.icon, c.color
		}
	}
	icon = "🏷️"
	h := fnv.New32a()
	h.Write([]byte(lower))
	return icon, catPalette[h.Sum32()%uint32(len(catPalette))]
}

func containsAnyWord(s string, kws []string) bool {
	for _, k := range kws {
		if strings.Contains(s, k) {
			return true
		}
	}
	return false
}

func pctLabel(part, base float64) string {
	if base <= 0 || part <= 0 {
		return ""
	}
	p := part / base * 100
	if p < 1 {
		return "<1%"
	}
	return fmt.Sprintf("%.0f%%", math.Round(p))
}

// parseMonth liest ?month=YYYY-MM; ohne Angabe oder in der Zukunft gilt der
// aktuelle Monat.
func parseMonth(s string, now time.Time) time.Time {
	cur := time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)
	t, err := time.Parse("2006-01", s)
	if err != nil || t.After(cur) {
		return cur
	}
	return t
}

// ReportPage zeigt die Analyse eines Monats.
func (h *Handlers) ReportPage(w http.ResponseWriter, r *http.Request) {
	now := time.Now()
	month := parseMonth(r.URL.Query().Get("month"), now)
	first := month.AddDate(0, -(analysisMonths - 1), 0)
	end := month.AddDate(0, 1, 0)
	key := month.Format("2006-01")
	from, to := first.Format("2006-01-02"), end.Format("2006-01-02")

	// Monatsreihe vorbereiten.
	totals := make([]monthTotals, analysisMonths)
	idx := map[string]int{}
	for i := range totals {
		m := first.AddDate(0, i, 0)
		totals[i] = monthTotals{Key: m.Format("2006-01"), Label: monthShort[m.Month()-1]}
		idx[totals[i].Key] = i
	}

	// Einnahmen/Ausgaben je Monat und Kategorie.
	expenseCats := map[string]float64{}
	incomeCats := map[string]float64{}
	var savingsPlan float64
	rows, err := h.db.Query(`SELECT strftime('%Y-%m', booked_at), kind, COALESCE(TRIM(category), ''), SUM(amount)
		FROM transactions
		WHERE kind IN ('income', 'expense') AND substr(booked_at, 1, 10) >= ? AND substr(booked_at, 1, 10) < ?
		GROUP BY 1, 2, 3`, from, to)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for rows.Next() {
		var m, kind, cat string
		var sum float64
		if err := rows.Scan(&m, &kind, &cat, &sum); err != nil {
			rows.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		i, ok := idx[m]
		if !ok {
			continue
		}
		isSaving := kind == "expense" && savingsCategories[strings.ToLower(cat)]
		switch {
		case kind == "income":
			totals[i].Income += sum
		case isSaving:
			totals[i].Savings += sum
		default:
			totals[i].Expense += sum
		}
		if m != key {
			continue
		}
		if cat == "" {
			cat = map[string]string{"income": "Sonstige Einnahmen", "expense": "Sonstige Ausgaben"}[kind]
		}
		switch {
		case kind == "income":
			incomeCats[cat] += sum
		case isSaving:
			savingsPlan += sum
		default:
			expenseCats[cat] += sum
		}
	}
	rows.Close()

	// Sparüberträge (Giro/Bar → andere Konten, Rückbuchungen abgezogen).
	var savingsItems []analysisItem
	rows, err = h.db.Query(`SELECT t.id, substr(t.booked_at, 1, 10), a.type, b.type, b.name, a.name, COALESCE(t.description, ''), t.amount
		FROM transactions t
		JOIN accounts a ON a.id = t.account_id
		JOIN accounts b ON b.id = t.to_account_id
		WHERE t.kind = 'transfer' AND substr(t.booked_at, 1, 10) >= ? AND substr(t.booked_at, 1, 10) < ?
		ORDER BY t.booked_at DESC, t.id DESC`, from, to)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var savingsTransfers float64
	for rows.Next() {
		var id int64
		var date, fromType, toType, toName, fromName, desc string
		var amount float64
		if err := rows.Scan(&id, &date, &fromType, &toType, &toName, &fromName, &desc, &amount); err != nil {
			rows.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		sign := 0.0
		label := desc
		switch {
		case isSpendingAccount(fromType) && !isSpendingAccount(toType):
			sign = 1
			if label == "" {
				label = "Auf " + toName
			}
		case !isSpendingAccount(fromType) && isSpendingAccount(toType):
			sign = -1
			if label == "" {
				label = "Von " + fromName
			}
		default:
			continue
		}
		i, ok := idx[date[:7]]
		if !ok {
			continue
		}
		totals[i].Savings += sign * amount
		if date[:7] == key {
			savingsTransfers += sign * amount
			savingsItems = append(savingsItems, analysisItem{ID: id, Date: shortDate(date), Description: label, Amount: sign * amount})
		}
	}
	rows.Close()

	// Einzelbuchungen des Monats für die aufklappbaren Kacheln.
	items := map[string][]analysisItem{}
	rows, err = h.db.Query(`SELECT id, substr(booked_at, 1, 10), kind, COALESCE(TRIM(category), ''), COALESCE(description, ''), amount
		FROM transactions
		WHERE kind IN ('income', 'expense') AND strftime('%Y-%m', booked_at) = ?
		ORDER BY booked_at DESC, id DESC`, key)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	for rows.Next() {
		var it analysisItem
		var date, kind, cat string
		if err := rows.Scan(&it.ID, &date, &kind, &cat, &it.Description, &it.Amount); err != nil {
			rows.Close()
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		it.Date = shortDate(date)
		if it.Description == "" {
			it.Description = "–"
		}
		if cat == "" {
			cat = map[string]string{"income": "Sonstige Einnahmen", "expense": "Sonstige Ausgaben"}[kind]
		}
		if kind == "expense" && savingsCategories[strings.ToLower(cat)] {
			if it.Description == "–" {
				it.Description = cat
			} else {
				it.Description = cat + " · " + it.Description
			}
			savingsItems = append(savingsItems, it)
			continue
		}
		items[kind+"|"+cat] = append(items[kind+"|"+cat], it)
	}
	rows.Close()
	sort.SliceStable(savingsItems, func(a, b int) bool { return savingsItems[a].Date > savingsItems[b].Date })

	cur := totals[analysisMonths-1]
	savings := savingsPlan + savingsTransfers
	base := cur.Income
	if base <= 0 {
		base = cur.Expense + math.Max(savings, 0)
	}
	toCats := func(m map[string]float64, kind string) []analysisCat {
		var out []analysisCat
		for name, amt := range m {
			icon, color := categoryStyle(name)
			out = append(out, analysisCat{Name: name, Icon: icon, Color: color, Amount: amt,
				Pct: pctLabel(amt, base), Items: items[kind+"|"+name]})
		}
		sort.Slice(out, func(a, b int) bool {
			if out[a].Amount != out[b].Amount {
				return out[a].Amount > out[b].Amount
			}
			return out[a].Name < out[b].Name
		})
		return out
	}
	expenses := toCats(expenseCats, "expense")
	incomes := toCats(incomeCats, "income")

	// Sankey-Knoten: Ausgaben-Kategorien plus Sparen, nach Größe.
	nodes := append([]analysisCat(nil), expenses...)
	if savings > 0 {
		nodes = append(nodes, analysisCat{Name: "Sparen", Icon: "📈", Color: savingsColor, Amount: savings, Pct: pctLabel(savings, base)})
	}
	sort.SliceStable(nodes, func(a, b int) bool { return nodes[a].Amount > nodes[b].Amount })

	var savingsRate string
	if cur.Income > 0 {
		savingsRate = fmt.Sprintf("%.0f%%", math.Round(savings/cur.Income*100))
	}
	monthURL := func(t time.Time) string { return "/report?month=" + t.Format("2006-01") }
	next := ""
	if n := month.AddDate(0, 1, 0); !n.After(time.Date(now.Year(), now.Month(), 1, 0, 0, 0, 0, time.UTC)) {
		next = monthURL(n)
	}
	series := func(get func(monthTotals) float64) []float64 {
		v := make([]float64, len(totals))
		for i, t := range totals {
			v[i] = get(t)
		}
		return v
	}
	labels := make([]string, len(totals))
	links := make([]string, len(totals))
	for i, t := range totals {
		labels[i] = t.Label
		links[i] = "/report?month=" + t.Key
	}

	data := struct {
		ErrorMsg, SuccessMsg, Page, CurrentUserName string
		MonthLabel, MonthShort, PrevURL, NextURL    string
		Income, Expense, Savings                    float64
		IncomeWhole, IncomeCents                    string
		SavingsRate                                 string
		Sankey                                      template.HTML
		Expenses, Incomes                           []analysisCat
		SavingsItems                                []analysisItem
		ExpenseChart, IncomeChart, SavingsChart     template.HTML
		HasData                                     bool
	}{
		Page:            "report",
		CurrentUserName: currentUser(r).Name,
		MonthLabel:      monthLong[month.Month()-1] + " " + month.Format("2006"),
		MonthShort:      monthShort[month.Month()-1],
		PrevURL:         monthURL(month.AddDate(0, -1, 0)),
		NextURL:         next,
		Income:          cur.Income,
		IncomeWhole:     strings.SplitN(FormatCHF(cur.Income), ".", 2)[0],
		IncomeCents:     FormatCHF(cur.Income)[len(FormatCHF(cur.Income))-2:],
		Expense:         cur.Expense,
		Savings:         savings,
		SavingsRate:     savingsRate,
		Sankey:          sankeySVG(cur.Income, nodes),
		Expenses:        expenses,
		Incomes:         incomes,
		SavingsItems:    savingsItems,
		ExpenseChart:    areaChartSVG("exp", series(func(t monthTotals) float64 { return t.Expense }), labels, links, "#3d8fb5"),
		IncomeChart:     areaChartSVG("inc", series(func(t monthTotals) float64 { return t.Income }), labels, links, "#4f6f8f"),
		SavingsChart:    areaChartSVG("sav", series(func(t monthTotals) float64 { return t.Savings }), labels, links, savingsColor),
		HasData:         cur.Income > 0 || cur.Expense > 0 || savings != 0,
	}
	if err := h.tmpl.ExecuteTemplate(w, "report.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}

func shortDate(iso string) string {
	if len(iso) < 10 {
		return iso
	}
	return iso[8:10] + "." + iso[5:7] + "."
}

// sankeySVG zeichnet links die Einnahmen als Säule und rechts die Ausgaben-
// Kategorien (und Sparen), verbunden durch Bänder; daneben je eine Pille mit
// Symbol und Anteil an den Einnahmen. Nicht ausgegebenes Geld bleibt als
// unverbundener Rest der Säule stehen.
func sankeySVG(income float64, nodes []analysisCat) template.HTML {
	// Kleine Kategorien zu „Übrige" zusammenfassen, damit es lesbar bleibt.
	const maxNodes = 9
	if len(nodes) > maxNodes {
		rest := analysisCat{Name: "Übrige", Icon: "⋯", Color: "#8a8f98"}
		for _, n := range nodes[maxNodes-1:] {
			rest.Amount += n.Amount
		}
		nodes = append(nodes[:maxNodes-1:maxNodes-1], rest)
	}
	var outflow float64
	for _, n := range nodes {
		outflow += n.Amount
	}
	if outflow <= 0 || income <= 0 {
		return "" // ohne Einnahmen gibt es nichts zu verteilen
	}
	base := math.Max(income, outflow)
	for i := range nodes {
		nodes[i].Pct = pctLabel(nodes[i].Amount, income)
	}

	const (
		W        = 340.0
		barW     = 64.0
		stripW   = 6.0
		nodeX    = 236.0
		pillX    = 252.0
		pillW    = 86.0
		pillH    = 24.0
		gap      = 10.0
		barH     = 400.0
		minBand  = 1.5
		bandFill = 0.28
	)
	scale := barH / base

	// Rechte Knoten von oben nach unten anordnen, mit Platz für die Pillen.
	type placed struct {
		y, h float64
	}
	pos := make([]placed, len(nodes))
	y := 0.0
	for i, n := range nodes {
		hgt := math.Max(n.Amount*scale, minBand)
		pos[i] = placed{y, hgt}
		y += math.Max(hgt, pillH) + gap
	}
	height := math.Max(barH, y-gap)

	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="sankey" viewBox="0 0 %.0f %.0f" role="img" aria-label="Einnahmen und Ausgaben">`, W, height+2)
	// Einnahmen-Säule (bei Mehrausgaben bleibt der Teil über den Einnahmen hell).
	incH := income * scale
	fmt.Fprintf(&b, `<rect x="0" y="0" width="%.1f" height="%.1f" rx="3" class="sankey-bar-rest"/>`, barW, barH)
	if incH > 0 {
		fmt.Fprintf(&b, `<rect x="0" y="0" width="%.1f" height="%.1f" rx="3" class="sankey-bar"/>`, barW, incH)
		fmt.Fprintf(&b, `<rect x="0" y="0" width="4" height="%.1f" rx="2" class="sankey-bar-edge"/>`, incH)
	}
	// Bänder und farbige Abschnitte an der Säule.
	sy := 0.0
	mid1, mid2 := barW+stripW+(nodeX-barW-stripW)*0.45, barW+stripW+(nodeX-barW-stripW)*0.55
	for i, n := range nodes {
		hgt := math.Max(n.Amount*scale, minBand)
		ty := pos[i].y
		x0, x1 := barW+stripW, nodeX
		fmt.Fprintf(&b, `<path d="M%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f L%.1f %.1f C%.1f %.1f %.1f %.1f %.1f %.1f Z" fill="%s" fill-opacity="%.2f"/>`,
			x0, sy, mid1, sy, mid2, ty, x1, ty,
			x1, ty+hgt, mid2, ty+hgt, mid1, sy+hgt, x0, sy+hgt,
			n.Color, bandFill)
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" fill="%s"/>`, barW, sy, stripW, hgt, n.Color)
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="2" fill="%s"/>`, nodeX, ty, stripW, hgt, n.Color)
		// Pille, mittig zum Knoten.
		cy := ty + hgt/2
		if cy < pillH/2 {
			cy = pillH / 2
		}
		fmt.Fprintf(&b, `<g class="sankey-pill"><title>%s: %s</title>`, template.HTMLEscapeString(n.Name), FormatCHF(n.Amount))
		fmt.Fprintf(&b, `<rect x="%.1f" y="%.1f" width="%.1f" height="%.1f" rx="%.1f" fill="%s" fill-opacity="0.16"/>`, pillX, cy-pillH/2, pillW, pillH, pillH/2, n.Color)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="sankey-icon">%s</text>`, pillX+9, cy+4.5, n.Icon)
		fmt.Fprintf(&b, `<text x="%.1f" y="%.1f" class="sankey-pct" fill="%s">%s</text>`, pillX+pillW-9, cy+4.5, n.Color, template.HTMLEscapeString(n.Pct))
		b.WriteString(`</g>`)
		sy += hgt
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// areaChartSVG zeichnet eine weiche Linie mit Flächenfüllung über die
// Monate; der letzte (gewählte) Monat bekommt einen Punkt. Monatsnamen sind
// Links auf den jeweiligen Monat.
func areaChartSVG(id string, values []float64, labels, links []string, color string) template.HTML {
	const (
		W      = 340.0
		H      = 120.0
		top    = 12.0
		labelH = 24.0
	)
	n := len(values)
	if n < 2 {
		return ""
	}
	maxV, minV := 0.0, 0.0
	for _, v := range values {
		maxV = math.Max(maxV, v)
		minV = math.Min(minV, v)
	}
	if maxV-minV <= 0 {
		maxV = 1
	}
	span := (maxV - minV) * 1.15
	plotH := H - top
	xs := make([]float64, n)
	ys := make([]float64, n)
	step := W / float64(n)
	for i, v := range values {
		xs[i] = step*float64(i) + step/2
		ys[i] = top + plotH - (v-minV)/span*plotH
	}
	line := smoothPath(xs, ys)
	var b strings.Builder
	fmt.Fprintf(&b, `<svg class="area-chart" viewBox="0 0 %.0f %.0f" role="img">`, W, H+labelH)
	fmt.Fprintf(&b, `<defs><linearGradient id="g-%s" x1="0" y1="0" x2="0" y2="1"><stop offset="0" stop-color="%s" stop-opacity="0.28"/><stop offset="1" stop-color="%s" stop-opacity="0.02"/></linearGradient></defs>`, id, color, color)
	for i := range xs {
		fmt.Fprintf(&b, `<line x1="%.1f" y1="0" x2="%.1f" y2="%.1f" class="area-grid"/>`, xs[i], xs[i], H)
	}
	// Fläche bis an die Ränder verlängern, wie eine durchlaufende Kurve.
	fmt.Fprintf(&b, `<path d="M0 %.1f L%.1f %.1f %s L%.1f %.1f L%.1f %.1f L0 %.1f Z" fill="url(#g-%s)"/>`,
		ys[0], xs[0], ys[0], strings.TrimPrefix(line, fmt.Sprintf("M%.1f %.1f", xs[0], ys[0])), W, ys[n-1], W, H, H, id)
	fmt.Fprintf(&b, `<path d="M0 %.1f L%.1f %.1f %s L%.1f %.1f" fill="none" stroke="%s" stroke-width="2.2" stroke-linecap="round"/>`,
		ys[0], xs[0], ys[0], strings.TrimPrefix(line, fmt.Sprintf("M%.1f %.1f", xs[0], ys[0])), W, ys[n-1], color)
	fmt.Fprintf(&b, `<circle cx="%.1f" cy="%.1f" r="4" fill="%s" class="area-dot"/>`, xs[n-1], ys[n-1], color)
	for i, l := range labels {
		cls := "area-label"
		if i == n-1 {
			cls += " current"
		}
		fmt.Fprintf(&b, `<a href="%s"><text x="%.1f" y="%.1f" class="%s">%s</text></a>`, links[i], xs[i], H+17, cls, l)
	}
	b.WriteString(`</svg>`)
	return template.HTML(b.String())
}

// smoothPath verbindet die Punkte mit einer monotonen kubischen Kurve
// (Fritsch-Carlson), damit sie weich ist, aber nicht überschwingt.
func smoothPath(xs, ys []float64) string {
	n := len(xs)
	d := make([]float64, n-1)
	for i := 0; i < n-1; i++ {
		d[i] = (ys[i+1] - ys[i]) / (xs[i+1] - xs[i])
	}
	m := make([]float64, n)
	m[0], m[n-1] = d[0], d[n-2]
	for i := 1; i < n-1; i++ {
		if d[i-1]*d[i] <= 0 {
			m[i] = 0
		} else {
			m[i] = (d[i-1] + d[i]) / 2
		}
	}
	for i := 0; i < n-1; i++ {
		if d[i] == 0 {
			m[i], m[i+1] = 0, 0
			continue
		}
		a, bb := m[i]/d[i], m[i+1]/d[i]
		if s := a*a + bb*bb; s > 9 {
			t := 3 / math.Sqrt(s)
			m[i], m[i+1] = t*a*d[i], t*bb*d[i]
		}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "M%.1f %.1f", xs[0], ys[0])
	for i := 0; i < n-1; i++ {
		h := (xs[i+1] - xs[i]) / 3
		fmt.Fprintf(&b, " C%.1f %.1f %.1f %.1f %.1f %.1f", xs[i]+h, ys[i]+m[i]*h, xs[i+1]-h, ys[i+1]-m[i+1]*h, xs[i+1], ys[i+1])
	}
	return b.String()
}
