package acquisition

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/importer"
)

const otherGroup = "99999999-9999-4999-8999-999999999999"

// libraryCopy puts an OK Computer of Radiohead with the songs into the library.
func (e *env) libraryCopy(t *testing.T, group string, songs []mbTrack) {
	t.Helper()
	album := e.libraryAlbum(t, "Radiohead", radiohead, "OK Computer", group)
	for i, s := range songs {
		e.exec(t, `
			INSERT INTO tracks (path, size, mtime_us, title, album_id, artist_id, track_no, duration_ms, format, search_key)
			SELECT $2::text, 1, 1, $3::text, id, artist_id, $4::int, $5::int, 'flac', $3::text FROM albums WHERE id = $1::bigint`,
			album, fmt.Sprintf("/elsewhere/%d/%d.flac", album, i), s.title, i+1, s.ms)
	}
}

func TestImportAlbumAlreadyInLibrary(t *testing.T) {
	longer := []mbTrack{{"Airbag", 60_000}, {"Paranoid Android", 60_000}, {"Karma Police", 60_000}}
	other := []mbTrack{{"One", 1000}, {"Two", 1000}, {"Three", 1000}}
	for _, tc := range []struct {
		name string
		// merged: MusicBrainz merged the wanted release group into the library's.
		merged  bool
		songs   []mbTrack
		blocked bool
	}{
		{name: "merged release group", merged: true, blocked: true},
		{name: "same songs in another group", songs: okcTracks, blocked: true},
		{name: "lengths unknown", songs: []mbTrack{{"AIRBAG", 0}, {"Paranoid Android", 0}, {"Karma Police", 0}}, blocked: true},
		{name: "self-titled album with other songs", songs: other},
		{name: "live album with the same title", songs: longer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rel := mbRelease(okcRelease, "", okcTracks)
			if tc.merged {
				rel.ReleaseGroup.ID = otherGroup
			}
			e := newImportEnv(t, rel)
			if tc.merged {
				e.fake.merged = map[string]string{okcMBID: otherGroup}
			}
			e.libraryCopy(t, otherGroup, tc.songs)
			id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
			if !tc.blocked {
				e.run(t)
				if st, code := e.status(t, id); st != "imported" {
					t.Fatalf("status %s %q", st, code)
				}
				return
			}
			wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonInLibrary})
			if got := listing(e.lib); got != nil {
				t.Errorf("library touched: %v", got)
			}
			// It waits for an admin and isn't searched again.
			if w := e.wanted(t, okcMBID); w.Status != "downloading" {
				t.Errorf("album: %+v", w)
			}
		})
	}
}

func TestImportUpgradeOfAnAlbumInLibrary(t *testing.T) {
	e := newImportEnv(t)
	id, _ := e.flacUpgrade(t)
	// A second copy of the album under another group doesn't stop it either.
	e.libraryCopy(t, otherGroup, okcTracks)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("status %s %q", st, code)
	}
}

// inLibraryBlocked is a finished OK Computer download stopped because the
// library has the songs under another release group.
func inLibraryBlocked(t *testing.T) (*importEnv, int64) {
	t.Helper()
	e := newImportEnv(t)
	e.libraryCopy(t, otherGroup, okcTracks)
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonInLibrary})
	return e, id
}

func TestImportDiscardOfAnAlbumInLibrary(t *testing.T) {
	e, id := inLibraryBlocked(t)
	ctx := context.Background()
	if err := e.svc.DiscardImport(ctx, id); err != nil {
		t.Fatal(err)
	}
	if st, code := e.status(t, id); st != "failed" || code != "import_discarded" {
		t.Errorf("discarded: %s %q", st, code)
	}
	if w := e.wanted(t, okcMBID); w.Status != "failed" || w.Detail != "cancelled" {
		t.Errorf("album: %+v", w)
	}
	if got := strings.Join(e.qb.deleted, ","); got != "abc123:true" {
		t.Errorf("client: %q", got)
	}
	if err := e.svc.DiscardImport(ctx, id); !errors.Is(err, ErrNotBlocked) {
		t.Errorf("twice: %v", err)
	}
}

func TestImportChosenByHandDespiteSameSongs(t *testing.T) {
	ctx := context.Background()
	t.Run("imported", func(t *testing.T) {
		e, id := inLibraryBlocked(t)
		if err := e.svc.ImportWith(ctx, id, okcRelease); err != nil {
			t.Fatal(err)
		}
		e.run(t)
		if st, code := e.status(t, id); st != "imported" {
			t.Fatalf("status %s %q", st, code)
		}
	})
	t.Run("the same release group still counts", func(t *testing.T) {
		e, id := inLibraryBlocked(t)
		e.libraryAlbum(t, "Radiohead", radiohead, "OKC", okcMBID)
		if err := e.svc.ImportWith(ctx, id, okcRelease); err != nil {
			t.Fatal(err)
		}
		wantReasons(t, e.blockedReport(t, id), Reason{Code: ReasonInLibrary})
	})
	t.Run("leftovers are not chosen by hand", func(t *testing.T) {
		if (importJob{Forced: okcRelease, Files: []string{"a.flac"}}).chosenByHand() || !(importJob{Forced: okcRelease}).chosenByHand() {
			t.Error("chosenByHand")
		}
	})
}

func TestImportChosenReleaseOfMergedGroup(t *testing.T) {
	rel := mbRelease(okcRelease, "", okcTracks)
	rel.ReleaseGroup.ID = otherGroup
	e := newImportEnv(t, rel)
	e.fake.merged = map[string]string{okcMBID: otherGroup}
	id := e.completed(t, "torrent", e.rip(t, "release", okcFiles))
	e.exec(t, `UPDATE downloads SET import_release_mbid = $2::uuid WHERE id = $1`, id, okcRelease)
	e.run(t)
	if st, code := e.status(t, id); st != "imported" {
		t.Fatalf("status %s %q", st, code)
	}
}

func TestSameSongs(t *testing.T) {
	var tracks []importer.Track
	var have []song
	for i := range 17 {
		title := fmt.Sprintf("song %d", i)
		tracks = append(tracks, importer.Track{Title: title, LengthMS: 200_000})
		have = append(have, song{title, 204_000})
	}
	with := func(changed int, ms int) []song {
		out := append([]song(nil), have...)
		for i := range changed {
			out[i].ms = ms
		}
		return out
	}
	for _, tc := range []struct {
		name string
		have []song
		want bool
	}{
		{"all", have, true},
		{"one of 17 differs", with(1, 300_000), true},
		{"two of 17 differ", with(2, 300_000), false},
		{"one less", have[:16], true},
		{"two less", have[:15], false},
		{"two more", append(with(0, 0), song{"x", 0}, song{"y", 0}), false},
		{"none", nil, false},
	} {
		if got := sameSongs(tracks, tc.have); got != tc.want {
			t.Errorf("%s: %v", tc.name, got)
		}
	}
}
