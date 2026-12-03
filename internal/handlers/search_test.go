package handlers

import (
	"net/url"
	"testing"
)

func TestSearchTransactions(t *testing.T) {
	h := newTestHandlers(t)
	mustExec(t, h, `INSERT INTO users (id, name, password_hash) VALUES (1, 'Tester', 'x')`)
	mustExec(t, h, `INSERT INTO accounts (id, name, type, balance) VALUES (101, 'WIR', 'Girokonto', 0), (102, 'Spar', 'Sparkonto', 0)`)
	mustExec(t, h, `INSERT INTO transactions (account_id, to_account_id, user_id, amount, booked_at, category, description, kind) VALUES
		(101, NULL, 1, 45.50, '2026-01-10', 'Lebensmittel', 'Coop Pronto', 'expense'),
		(101, NULL, 1, 120.00, '2026-02-03', 'Lebensmittel', 'COOP City', 'expense'),
		(101, NULL, 1, 12.00, '2025-12-20', 'Lebensmittel', 'Coop', 'expense'),
		(101, NULL, 1, 30.00, '2026-02-05', NULL, 'Migros 100%', 'expense'),
		(101, NULL, 1, 5000.00, '2026-01-25', 'Lohn', 'Lohn Januar', 'income'),
		(101, 102, 1, 500.00, '2026-01-26', NULL, 'Sparen', 'transfer')`)

	search := func(q string) ([]string, searchTotals) {
		t.Helper()
		v, _ := url.ParseQuery(q)
		f := parseTxFilter(v)
		if _, _, msg := f.where(); msg != "" {
			t.Fatalf("%s: %s", q, msg)
		}
		list, tot, err := h.searchTransactions(f, 2)
		if err != nil {
			t.Fatal(err)
		}
		var descs []string
		for _, x := range list {
			descs = append(descs, x.Description)
		}
		return descs, tot
	}

	// Groß-/Kleinschreibung egal, Zeitraum, Summe über alle Treffer trotz Limit.
	descs, tot := search("q=coop&from=2026-01-01&to=2026-12-31")
	if tot.Count != 2 || tot.Expense != 165.50 || len(descs) != 2 || descs[0] != "COOP City" {
		t.Errorf("Coop 2026: %v %+v", descs, tot)
	}
	_, tot = search("q=coop")
	if tot.Count != 3 || tot.Expense != 177.50 {
		t.Errorf("Coop gesamt: %+v", tot)
	}
	// Prozentzeichen wird wörtlich gesucht, nicht als Platzhalter.
	if descs, _ := search("q=100%25"); len(descs) != 1 || descs[0] != "Migros 100%" {
		t.Errorf("Prozent: %v", descs)
	}
	if _, tot := search("category=-&kind=expense"); tot.Count != 1 {
		t.Errorf("ohne Kategorie: %+v", tot)
	}
	// Konto als Ziel einer Umbuchung zählt mit.
	if _, tot := search("account=102"); tot.Count != 1 || tot.Transfer != 500 {
		t.Errorf("Sparkonto: %+v", tot)
	}
	if _, tot := search("min=100&max=1'000"); tot.Count != 2 {
		t.Errorf("Betrag: %+v", tot)
	}
	if _, tot := search(""); tot.Count != 6 || tot.Net() != 5000-207.50 {
		t.Errorf("alle: %+v", tot)
	}
	if _, _, msg := parseTxFilter(url.Values{"min": {"abc"}}).where(); msg == "" {
		t.Error("ungültiger Betrag ohne Meldung")
	}
}

func TestSearchBackURL(t *testing.T) {
	f := parseTxFilter(url.Values{"q": {"Coop"}, "account": {"3"}, "success": {"x"}})
	if got := f.URL(); got != "/transactions?account=3&q=Coop" {
		t.Errorf("URL = %q", got)
	}
	for in, want := range map[string]string{
		"/transactions":        "/transactions",
		"/transactions?q=a":    "/transactions?q=a",
		"https://example.com/": "",
		"//example.com":        "",
		"/transactionsX":       "",
		"/transactions/1/edit": "",
	} {
		if got := safeBack(in); got != want {
			t.Errorf("safeBack(%q) = %q", in, got)
		}
	}
}
