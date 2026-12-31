package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// SABnzbd deletes only the incomplete files of failed jobs from its history,
// never the folder of a finished one. When Fjolka gives a finished Usenet
// download up, it therefore deletes that folder itself. This can't be undone:
// whenever it isn't certain that the folder is this download's and nothing
// else needs it, the folder stays.

// removeItem removes a download at its client and then, when its files are to
// go, the finished folder of a Usenet job. A client that doesn't answer leaves
// both for later (purgePending).
func (s *Service) removeItem(ctx context.Context, it clientItem, opts downloadclient.RemoveOptions) bool {
	if !s.removeFromClient(ctx, it.client, it.ref, opts) {
		return false
	}
	if opts.DeleteFiles {
		s.deleteJobFolder(ctx, it)
	}
	return true
}

// deleteJobFolder deletes the finished folder of a given up Usenet download. A
// failure is logged and not tried again.
func (s *Service) deleteJobFolder(ctx context.Context, it clientItem) {
	// Without its client a path can't be mapped. Torrent clients delete the
	// files themselves.
	if it.protocol != "usenet" || it.path == "" || it.client == nil {
		return
	}
	ctx = context.WithoutCancel(ctx)
	keep := func(why string) {
		s.log.Info("keeping the folder of a discarded download", "id", it.id, "path", it.path, "why", why)
	}
	client, err := s.clientRow(ctx, *it.client)
	if err != nil {
		keep("its download client can't be read")
		return
	}
	local, _ := s.localSource(ctx, importJob{ClientID: it.client, ClientPath: it.path})
	if !filepath.IsAbs(local) {
		keep("its path isn't absolute here")
		return
	}
	fi, err := os.Lstat(local)
	if errors.Is(err, fs.ErrNotExist) {
		s.log.Debug("the folder of a discarded download is gone already", "id", it.id, "path", local)
		return
	}
	if err != nil || !fi.IsDir() { // a link or a single file
		keep("it is not a folder")
		return
	}
	root, rel, err := withinRoot(s.downloadsDirs, local)
	if err != nil || rel == "." {
		keep("it is not inside a downloads folder")
		return
	}
	target := filepath.Join(root, rel)
	// SABnzbd may be set to make no job folders: then the path is a folder
	// shared by many downloads.
	if !folderMatches(filepath.Base(target), jobKey(it.title)) {
		keep("its name is not the job's")
		return
	}
	lib := s.resolvedLibrary()
	if s.keepSourceRoot(ctx, target, client.LocalPath) || lib != "" && (importer.Under(target, lib) || importer.Under(lib, target)) {
		keep("it is a shared folder or part of the library")
		return
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		s.log.Warn("could not delete the folder of a discarded download", "id", it.id, "path", target, "err", logsafe.Err(err))
		return
	}
	defer r.Close()
	used, err := s.folderNeeded(ctx, r, it.id, target, rel)
	if err != nil {
		s.log.Warn("keeping the folder of a discarded download", "id", it.id, "path", target, "err", logsafe.Err(err))
		return
	}
	if used {
		keep("another download or old music uses it")
		return
	}
	if err := r.RemoveAll(rel); err != nil {
		s.log.Warn("could not delete the folder of a discarded download", "id", it.id, "path", target, "err", logsafe.Err(err))
		return
	}
	s.log.Info("deleted the folder of a discarded download", "id", it.id, "path", target)
}

// folderNeeded reports whether something else than the download id needs the
// folder target (rel below root).
func (s *Service) folderNeeded(ctx context.Context, root *os.Root, id int64, target, rel string) (bool, error) {
	overlaps := func(p string) bool {
		if !filepath.IsAbs(p) {
			return false
		}
		r, err := resolvePath(p)
		return err != nil || importer.Under(target, r) || importer.Under(r, target)
	}
	// Every download that isn't failed, and a later one that was cancelled and
	// may have kept its files.
	rows, err := s.pool.Query(ctx, `
		SELECT `+clientItemCols+`, created_at FROM downloads
		 WHERE id <> $1 AND (status <> 'failed' OR (error = 'cancelled' AND id > $1))`, id)
	if err != nil {
		return false, err
	}
	var others []clientItem
	var o clientItem
	_, err = pgx.ForEachRow(rows, []any{&o.id, &o.protocol, &o.client, &o.ref, &o.path, &o.title, &o.createdAt}, func() error {
		others = append(others, o)
		return nil
	})
	if err != nil {
		return false, err
	}
	_, _, newest := folderSig(root, filepath.ToSlash(rel))
	for _, o := range others {
		if o.path == "" {
			// A job still running has no path yet: the folder may be its, by the
			// rule pollFolder finds jobs with.
			if folderMatches(filepath.Base(target), jobKey(o.title)) && !newest.Before(o.createdAt.Add(-folderSlack)) {
				return true, nil
			}
			continue
		}
		mapped, _ := s.localSource(ctx, importJob{ClientID: o.client, ClientPath: o.path})
		if overlaps(o.path) || overlaps(mapped) {
			return true, nil
		}
	}

	rows, err = s.pool.Query(ctx, `SELECT root, dir, files FROM leftover_items WHERE status IN ('queued', 'importing')`)
	if err != nil {
		return false, err
	}
	var itemRoot, dir string
	var raw []byte
	needed := false
	_, err = pgx.ForEachRow(rows, []any{&itemRoot, &dir, &raw}, func() error {
		var files []leftoverFile
		if err := json.Unmarshal(raw, &files); err != nil {
			return err
		}
		// An item may hold files of several folders below dir.
		needed = needed || importer.Under(target, dir)
		for _, f := range files {
			needed = needed || importer.Under(target, filepath.Join(itemRoot, filepath.FromSlash(f.Path)))
		}
		return nil
	})
	return needed, err
}
