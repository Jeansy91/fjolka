// Package artistfiles keeps artist.nfo and the artist pictures in the artist
// folders of the music library, the way Jellyfin does.
//
// The read pass takes over what is there: biography, MusicBrainz ID, genres
// and the picture. Local files win over what was looked up online. The write
// pass, off unless an admin switches it on, creates the files that are
// missing. It never changes or replaces a file.
package artistfiles

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/settings"
)

var (
	// ErrRunning is returned when a run is requested while one is active. The
	// running job makes another pass afterwards.
	ErrRunning = errors.New("artist files job already running")
	// ErrBadLanguage means a language other than "de" or "en".
	ErrBadLanguage = errors.New("language must be de or en")
)

// Keys in the settings table.
const (
	SettingWrite    = "artistfiles.write"
	SettingLanguage = "artistfiles.language"
)

// Downloader fetches a picture of at most limit bytes; *artistinfo.Wiki is one.
type Downloader interface {
	Download(ctx context.Context, url string, limit int64) ([]byte, error)
}

// Options configure a Service.
type Options struct {
	Pool     *pgxpool.Pool
	Settings *settings.Store
	// MusicDir is the library root.
	MusicDir string
	// Dir is the artist picture cache of package artistinfo; without it
	// pictures are neither read nor written.
	Dir string
	// Images downloads backdrops; nil or Online false: none are loaded.
	Images Downloader
	// Online is false when lookups are switched off.
	Online bool
	// Template is the naming template of imports, whose replaced characters a
	// folder name may have; optional.
	Template func(context.Context) (*importer.Template, error)
	// Writable reports why nothing can be written into the library, or nil.
	// The default asks the operating system.
	Writable func(dir string) error
	// Busy reports that the library is being scanned or its files are being
	// moved; a run waits until it is not, so it never sees half a library.
	// Optional.
	Busy func() bool
	Log  *slog.Logger
}

// Service runs the artist files job.
type Service struct {
	o    Options
	root string
	log  *slog.Logger

	mu      sync.Mutex // guards running, pending and st
	running bool
	pending bool
	st      runState
	// readOnly is set when a write found a read-only file system.
	readOnly atomic.Bool

	processed, total                               atomic.Int64
	nfoRead, nfoWritten, imagesRead, imagesWritten atomic.Int64
	writeFailed                                    atomic.Int64
}

type runState struct {
	started, finished *time.Time
	err               string
}

// New creates the service.
func New(o Options) *Service {
	if o.Log == nil {
		o.Log = slog.Default()
	}
	if o.Writable == nil {
		o.Writable = writableDir
	}
	root := o.MusicDir
	if abs, err := filepath.Abs(root); err == nil && root != "" {
		root = abs
	}
	if o.Dir != "" {
		if err := os.MkdirAll(o.Dir, 0o750); err != nil {
			o.Log.Warn("artist picture cache disabled", "dir", o.Dir, "err", err)
			o.Dir = ""
		}
	}
	return &Service{o: o, root: root, log: o.Log}
}

// Settings are the values admins can change.
type Settings struct {
	// Write creates missing artist.nfo and pictures in the music folder.
	Write bool
	// Language is that of biographies that are written; "" when none was ever
	// chosen, which means English.
	Language string
}

// Settings returns the stored settings.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	var out Settings
	w, err := s.o.Settings.Get(ctx, SettingWrite, "false")
	if err != nil {
		return out, err
	}
	out.Write = w == "true"
	out.Language, err = s.o.Settings.Get(ctx, SettingLanguage, "")
	return out, err
}

// SetSettings stores the settings that are given; a nil write or an empty
// language stay as they are.
func (s *Service) SetSettings(ctx context.Context, write *bool, language string) error {
	switch language {
	case "", "de", "en":
	default:
		return ErrBadLanguage
	}
	if language != "" {
		if err := s.o.Settings.Set(ctx, SettingLanguage, language); err != nil {
			return err
		}
	}
	if write != nil {
		return s.o.Settings.Set(ctx, SettingWrite, fmt.Sprint(*write))
	}
	return nil
}

// Counts describe what was found at the last run.
type Counts struct {
	// Folders are the artists with a folder, Artists all album artists
	// except "Various Artists".
	Folders int `json:"folders"`
	Artists int `json:"artists"`
	// NFO, Images and Backdrops count the folders that have such a file.
	NFO       int `json:"nfo"`
	Images    int `json:"images"`
	Backdrops int `json:"backdrops"`
	// Broken counts NFO files that can't be read.
	Broken int `json:"broken"`
}

// Last is what the current or last run did.
type Last struct {
	NFORead       int64 `json:"nfoRead"`
	NFOWritten    int64 `json:"nfoWritten"`
	ImagesRead    int64 `json:"imagesRead"`
	ImagesWritten int64 `json:"imagesWritten"`
	// WriteFailed counts the files that could not be created, for example
	// for lack of permission in an artist folder.
	WriteFailed int64 `json:"writeFailed"`
}

// Status describes the job, its settings and the library's artist files.
type Status struct {
	Write      bool       `json:"write"`
	Language   string     `json:"language"`
	Running    bool       `json:"running"`
	StartedAt  *time.Time `json:"startedAt,omitempty"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	Processed  int64      `json:"processed"`
	Total      int64      `json:"total"`
	Error      string     `json:"error,omitempty"`
	Writable   bool       `json:"writable"`
	Counts     Counts     `json:"counts"`
	Last       Last       `json:"last"`
}

// Status returns the state of the job.
func (s *Service) Status(ctx context.Context) (Status, error) {
	s.mu.Lock()
	st := Status{Running: s.running, StartedAt: s.st.started, FinishedAt: s.st.finished, Error: s.st.err}
	s.mu.Unlock()
	st.Processed, st.Total = s.processed.Load(), s.total.Load()
	st.Last = Last{NFORead: s.nfoRead.Load(), NFOWritten: s.nfoWritten.Load(), ImagesRead: s.imagesRead.Load(), ImagesWritten: s.imagesWritten.Load(),
		WriteFailed: s.writeFailed.Load()}
	set, err := s.Settings(ctx)
	if err != nil {
		return st, err
	}
	st.Write, st.Language = set.Write, set.Language
	st.Writable = !s.readOnly.Load() && s.o.Writable(s.root) == nil
	c := &st.Counts
	err = s.o.Pool.QueryRow(ctx, `
		SELECT count(folder), count(*), count(nfo_name), count(image_name), count(backdrop_name),
		       count(*) FILTER (WHERE nfo_broken)
		  FROM artist_files`).Scan(&c.Folders, &c.Artists, &c.NFO, &c.Images, &c.Backdrops, &c.Broken)
	return st, err
}

// Start runs the job in the background. While one is active it returns
// ErrRunning and that run is followed by another pass.
func (s *Service) Start(ctx context.Context) error {
	if !s.begin() {
		return ErrRunning
	}
	go s.loop(ctx) //nolint:errcheck // logged and kept in the status
	return nil
}

// Run does the job synchronously, for tests.
func (s *Service) Run(ctx context.Context) error {
	if !s.begin() {
		return ErrRunning
	}
	return s.loop(ctx)
}

func (s *Service) begin() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.running {
		s.pending = true
		return false
	}
	s.running = true
	return true
}

func (s *Service) loop(ctx context.Context) error {
	for {
		start := time.Now()
		for _, c := range []*atomic.Int64{&s.processed, &s.total, &s.nfoRead, &s.nfoWritten, &s.imagesRead, &s.imagesWritten, &s.writeFailed} {
			c.Store(0)
		}
		s.mu.Lock()
		s.pending = false
		s.st = runState{started: &start}
		s.mu.Unlock()

		err := s.run(ctx)

		end := time.Now()
		s.mu.Lock()
		s.st.finished = &end
		if err != nil && ctx.Err() == nil {
			s.st.err = err.Error()
			s.log.Error("artist files job failed", "err", err)
		}
		again := s.pending && ctx.Err() == nil
		if !again {
			s.running = false
		}
		s.mu.Unlock()
		if err == nil {
			s.log.Info("artist files job finished", "took", end.Sub(start).Round(time.Millisecond), "artists", s.processed.Load(),
				"nfoRead", s.nfoRead.Load(), "nfoWritten", s.nfoWritten.Load(),
				"imagesRead", s.imagesRead.Load(), "imagesWritten", s.imagesWritten.Load())
		}
		if !again {
			return err
		}
	}
}
