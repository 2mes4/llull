package engine

import (
	"regexp"
	"strings"
	"unicode"

	"golang.org/x/text/runes"
	"golang.org/x/text/transform"
	"golang.org/x/text/unicode/norm"
)

var nonAlphaNum = regexp.MustCompile(`[^\p{L}\p{N}\s]`)

// tokenize normalitza un text (minúscules, sense diacrítics, sense puntuació)
// i el descompon en tokens separats per espais. És la base de la indexació i la
// cerca: els mateixos tokens s'apliquen a documents i a queries.
func tokenize(text string) []string {
	text = strings.ToLower(text)
	text = removeDiacritics(text)
	text = nonAlphaNum.ReplaceAllString(text, " ")
	tokens := strings.Fields(text)
	return tokens
}

// removeDiacritics treu els accents (NFD + eliminar marques Mn + NFC) perquè
// "fotomatón" i "fotómaton" coincideixin a la cerca.
func removeDiacritics(text string) string {
	t := transform.Chain(norm.NFD, runes.Remove(runes.In(unicode.Mn)), norm.NFC)
	result, _, _ := transform.String(t, text)
	return result
}
