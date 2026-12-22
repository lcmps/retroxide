package appearance

import "testing"

func TestIsFontAcceptsExactlyTheListedFonts(t *testing.T) {
	for _, font := range []string{FontPixel, FontUbuntu, FontSystem} {
		if !IsFont(font) {
			t.Errorf("IsFont(%q) = false", font)
		}
	}
	for _, font := range []string{"", "Pixel", "comic-sans"} {
		if IsFont(font) {
			t.Errorf("IsFont(%q) = true", font)
		}
	}
}

func TestIsThemeAcceptsExactlyTheListedThemes(t *testing.T) {
	for _, theme := range Themes() {
		if !IsTheme(theme) {
			t.Errorf("IsTheme(%q) = false", theme)
		}
	}
	for _, theme := range []string{"", "Classic", "neon", "ff7", "ff7-", "FF7-mako"} {
		if IsTheme(theme) {
			t.Errorf("IsTheme(%q) = true", theme)
		}
	}
}
