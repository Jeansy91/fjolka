package covercheck

// Import history: the albums of the library by their latest import, so that an
// admin can look at the covers of what came in and tick them off. It is derived
// from the download and leftover imports, so it covers past imports too; only
// the ticks are stored (cover_reviews).

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
)

// ErrBadCursor is returned for a cursor that History did not make.
var ErrBadCursor = errors.New("invalid cursor")

// States of the history filter.
const (
	HistoryOpen = "open"
	HistoryDone = "done"
	HistoryAll  = "all"
)

// Kinds of an import.
const (
	KindDownload = "download"
	KindUpgrade  = "upgrade"
	KindFolder   = "folder"
	// KindAdded is an album without any import: the scanner found it.
	KindAdded = "added"
)

// HistoryFilter selects entries of the import history.
type HistoryFilter struct {
	// State is open (the default), done or all.
	State string
	// Days limits to imports of the last so many days; 0 means no limit.
	Days int
	// Added includes albums without an import.
	Added bool
	// Limit is the page size (default 50, at most 200), Cursor the Next of the
	// previous page.
	Limit  int
	Cursor string
}

// HistoryItem is one album with its latest import.
type HistoryItem struct {
	AlbumID    int64     `json:"albumId"`
	Title      string    `json:"title"`
	Artist     string    `json:"artist"`
	ArtistID   int64     `json:"artistId"`
	Rev        int       `json:"rev"`
	HasCover   bool      `json:"hasCover"`
	HasRelease bool      `json:"hasRelease"`
	Kind       string    `json:"kind"`
	ImportedAt time.Time `json:"importedAt"`
	Reviewed   bool      `json:"reviewed"`
	// Width, Height, Format, Source and Issues come from the cover check; they
	// are empty while it has no result for the current cover.
	Width  int     `json:"width"`
	Height int     `json:"height"`
	Format string  `json:"format"`
	Source string  `json:"source"`
	Issues []Issue `json:"issues"`
}

// HistoryCounts are the numbers of open and ticked off albums.
type HistoryCounts struct {
	Open int `json:"open"`
	Done int `json:"done"`
}

// HistoryPage is one page of the history, newest first.
type HistoryPage struct {
	Items []HistoryItem `json:"items"`
	Next  string        `json:"next,omitempty"`
	// Total is the number of albums in the requested state.
	Total  int           `json:"total"`
	Counts HistoryCounts `json:"counts"`
}

// historyCursor is the position after the last item of a page.
type historyCursor struct {
	Micros int64 `json:"t"`
	ID     int64 `json:"i"`
}

func encodeHistoryCursor(at time.Time, id int64) string {
	b, _ := json.Marshal(historyCursor{at.UnixMicro(), id})
	return base64.RawURLEncoding.EncodeToString(b)
}

func decodeHistoryCursor(s string) (at *time.Time, id int64, err error) {
	if s == "" {
		return nil, 0, nil
	}
	var c historyCursor
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil || json.Unmarshal(b, &c) != nil || c.ID <= 0 {
		return nil, 0, ErrBadCursor
	}
	t := time.UnixMicro(c.Micros)
	// Outside these years the database cannot take the value.
	if y := t.Year(); y < 1 || y > 9999 {
		return nil, 0, ErrBadCursor
	}
	return &t, c.ID, nil
}

// historyCTE defines h(id, kind, at, reviewed): one row per album with its
// latest import. $1 includes albums without an import, $2 is the number of
// days to look back (0: all).
const historyCTE = `
	WITH imports AS (
		SELECT DISTINCT ON (mbid) mbid, kind, at
		  FROM (SELECT release_group_mbid AS mbid, CASE WHEN import_summary ? 'upgrade' THEN 'upgrade' ELSE 'download' END AS kind, imported_at AS at
		          FROM downloads WHERE status = 'imported' AND imported_at IS NOT NULL
		         UNION ALL
		        SELECT release_group_mbid, 'folder', updated_at
		          FROM leftover_items WHERE status = 'imported' AND release_group_mbid IS NOT NULL) x
		 ORDER BY mbid, at DESC, kind
	), h AS (
		SELECT al.id, coalesce(i.kind, 'added') AS kind, coalesce(i.at, al.created_at) AS at,
		       coalesce(cr.art_rev = al.art_rev AND cr.reviewed_at >= coalesce(i.at, al.created_at), false) AS reviewed
		  FROM albums al
		  LEFT JOIN imports i ON i.mbid = al.release_group_mbid
		  LEFT JOIN cover_reviews cr ON cr.album_id = al.id
		 WHERE (i.mbid IS NOT NULL OR $1::boolean)
		   AND ($2::int = 0 OR coalesce(i.at, al.created_at) >= now() - make_interval(days => $2::int))
	)`

// History returns one page of the import history, newest first.
func (s *Service) History(ctx context.Context, f HistoryFilter) (HistoryPage, error) {
	p := HistoryPage{Items: []HistoryItem{}}
	if f.State == "" {
		f.State = HistoryOpen
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	limit = min(limit, 200)
	after, afterID, err := decodeHistoryCursor(f.Cursor)
	if err != nil {
		return p, err
	}
	days := max(f.Days, 0)

	if err := s.pool.QueryRow(ctx, historyCTE+`
		SELECT count(*) FILTER (WHERE NOT reviewed), count(*) FILTER (WHERE reviewed) FROM h`,
		f.Added, days).Scan(&p.Counts.Open, &p.Counts.Done); err != nil {
		return p, err
	}
	switch f.State {
	case HistoryOpen:
		p.Total = p.Counts.Open
	case HistoryDone:
		p.Total = p.Counts.Done
	default:
		p.Total = p.Counts.Open + p.Counts.Done
	}

	// Only the albums of the page are joined with their details.
	rows, err := s.pool.Query(ctx, historyCTE+`, page AS (
		SELECT * FROM h
		 WHERE ($3::text = 'all' OR reviewed = ($3::text = 'done'))
		   AND ($4::timestamptz IS NULL OR (at, id) < ($4::timestamptz, $5::bigint))
		 ORDER BY at DESC, id DESC
		 LIMIT $6
	)
	SELECT al.id, al.title, ar.name, ar.id, al.art_rev, al.cover_path IS NOT NULL OR al.art_path IS NOT NULL,
	       al.release_group_mbid IS NOT NULL, p.kind, p.at, p.reviewed,
	       coalesce(cc.width, 0), coalesce(cc.height, 0), coalesce(cc.format, ''), coalesce(cc.source, ''),
	       CASE WHEN cc.status <> 'ignored' THEN cc.issues END
	  FROM page p
	  JOIN albums al ON al.id = p.id
	  JOIN artists ar ON ar.id = al.artist_id
	  LEFT JOIN cover_check cc ON cc.album_id = al.id AND `+currentCond+`
	 ORDER BY p.at DESC, p.id DESC`, f.Added, days, f.State, after, afterID, limit+1)
	if err != nil {
		return p, err
	}
	items, err := pgx.CollectRows(rows, func(row pgx.CollectableRow) (HistoryItem, error) {
		var it HistoryItem
		err := row.Scan(&it.AlbumID, &it.Title, &it.Artist, &it.ArtistID, &it.Rev, &it.HasCover, &it.HasRelease,
			&it.Kind, &it.ImportedAt, &it.Reviewed, &it.Width, &it.Height, &it.Format, &it.Source, &it.Issues)
		if it.Issues == nil {
			it.Issues = []Issue{}
		}
		return it, err
	})
	if err != nil {
		return p, err
	}
	if len(items) > limit {
		items = items[:limit]
		last := items[limit-1]
		p.Next = encodeHistoryCursor(last.ImportedAt, last.AlbumID)
	}
	p.Items = append(p.Items, items...)
	return p, nil
}

// Review names an album and the cover revision the admin saw.
type Review struct {
	AlbumID int64 `json:"albumId"`
	Rev     int   `json:"rev"`
}

// SetReviewed ticks albums off, or opens them again, and returns the ids it
// applied to. An album is only ticked off while Rev is still its current cover
// revision, so a cover that changed meanwhile stays open. Opening ignores Rev.
func (s *Service) SetReviewed(ctx context.Context, userID int64, items []Review, reviewed bool) ([]int64, error) {
	ids := make([]int64, len(items))
	revs := make([]int64, len(items))
	for i, it := range items {
		ids[i] = it.AlbumID
		revs[i] = int64(it.Rev)
	}
	var rows pgx.Rows
	var err error
	if reviewed {
		rows, err = s.pool.Query(ctx, `
			INSERT INTO cover_reviews (album_id, art_rev, reviewed_at, reviewed_by)
			SELECT DISTINCT al.id, al.art_rev, now(), $3::bigint
			  FROM unnest($1::bigint[], $2::bigint[]) AS x (id, rev)
			  JOIN albums al ON al.id = x.id AND al.art_rev = x.rev
			 ORDER BY al.id
			ON CONFLICT (album_id) DO UPDATE SET
			       art_rev = EXCLUDED.art_rev, reviewed_at = EXCLUDED.reviewed_at, reviewed_by = EXCLUDED.reviewed_by
			RETURNING album_id`, ids, revs, userID)
	} else {
		rows, err = s.pool.Query(ctx, `DELETE FROM cover_reviews WHERE album_id = ANY($1) RETURNING album_id`, ids)
	}
	if err != nil {
		return nil, err
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[int64])
	if applied == nil {
		applied = []int64{}
	}
	return applied, err
}
