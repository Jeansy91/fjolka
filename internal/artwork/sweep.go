package artwork

import (
	"context"
	"os"
	"path/filepath"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// SweepUnused deletes the files in dir that the query usedNames, which
// returns one file name per row, doesn't list. Files younger than an hour
// are kept, they may be about to be stored. Nothing is deleted when dir is
// empty or the names could not all be read.
func SweepUnused(ctx context.Context, pool *pgxpool.Pool, dir, usedNames string) {
	if dir == "" {
		return
	}
	rows, err := pool.Query(ctx, usedNames)
	if err != nil {
		return
	}
	defer rows.Close()
	used := map[string]bool{}
	for rows.Next() {
		var n string
		if rows.Scan(&n) != nil {
			return
		}
		used[n] = true
	}
	// With an incomplete list, files still in use would be deleted.
	if rows.Err() != nil {
		return
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return
	}
	for _, e := range entries {
		if e.IsDir() || used[e.Name()] {
			continue
		}
		if fi, err := e.Info(); err == nil && time.Since(fi.ModTime()) > time.Hour {
			_ = os.Remove(filepath.Join(dir, e.Name()))
		}
	}
}
