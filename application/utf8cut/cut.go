// Package utf8cut shortens text to a number of bytes without splitting a character, for the
// reasons and names kept in columns and events of bounded size.
package utf8cut

import "unicode/utf8"

// Bytes returns text cut to at most limit bytes, ending on a whole character.
func Bytes(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	cut := max(limit, 0)
	for cut > 0 && !utf8.RuneStart(text[cut]) {
		cut--
	}
	return text[:cut]
}
