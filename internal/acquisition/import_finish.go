package acquisition

import (
	"context"
	"path/filepath"
	"strings"
	"time"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/lyrics"
)

// CoverPicker chooses the cover of an album in the library, as the artwork
// system does: its own pick, a retouched or downloaded cover, else the local
// one. It returns an image file or an audio file with embedded art, "" for none.
type CoverPicker interface {
	Pick(ctx context.Context, albumID int64) (string, error)
}

// LyricsFetcher saves lyrics next to an audio file.
type LyricsFetcher interface {
	Sidecar(ctx context.Context, t lyrics.Track) (string, error)
}

// LyricsSummary counts what happened to the lyrics of an imported album.
type LyricsSummary struct {
	// Written files saved from LRCLIB, Have tracks that had lyrics already,
	// Missing tracks without any, Skipped tracks not looked up (offline).
	Written int `json:"written"`
	Have    int `json:"have"`
	Missing int `json:"missing"`
	Skipped int `json:"skipped,omitempty"`
}

// ImportSummary is what an import did besides placing the files.
type ImportSummary struct {
	Files int `json:"files"`
	// TagsCleaned counts files that had tags removed or stored them twice.
	TagsCleaned int `json:"tagsCleaned"`
	// Cover says where the cover was written: folder, embedded, both, or ""
	// when no cover was written (none found, or the folder had one).
	Cover  string         `json:"cover,omitempty"`
	Lyrics *LyricsSummary `json:"lyrics,omitempty"`
	// Placed lists the files the import wrote (below the library). It is kept
	// for repeating an interrupted import and not shown.
	Placed []string `json:"placed,omitempty"`
	// Tracked, Written and Complete are kept while an import runs, see
	// import_record.go: the run records its files, what they are, and that all
	// of them were placed.
	Tracked  bool                `json:"tracked,omitempty"`
	Written  map[string][]fileID `json:"written,omitempty"`
	Complete bool                `json:"complete,omitempty"`
	// beforeReplace guards files that get the cover, nil for none.
	beforeReplace func(path, tmp string) error
	// Upgrade is set when the files replaced those of an album in the library.
	Upgrade *UpgradeSummary `json:"upgrade,omitempty"`
}

// UpgradeSummary says what an upgrade replaced.
type UpgradeSummary struct {
	// From and To are format codes; Replaced counts the old files that went.
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Replaced int    `json:"replaced"`
}

// finishAlbum does everything after the files are in place: let the scanner
// read the album, write its cover, save lyrics. It works on the files that
// were placed (audio), never on what else is in the folder. None of it can fail the
// import; what goes wrong is logged and left to a later scan.
func (s *Service) finishAlbum(ctx context.Context, id int64, dir string, audio []string, cfg ImportSettings, downloadCover string, sum *ImportSummary) {
	s.scanDone(ctx, dir, false)
	s.finishAlbumRest(ctx, id, dir, audio, cfg, downloadCover, sum)
}

// finishAlbumRest is finishAlbum after the scan: cover and lyrics of the placed files.
func (s *Service) finishAlbumRest(ctx context.Context, id int64, dir string, audio []string, cfg ImportSettings, downloadCover string, sum *ImportSummary) {
	if res := s.writeCovers(ctx, id, dir, audio, cfg.Cover, downloadCover, sum.beforeReplace); res.Changed() {
		switch {
		case res.Folder && res.Embedded > 0:
			sum.Cover = importer.CoverBoth
		case res.Folder:
			sum.Cover = importer.CoverFolder
		default:
			sum.Cover = importer.CoverEmbedded
		}
		s.scanDone(ctx, dir, true) // new cover files, changed audio
	}
	if s.lyr != nil {
		sum.Lyrics = s.saveLyrics(ctx, audio)
	}
}

// albumOf finds the album the scanner made of the files in dir.
func (s *Service) albumOf(ctx context.Context, dir string) int64 {
	var id int64
	err := s.pool.QueryRow(ctx, `SELECT album_id FROM tracks WHERE starts_with(path, $1) GROUP BY album_id ORDER BY count(*) DESC LIMIT 1`,
		strings.TrimSuffix(dir, string(filepath.Separator))+string(filepath.Separator)).Scan(&id)
	if err != nil {
		return 0
	}
	return id
}

// writeCovers puts the album's cover where the setting says.
func (s *Service) writeCovers(ctx context.Context, id int64, dir string, audio []string, mode, downloadCover string, beforeReplace func(path, tmp string) error) importer.CoverResult {
	source := ""
	if s.coverPick != nil {
		if album := s.albumOf(ctx, dir); album > 0 {
			p, err := s.coverPick.Pick(ctx, album)
			if err != nil {
				s.log.Warn("could not choose the cover of the imported album", "dir", dir, "err", err)
			}
			source = p
		}
	}
	if source == "" {
		source = downloadCover
	}
	if source == "" {
		// The files may carry a picture of their own.
		for _, a := range audio {
			if _, err := importer.LoadCover(a); err == nil {
				source = a
				break
			}
		}
	}
	plan := importer.PlanCover(source, dir, audio, mode, false)
	if plan.Empty() {
		return importer.CoverResult{}
	}
	plan.BeforeReplace = beforeReplace
	res, err := importer.ApplyCover(ctx, plan, s.images, id)
	if err != nil {
		s.log.Warn("could not write the cover of the imported album", "dir", dir, "err", err)
	}
	return res
}

// saveLyrics asks for the lyrics of every file, politely: one lookup at a time
// with a pause between them. Missing lyrics are not a problem.
func (s *Service) saveLyrics(ctx context.Context, audio []string) *LyricsSummary {
	sum := &LyricsSummary{}
	for i, a := range audio {
		if ctx.Err() != nil {
			sum.Skipped += len(audio) - i
			break
		}
		t := lyricsTrack(a)
		out, err := s.lyr.Sidecar(ctx, t)
		switch {
		case err != nil:
			s.log.Debug("lyrics lookup failed", "file", filepath.Base(a), "err", err)
			sum.Missing++
		case out == lyrics.SidecarWritten:
			sum.Written++
		case out == lyrics.SidecarHave:
			sum.Have++
		case out == lyrics.SidecarOffline:
			sum.Skipped++
		default:
			sum.Missing++
		}
		if s.lyrInterval > 0 && out != lyrics.SidecarHave && out != lyrics.SidecarOffline && i < len(audio)-1 {
			select {
			case <-ctx.Done():
			case <-time.After(s.lyrInterval):
			}
		}
	}
	return sum
}

func lyricsTrack(path string) lyrics.Track {
	t := lyrics.Track{Path: path}
	if tags, err := taglib.ReadTags(path); err == nil {
		first := func(k string) string {
			if v := tags[k]; len(v) > 0 {
				return v[0]
			}
			return ""
		}
		t.Title, t.Artist, t.Album = first(taglib.Title), first(taglib.Artist), first(taglib.Album)
	}
	if p, err := taglib.ReadProperties(path); err == nil {
		t.DurationMS = int(p.Length.Milliseconds())
	}
	return t
}
