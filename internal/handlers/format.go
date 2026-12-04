package handlers

import (
	"math"
	"strconv"
	"strings"
	"unicode/utf8"
)

// FormatCHF formatiert einen Betrag in Schweizer Schreibweise:
// Apostroph als Tausendertrennzeichen, Punkt als Dezimaltrennzeichen,
// z. B. 1234.5 -> "CHF 1'234.50".
func FormatCHF(amount float64) string {
	sign := ""
	if amount < 0 {
		sign = "-"
		amount = -amount
	}

	// Runden auf Rappen, um Fließkomma-Ungenauigkeiten zu vermeiden.
	cents := int64(amount*100 + 0.5)
	intPart := cents / 100
	fracPart := cents % 100

	intStr := strconv.FormatInt(intPart, 10)
	var grouped strings.Builder
	n := len(intStr)
	for i, ch := range intStr {
		if i > 0 && (n-i)%3 == 0 {
			grouped.WriteByte('\'')
		}
		grouped.WriteRune(ch)
	}

	return sign + "CHF " + grouped.String() + "." + pad2(fracPart)
}

// FormatCHFRounded rundet auf ganze Franken, z. B. 47819.6 -> "CHF 47'820"
// (für Kacheln, in denen wenig Platz ist).
func FormatCHFRounded(amount float64) string {
	s := FormatCHF(math.Round(amount))
	return strings.TrimSuffix(s, ".00")
}

// FormatTransactionAmount berücksichtigt zusätzlich, ob es sich um eine
// Ausgabe handelt, und zeigt den Betrag dann mit Minus an.
func FormatTransactionAmount(kind string, amount float64) string {
	if kind == "expense" {
		amount = -amount
	}
	return FormatCHF(amount)
}

func pad2(n int64) string {
	if n < 10 {
		return "0" + strconv.FormatInt(n, 10)
	}
	return strconv.FormatInt(n, 10)
}

// Initial liefert den ersten Buchstaben eines Namens in Großschrift (für das
// Avatar-Kreislein in der Kopfzeile).
func Initial(name string) string {
	r, _ := utf8.DecodeRuneInString(strings.TrimSpace(name))
	if r == utf8.RuneError {
		return "?"
	}
	return strings.ToUpper(string(r))
}
