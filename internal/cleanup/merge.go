// Merging the track of a discarded file into the track of the kept one, with a
// snapshot in the undo log that brings both back.
package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/trackdata"
)

func itoa(n int64) string { return strconv.FormatInt(n, 10) }

type rows = []json.RawMessage

// mergeData is what a merge changes, as it was before.
type mergeData struct {
	Loser  int64 `json:"loser"`
	Winner int64 `json:"winner"`
	// Keeper had no track of its own: the discarded one took over its path.
	Path  string `json:"path,omitempty"`
	Size  int64  `json:"size,omitempty"`
	Mtime int64  `json:"mtime,omitempty"`
	// Artists, Albums and Tracks are rows that may be gone afterwards.
	Artists rows `json:"artists,omitempty"`
	Albums  rows `json:"albums,omitempty"`
	Tracks  rows `json:"tracks,omitempty"`
	// Rows holds, per table, the rows that pointed at the discarded track,
	// album or artist.
	Rows map[string]rows `json:"rows,omitempty"`
	// Had holds, per table, the people who had a row for the kept one already.
	Had map[string][]int64 `json:"had,omitempty"`
	// Kept maps a column to the id rows moved to.
	Kept map[string]int64 `json:"kept,omitempty"`
}

// perUser are the tables with one row per person and thing, and the table that
// rules a row out: nobody both likes and dislikes a song.
var perUser = []struct{ table, column, excludes string }{
	{"likes", "track_id", "dislikes"},
	{"dislikes", "track_id", "likes"},
	{"track_ratings", "track_id", ""},
	{"bookmarks", "track_id", ""},
	{"album_likes", "album_id", ""},
	{"album_ratings", "album_id", ""},
	{"artist_likes", "artist_id", ""},
	{"artist_ratings", "artist_id", ""},
}

// placed are the tables whose rows keep their place when the track changes.
var placed = []struct {
	table, column string
	key           []string
}{
	{"playlist_tracks", "track_id", []string{"playlist_id", "position"}},
	{"playlist_import_tracks", "song_id", []string{"import_id", "position"}},
	{"playback_devices", "track_id", []string{"user_id", "device_id"}},
	{"theme_tracks", "track_id", []string{"theme_id", "pos"}},
	{"plays", "track_id", []string{"id"}},
}

func jsonRows(ctx context.Context, tx pgx.Tx, table, column string, id int64) (rows, error) {
	r, err := tx.Query(ctx, `SELECT to_jsonb(x) FROM `+table+` x WHERE x.`+column+` = $1`, id)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(r, pgx.RowTo[json.RawMessage])
}

// merge gives what people did with the track of loser to the track of keeper
// and removes the row of loser. Where the library has no track for keeper, the
// row of loser takes over its path instead. Data and undo step are one
// transaction.
func (r *runner) merge(ctx context.Context, itemID int64, loser, keeper string) error {
	s := r.s
	ctx = context.WithoutCancel(ctx)
	fi, err := s.regularFile(keeper)
	if err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	d := mergeData{Rows: map[string]rows{}, Had: map[string][]int64{}}
	var album, artist, winAlbum, winArtist int64
	err = tx.QueryRow(ctx, `SELECT t.id, t.album_id, al.artist_id, t.size, t.mtime_us FROM tracks t JOIN albums al ON al.id = t.album_id WHERE t.path = $1 FOR UPDATE OF t`, loser).
		Scan(&d.Loser, &album, &artist, &d.Size, &d.Mtime)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // nothing was ever done with that file
	}
	if err != nil {
		return err
	}
	op, old, now := "merge", s.relOf(loser), s.relOf(keeper)
	err = tx.QueryRow(ctx, `SELECT t.id, t.album_id, al.artist_id FROM tracks t JOIN albums al ON al.id = t.album_id WHERE t.path = $1`, keeper).Scan(&d.Winner, &winAlbum, &winArtist)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		op, d.Path = "repath", keeper
		if _, err := tx.Exec(ctx, `UPDATE tracks SET path = $2, size = $3, mtime_us = 0 WHERE id = $1`, d.Loser, keeper, fi.Size()); err != nil {
			return err
		}
	case err != nil:
		return err
	default:
		if err := r.carry(ctx, tx, &d, album, artist, winAlbum, winArtist); err != nil {
			return err
		}
	}
	b, err := json.Marshal(d)
	if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO cleanup_undo (run_id, item_id, op, old_path, new_path, data) VALUES ($1, $2, $3, $4, $5, $6)`,
		r.runID, itemID, op, old, now, b); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

func (r *runner) carry(ctx context.Context, tx pgx.Tx, d *mergeData, album, artist, winAlbum, winArtist int64) error {
	// The album and artist go with their last track; their likes move on then.
	var albumGoes, artistGoes bool
	if err := tx.QueryRow(ctx, `
		SELECT $1::bigint <> $2::bigint AND NOT EXISTS (SELECT 1 FROM tracks WHERE album_id = $1 AND id <> $3),
		       $4::bigint <> $5::bigint AND NOT EXISTS (SELECT 1 FROM tracks t JOIN albums al ON al.id = t.album_id WHERE (al.artist_id = $4 OR t.artist_id = $4) AND t.id <> $3)`,
		album, winAlbum, d.Loser, artist, winArtist).Scan(&albumGoes, &artistGoes); err != nil {
		return err
	}
	var err error
	if d.Tracks, err = jsonRows(ctx, tx, "tracks", "id", d.Loser); err != nil {
		return err
	}
	if d.Albums, err = jsonRows(ctx, tx, "albums", "id", album); err != nil {
		return err
	}
	r2, err := tx.Query(ctx, `
		SELECT to_jsonb(a) FROM artists a WHERE a.id IN (
		    SELECT unnest(ARRAY[artist_id, credited_artist_id]) FROM albums WHERE id = $1
		    UNION SELECT unnest(ARRAY[artist_id, credited_artist_id]) FROM tracks WHERE id = $2)`, album, d.Loser)
	if err != nil {
		return err
	}
	if d.Artists, err = pgx.CollectRows(r2, pgx.RowTo[json.RawMessage]); err != nil {
		return err
	}
	// What the kept track, album or artist has already stays as it is.
	ids := map[string][2]int64{"track_id": {d.Loser, d.Winner}}
	if albumGoes {
		ids["album_id"] = [2]int64{album, winAlbum}
	}
	if artistGoes {
		ids["artist_id"] = [2]int64{artist, winArtist}
	}
	d.Kept = map[string]int64{}
	for column, id := range ids {
		d.Kept[column] = id[1]
	}
	for _, t := range perUser {
		id, ok := ids[t.column]
		if !ok {
			continue
		}
		if d.Rows[t.table], err = jsonRows(ctx, tx, t.table, t.column, id[0]); err != nil {
			return err
		}
		q := `SELECT user_id FROM ` + t.table + ` WHERE ` + t.column + ` = $1`
		if t.excludes != "" {
			q += ` UNION SELECT user_id FROM ` + t.excludes + ` WHERE ` + t.column + ` = $1`
		}
		r3, err := tx.Query(ctx, q, id[1])
		if err != nil {
			return err
		}
		if d.Had[t.table], err = pgx.CollectRows(r3, pgx.RowTo[int64]); err != nil {
			return err
		}
		if t.column != "track_id" {
			if _, err := tx.Exec(ctx, `UPDATE `+t.table+` x SET `+t.column+` = $2 WHERE `+t.column+` = $1
				AND NOT EXISTS (SELECT 1 FROM `+t.table+` o WHERE o.user_id = x.user_id AND o.`+t.column+` = $2)`, id[0], id[1]); err != nil {
				return err
			}
		}
	}
	for _, t := range placed {
		if d.Rows[t.table], err = jsonRows(ctx, tx, t.table, t.column, d.Loser); err != nil {
			return err
		}
	}
	// Queues and fetched lyrics have no column the lists above cover.
	r4, err := tx.Query(ctx, `SELECT to_jsonb(q) FROM play_queues q WHERE $1 = ANY(q.track_ids)`, d.Loser)
	if err != nil {
		return err
	}
	if d.Rows["play_queues"], err = pgx.CollectRows(r4, pgx.RowTo[json.RawMessage]); err != nil {
		return err
	}
	if d.Rows["lyrics"], err = jsonRows(ctx, tx, "lyrics", "track_id", d.Loser); err != nil {
		return err
	}
	if err := trackdata.Carry(ctx, tx, d.Loser, d.Winner); err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `DELETE FROM tracks WHERE id = $1`, d.Loser)
	return err
}

// insertRows puts snapshot rows back where nothing has their keys.
func insertRows(ctx context.Context, tx pgx.Tx, table string, list rows) error {
	if len(list) == 0 {
		return nil
	}
	// Generated columns can't be written.
	var cols string
	if err := tx.QueryRow(ctx, `SELECT string_agg(quote_ident(column_name), ', ') FROM information_schema.columns
		WHERE table_schema = current_schema() AND table_name = $1 AND is_generated = 'NEVER'`, table).Scan(&cols); err != nil {
		return err
	}
	for _, row := range list {
		if _, err := tx.Exec(ctx, `INSERT INTO `+table+` (`+cols+`) OVERRIDING SYSTEM VALUE SELECT `+cols+` FROM jsonb_populate_record(NULL::`+table+`, $1) ON CONFLICT DO NOTHING`, row); err != nil {
			return fmt.Errorf("restore %s: %w", table, err)
		}
	}
	return nil
}

// unmerge brings the discarded track back with what it had. What people have
// changed since stays as they made it.
func (s *Service) unmerge(ctx context.Context, data []byte) error {
	var d mergeData
	if err := json.Unmarshal(data, &d); err != nil {
		return err
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	// An artist row may have another id by now, or be part of another one.
	rs := &restorer{ctx: ctx, tx: tx, ids: map[string]map[int64]int64{"artist_id": {}}}
	if err := rs.artists(d.Artists); err != nil {
		return err
	}
	for _, t := range []struct {
		table string
		list  rows
	}{{"albums", d.Albums}, {"tracks", d.Tracks}} {
		for _, row := range t.list {
			row, err := rs.artistRefs(row)
			if err != nil {
				return err
			}
			if err := insertRows(ctx, tx, t.table, rows{row}); err != nil {
				return err
			}
		}
	}
	var there bool
	if err := tx.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE id = $1)`, d.Loser).Scan(&there); err != nil {
		return err
	}
	if !there {
		return errors.New("the track can't be restored")
	}
	for _, t := range placed {
		for _, row := range d.Rows[t.table] {
			match := make([]string, len(t.key))
			for i, k := range t.key {
				match[i] = `x.` + k + ` = o.` + k
			}
			tag, err := tx.Exec(ctx, `UPDATE `+t.table+` x SET `+t.column+` = $2 FROM jsonb_populate_record(NULL::`+t.table+`, $1) o
				WHERE `+strings.Join(match, " AND ")+` AND x.`+t.column+` = $3`, row, d.Loser, d.Winner)
			if err != nil {
				return err
			}
			// A theme that had both lost this entry.
			if t.table == "theme_tracks" && tag.RowsAffected() == 0 {
				if _, err := tx.Exec(ctx, `INSERT INTO theme_tracks SELECT o.* FROM jsonb_populate_record(NULL::theme_tracks, $1) o
					WHERE EXISTS (SELECT 1 FROM theme_playlists p WHERE p.id = o.theme_id) ON CONFLICT DO NOTHING`, row); err != nil {
					return err
				}
			}
		}
	}
	for _, t := range perUser {
		had := map[int64]bool{}
		for _, u := range d.Had[t.table] {
			had[u] = true
		}
		for _, row := range d.Rows[t.table] {
			var v struct {
				User int64 `json:"user_id"`
			}
			if err := json.Unmarshal(row, &v); err != nil {
				return err
			}
			// The row that moved to the kept one goes, unless changed since.
			if !had[v.User] {
				if _, err := tx.Exec(ctx, `DELETE FROM `+t.table+` x WHERE x.user_id = $2 AND x.`+t.column+` = $3
					AND to_jsonb(x) - $4::text = $1::jsonb - $4::text`, row, v.User, d.Kept[t.column], t.column); err != nil {
					return err
				}
			}
			if err := insertRows(ctx, tx, t.table, rows{row}); err != nil {
				return err
			}
		}
	}
	for _, row := range d.Rows["play_queues"] {
		if _, err := tx.Exec(ctx, `UPDATE play_queues x SET track_ids = o.track_ids FROM jsonb_populate_record(NULL::play_queues, $1) o
			WHERE x.user_id = o.user_id AND x.track_ids = array_replace(o.track_ids, $2::bigint, $3::bigint)`, row, d.Loser, d.Winner); err != nil {
			return err
		}
	}
	if err := insertRows(ctx, tx, "lyrics", d.Rows["lyrics"]); err != nil {
		return err
	}
	return tx.Commit(ctx)
}
