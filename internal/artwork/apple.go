package artwork

import (
	"context"
	"log/slog"
	"net/http"
	"net/url"
	"regexp"
	"slices"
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

// DefaultAppleCountry lists the stores searched when none are configured, in
// order: many albums are only sold in some of them.
const DefaultAppleCountry = "us,de,gb,fr"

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
	base      string
	countries []string
	ua        string
	http      *http.Client
}

// NewApple creates the client; baseURL empty means the public service.
// countries is a comma-separated list of two-letter store codes, searched in
// order; empty means DefaultAppleCountry.
func NewApple(baseURL, countries, version string) *Apple {
	if baseURL == "" {
		baseURL = DefaultAppleURL
	}
	stores := appleStores(countries)
	if len(stores) == 0 {
		stores = appleStores(DefaultAppleCountry)
	}
	return &Apple{base: strings.TrimRight(baseURL, "/"), countries: stores, ua: userAgent(version), http: newHTTP(20 * time.Second)}
}

// appleStores splits a comma-separated store list, lower case, without
// duplicates.
func appleStores(list string) []string {
	var out []string
	for _, c := range strings.Split(list, ",") {
		if c = strings.ToLower(strings.TrimSpace(c)); c != "" && !slices.Contains(out, c) {
			out = append(out, c)
		}
	}
	return out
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

const (
	// maxAppleSearches caps the HTTP requests made in the first store.
	maxAppleSearches = 5
	// maxAppleRequests caps the HTTP requests of one lookup over all stores
	// (Apple allows about 20 per minute and IP address).
	maxAppleRequests = 10
)

// Albums searches the catalogue for an album and returns the covers of the
// results that match the artist (or its MusicBrainz sort name, "" if unknown)
// and title, in the order Apple ranks them (at most six). The stores are asked
// one after another until one has matching results. In the first one several
// steps are tried (see appleSteps); in the following ones only the artist's
// album list when the artist's ID is known already (it is the same in every
// store), else the first title search and the artist search.
// It returns nothing when nothing matches, and an error only when no store
// could be searched to the end.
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

// appleLookup is the state of one lookup over the stores.
type appleLookup struct {
	a                       *Apple
	artist, sortName, title string
	log                     *slog.Logger
	// artistID is the Apple ID of the artist once a store has found it.
	artistID int64
	requests int
}

func (l *appleLookup) info(store, step, key, val string, r appleResponse, matched int) {
	if l.log != nil {
		l.log.Info("apple music search", "country", store, "step", step, key, logsafe.Clean(val),
			"resultCount", r.ResultCount, "results", len(r.Results), "matched", matched)
	}
}

// albumList asks for the known artist's albums in a store.
func (l *appleLookup) albumList(ctx context.Context, store string) ([]Candidate, error) {
	l.requests++
	id := strconv.FormatInt(l.artistID, 10)
	r, err := l.a.get(ctx, "/lookup", url.Values{
		"id": {id}, "entity": {"album"}, "limit": {strconv.Itoa(appleLookupLimit)}, "country": {store},
	})
	if err != nil {
		return nil, err
	}
	out := appleCandidates(r.Results, l.artist, l.sortName, l.title, store)
	l.info(store, "lookup", "id", id, r, len(out))
	return out, nil
}

// search runs the steps in one store until one has matching results, without
// going over limit requests in total.
func (l *appleLookup) search(ctx context.Context, store string, steps []appleStep, limit int) ([]Candidate, error) {
	for _, st := range steps {
		cost := 1
		if st.artist {
			cost = 2
		}
		if l.requests+cost > limit {
			continue
		}
		l.requests++
		if !st.artist {
			r, err := l.a.get(ctx, "/search", url.Values{
				"term": {st.term}, "media": {"music"}, "entity": {"album"},
				"limit": {strconv.Itoa(appleSearchLimit)}, "country": {store},
			})
			if err != nil {
				return nil, err
			}
			out := appleCandidates(r.Results, l.artist, l.sortName, l.title, store)
			l.info(store, "search", "term", st.term, r, len(out))
			if len(out) > 0 {
				return out, nil
			}
			continue
		}
		r, err := l.a.get(ctx, "/search", url.Values{
			"term": {st.term}, "media": {"music"}, "entity": {"musicArtist"},
			"limit": {strconv.Itoa(appleArtistLimit)}, "country": {store},
		})
		if err != nil {
			return nil, err
		}
		id := appleArtistID(r.Results, l.artist, l.sortName)
		l.info(store, "artist", "term", st.term, r, int(min(id, 1)))
		if id == 0 {
			continue
		}
		l.artistID = id
		out, err := l.albumList(ctx, store)
		if err != nil || len(out) > 0 {
			return out, err
		}
	}
	return nil, nil
}

// followUpSteps are the steps of the stores after the first one while the
// artist is unknown: the first title search and the artist search.
func followUpSteps(steps []appleStep) []appleStep {
	var out []appleStep
	text := false
	for _, st := range steps {
		if st.artist {
			out = append(out, st)
		} else if !text {
			out, text = append(out, st), true
		}
	}
	return out
}

func (a *Apple) albums(ctx context.Context, artist, sortName, title string, log *slog.Logger) ([]Candidate, error) {
	if !a.Enabled() || strings.TrimSpace(title) == "" {
		return nil, nil
	}
	l := &appleLookup{a: a, artist: artist, sortName: sortName, title: title, log: log}
	steps := appleSteps(artist, sortName, title)
	answered := false
	var firstErr error
	for i, store := range a.countries {
		before := l.requests
		var out []Candidate
		var err error
		switch {
		case i == 0:
			out, err = l.search(ctx, store, steps, maxAppleSearches)
		case l.requests >= maxAppleRequests:
		case l.artistID != 0:
			out, err = l.albumList(ctx, store)
		default:
			out, err = l.search(ctx, store, followUpSteps(steps), maxAppleRequests)
		}
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			if log != nil {
				log.Warn("apple music store failed", "country", store, "err", logsafe.Err(err))
			}
			continue
		}
		if len(out) > 0 {
			return out, nil
		}
		answered = answered || l.requests > before
	}
	if answered {
		return nil, nil
	}
	return nil, firstErr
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

// appleCandidates turns the matching results of a store into candidates. The
// artist's own releases come before ones matched across a various artists
// credit.
func appleCandidates(results []appleResult, artist, sortName, title, store string) []Candidate {
	var direct, other []appleResult
	for _, res := range results {
		if res.WrapperType == "artist" || res.ArtworkURL100 == "" || !appleMatches(res, artist, sortName, title) {
			continue
		}
		if isVariousArtists(res.ArtistName) == isVariousArtists(artist) {
			direct = append(direct, res)
		} else {
			other = append(other, res)
		}
	}
	var out []Candidate
	seen := map[string]bool{}
	for _, res := range append(direct, other...) {
		key := appleSize.ReplaceAllLiteralString(res.ArtworkURL100, "")
		if seen[key] {
			continue
		}
		seen[key] = true
		c := Candidate{
			Source: SourceApple, URL: appleImage(res.ArtworkURL100, 3000), PreviewURL: appleImage(res.ArtworkURL100, 600),
			Country: strings.ToUpper(store),
		}
		c.ID = MakeID(SourceApple, c.URL)
		if len(res.ReleaseDate) >= 10 {
			c.Date = res.ReleaseDate[:10]
		}
		if name := strings.TrimSpace(res.CollectionName); !strings.EqualFold(name, strings.TrimSpace(title)) {
			c.Disambiguation = name
		}
		// Apple tells the edition of the audio, not what the picture shows.
		c.edited = res.Explicitness == "cleaned"
		out = append(out, c)
		if len(out) >= maxApple {
			break
		}
	}
	return out
}

// variousArtists are the names (as nameKey) that compilations are credited
// to, in the library or in one of Apple's stores.
var variousArtists = map[string]bool{
	"various artists": true, "various": true, "va": true, "v a": true,
	"verschiedene interpreten": true, "verschiedene": true, "verschiedene kunstler": true,
	"multi interpretes": true, "artistes divers": true,
	"varios artistas": true, //nolint:misspell // Spanish and, with accent, Portuguese
	"artisti vari":    true, "diverse artiesten": true,
}

// isVariousArtists reports whether a name stands for "various artists". It is
// false for an empty name.
func isVariousArtists(name string) bool { return variousArtists[nameKey(name)] }

// exactTitle reports whether two titles are the same apart from punctuation,
// accents and edition qualifiers.
func exactTitle(a, b string) bool {
	k := nameKey(stripEdition(a))
	return k != "" && k == nameKey(stripEdition(b))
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
// and that title without edition qualifiers. A self-titled album is searched
// by the name once; a compilation (various artists) by its title only.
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
	if isVariousArtists(artist) {
		add(plainWords(title))
		add(plainWords(stripEdition(title)))
		return out
	}
	// "Name Name" finds less than the name alone.
	withTitle := func(name string) string {
		if nameKey(name) == nameKey(title) {
			return name
		}
		return name + " " + title
	}
	if hasWords(artist) {
		add(withTitle(artist))
	}
	switch {
	case hasWords(artist):
		out = append(out, appleStep{term: strings.TrimSpace(artist), artist: true})
	case hasWords(sortName):
		out = append(out, appleStep{term: strings.TrimSpace(sortName), artist: true})
	}
	if hasWords(sortName) && nameKey(sortName) != nameKey(artist) {
		add(withTitle(sortName))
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
// sort name, "Crosses" for "†††") and the album title. Compilations are
// credited differently from store to store and may be filed under a DJ or
// curator: there an exactly equal title is enough.
func appleMatches(r appleResult, artist, sortName, title string) bool {
	if isVariousArtists(artist) {
		if isVariousArtists(r.ArtistName) {
			return sameTitle(r.CollectionName, title)
		}
		return exactTitle(r.CollectionName, title)
	}
	artistOK := appleArtistMatches(r.ArtistName, artist) ||
		hasWords(sortName) && (sameArtist(r.ArtistName, sortName) || appleParenMatches(r.ArtistName, sortName))
	return artistOK && sameTitle(r.CollectionName, title) ||
		isVariousArtists(r.ArtistName) && exactTitle(r.CollectionName, title)
}

// words turns text into a space-padded, folded string so phrases can be
// found as whole words.
func words(s string) string {
	s = textnorm.Fold(s)
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}
