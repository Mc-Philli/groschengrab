package handlers

import (
	"testing"
	"time"
)

func TestPayeeKey(t *testing.T) {
	cases := map[string]string{
		"Miete Juni 2026":          "miete",
		"Swisscom Mobile 11/2026":  "swisscom mobile",
		"CSS Krankenkasse 12.2026": "css krankenkasse",
		"12345":                    "",
	}
	for in, want := range cases {
		if got := payeeKey(in); got != want {
			t.Errorf("payeeKey(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestCleanRecurringDescription(t *testing.T) {
	cases := map[string]string{
		"Miete 2026-11":           "Miete",
		"Swisscom Mobile 11/2026": "Swisscom Mobile",
		"Krankenkasse Dezember":   "Krankenkasse",
		"2026-11":                 "2026-11",
	}
	for in, want := range cases {
		if got := cleanRecurringDescription(in); got != want {
			t.Errorf("clean(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestDetectInterval(t *testing.T) {
	d := func(s string) time.Time { t, _ := time.Parse("2006-01-02", s); return t }
	monthly := []time.Time{d("2026-08-01"), d("2026-09-01"), d("2026-10-02"), d("2026-11-02"), d("2026-12-01")}
	if got := detectInterval(monthly); got != 1 {
		t.Errorf("monatlich: %d", got)
	}
	quarterly := []time.Time{d("2026-01-15"), d("2026-04-15"), d("2026-07-14"), d("2026-10-15")}
	if got := detectInterval(quarterly); got != 3 {
		t.Errorf("vierteljährlich: %d", got)
	}
	random := []time.Time{d("2026-01-03"), d("2026-01-20"), d("2026-04-09"), d("2026-05-01")}
	if got := detectInterval(random); got != 0 {
		t.Errorf("unregelmäßig: %d", got)
	}
}

func TestSuggestRecurring(t *testing.T) {
	h := newDepotTestHandlers(t)
	var giro int64
	h.db.QueryRow(`SELECT id FROM accounts WHERE name = 'Privatkonto'`).Scan(&giro)
	ins := func(kind, date, desc, cat string, amount float64) {
		mustExec(t, h, `INSERT INTO transactions (account_id, user_id, amount, booked_at, kind, category, description) VALUES (?, 1, ?, ?, ?, ?, ?)`,
			giro, amount, date, kind, cat, desc)
	}
	for _, m := range []string{"2026-07", "2026-08", "2026-09", "2026-10", "2026-11"} {
		ins("expense", m+"-01", "Miete "+m, "Wohnen", 1850)        // fix, schon als Dauerauftrag mit altem Betrag
		ins("income", m+"-25", "Lohn ACME AG", "Lohn", 7400)       // fix → Vorschlag
		ins("expense", m+"-12", "Migros Bern", "Lebensmittel", 80) // mehrmals pro Monat → kein Vorschlag
		ins("expense", m+"-20", "Migros Bern", "Lebensmittel", 130)
	}
	for i, m := range []string{"2026-08", "2026-09", "2026-10", "2026-11"} {
		amount := 9.90
		if i == 3 {
			amount = 12.90 // Abo teurer geworden
		}
		ins("expense", m+"-05", "Netflix International", "Medien", amount)
	}
	mustExec(t, h, `INSERT INTO recurring_transactions (account_id, user_id, kind, amount, description, start_date) VALUES (?, 1, 'expense', 1800, 'Miete', '2026-01-01')`, giro)

	sugg, mism, err := h.suggestRecurring(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	byDesc := map[string]recurringSuggestion{}
	for _, s := range sugg {
		byDesc[s.Description] = s
	}
	if len(sugg) != 2 {
		t.Fatalf("%d Vorschläge: %+v", len(sugg), sugg)
	}
	lohn := byDesc["Lohn ACME AG"]
	if lohn.Kind != "income" || lohn.Amount != 7400 || lohn.Day != 25 || lohn.EveryMonths != 1 || lohn.StartDate != "2026-11-25" || lohn.Category != "Lohn" {
		t.Errorf("Lohn: %+v", lohn)
	}
	nf := byDesc["Netflix International"]
	if nf.Amount != 12.90 || nf.PrevAmount != 9.90 {
		t.Errorf("Netflix: %+v", nf)
	}
	if len(mism) != 1 || mism[0].Amount != 1800 || mism[0].BankAmount != 1850 {
		t.Errorf("Abweichungen: %+v", mism)
	}

	// Ausgeblendete Vorschläge kommen nicht wieder.
	h.setSetting("recurring_dismissed", `["`+nf.Key+`"]`)
	sugg, _, _ = h.suggestRecurring(time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC))
	if len(sugg) != 1 || sugg[0].Description != "Lohn ACME AG" {
		t.Errorf("nach Ausblenden: %+v", sugg)
	}
}
