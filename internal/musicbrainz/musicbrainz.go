// Package musicbrainz is a small client for the MusicBrainz web service (WS/2).
//
// It only offers what Fjolka needs: release, release group, recording and artist search, the genres of an artist,
// a release lookup with its tracks, and the release groups of an artist. Requests are paced to the configured rate (one per
// second on the public server) and retried with a back-off when the server
// answers 503 or 429. A local mirror can be used by changing the base URL
// and disabling the rate limit.
package musicbrainz

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/httppace"
)

// VariousArtistsID is MusicBrainz' fixed ID of the special artist for
// compilations.
const VariousArtistsID = "89ad4ac3-39f7-470e-963a-56509c546377"

// DefaultURL is the public MusicBrainz server.
const DefaultURL = "https://musicbrainz.org"

var (
	// ErrNotFound means MusicBrainz doesn't know the ID.
	ErrNotFound = errors.New("musicbrainz: not found")
	// ErrUnavailable means the server stayed busy or failed after all retries.
	ErrUnavailable = errors.New("musicbrainz: server unavailable")
)

// Options configure a Client.
type Options struct {
	// BaseURL of the server; empty means the public one.
	BaseURL string
	// Interval is the minimum time between two requests. Zero disables
	// the limit (for a local mirror). The public server allows one per second.
	Interval time.Duration
	// Version is shown in the User-Agent.
	Version string
	// Timeout for a single request; default 30 seconds.
	Timeout time.Duration
	// Retries is how often a 503/429 answer is retried; default 4.
	Retries int
	// Backoff is the wait before the first retry when the server sends no
	// Retry-After; it doubles each time. Default 2 seconds.
	Backoff time.Duration
}

// Client talks to one MusicBrainz server. It is safe for concurrent use;
// all callers share the rate limit.
type Client struct {
	base    string
	ua      string
	http    *http.Client
	retries int
	backoff time.Duration
	// interactiveTimeout limits one attempt of an interactive request.
	interactiveTimeout time.Duration

	pacer httppace.Pacer
}

// maxRetryWait caps a Retry-After header so a bad value can't stall a job.
const maxRetryWait = 2 * time.Minute

// The limits for requests a person waits for (httppace.Interactive).
const (
	interactiveRetries   = 4
	interactiveBackoff   = time.Second
	interactiveRetryWait = 5 * time.Second
	// interactiveTotalWait is the most all pauses of one request add up to.
	interactiveTotalWait = 12 * time.Second
	interactiveTimeout   = 10 * time.Second
)

func New(o Options) *Client {
	if o.BaseURL == "" {
		o.BaseURL = DefaultURL
	}
	if o.Version == "" {
		o.Version = "dev"
	}
	if o.Timeout <= 0 {
		o.Timeout = 30 * time.Second
	}
	if o.Retries <= 0 {
		o.Retries = 4
	}
	if o.Backoff <= 0 {
		o.Backoff = 2 * time.Second
	}
	return &Client{
		base:    strings.TrimRight(o.BaseURL, "/"),
		ua:      httppace.UserAgent(o.Version),
		http:    &http.Client{Timeout: o.Timeout},
		retries: o.Retries,
		backoff: o.Backoff,
		pacer:   httppace.Pacer{Interval: o.Interval},

		interactiveTimeout: interactiveTimeout,
	}
}

// UserAgent is the identification sent with every request.
func (c *Client) UserAgent() string { return c.ua }

// Credit is one name of an artist credit.
type Credit struct {
	Name       string `json:"name"`
	JoinPhrase string `json:"joinphrase"`
	Artist     Artist `json:"artist"`
}

type Artist struct {
	ID             string `json:"id"`
	Name           string `json:"name"`
	SortName       string `json:"sort-name"`
	Disambiguation string `json:"disambiguation"`
	Type           string `json:"type"`
	// Score is the search ranking, 0 to 100. Only set in search results.
	Score int `json:"score"`
	// Aliases come with search results and ArtistWithLinks.
	Aliases []Alias `json:"aliases"`
	// Relations are the links to other sites; only set by ArtistWithLinks.
	Relations []Relation `json:"relations"`
}

// Relation is a link from an entity to another site. For URL relations Type
// is for example "wikidata", "wikipedia" or "official homepage".
type Relation struct {
	Type string `json:"type"`
	URL  struct {
		Resource string `json:"resource"`
	} `json:"url"`
}

type Alias struct {
	Name     string `json:"name"`
	SortName string `json:"sort-name"`
	// Type is for example "Artist name" or "Legal name"; may be empty.
	Type string `json:"type"`
	// Ended is true for a name no longer in use. Begin and End may be partial
	// dates or empty.
	Ended bool   `json:"ended"`
	Begin string `json:"begin"`
	End   string `json:"end"`
}

// UnmarshalJSON also reads "begin-date" and "end-date", which search results
// use instead of the "begin" and "end" of lookups.
func (a *Alias) UnmarshalJSON(b []byte) error {
	type plain Alias
	var v struct {
		plain
		BeginDate string `json:"begin-date"`
		EndDate   string `json:"end-date"`
	}
	if err := json.Unmarshal(b, &v); err != nil {
		return err
	}
	*a = Alias(v.plain)
	a.Begin = cmp.Or(a.Begin, v.BeginDate)
	a.End = cmp.Or(a.End, v.EndDate)
	return nil
}

type ReleaseGroup struct {
	ID          string `json:"id"`
	Title       string `json:"title"`
	PrimaryType string `json:"primary-type"`
	// SecondaryTypes are for example "Compilation" or "Live".
	SecondaryTypes []string `json:"secondary-types"`
	// FirstReleaseDate may be partial: "1997", "1997-05" or "1997-05-21".
	FirstReleaseDate string   `json:"first-release-date"`
	Disambiguation   string   `json:"disambiguation"`
	ArtistCredit     []Credit `json:"artist-credit"`
	// Score is the search ranking, 0 to 100. Only set in search results.
	Score int `json:"score"`
	// Rating is the average vote, only set when asked for (browse by artist).
	Rating *Rating `json:"rating"`
}

// Rating is the vote of the MusicBrainz community, Value from 0 to 5.
type Rating struct {
	Value *float64 `json:"value"`
	Votes int      `json:"votes-count"`
}

// Year returns the year of the first release, or 0 if it is unknown.
func (g ReleaseGroup) Year() int {
	if len(g.FirstReleaseDate) < 4 {
		return 0
	}
	y, err := strconv.Atoi(g.FirstReleaseDate[:4])
	if err != nil {
		return 0
	}
	return y
}

type Recording struct {
	ID           string   `json:"id"`
	Title        string   `json:"title"`
	Length       int      `json:"length"` // milliseconds, 0 if unknown
	ArtistCredit []Credit `json:"artist-credit"`
	// Video says the recording is a video.
	Video bool `json:"video"`
	// ISRCs come with a release lookup.
	ISRCs ISRCs `json:"isrcs"`
	// The rest only comes with search results.
	// Score is the search ranking, 0 to 100.
	Score            int    `json:"score"`
	FirstReleaseDate string `json:"first-release-date"`
	// Releases are the releases the recording is on, each with its release group.
	Releases []Release `json:"releases"`
}

// Track is a track on a medium of a release. Its ID is the "release track" ID.
type Track struct {
	ID           string    `json:"id"`
	Position     int       `json:"position"`
	Number       string    `json:"number"`
	Title        string    `json:"title"`
	Length       int       `json:"length"`
	ArtistCredit []Credit  `json:"artist-credit"`
	Recording    Recording `json:"recording"`
}

// ISRCs are the codes of a recording. Lookups list them as strings, search
// results may wrap each in an object.
type ISRCs []string

// UnmarshalJSON reads both forms.
func (l *ISRCs) UnmarshalJSON(b []byte) error {
	var raw []json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		return err
	}
	*l = nil
	for _, r := range raw {
		var s string
		if json.Unmarshal(r, &s) != nil {
			var o struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(r, &o); err != nil {
				return err
			}
			s = o.ID
		}
		if s != "" {
			*l = append(*l, s)
		}
	}
	return nil
}

// LabelInfo is a label of a release with the catalog number it gave it.
type LabelInfo struct {
	CatalogNumber string `json:"catalog-number"`
	Label         *Label `json:"label"`
}

// Label is a record label.
type Label struct {
	Name string `json:"name"`
}

type Medium struct {
	// Title is the name of the disc, if it has one.
	Title      string  `json:"title"`
	Position   int     `json:"position"`
	Format     string  `json:"format"`
	TrackCount int     `json:"track-count"`
	Tracks     []Track `json:"tracks"`
	// Pregap is a hidden track before the first one, DataTracks are those of
	// the data part of a CD; both are not among Tracks.
	Pregap     *Track  `json:"pregap"`
	DataTracks []Track `json:"data-tracks"`
}

// IsVideo reports whether the format of the medium holds nothing but video.
// "DVD" and "Blu-ray" may hold audio; there only Recording.Video tells.
func (m Medium) IsVideo() bool {
	switch f := strings.ToLower(m.Format); f {
	case "dvd-video", "vhs", "vcd", "svcd", "hd-dvd", "umd", "betamax":
		return true
	default:
		return strings.HasPrefix(f, "laserdisc")
	}
}

type Release struct {
	ID      string `json:"id"`
	Title   string `json:"title"`
	Status  string `json:"status"`
	Date    string `json:"date"`
	Country string `json:"country"`
	// Disambiguation tells editions apart, e.g. "clean" or "explicit".
	Disambiguation string `json:"disambiguation"`
	Packaging      string `json:"packaging"`
	// Barcode and LabelInfo come with a release lookup (and search results).
	Barcode   string      `json:"barcode"`
	LabelInfo []LabelInfo `json:"label-info"`
	// CoverArt says whether the Cover Art Archive has images for the release.
	CoverArt     CoverArt     `json:"cover-art-archive"`
	Score        int          `json:"score"` // search results only
	TrackCount   int          `json:"track-count"`
	ArtistCredit []Credit     `json:"artist-credit"`
	ReleaseGroup ReleaseGroup `json:"release-group"`
	Media        []Medium     `json:"media"`
}

// CoverArt is the "cover-art-archive" summary of a release.
type CoverArt struct {
	Artwork bool `json:"artwork"`
	Front   bool `json:"front"`
	Back    bool `json:"back"`
	Count   int  `json:"count"`
}

// Year returns the release year, or 0 if the date is missing.
func (r Release) Year() int {
	if len(r.Date) < 4 {
		return 0
	}
	y, err := strconv.Atoi(r.Date[:4])
	if err != nil {
		return 0
	}
	return y
}

// Tracks returns the total number of tracks over all media.
func (r Release) Tracks() int {
	if r.TrackCount > 0 {
		return r.TrackCount
	}
	n := 0
	for _, m := range r.Media {
		n += m.TrackCount
	}
	return n
}

// Songs returns the number of tracks that are no videos, as far as known. A
// release of nothing but videos counts all its tracks.
func (r Release) Songs() int {
	n := 0
	for _, m := range r.Media {
		switch {
		case m.IsVideo():
		case len(m.Tracks) == 0:
			n += m.TrackCount
		default:
			for _, t := range m.Tracks {
				if !t.Recording.Video {
					n++
				}
			}
		}
	}
	if n == 0 {
		return r.Tracks()
	}
	return n
}

// HasVideos reports whether the release has a video medium or recording.
func (r Release) HasVideos() bool {
	for _, m := range r.Media {
		if m.IsVideo() {
			return true
		}
		for _, t := range m.Tracks {
			if t.Recording.Video {
				return true
			}
		}
	}
	return false
}

// CreditName joins the names of an artist credit as MusicBrainz shows them,
// for example "Daft Punk" or "Jay-Z & Kanye West".
func CreditName(cs []Credit) string {
	var b strings.Builder
	for _, c := range cs {
		name := c.Name
		if name == "" {
			name = c.Artist.Name
		}
		b.WriteString(name)
		b.WriteString(c.JoinPhrase)
	}
	return b.String()
}

// SearchReleases runs a Lucene query against the release index, for example
// `release:"OK Computer" AND artist:"Radiohead"`.
func (c *Client) SearchReleases(ctx context.Context, query string, limit int) ([]Release, error) {
	var out struct {
		Releases []Release `json:"releases"`
	}
	if err := c.get(ctx, "/ws/2/release", search(query, limit), &out); err != nil {
		return nil, err
	}
	return out.Releases, nil
}

// SearchRecordings runs a Lucene query against the recording index, for
// example `recording:"Karma Police" AND artist:"Radiohead"`. Each hit lists
// the releases it appears on.
func (c *Client) SearchRecordings(ctx context.Context, query string, limit int) ([]Recording, error) {
	var out struct {
		Recordings []Recording `json:"recordings"`
	}
	if err := c.get(ctx, "/ws/2/recording", search(query, limit), &out); err != nil {
		return nil, err
	}
	return out.Recordings, nil
}

// ErrBadISRC means a string is no ISRC (12 letters and digits).
var ErrBadISRC = errors.New("musicbrainz: invalid ISRC")

// RecordingsByISRC finds the recordings that carry an ISRC, each with the
// releases (and release groups) it appears on. It asks the search index
// (field "isrc") instead of the /ws/2/isrc/{isrc} lookup, because only the
// search answer lists releases with their release groups in one request.
// Dashes and case are ignored; an unknown ISRC gives an empty list.
func (c *Client) RecordingsByISRC(ctx context.Context, isrc string) ([]Recording, error) {
	isrc = strings.ToUpper(strings.ReplaceAll(strings.TrimSpace(isrc), "-", ""))
	if len(isrc) != 12 {
		return nil, ErrBadISRC
	}
	for _, r := range isrc {
		if (r < 'A' || r > 'Z') && (r < '0' || r > '9') {
			return nil, ErrBadISRC
		}
	}
	return c.SearchRecordings(ctx, "isrc:"+isrc, 25)
}

// SearchArtists runs a Lucene query against the artist index.
func (c *Client) SearchArtists(ctx context.Context, query string, limit int) ([]Artist, error) {
	var out struct {
		Artists []Artist `json:"artists"`
	}
	if err := c.get(ctx, "/ws/2/artist", search(query, limit), &out); err != nil {
		return nil, err
	}
	return out.Artists, nil
}

// SearchReleaseGroups runs a Lucene query against the release group index,
// for example `releasegroup:"OK Computer" AND artist:"Radiohead"`.
func (c *Client) SearchReleaseGroups(ctx context.Context, query string, limit int) ([]ReleaseGroup, error) {
	var out struct {
		ReleaseGroups []ReleaseGroup `json:"release-groups"`
	}
	if err := c.get(ctx, "/ws/2/release-group", search(query, limit), &out); err != nil {
		return nil, err
	}
	return out.ReleaseGroups, nil
}

// maxBrowsePages limits paging through the release groups of one artist.
const maxBrowsePages = 10

// ReleaseGroupsOfArtist lists the release groups of an artist (albums, EPs,
// singles and the rest) with their types, first release date and artist
// credit. It pages through at most 1,000 release groups, 100 per request.
// Unknown artist IDs give ErrNotFound.
func (c *Client) ReleaseGroupsOfArtist(ctx context.Context, artistMBID string) ([]ReleaseGroup, error) {
	const limit = 100
	var all []ReleaseGroup
	for page := 0; page < maxBrowsePages; page++ {
		q := url.Values{
			"artist": {artistMBID}, "inc": {"artist-credits ratings"},
			"limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(page * limit)},
		}
		var out struct {
			Count         int            `json:"release-group-count"`
			ReleaseGroups []ReleaseGroup `json:"release-groups"`
		}
		if err := c.get(ctx, "/ws/2/release-group", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.ReleaseGroups...)
		if len(out.ReleaseGroups) < limit || len(all) >= out.Count {
			break
		}
	}
	return all, nil
}

// ReleaseGroupByID looks up one release group with its artist credit. It
// returns ErrNotFound for unknown IDs.
func (c *Client) ReleaseGroupByID(ctx context.Context, mbid string) (*ReleaseGroup, error) {
	q := url.Values{"inc": {"artist-credits"}}
	var g ReleaseGroup
	if err := c.get(ctx, "/ws/2/release-group/"+url.PathEscape(mbid), q, &g); err != nil {
		return nil, err
	}
	return &g, nil
}

// ArtistByID looks up an artist by ID. It returns ErrNotFound for unknown IDs.
func (c *Client) ArtistByID(ctx context.Context, mbid string) (*Artist, error) {
	var a Artist
	if err := c.get(ctx, "/ws/2/artist/"+url.PathEscape(mbid), url.Values{}, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Release looks up a release with its media, tracks, recordings, artist
// credits, release group, labels and ISRCs. It returns ErrNotFound for unknown IDs.
func (c *Client) Release(ctx context.Context, mbid string) (*Release, error) {
	q := url.Values{"inc": {"recordings+artist-credits+release-groups+labels+isrcs"}}
	var r Release
	if err := c.get(ctx, "/ws/2/release/"+url.PathEscape(mbid), q, &r); err != nil {
		return nil, err
	}
	return &r, nil
}

// ArtistWithLinks looks up an artist with its URL relations (Wikidata,
// Wikipedia, homepage) and its aliases. It returns ErrNotFound for unknown IDs; MusicBrainz
// redirects merged IDs itself.
func (c *Client) ArtistWithLinks(ctx context.Context, mbid string) (*Artist, error) {
	q := url.Values{"inc": {"url-rels+aliases"}}
	var a Artist
	if err := c.get(ctx, "/ws/2/artist/"+url.PathEscape(mbid), q, &a); err != nil {
		return nil, err
	}
	return &a, nil
}

// Genre is a genre or tag of an artist; Count is how many people voted for it.
type Genre struct {
	Name  string `json:"name"`
	Count int    `json:"count"`
}

// maxArtistGenres is how many genres ArtistGenres returns.
const maxArtistGenres = 15

// ArtistGenres looks up the genres of an artist, most voted first (at most
// 15). When MusicBrainz has no genres for the artist, its tags with at least
// one vote stand in. It returns ErrNotFound for unknown IDs.
func (c *Client) ArtistGenres(ctx context.Context, mbid string) ([]Genre, error) {
	q := url.Values{"inc": {"genres+tags"}}
	var a struct {
		Genres []Genre `json:"genres"`
		Tags   []Genre `json:"tags"`
	}
	if err := c.get(ctx, "/ws/2/artist/"+url.PathEscape(mbid), q, &a); err != nil {
		return nil, err
	}
	list := a.Genres
	if len(list) == 0 {
		for _, t := range a.Tags {
			if t.Count >= 1 {
				list = append(list, t)
			}
		}
	}
	sort.SliceStable(list, func(i, j int) bool { return list[i].Count > list[j].Count })
	if len(list) > maxArtistGenres {
		list = list[:maxArtistGenres]
	}
	return list, nil
}

// maxGroupPages limits paging through the releases of one release group.
const maxGroupPages = 5

// ReleasesOfGroup lists the releases of a release group (editions, countries,
// formats), with their status, date, country, disambiguation and whether the
// Cover Art Archive has a front image. It pages through at most 500 releases.
func (c *Client) ReleasesOfGroup(ctx context.Context, groupMBID string) ([]Release, error) {
	return c.releasesOfGroup(ctx, groupMBID, "")
}

// ReleasesOfGroupWithMedia is ReleasesOfGroup with the media of each release
// (format and number of tracks per disc, without the tracks themselves) and
// the artist credit. The importer uses it to tell editions apart.
func (c *Client) ReleasesOfGroupWithMedia(ctx context.Context, groupMBID string) ([]Release, error) {
	return c.releasesOfGroup(ctx, groupMBID, "media+artist-credits")
}

func (c *Client) releasesOfGroup(ctx context.Context, groupMBID, inc string) ([]Release, error) {
	const limit = 100
	var all []Release
	for page := 0; page < maxGroupPages; page++ {
		q := url.Values{"release-group": {groupMBID}, "limit": {strconv.Itoa(limit)}, "offset": {strconv.Itoa(page * limit)}}
		if inc != "" {
			q.Set("inc", inc)
		}
		var out struct {
			Count    int       `json:"release-count"`
			Releases []Release `json:"releases"`
		}
		if err := c.get(ctx, "/ws/2/release", q, &out); err != nil {
			return nil, err
		}
		all = append(all, out.Releases...)
		if len(out.Releases) < limit || len(all) >= out.Count {
			break
		}
	}
	return all, nil
}

// maxTrackPages limits paging through releases with their tracks, of which
// MusicBrainz sends far fewer per page than asked for.
const maxTrackPages = 10

// ReleasesOfGroupWithTracks is ReleasesOfGroupWithMedia with the tracks and
// their recordings. complete is false when not every release could be read.
func (c *Client) ReleasesOfGroupWithTracks(ctx context.Context, groupMBID string) (releases []Release, complete bool, err error) {
	for range maxTrackPages {
		q := url.Values{
			"release-group": {groupMBID}, "inc": {"media+recordings+artist-credits"},
			"limit": {"100"}, "offset": {strconv.Itoa(len(releases))},
		}
		var out struct {
			Count    int       `json:"release-count"`
			Releases []Release `json:"releases"`
		}
		if err := c.get(ctx, "/ws/2/release", q, &out); err != nil {
			return nil, false, err
		}
		releases = append(releases, out.Releases...)
		if len(releases) >= out.Count {
			return releases, true, nil
		}
		if len(out.Releases) == 0 {
			break
		}
	}
	return releases, false, nil
}

func search(query string, limit int) url.Values {
	return url.Values{"query": {query}, "limit": {strconv.Itoa(limit)}}
}

// Quote makes s safe to use inside a quoted Lucene phrase.
func Quote(s string) string {
	s = strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s)
	return `"` + strings.ToValidUTF8(s, "") + `"`
}

// get requests path and decodes the answer into out. Interactive requests
// (httppace.Interactive) give up sooner than background ones. With a Memory in
// ctx (Remember) a kept answer costs no request.
func (c *Client) get(ctx context.Context, path string, q url.Values, out any) error {
	q.Set("fmt", "json")
	// "inc" uses + as a separator; Encode would turn it into %2B.
	raw := strings.ReplaceAll(q.Encode(), "%2B", "+")
	u := c.base + path + "?" + raw

	mem, _ := ctx.Value(memoryKey{}).(*Memory)
	var body *[]byte
	if mem != nil {
		if kept, ok := mem.get(u); ok {
			if kept == nil {
				return ErrNotFound
			}
			return json.Unmarshal(kept, out)
		}
		body = new([]byte)
	}

	retries, wait, maxWait := c.retries, c.backoff, maxRetryWait
	var timeout, budget, waited time.Duration
	if httppace.IsInteractive(ctx) {
		retries, wait, maxWait = min(retries, interactiveRetries), min(wait, interactiveBackoff), interactiveRetryWait
		timeout, budget = c.interactiveTimeout, interactiveTotalWait
	}
	for attempt := 0; ; attempt++ {
		if err := c.pacer.Wait(ctx); err != nil {
			return err
		}
		status, text, after, err := c.attempt(ctx, u, timeout, out, body)
		if err != nil || status == http.StatusOK {
			list := q.Has("query") || q.Has("offset")
			if err == nil && mem != nil && (!list || !nothingFound(*body)) {
				mem.put(u, *body)
			}
			return err
		}
		switch status {
		case http.StatusNotFound:
			if mem != nil {
				mem.put(u, nil)
			}
			return ErrNotFound
		case http.StatusServiceUnavailable, http.StatusTooManyRequests:
		default:
			return fmt.Errorf("musicbrainz: %s", text)
		}
		// The longer of Retry-After and the growing back-off: a busy server
		// often says "1" for much longer than that.
		d := min(max(after, wait), maxWait)
		if attempt >= retries || (budget > 0 && waited+d > budget) {
			return fmt.Errorf("%w: %s", ErrUnavailable, text)
		}
		waited += d
		wait *= 2
		select {
		case <-time.After(d):
		case <-ctx.Done():
			return ctx.Err()
		}
	}
}

// attempt sends one request and decodes a 200 answer into out. timeout, if
// positive, limits this attempt alone. keep, if not nil, gets the raw body.
func (c *Client) attempt(ctx context.Context, u string, timeout time.Duration, out any, keep *[]byte) (status int, text string, after time.Duration, err error) {
	actx := ctx
	if timeout > 0 {
		var cancel context.CancelFunc
		actx, cancel = context.WithTimeout(ctx, timeout)
		defer cancel()
	}
	// failed keeps the attempt's own deadline from looking like the caller's.
	failed := func(what string, err error) error {
		switch {
		case ctx.Err() != nil:
			return ctx.Err()
		case actx.Err() != nil:
			return fmt.Errorf("musicbrainz: no answer within %s", timeout)
		}
		return fmt.Errorf("musicbrainz: %s%w", what, err)
	}
	req, err := http.NewRequestWithContext(actx, http.MethodGet, u, nil)
	if err != nil {
		return 0, "", 0, err
	}
	req.Header.Set("User-Agent", c.ua)
	req.Header.Set("Accept", "application/json")
	res, err := c.http.Do(req)
	if err != nil {
		return 0, "", 0, failed("", err)
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusOK {
		r := io.LimitReader(res.Body, 16<<20)
		if keep != nil {
			if *keep, err = io.ReadAll(r); err != nil {
				return 0, "", 0, failed("read answer: ", err)
			}
			r = bytes.NewReader(*keep)
		}
		if err := json.NewDecoder(r).Decode(out); err != nil {
			return 0, "", 0, failed("decode answer: ", err)
		}
	} else {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
	}
	return res.StatusCode, res.Status, httppace.RetryAfter(res.Header.Get("Retry-After")), nil
}
