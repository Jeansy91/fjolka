package artwork

import (
	"bytes"
	"context"
	"errors"
	"image"
	_ "image/jpeg" // decoders for image.DecodeConfig
	_ "image/png"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/coverfile"
)

// Modes of an album's cover choice.
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
)

// Sources in the order the picker shows them.
var Sources = []string{SourceUpload, SourceLocal, SourceCAA, SourceApple, SourceFanart}

// Reasons a source can't be asked.
const (
	// ReasonOffline: online lookups are switched off.
	ReasonOffline = "offline"
	// ReasonNoReleaseGroup: the album has no MusicBrainz release group.
	ReasonNoReleaseGroup = "no_release_group"
	// ReasonNoKey: fanart.tv has no API key.
	ReasonNoKey = "no_key"
	// ReasonDisabled: the source is switched off by configuration.
	ReasonDisabled = "disabled"
)

// ErrBadSource means a source name that isn't one of Sources.
var ErrBadSource = errors.New("unknown cover source")

// Failure is a source that couldn't be asked although it should have been.
type Failure struct {
	Source string
	Err    error
}

// List is what the candidates endpoint returns.
type List struct {
	// Mode is "manual" when an admin picked the cover, else "auto".
	Mode       string
	Candidates []Candidate
	// Online is false when online lookups are switched off; only the local
	// cover is listed then.
	Online bool
	Fanart bool
	Apple  bool
	// Source is set when the list is for one source only.
	Source string
	// Available is false for a one-source list when that source can't be
	// asked; Reason says why (Reason* constants). The combined list is always
	// available.
	Available bool
	Reason    string
	// Failed lists the sources of a combined list that errored; the rest is
	// still in Candidates.
	Failed []Failure
}

func (s *Service) album(ctx context.Context, id int64) (albumRow, string, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT al.id, al.title, ar.name, coalesce(al.release_group_mbid::text, ''), coalesce(al.mbid::text, ''),
		       al.cover_path IS NOT NULL, al.art_manual, coalesce(al.art_path, ''), coalesce(al.art_url, ''), al.art_clean,
		       coalesce(al.cover_path, ''), coalesce(ca.sort_name, ''), coalesce(al.art_source, ''), al.art_rev
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id
		  LEFT JOIN catalog_artists ca ON ca.mbid = ar.mbid WHERE al.id = $1`, id)
	var a albumRow
	var local string
	err := row.Scan(&a.id, &a.title, &a.artist, &a.rg, &a.mbid, &a.hasLocal, &a.manual, &a.artPath, &a.artURL, &a.artClean, &local, &a.sortName, &a.artSource, &a.rev)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, "", ErrNoAlbum
	}
	return a, local, err
}

// unavailable returns why an online source can't be asked for an album, or "".
func (s *Service) unavailable(a albumRow, source string) string {
	if source == SourceLocal || source == SourceUpload {
		return ""
	}
	if !s.online {
		return ReasonOffline
	}
	if s.finder == nil {
		return ReasonDisabled
	}
	switch source {
	case SourceCAA:
		if a.rg == "" {
			return ReasonNoReleaseGroup
		}
	case SourceFanart:
		if !s.FanartEnabled() {
			return ReasonNoKey
		}
		if a.rg == "" {
			return ReasonNoReleaseGroup
		}
	case SourceApple:
		if !s.finder.Apple.Enabled() {
			return ReasonDisabled
		}
	}
	return ""
}

// AppleEnabled reports whether Apple Music is switched on.
func (s *Service) AppleEnabled() bool { return s.finder != nil && s.finder.Apple.Enabled() }

type cacheKey struct {
	album  int64
	source string
}

// onlineSource returns the live candidates of one online source for an album,
// from a short-lived cache. An unavailable source has none. Only successful
// answers are cached; listing asks again sooner when sizes are missing.
func (s *Service) onlineSource(ctx context.Context, a albumRow, source string, listing bool) ([]Candidate, error) {
	if s.unavailable(a, source) != "" {
		return nil, nil
	}
	key := cacheKey{a.id, source}
	s.mu.Lock()
	c, ok := s.cache[key]
	s.mu.Unlock()
	if age := time.Since(c.at); ok && age < candidateTTL && (!listing || !c.incomplete || age < incompleteTTL) {
		return slices.Clone(c.cands), nil
	}
	q := Query{ReleaseGroup: a.rg, Release: a.mbid, Artist: a.artist, SortName: a.sortName, Title: a.title}
	var cands []Candidate
	var err error
	switch source {
	case SourceCAA:
		cands, err = s.finder.FindCAA(ctx, q)
	case SourceFanart:
		cands, err = s.finder.FindFanart(ctx, q)
	case SourceApple:
		cands, err = s.finder.FindApple(ctx, q)
	default:
		return nil, ErrBadSource
	}
	if err != nil {
		return nil, err
	}
	// The real size of the images isn't in the answers; it is cached with them.
	s.probeSizes(ctx, cands)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	incomplete := slices.ContainsFunc(cands, func(c Candidate) bool { return c.Width == 0 })
	s.mu.Lock()
	if len(s.cache) >= maxCached {
		var oldest cacheKey
		at := time.Now()
		for k, v := range s.cache {
			if v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(s.cache, oldest)
	}
	s.cache[key] = cached{at: time.Now(), cands: slices.Clone(cands), incomplete: incomplete}
	s.mu.Unlock()
	return cands, nil
}

func (s *Service) newList(a albumRow) List {
	l := List{Mode: ModeAuto, Online: s.online, Fanart: s.FanartEnabled(), Apple: s.AppleEnabled(), Available: true}
	if a.manual {
		l.Mode = ModeManual
	}
	return l
}

func (s *Service) localCandidate(a albumRow, path string) Candidate {
	lc := Candidate{ID: LocalID, Source: SourceLocal, Current: a.artPath == ""}
	// A file the cover endpoint refuses (a link out of the music folder) isn't read.
	if f, err := s.covers.Find("", path); err == nil {
		lc.Width, lc.Height = imageSize(f.Path)
	}
	return lc
}

// uploaded reports whether the album's cover is an uploaded picture whose file
// is there.
func (s *Service) uploaded(a albumRow) bool {
	f := s.File(a.artPath)
	return a.artSource == SourceUpload && f != "" && fileExists(f)
}

// uploadedCandidates is the uploaded cover when it is the album's current one,
// else nothing: earlier uploads aren't kept.
func (s *Service) uploadedCandidates(a albumRow) []Candidate {
	if !s.uploaded(a) {
		return nil
	}
	c := Candidate{ID: SourceUpload, Source: SourceUpload, Current: true, Rev: a.rev}
	c.Width, c.Height = imageSize(s.File(a.artPath))
	return []Candidate{c}
}

// HasUpload reports whether an uploaded picture is the album's cover.
func (s *Service) HasUpload(ctx context.Context, albumID int64) (bool, error) {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return false, err
	}
	return s.uploaded(a), nil
}

// SourceCandidates lists the covers one source offers for an album ("upload",
// "local", "caa", "apple" or "fanart"). A source that can't be asked gives an empty
// list with Available false and a Reason; a lookup that fails is an error, so
// the other sources are not affected.
func (s *Service) SourceCandidates(ctx context.Context, albumID int64, source string) (List, error) {
	if !slices.Contains(Sources, source) {
		return List{}, ErrBadSource
	}
	a, local, err := s.album(ctx, albumID)
	if err != nil {
		return List{}, err
	}
	l := s.newList(a)
	l.Source = source
	if source == SourceUpload {
		l.Candidates = s.uploadedCandidates(a)
		return l, nil
	}
	if source == SourceLocal {
		if a.hasLocal {
			l.Candidates = []Candidate{s.localCandidate(a, local)}
		}
		return l, nil
	}
	if reason := s.unavailable(a, source); reason != "" {
		l.Available, l.Reason = false, reason
		return l, nil
	}
	cands, err := s.onlineSource(ctx, a, source, true)
	if err != nil {
		return List{}, err
	}
	limit, err := s.MaxSize(ctx)
	if err != nil {
		return List{}, err
	}
	setSaved(cands, limit)
	markCurrent(cands, a)
	l.Candidates = cands
	return l, nil
}

func markCurrent(cands []Candidate, a albumRow) {
	for i := range cands {
		cands[i].Current = a.artPath != "" && cands[i].URL == a.artURL
	}
}

// Candidates lists the covers an album could have from all sources: the local
// cover and the online ones, ranked (see Rank). The online parts are fetched live
// and cached for a few minutes. A source that fails is left out and reported
// in Failed; it doesn't fail the list.
func (s *Service) Candidates(ctx context.Context, albumID int64) (List, error) {
	a, local, err := s.album(ctx, albumID)
	if err != nil {
		return List{}, err
	}
	l := s.newList(a)
	var online []Candidate
	for _, src := range Sources {
		if src == SourceLocal || src == SourceUpload {
			continue
		}
		cands, err := s.onlineSource(ctx, a, src, true)
		if err != nil {
			if ctx.Err() != nil {
				return List{}, ctx.Err()
			}
			l.Failed = append(l.Failed, Failure{Source: src, Err: err})
			continue
		}
		online = append(online, cands...)
	}
	Rank(online)
	limit, err := s.MaxSize(ctx)
	if err != nil {
		return List{}, err
	}
	setSaved(online, limit)
	markCurrent(online, a)
	if a.hasLocal {
		lc := s.localCandidate(a, local)
		// Local art ranks as unknown: after the logo-free ones, before the rest.
		at := slices.IndexFunc(online, func(c Candidate) bool { return c.Clean == nil || !*c.Clean })
		if at < 0 {
			at = len(online)
		}
		online = slices.Insert(online, at, lc)
	}
	l.Candidates = append(s.uploadedCandidates(a), online...)
	return l, nil
}

// imageSize reads the size of an image file, or of the picture embedded in an
// audio file (cover_path is one then). It returns 0, 0 when it can't.
func imageSize(path string) (int, int) {
	if path == "" {
		return 0, 0
	}
	var r io.Reader
	switch strings.ToLower(filepath.Ext(path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		f, err := os.Open(path)
		if err != nil {
			return 0, 0
		}
		defer f.Close()
		r = f
	default:
		b, err := coverfile.Locator{}.Read(coverfile.File{Kind: coverfile.KindEmbedded, Path: path})
		if err != nil {
			return 0, 0
		}
		r = bytes.NewReader(b)
	}
	cfg, _, err := image.DecodeConfig(r)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// find returns the candidate with the given ID. The ID names its source, so
// only that source is looked up (or taken from the cache).
func (s *Service) find(ctx context.Context, a albumRow, id string) (Candidate, error) {
	source := SourceOfID(id)
	if source == "" {
		return Candidate{}, ErrNoCandidate
	}
	online, err := s.onlineSource(ctx, a, source, false)
	if err != nil {
		return Candidate{}, err
	}
	for _, c := range online {
		if c.ID == id {
			return c, nil
		}
	}
	return Candidate{}, ErrNoCandidate
}

// Preview returns a small image of an online candidate for the picker. The
// server fetches it, so the listener's browser never contacts the services.
func (s *Service) Preview(ctx context.Context, albumID int64, id string) ([]byte, string, error) {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return nil, "", err
	}
	c, err := s.find(ctx, a, id)
	if err != nil {
		return nil, "", err
	}
	b, ct, err := s.fetch(ctx, c.PreviewURL, 4<<20)
	if err != nil {
		return nil, "", err
	}
	if !strings.HasPrefix(ct, "image/") {
		return nil, "", ErrNotImage
	}
	return b, ct, nil
}

// Choose makes an online candidate the album's cover for good: the image is
// downloaded and automatic runs won't replace it. Choosing the uploaded cover
// while it is in use changes nothing.
func (s *Service) Choose(ctx context.Context, albumID int64, id string) error {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return err
	}
	if id == SourceUpload {
		if s.uploaded(a) {
			return nil
		}
		return ErrNoCandidate
	}
	c, err := s.find(ctx, a, id)
	if err != nil {
		return err
	}
	limit, err := s.MaxSize(ctx)
	if err != nil {
		return err
	}
	name, err := s.download(ctx, downloadURL(c, limit), limit)
	if err != nil {
		return err
	}
	return s.store(ctx, albumID, artState{source: c.Source, path: name, url: c.URL, release: c.ReleaseMBID, clean: c.Clean}, true)
}

// ChooseLocal makes the cover from the music folder the album's cover for good.
func (s *Service) ChooseLocal(ctx context.Context, albumID int64) error {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return err
	}
	if !a.hasLocal {
		return ErrNoLocal
	}
	return s.store(ctx, albumID, artState{source: SourceLocal}, true)
}

// Auto hands the album back to the automatic choice and applies it at once.
func (s *Service) Auto(ctx context.Context, albumID int64) error {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return err
	}
	pref, err := s.Preference(ctx)
	if err != nil {
		return err
	}
	// Forget the manual pick first, so the decision below may replace it.
	if _, err := s.pool.Exec(ctx, `UPDATE albums SET art_manual = false WHERE id = $1`, albumID); err != nil {
		return err
	}
	wasManual := a.manual
	a.manual = false
	// Only a cover the job chose itself is kept by Decide, not a pick.
	current := a.artURL
	if wasManual {
		current = ""
	}
	if !s.online {
		_, err = s.apply(ctx, a, Decide(pref, a.hasLocal, "", nil))
	} else {
		_, err = s.process(ctx, a, pref, current)
	}
	if err != nil && wasManual {
		// Lookup failed: keep the pick.
		_, _ = s.pool.Exec(context.WithoutCancel(ctx), `UPDATE albums SET art_manual = true WHERE id = $1`, albumID)
	}
	return err
}

// State returns an album's cover revision and whether it has a cover.
func (s *Service) State(ctx context.Context, albumID int64) (rev int, hasCover bool, err error) {
	err = s.pool.QueryRow(ctx, `SELECT art_rev, cover_path IS NOT NULL OR art_path IS NOT NULL FROM albums WHERE id = $1`, albumID).Scan(&rev, &hasCover)
	if errors.Is(err, pgx.ErrNoRows) {
		err = ErrNoAlbum
	}
	return rev, hasCover, err
}
