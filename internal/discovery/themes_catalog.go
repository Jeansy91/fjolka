package discovery

import (
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// themeDef is an entry of the built-in theme catalogue.
//
// Terms match genres (the tags of tracks and albums, and the genres of
// artists) by whole words with word prefix: "metal" matches "death metal",
// "nu metal" and "metalcore", "rap" does not match "trap". A phrase matches
// its words in a row. A term ending in "$" needs its last word whole
// ("ska$" does not match "skate punk"). TitleWords match song titles the
// same way; only occasion themes (Christmas) use them. Exclude drops genres
// that match any of its terms. A term written "^...$" matches only a genre
// that consists of exactly its words ("^alternative$" is "alternative" but not
// "alternative metal"; a trailing "music" doesn't count).
//
// A theme is mostly named by a genre noun, so it matches a genre fully only
// when the term is what the genre is (its end: "folk metal" is metal) and
// weakly when it is just a modifier ("folk metal" is hardly folk). Modifier
// marks the themes for which any match counts fully, Weak lists genres that
// count weakly at most.
type themeDef struct {
	Key string
	// Icon is the name in ThemeIcons of the icon that fits the theme.
	Icon       string
	DE, EN     string
	Aliases    []string
	Terms      []string
	TitleWords []string
	Exclude    []string
	Modifier   bool
	Weak       []string
	// YearFrom and YearTo make a decade theme: it matches on the year of the
	// track (or its album) instead of genres.
	YearFrom, YearTo int
	// NoAuto keeps the theme out of the ready-made playlists "For you": it is
	// an occasion or a mood, not a genre of the library.
	NoAuto bool
}

// themeCatalog lists the themes that are offered as suggestions and that
// typed names are resolved to. The order is the order of the suggestions
// (after the priority themes).
var themeCatalog = []themeDef{
	{Key: "metal", Icon: "hand-metal", DE: "Metal", EN: "Metal",
		Aliases: []string{"heavy metal", "metalcore"},
		Terms:   []string{"metal", "thrash", "grindcore", "deathcore", "nwobhm", "rapcore"}},
	{Key: "rock", Icon: "guitar-electric", DE: "Rock", EN: "Rock",
		Aliases: []string{"rockmusik", "classic rock", "hard rock"},
		Terms:   []string{"rock", "grunge", "krautrock", "rock and roll"},
		Weak:    []string{"pop rock"},
		Exclude: []string{"rocksteady"}},
	{Key: "punk", Icon: "skull", DE: "Punk", EN: "Punk",
		Aliases: []string{"punkrock", "hardcore"},
		Terms:   []string{"punk", "punk rock", "hardcore", "oi$"},
		Exclude: []string{"happy hardcore", "hardcore techno", "hardcore hip hop"}},
	{Key: "hiphop", Icon: "boom-box", DE: "Hip-Hop & Rap", EN: "Hip-Hop & Rap",
		Aliases: []string{"hip hop", "hiphop", "rap", "hip-hop", "trap"},
		Terms:   []string{"hip hop", "rap", "trap", "grime", "boom bap"},
		Weak:    []string{"rapcore", "trapcore", "trapstep"}},
	{Key: "deutschrap", Icon: "mic", DE: "Deutschrap", EN: "German rap", Modifier: true,
		Aliases: []string{"deutscher rap", "german rap", "german hip hop", "deutsch rap", "deutscher hip hop"},
		Terms:   []string{"deutschrap", "german rap", "german hip hop", "deutsch rap", "deutscher rap", "deutscher hip hop", "deutsch hip hop"}},
	{Key: "pop", Icon: "star", DE: "Pop", EN: "Pop",
		Aliases: []string{"popmusik", "pop music", "charts"},
		Terms:   []string{"pop", "pop rock", "synthpop", "electropop", "europop", "synth pop"},
		Weak:    []string{"popcore"}},
	{Key: "deutschpop", Icon: "mic-vocal", DE: "Deutschpop & NDW", EN: "German pop & NDW", Modifier: true,
		Aliases: []string{"deutschpop", "deutscher pop", "deutsch pop", "german pop", "ndw", "neue deutsche welle", "deutsche musik", "deutschrock"},
		Terms:   []string{"deutschpop", "deutsch pop", "deutscher pop", "german pop", "ndw", "neue deutsche welle", "deutschrock", "deutscher rock", "german rock"}},
	{Key: "schlager", Icon: "heart", DE: "Schlager", EN: "Schlager", Modifier: true,
		Aliases: []string{"volksmusik", "party schlager", "partyschlager"},
		Terms:   []string{"schlager", "volksmusik", "volkstumlich", "partyschlager", "apres ski", "ballermann"}},
	{Key: "jazz", Icon: "martini", DE: "Jazz", EN: "Jazz",
		Aliases: []string{"swing", "bebop"},
		Terms:   []string{"jazz", "jazz fusion", "bebop", "swing", "bossa nova"},
		Weak:    []string{"new jack swing"}},
	{Key: "blues", Icon: "hat-glasses", DE: "Blues", EN: "Blues",
		Terms: []string{"blues"}},
	{Key: "classical", Icon: "piano", DE: "Klassik", EN: "Classical", Modifier: true,
		Aliases: []string{"klassik", "klassische musik", "classical music", "orchester", "orchestra", "oper", "opera"},
		Terms:   []string{"classical", "klassik$", "klassisch", "opera", "oper$", "baroque", "barock", "orchestral", "symphony", "sinfonie", "kammermusik", "chamber music"}},
	{Key: "electronic", Icon: "audio-waveform", DE: "Elektronisch", EN: "Electronic",
		Aliases: []string{"elektronisch", "electronic", "electronica", "elektro", "electro", "elektronische musik", "edm", "trance", "dubstep", "drum and bass", "drum & bass"},
		Terms:   []string{"electronic$", "electronic dance", "electronica", "elektronisch", "electro$", "electroclash", "techno", "house", "trance", "edm", "drum and bass", "dubstep", "idm", "synthwave"}},
	{Key: "techno", Icon: "speaker", DE: "Techno", EN: "Techno",
		Terms: []string{"techno"}},
	{Key: "house", Icon: "turntable", DE: "House", EN: "House",
		Aliases: []string{"house music", "deep house"},
		Terms:   []string{"house"}},
	{Key: "ambient", Icon: "waves", DE: "Ambient", EN: "Ambient", Modifier: true,
		Aliases: []string{"drone", "new age"},
		Terms:   []string{"ambient", "drone", "new age", "soundscape"}},
	{Key: "lofi", Icon: "headphones", DE: "Lo-Fi", EN: "Lo-Fi", Modifier: true,
		Aliases: []string{"lo fi", "lofi", "lo-fi", "chillhop"},
		Terms:   []string{"lo fi", "chillhop"}},
	{Key: "indie", Icon: "disc-3", DE: "Indie", EN: "Indie", Modifier: true,
		Aliases: []string{"alternative", "indie rock", "shoegaze", "britpop"},
		Terms:   []string{"indie", "^alternative$", "alternative rock", "alternative pop", "shoegaze", "britpop"}},
	{Key: "folk", Icon: "guitar", DE: "Folk", EN: "Folk",
		Aliases: []string{"folk music", "singer songwriter", "liedermacher", "songwriter"},
		Terms:   []string{"folk", "celtic", "singer songwriter", "liedermacher"},
		Weak:    []string{"folktronica"}},
	{Key: "country", Icon: "wheat", DE: "Country", EN: "Country",
		Aliases: []string{"country music", "bluegrass", "americana"},
		Terms:   []string{"country", "bluegrass", "americana"}},
	{Key: "reggae", Icon: "tree-palm", DE: "Reggae", EN: "Reggae",
		Aliases: []string{"ska", "dancehall", "dub"},
		Terms:   []string{"reggae", "ska$", "dancehall", "dub$", "rocksteady"}},
	{Key: "soul", Icon: "flame", DE: "Soul & R&B", EN: "Soul & R&B",
		Aliases: []string{"soul", "rnb", "r&b", "r and b", "rhythm and blues", "motown"},
		Terms:   []string{"soul", "r and b", "rhythm and blues", "motown"},
		Weak:    []string{"soulcore"}},
	{Key: "funk", Icon: "zap", DE: "Funk", EN: "Funk",
		Aliases: []string{"disco funk"},
		Terms:   []string{"funk"}},
	{Key: "latin", Icon: "drum", DE: "Latin", EN: "Latin", Modifier: true,
		Aliases: []string{"latino", "salsa", "reggaeton", "bachata", "lateinamerikanisch", "latin music"},
		Terms:   []string{"latin", "latino", "salsa", "bachata", "reggaeton", "cumbia", "merengue", "samba", "tango", "flamenco"}},
	{Key: "kpop", Icon: "sparkles", DE: "K-Pop", EN: "K-Pop", Modifier: true,
		Aliases: []string{"kpop", "k pop", "korean pop", "koreanisch"},
		Terms:   []string{"k pop", "korean"}},
	{Key: "soundtrack", Icon: "clapperboard", DE: "Soundtrack & Filmmusik", EN: "Soundtrack & film music", Modifier: true,
		Aliases: []string{"soundtrack", "soundtracks", "filmmusik", "film music", "filmmusic", "ost", "score", "movie music", "musical", "musicals", "videospielmusik", "game music"},
		Terms:   []string{"soundtrack", "score$", "film", "movie", "ost$", "musical$", "video game", "videospiel", "game music", "anime"}},
	{Key: "kinderlieder", Icon: "baby", DE: "Kinderlieder", EN: "Children's songs", Modifier: true,
		Aliases: []string{"kinderlieder", "kinderlied", "kindermusik", "kinder", "kids", "kids music", "children", "childrens", "children music", "children songs",
			"childrens songs", "childrens music", "kinder musik", "kinderlieder und kindermusik", "wiegenlieder", "lullaby", "lullabies"},
		Terms: []string{"kinderlieder", "kinderlied", "kindermusik", "kinder", "kids", "children", "nursery", "lullaby", "wiegenlied"}},
	{Key: "christmas", Icon: "tree-pine", DE: "Weihnachten", EN: "Christmas", NoAuto: true, Modifier: true,
		Aliases:    []string{"weihnachten", "weihnachtslieder", "weihnachtsmusik", "weihnacht", "christmas", "christmas songs", "xmas", "advent", "adventszeit", "holiday"},
		Terms:      []string{"christmas", "xmas", "holiday", "weihnacht", "advent"},
		TitleWords: []string{"christmas", "xmas", "weihnacht", "santa$", "jingle bell", "silent night", "stille nacht"}},
	{Key: "party", Icon: "party-popper", DE: "Party", EN: "Party", NoAuto: true, Modifier: true,
		Aliases: []string{"partymusik", "party music", "feiern", "tanzen", "dance", "disco", "tanzmusik"},
		Terms:   []string{"party", "dance$", "disco", "eurodance", "edm", "club", "partyschlager", "apres ski", "ballermann"}},
	{Key: "chill", Icon: "sofa", DE: "Entspannen & Chill", EN: "Chill & relax", NoAuto: true, Modifier: true,
		Aliases: []string{"chill", "chillout", "chill out", "entspannen", "entspannung", "entspannt", "relax", "relaxing", "relaxen", "downtempo", "lounge"},
		Terms:   []string{"chillout", "chill out", "chill", "downtempo", "ambient", "acoustic", "lo fi", "trip hop", "easy listening", "lounge", "new age"}},
	{Key: "workout", Icon: "dumbbell", DE: "Workout & Sport", EN: "Workout & sports", NoAuto: true, Modifier: true,
		Aliases: []string{"workout", "sport", "fitness", "gym", "training", "running", "laufen", "joggen"},
		Terms:   []string{"edm", "hard rock", "metal", "hip hop", "drum and bass", "hardstyle", "hardcore", "trap", "techno", "hard dance"}},
	{Key: "eighties", Icon: "cassette-tape", DE: "80er", EN: "The 80s", NoAuto: true, YearFrom: 1980, YearTo: 1989,
		Aliases: []string{"80er", "80s", "80er jahre", "achtziger", "eighties", "80er jahre musik"}},
	{Key: "nineties", Icon: "gamepad-2", DE: "90er", EN: "The 90s", NoAuto: true, YearFrom: 1990, YearTo: 1999,
		Aliases: []string{"90er", "90s", "90er jahre", "neunziger", "nineties", "90er jahre musik"}},
}

// priorityThemes come first among the suggestions when the library has them.
var priorityThemes = []string{"metal", "kinderlieder"}

// themeByKey returns the catalogue entry with this key.
func themeByKey(key string) (themeDef, bool) {
	for _, d := range themeCatalog {
		if d.Key == key {
			return d, true
		}
	}
	return themeDef{}, false
}

// Name returns the display name of the theme in the language ("de" or "en").
func (d themeDef) Name(lang string) string {
	if lang == "de" {
		return d.DE
	}
	return d.EN
}

// phraseRules rewrite spellings of one genre to a single form after the text
// is split into words.
var phraseRules = []struct{ from, to []string }{
	{[]string{"hiphop"}, []string{"hip", "hop"}},
	{[]string{"lofi"}, []string{"lo", "fi"}},
	{[]string{"kpop"}, []string{"k", "pop"}},
	{[]string{"triphop"}, []string{"trip", "hop"}},
	{[]string{"rnb"}, []string{"r", "and", "b"}},
	{[]string{"r", "n", "b"}, []string{"r", "and", "b"}},
	{[]string{"dnb"}, []string{"drum", "and", "bass"}},
	{[]string{"drumandbass"}, []string{"drum", "and", "bass"}},
	{[]string{"drum", "n", "bass"}, []string{"drum", "and", "bass"}},
	{[]string{"drum", "bass"}, []string{"drum", "and", "bass"}},
	{[]string{"rocknroll"}, []string{"rock", "and", "roll"}},
	{[]string{"rock", "n", "roll"}, []string{"rock", "and", "roll"}},
}

// words splits text into folded words: lower case, no accents, "&" read as
// "and", apostrophes dropped ("children's" is "childrens"), every other
// punctuation is a space ("hip-hop" is "hip hop"); then the spellings in
// phraseRules are unified. A trailing "$" is kept on the last word (the
// whole-word marker of terms).
func words(s string) []string {
	s = textnorm.Fold(s)
	s = strings.NewReplacer("&", " and ", "'", "", "\u2019", "", "`", "", "\u00b4", "").Replace(s)
	ws := strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) && r != '$' })
	var out []string
	for i := 0; i < len(ws); {
		matched := false
		for _, rule := range phraseRules {
			if i+len(rule.from) <= len(ws) && equalWords(ws[i:i+len(rule.from)], rule.from) {
				out = append(out, rule.to...)
				i += len(rule.from)
				matched = true
				break
			}
		}
		if !matched {
			out = append(out, ws[i])
			i++
		}
	}
	return out
}

func equalWords(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}

// term is a normalised term: words, the last one with its mode.
type term struct {
	words []string
	whole bool // the last word must match whole, not as a prefix
	exact bool // the term must be the whole genre
}

func newTerm(s string) (term, bool) {
	ws := words(s)
	if len(ws) == 0 {
		return term{}, false
	}
	t := term{words: ws, exact: strings.HasPrefix(s, "^") && strings.HasSuffix(s, "$")}
	last := ws[len(ws)-1]
	if strings.HasSuffix(last, "$") {
		t.whole = true
		last = strings.TrimSuffix(last, "$")
	}
	if last == "" {
		ws = ws[:len(ws)-1]
		if len(ws) == 0 {
			return term{}, false
		}
		t.words = ws
		return t, true
	}
	t.words = append(append([]string(nil), ws[:len(ws)-1]...), last)
	return t, true
}

func newTerms(list []string) []term {
	var out []term
	for _, s := range list {
		if t, ok := newTerm(s); ok {
			out = append(out, t)
		}
	}
	return out
}

// matches reports whether the term occurs in the words: its words in a row,
// the first ones whole, the last one as a prefix (or whole); an exact term
// only when the genre consists of nothing else.
func (t term) matches(ws []string) bool {
	_, ok := t.find(ws)
	return ok
}

// find is matches that also tells where the last occurrence of the term ends
// (the index after its last word).
func (t term) find(ws []string) (end int, ok bool) {
	n := len(t.words)
	if t.exact && len(genreHead(ws)) != n {
		return 0, false
	}
	for i := len(ws) - n; i >= 0; i-- {
		ok := true
		for j, w := range t.words {
			g := ws[i+j]
			if j < n-1 || t.whole {
				ok = g == w
			} else {
				ok = strings.HasPrefix(g, w)
			}
			if !ok {
				break
			}
		}
		if ok {
			return i + n, true
		}
	}
	return 0, false
}

// genreHead is a genre without a trailing "music": "folk metal music" is "folk
// metal", so that its last word says what it is.
func genreHead(ws []string) []string {
	for len(ws) > 1 && (ws[len(ws)-1] == "music" || ws[len(ws)-1] == "musik") {
		ws = ws[:len(ws)-1]
	}
	return ws
}

func anyMatches(terms []term, ws []string) bool {
	for _, t := range terms {
		if t.matches(ws) {
			return true
		}
	}
	return false
}

// genreSeparators split a genre tag that holds several genres. Not "&":
// "drum & bass" and "r&b" are one genre each.
func genreSeparator(r rune) bool {
	return r == ';' || r == ',' || r == '/' || r == '|' || r == 0
}

// splitGenres returns the genres of a tag: "Metal; Thrash Metal" gives
// "metal" and "thrash metal" (trimmed, lower case).
func splitGenres(s string) []string {
	var out []string
	for _, p := range strings.FieldsFunc(s, genreSeparator) {
		if p = strings.Join(strings.Fields(strings.ToLower(p)), " "); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// freeStop are words of a typed theme that carry no genre.
var freeStop = map[string]bool{
	"the": true, "and": true, "und": true, "music": true, "musik": true, "songs": true, "song": true, "lieder": true,
	"lied": true, "playlist": true, "mix": true, "von": true, "der": true, "die": true, "das": true, "mit": true,
	"for": true, "fur": true, "my": true, "meine": true, "best": true, "beste": true, "hits": true, "hit": true,
}

// theme is a resolved query: what to match.
type theme struct {
	// Key is the catalogue key, "" for a free-text theme.
	Key   string
	Query string
	// Terms match genres; Words are the fallback of a free-text theme whose
	// whole phrase matches nothing.
	Terms   []term
	Words   []term
	Title   []term
	Exclude []term
	// modifier and weak are Modifier and Weak of the catalogue; a typed theme
	// is a niche of its own, so every match of it counts fully.
	modifier bool
	weak     []term
	// TitleSQL is the regular expression of Title for PostgreSQL ("" if none).
	TitleSQL         string
	YearFrom, YearTo int
	def              themeDef
}

// resolveTheme turns what a person typed into a theme: a catalogue entry
// when the text is its name or an alias (or, from four letters on, the start
// of one); else a free-text theme that matches the words as genres.
func resolveTheme(query string) theme {
	query = strings.Join(strings.Fields(query), " ")
	ws := words(query)
	key := strings.Join(ws, " ")
	if key != "" {
		for _, d := range themeCatalog {
			if themeNamed(d, key) {
				return themeFromDef(d, query)
			}
		}
		if len(key) >= 4 {
			for _, d := range themeCatalog {
				if themePrefixed(d, key) {
					return themeFromDef(d, query)
				}
			}
		}
	}
	return freeTheme(query)
}

// freeTheme is the theme of a typed text that is no catalogue entry: the
// whole text is the term, and, if that matches nothing, each of its words.
func freeTheme(query string) theme {
	query = strings.Join(strings.Fields(query), " ")
	ws := words(query)
	th := theme{Query: query, modifier: true}
	if t, ok := newTerm(query); ok {
		th.Terms = []term{t}
	}
	for _, w := range ws {
		if len(w) >= 3 && !freeStop[w] && len(ws) > 1 {
			th.Words = append(th.Words, term{words: []string{w}})
		}
	}
	return th
}

func themeNamed(d themeDef, key string) bool {
	if strings.Join(words(d.DE), " ") == key || strings.Join(words(d.EN), " ") == key {
		return true
	}
	for _, a := range d.Aliases {
		if strings.Join(words(a), " ") == key {
			return true
		}
	}
	return false
}

func themePrefixed(d themeDef, key string) bool {
	for _, s := range append([]string{d.DE, d.EN}, d.Aliases...) {
		if strings.HasPrefix(strings.Join(words(s), " "), key) {
			return true
		}
	}
	return false
}

// themeFromDef builds the theme of a catalogue entry.
func themeFromDef(d themeDef, query string) theme {
	th := theme{Key: d.Key, Query: query, def: d, Terms: newTerms(d.Terms), Title: newTerms(d.TitleWords),
		Exclude: newTerms(d.Exclude), modifier: d.Modifier, weak: newTerms(d.Weak), YearFrom: d.YearFrom, YearTo: d.YearTo}
	th.TitleSQL = titleRegexp(th.Title)
	return th
}

// titleRegexp builds the PostgreSQL regular expression for title keywords:
// each starts at a word start; whole-word terms end at a word end.
func titleRegexp(ts []term) string {
	var parts []string
	for _, t := range ts {
		var b strings.Builder
		for i, w := range t.words {
			if i > 0 {
				b.WriteString(`[^a-z0-9]+`)
			}
			b.WriteString(w) // words are letters and digits only
		}
		if t.whole {
			b.WriteString(`\M`)
		}
		parts = append(parts, b.String())
	}
	if len(parts) == 0 {
		return ""
	}
	return `\m(` + strings.Join(parts, "|") + `)`
}

// titleCase upper-cases the first letter of each word: "thrash metal" is "Thrash Metal".
func titleCase(s string) string {
	ws := strings.Fields(s)
	for i, w := range ws {
		r := []rune(w)
		r[0] = unicode.ToUpper(r[0])
		ws[i] = string(r)
	}
	return strings.Join(ws, " ")
}
