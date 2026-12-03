package handlers

import (
	"math"
	"strings"
	"testing"

	"household-app/internal/models"
)

func TestGuessRegion(t *testing.T) {
	cases := map[[2]string]string{
		{"VWRL.SW", "Vanguard FTSE All-World UCITS ETF"}: "Welt",
		{"CHSPI.SW", ""}:                                  "Schweiz",
		{"CSPX.L", "iShares Core S&P 500"}:                "USA",
		{"EIMI.L", "iShares Core MSCI EM IMI"}:            "Schwellenländer",
		{"AGGH.SW", "iShares Core Global Aggregate Bond"}: "Anleihen",
		{"XYZ", "Irgendwas"}:                              "",
	}
	for in, want := range cases {
		if got := guessRegion(in[0], in[1]); got != want {
			t.Errorf("guessRegion(%q, %q) = %q, want %q", in[0], in[1], got, want)
		}
	}
}

func TestBuildAllocations(t *testing.T) {
	depots := []models.DepotView{
		{Positions: []models.PositionView{
			{Ticker: "VWRL.SW", Name: "Vanguard FTSE All-World", Currency: "CHF", FXAvailable: true, ValueCHF: 600},
			{Ticker: "CSPX.L", Name: "iShares Core S&P 500", Currency: "USD", FXAvailable: true, ValueCHF: 300},
			{Ticker: "OHNE", Currency: "USD", FXAvailable: false, ValueCHF: 0}, // ohne Kurs: nicht dabei
		}},
		{Positions: []models.PositionView{
			{Ticker: "VWRL.SW", Name: "Vanguard FTSE All-World", Currency: "CHF", FXAvailable: true, ValueCHF: 100},
		}},
	}
	// CSPX manuell als Welt gespeichert (übersteuert den Vorschlag USA).
	views := buildAllocations(depots, map[string]string{"CSPX.L": "Welt"})
	if len(views) != 3 {
		t.Fatalf("%d Ansichten", len(views))
	}
	etf, region, cur := views[0], views[1], views[2]
	if len(etf.Slices) != 2 || etf.Slices[0].Sub != "VWRL.SW" || math.Abs(etf.Slices[0].Pct-70) > 1e-9 {
		t.Errorf("ETF: %+v", etf.Slices)
	}
	if len(region.Slices) != 1 || region.Slices[0].Label != "Welt" || region.Slices[0].Pct != 100 {
		t.Errorf("Region: %+v", region.Slices)
	}
	if cur.Slices[0].Label != "CHF" || math.Abs(cur.Slices[0].Pct-70) > 1e-9 || cur.Slices[1].Label != "USD" {
		t.Errorf("Währung: %+v", cur.Slices)
	}
	if !strings.HasPrefix(string(etf.SVG), "<svg") || strings.Contains(string(etf.SVG), "NaN") {
		t.Errorf("SVG kaputt: %.100s", etf.SVG)
	}
	if buildAllocations(nil, nil) != nil {
		t.Error("ohne Positionen keine Aufteilung")
	}
}

func TestFinishSlicesGroupsRest(t *testing.T) {
	var s []allocSlice
	for i := 0; i < 11; i++ {
		s = append(s, allocSlice{Label: string(rune('A' + i)), CHF: float64(20 - i)})
	}
	out := finishSlices(s, 165)
	if len(out) != 8 || out[7].Label != "Übrige" || math.Abs(out[7].CHF-(13+12+11+10)) > 1e-9 {
		t.Errorf("got %+v", out)
	}
}

func TestRegionSavedAndCleared(t *testing.T) {
	h := newDepotTestHandlers(t)
	if err := h.saveRegion("CHSPI.SW", "Welt"); err != nil {
		t.Fatal(err)
	}
	if r, guessed := regionFor(h.loadRegions(), "CHSPI.SW", ""); r != "Welt" || guessed {
		t.Errorf("gespeichert: %s %v", r, guessed)
	}
	h.saveRegion("CHSPI.SW", "")
	if r, guessed := regionFor(h.loadRegions(), "CHSPI.SW", ""); r != "Schweiz" || !guessed {
		t.Errorf("nach Löschen: %s %v", r, guessed)
	}
}
