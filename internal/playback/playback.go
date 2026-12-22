// Package playback lets the browsers of one person see and control each
// other: every browser is a device that reports its playback state, a hub in
// memory tells the other devices about changes and passes commands on.
//
// Every query and every stream is bound to a user ID, so nobody can see or
// control the devices of somebody else.
package playback

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/library"
)

const (
	// maxDevices and maxAge limit what is kept per person; both are applied
	// when a new device appears.
	maxDevices = 20
	maxAge     = 90 * 24 * time.Hour

	maxName        = 60
	maxPositionMS  = 1 << 40
	maxQueueLength = 1_000_000_000
	// jump is how far a position may be off the expected one before the
	// other devices are told.
	jump = 3 * time.Second
)

// Errors. ErrNotFound and bad requests are those of the library, so the API
// maps them like everywhere else.
var (
	ErrNotFound       = library.ErrNotFound
	ErrOffline        = errors.New("the device is not online")
	ErrTooManyStreams = errors.New("too many open event streams")
)

func badRequest(msg string) error { return fmt.Errorf("%w: %s", library.ErrBadRequest, msg) }

var idRe = regexp.MustCompile(`^[A-Za-z0-9_-]{8,64}$`)

// ValidID checks a device or tab ID.
func ValidID(s string) bool { return idRe.MatchString(s) }

// Device is one browser of a person as the other browsers see it.
type Device struct {
	ID string `json:"id"`
	// Name is the custom name, or else the automatic one.
	Name string `json:"name"`
	Kind string `json:"kind"`
	Tab  string `json:"tab"`
	// Online means the device has an open event stream.
	Online  bool `json:"online"`
	Playing bool `json:"playing"`
	// PositionMS is counted on to now while the device is playing.
	PositionMS  int64          `json:"positionMs"`
	QueueLength int            `json:"queueLength"`
	UpdatedAt   time.Time      `json:"updatedAt"`
	Track       *library.Track `json:"track"`
}

// DeviceState is what is needed to take over the playback of a device.
type DeviceState struct {
	Queue      json.RawMessage `json:"queue"`
	Progress   json.RawMessage `json:"progress"`
	PositionMS int64           `json:"positionMs"`
	Playing    bool            `json:"playing"`
	Device     Device          `json:"device"`
}

// Update is what a browser reports about itself.
type Update struct {
	Name string `json:"name"`
	Kind string `json:"kind"`
	Tab  string `json:"tab"`
	// Queue and State are kept as stored when left out.
	Queue json.RawMessage `json:"queue"`
	State *State          `json:"state"`
}

// State is the playback state of a browser.
type State struct {
	Progress    json.RawMessage `json:"progress"`
	TrackID     *int64          `json:"trackId"`
	Playing     bool            `json:"playing"`
	PositionMS  int64           `json:"positionMs"`
	QueueLength int             `json:"queueLength"`
}

// Service stores the devices and connects their event streams.
type Service struct {
	pool *pgxpool.Pool
	lib  *library.Library
	hub  *hub
	// Keepalive is how often a stream sends a keepalive and checks its
	// session. It is set before the server starts.
	Keepalive time.Duration
}

func New(pool *pgxpool.Pool, lib *library.Library) *Service {
	h := newHub()
	h.grace = 5 * time.Second
	return &Service{pool: pool, lib: lib, hub: h, Keepalive: 20 * time.Second}
}

// SetGrace changes how long a device stays online after its last stream
// closed. It is set before the server starts.
func (s *Service) SetGrace(d time.Duration) { s.hub.grace = d }

// Subscribe opens the event stream of a device, which need not be registered
// yet. The stream starts with a pending change, so the list is sent first.
func (s *Service) Subscribe(ctx context.Context, userID int64, device, tab string) (*Stream, error) {
	st, ok := s.hub.add(userID, device, tab)
	if !ok {
		return nil, ErrTooManyStreams
	}
	if _, err := s.pool.Exec(ctx, `UPDATE playback_devices SET last_seen = now() WHERE user_id = $1 AND device_id = $2`,
		userID, device); err != nil {
		st.Close()
		return nil, err
	}
	s.hub.notify(userID)
	return st, nil
}

// row is a stored device without its queue and progress.
type row struct {
	id, name, kind, tab string
	trackID             *int64
	playing             bool
	positionMS          int64
	queueLength         int
	updatedAt           time.Time
}

const rowCols = `d.device_id, coalesce(d.custom_name, d.name), d.kind, d.tab, d.track_id, d.playing, d.position_ms, d.queue_length, d.updated_at`

func (r *row) dest() []any {
	return []any{&r.id, &r.name, &r.kind, &r.tab, &r.trackID, &r.playing, &r.positionMS, &r.queueLength, &r.updatedAt}
}

// extrapolate counts a playing position on from updatedAt to now, up to the
// length of the song (0 = unknown).
func extrapolate(positionMS int64, playing bool, updatedAt, now time.Time, durationMS int) int64 {
	if playing {
		positionMS += max(0, now.Sub(updatedAt).Milliseconds())
	}
	if durationMS > 0 {
		positionMS = min(positionMS, int64(durationMS))
	}
	return positionMS
}

// devices turns rows into devices, loading all songs with one query.
func (s *Service) devices(ctx context.Context, userID int64, rows []row) ([]Device, error) {
	var ids []int64
	for _, r := range rows {
		if r.trackID != nil {
			ids = append(ids, *r.trackID)
		}
	}
	tracks, err := s.lib.TracksByIDs(ctx, userID, ids)
	if err != nil {
		return nil, err
	}
	byID := make(map[int64]*library.Track, len(tracks))
	for i := range tracks {
		byID[tracks[i].ID] = &tracks[i]
	}
	online := s.hub.online(userID)
	now := time.Now()
	out := make([]Device, 0, len(rows))
	for _, r := range rows {
		d := Device{
			ID: r.id, Name: r.name, Kind: r.kind, Tab: r.tab, Online: online[r.id],
			Playing: r.playing && online[r.id], QueueLength: r.queueLength, UpdatedAt: r.updatedAt,
		}
		duration := 0
		if r.trackID != nil {
			if d.Track = byID[*r.trackID]; d.Track != nil {
				duration = d.Track.DurationMS
			}
		}
		d.PositionMS = extrapolate(r.positionMS, d.Playing, r.updatedAt, now, duration)
		out = append(out, d)
	}
	return out, nil
}

// Devices lists the devices of a person: playing ones first, then online
// ones, then the latest.
func (s *Service) Devices(ctx context.Context, userID int64) ([]Device, error) {
	rs, err := s.pool.Query(ctx, `SELECT `+rowCols+` FROM playback_devices d WHERE d.user_id = $1`, userID)
	if err != nil {
		return nil, err
	}
	rows, err := pgx.CollectRows(rs, func(c pgx.CollectableRow) (row, error) {
		var r row
		err := c.Scan(r.dest()...)
		return r, err
	})
	if err != nil {
		return nil, err
	}
	out, err := s.devices(ctx, userID, rows)
	if err != nil {
		return nil, err
	}
	slices.SortFunc(out, func(a, b Device) int {
		return cmp.Or(trueFirst(a.Playing, b.Playing), trueFirst(a.Online, b.Online),
			b.UpdatedAt.Compare(a.UpdatedAt), cmp.Compare(a.ID, b.ID))
	})
	return out, nil
}

func trueFirst(a, b bool) int {
	switch {
	case a == b:
		return 0
	case a:
		return -1
	}
	return 1
}

// State returns the queue and progress of one device.
func (s *Service) State(ctx context.Context, userID int64, id string) (DeviceState, error) {
	var r row
	var queue, progress []byte
	err := s.pool.QueryRow(ctx, `SELECT `+rowCols+`, d.queue, d.progress FROM playback_devices d WHERE d.user_id = $1 AND d.device_id = $2`,
		userID, id).Scan(append(r.dest(), &queue, &progress)...)
	if errors.Is(err, pgx.ErrNoRows) {
		return DeviceState{}, ErrNotFound
	}
	if err != nil {
		return DeviceState{}, err
	}
	ds, err := s.devices(ctx, userID, []row{r})
	if err != nil {
		return DeviceState{}, err
	}
	d := ds[0]
	return DeviceState{Queue: queue, Progress: progress, PositionMS: d.PositionMS, Playing: d.Playing, Device: d}, nil
}

// cleanName removes control characters, trims and shortens a device name.
func cleanName(s string) string {
	s = strings.TrimSpace(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return -1
		}
		return r
	}, s))
	if r := []rune(s); len(r) > maxName {
		s = strings.TrimSpace(string(r[:maxName]))
	}
	return s
}

// isObject reports whether raw, already known to be valid JSON, is an object.
func isObject(raw json.RawMessage) bool {
	return strings.HasPrefix(strings.TrimSpace(string(raw)), "{")
}

// jsonArg is raw as a query argument: nil for a value that was left out.
func jsonArg(raw json.RawMessage) any {
	if len(raw) == 0 || string(raw) == "null" {
		return nil
	}
	return string(raw)
}

func (u *Update) validate() error {
	switch {
	case u.Kind != "phone" && u.Kind != "tablet" && u.Kind != "desktop":
		return badRequest("kind must be phone, tablet or desktop")
	case !ValidID(u.Tab):
		return badRequest("invalid tab")
	case jsonArg(u.Queue) != nil && !isObject(u.Queue):
		return badRequest("queue must be an object")
	}
	if st := u.State; st != nil {
		switch {
		case !isObject(st.Progress):
			return badRequest("state.progress must be an object")
		case st.PositionMS < 0 || st.PositionMS > maxPositionMS:
			return badRequest("invalid positionMs")
		case st.QueueLength < 0 || st.QueueLength > maxQueueLength:
			return badRequest("invalid queueLength")
		}
	}
	if u.Name = cleanName(u.Name); u.Name == "" {
		u.Name = u.Kind
	}
	return nil
}

// Put stores what a browser reports, registering it if it is new. The other
// devices are only told about changes they can see; plain progress is silent.
func (s *Service) Put(ctx context.Context, userID int64, id string, u Update) error {
	if err := u.validate(); err != nil {
		return err
	}
	changed, err := s.put(ctx, userID, id, u)
	var pgErr *pgconn.PgError
	// Class 22 is bad data, for example a zero character inside the JSON.
	if errors.As(err, &pgErr) && strings.HasPrefix(pgErr.Code, "22") {
		return badRequest("queue or progress cannot be stored")
	}
	if err != nil {
		return err
	}
	if changed {
		s.hub.notify(userID)
	}
	return nil
}

func (s *Service) put(ctx context.Context, userID int64, id string, u Update) (changed bool, err error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	now := time.Now()
	tag, err := tx.Exec(ctx, `INSERT INTO playback_devices (user_id, device_id, name, kind, tab, updated_at, last_seen)
		VALUES ($1, $2, $3, $4, $5, $6, $6) ON CONFLICT DO NOTHING`, userID, id, u.Name, u.Kind, u.Tab, now)
	if err != nil {
		return false, err
	}
	added := tag.RowsAffected() > 0

	var old row
	var duration int
	if err := tx.QueryRow(ctx, `SELECT `+rowCols+`, coalesce(t.duration_ms, 0)
		  FROM playback_devices d LEFT JOIN tracks t ON t.id = d.track_id
		 WHERE d.user_id = $1 AND d.device_id = $2 FOR UPDATE OF d`, userID, id).
		Scan(append(old.dest(), &duration)...); err != nil {
		return false, err
	}

	// Only a report with a state takes over the ownership: another tab that
	// merely registers must not get the commands meant for the playing one.
	cur := old
	err = tx.QueryRow(ctx, `UPDATE playback_devices d SET name = $3, kind = $4, tab = CASE WHEN $8 THEN $5 ELSE d.tab END,
			queue = coalesce($6::jsonb, d.queue), last_seen = $7
		 WHERE d.user_id = $1 AND d.device_id = $2 RETURNING `+rowCols,
		userID, id, u.Name, u.Kind, u.Tab, jsonArg(u.Queue), now, u.State != nil).Scan(cur.dest()...)
	if err != nil {
		return false, err
	}
	if st := u.State; st != nil {
		// A song that is not in the library is stored as none.
		err = tx.QueryRow(ctx, `UPDATE playback_devices d SET progress = $3::jsonb,
				track_id = (SELECT t.id FROM tracks t WHERE t.id = $4), playing = $5, position_ms = $6, queue_length = $7, updated_at = $8
			 WHERE d.user_id = $1 AND d.device_id = $2 RETURNING `+rowCols,
			userID, id, string(st.Progress), st.TrackID, st.Playing, st.PositionMS, st.QueueLength, now).Scan(cur.dest()...)
		if err != nil {
			return false, err
		}
	}

	changed = added || cur.name != old.name || cur.kind != old.kind || cur.tab != old.tab
	if u.State != nil {
		expected := extrapolate(old.positionMS, old.playing, old.updatedAt, now, duration)
		changed = changed || !equal(cur.trackID, old.trackID) || cur.playing != old.playing || cur.queueLength != old.queueLength ||
			max(cur.positionMS-expected, expected-cur.positionMS) > jump.Milliseconds()
	}
	if added {
		if err := s.prune(ctx, tx, userID, id, now); err != nil {
			return false, err
		}
	}
	return changed, tx.Commit(ctx)
}

func equal(a, b *int64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// prune forgets devices that were not seen for maxAge and, above maxDevices,
// those seen longest ago, offline ones first. keep and, for the age, online
// devices stay.
func (s *Service) prune(ctx context.Context, tx pgx.Tx, userID int64, keep string, now time.Time) error {
	// One at a time per person, so two new devices can't deadlock.
	if _, err := tx.Exec(ctx, `SELECT 1 FROM users WHERE id = $1 FOR NO KEY UPDATE`, userID); err != nil {
		return err
	}
	online := s.hub.online(userID)
	keepers := []string{keep}
	for id := range online {
		keepers = append(keepers, id)
	}
	if _, err := tx.Exec(ctx, `DELETE FROM playback_devices WHERE user_id = $1 AND last_seen < $2 AND device_id <> ALL($3)`,
		userID, now.Add(-maxAge), keepers); err != nil {
		return err
	}
	// The new device is not among the candidates, so one place is taken.
	rs, err := tx.Query(ctx, `SELECT device_id FROM playback_devices WHERE user_id = $1 AND device_id <> $2 ORDER BY last_seen`, userID, keep)
	if err != nil {
		return err
	}
	ids, err := pgx.CollectRows(rs, pgx.RowTo[string])
	if err != nil {
		return err
	}
	excess := len(ids) - (maxDevices - 1)
	if excess <= 0 {
		return nil
	}
	slices.SortStableFunc(ids, func(a, b string) int { return trueFirst(!online[a], !online[b]) })
	_, err = tx.Exec(ctx, `DELETE FROM playback_devices WHERE user_id = $1 AND device_id = ANY($2)`, userID, ids[:excess])
	return err
}

// Rename sets the name the person gave a device; "" returns to the automatic one.
func (s *Service) Rename(ctx context.Context, userID int64, id, name string) error {
	tag, err := s.pool.Exec(ctx, `UPDATE playback_devices SET custom_name = nullif($3, '') WHERE user_id = $1 AND device_id = $2`,
		userID, id, cleanName(name))
	return s.changedOne(userID, tag, err)
}

// Delete forgets a device.
func (s *Service) Delete(ctx context.Context, userID int64, id string) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM playback_devices WHERE user_id = $1 AND device_id = $2`, userID, id)
	return s.changedOne(userID, tag, err)
}

func (s *Service) changedOne(userID int64, tag pgconn.CommandTag, err error) error {
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	s.hub.notify(userID)
	return nil
}

// Send passes a command on to one open stream of a device. It returns
// ErrOffline when the device has none.
func (s *Service) Send(ctx context.Context, userID int64, id string, c Command) error {
	switch c.Action {
	case "play", "pause", "next", "previous", "take":
	case "seek":
		if c.PositionMS == nil {
			return badRequest("seek needs positionMs")
		}
	default:
		return badRequest("unknown action")
	}
	if c.PositionMS != nil && (*c.PositionMS < 0 || *c.PositionMS > maxPositionMS) {
		return badRequest("invalid positionMs")
	}
	switch c.Action {
	case "take":
		if c.From == "" || c.From == id {
			return badRequest("take needs another device in from")
		}
	case "pause": // from says who took the queue over
		if c.From != "" && !ValidID(c.From) {
			return badRequest("invalid from")
		}
	default:
		c.From = ""
	}
	var tab string
	err := s.pool.QueryRow(ctx, `SELECT tab FROM playback_devices WHERE user_id = $1 AND device_id = $2`, userID, id).Scan(&tab)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if c.Action == "take" {
		var found bool
		if !ValidID(c.From) {
			return ErrNotFound
		}
		if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM playback_devices WHERE user_id = $1 AND device_id = $2 AND queue IS NOT NULL)`,
			userID, c.From).Scan(&found); err != nil {
			return err
		}
		if !found {
			return ErrNotFound
		}
	}
	if !s.hub.send(userID, id, tab, c) {
		return ErrOffline
	}
	return nil
}
