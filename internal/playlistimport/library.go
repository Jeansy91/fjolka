package playlistimport

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/jackc/pgx/v5"
)

// The library of a person at a service: what the picker of the import
// dialog lists. See LibraryLister.

func (s *Service) lister(provider string) (LibraryLister, error) {
	p, ok := s.reg.Get(provider)
	if !ok {
		return nil, ErrUnsupported
	}
	l, ok := p.(LibraryLister)
	if !ok {
		return nil, ErrUnsupported
	}
	return l, nil
}

// Library lists the person's favorites and playlists at a service, with the
// ones already imported marked. A person who has not connected anything yet
// gets Connected false and no sources.
func (s *Service) Library(ctx context.Context, userID int64, provider string) (Library, error) {
	l, err := s.lister(provider)
	if err != nil {
		return Library{}, err
	}
	profile := ""
	var name, image string
	if l.LibraryMode() == ModeProfile {
		err := s.pool.QueryRow(ctx, `SELECT ref, name, image_url FROM import_profiles WHERE user_id = $1 AND provider = $2`, userID, provider).Scan(&profile, &name, &image)
		if err != nil && !errors.Is(err, pgx.ErrNoRows) {
			return Library{}, err
		}
	}
	lib, err := l.Library(ctx, userID, profile)
	if err != nil && !errors.Is(err, ErrNeedsAccount) {
		return Library{}, err
	}
	if lib.Sources == nil {
		lib.Sources = []LibrarySource{}
	}
	if lib.Skipped == nil {
		lib.Skipped = []string{}
	}
	lib.Provider, lib.Mode = provider, l.LibraryMode()
	imported, err := s.ImportedRefs(ctx, userID, provider)
	if err != nil {
		return Library{}, err
	}
	for i := range lib.Sources {
		if r, ok := imported[lib.Sources[i].Ref]; ok {
			lib.Sources[i].Imported, lib.Sources[i].ImportID, lib.Sources[i].PlaylistID = true, r.ImportID, r.PlaylistID
		}
	}
	return lib, nil
}

// SetProfile remembers the profile a person names by link and lists it. The
// profile is only kept when it could be read.
func (s *Service) SetProfile(ctx context.Context, userID int64, provider, link string) (Library, error) {
	l, err := s.lister(provider)
	if err != nil {
		return Library{}, err
	}
	pl, ok := l.(ProfileLibrary)
	if !ok {
		return Library{}, ErrUnsupported
	}
	ref, err := pl.ResolveProfile(ctx, link)
	if err != nil {
		return Library{}, err
	}
	lib, err := pl.Library(ctx, userID, ref)
	if err != nil {
		return Library{}, err
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO import_profiles (user_id, provider, ref, name, image_url, updated_at) VALUES ($1, $2, $3, $4, $5, $6)
		ON CONFLICT (user_id, provider) DO UPDATE SET ref = excluded.ref, name = excluded.name, image_url = excluded.image_url, updated_at = excluded.updated_at`,
		userID, provider, ref, lib.Account, lib.ImageURL, s.now()); err != nil {
		return Library{}, err
	}
	return s.Library(ctx, userID, provider)
}

// ForgetLibrary removes the remembered profile or the uploaded archive of a
// person (imports made from it stay).
func (s *Service) ForgetLibrary(ctx context.Context, userID int64, provider string) error {
	if _, err := s.lister(provider); err != nil {
		return err
	}
	if _, err := s.pool.Exec(ctx, `DELETE FROM import_profiles WHERE user_id = $1 AND provider = $2`, userID, provider); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM import_archives WHERE user_id = $1 AND provider = $2`, userID, provider)
	return err
}

// Upload reads an uploaded export (a ZIP or a single file) of a service and
// keeps what it found for the person to pick from. The upload is never written
// to disk by the provider and bounded (see ArchiveLibrary).
func (s *Service) Upload(ctx context.Context, userID int64, provider string, r io.ReaderAt, size int64, filename string) (Library, error) {
	l, err := s.lister(provider)
	if err != nil {
		return Library{}, err
	}
	al, ok := l.(ArchiveLibrary)
	if !ok {
		return Library{}, ErrUnsupported
	}
	if size > s.maxArchive {
		return Library{}, fmt.Errorf("%w: larger than %d MB", ErrTooLarge, s.maxArchive>>20)
	}
	arch, err := al.ReadArchive(r, size, filename)
	if err != nil {
		return Library{}, err
	}
	if len(arch.Sources) == 0 {
		return Library{}, fmt.Errorf("%w: no playlists or songs found in it", ErrBadFile)
	}
	data, err := json.Marshal(arch)
	if err != nil {
		return Library{}, err
	}
	if _, err := s.pool.Exec(ctx, `
		INSERT INTO import_archives (user_id, provider, uploaded_at, data) VALUES ($1, $2, $3, $4)
		ON CONFLICT (user_id, provider) DO UPDATE SET uploaded_at = excluded.uploaded_at, data = excluded.data`,
		userID, provider, s.now(), data); err != nil {
		return Library{}, err
	}
	return s.Library(ctx, userID, provider)
}

// Archive returns the archive a person uploaded last (ArchiveStore). It
// returns ErrNeedsAccount when there is none.
func (s *Service) Archive(ctx context.Context, userID int64, provider string) (Archive, time.Time, error) {
	var data []byte
	var at time.Time
	err := s.pool.QueryRow(ctx, `SELECT data, uploaded_at FROM import_archives WHERE user_id = $1 AND provider = $2`, userID, provider).Scan(&data, &at)
	if errors.Is(err, pgx.ErrNoRows) {
		return Archive{}, time.Time{}, ErrNeedsAccount
	}
	if err != nil {
		return Archive{}, time.Time{}, err
	}
	var a Archive
	if err := json.Unmarshal(data, &a); err != nil {
		return Archive{}, time.Time{}, err
	}
	return a, at, nil
}
