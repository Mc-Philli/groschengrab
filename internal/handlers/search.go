package handlers

import (
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"

	"household-app/internal/models"
)

// Suche über alle Buchungen: Text, Kategorie, Konto, Zeitraum, Betrag und
// Art. Summen und Anzahl gelten für alle Treffer, angezeigt werden die
// neuesten searchLimit.

const searchLimit = 300

// txFilter sind die Suchfelder, so wie sie in der URL stehen.
type txFilter struct {
	Q        string
	Category string // "" = alle, "-" = ohne Kategorie
	Account  int64
	Kind     string
	From, To string
	Min, Max string // Beträge als Text, damit das Formular sie unverändert zeigt
}

func (f txFilter) Active() bool {
	return f.Q != "" || f.Category != "" || f.Account != 0 || f.Kind != "" ||
		f.From != "" || f.To != "" || f.Min != "" || f.Max != ""
}

// MoreActive: Ist neben dem Suchtext noch ein Filter gesetzt? (Dann bleibt
// der Filterbereich aufgeklappt.)
func (f txFilter) MoreActive() bool {
	g := f
	g.Q = ""
	return g.Active()
}

func parseTxFilter(q url.Values) txFilter {
	f := txFilter{
		Q:        strings.TrimSpace(q.Get("q")),
		Category: strings.TrimSpace(q.Get("category")),
		Kind:     q.Get("kind"),
		From:     validDate(q.Get("from")),
		To:       validDate(q.Get("to")),
		Min:      strings.TrimSpace(q.Get("min")),
		Max:      strings.TrimSpace(q.Get("max")),
	}
	f.Account, _ = strconv.ParseInt(q.Get("account"), 10, 64)
	switch f.Kind {
	case "income", "expense", "transfer":
	default:
		f.Kind = ""
	}
	return f
}

// URL ist die Adresse dieser Suche (für „Zurück zur Suche").
func (f txFilter) URL() string {
	q := url.Values{}
	set := func(k, v string) {
		if v != "" {
			q.Set(k, v)
		}
	}
	set("q", f.Q)
	set("category", f.Category)
	if f.Account != 0 {
		q.Set("account", strconv.FormatInt(f.Account, 10))
	}
	set("kind", f.Kind)
	set("from", f.From)
	set("to", f.To)
	set("min", f.Min)
	set("max", f.Max)
	if len(q) == 0 {
		return "/transactions"
	}
	return "/transactions?" + q.Encode()
}

// safeBack lässt als Rücksprung nur die Suchseite zu (keine fremden
// Adressen).
func safeBack(s string) string {
	if s == "/transactions" || strings.HasPrefix(s, "/transactions?") {
		return s
	}
	return ""
}

func orHome(path string) string {
	if path == "" {
		return "/"
	}
	return path
}

func validDate(s string) string {
	s = strings.TrimSpace(s)
	if len(s) == 10 && s[4] == '-' && s[7] == '-' {
		return s
	}
	return ""
}

// where baut die Bedingungen; ein ungültiger Betrag ist ein Fehlertext.
func (f txFilter) where() (string, []any, string) {
	var conds []string
	var args []any
	if f.Q != "" {
		like := "%" + escapeLike(f.Q) + "%"
		conds = append(conds, `(t.description LIKE ? ESCAPE '\' OR t.category LIKE ? ESCAPE '\')`)
		args = append(args, like, like)
	}
	switch f.Category {
	case "":
	case "-":
		conds = append(conds, `TRIM(COALESCE(t.category, '')) = ''`)
	default:
		conds = append(conds, `TRIM(t.category) = ?`)
		args = append(args, f.Category)
	}
	if f.Account != 0 {
		conds = append(conds, `(t.account_id = ? OR t.to_account_id = ?)`)
		args = append(args, f.Account, f.Account)
	}
	if f.Kind != "" {
		conds = append(conds, `t.kind = ?`)
		args = append(args, f.Kind)
	}
	if f.From != "" {
		conds = append(conds, `t.booked_at >= ?`)
		args = append(args, f.From)
	}
	if f.To != "" {
		conds = append(conds, `t.booked_at <= ?`)
		args = append(args, f.To)
	}
	for _, b := range []struct{ val, op, label string }{{f.Min, ">=", "Betrag von"}, {f.Max, "<=", "Betrag bis"}} {
		if b.val == "" {
			continue
		}
		v, err := parseAmount(b.val)
		if err != nil {
			return "", nil, b.label + " ist keine Zahl."
		}
		conds = append(conds, `t.amount `+b.op+` ?`)
		args = append(args, v)
	}
	if len(conds) == 0 {
		return "", nil, ""
	}
	return " WHERE " + strings.Join(conds, " AND "), args, ""
}

func escapeLike(s string) string {
	r := strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)
	return r.Replace(s)
}

// searchTotals sind die Summen über alle Treffer.
type searchTotals struct {
	Count                     int
	Income, Expense, Transfer float64
}

func (s searchTotals) Net() float64 { return s.Income - s.Expense }

func (h *Handlers) searchTransactions(f txFilter, limit int) ([]models.TransactionView, searchTotals, error) {
	var tot searchTotals
	where, args, _ := f.where()
	rows, err := h.db.Query(`SELECT t.kind, COUNT(*), COALESCE(SUM(t.amount), 0) FROM transactions t`+where+` GROUP BY t.kind`, args...)
	if err != nil {
		return nil, tot, err
	}
	for rows.Next() {
		var kind string
		var n int
		var sum float64
		if err := rows.Scan(&kind, &n, &sum); err != nil {
			rows.Close()
			return nil, tot, err
		}
		tot.Count += n
		switch kind {
		case "income":
			tot.Income = sum
		case "expense":
			tot.Expense = sum
		default:
			tot.Transfer = sum
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, tot, err
	}

	rows, err = h.db.Query(`
		SELECT t.id, a.name, COALESCE(b.name, ''), u.name, t.amount, t.booked_at, COALESCE(t.category, ''), COALESCE(t.description, ''), t.kind, t.recurring_id IS NOT NULL
		FROM transactions t
		JOIN accounts a ON a.id = t.account_id
		LEFT JOIN accounts b ON b.id = t.to_account_id
		JOIN users u ON u.id = t.user_id`+where+`
		ORDER BY t.booked_at DESC, t.id DESC
		LIMIT ?`, append(args, limit)...)
	if err != nil {
		return nil, tot, err
	}
	defer rows.Close()
	var list []models.TransactionView
	for rows.Next() {
		var tv models.TransactionView
		if err := rows.Scan(&tv.ID, &tv.AccountName, &tv.ToAccountName, &tv.UserName, &tv.Amount, &tv.BookedAt, &tv.Category, &tv.Description, &tv.Kind, &tv.Recurring); err != nil {
			return nil, tot, err
		}
		list = append(list, tv)
	}
	return list, tot, rows.Err()
}

// searchCategories sind alle Kategorien zur Auswahl: die angelegten und
// die, die in Buchungen vorkommen (z. B. aus einem Import).
func (h *Handlers) searchCategories() ([]string, error) {
	rows, err := h.db.Query(`SELECT name FROM categories
		UNION SELECT TRIM(category) FROM transactions WHERE TRIM(COALESCE(category, '')) <> ''
		ORDER BY 1 COLLATE NOCASE`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []string
	for rows.Next() {
		var c string
		if err := rows.Scan(&c); err != nil {
			return nil, err
		}
		list = append(list, c)
	}
	return list, rows.Err()
}

// SearchPage zeigt die Suche (GET /transactions).
func (h *Handlers) SearchPage(w http.ResponseWriter, r *http.Request) {
	f := parseTxFilter(r.URL.Query())
	accounts, err := h.loadAccounts()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	categories, err := h.searchCategories()
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	var list []models.TransactionView
	var tot searchTotals
	_, _, msg := f.where()
	if msg == "" {
		list, tot, err = h.searchTransactions(f, searchLimit)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
	}
	data := struct {
		Filter          txFilter
		Accounts        []models.Account
		Categories      []string
		Transactions    []models.TransactionView
		Totals          searchTotals
		Truncated       string
		BackURL         string
		ErrorMsg        string
		SuccessMsg      string
		Page            string
		CurrentUserName string
	}{
		Filter:          f,
		Accounts:        accounts,
		Categories:      categories,
		Transactions:    list,
		Totals:          tot,
		BackURL:         f.URL(),
		ErrorMsg:        msg,
		SuccessMsg:      r.URL.Query().Get("success"),
		Page:            "search",
		CurrentUserName: currentUser(r).Name,
	}
	if tot.Count > len(list) {
		data.Truncated = fmt.Sprintf("Angezeigt werden die neuesten %d von %d Treffern; die Summen gelten für alle.", len(list), tot.Count)
	}
	if err := h.tmpl.ExecuteTemplate(w, "search.html", data); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
	}
}
