package retouch

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/coverfile"
	"github.com/jeansy91/fjolka/internal/imaging"
)

var (
	// ErrDisabled means no retouch service is configured.
	ErrDisabled = errors.New("retouch is not configured")
	// ErrRunning is returned when a run is requested while one is active.
	ErrRunning = errors.New("retouch scan already running")
	// ErrNoAlbum means the album doesn't exist.
	ErrNoAlbum = errors.New("album not found")
	// ErrNoCover means the album has no cover image to work on.
	ErrNoCover = coverfile.ErrNoCover
	// ErrRetouched means the album's cover is already retouched; restore the
	// original first.
	ErrRetouched = errors.New("the cover is already retouched; restore the original first")
	// ErrNotRetouched means the album's cover isn't a retouched one.
	ErrNotRetouched = errors.New("the cover is not retouched")
	// ErrNoProposal means there is no current proposal to act on.
	ErrNoProposal = errors.New("no current retouch proposal for this album")
	// ErrChanged means the cover changed while the proposal was made.
	ErrChanged = errors.New("the cover changed in the meantime; start again")
	// ErrBaseMissing means the original cover file is gone, so it can't be restored.
	ErrBaseMissing = errors.New("the original cover file is missing")
	// ErrNoCache means there is no directory to store retouched covers in.
	ErrNoCache = errors.New("no cache directory for artwork")
)

const (
	batchSize = 50
	// maxFailures aborts a run after this many service failures in a row.
	maxFailures = 5
	// healthTTL is how long the health answer is reused.
	healthTTL = 5 * time.Second
	// SourceRetouch is the albums.art_source value of a retouched cover.
	SourceRetouch = "retouch"
	// jpegQScale pins ffmpeg's mjpeg quantiser to its best value. Plain -q:v 1 is
	// clamped to 2 by the default -qmin, so -qmin and -qmax are set as well.
	jpegQScale = "1"
)

// Statuses of a proposal.
const (
	StatusUnchecked = "unchecked" // no current row: never looked at, or the cover changed
	StatusNone      = "none"
	StatusFound     = "found"
	StatusReady     = "ready"
	StatusAccepted  = "accepted"
	StatusRejected  = "rejected"
	StatusFailed    = "failed"
)

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	// Client is the retouch service; nil switches the feature off.
	Client *Client
	// Dir is the artwork cache directory. Retouched covers are stored there
	// next to the downloaded covers, so the cover endpoint serves them.
	Dir string
	// MusicDir is the library root, for reading local covers.
	MusicDir string
	// FFmpeg is used to write 4:4:4 JPEGs; without it JPEG covers are
	// stored as PNG.
	FFmpeg string
	Log    *slog.Logger
}

// Service keeps retouch proposals and applies them after confirmation.
type Service struct {
	pool   *pgxpool.Pool
	client *Client
	dir    string
	covers coverfile.Locator
	ffmpeg string
	log    *slog.Logger

	// slot allows one inpaint at a time, whether from the job or from an admin.
	slot chan struct{}

	running atomic.Bool
	mu      sync.Mutex
	st      Progress
	health  struct {
		at       time.Time
		ready    bool
		detector int
	}

	processed, queued, proposed, failed atomic.Int64
	current                             atomic.Value
}

// New creates the service. Without a client it is disabled.
func New(o Options) *Service {
	if o.Dir != "" {
		if err := os.MkdirAll(o.Dir, 0o750); err != nil {
			o.Log.Warn("retouch cache disabled", "dir", o.Dir, "err", err)
			o.Dir = ""
		}
	}
	musicDir := o.MusicDir
	if abs, err := filepath.Abs(musicDir); err == nil && musicDir != "" {
		musicDir = abs
	}
	s := &Service{
		pool: o.Pool, client: o.Client, dir: o.Dir, covers: coverfile.Locator{CacheDir: o.Dir, MusicDir: musicDir},
		log: o.Log, slot: make(chan struct{}, 1),
	}
	if o.FFmpeg != "" {
		if p, err := exec.LookPath(o.FFmpeg); err == nil {
			s.ffmpeg = p
		}
	}
	s.current.Store("")
	return s
}

// Enabled reports whether a retouch service is configured.
func (s *Service) Enabled() bool { return s != nil && s.client != nil }

// Available reports whether the service answers and has loaded its model.
func (s *Service) Available(ctx context.Context) bool {
	ready, _ := s.probe(ctx)
	return ready
}

// DetectorVersion returns the version of the service's logo detector, 0 while
// the service isn't available. Results of an older version may be outdated, see
// OutdatedSQL.
func (s *Service) DetectorVersion(ctx context.Context) int {
	_, v := s.probe(ctx)
	return v
}

// probe asks for the health of the service, or reuses a recent answer.
func (s *Service) probe(ctx context.Context) (ready bool, detector int) {
	if !s.Enabled() {
		return false, 0
	}
	s.mu.Lock()
	if time.Since(s.health.at) < healthTTL {
		ready, detector = s.health.ready, s.health.detector
		s.mu.Unlock()
		return ready, detector
	}
	s.mu.Unlock()
	h, err := s.client.Health(ctx)
	ready = err == nil && h.OK && h.Ready
	if ready {
		detector = max(h.Detector, 1) // services that don't say are version 1
	}
	if ctx.Err() == nil {
		s.mu.Lock()
		s.health.at, s.health.ready, s.health.detector = time.Now(), ready, detector
		s.mu.Unlock()
	}
	return ready, detector
}

// Dir returns the directory of the retouched covers, "" if there is none.
func (s *Service) Dir() string {
	if s == nil {
		return ""
	}
	return s.dir
}

// File returns the path of a stored cover by file name, or "".
func (s *Service) File(name string) string {
	if s == nil || s.dir == "" || name == "" {
		return ""
	}
	return filepath.Join(s.dir, filepath.Base(name))
}

// albumState is what an operation needs to know about the album.
type albumState struct {
	id            int64
	title, artist string
	rev           int
	local         string
	source        string
	path          string
}

const stateSelect = `
	SELECT al.id, al.title, ar.name, al.art_rev, coalesce(al.cover_path, ''), coalesce(al.art_source, ''), coalesce(al.art_path, '')
	  FROM albums al JOIN artists ar ON ar.id = al.artist_id`

func scanState(row pgx.Row) (albumState, error) {
	var a albumState
	err := row.Scan(&a.id, &a.title, &a.artist, &a.rev, &a.local, &a.source, &a.path)
	return a, err
}

func (s *Service) state(ctx context.Context, id int64) (albumState, error) {
	a, err := scanState(s.pool.QueryRow(ctx, stateSelect+` WHERE al.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return a, ErrNoAlbum
	}
	return a, err
}

// loadCover reads the image the cover endpoint serves for the album: the
// stored cover if there is one, else the folder image or embedded art.
func (s *Service) loadCover(a albumState) ([]byte, error) {
	b, err := s.covers.Load(a.path, a.local)
	if err != nil {
		return nil, err
	}
	if _, ok := imaging.SniffType(b); !ok {
		return nil, errors.New("retouch: cover is not a jpeg, png or webp image")
	}
	return b, nil
}

// Proposal is the retouch state of one album.
type Proposal struct {
	AlbumID int64  `json:"albumId"`
	Title   string `json:"title"`
	Artist  string `json:"artist"`
	// Status is one of the Status constants; "unchecked" when there is no
	// current row, for instance after the cover changed.
	Status string `json:"status"`
	Box    *Box   `json:"box,omitempty"`
	// Rev is the album's current cover revision.
	Rev int `json:"rev"`
	// Retouched is true when the album's cover is the retouched image.
	Retouched bool   `json:"retouched"`
	Error     string `json:"error,omitempty"`
	// Image is the file name of the retouched image, "" if none.
	Image     string     `json:"-"`
	CheckedAt *time.Time `json:"checkedAt,omitempty"`
	UpdatedAt *time.Time `json:"updatedAt,omitempty"`
}

const proposalSelect = `
	SELECT al.id, al.title, ar.name, al.art_rev, al.art_source = 'retouch', cr.status, cr.base_rev,
	       cr.box_x, cr.box_y, cr.box_w, cr.box_h, cr.score, coalesce(cr.image_path, ''), coalesce(cr.error, ''),
	       cr.checked_at, cr.updated_at
	  FROM albums al JOIN artists ar ON ar.id = al.artist_id
	  LEFT JOIN cover_retouch cr ON cr.album_id = al.id`

func scanProposal(row pgx.Row) (Proposal, error) {
	var p Proposal
	var retouched *bool
	var status *string
	var baseRev, x, y, w, h *int32
	var score *float32
	if err := row.Scan(&p.AlbumID, &p.Title, &p.Artist, &p.Rev, &retouched, &status, &baseRev, &x, &y, &w, &h, &score,
		&p.Image, &p.Error, &p.CheckedAt, &p.UpdatedAt); err != nil {
		return p, err
	}
	p.Retouched = retouched != nil && *retouched
	if status == nil || baseRev == nil || int(*baseRev) != p.Rev {
		// Never looked at, or the cover changed since: nothing current.
		p.Status, p.Image, p.Error, p.UpdatedAt = StatusUnchecked, "", "", nil
		return p, nil
	}
	p.Status = *status
	if x != nil && y != nil && w != nil && h != nil {
		p.Box = &Box{X: int(*x), Y: int(*y), W: int(*w), H: int(*h)}
		if score != nil {
			p.Box.Score = float64(*score)
		}
	}
	return p, nil
}

// Proposal returns the current retouch state of an album.
func (s *Service) Proposal(ctx context.Context, id int64) (Proposal, error) {
	p, err := scanProposal(s.pool.QueryRow(ctx, proposalSelect+` WHERE al.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNoAlbum
	}
	return p, err
}

// List returns current proposals with a status, 'ready' for the review list,
// sorted by artist and title, plus the total number.
func (s *Service) List(ctx context.Context, status string, limit, offset int) ([]Proposal, int, error) {
	limit = min(max(limit, 1), 200)
	offset = max(offset, 0)
	var total int
	if err := s.pool.QueryRow(ctx, `
		SELECT count(*) FROM cover_retouch cr JOIN albums al ON al.id = cr.album_id
		 WHERE cr.status = $1 AND cr.base_rev = al.art_rev`, status).Scan(&total); err != nil {
		return nil, 0, err
	}
	rows, err := s.pool.Query(ctx, proposalSelect+`
		 WHERE cr.status = $1 AND cr.base_rev = al.art_rev
		 ORDER BY ar.name, al.title, al.id LIMIT $2 OFFSET $3`, status, limit, offset)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Proposal{}
	for rows.Next() {
		p, err := scanProposal(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, p)
	}
	return out, total, rows.Err()
}

// result is what save stores.
type result struct {
	status string
	box    *Box
	image  string
	err    string
	// detector is the version that detected; 0 (no detection) stores 1.
	detector int
}

// save upserts the row of an album for the cover revision the work was done
// on and copies the album's current art state as the original to restore.
// It does nothing, and returns ErrChanged, when the cover changed meanwhile
// or is retouched already.
func (s *Service) save(ctx context.Context, a albumState, r result) error {
	var x, y, w, h *int
	var score *float32
	if r.box != nil {
		x, y, w, h = &r.box.X, &r.box.Y, &r.box.W, &r.box.H
		sc := float32(r.box.Score)
		score = &sc
	}
	tag, err := s.pool.Exec(ctx, `
		INSERT INTO cover_retouch (album_id, status, base_source, base_path, base_url, base_release_mbid, base_clean, base_manual,
		                           base_checked_at, base_rev, box_x, box_y, box_w, box_h, score, image_path, error, detector, checked_at, updated_at)
		SELECT al.id, $3, al.art_source, al.art_path, al.art_url, al.art_release_mbid, al.art_clean, al.art_manual,
		       al.art_checked_at, al.art_rev, $4::int, $5::int, $6::int, $7::int, $8::real, nullif($9, ''), nullif($10, ''), $11::int, now(), now()
		  FROM albums al
		 WHERE al.id = $1 AND al.art_rev = $2 AND al.art_source IS DISTINCT FROM 'retouch'
		ON CONFLICT (album_id) DO UPDATE SET
		       status = EXCLUDED.status, base_source = EXCLUDED.base_source, base_path = EXCLUDED.base_path,
		       base_url = EXCLUDED.base_url, base_release_mbid = EXCLUDED.base_release_mbid, base_clean = EXCLUDED.base_clean,
		       base_manual = EXCLUDED.base_manual, base_checked_at = EXCLUDED.base_checked_at, base_rev = EXCLUDED.base_rev,
		       box_x = EXCLUDED.box_x, box_y = EXCLUDED.box_y, box_w = EXCLUDED.box_w, box_h = EXCLUDED.box_h,
		       score = EXCLUDED.score, image_path = EXCLUDED.image_path, error = EXCLUDED.error, detector = EXCLUDED.detector,
		       checked_at = EXCLUDED.checked_at, updated_at = EXCLUDED.updated_at`,
		a.id, a.rev, r.status, x, y, w, h, score, r.image, r.err, max(r.detector, 1))
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrChanged
	}
	return nil
}

// bestBox returns the box with the highest score.
func bestBox(boxes []Box) *Box {
	var best *Box
	for i := range boxes {
		if boxes[i].W > 0 && boxes[i].H > 0 && (best == nil || boxes[i].Score > best.Score) {
			best = &boxes[i]
		}
	}
	return best
}

// Detect looks for the logo on the album's current cover now.
func (s *Service) Detect(ctx context.Context, id int64) (Proposal, error) {
	if !s.Enabled() {
		return Proposal{}, ErrDisabled
	}
	a, err := s.state(ctx, id)
	if err != nil {
		return Proposal{}, err
	}
	if a.source == SourceRetouch {
		return Proposal{}, ErrRetouched
	}
	img, err := s.loadCover(a)
	if err != nil {
		return Proposal{}, err
	}
	if _, _, err := s.detect(ctx, a, img); err != nil {
		return Proposal{}, err
	}
	return s.Proposal(ctx, id)
}

// detect looks at img and stores 'found' with the best box, or 'none'. An
// outdated proposal for the same logo is kept instead (see keep). It returns
// the box to render, nil if there is none, and the detector's version.
func (s *Service) detect(ctx context.Context, a albumState, img []byte) (*Box, int, error) {
	// Asked before detecting: if the service is updated in between, the result
	// counts as older than it is and the cover is just looked at again.
	v := s.DetectorVersion(ctx)
	d, err := s.client.Detect(ctx, img)
	if err != nil {
		return nil, v, err
	}
	b := bestBox(d.Boxes)
	if b == nil {
		return nil, v, s.save(ctx, a, result{status: StatusNone, detector: v})
	}
	if kept, err := s.keep(ctx, a, *b, v); kept || err != nil {
		return nil, v, err
	}
	return b, v, s.save(ctx, a, result{status: StatusFound, box: b, detector: v})
}

// keep handles an outdated proposal whose logo detector v finds again at about
// the same place: box and image stay, only score and detector are updated.
func (s *Service) keep(ctx context.Context, a albumState, found Box, v int) (bool, error) {
	const where = ` AND cr.status = 'ready' AND ` + OutdatedSQL
	var old Box
	var image string
	err := s.pool.QueryRow(ctx, `
		SELECT coalesce(cr.box_x, 0), coalesce(cr.box_y, 0), coalesce(cr.box_w, 0), coalesce(cr.box_h, 0), coalesce(cr.image_path, '')
		  FROM cover_retouch cr WHERE cr.album_id = $2 AND cr.base_rev = $3`+where,
		v, a.id, a.rev).Scan(&old.X, &old.Y, &old.W, &old.H, &image)
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	// Without its image the proposal is made anew.
	if overlap(old, found) < sameLogo || !isFile(s.File(image)) {
		return false, nil
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE cover_retouch cr SET score = $4::real, detector = $1, checked_at = now()
		  FROM albums al
		 WHERE cr.album_id = $2 AND al.id = cr.album_id AND al.art_rev = $3 AND cr.base_rev = $3`+where,
		v, a.id, a.rev, float32(found.Score))
	if err != nil {
		return false, err
	}
	if tag.RowsAffected() == 0 {
		return false, ErrChanged
	}
	return true, nil
}

// overlap is the intersection over union of two boxes, between 0 and 1.
func overlap(a, b Box) float64 {
	w := min(a.X+a.W, b.X+b.W) - max(a.X, b.X)
	h := min(a.Y+a.H, b.Y+b.H) - max(a.Y, b.Y)
	if w <= 0 || h <= 0 {
		return 0
	}
	both := float64(w) * float64(h)
	return both / (float64(a.W)*float64(a.H) + float64(b.W)*float64(b.H) - both)
}

// Render paints over box on the album's current cover and stores the result
// as a proposal for review. The cover itself isn't changed.
func (s *Service) Render(ctx context.Context, id int64, box Box) (Proposal, error) {
	if !s.Enabled() {
		return Proposal{}, ErrDisabled
	}
	if box.W <= 0 || box.H <= 0 || box.X < 0 || box.Y < 0 {
		return Proposal{}, ErrBadBox
	}
	a, err := s.state(ctx, id)
	if err != nil {
		return Proposal{}, err
	}
	if a.source == SourceRetouch {
		return Proposal{}, ErrRetouched
	}
	img, err := s.loadCover(a)
	if err != nil {
		return Proposal{}, err
	}
	if err := s.render(ctx, a, img, box, 0); err != nil {
		return Proposal{}, err
	}
	return s.Proposal(ctx, id)
}

// render stores a proposal for box. detector is the version that found it, 0
// for a box drawn by hand.
func (s *Service) render(ctx context.Context, a albumState, img []byte, box Box, detector int) error {
	if s.dir == "" {
		return ErrNoCache
	}
	select {
	case s.slot <- struct{}{}:
		defer func() { <-s.slot }()
	case <-ctx.Done():
		return ctx.Err()
	}
	out, err := s.client.Inpaint(ctx, img, box)
	if err != nil {
		return err
	}
	data, ext, err := s.encodeLike(ctx, img, out)
	if err != nil {
		return err
	}
	// The name says what the image is made from, so a different cover
	// revision or box never reuses (or overwrites) a file in use.
	name := fmt.Sprintf("retouch-%d-r%d-%d-%d-%d-%d%s", a.id, a.rev, box.X, box.Y, box.W, box.H, ext)
	if err := writeAtomic(filepath.Join(s.dir, name), data); err != nil {
		return err
	}
	if err := s.save(ctx, a, result{status: StatusReady, box: &box, image: name, detector: detector}); err != nil {
		if errors.Is(err, ErrChanged) {
			_ = os.Remove(filepath.Join(s.dir, name))
		}
		return err
	}
	return nil
}

// encodeLike encodes the inpainted PNG in the format of the base image: a
// JPEG base becomes a high-quality JPEG (4:4:4, no chroma subsampling),
// everything else stays PNG.
func (s *Service) encodeLike(ctx context.Context, base, out []byte) ([]byte, string, error) {
	if http.DetectContentType(out) != "image/png" {
		return nil, "", errors.New("retouch: the service did not return a PNG")
	}
	if http.DetectContentType(base) != "image/jpeg" || s.ffmpeg == "" {
		return out, ".png", nil
	}
	b, err := s.toJPEG(ctx, out)
	if err != nil {
		s.log.Warn("retouch: JPEG encoding failed, storing PNG", "err", err)
		return out, ".png", nil
	}
	return b, ".jpg", nil
}

func (s *Service) toJPEG(ctx context.Context, png []byte) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	tmp, err := os.CreateTemp(s.dir, ".encode-*.jpg")
	if err != nil {
		return nil, err
	}
	name := tmp.Name()
	_ = tmp.Close()
	defer os.Remove(name)
	cmd := exec.CommandContext(ctx, s.ffmpeg, "-hide_banner", "-loglevel", "error", "-nostdin", "-y", //nolint:gosec // fixed binary, no shell
		"-f", "png_pipe", "-i", "pipe:0", "-frames:v", "1", "-c:v", "mjpeg", "-qmin", jpegQScale, "-qmax", jpegQScale, "-q:v", jpegQScale,
		"-pix_fmt", "yuvj444p", "-f", "mjpeg", name)
	cmd.Stdin = bytes.NewReader(png)
	if b, err := cmd.CombinedOutput(); err != nil {
		return nil, fmt.Errorf("ffmpeg: %w: %s", err, strings.TrimSpace(string(b[:min(len(b), 256)])))
	}
	return os.ReadFile(name) //nolint:gosec // temp file we just made
}

func writeAtomic(path string, data []byte) error {
	tmp, err := os.CreateTemp(filepath.Dir(path), ".render-*")
	if err != nil {
		return err
	}
	_, werr := tmp.Write(data)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		_ = os.Remove(tmp.Name())
		return err
	}
	return nil
}

// Accept makes the rendered image the album's cover. The album's previous art
// state stays in cover_retouch, so Restore can put it back. It fails with
// ErrNoProposal when nothing is ready for the current cover.
func (s *Service) Accept(ctx context.Context, id int64) (Proposal, error) {
	if !s.Enabled() {
		return Proposal{}, ErrDisabled
	}
	p, err := s.Proposal(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Retouched {
		return p, ErrRetouched
	}
	if p.Status != StatusReady || p.Image == "" {
		return p, ErrNoProposal
	}
	if f := s.File(p.Image); f == "" || !isFile(f) {
		return p, ErrNoProposal
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return p, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var rev int
	err = tx.QueryRow(ctx, `
		UPDATE albums al SET art_source = 'retouch', art_path = cr.image_path, art_url = NULL, art_release_mbid = NULL,
		       art_clean = true, art_manual = true, art_checked_at = now(), art_rev = al.art_rev + 1
		  FROM cover_retouch cr
		 WHERE al.id = $1 AND cr.album_id = al.id AND cr.status = 'ready' AND cr.image_path IS NOT NULL
		   AND cr.base_rev = al.art_rev AND al.art_source IS DISTINCT FROM 'retouch'
		RETURNING al.art_rev`, id).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrChanged
	}
	if err != nil {
		return p, err
	}
	if _, err := tx.Exec(ctx, `UPDATE cover_retouch SET status = 'accepted', base_rev = $2, updated_at = now() WHERE album_id = $1`, id, rev); err != nil {
		return p, err
	}
	if err := tx.Commit(ctx); err != nil {
		return p, err
	}
	return s.Proposal(ctx, id)
}

// Restore puts the album's original cover back (it needs no retouch service): every art_* column gets the
// value it had before Accept. The revision grows, so browsers and the
// thumbnail cache (keyed by file) pick up the original again.
func (s *Service) Restore(ctx context.Context, id int64) (Proposal, error) {
	// Works without a configured service: switching retouch off must not
	// leave retouched covers behind without a way back.
	if s == nil || s.pool == nil {
		return Proposal{}, ErrDisabled
	}
	var basePath *string
	err := s.pool.QueryRow(ctx, `
		SELECT cr.base_path FROM cover_retouch cr JOIN albums al ON al.id = cr.album_id
		 WHERE al.id = $1 AND al.art_source = 'retouch'`, id).Scan(&basePath)
	if errors.Is(err, pgx.ErrNoRows) {
		if _, serr := s.state(ctx, id); serr != nil {
			return Proposal{}, serr
		}
		return Proposal{}, ErrNotRetouched
	}
	if err != nil {
		return Proposal{}, err
	}
	if basePath != nil {
		if f := s.File(*basePath); f == "" || !isFile(f) {
			return Proposal{}, ErrBaseMissing
		}
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return Proposal{}, err
	}
	defer func() { _ = tx.Rollback(context.WithoutCancel(ctx)) }()
	var rev int
	err = tx.QueryRow(ctx, `
		UPDATE albums al SET art_source = cr.base_source, art_path = cr.base_path, art_url = cr.base_url,
		       art_release_mbid = cr.base_release_mbid, art_clean = cr.base_clean, art_manual = cr.base_manual,
		       art_checked_at = cr.base_checked_at, art_rev = al.art_rev + 1
		  FROM cover_retouch cr
		 WHERE al.id = $1 AND cr.album_id = al.id AND al.art_source = 'retouch'
		RETURNING al.art_rev`, id).Scan(&rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return Proposal{}, ErrChanged
	}
	if err != nil {
		return Proposal{}, err
	}
	if _, err := tx.Exec(ctx, `
		UPDATE cover_retouch SET status = 'rejected', image_path = NULL, error = NULL, base_rev = $2, updated_at = now()
		 WHERE album_id = $1`, id, rev); err != nil {
		return Proposal{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Proposal{}, err
	}
	return s.Proposal(ctx, id)
}

// Reject discards the current proposal; the cover isn't touched and the job
// won't propose again for this cover. If the cover is retouched already it
// restores the original, like Restore.
func (s *Service) Reject(ctx context.Context, id int64) (Proposal, error) {
	if !s.Enabled() {
		return Proposal{}, ErrDisabled
	}
	p, err := s.Proposal(ctx, id)
	if err != nil {
		return p, err
	}
	if p.Retouched {
		return s.Restore(ctx, id)
	}
	if p.Status == StatusUnchecked {
		return p, ErrNoProposal
	}
	tag, err := s.pool.Exec(ctx, `
		UPDATE cover_retouch cr SET status = 'rejected', image_path = NULL, error = NULL, updated_at = now()
		  FROM albums al
		 WHERE cr.album_id = $1 AND al.id = cr.album_id AND cr.base_rev = al.art_rev AND al.art_source IS DISTINCT FROM 'retouch'`, id)
	if err != nil {
		return p, err
	}
	if tag.RowsAffected() == 0 {
		return p, ErrChanged
	}
	return s.Proposal(ctx, id)
}

func isFile(p string) bool {
	fi, err := os.Stat(p)
	return err == nil && fi.Mode().IsRegular()
}
