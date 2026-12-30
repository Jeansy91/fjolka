package discovery

import (
	"context"
	"math"
	"sort"
	"strings"
	"sync"
	"time"
)

// The ready-made theme playlists "For you": up to eight genres that are big in
// the library, weighted by what the person listens to, each made into a theme
// playlist like a typed one. They are regenerated daily like the daily mixes;
// a playlist of a genre that stays keeps its ID.

// genreBlocklist are tags that are no genres.
var genreBlocklist = map[string]bool{
	"other": true, "unknown": true, "misc": true, "miscellaneous": true, "unclassifiable": true, "genre": true,
	"undefined": true, "various": true, "podcast": true, "audiobook": true, "audiobooks": true, "speech": true,
	"spoken word": true, "hoerbuch": true, "horbuch": true, "none": true, "blank": true, "default": true,
	"general": true, "unspecified": true, "(none)": true, "other music": true, "no genre": true,
}

// How the ready-made playlists share their artists.
const (
	// otherThemePenalty lowers the tracks of an artist who fits another genre
	// of the run better, in full for an artist who doesn't fit this one at all.
	otherThemePenalty = 0.3
	// chosenThemePenalty lowers them for each ready-made playlist that already
	// has the artist; from maxArtistThemes on they are demoted.
	chosenThemePenalty = 0.2
	maxArtistThemes    = 2
)

// genreCand is a genre that might get a ready-made playlist.
type genreCand struct {
	th     theme
	gm     *genreMatch // nil for a genre tag until it is among the ones built
	name   string      // English name; the catalogue key gives the localised ones
	est    int
	listen float64
	score  float64
}

// ensureForYou makes the ready-made playlists when they are not from today or
// were made with another range (or force is set).
func (e *Engine) ensureForYou(ctx context.Context, userID int64, rng int, force bool) error {
	if !force && e.forYouFresh(ctx, userID, rng) {
		return nil
	}
	lock := e.themeLock(userID)
	lock.Lock()
	defer lock.Unlock()
	if !force && e.forYouFresh(ctx, userID, rng) {
		return nil
	}
	v, err := e.loadVocab(ctx)
	if err != nil {
		return err
	}
	cands, err := e.genreCandidates(ctx, userID, v)
	if err != nil {
		return err
	}
	cands = matchBest(v, cands)
	prev, err := e.forYouTracks(ctx, userID)
	if err != nil {
		return err
	}
	builds, err := e.buildForYou(ctx, userID, cands, rng, prev)
	if err != nil {
		return err
	}
	var chosen []int
	for i, b := range builds {
		if b != nil {
			chosen = append(chosen, i)
		}
	}

	tx, err := e.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := lockThemes(ctx, tx, userID); err != nil {
		return err
	}
	existing := map[string]int64{}
	rows, err := tx.Query(ctx, `SELECT id, coalesce(theme_key, ''), query FROM theme_playlists WHERE user_id = $1 AND kind = 'genre'`, userID)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var key, query string
		if err := rows.Scan(&id, &key, &query); err != nil {
			rows.Close()
			return err
		}
		existing[themeIdent(key, query)] = id
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	keep := map[int64]bool{}
	for pos, i := range chosen {
		c := cands[i]
		id, ok := existing[themeIdent(c.th.Key, c.th.Query)]
		if !ok {
			if err := tx.QueryRow(ctx, `
				INSERT INTO theme_playlists (user_id, kind, name, query, theme_key, range_used)
				VALUES ($1, 'genre', $2, $3, nullif($4, ''), $5) RETURNING id`, userID, c.name, c.th.Query, c.th.Key, rng).Scan(&id); err != nil {
				return err
			}
		}
		keep[id] = true
		if _, err := tx.Exec(ctx, `UPDATE theme_playlists SET position = $2 WHERE id = $1`, id, pos+1); err != nil {
			return err
		}
		if err := e.storeTheme(ctx, tx, id, builds[i], rng); err != nil {
			return err
		}
	}
	for _, id := range existing {
		if !keep[id] {
			if _, err := tx.Exec(ctx, `DELETE FROM theme_playlists WHERE id = $1`, id); err != nil {
				return err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	e.themeMu.Lock()
	if len(chosen) == 0 {
		e.forYouEmpty[userID] = forYouMark{day: e.startOfToday(), rng: rng}
	} else {
		delete(e.forYouEmpty, userID)
	}
	e.themeMu.Unlock()
	return nil
}

// matchBest returns the best forYouTries candidates that can fill a playlist,
// matching the genre tags among them: a genre that artists only have among
// many others may have too few fitting tracks.
func matchBest(v *vocab, cands []*genreCand) []*genreCand {
	var out []*genreCand
	for _, c := range cands {
		if len(out) == forYouTries {
			break
		}
		if c.gm == nil {
			c.gm = v.match(c.th)
		}
		if c.gm.est >= minGenreTheme {
			out = append(out, c)
		}
	}
	return out
}

// buildForYou builds the playlists of the candidates, up to maxForYou of them
// with at least minGenreTheme tracks; the others stay nil. The tracks are read
// in parallel; the playlists are picked one after another, best candidate
// first, so that each knows which artists the ones before it have and they
// don't all show the same ones.
func (e *Engine) buildForYou(ctx context.Context, userID int64, cands []*genreCand, rng int, prev map[string][]int64) ([]*themeBuild, error) {
	gathered := make([]*themeCands, len(cands))
	errs := make([]error, len(cands))
	sem := make(chan struct{}, 3)
	var wg sync.WaitGroup
	for i, c := range cands {
		wg.Add(1)
		go func() {
			defer wg.Done()
			sem <- struct{}{}
			defer func() { <-sem }()
			gathered[i], errs[i] = e.gatherTheme(ctx, userID, c.th, c.gm)
		}()
	}
	wg.Wait()
	for _, err := range errs {
		if err != nil {
			return nil, err
		}
	}

	bestShare := map[int64]float64{}
	for _, c := range cands {
		for id, a := range c.gm.artists {
			bestShare[id] = max(bestShare[id], a.share)
		}
	}
	builds := make([]*themeBuild, len(cands))
	inThemes := map[int64]int{} // playlists chosen so far that have the artist
	chosen := 0
	for i, c := range cands {
		if gathered[i] == nil || chosen >= maxForYou {
			continue
		}
		shared := sharedArtists(inThemes)
		b, err := e.pickTheme(ctx, userID, gathered[i], rng, prev[themeIdent(c.th.Key, c.th.Query)], func(t *tcand) float64 {
			p := shared(t)
			if a, ok := c.gm.artists[t.artistID]; ok && bestShare[t.artistID] > a.share {
				p += otherThemePenalty * (1 - a.share/bestShare[t.artistID])
			}
			return p
		})
		if err != nil {
			return nil, err
		}
		if b == nil || len(b.picks) < minGenreTheme {
			continue
		}
		builds[i] = b
		chosen++
		has := map[int64]bool{}
		for _, p := range b.picks {
			if id := p.Track.Artist.ID; !has[id] {
				has[id] = true
				inThemes[id]++
			}
		}
	}
	return builds, nil
}

// sharedArtists is the adjust function of pickTheme for a ready-made
// playlist; inThemes counts the other ready-made playlists that have each
// artist.
func sharedArtists(inThemes map[int64]int) func(*tcand) float64 {
	return func(t *tcand) float64 {
		n := inThemes[t.artistID]
		t.demoted = n >= maxArtistThemes
		return chosenThemePenalty * float64(n)
	}
}

// forYouArtists counts for each artist the stored ready-made playlists of the
// person that have it, leaving out the one with the ID except.
func (e *Engine) forYouArtists(ctx context.Context, userID, except int64) (map[int64]int, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT t.artist_id, count(DISTINCT p.id)::int
		  FROM theme_playlists p JOIN theme_tracks tt ON tt.theme_id = p.id JOIN tracks t ON t.id = tt.track_id
		 WHERE p.user_id = $1 AND p.kind = 'genre' AND p.id <> $2
		 GROUP BY t.artist_id`, userID, except)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]int{}
	for rows.Next() {
		var id int64
		var n int
		if err := rows.Scan(&id, &n); err != nil {
			return nil, err
		}
		out[id] = n
	}
	return out, rows.Err()
}

// forYouFresh reports whether the ready-made playlists are from today and were
// made with this range; no playlists count as fresh when none could be made today.
func (e *Engine) forYouFresh(ctx context.Context, userID int64, rng int) bool {
	e.themeMu.Lock()
	m, ok := e.forYouEmpty[userID]
	e.themeMu.Unlock()
	if ok && m.day.Equal(e.startOfToday()) && m.rng == rng {
		return true
	}
	var n int
	var oldest *time.Time
	var same *bool
	err := e.pool.QueryRow(ctx, `SELECT count(*), min(refreshed_at), bool_and(range_used = $2) FROM theme_playlists WHERE user_id = $1 AND kind = 'genre'`,
		userID, rng).Scan(&n, &oldest, &same)
	return err == nil && n > 0 && oldest != nil && !oldest.Before(e.startOfToday()) && same != nil && *same
}

// themeIdent identifies the genre of a ready-made playlist.
func themeIdent(key, query string) string {
	if key != "" {
		return "k:" + key
	}
	return "q:" + strings.Join(words(query), " ")
}

// forYouTracks returns the tracks of the stored ready-made playlists by genre,
// to avoid repeating them.
func (e *Engine) forYouTracks(ctx context.Context, userID int64) (map[string][]int64, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT coalesce(p.theme_key, ''), p.query, array_agg(tt.track_id ORDER BY tt.pos)
		  FROM theme_playlists p JOIN theme_tracks tt ON tt.theme_id = p.id
		 WHERE p.user_id = $1 AND p.kind = 'genre' GROUP BY p.id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]int64{}
	for rows.Next() {
		var key, query string
		var ids []int64
		if err := rows.Scan(&key, &query, &ids); err != nil {
			return nil, err
		}
		out[themeIdent(key, query)] = ids
	}
	return out, rows.Err()
}

// genreCandidates lists the genres that might get a ready-made playlist, best
// first: catalogue themes with at least 25 tracks (except occasions and
// moods), and genre tags of the library that no catalogue theme covers. The
// score weighs how much the person listens to the genre and how big it is.
func (e *Engine) genreCandidates(ctx context.Context, userID int64, v *vocab) ([]*genreCand, error) {
	listenLocal, listenArtist, err := e.genreListening(ctx, userID)
	if err != nil {
		return nil, err
	}
	var all []term
	for _, d := range themeCatalog {
		all = append(all, newTerms(d.Terms)...)
	}
	// listened weighs what the person listens to by how well it fits the genre.
	listened := func(gm *genreMatch) float64 {
		local, artist := 0.0, 0.0
		for _, r := range gm.raw {
			local += listenLocal[r] * gm.tags[r]
		}
		for id, w := range listenArtist {
			artist += w * gm.artists[id].score
		}
		return max(local, artist)
	}
	var out []*genreCand
	for _, d := range themeCatalog {
		if d.NoAuto {
			continue
		}
		th := themeFromDef(d, d.EN)
		gm := v.match(th)
		if gm.est < minGenreCandidate {
			continue
		}
		out = append(out, &genreCand{th: th, gm: gm, name: d.EN, est: gm.est, listen: listened(gm)})
	}

	// Genres of the library that no catalogue theme knows.
	type free struct {
		label  string
		n      int
		nLocal int
		nArt   int
		// Listening, by tag and by artist.
		lLocal, lArt float64
	}
	// part is how much of the listening to a tag or artist goes to one of its
	// genres, like the fit of a theme but cheap enough for every genre.
	part := func(share float64) float64 { return min(1, share/fullThemeShare) }
	frees := map[string]*free{}
	get := func(ws []string, label string) *free {
		k := strings.Join(ws, " ")
		f := frees[k]
		if f == nil {
			f = &free{label: label}
			frees[k] = f
		}
		return f
	}
	usable := func(ws []string, label string) bool {
		return len(ws) <= 3 && len(label) >= 3 && !genreBlocklist[strings.ToLower(label)] && !anyMatches(all, ws)
	}
	for _, vl := range v.local {
		for _, tag := range vl.tags {
			if usable(tag.words, tag.label) {
				f := get(tag.words, tag.label)
				f.nLocal += vl.n
				f.lLocal += listenLocal[vl.raw] * part(1/float64(len(vl.tags)))
			}
		}
	}
	// A genre that artists have only as a rare tag gets no playlist.
	ofArtists, listenedTo := make([]int, len(v.names)), make([]float64, len(v.names))
	for _, va := range v.artist {
		total := 0.0
		for _, g := range va.genres {
			total += g.weight
		}
		for _, g := range va.genres {
			if g.weight >= minGenreWeight {
				ofArtists[g.name] += va.n
				listenedTo[g.name] += listenArtist[va.id] * part(g.weight/total)
			}
		}
	}
	order := make([]int, len(v.names))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(i, j int) bool { return v.names[order[i]].name < v.names[order[j]].name })
	for _, i := range order {
		if vn := v.names[i]; ofArtists[i] > 0 && usable(vn.words, vn.name) {
			f := get(vn.words, titleCase(vn.name))
			f.nArt += ofArtists[i]
			f.lArt += listenedTo[i]
		}
	}
	keys := make([]string, 0, len(frees))
	for k := range frees {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		f := frees[k]
		f.n = max(f.nLocal, f.nArt)
		if f.n < minGenreCandidate {
			continue
		}
		out = append(out, &genreCand{th: freeTheme(strings.ToLower(f.label)), name: f.label, est: f.n,
			listen: max(f.lLocal, f.lArt)})
	}

	total := 0.0
	for _, w := range listenLocal {
		total += w
	}
	artistTotal := 0.0
	for _, w := range listenArtist {
		artistTotal += w
	}
	total = max(total, artistTotal, 1)
	for _, c := range out {
		share := min(1, c.listen/total)
		c.score = 3*share + 0.35*math.Log10(float64(c.est)) + 0.3*e.jitter()
	}
	sort.SliceStable(out, func(i, j int) bool {
		if out[i].score != out[j].score {
			return out[i].score > out[j].score
		}
		return out[i].th.Query < out[j].th.Query
	})
	return out, nil
}

// genreListening returns how much the person listens to each genre tag (lower
// case, of the track, else of the album) and to each artist. Plays count with
// the decay of the taste profile, likes weigh 1.5 each and dislikes take the
// same off; what is left with nothing is left out.
func (e *Engine) genreListening(ctx context.Context, userID int64) (local map[string]float64, artist map[int64]float64, err error) {
	const weights = `
		SELECT t.id AS track_id, t.artist_id, power(0.5, extract(epoch FROM $2::timestamptz - p.started_at) / 86400.0 / $3::float8) AS w
		  FROM plays p JOIN tracks t ON t.id = p.track_id
		 WHERE p.user_id = $1 AND NOT p.skipped AND p.started_at > $2::timestamptz - make_interval(days => $4::int)
		UNION ALL
		SELECT t.id, t.artist_id, $5::float8
		  FROM likes l JOIN tracks t ON t.id = l.track_id WHERE l.user_id = $1
		UNION ALL
		SELECT t.id, t.artist_id, -$5::float8
		  FROM dislikes d JOIN tracks t ON t.id = d.track_id WHERE d.user_id = $1`
	args := []any{userID, e.now(), tasteHalfLife, tasteWindowDays, likeWeight}
	local, artist = map[string]float64{}, map[int64]float64{}
	rows, err := e.pool.Query(ctx, `
		SELECT lower(coalesce(nullif(t.genre, ''), al.genre)), sum(x.w)::float8
		  FROM (`+weights+`) x JOIN tracks t ON t.id = x.track_id JOIN albums al ON al.id = t.album_id
		 WHERE coalesce(nullif(t.genre, ''), al.genre) IS NOT NULL GROUP BY 1 HAVING sum(x.w) > 0`, args...)
	if err != nil {
		return nil, nil, err
	}
	for rows.Next() {
		var g string
		var w float64
		if err := rows.Scan(&g, &w); err != nil {
			rows.Close()
			return nil, nil, err
		}
		local[g] = w
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	rows, err = e.pool.Query(ctx, `
		SELECT artist_id, sum(w)::float8 FROM (`+weights+`) x GROUP BY artist_id HAVING sum(w) > 0`, args...)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var w float64
		if err := rows.Scan(&id, &w); err != nil {
			return nil, nil, err
		}
		artist[id] = w
	}
	return local, artist, rows.Err()
}

// PregenerateThemes makes the ready-made playlists of everybody who listened
// during the last 14 days and renews their stale themes, so the first visit
// of the day is instant. It returns the number of people handled.
func (e *Engine) PregenerateThemes(ctx context.Context) (int, error) {
	rows, err := e.pool.Query(ctx, `
		SELECT u.id, u.discovery_range FROM users u
		 WHERE EXISTS (SELECT 1 FROM plays p WHERE p.user_id = u.id AND p.started_at > $1)
		 ORDER BY u.id`, e.now().AddDate(0, 0, -activeDays))
	if err != nil {
		return 0, err
	}
	type who struct {
		id  int64
		rng int
	}
	var list []who
	for rows.Next() {
		var w who
		if err := rows.Scan(&w.id, &w.rng); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, w)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	n := 0
	for _, w := range list {
		if err := e.ensureForYou(ctx, w.id, w.rng, false); err != nil {
			return n, err
		}
		ids, err := e.customThemeIDs(ctx, w.id)
		if err != nil {
			return n, err
		}
		for _, id := range ids {
			if err := e.ensureTheme(ctx, w.id, id, w.rng, false); err != nil {
				return n, err
			}
		}
		n++
	}
	return n, nil
}

func (e *Engine) customThemeIDs(ctx context.Context, userID int64) ([]int64, error) {
	rows, err := e.pool.Query(ctx, `SELECT id FROM theme_playlists WHERE user_id = $1 AND kind = 'custom' ORDER BY id`, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
