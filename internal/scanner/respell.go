package scanner

// A case-insensitive file system (a Windows drive, for example) finds a file
// under any spelling of its name, so the path in the database can differ from
// the one on disk in upper and lower case only. Such a row is the same song:
// it takes the spelling of the walk instead of being replaced by a new row,
// which would lose likes, playlist entries and the like.

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeansy91/fjolka/internal/trackdata"
)

// foldKey is the same for two paths exactly when strings.EqualFold says they
// are equal: every letter becomes the smallest of its case variants.
func foldKey(path string) string {
	if !utf8.ValidString(path) {
		return path
	}
	// Nearly every path is plain ASCII, where the smallest variant is the upper case.
	if strings.IndexFunc(path, func(r rune) bool { return r >= utf8.RuneSelf }) < 0 {
		return strings.ToUpper(path)
	}
	return strings.Map(func(r rune) rune {
		least := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			least = min(least, f)
		}
		return least
	}, path)
}

// foldIndex lists the known paths by their fold key.
func foldIndex(existing map[string]known) map[string][]string {
	out := make(map[string][]string, len(existing))
	for path := range existing {
		key := foldKey(path)
		out[key] = append(out[key], path)
	}
	return out
}

// sameOrGone reports whether old is no file of its own besides path: it is not
// there, or it is the very same file.
func sameOrGone(old, path string) bool {
	a, err := os.Stat(old)
	if err != nil {
		return errors.Is(err, fs.ErrNotExist)
	}
	b, err := os.Stat(path)
	return err == nil && os.SameFile(a, b)
}

// limitToFolder keeps the known files that lie below dir, also under another
// spelling of it. The returned paths are of a spelling that no longer exists:
// they may be matched with a file found in dir, but are not dir's to remove,
// as on a case-sensitive file system they were another folder.
func limitToFolder(existing map[string]known, dir string) (matchOnly []string) {
	const sep = string(filepath.Separator)
	depth := strings.Count(dir, sep) + 1
	type verdict struct{ same, gone bool }
	others := map[string]verdict{}
	dirInfo, dirErr := os.Stat(dir)
next:
	for path := range existing {
		if strings.HasPrefix(path, dir+sep) {
			continue
		}
		// The part of the path that is as deep as dir.
		end := 0
		for range depth {
			i := strings.Index(path[end:], sep)
			if i < 0 {
				delete(existing, path)
				continue next
			}
			end += i + 1
		}
		head := path[:end-1]
		if !strings.EqualFold(head, dir) {
			delete(existing, path)
			continue
		}
		v, ok := others[head]
		if !ok {
			info, err := os.Stat(head)
			v.gone = errors.Is(err, fs.ErrNotExist)
			v.same = err == nil && dirErr == nil && os.SameFile(info, dirInfo)
			others[head] = v
		}
		switch {
		case v.same:
		case v.gone:
			matchOnly = append(matchOnly, path)
		default:
			delete(existing, path)
		}
	}
	return matchOnly
}

// matchSpellings finds for each found file the known paths that are older
// spellings of it: not seen by the walk, equal but for the case, and no file of
// their own. A path that could belong to several files is left alone.
func matchSpellings(index map[string][]string, seen map[string]struct{}, found []fileInfo) map[string][]string {
	byKey := map[string][]string{}
	for _, f := range found {
		key := foldKey(f.path)
		byKey[key] = append(byKey[key], f.path)
	}
	out := map[string][]string{}
	for key, paths := range byKey {
		for _, old := range index[key] {
			if _, ok := seen[old]; ok {
				continue
			}
			match, n := "", 0
			for _, path := range paths {
				if sameOrGone(old, path) {
					match, n = path, n+1
				}
			}
			if n == 1 {
				out[match] = append(out[match], old)
			}
		}
	}
	return out
}

// coverRespeller finds the new spelling of cover paths of respelled tracks.
type coverRespeller map[string][]os.DirEntry

// find returns cover in the folder and spelling of path, if cover lay next to
// old and is not a file of its own; else cover as it is.
func (c coverRespeller) find(cover, old, path string) string {
	if cover == "" || !strings.EqualFold(filepath.Dir(cover), filepath.Dir(old)) {
		return cover
	}
	dir, name := filepath.Dir(path), filepath.Base(cover)
	entries, ok := c[dir]
	if !ok {
		entries, _ = os.ReadDir(dir)
		c[dir] = entries
	}
	spelled, n := "", 0
	for _, e := range entries {
		if e.Name() == name {
			spelled, n = name, 1
			break
		}
		if strings.EqualFold(e.Name(), name) {
			spelled, n = e.Name(), n+1
		}
	}
	if n != 1 {
		return cover
	}
	if next := filepath.Join(dir, spelled); next != cover && sameOrGone(cover, next) {
		return next
	}
	return cover
}

// respell gives the rows of older spellings the path the walk found, in one
// transaction. Where several rows are the same song, the one with the lowest id
// stays (clients hold on to ids), takes the user data of the others and is read
// again. existing is updated to match; merged counts the rows deleted.
func (s *Scanner) respell(ctx context.Context, existing map[string]known, matches map[string][]string) (merged int64, err error) {
	if len(matches) == 0 {
		return 0, nil
	}
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit

	covers := coverRespeller{}
	moved := map[string]string{} // old cover path -> new
	next := make(map[string]known, len(matches))
	for path, olds := range matches {
		rows := make([]known, 0, len(olds)+1)
		for _, old := range olds {
			k := existing[old]
			rows = append(rows, k)
			if c := covers.find(k.cover, old, path); c != k.cover {
				moved[k.cover] = c
			}
		}
		if k, ok := existing[path]; ok {
			rows = append(rows, k)
			if c := covers.find(k.cover, path, path); c != k.cover {
				moved[k.cover] = c
			}
		}
		keep := rows[0]
		for _, r := range rows[1:] {
			if r.id < keep.id {
				keep = r
			}
		}
		for _, r := range rows {
			if r.id == keep.id {
				continue
			}
			if err := trackdata.Carry(ctx, tx, r.id, keep.id); err != nil {
				return 0, err
			}
			tag, err := tx.Exec(ctx, `DELETE FROM tracks WHERE id = $1`, r.id)
			if err != nil {
				return 0, err
			}
			merged += tag.RowsAffected()
		}
		if len(rows) > 1 {
			// Stored, so the file is also read again if this scan doesn't get to it.
			keep.mtimeUS = 0
		}
		if _, err := tx.Exec(ctx, `UPDATE tracks SET path = $2, mtime_us = $3 WHERE id = $1`, keep.id, path, keep.mtimeUS); err != nil {
			return 0, fmt.Errorf("respell %q: %w", path, err)
		}
		next[path] = keep
	}
	if len(moved) > 0 {
		from := make([]string, 0, len(moved))
		to := make([]string, 0, len(moved))
		for a, b := range moved {
			from, to = append(from, a), append(to, b)
		}
		for _, q := range []string{
			`UPDATE tracks SET cover_path = m.new FROM unnest($1::text[], $2::text[]) AS m (old, new) WHERE tracks.cover_path = m.old`,
			`UPDATE albums SET cover_path = m.new FROM unnest($1::text[], $2::text[]) AS m (old, new) WHERE albums.cover_path = m.old`,
		} {
			if _, err := tx.Exec(ctx, q, from, to); err != nil {
				return 0, err
			}
		}
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	for path, olds := range matches {
		for _, old := range olds {
			delete(existing, old)
		}
		k := next[path]
		if c, ok := moved[k.cover]; ok {
			k.cover = c
		}
		existing[path] = k
	}
	s.log.Info("took over the spelling of the files", "files", len(matches), "merged", merged)
	return merged, nil
}
