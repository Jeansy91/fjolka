package playlistimport

import (
	"context"
	"regexp"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// createFallbacks is how many songs of a new import get the slower
	// search over all songs (see matchLocal) before the playlist is made; the
	// rest is done by the background job.
	createFallbacks = 400
	// durationClose and durationFar: a song of the library counts as the same
	// recording when the lengths differ by at most durationFar, and is
	// preferred when they differ by at most durationClose.
	durationClose = 5000
	durationFar   = 12000
)

// srcKeys are the keys a source song is looked for with.
type srcKeys struct {
	// titles are the song keys of the title: as written and, for a title like
	// "Artist - Song" (YouTube), without the artist.
	titles []string
	// artists are ArtistKeys of the artists and their parts.
	artists []string
	// folds are the folded names to look up in the library (artists.name_key).
	folds []string
	// primary is the first artist as written, for searches.
	primary string
}

var artistSplit = regexp.MustCompile(`(?i)\s*(?:,|;|&|/|\+|\bfeat\.?\s|\bft\.?\s|\bfeaturing\b|\bwith\b|\band\b|\bx\b)\s*`)

// artistNames expands the artist names of a source song: each name, its parts
// ("A & B" gives "A" and "B"), and the names joined from the front
// ("Tyler, The Creator" is one artist the part split broke).
func artistNames(artists []string) []string {
	seen := map[string]bool{}
	var out []string
	add := func(s string) {
		s = strings.TrimSpace(s)
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, a := range artists {
		add(a)
		parts := artistSplit.Split(a, -1)
		for _, p := range parts {
			add(p)
		}
		// Joined from the front, with the separators the person would have used.
		for i := 2; i <= len(parts) && i <= 3; i++ {
			add(strings.Join(parts[:i], ", "))
			add(strings.Join(parts[:i], " & "))
		}
	}
	// Several artists joined, as the library may tag them.
	if len(artists) > 1 {
		add(strings.Join(artists, ", "))
		add(strings.Join(artists, " & "))
		add(strings.Join(artists, "; "))
	}
	return out
}

func keysOf(t SourceTrack) srcKeys {
	var k srcKeys
	names := artistNames(t.Artists)
	if len(t.Artists) > 0 {
		k.primary = t.Artists[0]
	}
	foldSeen := map[string]bool{}
	for _, n := range names {
		if ak := textnorm.ArtistKey(n); ak != "" {
			k.artists = append(k.artists, ak)
		}
		if f := textnorm.Fold(n); f != "" && !foldSeen[f] {
			foldSeen[f] = true
			k.folds = append(k.folds, f)
		}
	}
	k.titles = titleKeys(t.Title, k.artists)
	return k
}

// titleKeys are the song keys of a title: as written, and without a leading
// "Artist - " when that is one of the artists.
func titleKeys(title string, artistKeys []string) []string {
	main := textnorm.SongKey(title)
	out := []string{}
	if main != "" {
		out = append(out, main)
	}
	for _, sep := range []string{" - ", " – ", " — "} {
		if left, right, ok := strings.Cut(title, sep); ok {
			lk := textnorm.ArtistKey(left)
			for _, a := range artistKeys {
				if lk == a {
					if rk := textnorm.SongKey(right); rk != "" {
						out = append(out, rk)
					}
				}
			}
		}
	}
	return out
}

// libCand is a song of the library as a candidate for a source song.
type libCand struct {
	ID         int64
	Title      string
	DurationMs int
	TrackArtistKey,
	AlbumArtistKey string
	// Others are the other names of both artists.
	Others      []string
	Album       string
	Compilation bool
	MBID        string
}

var (
	cleanWord    = regexp.MustCompile(`(?i)\b(clean|edited|censored|radio edit)\b`)
	explicitWord = regexp.MustCompile(`(?i)\bexplicit\b`)
)

// editionScore ranks the edition of a library song: explicit versions are
// preferred over clean ones (the owner's rule).
func editionScore(c libCand) int {
	s := 0
	text := c.Title + " " + c.Album
	if cleanWord.MatchString(text) {
		s -= 150
	}
	if explicitWord.MatchString(text) {
		s += 150
	}
	return s
}

// score rates a candidate for a source song; ok is false when it is not that song.
func score(c libCand, t SourceTrack, k srcKeys) (int, bool) {
	ck := textnorm.SongKey(c.Title)
	titleOK := false
	for _, tk := range k.titles {
		if tk == ck {
			titleOK = true
		}
	}
	if !titleOK {
		return 0, false
	}
	artistOK, exact := false, false
	tak, aak := textnorm.ArtistKey(c.TrackArtistKey), textnorm.ArtistKey(c.AlbumArtistKey)
	others := map[string]bool{}
	for _, o := range c.Others {
		others[textnorm.ArtistKey(o)] = true
	}
	for _, a := range k.artists {
		if a == tak || a == aak || others[a] {
			artistOK = true
			exact = true
		}
	}
	if !artistOK {
		return 0, false
	}
	sc := 0
	if t.DurationMs > 0 && c.DurationMs > 0 {
		d := t.DurationMs - c.DurationMs
		if d < 0 {
			d = -d
		}
		switch {
		case d <= durationClose:
			sc += 300 - d/100
		case d <= durationFar:
			sc += 100
		default:
			return 0, false
		}
	}
	if exact {
		sc += 50
	}
	sc += editionScore(c)
	if c.Compilation {
		sc -= 20
	}
	if t.Album != "" && textnorm.SongKey(t.Album) == textnorm.SongKey(c.Album) {
		sc += 40
	}
	return sc, true
}

// best picks the best candidate for a source song; 0 when none is.
func best(cands []libCand, t SourceTrack, k srcKeys) int64 {
	var id int64
	top := -1 << 30
	for _, c := range cands {
		sc, ok := score(c, t, k)
		if !ok {
			continue
		}
		if sc > top || sc == top && c.ID < id {
			id, top = c.ID, sc
		}
	}
	return id
}

const candSelect = `
	SELECT t.id, t.title, t.duration_ms, ta.name_key, aa.name_key,
	       concat_ws(E'\n', ta.alt_keys, aa.alt_keys), al.title, al.compilation, coalesce(t.mbid::text, '')
	  FROM tracks t
	  JOIN artists ta ON ta.id = t.artist_id
	  JOIN albums al ON al.id = t.album_id
	  JOIN artists aa ON aa.id = al.artist_id`

// scanCand reads a row of candSelect.
func scanCand(row pgx.Row) (libCand, error) {
	var c libCand
	var others string
	err := row.Scan(&c.ID, &c.Title, &c.DurationMs, &c.TrackArtistKey, &c.AlbumArtistKey, &others, &c.Album, &c.Compilation, &c.MBID)
	if others != "" {
		c.Others = strings.Split(others, "\n")
	}
	return c, err
}

// matchLocal finds the library song for each source song by title and artist
// (0 where there is none). It reads the songs of all named artists in two
// indexed queries; for songs left over (the library may tag "A feat. B" as
// the artist) it searches the song keys of all songs for the first
// fallbacks of them.
func (s *Service) matchLocal(ctx context.Context, tracks []SourceTrack, fallbacks int) ([]int64, error) {
	out := make([]int64, len(tracks))
	keys := make([]srcKeys, len(tracks))
	foldSet := map[string]bool{}
	var folds []string
	for i, t := range tracks {
		keys[i] = keysOf(t)
		for _, f := range keys[i].folds {
			if !foldSet[f] {
				foldSet[f] = true
				folds = append(folds, f)
			}
		}
	}
	if len(folds) == 0 {
		return out, nil
	}
	byArtist := map[string][]libCand{}
	rows, err := s.pool.Query(ctx, `
		WITH a AS (SELECT id FROM artists_by_key($1))`+candSelect+`
		 WHERE t.artist_id IN (SELECT id FROM a)
		UNION
		`+strings.TrimSpace(candSelect)+`
		 WHERE al.artist_id IN (SELECT id FROM a)`, folds)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		c, err := scanCand(rows)
		if err != nil {
			rows.Close()
			return nil, err
		}
		// Under every name of its artists, each once.
		names := append([]string{c.TrackArtistKey, c.AlbumArtistKey}, c.Others...)
		slices.Sort(names)
		for _, n := range slices.Compact(names) {
			byArtist[n] = append(byArtist[n], c)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for i, t := range tracks {
		var cands []libCand
		for _, f := range keys[i].folds {
			cands = append(cands, byArtist[f]...)
		}
		out[i] = best(cands, t, keys[i])
	}
	for i, t := range tracks {
		if out[i] != 0 || fallbacks <= 0 {
			continue
		}
		fallbacks--
		id, err := s.matchBySearchKey(ctx, t, keys[i])
		if err != nil {
			return nil, err
		}
		out[i] = id
	}
	return out, nil
}

// matchBySearchKey looks for a song whose search key (title, artist and album
// folded; trigram index) contains the title and the first artist, then checks
// the candidates the same way. It finds "A feat. B" tagged artists.
func (s *Service) matchBySearchKey(ctx context.Context, t SourceTrack, k srcKeys) (int64, error) {
	title := textnorm.Fold(textnorm.CleanTitle(t.Title))
	primary := textnorm.Fold(firstPart(k.primary))
	if len([]rune(title)) < 3 || primary == "" {
		return 0, nil
	}
	rows, err := s.pool.Query(ctx, candSelect+`
		 WHERE t.search_key LIKE '%' || $1 || '%' AND t.search_key LIKE '%' || $2 || '%' LIMIT 40`, likeEscape(title), likeEscape(primary))
	if err != nil {
		return 0, err
	}
	defer rows.Close()
	var cands []libCand
	for rows.Next() {
		c, err := scanCand(rows)
		if err != nil {
			return 0, err
		}
		// The library's artist may be "Primary feat. Guest": it counts when it starts with the primary artist as a word.
		keys := []*string{&c.TrackArtistKey, &c.AlbumArtistKey}
		for i := range c.Others {
			keys = append(keys, &c.Others[i])
		}
		for _, key := range keys {
			if ak := textnorm.ArtistKey(*key); startsWithWord(ak, textnorm.ArtistKey(firstPart(k.primary))) {
				*key = textnorm.ArtistKey(firstPart(k.primary))
			}
		}
		cands = append(cands, c)
	}
	if err := rows.Err(); err != nil {
		return 0, err
	}
	kk := k
	kk.artists = append([]string{textnorm.ArtistKey(firstPart(k.primary))}, k.artists...)
	return best(cands, t, kk), nil
}

// firstPart is the first name of "A, B" / "A & B" / "A feat. B".
func firstPart(s string) string {
	if p := artistSplit.Split(s, 2); len(p) > 0 && strings.TrimSpace(p[0]) != "" {
		return strings.TrimSpace(p[0])
	}
	return s
}

// startsWithWord reports whether s is prefix followed by a word boundary and
// something that joins artists ("drake feat rihanna", "drake and rihanna").
func startsWithWord(s, prefix string) bool {
	rest, ok := strings.CutPrefix(s, prefix+" ")
	if !ok || prefix == "" {
		return false
	}
	for _, w := range []string{"feat", "ft", "featuring", "with", "and", "x", "vs", "presents"} {
		if rest == w || strings.HasPrefix(rest, w+" ") {
			return true
		}
	}
	return false
}

func likeEscape(s string) string {
	return strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`).Replace(s)
}
