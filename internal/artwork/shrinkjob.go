package artwork

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// ShrinkStatus is the progress of the pass that downscales stored covers.
type ShrinkStatus struct {
	Running    bool       `json:"running"`
	FinishedAt *time.Time `json:"finishedAt,omitempty"`
	// Total is the number of downloaded cover files looked at, Processed how
	// many are done; Shrunk counts the files made smaller and Albums the
	// albums that use them.
	Total     int `json:"total"`
	Processed int `json:"processed"`
	Shrunk    int `json:"shrunk"`
	Albums    int `json:"albums"`
	// SavedBytes is the space freed.
	SavedBytes int64  `json:"savedBytes"`
	Error      string `json:"error,omitempty"`
}

// StartShrink downscales the covers stored in the cache directory to the
// maximum size, in the background. It returns ErrRunning while a pass is
// active and ErrNoCache without a cache directory. Covers of the music
// folder, retouched covers and retouch originals are left alone.
func (s *Service) StartShrink(ctx context.Context) error {
	if s.dir == "" {
		return ErrNoCache
	}
	if !s.shrinking.CompareAndSwap(false, true) {
		return ErrRunning
	}
	limit, err := s.MaxSize(ctx)
	if err != nil || limit <= 0 {
		s.shrinking.Store(false)
		if err == nil {
			err = ErrBadMaxSize
		}
		return err
	}
	s.mu.Lock()
	s.shrinkSt = ShrinkStatus{Running: true}
	s.mu.Unlock()
	go func() {
		err := s.shrinkAll(ctx, limit)
		now := time.Now()
		s.mu.Lock()
		s.shrinkSt.Running = false
		s.shrinkSt.FinishedAt = &now
		if err != nil && ctx.Err() == nil {
			s.shrinkSt.Error = err.Error()
			s.log.Error("cover shrink failed", "err", err)
		}
		st := s.shrinkSt
		s.mu.Unlock()
		s.shrinking.Store(false)
		if err == nil {
			s.log.Info("cover shrink finished", "files", st.Shrunk, "albums", st.Albums, "savedBytes", st.SavedBytes)
		}
	}()
	return nil
}

func (s *Service) updateShrink(fn func(*ShrinkStatus)) {
	s.mu.Lock()
	fn(&s.shrinkSt)
	s.mu.Unlock()
}

// shrinkAll downscales every downloaded cover longer than limit pixels.
func (s *Service) shrinkAll(ctx context.Context, limit int) error {
	rows, err := s.pool.Query(ctx, `
		SELECT DISTINCT art_path FROM albums
		 WHERE art_path IS NOT NULL AND art_source IS DISTINCT FROM 'retouch'
		   AND art_path NOT IN (SELECT image_path FROM cover_retouch WHERE image_path IS NOT NULL
		                        UNION SELECT base_path FROM cover_retouch WHERE base_path IS NOT NULL)`)
	if err != nil {
		return err
	}
	var names []string
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		names = append(names, n)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	s.updateShrink(func(st *ShrinkStatus) { st.Total = len(names) })
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := s.shrinkFile(ctx, name, limit); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			s.log.Warn("cover shrink skipped a file", "file", name, "err", err)
		}
		s.updateShrink(func(st *ShrinkStatus) { st.Processed++ })
	}
	s.sweep(context.WithoutCancel(ctx))
	return nil
}

// shrinkFile downscales one stored cover and points the albums that use it to
// the new file, bumping their revision so clients reload it.
func (s *Service) shrinkFile(ctx context.Context, name string, limit int) error {
	path := s.File(name)
	b, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	if cfg, _, err := image.DecodeConfig(bytes.NewReader(b)); err != nil || cfg.Width <= limit && cfg.Height <= limit {
		return nil
	}
	small, ok := shrink(b, limit)
	if !ok {
		return nil
	}
	newName, err := s.writeFile(small)
	if err != nil {
		return err
	}
	// The picture stays the same, so a review of the old revision (import
	// history) is carried over to the new one.
	var albums int
	if err := s.pool.QueryRow(ctx, `
		WITH changed AS (
			UPDATE albums SET art_path = $2, art_rev = art_rev + 1
			 WHERE art_path = $1 AND art_source IS DISTINCT FROM 'retouch'
			RETURNING id, art_rev
		), carried AS (
			UPDATE cover_reviews r SET art_rev = c.art_rev
			  FROM changed c
			 WHERE r.album_id = c.id AND r.art_rev = c.art_rev - 1
		)
		SELECT count(*) FROM changed`, name, newName).Scan(&albums); err != nil {
		return err
	}
	s.updateShrink(func(st *ShrinkStatus) {
		st.Shrunk++
		st.Albums += albums
		st.SavedBytes += int64(len(b) - len(small))
	})
	return nil
}

// writeFile stores image bytes in the cache directory under a name derived
// from their content and returns the name.
func (s *Service) writeFile(b []byte) (string, error) {
	ext := ""
	switch http.DetectContentType(b) {
	case "image/jpeg":
		ext = ".jpg"
	case "image/png":
		ext = ".png"
	case "image/webp":
		ext = ".webp"
	default:
		return "", ErrNotImage
	}
	sum := sha256.Sum256(b)
	name := hex.EncodeToString(sum[:])[:24] + ext
	path := filepath.Join(s.dir, name)
	if fileExists(path) {
		return name, nil
	}
	tmp, err := os.CreateTemp(s.dir, ".download-*")
	if err != nil {
		return "", err
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		_ = os.Remove(tmp.Name())
		return "", errors.Join(werr, cerr)
	}
	if err := os.Rename(tmp.Name(), path); err != nil { //nolint:gosec // content-hash name inside the artwork cache dir
		_ = os.Remove(tmp.Name())
		return "", err
	}
	return name, nil
}
