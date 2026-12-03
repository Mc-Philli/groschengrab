package handlers

import (
	"math"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"

	"household-app/internal/models"
)

func near(a, b float64) bool { return math.Abs(a-b) < 0.01 }

func TestSplitPurchase(t *testing.T) {
	// Welt 600 / Schweiz 400, Ziel 70/30, 500 CHF: nach dem Kauf 1500,
	// Ziel Welt 1050 → es fehlen 450, Schweiz 450 → es fehlen 50.
	buy := splitPurchase(map[string]float64{"Welt": 600, "Schweiz": 400},
		map[string]float64{"Welt": 70, "Schweiz": 30}, 500)
	if !near(buy["Welt"], 450) || !near(buy["Schweiz"], 50) {
		t.Errorf("Auffüllen bis zum Ziel: %v", buy)
	}

	// Betrag reicht nicht, um alles aufzufüllen: nur die untergewichtete
	// Region bekommt etwas.
	buy = splitPurchase(map[string]float64{"Welt": 500, "Schweiz": 500},
		map[string]float64{"Welt": 70, "Schweiz": 30}, 100)
	if !near(buy["Welt"], 100) || buy["Schweiz"] != 0 {
		t.Errorf("Auffüllen: %v", buy)
	}

	// Leeres Depot: genau nach Ziel.
	buy = splitPurchase(nil, map[string]float64{"Welt": 70, "Schweiz": 30}, 1000)
	if !near(buy["Welt"], 700) || !near(buy["Schweiz"], 300) {
		t.Errorf("leer: %v", buy)
	}

	var sum float64
	for _, v := range splitPurchase(map[string]float64{"Welt": 100, "USA": 900}, map[string]float64{"Welt": 50, "Schweiz": 50}, 300) {
		sum += v
	}
	if !near(sum, 300) {
		t.Errorf("Summe %v ≠ 300", sum)
	}
}

func TestBuildTargetView(t *testing.T) {
	depots := []models.DepotView{{Positions: []models.PositionView{
		{Ticker: "VWRL.SW", Name: "Vanguard FTSE All-World", FXAvailable: true, ValueCHF: 600},
		{Ticker: "CHSPI.SW", Name: "iShares Core SPI", FXAvailable: true, ValueCHF: 300},
		{Ticker: "CSPX.L", Name: "iShares Core S&P 500", FXAvailable: true, ValueCHF: 100},
	}}}
	plans := []models.SavingsPlan{
		{Active: true, Amount: 400, Items: []models.SavingsPlanItem{{Ticker: "VWRL.SW", Weight: 50}, {Ticker: "CHSPI.SW", Weight: 50}}},
		{Active: false, Amount: 999},
	}
	values, etfs := regionValues(depots, nil)
	v := buildTargetView(values, etfs, map[string]float64{"Welt": 70, "Schweiz": 30}, plans, nil, nil)
	if v == nil || v.Monthly != 400 || len(v.Rows) != 3 {
		t.Fatalf("%+v", v)
	}
	byRegion := map[string]targetRow{}
	for _, r := range v.Rows {
		byRegion[r.Region] = r
	}
	welt, ch, usa := byRegion["Welt"], byRegion["Schweiz"], byRegion["USA"]
	if v.Rows[0].Region != "Welt" || welt.Status != "under" || !near(welt.DiffPP, -10) || welt.PlanNow != 200 {
		t.Errorf("Welt: %+v", welt)
	}
	if ch.Status != "ok" || ch.ETFs != "CHSPI.SW" {
		t.Errorf("Schweiz: %+v", ch)
	}
	// USA hat kein Ziel: übergewichtet, bekommt nichts.
	if usa.Status != "over" || usa.Buy != 0 || usa.ZielPct != 0 {
		t.Errorf("USA: %+v", usa)
	}
	if v.InRange || !near(v.MaxDiffPP, 10) {
		t.Errorf("Abweichung: %+v", v)
	}
	if !near(welt.Buy+ch.Buy, 400) {
		t.Errorf("Vorschlag ergibt nicht 400: %v + %v", welt.Buy, ch.Buy)
	}
	if buildTargetView(values, etfs, nil, plans, nil, nil) != nil {
		t.Error("ohne Ziel keine Ansicht")
	}
	// Ziel für eine Region ohne ETF: Hinweis.
	values, etfs = regionValues(depots, nil)
	v = buildTargetView(values, etfs, map[string]float64{"Welt": 80, "Schwellenländer": 20}, plans, nil, nil)
	for _, r := range v.Rows {
		if r.Region == "Schwellenländer" && !r.MissingETF {
			t.Errorf("Schwellenländer ohne ETF: %+v", r)
		}
	}
}

func TestSaveRegionTargets(t *testing.T) {
	h := newTestHandlers(t)
	post := func(form url.Values) string {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "/depot/targets", strings.NewReader(form.Encode()))
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		rec := httptest.NewRecorder()
		h.SaveRegionTargets(rec, req)
		loc, _ := url.QueryUnescape(rec.Header().Get("Location"))
		return loc
	}
	if loc := post(url.Values{"target_Welt": {"70"}, "target_Schweiz": {"20"}}); !strings.Contains(loc, "error=") || !strings.Contains(loc, "90 %") {
		t.Errorf("Summe 90: %s", loc)
	}
	if loc := post(url.Values{"target_Welt": {"70 %"}, "target_Schweiz": {"30"}, "target_USA": {"0"}}); !strings.Contains(loc, "success=") || !strings.HasSuffix(loc, "#aufteilung") {
		t.Errorf("speichern: %s", loc)
	}
	got, err := h.loadRegionTargets()
	if err != nil || len(got) != 2 || got["Welt"] != 70 || got["Schweiz"] != 30 {
		t.Errorf("gespeichert: %v %v", got, err)
	}
	post(url.Values{})
	if got, _ := h.loadRegionTargets(); len(got) != 0 {
		t.Errorf("nicht entfernt: %v", got)
	}
}
