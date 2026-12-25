package playlistimport

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/acquisition"
	"github.com/jeansy91/fjolka/internal/logsafe"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// lookupTTL is how long an answer of MusicBrainz is reused; an empty
	// answer is asked again sooner.
	lookupTTL      = 30 * 24 * time.Hour
	lookupEmptyTTL = 7 * 24 * time.Hour
	// minNameScore is the lowest MusicBrainz search score of a recording found
	// by artist and title.
	minNameScore = 85
	// nameDurationFar is how far a recording found by name may differ in length.
	nameDurationFar = 15000
	// maxAttempts is how often a lookup may fail before the song counts as not found.
	maxAttempts = 3
)

// errMBDown means MusicBrainz didn't answer; the song is tried again later.
var errMBDown = errors.New("musicbrainz is not reachable")

// recInfo is a MusicBrainz recording with the album it is shown with. It is
// what the lookup cache keeps.
type recInfo struct {
	MBID       string   `json:"mbid"`
	Title      string   `json:"title"`
	ArtistKeys []string `json:"artists"`
	LengthMs   int      `json:"length"`
	Score      int      `json:"score"`
	// Tier is the releaseTier of the chosen release (0 = official album).
	Tier     int  `json:"tier"`
	Explicit bool `json:"explicit"`
	// Group is nil when MusicBrainz lists no release of the recording.
	Group *acquisition.Album `json:"group,omitempty"`
}

var (
	cleanEdition    = regexp.MustCompile(`(?i)\b(clean|edited|censored|radio edit)\b`)
	explicitEdition = regexp.MustCompile(`(?i)\bexplicit\b`)
)

// recInfoOf summarises a search hit. The album is the best release by
// the rules of the song search (official album before single before the rest,
// then the earliest), but clean editions are left out when there is any other
// and explicit editions win ties: the owner always prefers explicit.
func recInfoOf(r musicbrainz.Recording) recInfo {
	info := recInfo{MBID: strings.ToLower(r.ID), Title: r.Title, LengthMs: r.Length, Score: r.Score}
	for _, c := range r.ArtistCredit {
		name := cmp.Or(c.Name, c.Artist.Name)
		if k := textnorm.ArtistKey(name); k != "" {
			info.ArtistKeys = append(info.ArtistKeys, k)
		}
	}
	if k := textnorm.ArtistKey(musicbrainz.CreditName(r.ArtistCredit)); k != "" {
		info.ArtistKeys = append(info.ArtistKeys, k)
	}
	rels := make([]musicbrainz.Release, 0, len(r.Releases))
	for _, rel := range r.Releases {
		if rel.ReleaseGroup.ID != "" {
			rels = append(rels, rel)
		}
	}
	if len(rels) == 0 {
		return info
	}
	unclean := make([]musicbrainz.Release, 0, len(rels))
	for _, rel := range rels {
		if !cleanEdition.MatchString(rel.Disambiguation) {
			unclean = append(unclean, rel)
		}
	}
	if len(unclean) > 0 {
		rels = unclean
	}
	slices.SortStableFunc(rels, func(a, b musicbrainz.Release) int {
		if c := cmp.Compare(acquisition.ReleaseTier(a), acquisition.ReleaseTier(b)); c != 0 {
			return c
		}
		ea, eb := explicitEdition.MatchString(a.Disambiguation), explicitEdition.MatchString(b.Disambiguation)
		if ea != eb {
			if ea {
				return -1
			}
			return 1
		}
		switch {
		case a.Date == b.Date:
			return 0
		case a.Date == "":
			return 1
		case b.Date == "":
			return -1
		}
		return cmp.Compare(a.Date, b.Date)
	})
	rel := rels[0]
	g := rel.ReleaseGroup
	if len(g.ArtistCredit) == 0 {
		g.ArtistCredit = r.ArtistCredit
	}
	if g.FirstReleaseDate == "" {
		g.FirstReleaseDate = cmp.Or(rel.Date, r.FirstReleaseDate)
	}
	a := acquisition.AlbumOfGroup(g)
	info.Group, info.Tier, info.Explicit = &a, acquisition.ReleaseTier(rel), explicitEdition.MatchString(rel.Disambiguation)
	return info
}

func recInfos(recs []musicbrainz.Recording) []recInfo {
	out := make([]recInfo, 0, len(recs))
	seen := map[string]bool{}
	for _, r := range recs {
		i := recInfoOf(r)
		if i.MBID == "" || seen[i.MBID] {
			continue
		}
		seen[i.MBID] = true
		out = append(out, i)
	}
	return out
}

// cacheGet reads a cached answer.
func (s *Service) cacheGet(ctx context.Context, key string) ([]recInfo, bool, error) {
	var raw []byte
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT result, fetched_at FROM playlist_import_lookups WHERE key = $1`, key).Scan(&raw, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, err
	}
	var list []recInfo
	if json.Unmarshal(raw, &list) != nil {
		return nil, false, nil
	}
	ttl := lookupTTL
	if len(list) == 0 {
		ttl = lookupEmptyTTL
	}
	if s.now().Sub(at) > ttl {
		return nil, false, nil
	}
	return list, true, nil
}

func (s *Service) cachePut(ctx context.Context, key string, list []recInfo) error {
	if list == nil {
		list = []recInfo{}
	}
	raw, err := json.Marshal(list)
	if err != nil {
		return err
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO playlist_import_lookups (key, result, fetched_at) VALUES ($1, $2, $3)
		ON CONFLICT (key) DO UPDATE SET result = excluded.result, fetched_at = excluded.fetched_at`, key, raw, s.now())
	return err
}

// mbFailed turns a failed MusicBrainz call into errMBDown (or the context's error).
func (s *Service) mbFailed(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.log.Warn("musicbrainz lookup for a playlist import failed", "err", logsafe.Err(err))
	return errMBDown
}

// The keys of the lookup cache. SearchAgain removes entries by them, so they
// are built here only.
func isrcKey(isrc string) string { return "isrc:" + isrc }

func nameKey(artist, title string) string {
	return "rec:" + textnorm.ArtistKey(artist) + "|" + textnorm.SongKey(searchTitle(title))
}

// searchTitle is the title MusicBrainz is asked for.
func searchTitle(title string) string { return cmp.Or(textnorm.CleanTitle(title), title) }

// lookupKeys are the cache entries resolveTrack may use for a song.
func lookupKeys(t SourceTrack) []string {
	var keys []string
	if t.ISRC != "" {
		keys = append(keys, isrcKey(t.ISRC))
	}
	if p := keysOf(t).primary; p != "" {
		keys = append(keys, nameKey(firstPart(p), t.Title), nameKey(p, t.Title))
	}
	return keys
}

// byISRC returns the recordings with an ISRC, from the cache or MusicBrainz.
func (s *Service) byISRC(ctx context.Context, isrc string) ([]recInfo, error) {
	key := isrcKey(isrc)
	if l, ok, err := s.cacheGet(ctx, key); err != nil || ok {
		return l, err
	}
	recs, err := s.mb.RecordingsByISRC(ctx, isrc)
	if err != nil {
		if errors.Is(err, musicbrainz.ErrNotFound) || errors.Is(err, musicbrainz.ErrBadISRC) {
			return nil, nil
		}
		return nil, s.mbFailed(ctx, err)
	}
	l := recInfos(recs)
	return l, s.cachePut(ctx, key, l)
}

// byName returns the recordings MusicBrainz finds for an artist and a title.
func (s *Service) byName(ctx context.Context, artist, title string) ([]recInfo, error) {
	key := nameKey(artist, title)
	title = searchTitle(title)
	if l, ok, err := s.cacheGet(ctx, key); err != nil || ok {
		return l, err
	}
	q := "recording:" + musicbrainz.Quote(title) + " AND artist:" + musicbrainz.Quote(artist)
	recs, err := s.mb.SearchRecordings(ctx, q, 10)
	if err != nil {
		if errors.Is(err, musicbrainz.ErrNotFound) {
			return nil, nil
		}
		return nil, s.mbFailed(ctx, err)
	}
	l := recInfos(recs)
	return l, s.cachePut(ctx, key, l)
}

// durBucket orders recordings by how well their length fits (smaller is better).
func durBucket(want, have int) int {
	if want <= 0 || have <= 0 {
		return 1
	}
	d := want - have
	if d < 0 {
		d = -d
	}
	switch {
	case d <= durationClose:
		return 0
	case d <= nameDurationFar:
		return 2
	}
	return 3
}

// sortRecs puts the best recording first: length fits, album before single,
// explicit before clean, higher score.
func sortRecs(recs []recInfo, durationMs int) {
	slices.SortStableFunc(recs, func(a, b recInfo) int {
		if c := cmp.Compare(durBucket(durationMs, a.LengthMs), durBucket(durationMs, b.LengthMs)); c != 0 {
			return c
		}
		if (a.Group == nil) != (b.Group == nil) {
			if a.Group == nil {
				return 1
			}
			return -1
		}
		if c := cmp.Compare(a.Tier, b.Tier); c != 0 {
			return c
		}
		if a.Explicit != b.Explicit {
			if a.Explicit {
				return -1
			}
			return 1
		}
		return cmp.Compare(b.Score, a.Score)
	})
}

// acceptName tells whether a recording found by name is the source song.
func acceptName(r recInfo, t SourceTrack, k srcKeys) bool {
	if r.Score < minNameScore {
		return false
	}
	if !slices.Contains(k.titles, textnorm.SongKey(r.Title)) {
		return false
	}
	artistOK := false
	for _, a := range r.ArtistKeys {
		if slices.Contains(k.artists, a) {
			artistOK = true
		}
	}
	if !artistOK {
		return false
	}
	return durBucket(t.DurationMs, r.LengthMs) < 3
}

// outcome is what the lookup of one song found.
type outcome struct {
	status    string
	songID    int64
	recording string
	group     *acquisition.Album
}

// resolveTrack finds out what became of one source song that is not matched
// yet: the library by name (the slower search), then MusicBrainz by ISRC or
// by name, then the library by recording and by album, else the album that
// is missing. errMBDown says to try again later.
func (s *Service) resolveTrack(ctx context.Context, t SourceTrack) (outcome, error) {
	ids, err := s.matchLocal(ctx, []SourceTrack{t}, 1)
	if err != nil {
		return outcome{}, err
	}
	if ids[0] != 0 {
		return outcome{status: StatusMatched, songID: ids[0]}, nil
	}
	if !s.online || s.mb == nil {
		return outcome{status: StatusNotFound}, nil
	}
	k := keysOf(t)
	var recs []recInfo
	if t.ISRC != "" {
		if recs, err = s.byISRC(ctx, t.ISRC); err != nil {
			return outcome{}, err
		}
	}
	if len(recs) == 0 && k.primary != "" {
		found, err := s.byName(ctx, firstPart(k.primary), t.Title)
		if err != nil {
			return outcome{}, err
		}
		for _, r := range found {
			if acceptName(r, t, k) {
				recs = append(recs, r)
			}
		}
		if len(recs) == 0 && firstPart(k.primary) != k.primary {
			// The artist may be one name with a comma ("Tyler, The Creator").
			found, err := s.byName(ctx, k.primary, t.Title)
			if err != nil {
				return outcome{}, err
			}
			for _, r := range found {
				if acceptName(r, t, k) {
					recs = append(recs, r)
				}
			}
		}
	}
	if len(recs) == 0 {
		return outcome{status: StatusNotFound}, nil
	}
	sortRecs(recs, t.DurationMs)

	// The library may have the recording under its MusicBrainz ID.
	mbids := make([]string, 0, len(recs))
	for _, r := range recs {
		mbids = append(mbids, r.MBID)
	}
	if id, err := s.songByRecording(ctx, mbids, t.DurationMs); err != nil || id != 0 {
		if err != nil {
			return outcome{}, err
		}
		return outcome{status: StatusMatched, songID: id, recording: recs[0].MBID}, nil
	}
	top := recs[0]
	if top.Group == nil {
		return outcome{status: StatusNotFound, recording: top.MBID}, nil
	}
	// The album may be in the library already, with the song under another title.
	if id, err := s.songInGroup(ctx, top.Group.MBID, top.MBID, t, k); err != nil || id != 0 {
		if err != nil {
			return outcome{}, err
		}
		return outcome{status: StatusMatched, songID: id, recording: top.MBID, group: top.Group}, nil
	}
	if in, err := s.groupInLibrary(ctx, top.Group.MBID); err != nil {
		return outcome{}, err
	} else if in {
		return outcome{status: StatusNotFound, recording: top.MBID, group: top.Group}, nil
	}
	return outcome{status: StatusMissing, recording: top.MBID, group: top.Group}, nil
}

// songByRecording returns the library song with one of the recording IDs, the
// one closest in length; 0 if there is none.
func (s *Service) songByRecording(ctx context.Context, mbids []string, durationMs int) (int64, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, duration_ms FROM tracks WHERE mbid = ANY($1::uuid[]) ORDER BY id`, mbids)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var best int64
	bestD := 1 << 30
	for rows.Next() {
		var id int64
		var d int
		if err := rows.Scan(&id, &d); err != nil {
			return 0, err
		}
		diff := 0
		if durationMs > 0 && d > 0 {
			diff = max(durationMs-d, d-durationMs)
		}
		if diff < bestD {
			best, bestD = id, diff
		}
	}
	return best, rows.Err()
}

func (s *Service) groupInLibrary(ctx context.Context, group string) (bool, error) {
	var in bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid)`, group).Scan(&in)
	return in, err
}

// songInGroup looks for the song on the albums of a release group that is in the library:
// by recording ID, else by title.
func (s *Service) songInGroup(ctx context.Context, group, recording string, t SourceTrack, k srcKeys) (int64, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.title, t.duration_ms, coalesce(t.mbid::text, ''), al.title
		  FROM tracks t JOIN albums al ON al.id = t.album_id
		 WHERE al.release_group_mbid = $1::uuid`, group)
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var best int64
	top := -1 << 30
	for rows.Next() {
		var id int64
		var title, mbid, album string
		var d int
		if err := rows.Scan(&id, &title, &d, &mbid, &album); err != nil {
			return 0, err
		}
		var sc int
		switch {
		case recording != "" && mbid == recording:
			sc = 1000
		case slices.Contains(k.titles, textnorm.SongKey(title)):
			sc = 500
			if t.DurationMs > 0 && d > 0 {
				diff := max(t.DurationMs-d, d-t.DurationMs)
				if diff > durationFar*2 {
					continue
				}
				sc -= diff / 100
			}
			sc += editionScore(libCand{Title: title, Album: album})
		default:
			continue
		}
		if sc > top {
			best, top = id, sc
		}
	}
	return best, rows.Err()
}
