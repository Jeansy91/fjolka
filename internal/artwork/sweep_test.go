package artwork

import (
	"context"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/jeansy91/fjolka/internal/testdb"
)

// A list of used files that could not be read completely must not get the
// files that are missing in it deleted.
func TestSweepUnused(t *testing.T) {
	pool := testdb.New(t)
	tests := []struct {
		name  string
		query string
		left  []string
	}{
		{"complete list", `VALUES ('used')`, []string{"used"}},
		// The first two rows arrive, the third one fails.
		{"query fails midway", `SELECT CASE WHEN 1 / (3 - g) IS NOT NULL THEN 'used' END FROM generate_series(1, 5) g`, []string{"other", "used"}},
		{"row can't be read", `VALUES ('used'), (NULL)`, []string{"other", "used"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			for _, name := range []string{"used", "other"} {
				p := filepath.Join(dir, name)
				if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
					t.Fatal(err)
				}
				if err := os.Chtimes(p, timeHourAgo(), timeHourAgo()); err != nil {
					t.Fatal(err)
				}
			}
			SweepUnused(context.Background(), pool, dir, tt.query)
			entries, err := os.ReadDir(dir)
			if err != nil {
				t.Fatal(err)
			}
			var left []string
			for _, e := range entries {
				left = append(left, e.Name())
			}
			if !slices.Equal(left, tt.left) {
				t.Errorf("files left = %q, want %q", left, tt.left)
			}
		})
	}
}
