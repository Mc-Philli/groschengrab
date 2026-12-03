package handlers

import (
	"encoding/json"
	"fmt"
	"math"
	"net/http"
	"sort"
	"strings"
	"time"

	"household-app/internal/models"
)

// Vorschläge für Daueraufträge: Die App sucht in den (meist importierten)
// Buchungen der letzten 13 Monate nach Zahlungen, die regelmäßig jeden Monat
// oder jedes Quartal mit ähnlichem Betrag beim selben Empfänger anfallen
// (Miete, Krankenkasse, Abos, Lohn), und schlägt sie als Dauerauftrag vor.
// Zu bestehenden Daueraufträgen meldet sie, wenn die Bank zuletzt einen
// anderen Betrag gebucht hat (z. B. Abo teurer geworden).

type recurringSuggestion struct {
	Key         string // zum Ausblenden
	Description string
	Kind        string
	AccountID   int64
	AccountName string
	ToAccountID int64
	Category    string
	Amount      float64 // zuletzt gebuchter Betrag
	PrevAmount  float64 // davor, wenn anders (Preisänderung)
	EveryMonths int
	Day         int
	StartDate   string // Anker für das Formular (Tag im letzten Monat)
	Count       int
	LastDate    string
}

// recurringMismatch: Ein Dauerauftrag, dessen Betrag nicht mehr zur Bank passt.
type recurringMismatch struct {
	ID          int64
	Title       string
	Amount      float64
	BankAmount  float64
	BankDate    string
	Description string
}

type txSample struct {
	date        time.Time
	amount      float64
	category    string
	description string
}

// payeeKey macht aus einer Beschreibung einen Vergleichsschlüssel: die ersten
// zwei Wörter ohne Zahlen und Monatsnamen, klein geschrieben
// („Miete Juni 2026" → „miete", „Swisscom Mobile 11/2026" → „swisscom mobile").
func payeeKey(desc string) string {
	var words []string
	for _, f := range strings.FieldsFunc(strings.ToLower(desc), func(r rune) bool {
		return r == ' ' || r == '-' || r == '*' || r == ',' || r == '/' || r == ':' || r == '.'
	}) {
		if strings.Trim(f, "0123456789") == "" || isMonthWord(f) || len([]rune(f)) < 2 {
			continue
		}
		words = append(words, f)
		if len(words) == 2 {
			break
		}
	}
	return strings.Join(words, " ")
}

var monthWords = map[string]bool{}

func init() {
	for _, m := range monthLong {
		monthWords[strings.ToLower(m)] = true
	}
	for _, m := range monthShort {
		monthWords[strings.ToLower(m)] = true
	}
	monthWords["maerz"] = true
}

func isMonthWord(w string) bool { return monthWords[w] }

// cleanRecurringDescription entfernt Monats- und Datumsangaben aus der
// Beschreibung, damit der Dauerauftrag nicht „Miete 2026-11" heißt.
func cleanRecurringDescription(desc string) string {
	var keep []string
	for _, f := range strings.Fields(desc) {
		t := strings.Trim(f, ".,:;()")
		if strings.Trim(t, "0123456789-/.") == "" || isMonthWord(strings.ToLower(t)) {
			continue
		}
		keep = append(keep, f)
	}
	if len(keep) == 0 {
		return desc
	}
	return strings.Join(keep, " ")
}

func median(v []float64) float64 {
	s := append([]float64(nil), v...)
	sort.Float64s(s)
	n := len(s)
	if n%2 == 1 {
		return s[n/2]
	}
	return (s[n/2-1] + s[n/2]) / 2
}

// detectInterval prüft, ob die (aufsteigend sortierten) Daten einem Rhythmus
// von 1 oder 3 Monaten folgen. Ausreißer durch Wochenenden (Buchung ein paar
// Tage früher/später) sind erlaubt.
func detectInterval(dates []time.Time) int {
	if len(dates) < 3 {
		return 0
	}
	for _, every := range []int{1, 3} {
		lo, hi := 25.0*float64(every)-3*float64(every-1), 35.0*float64(every)+3*float64(every-1)
		ok := 0
		for i := 1; i < len(dates); i++ {
			d := dates[i].Sub(dates[i-1]).Hours() / 24
			if d >= lo && d <= hi {
				ok++
			}
		}
		// Mindestens zwei passende Abstände, und fast alle passen.
		if ok >= 2 && ok >= len(dates)-2 {
			return every
		}
	}
	return 0
}

// suggestRecurring findet Kandidaten für Daueraufträge.
func (h *Handlers) suggestRecurring(now time.Time) ([]recurringSuggestion, []recurringMismatch, error) {
	since := now.AddDate(0, -13, 0).Format("2006-01-02")
	rows, err := h.db.Query(`SELECT t.account_id, a.name, COALESCE(t.to_account_id, 0), t.kind, t.amount,
			substr(t.booked_at, 1, 10), COALESCE(t.category, ''), COALESCE(t.description, '')
		FROM transactions t JOIN accounts a ON a.id = t.account_id
		WHERE t.recurring_id IS NULL AND substr(t.booked_at, 1, 10) >= ?
		ORDER BY t.booked_at`, since)
	if err != nil {
		return nil, nil, err
	}
	type groupKey struct {
		account, to int64
		kind, payee string
	}
	groups := map[groupKey][]txSample{}
	names := map[int64]string{}
	for rows.Next() {
		var g groupKey
		var s txSample
		var date, accName string
		if err := rows.Scan(&g.account, &accName, &g.to, &g.kind, &s.amount, &date, &s.category, &s.description); err != nil {
			rows.Close()
			return nil, nil, err
		}
		names[g.account] = accName
		if s.date, err = time.Parse("2006-01-02", date); err != nil {
			continue
		}
		if g.payee = payeeKey(s.description); g.payee == "" {
			continue
		}
		groups[g] = append(groups[g], s)
	}
	rows.Close()

	existing, err := h.loadRecurring()
	if err != nil {
		return nil, nil, err
	}
	dismissed := h.dismissedSuggestions()

	var out []recurringSuggestion
	var mismatches []recurringMismatch
	seenMismatch := map[int64]bool{}
	for g, samples := range groups {
		// Pro Monat nur eine Buchung zählen (die letzte), sonst sind es z. B.
		// Einkäufe im selben Laden.
		perMonth := map[string]txSample{}
		for _, s := range samples {
			perMonth[s.date.Format("2006-01")] = s
		}
		if len(perMonth) < 3 || len(samples) > len(perMonth)+1 {
			continue
		}
		var list []txSample
		for _, s := range perMonth {
			list = append(list, s)
		}
		sort.Slice(list, func(i, j int) bool { return list[i].date.Before(list[j].date) })
		var dates []time.Time
		var amounts, days []float64
		for _, s := range list {
			dates = append(dates, s.date)
			amounts = append(amounts, s.amount)
			days = append(days, float64(s.date.Day()))
		}
		every := detectInterval(dates)
		if every == 0 {
			continue
		}
		// Noch aktuell? Die letzte Buchung darf höchstens anderthalb Rhythmen her sein.
		last := list[len(list)-1]
		if now.Sub(last.date).Hours()/24 > 45*float64(every) {
			continue
		}
		// Beträge müssen fix sein (±15 %). Der letzte darf abweichen: Dann hat
		// sich der Preis geändert (z. B. Abo teurer), das melden wir.
		if !steady(amounts) && !steady(amounts[:len(amounts)-1]) {
			continue // schwankt zu stark (Einkäufe, nicht fix)
		}

		s := recurringSuggestion{
			Key:         fmt.Sprintf("%d|%d|%s|%s", g.account, g.to, g.kind, g.payee),
			Description: cleanRecurringDescription(last.description),
			Kind:        g.kind,
			AccountID:   g.account,
			AccountName: names[g.account],
			ToAccountID: g.to,
			Category:    mostCommonCategory(list),
			Amount:      last.amount,
			EveryMonths: every,
			Day:         int(median(days)),
			Count:       len(list),
			LastDate:    last.date.Format("2006-01-02"),
		}
		if prev := list[len(list)-2].amount; math.Abs(prev-last.amount) >= 0.01 {
			s.PrevAmount = prev
		}
		day := min(s.Day, time.Date(last.date.Year(), last.date.Month()+1, 0, 0, 0, 0, 0, time.UTC).Day())
		s.StartDate = time.Date(last.date.Year(), last.date.Month(), day, 0, 0, 0, 0, time.UTC).Format("2006-01-02")

		if x, ok := matchExisting(existing, s); ok {
			// Schon als Dauerauftrag erfasst: nur melden, wenn der Betrag nicht passt.
			if math.Abs(x.Amount-s.Amount) >= 0.01 && !seenMismatch[x.ID] {
				seenMismatch[x.ID] = true
				mismatches = append(mismatches, recurringMismatch{ID: x.ID, Title: recurringTitle(x),
					Amount: x.Amount, BankAmount: s.Amount, BankDate: germanDate(s.LastDate), Description: s.Description})
			}
			continue
		}
		if dismissed[s.Key] {
			continue
		}
		out = append(out, s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Kind != out[j].Kind {
			return out[i].Kind == "income"
		}
		return out[i].Amount > out[j].Amount
	})
	sort.Slice(mismatches, func(i, j int) bool { return mismatches[i].Title < mismatches[j].Title })
	return out, mismatches, nil
}

// steady: alle Beträge liegen höchstens 15 % neben ihrem Median (mind. 3).
func steady(amounts []float64) bool {
	if len(amounts) < 3 {
		return false
	}
	med := median(amounts)
	for _, a := range amounts {
		if med <= 0 || math.Abs(a-med)/med > 0.15 {
			return false
		}
	}
	return true
}

func mostCommonCategory(list []txSample) string {
	count := map[string]int{}
	best := ""
	for _, s := range list {
		if s.category == "" {
			continue
		}
		count[s.category]++
		if count[s.category] > count[best] || best == "" {
			best = s.category
		}
	}
	return best
}

// matchExisting sucht einen bestehenden (aktiven) Dauerauftrag zur Gruppe:
// gleiche Art und gleiches Konto, und entweder passt der Name oder der Betrag
// liegt nah dran (±10 %) bei ähnlichem Tag im Monat.
func matchExisting(existing []models.RecurringTransaction, s recurringSuggestion) (models.RecurringTransaction, bool) {
	key := payeeKey(s.Description)
	for _, x := range existing {
		if !x.Active || x.Kind != s.Kind || x.AccountID != s.AccountID {
			continue
		}
		title := strings.ToLower(x.Description + " " + x.Category)
		nameMatch := key != "" && (strings.Contains(title, strings.Fields(key)[0]) || payeeKey(x.Description) == key)
		dayDiff := 99
		if t, err := time.Parse("2006-01-02", x.StartDate); err == nil {
			dayDiff = abs(t.Day() - s.Day)
		}
		amountClose := x.Amount > 0 && math.Abs(x.Amount-s.Amount)/x.Amount <= 0.10
		if nameMatch || (amountClose && dayDiff <= 4) {
			return x, true
		}
	}
	return models.RecurringTransaction{}, false
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func (h *Handlers) dismissedSuggestions() map[string]bool {
	m := map[string]bool{}
	if v, ok := h.getSetting("recurring_dismissed"); ok {
		var keys []string
		if json.Unmarshal([]byte(v), &keys) == nil {
			for _, k := range keys {
				m[k] = true
			}
		}
	}
	return m
}

// DismissRecurringSuggestion blendet einen Vorschlag dauerhaft aus.
func (h *Handlers) DismissRecurringSuggestion(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimSpace(r.FormValue("key"))
	if key == "" {
		redirectWithMessage(w, r, "/recurring", "error", "Ungültiger Vorschlag.")
		return
	}
	m := h.dismissedSuggestions()
	m[key] = true
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	b, _ := json.Marshal(keys)
	if err := h.setSetting("recurring_dismissed", string(b)); err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	redirectWithMessage(w, r, "/recurring", "success", "Vorschlag ausgeblendet.")
}
