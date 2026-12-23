package acquisition

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode"

	"github.com/jeansy91/fjolka/internal/downloadclient"
)

// With SABnzbd's NZB key Fjolka can add downloads, but neither read the queue
// nor the history. Finished downloads are found in the completed folder
// instead: SABnzbd moves a job to <complete>/<category>/<job name> when it is
// done, and the job name is the one Fjolka sent (the release title).

const (
	// defaultFolderSettle is how long the files of a job must stay unchanged
	// before the download counts as finished: SABnzbd may still be moving or
	// unpacking files when the folder first shows up.
	defaultFolderSettle = 2 * time.Minute
	// folderTimeout is how long Fjolka waits for a job to show up.
	folderTimeout = 3 * 24 * time.Hour
	// folderSlack allows for clocks that differ between SABnzbd, the file
	// system and Fjolka when telling a new job from an old one of the same name.
	folderSlack = 2 * time.Minute
	// folderScanMax bounds how many entries of one job are looked at.
	folderScanMax = 20000

	// errNotInCompleteFolder is the error code of a download that never appeared.
	errNotInCompleteFolder = "not_in_complete_folder"
)

// folderState is what the last check saw of one download.
type folderState struct {
	name  string
	sig   string
	since time.Time
}

var errNoCompleteFolder = errors.New("the completed folder of the client is not set or not readable")

// numericSuffix is what SABnzbd adds to a job name that exists already (".1").
var numericSuffix = regexp.MustCompile(`\.\d+$`)

// folderKey reduces a job name to its letters and digits in lower case, so
// that SABnzbd replacing illegal characters doesn't matter.
func folderKey(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(name) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
		}
	}
	return b.String()
}

// jobKey is the key of the name Fjolka sent to SABnzbd.
func jobKey(title string) string {
	return folderKey(strings.TrimSuffix(strings.TrimSpace(title), ".nzb"))
}

// folderMatches reports whether a folder of the completed folder is the job
// with this key: its name equals the job name, or the name with SABnzbd's
// numeric suffix.
func folderMatches(entry, key string) bool {
	if key == "" {
		return false
	}
	return folderKey(entry) == key || folderKey(numericSuffix.ReplaceAllString(entry, "")) == key
}

// folderSig summarizes a job folder: files, bytes and the newest change.
func folderSig(root *os.Root, rel string) (files int, sig string, newest time.Time) {
	var size int64
	n := 0
	_ = fs.WalkDir(root.FS(), rel, func(_ string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if n++; n > folderScanMax {
			return fs.SkipAll
		}
		info, err := d.Info()
		if err != nil {
			return nil
		}
		if info.ModTime().After(newest) {
			newest = info.ModTime()
		}
		if d.Type().IsRegular() {
			files++
			size += info.Size()
		}
		return nil
	})
	return files, strconv.Itoa(files) + "/" + strconv.FormatInt(size, 10) + "/" + strconv.FormatInt(newest.UnixNano(), 10), newest
}

// pollFolder looks for the finished jobs of a client whose key can't list
// downloads. It returns how many downloads stay unfinished.
func (s *Service) pollFolder(ctx context.Context, row clientRow, items []activeRef) (int, error) {
	now := s.now()
	settle := s.folderSettle
	if settle <= 0 {
		settle = defaultFolderSettle
	}

	var waiting []activeRef
	for _, a := range items {
		if a.createdAt.Before(now.Add(-folderTimeout)) {
			s.forgetFolder(a.id)
			s.downloadFailed(ctx, a, errNotInCompleteFolder)
			continue
		}
		waiting = append(waiting, a)
	}
	if len(waiting) == 0 {
		return 0, nil
	}

	var base *os.Root
	var entries []os.DirEntry
	var relDir, rootDir string
	if row.SavePath != "" {
		var err error
		if rootDir, relDir, err = withinRoot(s.downloadsDirs, row.SavePath); err == nil {
			if base, err = os.OpenRoot(rootDir); err == nil {
				defer base.Close()
				var d *os.File
				if d, err = base.Open(relDir); err == nil {
					entries, err = d.ReadDir(-1)
					d.Close()
				}
			}
		}
		if err != nil {
			return s.waitForFolder(ctx, waiting, now)
		}
	} else {
		return s.waitForFolder(ctx, waiting, now)
	}

	open := 0
	for _, a := range waiting {
		key := jobKey(a.title)
		var found string
		var foundNew time.Time
		var foundSig string
		var foundFiles int
		for _, e := range entries {
			if !e.IsDir() || !folderMatches(e.Name(), key) {
				continue
			}
			files, sig, newest := folderSig(base, path.Join(filepath.ToSlash(relDir), e.Name()))
			if newest.Before(a.createdAt.Add(-folderSlack)) {
				continue // an older job of the same name
			}
			if found == "" || newest.After(foundNew) {
				found, foundNew, foundSig, foundFiles = e.Name(), newest, sig, files
			}
		}
		if found != "" && foundFiles > 0 && s.folderSettled(a.id, found, foundSig, now, settle) {
			s.forgetFolder(a.id)
			s.downloadCompleted(ctx, a, downloadclient.Item{Ref: a.ref, Path: filepath.Join(rootDir, relDir, found)})
			continue
		}
		if found == "" {
			s.forgetFolder(a.id)
		}
		open++
		if err := s.progressUnknown(ctx, a.id, now); err != nil {
			return open, err
		}
	}
	return open, nil
}

// waitForFolder keeps downloads open while their completed folder can't be read.
func (s *Service) waitForFolder(ctx context.Context, items []activeRef, now time.Time) (int, error) {
	for _, a := range items {
		if err := s.progressUnknown(ctx, a.id, now); err != nil {
			return len(items), err
		}
	}
	return len(items), errNoCompleteFolder
}

// progressUnknown records a download that is somewhere in the client: the
// progress is -1 until the job shows up in the completed folder.
func (s *Service) progressUnknown(ctx context.Context, id int64, now time.Time) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET status = 'downloading', progress = -1, speed = 0, eta = -1, updated_at = $2 WHERE id = $1 AND status IN ('queued', 'downloading')`, id, now)
	return err
}

// folderSettled notes what a download's folder looks like and reports whether
// it has been the same for the settle time.
func (s *Service) folderSettled(id int64, name, sig string, now time.Time, settle time.Duration) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.folderSeen == nil {
		s.folderSeen = map[int64]folderState{}
	}
	prev, ok := s.folderSeen[id]
	if !ok || prev.name != name || prev.sig != sig {
		s.folderSeen[id] = folderState{name: name, sig: sig, since: now}
		return false
	}
	return now.Sub(prev.since) >= settle
}

func (s *Service) forgetFolder(id int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.folderSeen, id)
}
