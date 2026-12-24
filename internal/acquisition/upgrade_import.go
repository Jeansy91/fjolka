package acquisition

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/edition"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/release"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

// oldTrack is a track of the library that an upgrade replaces.
type oldTrack struct {
	ID, AlbumID int64
	Path        string
	Disc, Track int
	Title       string
	DurationMS  int
}

// identity is what two files of the same track share: disc and number, else
// the title (the library can hold a track as MP3 and as FLAC).
func (o oldTrack) identity() string {
	if o.Track > 0 {
		return fmt.Sprintf("%d/%d", max(o.Disc, 1), o.Track)
	}
	return "t " + textnorm.Fold(o.Title)
}

// distinctTracks counts the tracks and sums their playing time, each once (the
// shortest of its files). The time is 0 when one of them is unknown.
func distinctTracks(tracks []oldTrack) (count, totalMS int) {
	length := map[string]int{}
	for _, t := range tracks {
		k := t.identity()
		if prev, ok := length[k]; !ok || (t.DurationMS > 0 && (prev == 0 || t.DurationMS < prev)) {
			length[k] = t.DurationMS
		}
	}
	known := true
	for _, ms := range length {
		totalMS += ms
		known = known && ms > 0
	}
	if !known {
		totalMS = 0
	}
	return len(length), totalMS
}

// libraryAlbum is what searching and matching an upgrade need to know about the
// albums of a release group in the library (there can be several editions).
type libraryAlbum struct {
	Tracks  int
	Minutes int
	// Editions are the edition words of the titles.
	Editions []string
	// Release is the MusicBrainz release of the album with the most tracks, "" when unknown.
	Release string
}

func (s *Service) libraryAlbumOf(ctx context.Context, group string) (libraryAlbum, error) {
	var out libraryAlbum
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.album_id, coalesce(t.disc_no, 0), coalesce(t.track_no, 0), t.title, t.duration_ms, a.title, coalesce(a.mbid::text, '')
		  FROM tracks t JOIN albums a ON a.id = t.album_id WHERE a.release_group_mbid = $1::uuid ORDER BY a.id, t.id`, group)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	var tracks []oldTrack
	size := map[int64]int{}
	mbids := map[int64]string{}
	seen := map[string]bool{}
	var albums []int64
	for rows.Next() {
		var o oldTrack
		var title, mbid string
		if err := rows.Scan(&o.ID, &o.AlbumID, &o.Disc, &o.Track, &o.Title, &o.DurationMS, &title, &mbid); err != nil {
			return out, err
		}
		tracks = append(tracks, o)
		if size[o.AlbumID] == 0 {
			albums = append(albums, o.AlbumID)
			mbids[o.AlbumID] = mbid
			for _, w := range release.EditionWords(title) {
				if !seen[w] {
					seen[w] = true
					out.Editions = append(out.Editions, w)
				}
			}
		}
		size[o.AlbumID]++
	}
	if err := rows.Err(); err != nil {
		return out, err
	}
	most := 0
	for _, id := range albums {
		if mbids[id] != "" && size[id] > most {
			out.Release, most = mbids[id], size[id]
		}
	}
	var ms int
	out.Tracks, ms = distinctTracks(tracks)
	out.Minutes = (ms + 30_000) / 60_000
	return out, nil
}

// describeUpgrade adds to a wanted upgrade what the library has of the album,
// so the search can tell postings that are too small for it.
func (s *Service) describeUpgrade(ctx context.Context, w *wantedRow) error {
	lib, err := s.libraryAlbumOf(ctx, w.MBID)
	if err != nil {
		return err
	}
	w.Minutes, w.Editions = lib.Minutes, lib.Editions
	return nil
}

// upgradePlan is what an upgrade replaces and how the old and new files compare.
type upgradePlan struct {
	old      []oldTrack
	from, to string
	paths    map[string]bool
}

// owns reports whether path is a file of the album being replaced. It is safe on nil.
func (u *upgradePlan) owns(path string) bool { return u != nil && u.paths[path] }

// collisions are the old files that sit where a new file goes. Files an
// earlier run of this import wrote (mine) are the new files, never old ones.
func (u *upgradePlan) collisions(dsts []string, mine map[string]bool) []string {
	var out []string
	for _, d := range dsts {
		if u.owns(d) && !mine[d] {
			out = append(out, d)
		}
	}
	return out
}

// sourceFormat is the format of downloaded files, the worst of them.
func sourceFormat(files []importer.File) string {
	var gs []fileGroup
	for _, f := range files {
		g := fileGroup{Ext: f.Ext}
		if p, err := taglib.ReadProperties(f.Path); err == nil {
			g.Codec, g.Bitrate, g.BitDepth = p.InnerCodec, int(p.BitRate), int(p.BitDepth)
			if g.Codec == "" {
				g.Codec = p.Format
			}
		}
		gs = append(gs, g)
	}
	return worstFormat(gs)
}

// planUpgrade finds the files of the library album the download replaces.
// It returns a nil plan when the library holds no files of the album (the
// import is then an ordinary one) and a reason when the upgrade must not go on:
// the files are outside the library, the download has fewer tracks (pairs, the
// files that will be placed) or isn't better. A repeated run of an interrupted
// import (replace) skips both checks, because the new files may be in the
// library already. Fewer tracks are refused for chosen releases too.
func (s *Service) planUpgrade(ctx context.Context, j importJob, rel *musicbrainz.Release, files []importer.File, pairs int, replace bool) (*upgradePlan, *Reason, error) {
	key := textnorm.Fold(musicbrainz.CreditName(rel.ArtistCredit)) + "\x1f" + textnorm.Fold(rel.Title)
	rows, err := s.pool.Query(ctx, `
		SELECT t.id, t.album_id, t.path, coalesce(t.disc_no, 0), coalesce(t.track_no, 0), t.title
		  FROM tracks t JOIN albums a ON a.id = t.album_id
		 WHERE a.release_group_mbid = $1::uuid OR a.mbid = $2::uuid OR a.album_key = $3 OR a.album_key = 'mb:' || $2
		 ORDER BY t.id`, j.MBID, rel.ID, key)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	up := &upgradePlan{paths: map[string]bool{}}
	for rows.Next() {
		var o oldTrack
		if err := rows.Scan(&o.ID, &o.AlbumID, &o.Path, &o.Disc, &o.Track, &o.Title); err != nil {
			return nil, nil, err
		}
		o.Path = filepath.Clean(o.Path)
		if !filepath.IsAbs(o.Path) || !importer.Under(s.libraryDir, o.Path) {
			return nil, &Reason{Code: ReasonUpgradeUnsafe, Detail: "a file of the album is outside the library folder"}, nil
		}
		up.old = append(up.old, o)
		up.paths[o.Path] = true
	}
	if err := rows.Err(); err != nil {
		return nil, nil, err
	}
	if len(up.old) == 0 {
		return nil, nil, nil
	}
	if n, _ := distinctTracks(up.old); !replace && pairs < n {
		return nil, &Reason{Code: ReasonFewerTracks, Detail: fmt.Sprintf("%d>%d", n, pairs)}, nil
	}
	if up.from, err = s.albumFormat(ctx, j.MBID); err != nil {
		return nil, nil, err
	}
	up.to = sourceFormat(files)
	if !replace && !j.Manual && !release.Better(up.to, up.from) {
		haveClean, err := s.albumClean(ctx, j.MBID)
		if err != nil {
			return nil, nil, err
		}
		// The explicit edition replaces a clean one in the same quality.
		if !editionUpgrade(haveClean, up.from, up.to, edition.OfTitle(j.Title, rel.Title+" "+musicbrainz.CreditName(rel.ArtistCredit))) {
			return nil, &Reason{Code: ReasonNotBetter, Detail: up.from + ">" + up.to}, nil
		}
	}
	return up, nil, nil
}

// backup keeps old files in a hidden folder of the library (same file system,
// so moving is a rename) until the upgrade has succeeded. Nothing in it is
// deleted before that, and nothing in it is ever overwritten.
type backup struct {
	lib, dir string
	moves    [][2]string // original, saved
	// earlier: the folder holds old files an interrupted run of this very import
	// moved there; they belong to this run too.
	earlier bool
}

func newBackup(lib string, id int64) *backup {
	return &backup{lib: lib, dir: filepath.Join(lib, fmt.Sprintf(".fjolka-backup-%d", id))}
}

// againPrefix starts the folders of the backup for a file whose name is taken
// there: the one saved first stays what it is.
const againPrefix = ".again-"

func (b *backup) moveAll(paths []string) error {
	if fi, err := os.Lstat(b.dir); err == nil && !fi.IsDir() {
		return fmt.Errorf("the backup folder is not a folder")
	}
	for _, p := range paths {
		fi, err := os.Lstat(p)
		if err != nil {
			continue // gone already (a repeated run)
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("%s is not a regular file", filepath.Base(p))
		}
		rel, err := filepath.Rel(b.lib, p)
		if err != nil {
			return err
		}
		saved := filepath.Join(b.dir, rel)
		if sameFile(saved, p) { // saved already, the old name was left
			if err := os.Remove(p); err != nil {
				return err
			}
			b.moves = append(b.moves, [2]string{p, saved})
			continue
		}
		for n := 1; ; n++ {
			if _, err := os.Lstat(saved); errors.Is(err, fs.ErrNotExist) {
				break
			} else if err != nil {
				return err
			}
			saved = filepath.Join(b.dir, againPrefix+strconv.Itoa(n), rel)
		}
		if err := os.MkdirAll(filepath.Dir(saved), 0o755); err != nil {
			return err
		}
		if err := os.Rename(p, saved); err != nil {
			return err
		}
		b.moves = append(b.moves, [2]string{p, saved})
	}
	return nil
}

// giveBack returns a saved file to its place unless something else is there.
func giveBack(saved, original string) error {
	// A crash while giving back can leave the file under both names.
	if sameFile(saved, original) {
		return os.Remove(saved)
	}
	if err := os.MkdirAll(filepath.Dir(original), 0o755); err != nil {
		return err
	}
	return importer.MoveNoReplace(saved, original)
}

func sameFile(a, b string) bool {
	x, err := os.Lstat(a)
	if err != nil {
		return false
	}
	y, err := os.Lstat(b)
	return err == nil && os.SameFile(x, y)
}

// restore puts the files this run saved back and reports whether all of them
// are. The others stay in the backup folder.
func (b *backup) restore() bool {
	ok := true
	for i := len(b.moves) - 1; i >= 0; i-- {
		if err := giveBack(b.moves[i][1], b.moves[i][0]); err != nil {
			ok = false
		}
	}
	b.moves = nil
	b.prune()
	return ok
}

// saved lists the files an import moved to the backup first under their names.
func (b *backup) saved() []string {
	if fi, err := os.Lstat(b.dir); err != nil || !fi.IsDir() {
		return nil
	}
	var out []string
	_ = filepath.WalkDir(b.dir, func(p string, d fs.DirEntry, err error) error {
		switch {
		case err != nil:
		case d.IsDir() && filepath.Dir(p) == b.dir && strings.HasPrefix(d.Name(), againPrefix):
			return fs.SkipDir
		case d.Type().IsRegular():
			out = append(out, p)
		}
		return nil
	})
	return out
}

func (b *backup) original(saved string) string {
	return filepath.Join(b.lib, strings.TrimPrefix(saved, b.dir+string(filepath.Separator)))
}

// pending reports whether old files wait in the backup.
func (b *backup) pending() bool {
	return slices.ContainsFunc(b.saved(), func(p string) bool { return !sameFile(p, b.original(p)) })
}

// restoreEarlier returns what an interrupted run had saved, wherever the place
// is free, and reports whether nothing is left.
func (b *backup) restoreEarlier() bool {
	ok := true
	for _, p := range b.saved() {
		if err := giveBack(p, b.original(p)); err != nil {
			ok = false
		}
	}
	b.prune()
	return ok
}

// prune removes the empty folders of the backup, the backup folder included.
func (b *backup) prune() {
	var dirs []string
	_ = filepath.WalkDir(b.dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return nil
	})
	for _, d := range slices.Backward(dirs) { // inside out
		_ = os.Remove(d) // fails while something is in it
	}
}

// cleanup deletes the backup after a successful upgrade: what this run moved
// there and, after an interrupted run, everything. Other files stay.
func (b *backup) cleanup() {
	if b.earlier {
		_ = os.RemoveAll(b.dir)
		return
	}
	for _, m := range b.moves {
		_ = os.Remove(m[1])
	}
	b.prune()
}

// finishUpgrade completes an upgrade after the new files are in place: the
// scanner reads them, what people did with the old tracks (plays, likes, ratings,
// playlists, bookmarks) moves to the new ones, the remaining old files go to the
// backup and the scanner forgets them, then cover and lyrics, and finally the
// backup is deleted. Nothing here can fail the import; what goes wrong is logged
// and the backup stays.
func (s *Service) finishUpgrade(ctx context.Context, id int64, up *upgradePlan, bk *backup, dsts []string, albumDir string, placed []string, cfg ImportSettings, downloadCover string, sum *ImportSummary) {
	s.scanDone(ctx, albumDir, false)
	s.remapUserData(ctx, up, albumDir)
	var rest []string
	dirs := map[string]bool{albumDir: true}
	taken := map[string]bool{} // paths where a new file lives now
	for _, d := range dsts {
		taken[d] = true
	}
	for _, o := range up.old {
		if !taken[o.Path] {
			rest = append(rest, o.Path)
		}
		dirs[filepath.Dir(o.Path)] = true
	}
	moveErr := bk.moveAll(rest)
	if moveErr != nil {
		s.log.Warn("could not move the old files of an upgraded album out of the way, keeping them", "err", moveErr)
	}
	for d := range dirs {
		if _, err := os.Stat(d); err == nil {
			s.scanDone(ctx, d, false)
		}
	}
	for d := range dirs {
		s.removeEmptyDirs(d)
	}
	s.finishAlbumRest(ctx, id, albumDir, placed, cfg, downloadCover, sum)
	sum.Upgrade = &UpgradeSummary{From: up.from, To: up.to, Replaced: len(up.old)}
	if moveErr == nil {
		bk.cleanup()
	}
}

// removeEmptyDirs removes dir and its parents while they are empty, never the library folder itself.
func (s *Service) removeEmptyDirs(dir string) {
	for dir != s.libraryDir && importer.Under(s.libraryDir, dir) {
		if err := os.Remove(dir); err != nil {
			return
		}
		dir = filepath.Dir(dir)
	}
}

// remapUserData moves plays, likes, dislikes, ratings, bookmarks and playlist entries from
// the old tracks to the new tracks of the album folder, matching by disc and
// track number, else by title. Tracks whose file kept its path keep their row and
// need nothing. Albums with a new ID take their ratings along.
func (s *Service) remapUserData(ctx context.Context, up *upgradePlan, albumDir string) {
	rows, err := s.pool.Query(ctx, `
		SELECT id, album_id, coalesce(disc_no, 0), coalesce(track_no, 0), title FROM tracks WHERE starts_with(path, $1)`,
		strings.TrimSuffix(albumDir, string(filepath.Separator))+string(filepath.Separator))
	if err != nil {
		s.log.Warn("could not match the tracks of an upgraded album", "err", err)
		return
	}
	var fresh []oldTrack
	for rows.Next() {
		var o oldTrack
		if err := rows.Scan(&o.ID, &o.AlbumID, &o.Disc, &o.Track, &o.Title); err != nil {
			rows.Close()
			return
		}
		fresh = append(fresh, o)
	}
	rows.Close()
	byNum, byTitle := map[[2]int]oldTrack{}, map[string]oldTrack{}
	for _, n := range fresh {
		if n.Track > 0 {
			byNum[[2]int{max(n.Disc, 1), n.Track}] = n
		}
		byTitle[textnorm.Fold(n.Title)] = n
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	albums := map[[2]int64]bool{}
	for _, o := range up.old {
		n, ok := byNum[[2]int{max(o.Disc, 1), o.Track}]
		if !ok || o.Track == 0 {
			n, ok = byTitle[textnorm.Fold(o.Title)]
		}
		if !ok || n.ID == o.ID {
			continue
		}
		for _, q := range []string{
			`UPDATE plays SET track_id = $2 WHERE track_id = $1`,
			`UPDATE playlist_tracks SET track_id = $2 WHERE track_id = $1`,
			// Likes and dislikes: what the new track has already wins, so it never has both.
			`UPDATE likes SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM likes l WHERE l.user_id = likes.user_id AND l.track_id = $2)
			   AND NOT EXISTS (SELECT 1 FROM dislikes d WHERE d.user_id = likes.user_id AND d.track_id = $2)`,
			`UPDATE dislikes SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM dislikes d WHERE d.user_id = dislikes.user_id AND d.track_id = $2)
			   AND NOT EXISTS (SELECT 1 FROM likes l WHERE l.user_id = dislikes.user_id AND l.track_id = $2)`,
			`UPDATE track_ratings SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM track_ratings l WHERE l.user_id = track_ratings.user_id AND l.track_id = $2)`,
			`UPDATE bookmarks SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM bookmarks l WHERE l.user_id = bookmarks.user_id AND l.track_id = $2)`,
		} {
			if _, err := tx.Exec(ctx, q, o.ID, n.ID); err != nil {
				s.log.Warn("could not carry plays and likes over to an upgraded track", "err", err)
				return
			}
		}
		if o.AlbumID != n.AlbumID {
			albums[[2]int64{o.AlbumID, n.AlbumID}] = true
		}
	}
	for pair := range albums {
		if _, err := tx.Exec(ctx, `
			UPDATE album_ratings SET album_id = $2 WHERE album_id = $1
			   AND NOT EXISTS (SELECT 1 FROM album_ratings l WHERE l.user_id = album_ratings.user_id AND l.album_id = $2)`, pair[0], pair[1]); err != nil {
			return
		}
	}
	if err := tx.Commit(ctx); err != nil {
		s.log.Warn("could not carry plays and likes over to the upgraded album", "err", err)
	}
}
