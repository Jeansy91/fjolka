package artwork

import (
	"context"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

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

// Albums searches the catalogue for an album and returns the covers of the
// results that match the artist and title, in the order Apple ranks them
// (at most six). It returns nothing when nothing matches.
func (a *Apple) Albums(ctx context.Context, artist, title string) ([]Candidate, error) {
	if !a.Enabled() || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	q := url.Values{
		"term": {appleTerm(artist, title)}, "media": {"music"}, "entity": {"album"},
		"limit": {strconv.Itoa(appleSearchLimit)}, "country": {a.country},
	}
	var r struct {
		Results []appleResult `json:"results"`
	}
	// The endpoint may answer as text/javascript; getJSON decodes regardless.
	if err := getJSON(ctx, a.http, a.ua, a.base+"/search?"+q.Encode(), &r); err != nil {
		return nil, err
	}
	return a.candidates(r.Results, artist, title), nil
}

func (a *Apple) candidates(results []appleResult, artist, title string) []Candidate {
	var out []Candidate
	seen := map[string]bool{}
	for _, res := range results {
		if res.ArtworkURL100 == "" || !appleMatches(res, artist, title) {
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

// appleTerm is the search term: artist and title, or the title alone when the
// artist name is only symbols ("†††"), which Apple's search can't use.
func appleTerm(artist, title string) string {
	if !hasWords(artist) {
		return title
	}
	return artist + " " + title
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

func appleMatches(r appleResult, artist, title string) bool {
	return appleArtistMatches(r.ArtistName, artist) && sameTitle(r.CollectionName, title)
}
