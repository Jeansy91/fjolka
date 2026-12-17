package lyrics

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	"go.senan.xyz/taglib"
)

// Lyrics is what the API returns. Exactly one of Lines and Text is set,
// unless nothing was found or the song is instrumental.
type Lyrics struct {
	// Source is "file" (.lrc next to the audio), "tags", "lrclib" or "" if
	// there are none.
	Source       string `json:"source"`
	Lines        []Line `json:"lines,omitempty"`
	Text         string `json:"text,omitempty"`
	Instrumental bool   `json:"instrumental,omitempty"`
}

// Track is what a lookup needs to know about a song.
type Track struct {
	ID         int64
	Path       string // absolute, already checked to be inside the library
	Title      string
	Artist     string
	Album      string
	DurationMS int
}

// How long "LRCLIB had nothing" is remembered before asking again.
const retryAfter = 30 * 24 * time.Hour

type Service struct {
	pool *pgxpool.Pool
	// Online enables LRCLIB. Without it only local lyrics are used.
	online  bool
	baseURL string
	client  *http.Client
}

// New creates the service. baseURL is LRCLIB's API root; empty means the
// public instance.
func New(pool *pgxpool.Pool, online bool, baseURL string) *Service {
	if baseURL == "" {
		baseURL = "https://lrclib.net"
	}
	return &Service{pool: pool, online: online, baseURL: strings.TrimRight(baseURL, "/"), client: &http.Client{Timeout: 8 * time.Second}}
}

// Get finds lyrics for a track: .lrc file, then tags, then LRCLIB.
func (s *Service) Get(ctx context.Context, t Track) (Lyrics, error) {
	if l, ok := fromFile(t.Path); ok {
		return l, nil
	}
	if l, ok := fromTags(t.Path); ok {
		return l, nil
	}
	if !s.online {
		return Lyrics{}, nil
	}
	l, fresh, err := s.cached(ctx, t.ID)
	if err != nil || fresh {
		return l, err
	}
	l, err = s.fetch(ctx, t)
	if err != nil {
		// LRCLIB being down is not an error for the listener.
		return Lyrics{}, nil //nolint:nilerr // reported as "no lyrics"
	}
	return l, s.store(ctx, t.ID, l)
}

// maxLRCBytes caps what is read of a .lrc file; real lyrics are far smaller.
const maxLRCBytes = 1 << 20

func fromFile(audio string) (Lyrics, bool) {
	base := strings.TrimSuffix(audio, extOf(audio))
	for _, ext := range []string{".lrc", ".LRC"} {
		b, err := readLRC(base + ext)
		if err != nil {
			continue
		}
		return decode("file", string(b))
	}
	return Lyrics{}, false
}

// readLRC reads a lyrics file that is a regular file (no link, pipe or device)
// and not larger than maxLRCBytes.
func readLRC(path string) ([]byte, error) {
	fi, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !fi.Mode().IsRegular() || fi.Size() > maxLRCBytes {
		return nil, errors.New("not a lyrics file")
	}
	f, err := os.Open(path) //nolint:gosec // next to a library file, checked above
	if err != nil {
		return nil, err
	}
	defer f.Close()
	if st, err := f.Stat(); err != nil || !os.SameFile(fi, st) {
		return nil, errors.New("not a lyrics file")
	}
	b, err := io.ReadAll(io.LimitReader(f, maxLRCBytes+1))
	if err != nil {
		return nil, err
	}
	if len(b) > maxLRCBytes {
		return nil, errors.New("lyrics file too large")
	}
	return b, nil
}

func fromTags(audio string) (Lyrics, bool) {
	tags, err := taglib.ReadTags(audio)
	if err != nil {
		return Lyrics{}, false
	}
	for _, key := range []string{taglib.Lyrics, "UNSYNCEDLYRICS", "SYNCEDLYRICS"} {
		for _, v := range tags[key] {
			if l, ok := decode("tags", v); ok {
				return l, true
			}
		}
	}
	return Lyrics{}, false
}

// decode turns stored text into Lyrics, synced if it has timestamps.
func decode(source, text string) (Lyrics, bool) {
	if !utf8.ValidString(text) {
		text = strings.ToValidUTF8(text, "")
	}
	text = strings.TrimSpace(strings.ReplaceAll(text, "\r\n", "\n"))
	if text == "" {
		return Lyrics{}, false
	}
	if lines, ok := Parse(text); ok {
		return Lyrics{Source: source, Lines: lines}, true
	}
	return Lyrics{Source: source, Text: text}, true
}

func extOf(p string) string {
	if i := strings.LastIndexByte(p, '.'); i > strings.LastIndexByte(p, '/') {
		return p[i:]
	}
	return ""
}

func (s *Service) cached(ctx context.Context, trackID int64) (Lyrics, bool, error) {
	var synced, plain *string
	var instrumental bool
	var fetched time.Time
	err := s.pool.QueryRow(ctx, `SELECT synced, plain, instrumental, fetched_at FROM lyrics WHERE track_id = $1`, trackID).
		Scan(&synced, &plain, &instrumental, &fetched)
	if errors.Is(err, pgx.ErrNoRows) {
		return Lyrics{}, false, nil
	}
	if err != nil {
		return Lyrics{}, false, err
	}
	l := Lyrics{Instrumental: instrumental}
	switch {
	case synced != nil:
		l, _ = decode("lrclib", *synced)
	case plain != nil:
		l, _ = decode("lrclib", *plain)
	}
	if instrumental {
		l.Source = "lrclib"
	}
	found := synced != nil || plain != nil || instrumental
	return l, found || time.Since(fetched) < retryAfter, nil
}

type lrclibRecord struct {
	Instrumental bool    `json:"instrumental"`
	PlainLyrics  *string `json:"plainLyrics"`
	SyncedLyrics *string `json:"syncedLyrics"`
}

func (s *Service) fetch(ctx context.Context, t Track) (Lyrics, error) {
	q := url.Values{}
	q.Set("track_name", t.Title)
	q.Set("artist_name", t.Artist)
	if t.Album != "" {
		q.Set("album_name", t.Album)
	}
	if t.DurationMS > 0 {
		q.Set("duration", strconv.Itoa((t.DurationMS+500)/1000))
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, s.baseURL+"/api/get?"+q.Encode(), nil)
	if err != nil {
		return Lyrics{}, err
	}
	// LRCLIB asks clients to identify themselves.
	req.Header.Set("User-Agent", "Fjolka (self-hosted music server)")
	res, err := s.client.Do(req)
	if err != nil {
		return Lyrics{}, err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotFound {
		return Lyrics{}, nil
	}
	if res.StatusCode != http.StatusOK {
		return Lyrics{}, fmt.Errorf("lrclib: %s", res.Status)
	}
	var rec lrclibRecord
	if err := json.NewDecoder(io.LimitReader(res.Body, 1<<20)).Decode(&rec); err != nil {
		return Lyrics{}, err
	}
	l := Lyrics{Instrumental: rec.Instrumental}
	if rec.SyncedLyrics != nil {
		l, _ = decode("lrclib", *rec.SyncedLyrics)
	}
	if l.Source == "" && rec.PlainLyrics != nil {
		l, _ = decode("lrclib", *rec.PlainLyrics)
	}
	if rec.Instrumental {
		l.Instrumental = true
		l.Source = "lrclib"
	}
	return l, nil
}

// store keeps the LRCLIB answer, including "nothing found".
func (s *Service) store(ctx context.Context, trackID int64, l Lyrics) error {
	var synced, plain *string
	if l.Lines != nil {
		v := encode(l.Lines)
		synced = &v
	} else if l.Text != "" {
		plain = &l.Text
	}
	_, err := s.pool.Exec(ctx, `
		INSERT INTO lyrics (track_id, source, synced, plain, instrumental) VALUES ($1, 'lrclib', $2, $3, $4)
		ON CONFLICT (track_id) DO UPDATE SET synced = excluded.synced, plain = excluded.plain,
		       instrumental = excluded.instrumental, fetched_at = now()`, trackID, synced, plain, l.Instrumental)
	return err
}

// encode writes lines back as LRC.
func encode(lines []Line) string {
	var b strings.Builder
	for _, l := range lines {
		fmt.Fprintf(&b, "[%02d:%02d.%02d]%s\n", l.Start/60000, l.Start/1000%60, l.Start%1000/10, l.Text)
	}
	return b.String()
}

// What Sidecar did for a track.
const (
	// SidecarHave means the track has lyrics already (a .lrc file or tags); nothing was done.
	SidecarHave = "have"
	// SidecarWritten means lyrics were found and saved as a .lrc file.
	SidecarWritten = "written"
	// SidecarNone means LRCLIB has no lyrics, or the song is instrumental.
	SidecarNone = "none"
	// SidecarOffline means online lookups are switched off.
	SidecarOffline = "offline"
)

// Sidecar saves the lyrics of a track as a .lrc file next to the audio, so
// they live with the files: synced lyrics if LRCLIB has them, else the plain
// text (the library reads both from a .lrc). Lyrics that are there already, as
// a file or in the tags, are never touched. It needs neither the database nor
// a scanned track, and doesn't touch the cache of Get. The error is only about
// the lookup or the write; callers treat it as "no lyrics".
func (s *Service) Sidecar(ctx context.Context, t Track) (string, error) {
	if _, ok := fromFile(t.Path); ok {
		return SidecarHave, nil
	}
	if _, ok := fromTags(t.Path); ok {
		return SidecarHave, nil
	}
	if !s.online {
		return SidecarOffline, nil
	}
	l, err := s.fetch(ctx, t)
	if err != nil {
		return SidecarNone, err
	}
	var text string
	switch {
	case l.Instrumental:
		return SidecarNone, nil
	case len(l.Lines) > 0:
		text = encode(l.Lines)
	case strings.TrimSpace(l.Text) != "":
		text = strings.TrimSpace(l.Text) + "\n"
	default:
		return SidecarNone, nil
	}
	dst := strings.TrimSuffix(t.Path, extOf(t.Path)) + ".lrc"
	tmp := filepath.Join(filepath.Dir(dst), ".fjolka-"+filepath.Base(dst))
	if err := os.WriteFile(tmp, []byte(text), 0o644); err != nil { //nolint:gosec // library files must stay readable by players, Samba and the scanner
		_ = os.Remove(tmp)
		return SidecarNone, err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return SidecarNone, err
	}
	return SidecarWritten, nil
}
