package appearance

// Interface colour themes. Classic is the default: dark panels with blue controls. The FF7 themes
// draw panels as gradient windows with a bevelled silver frame, in the style of classic JRPG
// menus; each uses a different window colour.
const (
	ThemeClassic  = "classic"
	ThemeLight    = "light"
	ThemePhosphor = "phosphor"
	ThemeAmber    = "amber"

	ThemeFF7Classic  = "ff7-classic"
	ThemeFF7Mako     = "ff7-mako"
	ThemeFF7Crimson  = "ff7-crimson"
	ThemeFF7Amethyst = "ff7-amethyst"
	ThemeFF7Midnight = "ff7-midnight"
	ThemeFF7Gold     = "ff7-gold"
)

var themes = []string{
	ThemeClassic, ThemeLight, ThemePhosphor, ThemeAmber,
	ThemeFF7Classic, ThemeFF7Mako, ThemeFF7Crimson, ThemeFF7Amethyst, ThemeFF7Midnight, ThemeFF7Gold,
}

// Themes lists every interface theme in display order.
func Themes() []string {
	return append([]string(nil), themes...)
}

// IsTheme reports whether value names an interface theme.
func IsTheme(value string) bool {
	for _, theme := range themes {
		if value == theme {
			return true
		}
	}
	return false
}
