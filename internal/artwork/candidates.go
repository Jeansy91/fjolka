package artwork

import (
	"context"
	"errors"
	"image"
	_ "image/jpeg" // decoders for image.DecodeConfig
	_ "image/png"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// Modes of an album's cover choice.
const (
	ModeAuto   = "auto"
	ModeManual = "manual"
)

// List is what the candidates endpoint returns.
type List struct {
	// Mode is "manual" when an admin picked the cover, else "auto".
	Mode       string      `json:"mode"`
	Candidates []Candidate `json:"candidates"`
	// Online is false when online lookups are switched off; only the local
	// cover is listed then.
	Online bool `json:"online"`
	Fanart bool `json:"fanart"`
}

func (s *Service) album(ctx context.Context, id int64) (albumRow, string, error) {
	row := s.pool.QueryRow(ctx, `
		SELECT al.id, al.title, ar.name, coalesce(al.release_group_mbid::text, ''), coalesce(al.mbid::text, ''),
		       al.cover_path IS NOT NULL, al.art_manual, coalesce(al.art_path, ''), coalesce(al.art_url, ''), al.art_clean,
		       coalesce(al.cover_path, '')
		  FROM albums al JOIN artists ar ON ar.id = al.artist_id WHERE al.id = $1`, id)
	var a albumRow
	var local string
	err := row.Scan(&a.id, &a.title, &a.artist, &a.rg, &a.mbid, &a.hasLocal, &a.manual, &a.artPath, &a.artURL, &a.artClean, &local)
	if errors.Is(err, pgx.ErrNoRows) {
		return a, "", ErrNoAlbum
	}
	return a, local, err
}

// online returns the live candidates for an album, from a short-lived cache.
func (s *Service) liveCandidates(ctx context.Context, a albumRow) ([]Candidate, error) {
	if !s.online || a.rg == "" {
		return nil, nil
	}
	s.mu.Lock()
	c, ok := s.cache[a.id]
	s.mu.Unlock()
	if ok && time.Since(c.at) < candidateTTL {
		return slices.Clone(c.cands), nil
	}
	cands, err := s.finder.Find(ctx, Query{ReleaseGroup: a.rg, Release: a.mbid})
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	if len(s.cache) >= maxCached {
		oldest, at := int64(0), time.Now()
		for k, v := range s.cache {
			if v.at.Before(at) {
				oldest, at = k, v.at
			}
		}
		delete(s.cache, oldest)
	}
	s.cache[a.id] = cached{at: time.Now(), cands: slices.Clone(cands)}
	s.mu.Unlock()
	return cands, nil
}

// Candidates lists the covers an album could have: the local cover and the
// online ones, clean first. The online part is fetched live and cached for a
// few minutes.
func (s *Service) Candidates(ctx context.Context, albumID int64) (List, error) {
	a, local, err := s.album(ctx, albumID)
	if err != nil {
		return List{}, err
	}
	online, err := s.liveCandidates(ctx, a)
	if err != nil {
		return List{}, err
	}
	l := List{Mode: ModeAuto, Online: s.online, Fanart: s.FanartEnabled()}
	if a.manual {
		l.Mode = ModeManual
	}
	for i := range online {
		online[i].Current = a.artPath != "" && online[i].URL == a.artURL
	}
	if a.hasLocal {
		lc := Candidate{ID: LocalID, Source: SourceLocal, Current: a.artPath == ""}
		lc.Width, lc.Height = imageSize(local)
		// Local art ranks as unknown: after the clean ones, before the rest.
		at := slices.IndexFunc(online, func(c Candidate) bool { return c.Clean == nil || !*c.Clean })
		if at < 0 {
			at = len(online)
		}
		online = slices.Insert(online, at, lc)
	}
	l.Candidates = online
	return l, nil
}

func imageSize(path string) (int, int) {
	if path == "" {
		return 0, 0
	}
	switch strings.ToLower(path[strings.LastIndexByte(path, '.')+1:]) {
	case "jpg", "jpeg", "png":
	default:
		return 0, 0
	}
	f, err := os.Open(path)
	if err != nil {
		return 0, 0
	}
	defer f.Close()
	cfg, _, err := image.DecodeConfig(f)
	if err != nil {
		return 0, 0
	}
	return cfg.Width, cfg.Height
}

// find returns the candidate with the given ID from the cached or live list.
func (s *Service) find(ctx context.Context, a albumRow, id string) (Candidate, error) {
	online, err := s.liveCandidates(ctx, a)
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
// downloaded and automatic runs won't replace it.
func (s *Service) Choose(ctx context.Context, albumID int64, id string) error {
	a, _, err := s.album(ctx, albumID)
	if err != nil {
		return err
	}
	c, err := s.find(ctx, a, id)
	if err != nil {
		return err
	}
	name, err := s.download(ctx, c.URL)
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
	if !s.online {
		_, err = s.apply(ctx, a, Decide(pref, a.hasLocal, nil))
	} else {
		_, err = s.process(ctx, a, pref)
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
