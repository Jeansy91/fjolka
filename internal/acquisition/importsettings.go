package acquisition

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"

	"github.com/jeansy91/fjolka/internal/importer"
)

// Setting keys of the importer, see ImportSettings.
const (
	SettingImportModeTorrent      = "import.mode_torrent"
	SettingImportModeUsenet       = "import.mode_usenet"
	SettingImportTemplate         = "import.template"
	SettingImportRemoveFromClient = "import.remove_from_client"
	SettingImportClearHistory     = "import.clear_history"
	SettingImportCover            = "import.cover"
	SettingImportDeleteIncomplete = "import.delete_incomplete"
	SettingImportTagRemove        = "import.tag_remove"         // JSON array of tag names
	SettingImportTagRemoveUnknown = "import.tag_remove_unknown" // "1" or "0"
	SettingImportReplacements     = "import.replacements"       // JSON, see importer.Replacements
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
	// ClearHistory permanently deletes the entry of an imported Usenet download
	// from SABnzbd's history. It does not depend on RemoveFromClient.
	ClearHistory bool `json:"clearHistory"`
	// DeleteIncomplete deletes a download the job chose that clearly lacks
	// songs of the album, instead of keeping it for a decision.
	DeleteIncomplete bool `json:"deleteIncomplete"`
	// Cover is where the cover goes: folder (cover.jpg), embedded (in every
	// file) or both.
	Cover string `json:"cover"`
	// TagRemove lists the tags that are removed from imported files (and by
	// the library cleanup), case-insensitive, "*" at the end matches a start.
	TagRemove []string `json:"tagRemove"`
	// TagRemoveUnknown also removes every tag that isn't known to be wanted.
	TagRemoveUnknown bool `json:"tagRemoveUnknown"`
	// Replacements are the characters replaced in file names.
	Replacements importer.Replacements `json:"replacements"`
}

// TagPolicy is the tag policy these settings make.
func (c ImportSettings) TagPolicy() importer.TagPolicy {
	return importer.TagPolicy{Remove: c.TagRemove, Keep: importer.DefaultKeep(), RemoveUnknown: c.TagRemoveUnknown}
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
	// Defaults of the lists, for "reset to defaults".
	DefaultTagRemove    []string              `json:"defaultTagRemove"`
	DefaultReplacements importer.Replacements `json:"defaultReplacements"`
	// ProtectedTags are never removed.
	ProtectedTags []string `json:"protectedTags"`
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
	clearHistory, err := s.settings.Get(ctx, SettingImportClearHistory, "0")
	if err != nil {
		return out, err
	}
	out.ClearHistory = clearHistory == "1"
	incomplete, err := s.settings.Get(ctx, SettingImportDeleteIncomplete, "1")
	if err != nil {
		return out, err
	}
	out.DeleteIncomplete = incomplete == "1"
	if out.Cover, err = s.settings.Get(ctx, SettingImportCover, importer.CoverEmbedded); err != nil {
		return out, err
	}
	if !importer.ValidCoverMode(out.Cover) {
		out.Cover = importer.CoverEmbedded
	}
	if err := s.readLists(ctx, &out); err != nil {
		return out, err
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

// readLists loads the removal list and the replacement table; a stored value
// that no longer validates is replaced by the default.
func (s *Service) readLists(ctx context.Context, out *ImportSettings) error {
	out.TagRemove = importer.DefaultRemove()
	raw, err := s.settings.Get(ctx, SettingImportTagRemove, "")
	if err != nil {
		return err
	}
	var list []string
	if raw != "" && json.Unmarshal([]byte(raw), &list) == nil && checkRemoveList(list) == nil {
		out.TagRemove = list
	}
	unk, err := s.settings.Get(ctx, SettingImportTagRemoveUnknown, "1")
	if err != nil {
		return err
	}
	out.TagRemoveUnknown = unk != "0"
	out.Replacements = importer.DefaultReplacements()
	raw, err = s.settings.Get(ctx, SettingImportReplacements, "")
	if err != nil {
		return err
	}
	var r importer.Replacements
	if raw != "" && json.Unmarshal([]byte(raw), &r) == nil && r.Validate() == nil {
		if r.Table == nil {
			r.Table = []importer.Replacement{}
		}
		out.Replacements = r
	}
	return nil
}

// maxRemoveEntries bounds the removal list.
const maxRemoveEntries = 500

func checkRemoveList(list []string) error {
	if len(list) > maxRemoveEntries {
		return ErrBadImportSettings("the tag list is too long")
	}
	for _, e := range list {
		if why := importer.ValidRemoveEntry(e); why != "" {
			return ErrBadImportSettings(fmt.Sprintf("tag %q: %s", e, why))
		}
	}
	return nil
}

// cleanRemoveList trims entries, drops empty lines and repeats (ignoring case).
func cleanRemoveList(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, e := range in {
		e = strings.TrimSpace(e)
		if e == "" || seen[strings.ToUpper(e)] {
			continue
		}
		seen[strings.ToUpper(e)] = true
		out = append(out, e)
	}
	return out
}

// ImportInput changes the importer settings; nil fields stay as they are.
type ImportInput struct {
	ModeTorrent      *string                `json:"modeTorrent"`
	ModeUsenet       *string                `json:"modeUsenet"`
	Template         *string                `json:"template"`
	RemoveFromClient *bool                  `json:"removeFromClient"`
	ClearHistory     *bool                  `json:"clearHistory"`
	DeleteIncomplete *bool                  `json:"deleteIncomplete"`
	Cover            *string                `json:"cover"`
	TagRemove        *[]string              `json:"tagRemove"`
	TagRemoveUnknown *bool                  `json:"tagRemoveUnknown"`
	Replacements     *importer.Replacements `json:"replacements"`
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
	if in.TagRemove != nil {
		clean := cleanRemoveList(*in.TagRemove)
		if err := checkRemoveList(clean); err != nil {
			return ImportInfo{}, err
		}
		in.TagRemove = &clean
	}
	if in.Replacements != nil {
		if err := in.Replacements.Validate(); err != nil {
			return ImportInfo{}, ErrBadImportSettings(err.Error())
		}
	}
	store := func(key, value string) error { return s.settings.Set(ctx, key, value) }
	var err error
	// Switched on again, the rule also applies to the imports waiting now.
	switchedOn := false
	if in.DeleteIncomplete != nil && *in.DeleteIncomplete {
		old, err := s.settings.Get(ctx, SettingImportDeleteIncomplete, "1")
		if err != nil {
			return ImportInfo{}, err
		}
		switchedOn = old != "1"
	}
	// Switched on, removing from the client applies to earlier imports too.
	purgeImported := false
	for key, v := range map[string]*bool{SettingImportRemoveFromClient: in.RemoveFromClient, SettingImportClearHistory: in.ClearHistory} {
		if v != nil && *v {
			old, err := s.settings.Get(ctx, key, "0")
			if err != nil {
				return ImportInfo{}, err
			}
			purgeImported = purgeImported || old != "1"
		}
	}
	if in.TagRemove != nil {
		b, _ := json.Marshal(*in.TagRemove)
		err = errors.Join(err, store(SettingImportTagRemove, string(b)))
	}
	if in.TagRemoveUnknown != nil {
		v := "0"
		if *in.TagRemoveUnknown {
			v = "1"
		}
		err = errors.Join(err, store(SettingImportTagRemoveUnknown, v))
	}
	if in.Replacements != nil {
		b, _ := json.Marshal(*in.Replacements)
		err = errors.Join(err, store(SettingImportReplacements, string(b)))
	}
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
	if in.ClearHistory != nil {
		v := "0"
		if *in.ClearHistory {
			v = "1"
		}
		err = errors.Join(err, store(SettingImportClearHistory, v))
	}
	if in.DeleteIncomplete != nil {
		v := "0"
		if *in.DeleteIncomplete {
			v = "1"
		}
		err = errors.Join(err, store(SettingImportDeleteIncomplete, v))
	}
	if err != nil {
		return ImportInfo{}, err
	}
	if switchedOn {
		if err := s.requeueIncomplete(ctx); err != nil {
			return ImportInfo{}, err
		}
	}
	if purgeImported {
		if err := s.markImportedForPurge(ctx); err != nil {
			return ImportInfo{}, err
		}
	}
	s.Kick()
	return s.ImportInfo(ctx)
}

// markImportedForPurge notes the imported Usenet downloads to be removed from
// their clients (purgePending): earlier ones may only have been archived. Like
// migration 0056.
func (s *Service) markImportedForPurge(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE downloads SET purge_pending = true
		 WHERE status = 'imported' AND protocol = 'usenet' AND client_id IS NOT NULL AND client_ref <> ''`)
	return err
}

// ImportInfo returns the settings and whether the library can be written to.
func (s *Service) ImportInfo(ctx context.Context) (ImportInfo, error) {
	cfg, err := s.ImportSettings(ctx)
	if err != nil {
		return ImportInfo{}, err
	}
	return ImportInfo{ImportSettings: cfg, Library: s.LibraryStatus(), Downloads: s.DownloadsStatus(), Placeholders: importer.Placeholders, DefaultTemplate: importer.DefaultTemplate,
		DefaultTagRemove: importer.DefaultRemove(), DefaultReplacements: importer.DefaultReplacements(), ProtectedTags: importer.Protected}, nil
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

// Preview is a template applied to example albums.
type Preview struct {
	OK bool `json:"ok"`
	// Error says what is wrong with the template.
	Error string `json:"error,omitempty"`
	// Single, Multi and Many are paths for an album of one disc, of two discs
	// and of twelve; Special has characters that file names can't hold.
	Single  string `json:"single,omitempty"`
	Multi   string `json:"multi,omitempty"`
	Many    string `json:"many,omitempty"`
	Special string `json:"special,omitempty"`
	// Reissue is an album that came out again years after the first release.
	Reissue string `json:"reissue,omitempty"`
}

// PreviewTemplate renders a template for example data with the given
// replacement table (nil: the default). It does not store anything.
func PreviewTemplate(tpl string, repl *importer.Replacements) Preview {
	t, err := importer.ParseTemplate(tpl)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	if repl != nil {
		if err := repl.Validate(); err != nil {
			return Preview{Error: err.Error()}
		}
		t = t.With(*repl)
	}
	d := importer.Data{AlbumArtist: "Radiohead", AlbumArtistCurrent: "Radiohead", Artist: "Radiohead", Album: "OK Computer", Year: 1997, OriginalYear: 1997, BitDepth: 16, SampleRate: 44100, Title: "Paranoid Android", Track: 2, Disc: 1, Discs: 1, Ext: "flac"}
	single, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d.Year = 2016
	reissue, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d.Album, d.Discs, d.Disc, d.Track, d.Title, d.Year, d.OriginalYear = "OK Computer OKNOTOK", 2, 2, 3, "The Tourist", 2017, 2017
	multi, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d.Album, d.Discs, d.Disc, d.Track, d.Title, d.Year = "Complete Works", 12, 2, 3, "Allegro", 2010
	d.OriginalYear = 2010
	many, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	d = importer.Data{AlbumArtist: "AC/DC", AlbumArtistCurrent: "AC/DC", Artist: "AC/DC", Album: "Who Made Who", Year: 1986, OriginalYear: 1986, BitDepth: 16, SampleRate: 44100, Title: `Who Made Who? <live> "88" | a\b: 50*50 ∕ x`, Track: 7, Disc: 1, Discs: 1, Ext: "flac"}
	special, err := t.Render(d)
	if err != nil {
		return Preview{Error: err.Error()}
	}
	return Preview{OK: true, Single: single, Multi: multi, Many: many, Special: special, Reissue: reissue}
}
