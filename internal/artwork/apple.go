package artwork

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// DefaultAppleURL is the iTunes Search API, which serves Apple Music
// artwork without a key.
const DefaultAppleURL = "https://itunes.apple.com"

// DefaultAppleCountry is the store searched when none is configured.
const DefaultAppleCountry = "us"

const (
	appleSearchLimit = 25
	// maxApple is how many candidates one search yields.
	maxApple = 6
)

// Apple is a client for the Apple Music catalogue (iTunes Search API). It
// needs no key and no MusicBrainz match. It is only used by the manual cover
// picker, never by the automatic artwork job: the matching is by name and the
// pictures are not tied to a release, so an admin has to look at them.
//
// A nil *Apple means the source is switched off.
type Apple struct {
	base    string
	country string
	ua      string
	http    *http.Client
}

// NewApple creates the client; baseURL empty means the public service and
// country empty means DefaultAppleCountry (a two-letter store code).
func NewApple(baseURL, country, version string) *Apple {
	if baseURL == "" {
		baseURL = DefaultAppleURL
	}
	country = strings.ToLower(strings.TrimSpace(country))
	if country == "" {
		country = DefaultAppleCountry
	}
	return &Apple{base: strings.TrimRight(baseURL, "/"), country: country, ua: userAgent(version), http: newHTTP(20 * time.Second)}
}

// Enabled reports whether the source is switched on.
func (a *Apple) Enabled() bool { return a != nil }

type appleResult struct {
	CollectionName string `json:"collectionName"`
	ArtistName     string `json:"artistName"`
	ArtworkURL100  string `json:"artworkUrl100"`
	Explicitness   string `json:"collectionExplicitness"`
	ReleaseDate    string `json:"releaseDate"`
}

// appleSize is the trailing size segment of an artwork URL, e.g.
// "/100x100bb.jpg".
var appleSize = regexp.MustCompile(`/\d+x\d+[a-z]{0,2}\.(jpg|jpeg|png|webp)$`)

// appleImage returns the artwork URL at the given edge length. Apple serves
// at most the size of the uploaded source image. URLs without a size segment
// are returned as they are.
func appleImage(u string, edge int) string {
	e := strconv.Itoa(edge)
	size := "/" + e + "x" + e + "bb.jpg"
	if appleSize.MatchString(u) {
		return appleSize.ReplaceAllLiteralString(u, size)
	}
	return u
}

// maxAppleSearches caps the requests one lookup makes.
const maxAppleSearches = 3

// Albums searches the catalogue for an album and returns the covers of the
// results that match the artist (or its MusicBrainz sort name, "" if unknown)
// and title, in the order Apple ranks them (at most six). Several search terms
// are tried one after another (see appleTerms) until one has matching
// results. It returns nothing when nothing matches.
func (a *Apple) Albums(ctx context.Context, artist, sortName, title string) ([]Candidate, error) {
	return a.albums(ctx, artist, sortName, title, nil)
}

func (a *Apple) albums(ctx context.Context, artist, sortName, title string, log *slog.Logger) ([]Candidate, error) {
	if !a.Enabled() || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	for _, term := range appleTerms(artist, sortName, title) {
		q := url.Values{
			"term": {term}, "media": {"music"}, "entity": {"album"},
			"limit": {strconv.Itoa(appleSearchLimit)}, "country": {a.country},
		}
		var r struct {
			ResultCount int           `json:"resultCount"`
			Results     []appleResult `json:"results"`
		}
		// The endpoint may answer as text/javascript; getJSON decodes regardless.
		if err := getJSON(ctx, a.http, a.ua, a.base+"/search?"+q.Encode(), &r); err != nil {
			return nil, err
		}
		out := a.candidates(r.Results, artist, sortName, title)
		if log != nil {
			log.Info("apple music search", "term", logsafe.Clean(term), "resultCount", r.ResultCount, "results", len(r.Results), "matched", len(out))
		}
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, nil
}

func (a *Apple) candidates(results []appleResult, artist, sortName, title string) []Candidate {
	var out []Candidate
	seen := map[string]bool{}
	for _, res := range results {
		if res.ArtworkURL100 == "" || !appleMatches(res, artist, sortName, title) {
			continue
		}
		key := appleSize.ReplaceAllLiteralString(res.ArtworkURL100, "")
		if seen[key] {
			continue
		}
		seen[key] = true
		c := Candidate{
			Source: SourceApple, URL: appleImage(res.ArtworkURL100, 3000), PreviewURL: appleImage(res.ArtworkURL100, 600),
			Country: strings.ToUpper(a.country),
		}
		c.ID = MakeID(SourceApple, c.URL)
		if len(res.ReleaseDate) >= 10 {
			c.Date = res.ReleaseDate[:10]
		}
		if name := strings.TrimSpace(res.CollectionName); !strings.EqualFold(name, strings.TrimSpace(title)) {
			c.Disambiguation = name
		}
		switch res.Explicitness {
		case "cleaned":
			t := true
			c.Clean = &t
		case "explicit":
			f := false
			c.Clean = &f
		}
		out = append(out, c)
		if len(out) >= maxApple {
			break
		}
	}
	return out
}

// editionTail matches what stores append to a title: a trailing group in
// parentheses or brackets ("(Deluxe Edition)", "[Remastered]") or a dash
// qualifier (" - Single", " - EP", " - 2011 Remaster").
var editionTail = regexp.MustCompile(`(?i)(\s*[(\[][^()\[\]]*[)\]]|\s+-\s+(single|ep|[^-]*(edition|deluxe|remaster|version|expanded|anniversary|bonus)[^-]*))\s*$`)

// stripEdition removes trailing edition qualifiers from a title.
func stripEdition(s string) string {
	for {
		t := strings.TrimSpace(editionTail.ReplaceAllString(s, ""))
		if t == s || t == "" {
			return s
		}
		s = t
	}
}

// nameKey folds a name to lowercase words, so punctuation and accents don't
// matter. Names without letters or digits ("†††") fall back to plain folding.
func nameKey(s string) string {
	if k := strings.TrimSpace(words(s)); k != "" {
		return k
	}
	return textnorm.Fold(s)
}

// sameTitle reports whether two album titles name the same album: equal,
// equal without edition qualifiers, or one starts with the other at a word
// boundary.
func sameTitle(a, b string) bool {
	ka, kb := nameKey(a), nameKey(b)
	if ka == "" || kb == "" {
		return false
	}
	if ka == kb {
		return true
	}
	if sa, sb := nameKey(stripEdition(a)), nameKey(stripEdition(b)); sa != "" && sa == sb {
		return true
	}
	return strings.HasPrefix(ka, kb+" ") || strings.HasPrefix(kb, ka+" ")
}

// sameArtist reports whether two artist names are equal or one contains the
// other ("Kendrick Lamar" and "Kendrick Lamar & SZA").
func sameArtist(a, b string) bool {
	ka, kb := nameKey(a), nameKey(b)
	if ka == "" || kb == "" {
		return false
	}
	return ka == kb || strings.Contains(" "+ka+" ", " "+kb+" ") || strings.Contains(" "+kb+" ", " "+ka+" ")
}

// hasWords reports whether s has any letter or digit.
func hasWords(s string) bool { return strings.TrimSpace(words(s)) != "" }

// plainWords turns punctuation into spaces and keeps the letters and digits
// as written ("Goodnight, God Bless." becomes "Goodnight God Bless").
func plainWords(s string) string {
	return strings.Join(strings.FieldsFunc(s, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), " ")
}

// appleTerms lists the search terms to try, in order, at most
// maxAppleSearches and without repeats: artist and title (skipped when the
// artist has no letters or digits, which Apple's search can't use), sort name
// and title (when known and different), the title alone with punctuation
// turned into spaces, and that title without edition qualifiers.
func appleTerms(artist, sortName, title string) []string {
	var out []string
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || len(out) >= maxAppleSearches {
			return
		}
		for _, o := range out {
			if strings.EqualFold(o, t) {
				return
			}
		}
		out = append(out, t)
	}
	if hasWords(artist) {
		add(artist + " " + title)
	}
	if hasWords(sortName) && nameKey(sortName) != nameKey(artist) {
		add(sortName + " " + title)
	}
	add(plainWords(title))
	add(plainWords(stripEdition(title)))
	return out
}

// parenTail splits "††† (Crosses)" into "†††" and "Crosses".
var parenTail = regexp.MustCompile(`^(.*?)\s*[(\[]([^()\[\]]*)[)\]]\s*$`)

// appleArtistMatches compares Apple's artist name with the library's. An
// artist without letters or digits matches anything, so the title decides.
// "††† (Crosses)" matches both "†††" and "Crosses".
func appleArtistMatches(apple, lib string) bool {
	if !hasWords(lib) || sameArtist(apple, lib) {
		return true
	}
	return appleParenMatches(apple, lib)
}

func appleParenMatches(apple, lib string) bool {
	if m := parenTail.FindStringSubmatch(apple); m != nil {
		for _, part := range m[1:] {
			if k := nameKey(part); k != "" && k == nameKey(lib) {
				return true
			}
		}
		return strings.TrimSpace(m[1]) == strings.TrimSpace(lib)
	}
	return false
}

// appleMatches checks an Apple result against the library's artist (or its
// sort name, "Crosses" for "†††") and the album title.
func appleMatches(r appleResult, artist, sortName, title string) bool {
	artistOK := appleArtistMatches(r.ArtistName, artist) ||
		hasWords(sortName) && (sameArtist(r.ArtistName, sortName) || appleParenMatches(r.ArtistName, sortName))
	return artistOK && sameTitle(r.CollectionName, title)
}
