// Singles and EPs: one whose songs are all on an album of the library is not
// needed any more. Its files go to the trash, and what people did with its
// tracks moves to the tracks of the album. "single" in the names of this file
// stands for either.
package cleanup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/artistfiles"
	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// sameSongMS is how far the lengths of a song on a single and on an album
	// may lie apart; further apart they are different versions.
	sameSongMS = 5000
	// maxSingleTracks bounds which albums of unknown type are looked up as
	// possible singles; bigger ones may be albums.
	maxSingleTracks = 6
	// minEPTracks and maxEPTracks bound which albums of unknown type are looked
	// up as possible EPs.
	minEPTracks = 2
	maxEPTracks = 12
)

// coveredKind is a type of release that albums can make superfluous.
type coveredKind struct {
	category string // of findings and runs
	primary  string // release group type, lower case
	// setting is "1" when releases of this kind are removed after imports;
	// fallback is its default.
	setting, fallback string
	// A release group the catalog does not know may be of this kind when it
	// has minGuess to maxGuess tracks.
	minGuess, maxGuess int
}

var (
	singleKind = coveredKind{CatSingles, "single", "cleanup.singles_auto", "1", 0, maxSingleTracks}
	epKind     = coveredKind{CatEPs, "ep", "cleanup.eps_auto", "0", minEPTracks, maxEPTracks}

	coveredKinds = []coveredKind{singleKind, epKind}
)

func kindOf(category string) coveredKind {
	if category == CatEPs {
		return epKind
	}
	return singleKind
}

// guessed is the SQL condition (on "al") for the track count of kind's guesses.
func (k coveredKind) guessed() string {
	return `al.track_count BETWEEN ` + itoa(int64(k.minGuess)) + ` AND ` + itoa(int64(k.maxGuess))
}

// SongRef is a song of a release that is not in the library.
type SongRef struct {
	RecordingMBID string
	Title         string
	Artist        string
	DurationMS    int
}

// AlbumRef names an album of the library.
type AlbumRef struct {
	ID    int64  `json:"id"`
	Title string `json:"title"`
}

// CoveredBy applies the rule of EPs to one that is not in the library: whether
// every one of its tracks is on an album there, and on which (in the order of
// the tracks). Without files there is no quality to lose.
func (s *Service) CoveredBy(ctx context.Context, artistMBID, title, artist string, tracks []SongRef) ([]AlbumRef, bool, error) {
	if artistMBID == "" || len(tracks) == 0 {
		return nil, false, nil
	}
	ep := &libAlbum{title: title, artist: artist, artistMBID: artistMBID, primary: epKind.primary}
	for _, t := range tracks {
		ep.songs = append(ep.songs, &song{title: t.Title, artist: t.Artist, mbid: t.RecordingMBID, durationMS: t.DurationMS})
	}
	albums, err := s.loadAlbums(ctx, `lower(c.primary_type) = 'album' AND aa.mbid = $1::uuid`, artistMBID)
	if err != nil {
		return nil, false, err
	}
	pairs, ok := coverSingle(ep, albums)
	if !ok {
		return nil, false, nil
	}
	return albumRefs(pairs), true, nil
}

// albumRefs are the albums of pairs, each once, in the order of the tracks.
func albumRefs(pairs []songPair) []AlbumRef {
	var out []AlbumRef
	for _, p := range pairs {
		ref := AlbumRef{p.album.id, p.album.title}
		if !slices.Contains(out, ref) {
			out = append(out, ref)
		}
	}
	return out
}

// secondary types of albums that don't replace a single (lower case).
var notAnAlbum = []string{"live", "remix", "dj-mix", "demo", "interview", "spokenword", "audiobook", "audio drama", "mixtape/street"}

// song is a track of a libAlbum.
type song struct {
	id            int64
	path, title   string
	artist, mbid  string
	durationMS    int
	lossless      bool
	size          int64
	key, byArtist string // filled by keys
	keyed         bool
}

func (t *song) keys() (string, string) {
	if !t.keyed {
		t.key, t.byArtist, t.keyed = textnorm.SongKey(t.title), textnorm.ArtistKey(t.artist), true
	}
	return t.key, t.byArtist
}

// libAlbum is an album of the library with what MusicBrainz says it is.
type libAlbum struct {
	id         int64
	title      string
	artistID   int64
	artist     string
	artistMBID string
	group      string // release group
	primary    string // "" when unknown
	secondary  []string
	unknown    bool // the catalog does not know the release group
	songs      []*song
}

// songPair is a track of a single and the track of an album that replaces it.
type songPair struct {
	single *song
	album  *libAlbum
	track  *song
}

// singleMatch is a single or EP every song of which is on an album.
type singleMatch struct {
	single *libAlbum
	pairs  []songPair
}

// sameSong reports whether the album's track b can stand for the single's
// track a, and whether they are the same recording by ID.
func sameSong(a, b *song) (ok, byID bool) {
	if a.durationMS <= 0 || b.durationMS <= 0 {
		return false, false
	}
	if d := a.durationMS - b.durationMS; d > sameSongMS || d < -sameSongMS {
		return false, false
	}
	// Never lose quality.
	if a.lossless && !b.lossless {
		return false, false
	}
	byID = a.mbid != "" && a.mbid == b.mbid
	if !byID {
		ak, aa := a.keys()
		bk, ba := b.keys()
		if ak == "" || ak != bk || aa != ba {
			return false, false
		}
	}
	// A clean version doesn't replace an explicit one.
	if edition.OfTitle(a.title, a.artist).Rank() > edition.OfTitle(b.title, b.artist).Rank() {
		return false, false
	}
	return true, byID
}

// coverSingle is the rule: it pairs every track of single with a track of one
// of the albums. ok is false when single is neither a single nor an EP, or a
// track has no place.
// albums may hold anything of the same album artist; what doesn't count as an
// album is left out here.
func coverSingle(single *libAlbum, albums []*libAlbum) (pairs []songPair, ok bool) {
	if !slices.ContainsFunc(coveredKinds, func(k coveredKind) bool { return strings.EqualFold(single.primary, k.primary) }) || len(single.songs) == 0 {
		return nil, false
	}
	rank := edition.OfAlbumTitle(single.title, single.artist).Rank()
	type candidate struct {
		album *libAlbum
		track *song
		byID  bool
		diff  int
	}
	options := make([][]candidate, len(single.songs))
	for _, al := range albums {
		sameArtist := al.artistID == single.artistID || al.artistMBID != "" && al.artistMBID == single.artistMBID
		if al.id == single.id || !sameArtist || !strings.EqualFold(al.primary, "album") ||
			slices.ContainsFunc(al.secondary, func(t string) bool { return slices.Contains(notAnAlbum, strings.ToLower(t)) }) ||
			rank > edition.OfAlbumTitle(al.title, al.artist).Rank() {
			continue
		}
		for i, t := range single.songs {
			for _, b := range al.songs {
				if same, byID := sameSong(t, b); same {
					options[i] = append(options[i], candidate{al, b, byID, max(t.durationMS-b.durationMS, b.durationMS-t.durationMS)})
				}
			}
		}
	}
	better := func(a, b candidate) int {
		if a.byID != b.byID {
			if a.byID {
				return -1
			}
			return 1
		}
		return cmp.Or(cmp.Compare(a.diff, b.diff), cmp.Compare(a.album.id, b.album.id), cmp.Compare(a.track.id, b.track.id))
	}
	order := make([]int, len(single.songs))
	for i := range order {
		if len(options[i]) == 0 {
			return nil, false
		}
		slices.SortFunc(options[i], better)
		order[i] = i
	}
	// The best matches choose first; a track that finds its place taken may
	// move an earlier one elsewhere (one album track serves only one).
	slices.SortStableFunc(order, func(a, b int) int { return better(options[a][0], options[b][0]) })
	holder := map[int64]int{} // album track -> single track
	chosen := make([]candidate, len(single.songs))
	var place func(i int, tried map[int64]bool) bool
	place = func(i int, tried map[int64]bool) bool {
		// A free track first.
		for _, c := range options[i] {
			if _, taken := holder[c.track.id]; !taken && !tried[c.track.id] {
				holder[c.track.id], chosen[i] = i, c
				return true
			}
		}
		for _, c := range options[i] {
			if tried[c.track.id] {
				continue
			}
			tried[c.track.id] = true
			if j, taken := holder[c.track.id]; taken && place(j, tried) {
				holder[c.track.id], chosen[i] = i, c
				return true
			}
		}
		return false
	}
	for _, i := range order {
		if !place(i, map[int64]bool{}) {
			return nil, false
		}
	}
	for i, t := range single.songs {
		pairs = append(pairs, songPair{t, chosen[i].album, chosen[i].track})
	}
	return pairs, true
}

// singleFilter narrows the singles looked at; empty means all.
type singleFilter struct {
	ids     []int64 // albums
	artists []int64 // album artists, with mbids
	mbids   []string
}

const albumSongs = `
	SELECT al.id, al.title, al.artist_id, aa.name, coalesce(aa.mbid::text, ''), coalesce(al.release_group_mbid::text, ''),
	       coalesce(c.primary_type, ''), coalesce(c.secondary_types, '{}'), al.release_group_mbid IS NOT NULL AND c.mbid IS NULL,
	       t.id, t.path, t.title, ta.name, coalesce(t.mbid::text, ''), t.duration_ms, t.lossless, t.size
	  FROM albums al
	  LEFT JOIN catalog_release_groups c ON c.mbid = al.release_group_mbid
	  JOIN artists aa ON aa.id = coalesce(al.credited_artist_id, al.artist_id)
	  JOIN tracks t ON t.album_id = al.id
	  JOIN artists ta ON ta.id = coalesce(t.credited_artist_id, t.artist_id)`

func (s *Service) loadAlbums(ctx context.Context, where string, args ...any) ([]*libAlbum, error) {
	rows, err := s.pool.Query(ctx, albumSongs+` WHERE `+where+` ORDER BY al.id, t.disc_no, t.track_no, t.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*libAlbum
	for rows.Next() {
		var al libAlbum
		var t song
		if err := rows.Scan(&al.id, &al.title, &al.artistID, &al.artist, &al.artistMBID, &al.group, &al.primary, &al.secondary, &al.unknown,
			&t.id, &t.path, &t.title, &t.artist, &t.mbid, &t.durationMS, &t.lossless, &t.size); err != nil {
			return nil, err
		}
		if len(out) == 0 || out[len(out)-1].id != al.id {
			out = append(out, &al)
		}
		out[len(out)-1].songs = append(out[len(out)-1].songs, &t)
	}
	return out, rows.Err()
}

// findSingles lists the releases of a kind that the rule covers now, with two
// queries: these, and the albums of their artists. With guess, release groups
// the catalog does not know count too: by their number of tracks as of the
// kind, big ones as albums. That finds the types worth looking up; nothing is
// ever removed on a guess.
func (s *Service) findSingles(ctx context.Context, k coveredKind, f singleFilter, guess bool) ([]singleMatch, error) {
	isSingle, isAlbum := `lower(c.primary_type) = '`+k.primary+`'`, `lower(c.primary_type) = 'album'`
	if guess {
		isSingle = `(` + isSingle + ` OR al.release_group_mbid IS NOT NULL AND c.mbid IS NULL AND ` + k.guessed() + `)`
		isAlbum = `(` + isAlbum + ` OR al.release_group_mbid IS NOT NULL AND c.mbid IS NULL AND al.track_count > ` + itoa(maxSingleTracks) + `)`
	}
	if f.ids == nil {
		f.ids = []int64{}
	}
	if f.artists == nil {
		f.artists = []int64{}
	}
	if f.mbids == nil {
		f.mbids = []string{}
	}
	singles, err := s.loadAlbums(ctx, isSingle+`
		   AND (cardinality($1::bigint[]) = 0 OR al.id = ANY($1))
		   AND (cardinality($2::bigint[]) = 0 OR al.artist_id = ANY($2) OR aa.mbid = ANY($3::uuid[]))`, f.ids, f.artists, f.mbids)
	if err != nil || len(singles) == 0 {
		return nil, err
	}
	artists, mbids := artistsOf(singles)
	albums, err := s.loadAlbums(ctx, isAlbum+` AND (al.artist_id = ANY($1) OR aa.mbid = ANY($2::uuid[]))`, artists, mbids)
	if err != nil {
		return nil, err
	}
	byArtist, byMBID := map[int64][]*libAlbum{}, map[string][]*libAlbum{}
	for _, al := range albums {
		if guess && al.unknown {
			al.primary = "album"
		}
		byArtist[al.artistID] = append(byArtist[al.artistID], al)
		if al.artistMBID != "" {
			byMBID[al.artistMBID] = append(byMBID[al.artistMBID], al)
		}
	}
	var out []singleMatch
	for _, single := range singles {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if guess && single.unknown {
			single.primary = k.primary
		}
		near := slices.Clone(byArtist[single.artistID])
		for _, al := range byMBID[single.artistMBID] {
			if al.artistID != single.artistID {
				near = append(near, al)
			}
		}
		if pairs, ok := coverSingle(single, near); ok {
			out = append(out, singleMatch{single, pairs})
		}
	}
	return out, nil
}

func artistsOf(albums []*libAlbum) (ids []int64, mbids []string) {
	ids, mbids = []int64{}, []string{}
	for _, al := range albums {
		ids = append(ids, al.artistID)
		if al.artistMBID != "" {
			mbids = append(mbids, al.artistMBID)
		}
	}
	slices.Sort(ids)
	slices.Sort(mbids)
	return slices.Compact(ids), slices.Compact(mbids)
}

// unknownGroups lists the release groups of albums that catalog_release_groups
// does not know, for the albums that match where (on "al").
func (s *Service) unknownGroups(ctx context.Context, where string, args ...any) ([]string, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT al.release_group_mbid::text FROM albums al
		 WHERE al.release_group_mbid IS NOT NULL AND NOT EXISTS (SELECT 1 FROM catalog_release_groups c WHERE c.mbid = al.release_group_mbid)
		   AND (`+where+`)
		 ORDER BY al.id`, args...)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// --- preview ----------------------------------------------------------------

// scanTypes looks up the types the preview needs and the years phase did not
// fetch (it asks MusicBrainz only when the files have no date): those of
// singles, EPs and albums that would make a finding.
func (s *Service) scanTypes(ctx context.Context) error {
	if s.origDate == nil {
		return nil
	}
	var guesses []singleMatch
	for _, k := range coveredKinds {
		found, err := s.findSingles(ctx, k, singleFilter{}, true)
		if err != nil {
			return err
		}
		guesses = append(guesses, found...)
	}
	deadline := s.now().Add(yearsBudget)
	asked := map[string]bool{}
	for _, m := range guesses {
		albums := []*libAlbum{m.single}
		for _, p := range m.pairs {
			albums = append(albums, p.album)
		}
		for _, al := range albums {
			if !al.unknown || asked[al.group] {
				continue
			}
			if ctx.Err() != nil {
				return ctx.Err()
			}
			if s.now().After(deadline) {
				return nil
			}
			asked[al.group] = true
			// The lookup of the date caches the whole release group, type included.
			s.origDate(ctx, al.group, false)
		}
	}
	return nil
}

type singleSong struct {
	Title   string `json:"title"`
	Album   string `json:"album"`
	AlbumID int64  `json:"albumId"`
}

// singlesPhase stores one finding per single and per EP. It starts over when
// it was interrupted.
func (s *Service) singlesPhase(ctx context.Context, scanID int64) error {
	if _, err := s.pool.Exec(ctx, `DELETE FROM cleanup_items WHERE scan_id = $1 AND category = ANY($2)`, scanID, []string{CatSingles, CatEPs}); err != nil {
		return err
	}
	if err := s.scanTypes(ctx); err != nil {
		return err
	}
	var found []item
	for _, k := range coveredKinds {
		matches, err := s.findSingles(ctx, k, singleFilter{}, false)
		if err != nil {
			return err
		}
		for _, m := range matches {
			if slices.ContainsFunc(m.single.songs, func(t *song) bool {
				p := filepath.Clean(t.path)
				return !filepath.IsAbs(p) || !importer.Under(s.root, p) || p == s.root
			}) {
				continue
			}
			var bytes int64
			songs := make([]singleSong, len(m.pairs))
			for i, p := range m.pairs {
				bytes += p.single.size
				songs[i] = singleSong{p.single.title, p.album.title, p.album.id}
			}
			found = append(found, item{k.category, 0, s.singlePath(m.single), map[string]any{
				"albumId": m.single.id, "title": m.single.title, "artist": m.single.artist, "bytes": bytes, "songs": songs,
			}})
		}
	}
	return s.store(ctx, scanID, found, 0, 0, 0)
}

// singlePath is the folder of a single, or its file when it is one track in a
// folder shared with other music.
func (s *Service) singlePath(al *libAlbum) string {
	first := filepath.Clean(al.songs[0].path)
	dir := filepath.Dir(first)
	if len(al.songs) == 1 {
		entries, _ := os.ReadDir(dir)
		if dir == s.root || slices.ContainsFunc(entries, func(e os.DirEntry) bool {
			return !e.IsDir() && !strings.HasPrefix(e.Name(), ".") && importer.IsAudio(e.Name()) && e.Name() != filepath.Base(first)
		}) {
			return s.relOf(first)
		}
	}
	if dir == s.root {
		return s.relOf(first)
	}
	return s.relOf(dir)
}

// --- removal ----------------------------------------------------------------

// single applies one finding, if the rule still holds for it.
func (r *runner) single(ctx context.Context, it pendingItem) outcome {
	var d struct {
		AlbumID int64 `json:"albumId"`
	}
	if json.Unmarshal(it.detail, &d) != nil || d.AlbumID <= 0 {
		return failedMsg("bad item")
	}
	matches, err := r.s.findSingles(ctx, kindOf(r.category), singleFilter{ids: []int64{d.AlbumID}}, false)
	if err != nil {
		return failed(err)
	}
	if len(matches) == 0 {
		return skipped("changed")
	}
	if err := r.removeSingle(ctx, it.id, matches[0]); err != nil {
		return failed(err)
	}
	return applied()
}

// removeSingle discards every track of a single in favour of its album track.
// All of it happens or nothing.
func (r *runner) removeSingle(ctx context.Context, itemID int64, m singleMatch) error {
	s := r.s
	ctx = context.WithoutCancel(ctx)
	// Every file of both sides is there before anything moves.
	type files struct{ loser, keeper string }
	list := make([]files, len(m.pairs))
	var dirs []string
	for i, p := range m.pairs {
		f := files{s.realPath(filepath.Clean(p.single.path)), s.realPath(filepath.Clean(p.track.path))}
		for _, path := range []string{f.loser, f.keeper} {
			if _, err := s.regularFile(path); err != nil {
				return err
			}
		}
		if s.sameFile(f.loser, f.keeper) {
			return errors.New("same_file")
		}
		// A path stored in another case than the disk has takes the disk's,
		// or merge would not find the track.
		for _, side := range []struct {
			t    *song
			real string
		}{{p.single, f.loser}, {p.track, f.keeper}} {
			if side.real != side.t.path {
				if err := s.remapPath(ctx, side.t.path, side.real, side.t.id); err != nil {
					return err
				}
			}
		}
		list[i] = f
		dirs = append(dirs, filepath.Dir(f.loser))
	}
	var mark int64
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM cleanup_undo WHERE run_id = $1`, r.runID).Scan(&mark); err != nil {
		return err
	}
	left := r.lyricsLeft
	var err error
	// Backwards: the likes of the single's album go with its last track, and
	// so to the album of its first song.
	for i := len(list) - 1; i >= 0 && err == nil; i-- {
		err = r.discard(ctx, itemID, list[i].loser, list[i].keeper, false)
	}
	slices.Sort(dirs)
	dirs = slices.Compact(dirs)
	for _, d := range dirs {
		if err == nil {
			err = r.trashRest(ctx, itemID, d, m.single.artist)
		}
	}
	if err == nil && strings.EqualFold(m.single.primary, epKind.primary) && m.single.group != "" {
		err = r.noteRemovedEP(ctx, m)
	}
	if err != nil {
		r.rollback(ctx, mark)
		r.lyricsLeft = left
		return err
	}
	// Scanning the folders settles track counts and albums that are empty now.
	for _, f := range list {
		r.coverDirs[filepath.Dir(f.keeper)] = true
	}
	return nil
}

// noteRemovedEP keeps a removed EP from being downloaded again. Undoing the
// run takes the note back.
func (r *runner) noteRemovedEP(ctx context.Context, m singleMatch) error {
	albums, err := json.Marshal(albumRefs(m.pairs))
	if err != nil {
		return err
	}
	_, err = r.s.pool.Exec(ctx, `
		INSERT INTO skipped_eps (release_group_mbid, title, artist_mbid, artist_name, first_release_date, albums, removed, run_id)
		VALUES ($1::uuid, $2, nullif($3, '')::uuid, $4, coalesce((SELECT first_release_date FROM catalog_release_groups WHERE mbid = $1::uuid), ''), $5, true, $6)
		ON CONFLICT (release_group_mbid) DO UPDATE SET albums = excluded.albums, removed = true, run_id = excluded.run_id, skipped_at = now()`,
		m.single.group, m.single.title, m.single.artistMBID, m.single.artist, albums, r.runID)
	return err
}

// trashRest moves what is left in a folder of a removed single (cover, booklet)
// to the trash. Unlike a duplicate's, none of it follows to the album. A folder
// with music in it or below keeps everything; files of the artist stay.
func (r *runner) trashRest(ctx context.Context, itemID int64, dir, artist string) error {
	s := r.s
	if dir == s.root || !importer.Under(s.root, dir) {
		return nil
	}
	if fi, err := s.disk.Lstat(dir); errors.Is(err, os.ErrNotExist) {
		s.removeEmptyParents(filepath.Dir(dir))
		return nil
	} else if err != nil || !fi.IsDir() {
		return err
	}
	if hasAudioBelow(dir) {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	// In an artist folder cover.jpg and the like are pictures of the artist.
	artistFolder := hasNFO(dir) || textnorm.ArtistKey(filepath.Base(dir)) == textnorm.ArtistKey(artist)
	for _, e := range entries {
		name := e.Name()
		if !e.Type().IsRegular() || strings.HasPrefix(name, ".") || artistfiles.IsNFO(name) || artistFolder && artistfiles.IsArtistFile(name) {
			continue
		}
		if err := r.trashFile(ctx, itemID, filepath.Join(dir, name)); err != nil {
			return err
		}
	}
	if artistfiles.IsDiscFolder(filepath.Base(dir)) {
		parent := filepath.Dir(dir)
		s.removeEmptyParents(dir)
		return r.trashRest(ctx, itemID, parent, artist)
	}
	s.removeEmptyParents(dir)
	return nil
}

// trashFile moves one file into the trash folder of this run.
func (r *runner) trashFile(ctx context.Context, itemID int64, from string) error {
	s := r.s
	to := filepath.Join(s.root, TrashDir, itoa(r.runID), filepath.FromSlash(s.relOf(from)))
	// Logged first, so a server that dies here knows about the file.
	var step int64
	if err := s.pool.QueryRow(ctx, `INSERT INTO cleanup_undo (run_id, item_id, op, old_path, new_path) VALUES ($1, $2, 'trash', $3, $4) RETURNING id`,
		r.runID, itemID, s.relOf(from), s.relOf(to)).Scan(&step); err != nil {
		return err
	}
	if err := s.moveInto(from, to); err != nil {
		_, _ = s.pool.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = $1`, step)
		return err
	}
	return nil
}
