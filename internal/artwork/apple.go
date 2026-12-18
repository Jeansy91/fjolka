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
	// appleArtistLimit is how many artists the artist search asks for.
	appleArtistLimit = 5
	// appleLookupLimit is how many albums one artist lookup asks for.
	appleLookupLimit = 200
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
	WrapperType    string `json:"wrapperType"`
	ArtistID       int64  `json:"artistId"`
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

// maxAppleSearches caps the HTTP requests one lookup makes.
const maxAppleSearches = 5

// Albums searches the catalogue for an album and returns the covers of the
// results that match the artist (or its MusicBrainz sort name, "" if unknown)
// and title, in the order Apple ranks them (at most six). Several steps are
// tried one after another (see appleSteps) until one has matching results.
// It returns nothing when nothing matches.
func (a *Apple) Albums(ctx context.Context, artist, sortName, title string) ([]Candidate, error) {
	return a.albums(ctx, artist, sortName, title, nil)
}

type appleResponse struct {
	ResultCount int           `json:"resultCount"`
	Results     []appleResult `json:"results"`
}

func (a *Apple) get(ctx context.Context, path string, q url.Values) (appleResponse, error) {
	var r appleResponse
	// The endpoint may answer as text/javascript; getJSON decodes regardless.
	err := getJSON(ctx, a.http, a.ua, a.base+path+"?"+q.Encode(), &r)
	return r, err
}

func (a *Apple) albums(ctx context.Context, artist, sortName, title string, log *slog.Logger) ([]Candidate, error) {
	if !a.Enabled() || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	info := func(step, key, val string, r appleResponse, matched int) {
		if log != nil {
			log.Info("apple music search", "step", step, key, logsafe.Clean(val), "resultCount", r.ResultCount, "results", len(r.Results), "matched", matched)
		}
	}
	requests := 0
	for _, st := range appleSteps(artist, sortName, title) {
		cost := 1
		if st.artist {
			cost = 2
		}
		if requests+cost > maxAppleSearches {
			continue
		}
		if !st.artist {
			requests++
			r, err := a.get(ctx, "/search", url.Values{
				"term": {st.term}, "media": {"music"}, "entity": {"album"},
				"limit": {strconv.Itoa(appleSearchLimit)}, "country": {a.country},
			})
			if err != nil {
				return nil, err
			}
			out := a.candidates(r.Results, artist, sortName, title)
			info("search", "term", st.term, r, len(out))
			if len(out) > 0 {
				return out, nil
			}
			continue
		}
		requests++
		r, err := a.get(ctx, "/search", url.Values{
			"term": {st.term}, "media": {"music"}, "entity": {"musicArtist"},
			"limit": {strconv.Itoa(appleArtistLimit)}, "country": {a.country},
		})
		if err != nil {
			return nil, err
		}
		id := appleArtistID(r.Results, artist, sortName)
		info("artist", "term", st.term, r, int(min(id, 1)))
		if id == 0 {
			continue
		}
		requests++
		idStr := strconv.FormatInt(id, 10)
		r, err = a.get(ctx, "/lookup", url.Values{
			"id": {idStr}, "entity": {"album"}, "limit": {strconv.Itoa(appleLookupLimit)}, "country": {a.country},
		})
		if err != nil {
			return nil, err
		}
		out := a.candidates(r.Results, artist, sortName, title)
		info("lookup", "id", idStr, r, len(out))
		if len(out) > 0 {
			return out, nil
		}
	}
	return nil, nil
}

// appleArtistID picks the artist to look up from an artist search: the first
// artist whose name matches exactly (equal, or equal to the part in
// parentheses, "††† (Crosses)" for "Crosses"). Names that merely contain the
// name ("Three Crosses") are rejected. It returns 0 when none fits.
func appleArtistID(results []appleResult, artist, sortName string) int64 {
	var names []string
	for _, n := range []string{artist, sortName} {
		if hasWords(n) {
			names = append(names, n)
		}
	}
	isArtist := func(r appleResult) bool {
		return (r.WrapperType == "" || r.WrapperType == "artist") && r.ArtistID != 0
	}
	// The library's own name wins, also when it is only symbols: "†††"
	// picks "††† (Crosses)" over a plain "Crosses" listed by the search.
	if strings.TrimSpace(artist) != "" {
		same := func(r appleResult) bool {
			return strings.TrimSpace(r.ArtistName) == strings.TrimSpace(artist) ||
				hasWords(artist) && nameKey(r.ArtistName) == nameKey(artist)
		}
		paren := func(r appleResult) bool { return appleParenMatches(r.ArtistName, artist) }
		for _, match := range []func(appleResult) bool{same, paren} {
			for _, r := range results {
				if isArtist(r) && match(r) {
					return r.ArtistID
				}
			}
		}
	}
	for _, n := range names {
		for _, r := range results {
			if isArtist(r) && (nameKey(r.ArtistName) == nameKey(n) || appleParenMatches(r.ArtistName, n)) {
				return r.ArtistID
			}
		}
	}
	return 0
}

func (a *Apple) candidates(results []appleResult, artist, sortName, title string) []Candidate {
	var out []Candidate
	seen := map[string]bool{}
	for _, res := range results {
		if res.WrapperType == "artist" || res.ArtworkURL100 == "" || !appleMatches(res, artist, sortName, title) {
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

// appleStep is one way to look for an album: a text search for term, or (artist
// set) an artist search for term followed by a lookup of that artist's albums.
type appleStep struct {
	term   string
	artist bool
}

// appleSteps lists the steps to try, in order and without repeated search
// terms: artist and title (skipped when the artist has no letters or digits,
// which Apple's search can't use), the artist lookup (searched by the artist,
// or by the sort name when the artist has no words), sort name and title (when
// known and different), the title alone with punctuation turned into spaces,
// and that title without edition qualifiers.
func appleSteps(artist, sortName, title string) []appleStep {
	var out []appleStep
	seen := map[string]bool{}
	add := func(t string) {
		t = strings.TrimSpace(t)
		if t == "" || seen[strings.ToLower(t)] {
			return
		}
		seen[strings.ToLower(t)] = true
		out = append(out, appleStep{term: t})
	}
	if hasWords(artist) {
		add(artist + " " + title)
	}
	switch {
	case hasWords(artist):
		out = append(out, appleStep{term: strings.TrimSpace(artist), artist: true})
	case hasWords(sortName):
		out = append(out, appleStep{term: strings.TrimSpace(sortName), artist: true})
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
