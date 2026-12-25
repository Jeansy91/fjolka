// Duplicates: rename items whose name is taken by another file, or whose
// target folder holds the same title in another format. They are not renamed;
// an admin keeps one of the two files.
package cleanup

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path"
	"path/filepath"
	"strings"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/importer"
	"github.com/jeansy91/fjolka/internal/release"
)

// Kinds of duplicate, in detail.conflict of a rename item.
const (
	conflictExists = "exists"       // another file has the target's name
	conflictFormat = "other_format" // the target folder has the title in another format
)

// Which file of a duplicate to keep.
const (
	KeepSource      = "source"      // the file the item would rename
	KeepTarget      = "target"      // the file at the target
	KeepRecommended = "recommended" // for each item the one that suggest picks
)

// Why a run leaves a duplicate open.
const (
	openDifferentLength = "different_length" // the two files differ in length
	openUnreadable      = "unreadable"       // the files can't be compared
)

// lengthTolerance is how far the lengths of two recordings of one title may
// lie apart before they are taken for different recordings.
const lengthTolerance = 3000

var errOtherFormat = errors.New(conflictFormat)

// isDuplicate is the SQL condition for a rename item that is a duplicate.
const isDuplicate = `(category = 'rename' AND coalesce(detail->>'conflict', '') <> '')`

// Side describes one of the two files of a duplicate.
type Side struct {
	Path string `json:"path"`
	// TrackID is 0 when the library has no track for the file.
	TrackID    int64  `json:"trackId"`
	Album      string `json:"album"`
	Format     string `json:"format"`
	Codec      string `json:"codec"`
	Bitrate    int    `json:"bitrate"`
	SampleRate int    `json:"sampleRate"`
	BitDepth   int    `json:"bitDepth"`
	DurationMS int    `json:"durationMs"`
	Size       int64  `json:"size"`
	Lossless   bool   `json:"lossless"`
}

// Duplicate is what is needed to compare the two files of an item.
type Duplicate struct {
	Kind          string `json:"kind"`
	Source        Side   `json:"source"`
	Target        Side   `json:"target"`
	LengthDiffers bool   `json:"lengthDiffers"`
	// Suggest is the file recommended to keep: source or target.
	Suggest string `json:"suggest"`
}

// otherFormat is an audio file in the folder of to that has its name but
// another extension, "" if none. The folder of cur doesn't count: what lies
// together there was not mixed by a rename.
func (s *Service) otherFormat(cur, to string) string {
	dir := filepath.Dir(to)
	if s.sameFile(filepath.Dir(cur), dir) {
		return ""
	}
	names, _ := s.names(dir)
	stem, ext := stemOf(filepath.Base(to)), filepath.Ext(to)
	for _, n := range names {
		if importer.IsAudio(n) && !strings.HasPrefix(n, ".") && strings.EqualFold(stemOf(n), stem) && !strings.EqualFold(filepath.Ext(n), ext) {
			return filepath.Join(dir, n)
		}
	}
	return ""
}

// counterpart is the file that stands in the way of renaming cur to to, and
// the kind of duplicate that makes; "" when nothing does.
func (s *Service) counterpart(cur, to string) (string, string) {
	to = filepath.Join(s.realPath(filepath.Dir(to)), filepath.Base(to))
	if _, err := s.disk.Lstat(to); err == nil && !s.sameEntry(cur, to) {
		return s.realPath(to), conflictExists
	}
	if other := s.otherFormat(cur, to); other != "" {
		return other, conflictFormat
	}
	return "", ""
}

// side reads one file from the database, or from the file itself when the
// library has no track for it.
func (s *Service) side(ctx context.Context, p string) (Side, error) {
	fi, err := s.regularFile(p)
	if err != nil {
		return Side{}, err
	}
	d := Side{Path: s.relOf(p), Format: strings.TrimPrefix(strings.ToLower(filepath.Ext(p)), "."), Size: fi.Size()}
	err = s.pool.QueryRow(ctx, `
		SELECT t.id, al.title, t.format, coalesce(t.codec, ''), coalesce(t.bitrate, 0), coalesce(t.sample_rate, 0), coalesce(t.bit_depth, 0),
		       t.duration_ms, t.size, t.lossless
		  FROM tracks t JOIN albums al ON al.id = t.album_id WHERE t.path = $1`, p).
		Scan(&d.TrackID, &d.Album, &d.Format, &d.Codec, &d.Bitrate, &d.SampleRate, &d.BitDepth, &d.DurationMS, &d.Size, &d.Lossless)
	if err == nil {
		return d, nil
	}
	if props, err := taglib.ReadProperties(p); err == nil {
		d.DurationMS, d.Bitrate, d.SampleRate = int(props.Length.Milliseconds()), int(props.BitRate), int(props.SampleRate)
	}
	switch d.Format {
	case "flac", "wv", "ape", "dsf", "wav", "aif", "aiff":
		d.Lossless = true
	}
	return d, nil
}

// suggest picks the file of better quality: lossless before lossy, then the
// quality order of the releases, then the bit rate (lossless: bit depth and
// sample rate). Equals keep the file that is at the target already, also when
// one of them is much larger at nearly the same length: that is what embedded
// covers and the like do, not the sound.
func suggest(source, target Side) string {
	pick := func(better bool) string {
		if better {
			return KeepSource
		}
		return KeepTarget
	}
	if source.Lossless != target.Lossless {
		return pick(source.Lossless)
	}
	if source.Lossless {
		if source.BitDepth != target.BitDepth {
			return pick(source.BitDepth > target.BitDepth)
		}
		return pick(source.SampleRate > target.SampleRate)
	}
	of := func(d Side) string {
		return release.FormatOf(path.Ext(d.Path), d.Codec, d.Bitrate, d.BitDepth)
	}
	a, b := of(source), of(target)
	switch {
	case a != "" && b != "" && release.Better(a, b):
		return KeepSource
	case a != "" && b != "" && release.Better(b, a):
		return KeepTarget
	}
	// Averages of one quality wobble by a few kbit/s.
	return pick(source.Bitrate > target.Bitrate+16)
}

// canCompare reports whether enough is known about both files to recommend one.
func canCompare(d *Duplicate) bool { return d.Source.DurationMS > 0 && d.Target.DurationMS > 0 }

// compare describes the duplicate of a rename item; nil when nothing stands in
// the way any more.
func (s *Service) compare(ctx context.Context, trackID int64, detail []byte) (*Duplicate, error) {
	var d struct{ To string }
	if err := json.Unmarshal(detail, &d); err != nil {
		return nil, err
	}
	to, err := s.absOf(d.To)
	if err != nil {
		return nil, err
	}
	var cur string
	if err := s.pool.QueryRow(ctx, `SELECT path FROM tracks WHERE id = $1`, trackID).Scan(&cur); err != nil {
		return nil, err
	}
	cur = s.realPath(filepath.Clean(cur))
	other, kind := s.counterpart(cur, to)
	if other == "" {
		return nil, nil
	}
	a, err := s.side(ctx, cur)
	if err != nil {
		return nil, err
	}
	b, err := s.side(ctx, other)
	if err != nil {
		return nil, err
	}
	diff := a.DurationMS - b.DurationMS
	return &Duplicate{
		Kind: kind, Source: a, Target: b, Suggest: suggest(a, b),
		LengthDiffers: a.DurationMS > 0 && b.DurationMS > 0 && (diff > lengthTolerance || diff < -lengthTolerance),
	}, nil
}

// markConflict records on the items that stayed blocked why, so that they are
// listed with the duplicates.
func (s *Service) markConflict(ctx context.Context, itemID int64, kind string) {
	_, _ = s.pool.Exec(ctx, `UPDATE cleanup_items SET detail = detail || jsonb_build_object('conflict', $2::text) WHERE id = $1`, itemID, kind)
}

// Resolution is what an admin decided about duplicates: the items, all between
// two folders, or all there are. Exactly one of the three is set.
type Resolution struct {
	IDs      []int64
	From, To string // folders below the library, "" for the top
	All      bool   // every open duplicate of the current plan
	Keep     string // KeepSource, KeepTarget or KeepRecommended
	// DifferentLength allows items whose two files differ in length; it needs
	// a confirmation and only applies to items given by ID.
	DifferentLength bool
}

type resolving struct {
	keep string
	// differentLengthToo settles items whose files differ in length.
	differentLengthToo bool
	trashed            int
	differentLength    int
}

func folderOf(rel string) string {
	if d := path.Dir(rel); d != "." {
		return d
	}
	return ""
}

// Resolve keeps one file of each duplicate and moves the other into the trash.
// It runs like Apply and is undone like it.
func (s *Service) Resolve(ctx context.Context, req Resolution) (int64, error) {
	byID, byFolder := len(req.IDs) > 0, req.From != "" || req.To != ""
	selectors := 0
	for _, given := range []bool{byID, byFolder, req.All} {
		if given {
			selectors++
		}
	}
	knownKeep := req.Keep == KeepSource || req.Keep == KeepTarget || req.Keep == KeepRecommended
	if !knownKeep || len(req.IDs) > 20000 || selectors != 1 {
		return 0, ErrBadRequest
	}
	ids := req.IDs
	if ids == nil {
		ids = []int64{}
	}
	rows, err := s.pool.Query(ctx, `
		SELECT id, coalesce(track_id, 0), detail FROM cleanup_items
		 WHERE scan_id = (SELECT max(id) FROM cleanup_scans) AND status IN ('pending', 'failed') AND `+isDuplicate+`
		   AND (cardinality($1::bigint[]) = 0 OR id = ANY($1)) ORDER BY id`, ids)
	if err != nil {
		return 0, err
	}
	var list []pendingItem
	for rows.Next() {
		var it pendingItem
		if err := rows.Scan(&it.id, &it.trackID, &it.detail); err != nil {
			rows.Close()
			return 0, err
		}
		list = append(list, it)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return 0, err
	}
	res := &resolving{keep: req.Keep, differentLengthToo: byID && req.DifferentLength}
	var chosen []int64
	for _, it := range list {
		var d struct{ From, To string }
		if json.Unmarshal(it.detail, &d) != nil || byFolder && (folderOf(d.From) != req.From || folderOf(d.To) != req.To) {
			continue
		}
		// Comparing hundreds of pairs takes long on a network mount: with all,
		// only the run does it.
		if !req.All {
			cmp, err := s.compare(ctx, it.trackID, it.detail)
			if err == nil && cmp != nil && cmp.LengthDiffers && !res.differentLengthToo {
				res.differentLength++
				continue
			}
			if req.Keep == KeepRecommended && (err != nil || cmp == nil || !canCompare(cmp)) {
				continue
			}
		}
		chosen = append(chosen, it.id)
	}
	if len(chosen) == 0 {
		return 0, ErrNothingToDo
	}
	return s.start(ctx, CatRename, chosen, res)
}

// resolve carries out the decision for one item.
func (r *runner) resolve(ctx context.Context, it pendingItem) outcome {
	s := r.s
	var d struct{ To string }
	if json.Unmarshal(it.detail, &d) != nil {
		return failedMsg("bad item")
	}
	cur, err := r.trackPath(ctx, it.trackID)
	if err != nil {
		return skipped("track_gone")
	}
	to, err := s.absOf(d.To)
	if err != nil {
		return failed(err)
	}
	if spelled := s.realPath(cur); spelled != cur {
		if err := s.remapPath(ctx, cur, spelled, it.trackID); err != nil {
			return failed(err)
		}
		cur = spelled
	}
	if _, err := s.regularFile(cur); err != nil {
		return unusable(err)
	}
	other, _ := s.counterpart(cur, to)
	if other == "" {
		return skipped("changed")
	}
	if _, err := s.regularFile(other); err != nil {
		return failed(err)
	}
	// The files are compared now: they may have changed since the request.
	cmp, err := s.compare(ctx, it.trackID, it.detail)
	recommended := r.res.keep == KeepRecommended
	switch {
	case err != nil && recommended && !errors.Is(err, os.ErrNotExist):
		s.log.Warn("library cleanup: could not compare a duplicate", "file", s.relOf(cur), "err", err)
		return skipped(openUnreadable)
	case err != nil:
		return unusable(err)
	case cmp == nil:
		return skipped("changed")
	case recommended && !canCompare(cmp):
		return skipped(openUnreadable)
	case cmp.LengthDiffers && !r.res.differentLengthToo:
		r.res.differentLength++
		return skipped(openDifferentLength)
	}
	keep := r.res.keep
	if recommended {
		keep = cmp.Suggest
	}
	loser, keeper := other, cur
	if keep == KeepTarget {
		loser, keeper = cur, other
	}
	// One file under two names (a hard link) is not a pair to choose from.
	if s.sameFile(loser, keeper) {
		return failedMsg("same_file")
	}
	var mark int64
	if err := s.pool.QueryRow(ctx, `SELECT coalesce(max(id), 0) FROM cleanup_undo WHERE run_id = $1`, r.runID).Scan(&mark); err != nil {
		return failed(err)
	}
	if err := r.discard(ctx, it.id, loser, keeper, true); err != nil {
		r.rollback(context.WithoutCancel(ctx), mark)
		return failed(err)
	}
	r.res.trashed++
	// Scanning the folder settles track counts and albums that are empty now.
	r.coverDirs[filepath.Dir(keeper)] = true
	if keep == KeepTarget {
		return applied()
	}
	if keep == KeepSource {
		// Yet another file in the way stays a duplicate.
		if next, kind := s.counterpart(cur, to); next != "" {
			s.markConflict(context.WithoutCancel(ctx), it.id, kind)
			return failedMsg(kind)
		}
	}
	// The kept file takes the target name, with its own extension.
	to, err = r.alignDirs(ctx, it.id, to)
	if err != nil {
		return failed(err)
	}
	if cur, err = r.trackPath(ctx, it.trackID); err != nil {
		return skipped("track_gone")
	}
	if cur == to {
		return applied()
	}
	if err := r.move(ctx, it, cur, to); err != nil {
		return failed(err)
	}
	delete(r.coverDirs, filepath.Dir(keeper))
	r.coverDirs[filepath.Dir(to)] = true
	return applied()
}

// discard moves the file loser into the trash and gives what people did with
// its track to the file keeper. An intent spans it: until the database has
// followed, a restart brings the file back. With follow, the other files of the
// loser's folder may go to the keeper's (see finishMoves).
func (r *runner) discard(ctx context.Context, itemID int64, loser, keeper string, follow bool) error {
	s := r.s
	trash := filepath.Join(s.root, TrashDir)
	if fi, err := s.disk.Lstat(trash); err == nil && !fi.IsDir() {
		return errors.New("the trash folder is not a folder")
	}
	bin := func(p string) string { return filepath.Join(trash, itoa(r.runID), filepath.FromSlash(s.relOf(p))) }
	// Lyrics that another audio file of that name shares stay where they are.
	var lyrics []string
	if !s.sharesName(loser) {
		lyrics = s.lyricsOf(loser)
	}
	keeperHasLyrics := len(s.lyricsOf(keeper)) > 0
	done, err := s.intend(ctx, loser, "", bin(loser), false)
	if err != nil {
		return err
	}
	if err := s.moveInto(loser, bin(loser)); err != nil {
		done()
		return err
	}
	r.record(itemID, "trash", s.relOf(loser), s.relOf(bin(loser)), nil)
	if keeperHasLyrics {
		for _, p := range lyrics {
			if err := s.moveInto(p, bin(p)); err != nil {
				s.log.Warn("library cleanup: lyrics file stays behind", "file", s.relOf(p), "err", err)
				r.lyricsLeft++
				continue
			}
			r.record(itemID, "trash", s.relOf(p), s.relOf(bin(p)), nil)
		}
	}
	if err := r.merge(ctx, itemID, loser, keeper); err != nil {
		// The intent stays: the commit may have reached the database.
		return err
	}
	done()
	if !keeperHasLyrics {
		moved, left := s.moveLyrics(ctx, lyrics, keeper)
		for _, m := range moved {
			r.record(itemID, "rename", s.relOf(m[0]), s.relOf(m[1]), nil)
			r.moves++
		}
		r.lyricsLeft += left
	}
	// Covers and the like follow when no audio is left in the folder.
	if from := filepath.Dir(loser); follow && from != filepath.Dir(keeper) {
		if r.moved[from] == nil {
			r.moved[from] = map[string]bool{}
		}
		r.moved[from][filepath.Dir(keeper)] = true
	}
	return nil
}

// sharesName reports whether another audio file has the name of audio but for
// the extension, so that lyrics of that name serve both.
func (s *Service) sharesName(audio string) bool {
	names, _ := s.names(filepath.Dir(audio))
	base := filepath.Base(audio)
	for _, n := range names {
		if n != base && importer.IsAudio(n) && stemOf(n) == stemOf(base) {
			return true
		}
	}
	return false
}

// trashed reports whether p lies in the trash.
func (s *Service) inTrash(p string) bool {
	return importer.Under(filepath.Join(s.root, TrashDir), p)
}

// recoverDiscard brings a file back from the trash when the server died before
// the database had let go of its track.
func (s *Service) recoverDiscard(ctx context.Context, old, bin string) error {
	var has bool
	if err := s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM tracks WHERE path = $1)`, old).Scan(&has); err != nil || !has {
		return err
	}
	switch _, err := s.disk.Lstat(bin); {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return err
	}
	if err := s.moveInto(bin, old); err != nil {
		return err
	}
	s.moveLyrics(ctx, s.lyricsOf(bin), old)
	return nil
}
