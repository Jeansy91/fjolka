package acquisition

// Which files in the library are an import's own.
//
// A repeated run may replace the files its earlier runs placed, and nothing
// else. The names of the planned files don't tell which those are: the run may
// have stopped before it placed any, and then files of the same names are the
// old ones of an upgrade, or somebody else's. So the run records the size and
// modification time of every file before the file gets its name in the library
// (renaming keeps both), and only a file that looks like the record is its own.
// Recording first leaves no moment in which a placed file is unknown. A record
// without its file means nothing. Where nothing is recorded, as for what
// earlier versions of Fjolka stored, no file is taken for the import's own.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

// fileID recognises a file an import wrote.
type fileID struct {
	Size  int64 `json:"s"`
	MTime int64 `json:"m"`
}

func idOf(fi os.FileInfo) fileID { return fileID{Size: fi.Size(), MTime: fi.ModTime().UnixNano()} }

// inLibraryRel is a path below the library with "/", as records keep it.
func (s *Service) inLibraryRel(path string) string {
	return filepath.ToSlash(strings.TrimPrefix(path, s.libraryDir+string(filepath.Separator)))
}

// wrote reports whether the file fi at path is one the record names.
func (s *Service) wrote(written map[string][]fileID, path string, fi os.FileInfo) bool {
	return fi.Mode().IsRegular() && slices.Contains(written[s.inLibraryRel(path)], idOf(fi))
}

func (s *Service) wroteFile(written map[string][]fileID, path string) bool {
	fi, err := os.Lstat(path)
	return err == nil && s.wrote(written, path, fi)
}

// stillThere is what of an earlier record still describes a file.
func (s *Service) stillThere(written map[string][]fileID) map[string][]fileID {
	out := map[string][]fileID{}
	for rel := range written {
		p := filepath.Join(s.libraryDir, filepath.FromSlash(rel))
		if fi, err := os.Lstat(p); err == nil && s.wrote(written, p, fi) {
			out[rel] = []fileID{idOf(fi)}
		}
	}
	return out
}

var errNotOurs = errors.New("the file is not one this import wrote")

// importRecord stores what an import writes while it writes it.
type importRecord struct {
	s   *Service
	ctx context.Context
	id  int64
	dir string
	sum *ImportSummary
}

func (s *Service) newImportRecord(ctx context.Context, id int64, dir string, sum *ImportSummary) *importRecord {
	if sum.Written == nil {
		sum.Written = map[string][]fileID{}
	}
	return &importRecord{s: s, ctx: context.WithoutCancel(ctx), id: id, dir: dir, sum: sum}
}

func (r *importRecord) save() error {
	b, err := json.Marshal(r.sum)
	if err != nil {
		return err
	}
	return r.s.savePlan(r.ctx, r.id, r.dir, b)
}

func (r *importRecord) add(path, content string) error {
	fi, err := os.Lstat(content)
	if err != nil {
		return err
	}
	rel := r.s.inLibraryRel(path)
	r.sum.Written[rel] = append(r.sum.Written[rel], idOf(fi))
	return nil
}

// placing records the temporary files right before they get their names.
func (r *importRecord) placing(dsts, temps []string) error {
	for i, tmp := range temps {
		if err := r.add(dsts[i], tmp); err != nil {
			return err
		}
	}
	if err := r.save(); err != nil {
		return fmt.Errorf("%w: %w", errDatabase, err)
	}
	return nil
}

// replacing records the new content of an own file before it takes its place,
// and refuses to replace any other file.
func (r *importRecord) replacing(path, tmp string) error {
	if !r.s.wroteFile(r.sum.Written, path) {
		return errNotOurs
	}
	if err := r.add(path, tmp); err != nil {
		return err
	}
	return r.save()
}

// done drops the record from a summary that is finished.
func (sum *ImportSummary) done() {
	sum.Written, sum.Tracked, sum.Complete, sum.beforeReplace = nil, false, false, nil
}
