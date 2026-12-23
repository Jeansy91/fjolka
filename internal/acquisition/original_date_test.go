package acquisition

import (
	"context"
	"testing"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/testdb"
)

func TestOriginalDateFromCache(t *testing.T) {
	pool := testdb.New(t)
	ctx := context.Background()
	const known, undated = "aaaaaaaa-1111-4111-8111-111111111111", "bbbbbbbb-2222-4222-8222-222222222222"
	if _, err := pool.Exec(ctx, `INSERT INTO catalog_release_groups (mbid, title, first_release_date) VALUES ($1, 'a', '1997-05'), ($2, 'b', '')`, known, undated); err != nil {
		t.Fatal(err)
	}
	s := &Service{pool: pool}
	for _, cachedOnly := range []bool{true, false} { // offline: never asks MusicBrainz
		if d, ok := s.OriginalDate(ctx, known, cachedOnly); !ok || d != "1997-05" {
			t.Errorf("known: %q %v", d, ok)
		}
		if d, ok := s.OriginalDate(ctx, undated, cachedOnly); ok || d != "" {
			t.Errorf("undated: %q %v", d, ok)
		}
		if _, ok := s.OriginalDate(ctx, "not-an-id", cachedOnly); ok {
			t.Error("bad id")
		}
	}
}

func TestPreviewShowsReissue(t *testing.T) {
	p := PreviewTemplate(importer.DefaultTemplate, nil)
	if !p.OK || p.Single != "Radiohead/OK Computer (1997)/02 Paranoid Android.flac" || p.Reissue != p.Single {
		t.Errorf("default: %+v", p)
	}
	p = PreviewTemplate("{album} ({original_year}, {year})/{title} {bitdepth}-{samplerate}", nil)
	if !p.OK || p.Reissue != "OK Computer (1997, 2016)/Paranoid Android 16-44.1.flac" {
		t.Errorf("reissue: %+v", p)
	}
}
