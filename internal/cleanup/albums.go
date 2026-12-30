// Admins delete an album: its files go to the trash and its rows out of the
// database, and until the trash is emptied both come back with what people did
// with them.
//
// Each deletion is a run of its own (kind "delete"). The rows go first, with the
// snapshot in the undo log, then the files; so reverting the steps newest first
// brings the files back before the rows. That one way serves a deletion that
// fails, and a server that dies while deleting or restoring.
package cleanup

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/importer"
)

const (
	runDelete = "delete"
	opAlbum   = "album"
)

var (
	// ErrNoAlbum means the library has no album of that id.
	ErrNoAlbum = errors.New("there is no such album")
	// ErrExists means something has the place of what is to be restored.
	ErrExists = errors.New("the album is in the library again")
	// ErrFileProblem means a file of the album can't be moved safely.
	ErrFileProblem = errors.New("a file of the album can't be moved safely, nothing was changed")
)

// endedRun is the status of a deletion after its steps were reverted: one whose
// rows are still out (a file would not come back) stays restorable.
const endedRun = `UPDATE cleanup_runs r SET status = CASE
		WHEN EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = r.id AND u.op = 'album') THEN 'done'
		WHEN r.summary ? 'restoring' THEN 'undone' ELSE 'failed' END,
	finished_at = coalesce(r.finished_at, now()) WHERE r.id = $1`

// AlbumDeletion is what deleting an album did.
type AlbumDeletion struct {
	RunID int64 `json:"id"`
	// ArtistGone says the album artist has nothing else and is gone too.
	ArtistGone bool `json:"artistGone"`
}

// DeletionPreview is what deleting an album would take away.
type DeletionPreview struct {
	Tracks int   `json:"tracks"`
	Bytes  int64 `json:"bytes"`
	// Playlists counts the playlists that hold a song of the album.
	Playlists int `json:"playlists"`
	// Likes counts the likes of its songs and of the album, of everybody.
	Likes int `json:"likes"`
}

// DeletedAlbum is a deleted album that can be restored.
type DeletedAlbum struct {
	ID        int64     `json:"id"`
	Title     string    `json:"title"`
	Artist    string    `json:"artist"`
	Tracks    int       `json:"tracks"`
	Bytes     int64     `json:"bytes"`
	RemovedBy string    `json:"removedBy"`
	RemovedAt time.Time `json:"removedAt"`
}

// albumData is the data of an "album" undo step.
type albumData struct {
	Album int64  `json:"album"`
	Group string `json:"group,omitempty"`
	// Artists are all artists of the album, also those that stay: they may be
	// gone by the time of the restore.
	Artists rows `json:"artists"`
	Albums  rows `json:"albums"`
	Tracks  rows `json:"tracks"`
	// Rows holds, per table, what pointed at the album, its tracks or the
	// artists that went, and the wanted album with its downloads.
	Rows map[string]rows `json:"rows"`
}

// albumFile is a track of an album that is deleted.
type albumFile struct {
	id        int64
	stored    string // the path in the database
	path      string // as the disk spells it
	size      int64
	onTheDisk bool
}

type deletion struct {
	albumID              int64
	title, artist, group string
	files                []albumFile
	bytes                int64
}

// AlbumDeletionPreview says what deleting an album would take away.
func (s *Service) AlbumDeletionPreview(ctx context.Context, albumID int64) (DeletionPreview, error) {
	var p DeletionPreview
	err := s.pool.QueryRow(ctx, `
		SELECT (SELECT count(*) FROM tracks WHERE album_id = a.id),
		       (SELECT coalesce(sum(size), 0)::bigint FROM tracks WHERE album_id = a.id),
		       (SELECT count(DISTINCT p.playlist_id) FROM playlist_tracks p JOIN tracks t ON t.id = p.track_id WHERE t.album_id = a.id),
		       (SELECT count(*) FROM likes l JOIN tracks t ON t.id = l.track_id WHERE t.album_id = a.id)
		       + (SELECT count(*) FROM album_likes WHERE album_id = a.id)
		  FROM albums a WHERE a.id = $1`, albumID).Scan(&p.Tracks, &p.Bytes, &p.Playlists, &p.Likes)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNoAlbum
	}
	return p, err
}

// DeletedAlbums lists the deleted albums that can still be restored, newest first.
func (s *Service) DeletedAlbums(ctx context.Context) ([]DeletedAlbum, error) {
	list, err := s.pool.Query(ctx, `
		SELECT r.id, coalesce(r.summary->>'title', ''), coalesce(r.summary->>'artist', ''), coalesce((r.summary->>'tracks')::int, 0),
		       coalesce((r.summary->>'bytes')::bigint, 0), coalesce(r.summary->>'userName', ''), coalesce(r.finished_at, r.started_at)
		  FROM cleanup_runs r
		 WHERE r.kind = $1 AND r.status = 'done' AND EXISTS (SELECT 1 FROM cleanup_undo u WHERE u.run_id = r.id AND u.op = $2)
		 ORDER BY r.id DESC LIMIT 100`, runDelete, opAlbum)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(list, pgx.RowToStructByPos[DeletedAlbum])
}

// holdScanner keeps the library scanner away while files move.
func (s *Service) holdScanner() (func(), error) {
	if s.hold == nil {
		return func() {}, nil
	}
	release, err := s.hold()
	if err != nil {
		return nil, ErrScanRunning
	}
	return release, nil
}

// DeleteAlbum moves the files of an album to the trash and takes it out of the
// library. All of it happens or nothing.
func (s *Service) DeleteAlbum(ctx context.Context, albumID, userID int64) (AlbumDeletion, error) {
	var out AlbumDeletion
	if err := s.writable(); err != nil {
		return out, err
	}
	if err := s.begin("apply"); err != nil {
		return out, err
	}
	defer s.end()
	release, err := s.holdScanner()
	if err != nil {
		return out, err
	}
	defer release()
	d, err := s.planDeletion(ctx, albumID)
	if err != nil {
		return out, err
	}
	// Half a deletion helps nobody: it goes on when the request is given up.
	ctx = context.WithoutCancel(ctx)
	s.lists.start()
	defer s.lists.stop()
	// A path stored in another case than the disk has takes the disk's, so that
	// it matches the trashed file when it comes back.
	for _, f := range d.files {
		if f.path != f.stored {
			if err := s.remapPath(ctx, f.stored, f.path, f.id); err != nil {
				return out, err
			}
		}
	}
	var userName string
	if err := s.pool.QueryRow(ctx, `SELECT coalesce((SELECT display_name FROM users WHERE id = $1), '')`, userID).Scan(&userName); err != nil {
		return out, err
	}
	summary, _ := json.Marshal(map[string]any{
		"title": d.title, "artist": d.artist, "albumId": d.albumID, "tracks": len(d.files), "bytes": d.bytes,
		"userId": userID, "userName": userName, "group": d.group,
	})
	if err := s.pool.QueryRow(ctx, `INSERT INTO cleanup_runs (kind, category, total, summary) VALUES ($1, $2, $3, $4) RETURNING id`,
		runDelete, opAlbum, len(d.files), summary).Scan(&out.RunID); err != nil {
		return out, err
	}
	r := &runner{s: s, runID: out.RunID, coverDirs: map[string]bool{}, inUse: map[string]bool{}}
	out.ArtistGone, err = r.dropAlbum(ctx, d)
	if err == nil {
		err = r.trashAlbum(ctx, d)
	}
	if err == nil {
		err = s.finishDeletion(ctx, out.RunID, userID, d)
	}
	if err != nil {
		r.rollback(ctx, 0)
		s.finalExec(ctx, endedRun, out.RunID)
		return AlbumDeletion{}, fmt.Errorf("delete album %d: %w", albumID, err)
	}
	s.trash.changes.Add(1)
	s.log.Info("library cleanup: an album was deleted", "artist", d.artist, "album", d.title, "by", userName)
	return out, nil
}

// planDeletion reads the album and checks every file, before anything changes.
// A file that is missing is fine: its row goes anyway.
func (s *Service) planDeletion(ctx context.Context, albumID int64) (deletion, error) {
	d := deletion{albumID: albumID}
	err := s.pool.QueryRow(ctx, `
		SELECT al.title, ar.name, coalesce(al.release_group_mbid::text, '') FROM albums al
		  JOIN artists ar ON ar.id = coalesce(al.credited_artist_id, al.artist_id) WHERE al.id = $1`,
		albumID).Scan(&d.title, &d.artist, &d.group)
	if errors.Is(err, pgx.ErrNoRows) {
		return d, ErrNoAlbum
	}
	if err != nil {
		return d, err
	}
	// An import that writes a better copy of the album right now would bring it back.
	var importing bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM downloads WHERE release_group_mbid = nullif($1, '')::uuid AND status = 'importing')`, d.group).Scan(&importing); err != nil {
		return d, err
	}
	if importing {
		return d, ErrBusy
	}
	list, err := s.pool.Query(ctx, `SELECT id, path, size FROM tracks WHERE album_id = $1 ORDER BY disc_no, track_no, id`, albumID)
	if err != nil {
		return d, err
	}
	d.files, err = pgx.CollectRows(list, func(row pgx.CollectableRow) (albumFile, error) {
		var f albumFile
		err := row.Scan(&f.id, &f.stored, &f.size)
		return f, err
	})
	if err != nil {
		return d, err
	}
	if fi, err := s.disk.Lstat(filepath.Join(s.root, TrashDir)); err == nil && !fi.IsDir() {
		return d, fmt.Errorf("%w: the trash folder is not a folder", ErrFileProblem)
	}
	for i := range d.files {
		f := &d.files[i]
		d.bytes += f.size
		if err := s.checkAlbumFile(f); err != nil {
			return d, fmt.Errorf("%w: %s: %w", ErrFileProblem, s.relOf(f.stored), err)
		}
	}
	return d, nil
}

func (s *Service) checkAlbumFile(f *albumFile) error {
	p := filepath.Clean(f.stored)
	if !filepath.IsAbs(p) || p == s.root || !importer.Under(s.root, p) || s.inTrash(p) {
		return errOutside
	}
	f.path = s.realPath(p)
	_, err := s.regularFile(f.path)
	switch {
	case err == nil:
		f.onTheDisk = true
	case errors.Is(err, os.ErrNotExist):
		// The folder may still hold a cover, which must not lead outside either.
		if err := s.parentInside(f.path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return err
		}
	default:
		return err
	}
	return nil
}

// dropAlbum takes the rows of the album out of the database and logs them, in
// one transaction. It reports whether the album artist went too.
func (r *runner) dropAlbum(ctx context.Context, d deletion) (artistGone bool, err error) {
	s := r.s
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// Locked, so that no like or playlist entry appears between the snapshot and
	// the delete and gets lost.
	var albumArtist int64
	if err := tx.QueryRow(ctx, `SELECT artist_id FROM albums WHERE id = $1 FOR UPDATE`, d.albumID).Scan(&albumArtist); err != nil {
		return false, err
	}
	locked, err := tx.Query(ctx, `SELECT id FROM tracks WHERE album_id = $1 ORDER BY id FOR UPDATE`, d.albumID)
	if err != nil {
		return false, err
	}
	tracks, err := pgx.CollectRows(locked, pgx.RowTo[int64])
	if err != nil {
		return false, err
	}
	var artists, gone []int64
	if err := tx.QueryRow(ctx, `
		WITH mine AS (
		  SELECT x.id FROM albums al, unnest(ARRAY[al.artist_id, al.credited_artist_id]) AS x(id) WHERE al.id = $1
		  UNION
		  SELECT x.id FROM tracks t, unnest(ARRAY[t.artist_id, t.credited_artist_id]) AS x(id) WHERE t.album_id = $1)
		SELECT coalesce(array_agg(m.id), '{}'),
		       coalesce(array_agg(m.id) FILTER (WHERE
		           NOT EXISTS (SELECT 1 FROM albums al WHERE al.artist_id = m.id AND al.id <> $1)
		           AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.artist_id = m.id AND t.album_id <> $1)
		           AND NOT EXISTS (SELECT 1 FROM albums al WHERE al.credited_artist_id = m.id AND al.id <> $1)
		           AND NOT EXISTS (SELECT 1 FROM tracks t WHERE t.credited_artist_id = m.id AND t.album_id <> $1)), '{}')
		  FROM mine m WHERE m.id IS NOT NULL`, d.albumID).Scan(&artists, &gone); err != nil {
		return false, err
	}
	data, err := snapshotAlbum(ctx, tx, d, tracks, artists, gone)
	if err != nil {
		return false, err
	}
	b, err := json.Marshal(data)
	if err != nil {
		return false, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cleanup_undo (run_id, item_id, op, data) VALUES ($1, 0, $2, $3)`, r.runID, opAlbum, b); err != nil {
		return false, err
	}
	for _, q := range []struct {
		sql string
		arg any
	}{
		{`DELETE FROM tracks WHERE album_id = $1`, d.albumID},
		{`DELETE FROM albums WHERE id = $1`, d.albumID},
		{`DELETE FROM artists WHERE id = ANY($1)`, gone},
	} {
		if _, err := tx.Exec(ctx, q.sql, q.arg); err != nil {
			return false, err
		}
	}
	return slices.Contains(gone, albumArtist), tx.Commit(ctx)
}

// Tables that point at a track, album or artist and are not listed in perUser
// or placed. Similarity, popularity and mixes are built again.
var (
	albumTables  = []string{"cover_retouch", "cover_check", "cover_reviews"}
	artistTables = []string{"artist_info", "artist_files", "artist_genres"}
)

func snapshotAlbum(ctx context.Context, tx pgx.Tx, d deletion, tracks, artists, gone []int64) (albumData, error) {
	data := albumData{Album: d.albumID, Group: d.group, Rows: map[string]rows{}}
	var err error
	// add stores the rows of table whose column is one of ids.
	add := func(into *rows, table, column string, ids any) {
		if err != nil {
			return
		}
		var list pgx.Rows
		list, err = tx.Query(ctx, `SELECT to_jsonb(x) FROM `+table+` x WHERE x.`+column+` = ANY($1)`, ids)
		if err == nil {
			*into, err = pgx.CollectRows(list, pgx.RowTo[json.RawMessage])
		}
	}
	keep := func(table, column string, ids any) {
		var list rows
		add(&list, table, column, ids)
		if len(list) > 0 {
			data.Rows[table] = list
		}
	}
	add(&data.Artists, "artists", "id", artists)
	add(&data.Albums, "albums", "id", []int64{d.albumID})
	add(&data.Tracks, "tracks", "id", tracks)
	ids := map[string][]int64{"track_id": tracks, "album_id": {d.albumID}, "artist_id": gone}
	for _, t := range perUser {
		keep(t.table, t.column, ids[t.column])
	}
	for _, t := range placed {
		keep(t.table, t.column, tracks)
	}
	keep("lyrics", "track_id", tracks)
	for _, table := range albumTables {
		keep(table, "album_id", []int64{d.albumID})
	}
	for _, table := range artistTables {
		keep(table, "artist_id", gone)
	}
	if d.group != "" {
		// An album that is being upgraded is in the library as well.
		var list pgx.Rows
		if err == nil {
			list, err = tx.Query(ctx, `
				SELECT to_jsonb(w) || '{"status": "imported", "upgrade": false}' FROM wanted_albums w
				 WHERE w.release_group_mbid = $1::uuid AND (w.status = 'imported' OR w.upgrade)`, d.group)
		}
		var wanted rows
		if err == nil {
			wanted, err = pgx.CollectRows(list, pgx.RowTo[json.RawMessage])
		}
		if err == nil && len(wanted) > 0 {
			data.Rows["wanted_albums"] = wanted
			// Its history and the releases not to try again.
			list, err = tx.Query(ctx, `SELECT to_jsonb(x) FROM downloads x WHERE x.release_group_mbid = $1::uuid AND x.status IN ('imported', 'failed')`, d.group)
			if err == nil {
				data.Rows["downloads"], err = pgx.CollectRows(list, pgx.RowTo[json.RawMessage])
			}
		}
	}
	return data, err
}

// trashAlbum moves the audio files with their lyrics to the trash, then what is
// left in folders without music.
func (r *runner) trashAlbum(ctx context.Context, d deletion) error {
	s := r.s
	var dirs []string
	for _, f := range d.files {
		dirs = append(dirs, filepath.Dir(f.path))
		if !f.onTheDisk {
			continue
		}
		var lyrics []string
		if !s.sharesName(f.path) {
			lyrics = s.lyricsOf(f.path)
		}
		for _, p := range append([]string{f.path}, lyrics...) {
			if err := r.trashFile(ctx, 0, p); err != nil {
				return err
			}
		}
	}
	slices.Sort(dirs)
	for _, dir := range slices.Compact(dirs) {
		if err := r.trashRest(ctx, 0, dir, d.artist); err != nil {
			return err
		}
	}
	return nil
}

// finishDeletion lets go of the release group and ends the run. Another album
// of that group in the library keeps it wanted.
func (s *Service) finishDeletion(ctx context.Context, runID, userID int64, d deletion) error {
	var last bool
	if d.group != "" {
		if err := s.pool.QueryRow(ctx, `SELECT NOT EXISTS (SELECT 1 FROM albums WHERE release_group_mbid = $1::uuid)`, d.group).Scan(&last); err != nil {
			return err
		}
	}
	// Before the wanted row goes, which takes the downloads with it.
	if last && s.albumDeleted != nil {
		s.albumDeleted(ctx, d.group)
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	if last {
		if _, err := tx.Exec(ctx, `DELETE FROM wanted_albums WHERE release_group_mbid = $1::uuid`, d.group); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, `
			INSERT INTO deleted_albums (release_group_mbid, title, artist_name, deleted_by)
			VALUES ($1::uuid, $2, $3, (SELECT id FROM users WHERE id = $4))
			ON CONFLICT (release_group_mbid) DO UPDATE SET title = excluded.title, artist_name = excluded.artist_name,
			       deleted_by = excluded.deleted_by, deleted_at = now()`, d.group, d.title, d.artist, userID); err != nil {
			return err
		}
	}
	if _, err := tx.Exec(ctx, `UPDATE cleanup_runs SET status = 'done', done = total, finished_at = now() WHERE id = $1`, runID); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// --- restore ----------------------------------------------------------------

type trashStep struct{ from, to string } // from the trash back to the library

// RestoreAlbum brings a deleted album back and returns its id. All of it happens
// or nothing: with something in its place, nothing is touched.
func (s *Service) RestoreAlbum(ctx context.Context, runID int64) (int64, error) {
	if err := s.writable(); err != nil {
		return 0, err
	}
	if err := s.begin("undo"); err != nil {
		return 0, err
	}
	defer s.end()
	release, err := s.holdScanner()
	if err != nil {
		return 0, err
	}
	defer func() { release() }()
	data, steps, err := s.checkRestore(ctx, runID)
	if err != nil {
		return 0, err
	}
	ctx = context.WithoutCancel(ctx)
	// "restoring" says, also after a restart, that an admin wants it back.
	if _, err := s.pool.Exec(ctx, `UPDATE cleanup_runs SET status = 'running', summary = summary || '{"restoring": true}' WHERE id = $1`, runID); err != nil {
		return 0, err
	}
	albumID, err := s.restoreAlbum(ctx, runID, data, steps)
	if err != nil {
		s.finalExec(ctx, `UPDATE cleanup_runs SET status = 'done', summary = summary - 'restoring' WHERE id = $1`, runID)
		return 0, fmt.Errorf("restore album: %w", err)
	}
	s.trash.changes.Add(1)
	release()
	release = func() {}
	s.scanRestored(ctx, data)
	return albumID, nil
}

// checkRestore reads the undo log and makes sure every file can return.
func (s *Service) checkRestore(ctx context.Context, runID int64) (albumData, []trashStep, error) {
	var data albumData
	var raw []byte
	err := s.pool.QueryRow(ctx, `
		SELECT u.data FROM cleanup_undo u JOIN cleanup_runs r ON r.id = u.run_id
		 WHERE r.id = $1 AND r.kind = $2 AND r.status = 'done' AND u.op = $3`, runID, runDelete, opAlbum).Scan(&raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return data, nil, ErrNothingToDo
	}
	if err != nil {
		return data, nil, err
	}
	if err := json.Unmarshal(raw, &data); err != nil {
		return data, nil, err
	}
	var paths []string
	for _, row := range data.Tracks {
		p, err := field[string](row, "path")
		if err != nil {
			return data, nil, err
		}
		paths = append(paths, p)
	}
	var taken bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE path = ANY($1))`, paths).Scan(&taken); err != nil {
		return data, nil, err
	}
	if taken {
		return data, nil, ErrExists
	}
	list, err := s.pool.Query(ctx, `SELECT old_path, new_path FROM cleanup_undo WHERE run_id = $1 AND op = 'trash' ORDER BY id DESC`, runID)
	if err != nil {
		return data, nil, err
	}
	logged, err := pgx.CollectRows(list, pgx.RowToStructByPos[struct{ Old, New string }])
	if err != nil {
		return data, nil, err
	}
	steps := make([]trashStep, len(logged))
	for i, l := range logged {
		from, err1 := s.absOf(l.New)
		to, err2 := s.absOf(l.Old)
		if err := cmp.Or(err1, err2); err != nil {
			return data, nil, err
		}
		if err := s.free(to); errors.Is(err, os.ErrExist) {
			return data, nil, fmt.Errorf("%w: %s", ErrExists, l.Old)
		} else if err != nil {
			return data, nil, err
		}
		if _, err := s.regularFile(from); errors.Is(err, os.ErrNotExist) {
			return data, nil, fmt.Errorf("%w: the trash no longer holds %s", ErrNothingToDo, l.Old)
		} else if err != nil {
			return data, nil, fmt.Errorf("%w: %s: %w", ErrFileProblem, l.New, err)
		}
		steps[i] = trashStep{from, to}
	}
	return data, steps, nil
}

// restoreAlbum moves the files back, then the rows. When that fails the files go
// to the trash again, and the log stays as it was.
func (s *Service) restoreAlbum(ctx context.Context, runID int64, data albumData, steps []trashStep) (albumID int64, err error) {
	var moved []trashStep
	defer func() {
		if err == nil {
			return
		}
		for _, m := range slices.Backward(moved) {
			if back := s.moveInto(m.to, m.from); back != nil {
				s.log.Error("library cleanup: could not put a file back into the trash", "file", s.relOf(m.to), "err", back)
				continue
			}
			s.removeEmptyParents(filepath.Dir(m.to))
		}
	}()
	for _, st := range steps {
		if err := s.moveInto(st.from, st.to); err != nil {
			s.removeEmptyParents(filepath.Dir(st.to))
			return 0, err
		}
		moved = append(moved, st)
	}
	albumID, err = s.restoreRows(ctx, data, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, `DELETE FROM cleanup_undo WHERE run_id = $1`, runID); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `UPDATE cleanup_runs SET status = 'undone', undone_at = now() WHERE id = $1`, runID)
		return err
	})
	if err != nil {
		return 0, err
	}
	for _, m := range moved {
		s.removeEmptyParents(filepath.Dir(m.from))
	}
	return albumID, nil
}

// scanRestored reads the folders of the restored tracks.
func (s *Service) scanRestored(ctx context.Context, data albumData) {
	if s.scan == nil {
		return
	}
	dirs := map[string]bool{}
	for _, row := range data.Tracks {
		if p, err := field[string](row, "path"); err == nil {
			dirs[filepath.Dir(p)] = true
		}
	}
	for d := range dirs {
		if _, err := os.Stat(d); err != nil {
			continue
		}
		if err := s.scan(ctx, d, true); err != nil {
			s.log.Warn("library cleanup: scan of a folder failed, the next scan will find it", "err", err)
		}
	}
}

// field reads one column of a snapshot row.
func field[T any](row json.RawMessage, column string) (T, error) {
	var v T
	var m map[string]json.RawMessage
	if err := json.Unmarshal(row, &m); err != nil {
		return v, err
	}
	if raw, ok := m[column]; ok {
		return v, json.Unmarshal(raw, &v)
	}
	return v, nil
}

// withField is the row with another value in one column.
func withField(row json.RawMessage, column string, v any) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(row, &m); err != nil {
		return nil, err
	}
	b, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	m[column] = b
	return json.Marshal(m)
}

// restorer puts the rows of a deleted album back in one transaction.
type restorer struct {
	ctx  context.Context
	tx   pgx.Tx
	data albumData
	// ids maps, per column, the id a row had to the one it has now.
	ids map[string]map[int64]int64
}

// restoreRows brings back the rows of an album. What people changed since stays
// as they made it. done runs in the same transaction.
func (s *Service) restoreRows(ctx context.Context, data albumData, done func(pgx.Tx) error) (int64, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	rs := &restorer{ctx: ctx, tx: tx, data: data, ids: map[string]map[int64]int64{"artist_id": {}, "album_id": {}, "track_id": {}}}
	for _, step := range []func() error{rs.library, rs.userData, rs.playlists, rs.derived, rs.wanted} {
		if err := step(); err != nil {
			return 0, err
		}
	}
	if err := done(tx); err != nil {
		return 0, err
	}
	return rs.ids["album_id"][data.Album], tx.Commit(ctx)
}

// parent puts an artist or album back, or finds the one that took its place
// (the same key in column unique). It returns the id that stands for it now.
func (rs *restorer) parent(table, unique string, row json.RawMessage) (old, now int64, err error) {
	old, err1 := field[int64](row, "id")
	key, err2 := field[string](row, unique)
	if err := cmp.Or(err1, err2); err != nil {
		return 0, 0, err
	}
	err = rs.tx.QueryRow(rs.ctx, `SELECT id FROM `+table+` WHERE id = $1 OR `+unique+` = $2 ORDER BY (id = $1) DESC LIMIT 1`, old, key).Scan(&now)
	if errors.Is(err, pgx.ErrNoRows) {
		return old, old, insertRows(rs.ctx, rs.tx, table, rows{row})
	}
	return old, now, err
}

// library brings back artists, album and tracks.
func (rs *restorer) library() error {
	if err := rs.artists(rs.data.Artists); err != nil {
		return err
	}
	for _, row := range rs.data.Albums {
		row, err := rs.artistRefs(row)
		if err != nil {
			return err
		}
		old, now, err := rs.parent("albums", "album_key", row)
		if err != nil {
			return err
		}
		rs.ids["album_id"][old] = now
	}
	for _, row := range rs.data.Tracks {
		id, err1 := field[int64](row, "id")
		album, err2 := field[int64](row, "album_id")
		if err := cmp.Or(err1, err2); err != nil {
			return err
		}
		row, err := withField(row, "album_id", rs.ids["album_id"][album])
		if err != nil {
			return err
		}
		if row, err = rs.artistRefs(row); err != nil {
			return err
		}
		if err := insertRows(rs.ctx, rs.tx, "tracks", rows{row}); err != nil {
			return err
		}
		var there bool
		if err := rs.tx.QueryRow(rs.ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE id = $1)`, id).Scan(&there); err != nil {
			return err
		}
		if !there {
			return ErrExists
		}
		rs.ids["track_id"][id] = id
	}
	return nil
}

// artists brings back artist rows, or finds those that have their names now.
// Which row they are merged into is set once all of them are there.
func (rs *restorer) artists(list rows) error {
	merged := map[int64]int64{}
	for _, row := range list {
		into, err := field[*int64](row, "merged_into")
		if err != nil {
			return err
		}
		// Similar artists are fetched again: they are not in the snapshot.
		if row, err = withField(row, "similarity_checked_at", nil); err != nil {
			return err
		}
		if row, err = withField(row, "merged_into", nil); err != nil {
			return err
		}
		old, now, err := rs.parent("artists", "name_key", row)
		if err != nil {
			return err
		}
		rs.ids["artist_id"][old] = now
		if into != nil && old == now {
			merged[now] = *into
		}
	}
	for id, into := range merged {
		if now, ok := rs.ids["artist_id"][into]; ok {
			into = now
		}
		// Only into a row that is there and stands for itself.
		if _, err := rs.tx.Exec(rs.ctx, `UPDATE artists a SET merged_into = m.id FROM artists m
			WHERE a.id = $1 AND m.id = $2 AND m.id <> a.id AND m.merged_into IS NULL`, id, into); err != nil {
			return err
		}
	}
	return nil
}

// mainArtist is the artist that stands for an id now.
func (rs *restorer) mainArtist(id int64) (int64, error) {
	err := rs.tx.QueryRow(rs.ctx, `SELECT main_artist($1)`, id).Scan(&id)
	return id, err
}

// artistRefs points an album or track row at the artists there are now: the
// row of the name in its tags, and the artist that one belongs to today.
func (rs *restorer) artistRefs(row json.RawMessage) (json.RawMessage, error) {
	artist, err1 := field[int64](row, "artist_id")
	credited, err2 := field[*int64](row, "credited_artist_id") // missing in old snapshots
	if err := cmp.Or(err1, err2); err != nil {
		return nil, err
	}
	now := func(id int64) int64 {
		if n, ok := rs.ids["artist_id"][id]; ok {
			return n
		}
		return id
	}
	name := now(artist)
	if credited != nil {
		if ok, err := rs.there("artists", now(*credited)); err != nil {
			return nil, err
		} else if ok {
			name = now(*credited)
		}
	}
	main, err := rs.mainArtist(name)
	if err != nil {
		return nil, err
	}
	if row, err = withField(row, "artist_id", main); err != nil {
		return nil, err
	}
	var other *int64
	if name != main {
		other = &name
	}
	return withField(row, "credited_artist_id", other)
}

// there reports whether table has a row with this id.
func (rs *restorer) there(table string, id int64) (bool, error) {
	var ok bool
	err := rs.tx.QueryRow(rs.ctx, `SELECT EXISTS (SELECT 1 FROM `+table+` WHERE id = $1)`, id).Scan(&ok)
	return ok, err
}

// remap points the column of a row at the id that stands for the old one.
func (rs *restorer) remap(row json.RawMessage, column string) (json.RawMessage, int64, error) {
	old, err := field[int64](row, column)
	if err != nil {
		return nil, 0, err
	}
	now, ok := rs.ids[column][old]
	if !ok {
		return nil, 0, fmt.Errorf("restore: %s %d is unknown", column, old)
	}
	row, err = withField(row, column, now)
	return row, now, err
}

// userData brings back likes, ratings and bookmarks of the people still there.
func (rs *restorer) userData() error {
	for _, t := range perUser {
		for _, row := range rs.data.Rows[t.table] {
			row, id, err := rs.remap(row, t.column)
			if err != nil {
				return err
			}
			// What people had on an artist belongs to the one it is now part of.
			if t.column == "artist_id" {
				if id, err = rs.mainArtist(id); err != nil {
					return err
				}
				if row, err = withField(row, t.column, id); err != nil {
					return err
				}
			}
			user, err := field[int64](row, "user_id")
			if err != nil {
				return err
			}
			if ok, err := rs.there("users", user); err != nil || !ok {
				if err != nil {
					return err
				}
				continue
			}
			if t.excludes != "" {
				var ruled bool
				if err := rs.tx.QueryRow(rs.ctx, `SELECT EXISTS (SELECT 1 FROM `+t.excludes+` WHERE user_id = $1 AND `+t.column+` = $2)`, user, id).Scan(&ruled); err != nil {
					return err
				}
				if ruled {
					continue
				}
			}
			if err := insertRows(rs.ctx, rs.tx, t.table, rows{row}); err != nil {
				return err
			}
		}
	}
	return nil
}

// playlists puts the songs back into what lists them: entries that were removed
// with the track come back, references that were emptied are set again.
func (rs *restorer) playlists() error {
	if err := rs.playlistTracks(); err != nil {
		return err
	}
	for _, row := range rs.data.Rows["theme_tracks"] {
		theme, err := field[int64](row, "theme_id")
		if err != nil {
			return err
		}
		if ok, err := rs.there("theme_playlists", theme); err != nil {
			return err
		} else if ok {
			if err := insertRows(rs.ctx, rs.tx, "theme_tracks", rows{row}); err != nil {
				return err
			}
		}
	}
	// Only where nothing else took the place since.
	for table, q := range map[string]string{
		"plays": `UPDATE plays x SET track_id = o.track_id FROM jsonb_populate_record(NULL::plays, $1) o
			WHERE x.id = o.id AND x.track_id IS NULL`,
		"playlist_import_tracks": `UPDATE playlist_import_tracks x SET song_id = o.song_id FROM jsonb_populate_record(NULL::playlist_import_tracks, $1) o
			WHERE x.import_id = o.import_id AND x.position = o.position AND x.song_id IS NULL`,
		"playback_devices": `UPDATE playback_devices x SET track_id = o.track_id FROM jsonb_populate_record(NULL::playback_devices, $1) o
			WHERE x.user_id = o.user_id AND x.device_id = o.device_id AND x.track_id IS NULL`,
	} {
		for _, row := range rs.data.Rows[table] {
			if _, err := rs.tx.Exec(rs.ctx, q, row); err != nil {
				return fmt.Errorf("restore %s: %w", table, err)
			}
		}
	}
	return nil
}

// playlistTracks puts entries back at their place, or at the end of the list
// when something else is there by now.
func (rs *restorer) playlistTracks() error {
	type entry struct {
		Playlist int64 `json:"playlist_id"`
		Position int   `json:"position"`
		Track    int64 `json:"track_id"`
	}
	var list []entry
	for _, row := range rs.data.Rows["playlist_tracks"] {
		var e entry
		if err := json.Unmarshal(row, &e); err != nil {
			return err
		}
		list = append(list, e)
	}
	slices.SortFunc(list, func(a, b entry) int {
		return cmp.Or(cmp.Compare(a.Playlist, b.Playlist), cmp.Compare(a.Position, b.Position))
	})
	for _, e := range list {
		if _, err := rs.tx.Exec(rs.ctx, `
			INSERT INTO playlist_tracks (playlist_id, position, track_id)
			SELECT p.id, CASE WHEN EXISTS (SELECT 1 FROM playlist_tracks o WHERE o.playlist_id = p.id AND o.position = $2)
			                  THEN (SELECT max(o.position) + 1 FROM playlist_tracks o WHERE o.playlist_id = p.id) ELSE $2 END, $3
			  FROM playlists p WHERE p.id = $1`, e.Playlist, e.Position, e.Track); err != nil {
			return fmt.Errorf("restore playlist_tracks: %w", err)
		}
	}
	return nil
}

// derived brings back what was fetched or decided about tracks, album and
// artists.
func (rs *restorer) derived() error {
	if err := insertRows(rs.ctx, rs.tx, "lyrics", rs.data.Rows["lyrics"]); err != nil {
		return err
	}
	// Cover decisions are about the old cover: not for an album that took its place.
	if rs.ids["album_id"][rs.data.Album] == rs.data.Album {
		for _, table := range albumTables {
			for _, row := range rs.data.Rows[table] {
				row, err := rs.orNull(row, "reviewed_by", "users")
				if err != nil {
					return err
				}
				if err := insertRows(rs.ctx, rs.tx, table, rows{row}); err != nil {
					return err
				}
			}
		}
	}
	for _, table := range artistTables {
		for _, row := range rs.data.Rows[table] {
			row, _, err := rs.remap(row, "artist_id")
			if err != nil {
				return err
			}
			if err := insertRows(rs.ctx, rs.tx, table, rows{row}); err != nil {
				return err
			}
		}
	}
	return nil
}

// orNull empties a reference of a row to something that is gone.
func (rs *restorer) orNull(row json.RawMessage, column, table string) (json.RawMessage, error) {
	id, err := field[*int64](row, column)
	if err != nil || id == nil {
		return row, err
	}
	if ok, err := rs.there(table, *id); err != nil || ok {
		return row, err
	}
	return withField(row, column, nil)
}

// wanted brings back the wanted album and lets automatic jobs fetch it again.
func (rs *restorer) wanted() error {
	for _, t := range []struct {
		table string
		refs  map[string]string
	}{
		{"wanted_albums", map[string]string{"requested_by": "users", "quality_profile_id": "quality_profiles"}},
		{"downloads", map[string]string{"client_id": "download_clients"}},
	} {
		for _, row := range rs.data.Rows[t.table] {
			var err error
			for column, table := range t.refs {
				if row, err = rs.orNull(row, column, table); err != nil {
					return err
				}
			}
			if err := insertRows(rs.ctx, rs.tx, t.table, rows{row}); err != nil {
				return err
			}
		}
	}
	if rs.data.Group == "" {
		return nil
	}
	_, err := rs.tx.Exec(rs.ctx, `DELETE FROM deleted_albums WHERE release_group_mbid = $1::uuid`, rs.data.Group)
	return err
}

// revertAlbum puts the rows of a deletion back while its run is rolled back, and
// drops the step with them, so that it can't happen twice.
func (s *Service) revertAlbum(ctx context.Context, o undoOp) error {
	var data albumData
	if err := json.Unmarshal(o.data, &data); err != nil {
		return err
	}
	_, err := s.restoreRows(ctx, data, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, `DELETE FROM cleanup_undo WHERE id = $1`, o.id)
		return err
	})
	return err
}
