package artistfiles

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/metadata"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
	"github.com/jeansy91/fjolka/internal/textnorm"
)

const (
	// maxImageBytes is the largest picture accepted.
	maxImageBytes = 12 << 20
	// retryBackdropAfter is how long a failed backdrop download is left alone.
	retryBackdropAfter = 7 * 24 * time.Hour
	// maxDownloadFailures stops backdrop downloads after that many failures in
	// a row.
	maxDownloadFailures = 5
)

// filesRow is a row of artist_files; empty strings are NULL.
type filesRow struct {
	folder                                  string
	nfoName, nfoStamp                       string
	nfoBroken                               bool
	imageName, imageStamp, backdropName     string
	backdropFailed                          *time.Time
	writtenBio, writtenGenres, writtenImage string
}

// artist is one artist with what is stored about them.
type artist struct {
	id            int64
	listed        bool // an album artist that gets a row in artist_files
	name, sortKey string
	mbid          string
	catName       string // canonical MusicBrainz name and sort name
	catSort       string
	// merged are the names in the tags that are shown under this artist.
	merged       []string
	bioDE, bioEN string
	urlDE, urlEN string
	nfoBio       string
	imgSource    string
	imgPath      string
	background   string
	lookedUp     bool // the artist info job has looked at the artist
	stored       bool // has a row in artist_files
	row          filesRow
}

// pass is one run over all artists.
type pass struct {
	s    *Service
	root *os.Root
	set  Settings
	// write is false once the library turned out to be read-only.
	write         bool
	downloadFails int
}

// waitIdle returns when the library is neither scanned nor moved around.
func (s *Service) waitIdle(ctx context.Context) error {
	for s.o.Busy != nil && s.o.Busy() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(time.Second):
		}
	}
	return ctx.Err()
}

func (s *Service) run(ctx context.Context) error {
	if err := s.waitIdle(ctx); err != nil {
		return err
	}
	root, err := os.OpenRoot(s.root)
	if err != nil {
		return fmt.Errorf("music folder is not available: %w", err)
	}
	defer root.Close()
	set, err := s.Settings(ctx)
	if err != nil {
		return err
	}
	artists, err := s.loadArtists(ctx)
	if err != nil {
		return err
	}
	folders, tracks, err := s.locate(ctx, artists)
	if err != nil {
		return err
	}
	// Never take a missing mount for a library without files.
	if entries, err := fs.ReadDir(root.FS(), "."); err != nil {
		return fmt.Errorf("music folder is not available: %w", err)
	} else if len(entries) == 0 && tracks > 0 {
		return errors.New("the music folder is empty; is it mounted?")
	}

	p := &pass{s: s, root: root, set: set, write: set.Write}
	if p.set.Language == "" {
		p.set.Language = "en"
	}
	if p.write {
		s.readOnly.Store(false)
		if err := s.o.Writable(s.root); err != nil {
			p.write = false
			s.readOnly.Store(true)
			s.log.Warn("artist files are not written: the music folder is not writable", "err", err)
		}
	}
	listed := int64(0)
	for _, a := range artists {
		if a.listed {
			listed++
		}
	}
	s.total.Store(listed)

	for _, a := range artists {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := p.artist(ctx, a, folders[a.id]); err != nil {
			return fmt.Errorf("artist %q: %w", a.name, err)
		}
		if a.listed {
			s.processed.Add(1)
		}
	}
	if n := s.writeFailed.Load(); n > 0 {
		s.log.Warn("some artist files could not be written", "failed", n)
	}
	return nil
}

// loadArtists reads the album artists and those that still have a row from
// earlier.
func (s *Service) loadArtists(ctx context.Context) ([]*artist, error) {
	rows, err := s.o.Pool.Query(ctx, `
		SELECT ar.id, ar.name, ar.sort_key, coalesce(ar.mbid::text, ''), coalesce(c.name, ''), coalesce(c.sort_name, ''),
		       EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id),
		       coalesce(i.bio_de, ''), coalesce(i.bio_en, ''), coalesce(i.wikipedia_de_url, ''), coalesce(i.wikipedia_en_url, ''),
		       coalesce(i.nfo_bio, ''), coalesce(i.image_source, ''), coalesce(i.image_path, ''), coalesce(i.background_url, ''),
		       coalesce(i.checked_at > 'epoch', false),
		       f.artist_id IS NOT NULL, coalesce(f.folder, ''), coalesce(f.nfo_name, ''), coalesce(f.nfo_stamp, ''),
		       coalesce(f.nfo_broken, false), coalesce(f.image_name, ''), coalesce(f.image_stamp, ''), coalesce(f.backdrop_name, ''),
		       f.backdrop_failed_at, coalesce(f.written_bio, ''), coalesce(f.written_genres, ''), coalesce(f.written_image, ''),
		       ARRAY(SELECT m.name FROM artists m WHERE m.merged_into = ar.id ORDER BY m.name)
		  FROM artists ar
		  LEFT JOIN catalog_artists c ON c.mbid = ar.mbid
		  LEFT JOIN artist_info i ON i.artist_id = ar.id
		  LEFT JOIN artist_files f ON f.artist_id = ar.id
		 WHERE f.artist_id IS NOT NULL OR EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = ar.id)
		 ORDER BY ar.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*artist
	for rows.Next() {
		a := &artist{}
		var albums bool
		r := &a.row
		if err := rows.Scan(&a.id, &a.name, &a.sortKey, &a.mbid, &a.catName, &a.catSort, &albums,
			&a.bioDE, &a.bioEN, &a.urlDE, &a.urlEN, &a.nfoBio, &a.imgSource, &a.imgPath, &a.background, &a.lookedUp,
			&a.stored, &r.folder, &r.nfoName, &r.nfoStamp, &r.nfoBroken, &r.imageName, &r.imageStamp, &r.backdropName,
			&r.backdropFailed, &r.writtenBio, &r.writtenGenres, &r.writtenImage, &a.merged); err != nil {
			return nil, err
		}
		a.listed = albums && a.mbid != musicbrainz.VariousArtistsID && !metadata.IsVarious(a.name)
		out = append(out, a)
	}
	return out, rows.Err()
}

// folderNames are the names the folder of an artist may have: their name, the
// sort name and the MusicBrainz name, also as the importer writes them.
func folderNames(a *artist, tpl *importer.Template) []string {
	names := []string{a.name, a.catName, a.catSort}
	if strings.Contains(a.sortKey, ", ") {
		names = append(names, a.sortKey)
	}
	for _, n := range []string{a.name, a.catName} {
		for _, article := range []string{"the ", "die ", "der ", "das "} {
			if len(n) > len(article) && strings.EqualFold(n[:len(article)], article) {
				names = append(names, n[len(article):]+", "+n[:len(article)-1])
			}
		}
	}
	for _, n := range names {
		if n == "" {
			continue
		}
		names = append(names, importer.SanitizeName(n, 120), strings.ReplaceAll(n, "/", "_"))
		if tpl != nil {
			if rel, err := tpl.Render(importer.Data{AlbumArtist: n, Title: "x", Ext: "x"}); err == nil {
				first, _, _ := strings.Cut(rel, "/")
				names = append(names, first)
			}
		}
	}
	return names
}

// locate finds the artist folders from the paths of the tracks, and counts the
// tracks.
func (s *Service) locate(ctx context.Context, artists []*artist) (map[int64]string, int, error) {
	def, err := importer.ParseTemplate("{albumartist}/{title}")
	if err != nil {
		return nil, 0, err
	}
	var custom *importer.Template
	if s.o.Template != nil {
		if custom, err = s.o.Template(ctx); err != nil {
			s.log.Warn("artist files: naming template unreadable", "err", err)
		}
	}
	var configured *importer.Template
	if custom != nil {
		// Only the replaced characters of the configured template matter.
		configured = def.With(custom.Replacements())
	}
	x := newFolderIndex()
	for _, a := range artists {
		if !a.listed {
			continue
		}
		names := folderNames(a, def)
		if configured != nil {
			names = append(names, folderNames(a, configured)...)
		}
		x.addArtist(a.id, names)
		var others []string
		for _, n := range a.merged {
			m := &artist{name: n}
			others = append(others, folderNames(m, def)...)
			if configured != nil {
				others = append(others, folderNames(m, configured)...)
			}
		}
		x.addOtherNames(a.id, others)
	}
	rows, err := s.o.Pool.Query(ctx, `SELECT al.artist_id, al.id, t.path FROM tracks t JOIN albums al ON al.id = t.album_id`)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var artistID, albumID int64
		var p string
		if err := rows.Scan(&artistID, &albumID, &p); err != nil {
			return nil, 0, err
		}
		rel, err := filepath.Rel(s.root, p)
		if err != nil || !filepath.IsLocal(rel) {
			continue
		}
		n++
		x.addTrack(artistID, albumID, filepath.ToSlash(rel))
	}
	if err := rows.Err(); err != nil {
		return nil, 0, err
	}
	return x.folders(), n, nil
}

// artist reads and, if switched on, completes the files of one artist.
func (p *pass) artist(ctx context.Context, a *artist, folder string) error {
	var l listing
	if folder != "" {
		var err error
		if l, err = list(p.root, folder); err != nil {
			if !errors.Is(err, fs.ErrNotExist) {
				// Trouble reading: keep what is known.
				p.s.log.Warn("artist folder unreadable", "folder", folder, "err", err)
				return nil
			}
			folder = ""
		}
	}
	old := a.row
	a.row.folder = folder
	if err := p.readNFO(ctx, a, l); err != nil {
		return err
	}
	if err := p.readImage(ctx, a, l); err != nil {
		return err
	}
	a.row.backdropName = ""
	if l.backdrop != nil && !l.audio {
		a.row.backdropName = l.backdrop.name
	}
	if a.listed && folder != "" && p.write {
		p.writeNFO(ctx, a, l)
		if !l.audio {
			p.writeImage(a, l)
			p.writeBackdrop(ctx, a, l)
		}
	}
	switch {
	case !a.listed:
		_, err := p.s.o.Pool.Exec(ctx, `DELETE FROM artist_files WHERE artist_id = $1`, a.id)
		return err
	case a.stored && old == a.row:
		return nil
	}
	return p.saveRow(ctx, a)
}

func (p *pass) saveRow(ctx context.Context, a *artist) error {
	r := a.row
	_, err := p.s.o.Pool.Exec(ctx, `
		INSERT INTO artist_files (artist_id, folder, nfo_name, nfo_stamp, nfo_broken, image_name, image_stamp, backdrop_name,
		                          backdrop_failed_at, written_bio, written_genres, written_image)
		SELECT $1::bigint, nullif($2, ''), nullif($3, ''), nullif($4, ''), $5::boolean, nullif($6, ''), nullif($7, ''), nullif($8, ''),
		       $9::timestamptz, nullif($10, ''), nullif($11, ''), nullif($12, '')
		 WHERE EXISTS (SELECT 1 FROM artists WHERE id = $1::bigint)
		ON CONFLICT (artist_id) DO UPDATE SET
		       folder = excluded.folder, nfo_name = excluded.nfo_name, nfo_stamp = excluded.nfo_stamp,
		       nfo_broken = excluded.nfo_broken, image_name = excluded.image_name, image_stamp = excluded.image_stamp,
		       backdrop_name = excluded.backdrop_name, backdrop_failed_at = excluded.backdrop_failed_at,
		       written_bio = excluded.written_bio, written_genres = excluded.written_genres, written_image = excluded.written_image`,
		a.id, r.folder, r.nfoName, r.nfoStamp, r.nfoBroken, r.imageName, r.imageStamp, r.backdropName,
		r.backdropFailed, r.writtenBio, r.writtenGenres, r.writtenImage)
	return err
}

// ensureInfo makes an artist_info row for an artist that was never looked up.
// It stays due for the artist info job.
func ensureInfo(ctx context.Context, tx pgx.Tx, id int64) error {
	_, err := tx.Exec(ctx, `INSERT INTO artist_info (artist_id, checked_at) VALUES ($1, 'epoch') ON CONFLICT (artist_id) DO NOTHING`, id)
	return err
}

// readNFO takes over the artist.nfo when it changed, and takes back what it
// gave when it is gone.
func (p *pass) readNFO(ctx context.Context, a *artist, l listing) error {
	r := &a.row
	if l.nfo == nil {
		gone := r.nfoName != "" || a.nfoBio != ""
		r.nfoName, r.nfoStamp, r.nfoBroken = "", "", false
		if !gone {
			return nil
		}
		return p.store(ctx, a, nfo{})
	}
	stamp := l.nfo.stamp(r.folder)
	r.nfoName = l.nfo.name
	if stamp == r.nfoStamp {
		return nil
	}
	b, err := readFile(p.root, r.folder+"/"+l.nfo.name, maxNFOBytes)
	var n nfo
	switch {
	case errors.Is(err, errTooLarge):
	case err != nil:
		p.s.log.Warn("cannot read artist.nfo", "folder", r.folder, "err", err)
		return nil // tried again next time
	default:
		n, err = parseNFO(b)
	}
	r.nfoStamp, r.nfoBroken = stamp, err != nil
	if err != nil {
		p.s.log.Warn("broken artist.nfo, left as it is", "folder", r.folder, "err", err)
		return p.store(ctx, a, nfo{})
	}
	p.s.nfoRead.Add(1)
	return p.store(ctx, a, n)
}

// store saves what an NFO says; an empty one removes what an earlier one said.
func (p *pass) store(ctx context.Context, a *artist, n nfo) error {
	tx, err := p.s.o.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	// The biography: our own Wikipedia text keeps its credit, so it is not
	// taken over as one from the file.
	nfoBio, restore := "", ""
	if n.Biography != "" {
		h := bioHash(n.Biography)
		ours := (n.Ours && h == n.BioHash) || h == a.row.writtenBio ||
			(a.bioDE != "" && h == bioHash(a.bioDE)) || (a.bioEN != "" && h == bioHash(a.bioEN))
		switch {
		case !ours:
			nfoBio = n.Biography
		case n.Ours && h == n.BioHash && a.bioDE == "" && a.bioEN == "" && n.Lang != "" && n.SourceURL != "":
			restore = n.Biography
		}
	}
	if nfoBio != "" || restore != "" {
		if err := ensureInfo(ctx, tx, a.id); err != nil {
			return err
		}
	}
	if restore != "" {
		col, urlCol := "bio_en", "wikipedia_en_url"
		if n.Lang == "de" {
			col, urlCol = "bio_de", "wikipedia_de_url"
		}
		if _, err := tx.Exec(ctx, `UPDATE artist_info SET `+col+` = $2, `+urlCol+` = $3 WHERE artist_id = $1 AND bio_de IS NULL AND bio_en IS NULL`,
			a.id, restore, n.SourceURL); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE artist_info SET nfo_bio = nullif($2, '') WHERE artist_id = $1 AND nfo_bio IS DISTINCT FROM nullif($2, '')`,
		a.id, nfoBio); err != nil {
		return err
	}

	mbid := ""
	if a.mbid == "" && n.MBID != "" && n.MBID != musicbrainz.VariousArtistsID && a.listed &&
		(n.Name == "" || textnorm.Fold(n.Name) == textnorm.Fold(a.name)) {
		tag, err := tx.Exec(ctx, `UPDATE artists SET mbid = $2::uuid, mb_source = 'nfo', mb_status = 'matched', mb_checked_at = now()
			WHERE id = $1 AND mbid IS NULL`, a.id, n.MBID)
		if err != nil {
			return err
		}
		if tag.RowsAffected() > 0 {
			mbid = n.MBID
		}
	}

	// Genres we wrote ourselves must not count twice.
	genres := n.Genres
	if h := genreHash(genres); (n.Ours && h == n.GenreHash) || h == a.row.writtenGenres {
		genres = nil
	}
	if _, err := tx.Exec(ctx, `DELETE FROM artist_genres WHERE artist_id = $1 AND source = 'nfo'`, a.id); err != nil {
		return err
	}
	if len(genres) > 0 {
		if _, err := tx.Exec(ctx, `INSERT INTO artist_genres (artist_id, name, weight, source)
			SELECT $1, g, 1, 'nfo' FROM unnest($2::text[]) AS g`, a.id, genres); err != nil {
			return err
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	a.nfoBio = nfoBio
	if mbid != "" {
		a.mbid = mbid
	}
	if restore != "" {
		if n.Lang == "de" {
			a.bioDE, a.urlDE = restore, n.SourceURL
		} else {
			a.bioEN, a.urlEN = restore, n.SourceURL
		}
	}
	return nil
}

// readImage takes over the artist picture of the folder, and drops a local one
// that is gone.
func (p *pass) readImage(ctx context.Context, a *artist, l listing) error {
	r := &a.row
	f := l.primary
	if l.audio {
		f = nil // an album cover
	}
	if f == nil {
		r.imageName, r.imageStamp = "", ""
		return p.dropLocal(ctx, a)
	}
	r.imageName = f.name
	if p.s.o.Dir == "" {
		return nil
	}
	stamp := f.stamp(r.folder)
	if stamp == r.imageStamp {
		cached := filepath.Join(p.s.o.Dir, filepath.Base(a.imgPath))
		if a.imgSource != "local" {
			return nil
		}
		if _, err := os.Stat(cached); err == nil {
			return nil
		}
	}
	b, err := readFile(p.root, r.folder+"/"+f.name, maxImageBytes)
	ext := ""
	switch {
	case errors.Is(err, errTooLarge):
	case err != nil:
		p.s.log.Warn("cannot read artist picture", "folder", r.folder, "err", err)
		return nil
	default:
		ext = imageExt(b)
	}
	if ext == "" {
		p.s.log.Warn("artist picture skipped: not a JPEG, PNG or WebP up to 12 MB", "folder", r.folder, "file", f.name)
		r.imageStamp = stamp
		return p.dropLocal(ctx, a)
	}
	name := cacheName(b, ext)
	own := name == r.writtenImage || (a.imgSource != "local" && name == a.imgPath)
	if own {
		r.imageStamp = stamp
		if name == a.imgPath {
			return nil
		}
		return p.dropLocal(ctx, a)
	}
	if err := storeCache(p.s.o.Dir, name, b); err != nil {
		p.s.log.Warn("cannot store artist picture", "err", err)
		return nil
	}
	tx, err := p.s.o.Pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if err := ensureInfo(ctx, tx, a.id); err != nil {
		return err
	}
	tag, err := tx.Exec(ctx, `
		UPDATE artist_info SET image_source = 'local', image_path = $2, image_url = NULL, image_credit_url = NULL, image_rev = image_rev + 1
		 WHERE artist_id = $1 AND (image_source IS DISTINCT FROM 'local' OR image_path IS DISTINCT FROM $2)`, a.id, name)
	if err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return err
	}
	if tag.RowsAffected() > 0 {
		p.s.imagesRead.Add(1)
	}
	a.imgSource, a.imgPath = "local", name
	r.imageStamp = stamp
	return nil
}

// dropLocal forgets a picture that came from the artist folder and makes the
// artist due for the artist info job.
func (p *pass) dropLocal(ctx context.Context, a *artist) error {
	if a.imgSource != "local" {
		return nil
	}
	_, err := p.s.o.Pool.Exec(ctx, `
		UPDATE artist_info SET image_source = NULL, image_path = NULL, image_url = NULL, image_credit_url = NULL, checked_at = 'epoch'
		 WHERE artist_id = $1 AND image_source = 'local'`, a.id)
	a.imgSource, a.imgPath, a.lookedUp = "", "", false
	return err
}

// --- writing ---------------------------------------------------------------

// create writes a new file into the artist folder; nil if it didn't.
func (p *pass) create(folder, name string, b []byte) *file {
	if !p.write {
		return nil
	}
	f, err := writeNew(p.root, folder, name, b)
	switch {
	case err == nil:
		return f
	case errors.Is(err, os.ErrExist):
	case errors.Is(err, syscall.EROFS):
		p.write = false
		p.s.readOnly.Store(true)
		p.s.log.Warn("artist files are not written: the music folder is read-only", "err", err)
	default:
		if p.s.writeFailed.Add(1) == 1 {
			p.s.log.Warn("cannot write artist file", "folder", folder, "file", name, "err", err)
		}
	}
	return nil
}

func (p *pass) writeNFO(ctx context.Context, a *artist, l listing) {
	if l.hasNFO {
		return
	}
	// Wait for the first lookup, so the file isn't created half empty.
	if p.s.o.Online && a.mbid != "" && !a.lookedUp {
		return
	}
	n := nfo{Name: a.name, MBID: a.mbid}
	langs := []string{"en", "de"}
	if p.set.Language == "de" {
		langs = []string{"de", "en"}
	}
	for _, lang := range langs {
		bio, src := a.bioEN, a.urlEN
		if lang == "de" {
			bio, src = a.bioDE, a.urlDE
		}
		if bio != "" {
			n.Biography, n.Lang, n.SourceURL = cleanText(bio), lang, src
			break
		}
	}
	if n.MBID == "" && n.Biography == "" {
		return // nothing to say
	}
	genres, err := p.genres(ctx, a.id)
	if err != nil {
		p.s.log.Warn("artist files: genres unreadable", "err", err)
		return
	}
	n.Genres = cleanGenres(genres)
	f := p.create(a.row.folder, nfoName, renderNFO(n, time.Now()))
	if f == nil {
		return
	}
	p.s.nfoWritten.Add(1)
	a.row.nfoName, a.row.nfoStamp, a.row.nfoBroken = f.name, f.stamp(a.row.folder), false
	a.row.writtenBio, a.row.writtenGenres = "", genreHash(n.Genres)
	if n.Biography != "" {
		a.row.writtenBio = bioHash(n.Biography)
	}
}

// genres returns up to five genres of an artist: the top ones of the lookups,
// else the most common ones of their tracks and albums.
func (p *pass) genres(ctx context.Context, id int64) ([]string, error) {
	for _, q := range []string{
		`SELECT name FROM artist_genres WHERE artist_id = $1 AND source <> 'nfo' AND weight >= 0.5
		  GROUP BY name ORDER BY max(weight) DESC, name LIMIT 5`,
		`SELECT lower(coalesce(t.genre, al.genre)) FROM albums al JOIN tracks t ON t.album_id = al.id
		  WHERE al.artist_id = $1 AND coalesce(t.genre, al.genre) <> ''
		  GROUP BY 1 ORDER BY count(*) DESC, 1 LIMIT 5`,
	} {
		rows, err := p.s.o.Pool.Query(ctx, q, id)
		if err != nil {
			return nil, err
		}
		out, err := pgx.CollectRows(rows, pgx.RowTo[string])
		if err != nil || len(out) > 0 {
			return out, err
		}
	}
	return nil, nil
}

// writeImage puts the looked-up picture of the artist into the folder.
func (p *pass) writeImage(a *artist, l listing) {
	if !p.write || l.hasPrimary || p.s.o.Dir == "" || a.imgPath == "" || a.imgSource == "local" {
		return
	}
	cached, _, err := importer.OpenRegular(filepath.Join(p.s.o.Dir, filepath.Base(a.imgPath)))
	if err != nil {
		return
	}
	defer cached.Close()
	b, err := readLimited(cached, maxImageBytes)
	if err != nil || imageExt(b) == "" {
		return
	}
	ext := imageExt(b)
	f := p.create(a.row.folder, "folder"+ext, b)
	if f == nil {
		return
	}
	p.s.imagesWritten.Add(1)
	a.row.imageName, a.row.imageStamp, a.row.writtenImage = f.name, f.stamp(a.row.folder), cacheName(b, ext)
}

// writeBackdrop downloads the fanart.tv background into the folder.
func (p *pass) writeBackdrop(ctx context.Context, a *artist, l listing) {
	if !p.write || l.hasBackdrop || a.background == "" || !p.s.o.Online || p.s.o.Images == nil ||
		p.downloadFails >= maxDownloadFailures ||
		(a.row.backdropFailed != nil && time.Since(*a.row.backdropFailed) < retryBackdropAfter) {
		return
	}
	b, err := p.s.o.Images.Download(ctx, a.background, maxImageBytes)
	if ctx.Err() != nil {
		return
	}
	if err == nil && imageExt(b) == "" {
		err = errors.New("not an image")
	}
	if err != nil {
		p.downloadFails++
		now := time.Now().Truncate(time.Microsecond)
		a.row.backdropFailed = &now
		p.s.log.Warn("artist backdrop download failed", "artist", a.name, "err", err)
		return
	}
	p.downloadFails = 0
	a.row.backdropFailed = nil
	if f := p.create(a.row.folder, "backdrop"+imageExt(b), b); f != nil {
		p.s.imagesWritten.Add(1)
		a.row.backdropName = f.name
	}
}
