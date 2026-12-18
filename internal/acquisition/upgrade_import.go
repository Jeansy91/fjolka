package acquisition

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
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
// the files are outside the library, or the download isn't better. A repeated run
// of an interrupted import (replace) skips the quality check, because the new
// files may be in the library already.
func (s *Service) planUpgrade(ctx context.Context, j importJob, rel *musicbrainz.Release, files []importer.File, replace bool) (*upgradePlan, *Reason, error) {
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

// missing returns the paths that don't exist.
func missing(paths []string) []string {
	var out []string
	for _, p := range paths {
		if _, err := os.Lstat(p); err != nil {
			out = append(out, p)
		}
	}
	return out
}

// backup keeps old files in a hidden folder of the library (same file system,
// so moving is a rename) until the upgrade has succeeded. Nothing in it is
// deleted before that.
type backup struct {
	lib, dir string
	moves    [][2]string // original, saved
}

func newBackup(lib string, id int64) *backup {
	return &backup{lib: lib, dir: filepath.Join(lib, fmt.Sprintf(".fjolka-backup-%d", id))}
}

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

// restore puts every saved file back. The backup folder stays when a file couldn't be returned.
func (b *backup) restore() {
	ok := true
	for i := len(b.moves) - 1; i >= 0; i-- {
		if err := os.Rename(b.moves[i][1], b.moves[i][0]); err != nil {
			ok = false
		}
	}
	b.moves = nil
	if ok {
		_ = os.RemoveAll(b.dir)
	}
}

// cleanup deletes the backup after a successful upgrade.
func (b *backup) cleanup() { _ = os.RemoveAll(b.dir) }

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

// remapUserData moves plays, likes, ratings, bookmarks and playlist entries from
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
			`UPDATE likes SET track_id = $2 WHERE track_id = $1 AND NOT EXISTS (SELECT 1 FROM likes l WHERE l.user_id = likes.user_id AND l.track_id = $2)`,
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
