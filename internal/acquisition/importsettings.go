package acquisition

import (
	"context"
	"errors"
	"os"

	"github.com/jeansy91/fjolka/internal/importer"
)

// Setting keys of the importer, see ImportSettings.
const (
	SettingImportModeTorrent      = "import.mode_torrent"
	SettingImportModeUsenet       = "import.mode_usenet"
	SettingImportTemplate         = "import.template"
	SettingImportRemoveFromClient = "import.remove_from_client"
	SettingImportCover            = "import.cover"
)

// ImportSettings say how finished downloads go into the library.
type ImportSettings struct {
	// ModeTorrent and ModeUsenet are move, copy or hardlink. Torrents are
	// copied by default so they keep seeding; Usenet downloads are moved.
	ModeTorrent string `json:"modeTorrent"`
	ModeUsenet  string `json:"modeUsenet"`
	// Template names the files, see importer.DefaultTemplate.
	Template string `json:"template"`
	// RemoveFromClient takes a download out of its client after the import.
	// Torrents only when their files were moved, because copied ones keep seeding.
	RemoveFromClient bool `json:"removeFromClient"`
	// Cover is where the cover goes: folder (cover.jpg), embedded (in every
	// file) or both.
	Cover string `json:"cover"`
}

// Library says whether the importer can write to the library folder.
type Library struct {
	Path string `json:"path"`
	// Status is ok, not_found, not_writable or not_set (no importer in this server).
	Status string `json:"status"`
}

// Downloads is the state of the downloads folders.
type Downloads struct {
	Paths []string `json:"paths"`
	// Status is ok, not_found or not_set (importing is off).
	Status string `json:"status"`
}

// ImportInfo is ImportSettings with the state of the library.
type ImportInfo struct {
	ImportSettings
	Library         Library   `json:"library"`
	Downloads       Downloads `json:"downloads"`
	Placeholders    []string  `json:"placeholders"`
	DefaultTemplate string    `json:"defaultTemplate"`
}

// ErrBadImportSettings means a setting has an invalid value.
type ErrBadImportSettings string

func (e ErrBadImportSettings) Error() string { return string(e) }

// ImportSettings reads the importer settings; missing ones have their defaults.
func (s *Service) ImportSettings(ctx context.Context) (ImportSettings, error) {
	var out ImportSettings
	var err error
	if out.ModeTorrent, err = s.settings.Get(ctx, SettingImportModeTorrent, importer.ModeCopy); err != nil {
		return out, err
	}
	if out.ModeUsenet, err = s.settings.Get(ctx, SettingImportModeUsenet, importer.ModeMove); err != nil {
		return out, err
	}
	if out.Template, err = s.settings.Get(ctx, SettingImportTemplate, importer.DefaultTemplate); err != nil {
		return out, err
	}
	rm, err := s.settings.Get(ctx, SettingImportRemoveFromClient, "0")
	if err != nil {
		return out, err
	}
	out.RemoveFromClient = rm == "1"
	if out.Cover, err = s.settings.Get(ctx, SettingImportCover, importer.CoverFolder); err != nil {
		return out, err
	}
	if !importer.ValidCoverMode(out.Cover) {
		out.Cover = importer.CoverFolder
	}
	if !importer.ValidMode(out.ModeTorrent) {
		out.ModeTorrent = importer.ModeCopy
	}
	if !importer.ValidMode(out.ModeUsenet) {
		out.ModeUsenet = importer.ModeMove
	}
	if _, err := importer.ParseTemplate(out.Template); err != nil {
		out.Template = importer.DefaultTemplate
	}
	return out, nil
}

// ImportInput changes the importer settings; nil fields stay as they are.
type ImportInput struct {
	ModeTorrent      *string `json:"modeTorrent"`
	ModeUsenet       *string `json:"modeUsenet"`
	Template         *string `json:"template"`
	RemoveFromClient *bool   `json:"removeFromClient"`
	Cover            *string `json:"cover"`
}

// SetImportSettings validates and stores the importer settings.
func (s *Service) SetImportSettings(ctx context.Context, in ImportInput) (ImportInfo, error) {
	for _, m := range []*string{in.ModeTorrent, in.ModeUsenet} {
		if m != nil && !importer.ValidMode(*m) {
			return ImportInfo{}, ErrBadImportSettings("mode must be move, copy or hardlink")
		}
	}
	if in.Cover != nil && !importer.ValidCoverMode(*in.Cover) {
		return ImportInfo{}, ErrBadImportSettings("cover must be folder, embedded or both")
	}
	if in.Template != nil {
		if _, err := importer.ParseTemplate(*in.Template); err != nil {
			return ImportInfo{}, ErrBadImportSettings(err.Error())
		}
	}
	store := func(key, value string) error { return s.settings.Set(ctx, key, value) }
	var err error
	if in.ModeTorrent != nil {
		err = errors.Join(err, store(SettingImportModeTorrent, *in.ModeTorrent))
	}
	if in.ModeUsenet != nil {
		err = errors.Join(err, store(SettingImportModeUsenet, *in.ModeUsenet))
	}
	if in.Template != nil {
		t, _ := importer.ParseTemplate(*in.Template)
		err = errors.Join(err, store(SettingImportTemplate, t.String()))
	}
	if in.Cover != nil {
		err = errors.Join(err, store(SettingImportCover, *in.Cover))
	}
	if in.RemoveFromClient != nil {
		v := "0"
		if *in.RemoveFromClient {
			v = "1"
		}
		err = errors.Join(err, store(SettingImportRemoveFromClient, v))
	}
	if err != nil {
		return ImportInfo{}, err
	}
	s.Kick()
	return s.ImportInfo(ctx)
}

// ImportInfo returns the settings and whether the library can be written to.
func (s *Service) ImportInfo(ctx context.Context) (ImportInfo, error) {
	cfg, err := s.ImportSettings(ctx)
	if err != nil {
		return ImportInfo{}, err
	}
	return ImportInfo{ImportSettings: cfg, Library: s.LibraryStatus(), Downloads: s.DownloadsStatus(), Placeholders: importer.Placeholders, DefaultTemplate: importer.DefaultTemplate}, nil
}

// LibraryStatus checks the library folder.
func (s *Service) LibraryStatus() Library {
	l := Library{Path: s.libraryDir, Status: "ok"}
	switch s.libraryDir {
	case "":
		l.Status = "not_set"
	default:
		switch err := importer.CheckWritable(s.libraryDir); {
		case errors.Is(err, importer.ErrNoLibrary):
			l.Status = "not_found"
		case err != nil:
			l.Status = "not_writable"
		}
	}
	return l
}

// DownloadsStatus checks the downloads folders.
func (s *Service) DownloadsStatus() Downloads {
	d := Downloads{Paths: s.downloadsDirs, Status: "ok"}
	if len(d.Paths) == 0 {
		d.Paths, d.Status = []string{}, "not_set"
		return d
	}
	for _, p := range d.Paths {
		if fi, err := os.Stat(p); err != nil || !fi.IsDir() {
			d.Status = "not_found"
		}
	}
	return d
}

// Preview is a template applied to two example albums.
type Preview struct {
	OK bool `json:"ok"`
	// Error says what is wrong with the template.
	Error string `json:"error,omitempty"`
	// Single and Multi are paths for an album of one disc and one of two discs.
	Single string `json:"single,omitempty"`
	Multi  string `json:"multi,omitempty"`
}

// PreviewTemplate renders a template for example data. It does not store anything.
func PreviewTemplate(tpl string) Preview {
	t, err := importer.ParseTemplate(tpl)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d := importer.Data{AlbumArtist: "Radiohead", Artist: "Radiohead", Album: "OK Computer", Year: 1997, Title: "Paranoid Android", Track: 2, Disc: 1, Discs: 1, Ext: "flac"}
	single, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d.Album, d.Discs, d.Disc, d.Track, d.Title, d.Year = "OK Computer OKNOTOK", 2, 2, 3, "The Tourist", 2017
	multi, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	return Preview{OK: true, Single: single, Multi: multi}
}
