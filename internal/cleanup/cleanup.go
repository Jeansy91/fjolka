// Package cleanup applies the importer's rules to the files that are already in
// the library: names that don't follow the template, junk tags, tags stored
// twice, lyrics embedded in the tags, covers, orphaned lyrics files and empty
// folders.
//
// It works in two steps that never mix. A background scan looks at the files and
// stores a plan in the database; it changes nothing on disk. Only an admin's
// click applies items of the plan, with the reusable functions of package
// importer, inside the library folder, without overwriting anything, and with an
// undo log for the last run.
package cleanup

import (
	"context"
	"errors"
	"log/slog"
	"path/filepath"
	"runtime"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/settings"
)

// Categories of findings.
const (
	CatRename     = "rename"     // file or folder name differs from the template
	CatSingles    = "singles"    // singles whose songs are all on an album
	CatEPs        = "eps"        // EPs whose songs are all on an album
	CatFill       = "fill"       // tags that are missing but known
	CatTags       = "tags"       // tags the removal list drops
	CatContainers = "containers" // ID3v1, APE, stacked or old ID3v2, repeated values
	CatLyrics     = "lyrics"     // lyrics in the tags that have no .lrc file
	CatCover      = "cover"      // cover missing where the cover setting wants one
	CatOrphans    = "orphans"    // .lrc/.txt lyrics files without audio file
	CatFolders    = "folders"    // empty folders
)

// Categories lists them in the order the web app shows them.
var Categories = []string{CatRename, CatSingles, CatEPs, CatFill, CatTags, CatContainers, CatLyrics, CatCover, CatOrphans, CatFolders}

func validCategory(c string) bool {
	for _, k := range Categories {
		if k == c {
			return true
		}
	}
	return false
}

// Item and run states.
const (
	StatusPending = "pending"
	StatusApplied = "applied"
	StatusIgnored = "ignored"
	StatusFailed  = "failed"
	StatusSkipped = "skipped"
)

// TrashDir is the folder (hidden, so the scanner skips it) below the library
// that receives removed files instead of deleting them.
const TrashDir = ".fjolka-trash"

// Errors the API maps to answers.
var (
	ErrBusy        = errors.New("another cleanup job is running")
	ErrScanRunning = errors.New("a library scan is running, try again when it has finished")
	ErrNoLibrary   = errors.New("the library folder is not set")
	ErrNotWritable = errors.New("the library folder is not writable")
	ErrNoScan      = errors.New("there is no scan yet")
	ErrNothingToDo = errors.New("nothing to do")
	ErrBadRequest  = errors.New("bad request")
)

// Config is what the rules come from; the app builds it from the import settings.
type Config struct {
	// Template names the files, with the replacement table applied.
	Template *importer.Template
	Policy   importer.TagPolicy
	// Cover is the cover setting: folder, embedded or both.
	Cover string
}

// Options configure a Service.
type Options struct {
	Pool *pgxpool.Pool
	// LibraryDir is FJOLKA_MUSIC_DIR; empty switches the cleanup off.
	LibraryDir string
	// Config returns the current rules.
	Config func(ctx context.Context) (Config, error)
	// ArtistName returns the present name of an artist by MusicBrainz ID (cached,
	// looked up when online); nil leaves the credited names.
	ArtistName func(ctx context.Context, mbid string, cachedOnly bool) (string, bool)
	// OriginalDate returns the date a release group first came out (cached,
	// looked up when online); nil leaves what the files say.
	OriginalDate func(ctx context.Context, releaseGroupMBID string, cachedOnly bool) (string, bool)
	// AlbumDeleted is told that the last album of a release group is deleted,
	// before its wanted row goes: its downloads leave their clients. Optional.
	AlbumDeleted func(ctx context.Context, releaseGroupMBID string)
	// Scan reads a folder into the database (the library scanner); optional.
	Scan func(ctx context.Context, dir string, reread bool) error
	// Hold keeps the library scanner from running while files move; it returns
	// an error when a scan is active.
	Hold func() (release func(), err error)
	// Images converts covers; nil keeps JPEG and small PNG as they are.
	Images importer.Encoder
	// Settings holds whether singles and EPs are removed after imports; nil is off.
	Settings *settings.Store
	// SinglesRetry is the wait before an arrived album is looked at again
	// (default 30 seconds).
	SinglesRetry time.Duration
	Log          *slog.Logger
	// TempDir is a folder on a local disk, used by this service alone, where
	// files are edited before they are written back to the library; "" uses the
	// system's temporary folder.
	TempDir string
	// Pause is the pause after each file of the scan, so it stays out of the
	// way of playback (default 4 ms; negative: none, for tests).
	Pause time.Duration
	Now   func() time.Time
	// disk is for tests; nil is the operating system.
	disk fileSystem
}

// Service is the library cleanup. It is safe for concurrent use; only one job
// (scan, apply, undo, emptying the trash) runs at a time.
type Service struct {
	pool       *pgxpool.Pool
	root       string
	cfg        func(ctx context.Context) (Config, error)
	artistName func(ctx context.Context, mbid string, cachedOnly bool) (string, bool)
	origDate   func(ctx context.Context, releaseGroupMBID string, cachedOnly bool) (string, bool)
	scan       func(ctx context.Context, dir string, reread bool) error
	// albumDeleted is Options.AlbumDeleted.
	albumDeleted func(ctx context.Context, releaseGroupMBID string)
	hold         func() (func(), error)
	images       importer.Encoder
	settings     *settings.Store
	log          *slog.Logger
	pause        time.Duration
	now          func() time.Time

	singlesRetry time.Duration
	// wake tells RunSingles that an album arrived.
	wake chan struct{}

	disk fileSystem
	// tempDir is Options.TempDir.
	tempDir string
	// workers is how many files are read or rewritten at the same time.
	workers int
	// itemHook and replaceHook are for tests: itemHook is called before an item
	// of a run and its result after it, replaceHook before a rewritten file
	// replaces the original.
	itemHook    func(pendingItem) func()
	replaceHook func(path string)
	// lists caches folder listings during a run or an undo (see names).
	lists listings
	trash trashCache

	mu      sync.Mutex
	busy    string // "scan", "apply", "undo", "trash" or ""
	cancel  context.CancelFunc
	baseCtx context.Context
}

// New creates the service. Scans that were running when the server stopped
// are marked paused: an admin resumes them.
func New(ctx context.Context, o Options) (*Service, error) {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	pause := o.Pause
	switch {
	case pause == 0:
		pause = 4 * time.Millisecond
	case pause < 0:
		pause = 0
	}
	root := ""
	if o.LibraryDir != "" {
		root = o.LibraryDir
		if abs, err := filepath.Abs(root); err == nil {
			root = abs
		}
		root = filepath.Clean(root)
	}
	s := &Service{
		pool: o.Pool, root: root, cfg: o.Config, artistName: o.ArtistName, origDate: o.OriginalDate, scan: o.Scan, hold: o.Hold, images: o.Images,
		log: o.Log, pause: pause, now: o.Now, baseCtx: ctx, disk: o.disk,
		albumDeleted: o.AlbumDeleted,
		settings:     o.Settings, singlesRetry: o.SinglesRetry, wake: make(chan struct{}, 1),
		tempDir: o.TempDir, workers: min(4, runtime.GOMAXPROCS(0)),
	}
	if s.singlesRetry <= 0 {
		s.singlesRetry = 30 * time.Second
	}
	if s.disk == nil {
		s.disk = osFS{}
	}
	s.cleanTempDir()
	// Before anything scans the library.
	if err := s.recoverRenames(ctx); err != nil {
		return nil, err
	}
	if err := s.recoverSingles(ctx); err != nil {
		return nil, err
	}
	// Before the interrupted runs are marked as ended.
	if err := s.cleanLeftovers(ctx); err != nil {
		return nil, err
	}
	if _, err := o.Pool.Exec(ctx, `UPDATE cleanup_scans SET status = 'paused' WHERE status = 'scanning'`); err != nil {
		return nil, err
	}
	if _, err := o.Pool.Exec(ctx, `UPDATE cleanup_runs SET status = 'failed', finished_at = now() WHERE status = 'running' AND kind NOT IN ('auto', 'delete')`); err != nil {
		return nil, err
	}
	return s, nil
}

// Enabled reports whether a library folder is set.
func (s *Service) Enabled() bool { return s.root != "" }

// begin marks the service busy with a job.
func (s *Service) begin(job string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.busy != "" {
		return ErrBusy
	}
	s.busy = job
	return nil
}

func (s *Service) end() {
	s.trash.changes.Add(1)
	s.mu.Lock()
	s.busy, s.cancel = "", nil
	s.mu.Unlock()
}

// Running says which job runs, "" if none.
func (s *Service) Running() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.busy
}

// writable checks that the library can be written to.
func (s *Service) writable() error {
	if s.root == "" {
		return ErrNoLibrary
	}
	if err := importer.CheckWritable(s.root); err != nil {
		if errors.Is(err, importer.ErrNoLibrary) {
			return ErrNoLibrary
		}
		return ErrNotWritable
	}
	return nil
}
