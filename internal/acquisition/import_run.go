package acquisition

// The steps of importing one download, see runImport.

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// runImport does the work for one download. Every step either hands its result
// to the next one or returns the outcome the import ends with.
func (s *Service) runImport(ctx context.Context, j importJob) importOutcome {
	setup, stop := s.prepareImport(ctx, j)
	if stop != nil {
		return *stop
	}
	src, stop := s.readImportSource(ctx, j, setup)
	if stop != nil {
		return *stop
	}
	match, rep, stop := s.matchImport(ctx, j, src.Files)
	if stop != nil {
		return *stop
	}
	plan, stop := s.planImport(ctx, j, setup.tpl, src.Files, match, rep)
	if stop != nil {
		return *stop
	}
	written, stop := s.writeImport(ctx, j, setup, plan, rep)
	if stop != nil {
		return *stop
	}
	return s.finishImport(ctx, j, setup, src.Cover, plan, written)
}

// importSetup is what is known about an import before its files are looked at.
type importSetup struct {
	cfg    ImportSettings
	tpl    *importer.Template
	policy importer.TagPolicy
	mode   string
	// local is the download as Fjolka sees it, mappedRoot the local folder of
	// the client's path mapping ("" without one). Both are checked to lie in a
	// downloads folder.
	local, mappedRoot string
}

// prepareImport makes sure the library can be written, reads the settings and
// finds the download.
func (s *Service) prepareImport(ctx context.Context, j importJob) (importSetup, *importOutcome) {
	var none importSetup
	if err := importer.CheckWritable(s.libraryDir); err != nil {
		code := ErrLibraryNotWritable
		if errors.Is(err, importer.ErrNoLibrary) {
			code = ErrLibraryMissing
		}
		return none, retryOutcome(retryLibrary, code)
	}
	cfg, err := s.ImportSettings(ctx)
	if err != nil {
		return none, retryOutcome(retryLibrary, "settings")
	}
	tpl, err := importer.ParseTemplate(cfg.Template)
	if err != nil {
		return none, stopBlocked(Reason{Code: ReasonBadTemplate, Detail: err.Error()})
	}
	tpl = tpl.With(cfg.Replacements)
	policy := s.policyFor(cfg)
	mode := s.modeFor(cfg, j.Protocol)
	local, mappedRoot := s.localSource(ctx, j)
	if j.ClientPath != "" {
		safe, err := within(s.downloadsDirs, local)
		if err != nil {
			return none, stopBlocked(Reason{Code: ReasonOutsideDownloads, Detail: strings.Join(s.downloadsDirs, ", ")})
		}
		local = safe
		if mappedRoot != "" {
			if mr, err := within(s.downloadsDirs, mappedRoot); err == nil {
				mappedRoot = mr
			}
		}
	}
	return importSetup{cfg: cfg, tpl: tpl, policy: policy, mode: mode, local: local, mappedRoot: mappedRoot}, nil
}

// readImportSource reads the files of the download. When they are gone because
// an earlier run moved them already, that run is finished here.
func (s *Service) readImportSource(ctx context.Context, j importJob, setup importSetup) (importer.Source, *importOutcome) {
	var src importer.Source
	var err error
	if j.ClientPath == "" {
		err = importer.ErrNotFound
	} else {
		src, err = s.readSource(j, setup.local)
	}
	if err != nil {
		// A repeated run after a crash: the files were moved already.
		if files := s.placedFiles(j); len(files) > 0 {
			sum := &ImportSummary{Files: len(files), Placed: j.Placed}
			s.finishAlbum(ctx, j.ID, j.ImportDir, files, setup.cfg, "", sum)
			return src, &importOutcome{done: true, albumDir: j.ImportDir, mode: setup.mode, summary: sum}
		}
		return src, stopBlocked(Reason{Code: ReasonSourceMissing, Detail: setup.local})
	}
	if len(src.Files) == 0 && len(src.Unreadable) == 0 {
		return src, stopBlocked(Reason{Code: ReasonNoAudio, N: src.Ignored})
	}
	if len(src.Unreadable) > 0 {
		return src, stopBlocked(Reason{Code: ReasonUnreadable, Detail: strings.Join(src.Unreadable[:min(len(src.Unreadable), 3)], ", "), N: len(src.Unreadable)})
	}
	return src, nil
}

// matchImport finds the release the files are and judges whether it fits well
// enough. The report lists the releases compared; later steps add their
// reasons to it.
func (s *Service) matchImport(ctx context.Context, j importJob, files []importer.File) (importer.Match, *ImportReport, *importOutcome) {
	var none importer.Match
	rep := &ImportReport{Files: len(files)}
	if !s.online || s.mb == nil {
		return none, nil, rep.stop(Reason{Code: ReasonOffline})
	}

	mctx, cancel := context.WithTimeout(ctx, lookupTimeout)
	matches, err := s.findMatches(mctx, j, files)
	cancel()
	switch {
	case errors.Is(err, errNoRelease):
		return none, nil, rep.stop(Reason{Code: ReasonNoRelease})
	case errors.Is(err, errWrongGroup):
		return none, nil, rep.stop(Reason{Code: ReasonWrongRelease})
	case errors.Is(err, errDatabase):
		return none, nil, retryOutcome(retryLibrary, "database")
	case err != nil:
		return none, nil, retryOutcome(retryMusicBrainz, ErrMusicBrainzDown)
	}
	best := matches[0]
	for i, m := range matches {
		rep.Candidates = append(rep.Candidates, candidateOf(m, files, i == 0))
	}
	if fits, reasons := judgeMatch(best, j.Forced != ""); !fits {
		return none, nil, rep.stop(reasons...)
	}
	return best, rep, nil
}

// judgeMatch says whether a match can be imported, and if not why it needs a
// decision. A release chosen by an admin only needs a file that fits one of its
// tracks.
func judgeMatch(best importer.Match, forced bool) (fits bool, why []Reason) {
	if forced {
		if len(best.Pairs) == 0 {
			return false, []Reason{{Code: ReasonLowConfidence, N: 0}}
		}
		return true, nil
	}
	if best.Auto() {
		return true, nil
	}
	var out []Reason
	if len(best.Missing) > 0 {
		out = append(out, Reason{Code: ReasonMissingTracks, N: len(best.Missing)})
	}
	if len(best.Extra) > 0 {
		out = append(out, Reason{Code: ReasonExtraFiles, N: len(best.Extra)})
	}
	if best.DiscMismatch {
		out = append(out, Reason{Code: ReasonDiscMismatch})
	}
	if best.Confidence < importer.Confident {
		out = append(out, Reason{Code: ReasonLowConfidence, N: int(best.Confidence*100 + 0.5)})
	}
	return false, out
}

// plannedFile is a downloaded file, the track it is and where it goes.
type plannedFile struct {
	file importer.File
	trk  importer.Track
	dst  string
}

// importPlan is what an import is going to write.
type importPlan struct {
	rel   *musicbrainz.Release
	files []plannedFile
	// dsts are the destinations of files, in the same order.
	dsts     []string
	albumDir string
	// mine are the files an earlier, interrupted run of this import wrote.
	mine map[string]bool
	// up is what an upgrade replaces, nil for an ordinary import.
	up *upgradePlan
}

// planImport names the files and checks that nothing is in their way.
func (s *Service) planImport(ctx context.Context, j importJob, tpl *importer.Template, files []importer.File, best importer.Match, rep *ImportReport) (importPlan, *importOutcome) {
	var none importPlan
	plan, reason := s.planNames(tpl, files, best)
	if reason != nil {
		return none, rep.stop(*reason)
	}
	// An interrupted import of this very download may replace the files it wrote itself.
	resume := j.ImportDir != "" && j.ImportDir == plan.albumDir
	if resume {
		for _, f := range s.placedFiles(j) {
			plan.mine[f] = true
		}
	}
	if j.Upgrade {
		up, rsn, err := s.planUpgrade(ctx, j, plan.rel, files, len(best.Pairs), resume)
		if err != nil {
			return none, retryOutcome(retryLibrary, "database")
		}
		if rsn != nil {
			return none, rep.stop(*rsn)
		}
		plan.up = up
	}
	if !resume && plan.up == nil {
		if in, err := s.inLibrary(ctx, j.MBID, plan.rel); err != nil {
			return none, retryOutcome(retryLibrary, "database")
		} else if in {
			return none, rep.stop(Reason{Code: ReasonInLibrary})
		}
		if importer.HasAudio(plan.albumDir) {
			return none, rep.stop(Reason{Code: ReasonInLibrary})
		}
	}
	for _, d := range plan.dsts {
		if plan.mine[d] || plan.up.owns(d) {
			continue
		}
		if _, err := os.Lstat(d); err == nil {
			return none, rep.stop(Reason{Code: ReasonTargetExists, Detail: strings.TrimPrefix(d, s.libraryDir+string(filepath.Separator))})
		}
	}
	return plan, nil
}

// planNames gives every matched file its path by the template, or says why the
// template can't be used. It touches nothing.
func (s *Service) planNames(tpl *importer.Template, files []importer.File, best importer.Match) (importPlan, *Reason) {
	plan := importPlan{rel: best.Release, mine: map[string]bool{}}
	seen := map[string]bool{}
	for _, p := range best.Pairs {
		f, t := files[p.File], best.Tracks[p.Track]
		data := importer.TrackData(plan.rel, t, f.Ext)
		data.BitDepth, data.SampleRate = f.BitDepth, f.SampleRate
		pl, err := importer.PlanRename(tpl, s.libraryDir, f.Path, data)
		if err != nil {
			return importPlan{}, &Reason{Code: ReasonBadTemplate, Detail: err.Error()}
		}
		rp, dst := pl.Rel, pl.To
		key := strings.ToLower(dst) // a case-insensitive file system would merge them
		if seen[key] {
			return importPlan{}, &Reason{Code: ReasonTemplateConflict, Detail: rp}
		}
		seen[key] = true
		plan.files = append(plan.files, plannedFile{f, t, dst})
		plan.dsts = append(plan.dsts, dst)
	}
	plan.albumDir = commonDir(plan.dsts)
	// The album gets a folder of its own, never the library folder itself.
	if plan.albumDir == "" || plan.albumDir == s.libraryDir || !importer.Under(s.libraryDir, plan.albumDir) {
		return importPlan{}, &Reason{Code: ReasonBadTemplate, Detail: "the files would land in the library folder itself, the template needs a folder for the album (die Vorlage braucht einen Ordner pro Album)"}
	}
	return plan, nil
}

// writtenImport is what writing the files of a plan left behind.
type writtenImport struct {
	sum *ImportSummary
	// backup holds the old files an upgrade replaces, nil for an ordinary import.
	backup *backup
}

// writeImport records the plan and places the tagged files in the library. A
// failed upgrade puts the library back as it was.
func (s *Service) writeImport(ctx context.Context, j importJob, setup importSetup, plan importPlan, rep *ImportReport) (writtenImport, *importOutcome) {
	var none writtenImport
	items, tagsCleaned := importItems(plan, setup.policy, setup.mode)
	sum := &ImportSummary{Files: len(plan.files), TagsCleaned: tagsCleaned}
	// What this import is about to write is recorded first, so a repeated run
	// may replace exactly these files and nothing else.
	sum.Placed = make([]string, len(plan.files))
	for i, p := range plan.files {
		sum.Placed[i] = filepath.ToSlash(strings.TrimPrefix(p.dst, s.libraryDir+string(filepath.Separator)))
	}
	pre, _ := json.Marshal(sum)
	if err := s.savePlan(ctx, j.ID, plan.albumDir, pre); err != nil {
		return none, retryOutcome(retryLibrary, "database")
	}
	var bk *backup
	if plan.up != nil {
		bk = newBackup(s.libraryDir, j.ID)
		if err := bk.moveAll(plan.up.collisions(plan.dsts, plan.mine)); err != nil {
			bk.restore()
			return none, rep.stop(Reason{Code: ReasonWriteFailed, Detail: scrubLibrary(err.Error(), s.libraryDir)})
		}
	}
	created := missing(plan.dsts)
	if _, err := importer.Place(j.ID, items); err != nil {
		code := ReasonWriteFailed
		detail := err.Error()
		if errors.Is(err, os.ErrExist) {
			code = ReasonTargetExists
		}
		if bk != nil {
			// Put the library back as it was: files this run created go, the old ones return.
			for _, d := range created {
				_ = os.Remove(d)
			}
			bk.restore()
		}
		return none, rep.stop(Reason{Code: code, Detail: scrubLibrary(detail, s.libraryDir)})
	}
	return writtenImport{sum: sum, backup: bk}, nil
}

// importItems are the files to place with their new tags. It also counts the
// files that had tags removed or stored them twice.
func importItems(plan importPlan, policy importer.TagPolicy, mode string) (items []importer.Item, tagsCleaned int) {
	items = make([]importer.Item, len(plan.files))
	for i, p := range plan.files {
		change := importer.BuildTags(p.file.Tags, plan.rel, p.trk, policy)
		report, err := importer.InspectTags(p.file.Path)
		clean := err == nil && report.Clean()
		if len(change.Removed) > 0 || !clean {
			tagsCleaned++
		}
		it := importer.Item{Src: p.file.Path, Dst: p.dst, Tags: change.Result}
		if mode == importer.ModeHardlink && clean && importer.SameTags(p.file.Tags, change) {
			it.Tags, it.Link = nil, true
		}
		it.Replace = plan.mine[p.dst]
		items[i] = it
	}
	return items, tagsCleaned
}

// finishImport does what is left once the files are in place: lyrics, the
// album in the library and, for a move, the source.
func (s *Service) finishImport(ctx context.Context, j importJob, setup importSetup, downloadCover string, plan importPlan, written writtenImport) importOutcome {
	lyricsSaved, notCopied := s.placeLyrics(j.ID, plan.files)
	placed := slices.Clone(plan.dsts)
	if plan.up != nil {
		s.finishUpgrade(ctx, j.ID, plan.up, written.backup, plan.dsts, plan.albumDir, placed, setup.cfg, downloadCover, written.sum)
	} else {
		s.finishAlbum(ctx, j.ID, plan.albumDir, placed, setup.cfg, downloadCover, written.sum)
	}
	if setup.mode == importer.ModeMove && lyricsSaved { // embedded lyrics that couldn't be saved stay in the source
		used := slices.DeleteFunc(movedFiles(j, plan.files, downloadCover), func(f string) bool { return notCopied[f] })
		s.removeSource(ctx, setup.local, setup.mappedRoot, used)
	}
	return importOutcome{done: true, albumDir: plan.albumDir, mode: setup.mode, summary: written.sum}
}

// placeLyrics puts the lyrics of the download next to the placed files. It
// reports false when lyrics embedded in a file couldn't be saved, and the
// lyrics files of the download that couldn't be copied.
func (s *Service) placeLyrics(id int64, files []plannedFile) (embeddedSaved bool, notCopied map[string]bool) {
	embeddedSaved, notCopied = true, map[string]bool{}
	for _, p := range files {
		if p.file.Lyrics != "" {
			if err := importer.CopyLyrics(p.file.Lyrics, p.dst, id); err != nil {
				s.log.Warn("could not copy the lyrics of the download", "file", filepath.Base(p.dst), "err", err)
				notCopied[p.file.Lyrics] = true
			}
		}
		// Lyrics in the tags are removed from the file: they go to a .lrc file first.
		if _, err := importer.ExtractLyrics(p.file.Tags, p.dst, id); err != nil {
			s.log.Warn("could not save the embedded lyrics as a file", "file", filepath.Base(p.dst), "err", err)
			embeddedSaved = false
		}
	}
	return embeddedSaved, notCopied
}

// movedFiles are the files of the download a move took over.
func movedFiles(j importJob, files []plannedFile, downloadCover string) []string {
	var used []string
	for _, p := range files {
		used = append(used, p.file.Path)
		// Of leftover items only the audio is removed; the rest goes to the trash.
		if p.file.Lyrics != "" && j.Files == nil {
			used = append(used, p.file.Lyrics)
		}
	}
	if downloadCover != "" && j.Files == nil {
		used = append(used, downloadCover)
	}
	return used
}

// stopBlocked ends an import that needs a decision before anything was compared.
func stopBlocked(rs ...Reason) *importOutcome { return (&ImportReport{}).stop(rs...) }

// stop ends an import that needs a decision: the reasons go into the report.
func (r *ImportReport) stop(rs ...Reason) *importOutcome {
	r.Reasons = append(r.Reasons, rs...)
	return &importOutcome{blocked: r}
}

// retryOutcome ends an import that is tried again later.
func retryOutcome(after time.Duration, code string) *importOutcome {
	return &importOutcome{retryAfter: after, errCode: code}
}
