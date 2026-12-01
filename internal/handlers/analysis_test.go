package handlers

import (
	"strings"
	"testing"
	"time"
)

func TestPctLabel(t *testing.T) {
	cases := []struct {
		part, base float64
		want       string
	}{{1200, 7400, "16%"}, {30, 7400, "<1%"}, {0, 7400, ""}, {50, 0, ""}}
	for _, c := range cases {
		if got := pctLabel(c.part, c.base); got != c.want {
			t.Errorf("pctLabel(%v, %v) = %q, want %q", c.part, c.base, got, c.want)
		}
	}
}

func TestParseMonth(t *testing.T) {
	now := time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)
	if got := parseMonth("2026-09", now).Format("2006-01"); got != "2026-09" {
		t.Errorf("got %s", got)
	}
	// Zukunft und Unsinn → aktueller Monat.
	for _, in := range []string{"2027-01", "", "kaputt"} {
		if got := parseMonth(in, now).Format("2006-01"); got != "2026-12" {
			t.Errorf("parseMonth(%q) = %s", in, got)
		}
	}
}

func TestCategoryStyle(t *testing.T) {
	if icon, color := categoryStyle("Wohnen"); icon != "🏠" || color != "#5b8f6a" {
		t.Errorf("Wohnen: %s %s", icon, color)
	}
	if icon, _ := categoryStyle("Sonstige Ausgaben"); icon != "📦" {
		t.Errorf("Sonstige: %s", icon)
	}
	// Unbekannte Kategorie: immer dieselbe Farbe.
	_, c1 := categoryStyle("Velo-Ersatzteile XY")
	_, c2 := categoryStyle("Velo-Ersatzteile XY")
	if c1 != c2 || c1 == "" {
		t.Errorf("Farbe nicht stabil: %s %s", c1, c2)
	}
}

func TestSankeySVG(t *testing.T) {
	if sankeySVG(0, nil) != "" || sankeySVG(0, []analysisCat{{Amount: 10}}) != "" {
		t.Error("ohne Daten soll kein Diagramm entstehen")
	}
	var nodes []analysisCat
	for i := 0; i < 12; i++ {
		nodes = append(nodes, analysisCat{Name: "K", Icon: "🏷️", Color: "#000", Amount: float64(100 - i)})
	}
	svg := string(sankeySVG(5000, nodes))
	if !strings.HasPrefix(svg, "<svg") || strings.Count(svg, `class="sankey-pill"`) != 9 {
		t.Errorf("erwartet 9 Pillen (8 + Übrige), SVG: %.200s", svg)
	}
	if strings.Contains(svg, "NaN") {
		t.Error("NaN im SVG")
	}
}

func TestAreaChartFlatAndNegative(t *testing.T) {
	labels := []string{"a", "b", "c"}
	links := []string{"/1", "/2", "/3"}
	for _, vals := range [][]float64{{0, 0, 0}, {-50, -50, -50}, {100, -20, 300}} {
		svg := string(areaChartSVG("x", vals, labels, links, "#123456"))
		if svg == "" || strings.Contains(svg, "NaN") || strings.Contains(svg, "Inf") {
			t.Errorf("Werte %v: kaputtes SVG %.120s", vals, svg)
		}
	}
}
