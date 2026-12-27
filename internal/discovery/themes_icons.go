package discovery

import (
	"fmt"
	"slices"
	"sync"

	"github.com/jeansy91/fjolka/internal/library"
)

// Icons of theme playlists. Every theme has an icon that fits it: the one of
// its catalogue entry, or one found from the words of the typed text. A person
// can pick another one for their own themes.

// ThemeIcons are the icons the web app can draw, in the order it offers them.
var ThemeIcons = []string{
	"music", "headphones", "radio", "mic", "mic-vocal", "guitar", "guitar-electric", "piano", "keyboard-music",
	"drum", "boom-box", "turntable", "speaker", "disc-3", "cassette-tape", "audio-waveform", "hand-metal",
	"skull", "zap", "flame", "star", "sparkles", "heart", "crown", "sun", "moon", "cloud-rain", "snowflake",
	"waves", "mountain", "trees", "tree-pine", "tree-palm", "wheat", "flower-2", "bird", "cat", "ghost",
	"coffee", "beer", "martini", "party-popper", "dumbbell", "bike", "car", "rocket", "globe", "book-open",
	"gamepad-2", "clapperboard", "castle", "baby", "sofa", "hat-glasses",
}

// defaultThemeIcon is the icon of a theme nothing else fits.
const defaultThemeIcon = "music"

// iconKeywords give moods and occasions their icon, German and English. The
// terms are matched like genre terms (see themeDef); the first hit wins.
var iconKeywords = []struct {
	icon  string
	terms []string
}{
	{"sun", []string{"summer", "sommer"}},
	{"snowflake", []string{"winter"}},
	{"cloud-rain", []string{"rain$", "rainy", "regen"}},
	{"cloud-rain", []string{"sad$", "sadness", "traurig", "melanchol"}},
	// Not the prefix "night": "nightcore" is a genre.
	{"moon", []string{"sleep", "schlaf", "einschlaf", "night$", "nights$", "nacht"}},
	{"car", []string{"car$", "auto$", "autofahrt", "roadtrip", "driving"}},
	{"heart", []string{"love$", "liebe", "romant"}},
	{"piano", []string{"piano", "klavier"}},
	{"ghost", []string{"halloween", "gothic", "horror"}},
	{"tree-palm", []string{"beach", "strand", "urlaub"}},
	{"coffee", []string{"morning", "morgen", "coffee", "kaffee"}},
	{"book-open", []string{"focus", "konzentr", "study", "lernen"}},
	{"gamepad-2", []string{"gaming", "video game"}},
	{"castle", []string{"medieval", "mittelalter"}},
	{"globe", []string{"world", "weltmusik"}},
	{"trees", []string{"nature$", "natur$", "wald"}},
	{"rocket", []string{"space$", "weltraum"}},
}

// genericIconThemes are the catalogue entries whose terms also cover more
// specific genres ("punk rock", "indie pop", "tech house"), so they are asked
// last, in this order.
var genericIconThemes = []string{"electronic", "rock", "pop"}

type iconRule struct {
	icon  string
	terms []term
}

// iconRules are the keywords and then the genre terms of the catalogue, with
// their terms normalised once.
var iconRules = sync.OnceValue(func() []iconRule {
	var out []iconRule
	for _, k := range iconKeywords {
		out = append(out, iconRule{k.icon, newTerms(k.terms)})
	}
	for _, d := range themeCatalog {
		if !d.NoAuto && !slices.Contains(genericIconThemes, d.Key) {
			out = append(out, iconRule{d.Icon, newTerms(d.Terms)})
		}
	}
	for _, key := range genericIconThemes {
		if d, ok := themeByKey(key); ok {
			out = append(out, iconRule{d.Icon, newTerms(d.Terms)})
		}
	}
	return out
})

// themeIcon is the icon that fits the theme: that of the catalogue entry with
// this key, else one found from the words of the typed text.
func themeIcon(key, query string) string {
	if d, ok := themeByKey(key); ok {
		return d.Icon
	}
	ws := words(query)
	for _, r := range iconRules() {
		if anyMatches(r.terms, ws) {
			return r.icon
		}
	}
	return defaultThemeIcon
}

// checkThemeIcon accepts a name of ThemeIcons or "" (the fitting icon).
func checkThemeIcon(icon string) error {
	if icon != "" && !slices.Contains(ThemeIcons, icon) {
		return fmt.Errorf("%w: unknown icon", library.ErrBadRequest)
	}
	return nil
}
