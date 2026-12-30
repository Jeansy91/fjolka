package acquisition

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jeansy91/fjolka/internal/release"
)

// ErrBadProfile means a quality profile is invalid; the message says why.
type ErrBadProfile string

func (e ErrBadProfile) Error() string { return string(e) }

var (
	// ErrDefaultProfile means the default profile can't be deleted.
	ErrDefaultProfile = errors.New("the default profile can't be deleted")
	// ErrDuplicateName means the name is taken.
	ErrDuplicateName = errors.New("name is taken")
)

// Profile is a quality profile.
type Profile struct {
	ID   int64  `json:"id"`
	Name string `json:"name"`
	// Formats are the allowed formats, best first.
	Formats        []string `json:"formats"`
	Cutoff         string   `json:"cutoff"`
	MinSeeders     int      `json:"minSeeders"`
	PreferredWords []string `json:"preferredWords"`
	IgnoredWords   []string `json:"ignoredWords"`
	Default        bool     `json:"default"`
	// Upgrade lets albums of the library that are below the cutoff be searched
	// again, to replace them with a better copy.
	Upgrade bool `json:"upgrade"`
	// PreferExplicit ranks releases marked clean, edited or censored below all
	// others and lets a clean album of the library be upgraded to its explicit edition.
	PreferExplicit bool `json:"preferExplicit"`
	// MaxSizePercent is the largest size a release may have, in percent of
	// the usual upper bound; 0 means no upper limit.
	MaxSizePercent int `json:"maxSizePercent"`
	// InUse is the number of wanted albums that use the profile explicitly.
	InUse     int       `json:"inUse"`
	CreatedAt time.Time `json:"createdAt"`
}

// release gives the part of a profile the matcher needs.
func (p Profile) release() release.Profile {
	return release.Profile{Formats: p.Formats, Cutoff: p.Cutoff, MinSeeders: p.MinSeeders, Preferred: p.PreferredWords, Ignored: p.IgnoredWords, PreferExplicit: p.PreferExplicit,
		SizePercent: p.MaxSizePercent, NoMaxSize: p.MaxSizePercent == 0}
}

const profileCols = `p.id, p.name, p.formats, p.cutoff, p.min_seeders, p.preferred_words, p.ignored_words, p.is_default, p.created_at, p.upgrade, p.prefer_explicit, p.max_size_percent,
	(SELECT count(*) FROM wanted_albums w WHERE w.quality_profile_id = p.id)`

func scanProfile(row pgx.Row) (Profile, error) {
	var p Profile
	err := row.Scan(&p.ID, &p.Name, &p.Formats, &p.Cutoff, &p.MinSeeders, &p.PreferredWords, &p.IgnoredWords, &p.Default, &p.CreatedAt, &p.Upgrade, &p.PreferExplicit, &p.MaxSizePercent, &p.InUse)
	return p, err
}

// Profiles lists the quality profiles, default first.
func (s *Service) Profiles(ctx context.Context) ([]Profile, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+profileCols+` FROM quality_profiles p ORDER BY p.is_default DESC, lower(p.name), p.id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Profile{}
	for rows.Next() {
		p, err := scanProfile(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// profile returns one profile; id 0 means the default one.
func (s *Service) profile(ctx context.Context, id int64) (Profile, error) {
	var row pgx.Row
	if id == 0 {
		row = s.pool.QueryRow(ctx, `SELECT `+profileCols+` FROM quality_profiles p ORDER BY p.is_default DESC, p.id LIMIT 1`)
	} else {
		row = s.pool.QueryRow(ctx, `SELECT `+profileCols+` FROM quality_profiles p WHERE p.id = $1`, id)
	}
	p, err := scanProfile(row)
	if errors.Is(err, pgx.ErrNoRows) {
		return p, ErrNotFound
	}
	return p, err
}

// ProfileInput is what an admin sends. Nil fields stay as they are on update.
type ProfileInput struct {
	Name           *string   `json:"name"`
	Formats        *[]string `json:"formats"`
	Cutoff         *string   `json:"cutoff"`
	MinSeeders     *int      `json:"minSeeders"`
	PreferredWords *[]string `json:"preferredWords"`
	IgnoredWords   *[]string `json:"ignoredWords"`
	Upgrade        *bool     `json:"upgrade"`
	PreferExplicit *bool     `json:"preferExplicit"`
	MaxSizePercent *int      `json:"maxSizePercent"`
}

// cleanWords trims, lower-cases and de-duplicates a word list.
func cleanWords(in []string) ([]string, error) {
	if len(in) > 50 {
		return nil, ErrBadProfile("too many words")
	}
	out := []string{}
	seen := map[string]bool{}
	for _, w := range in {
		w = strings.ToLower(strings.Join(strings.Fields(w), " "))
		if w == "" || seen[w] {
			continue
		}
		if len([]rune(w)) > 60 {
			return nil, ErrBadProfile("a word is too long")
		}
		seen[w] = true
		out = append(out, w)
	}
	return out, nil
}

// merge applies the input on top of p and checks the result.
func (in ProfileInput) merge(p Profile) (Profile, error) {
	if in.Name != nil {
		p.Name = strings.TrimSpace(*in.Name)
	}
	if in.Formats != nil {
		p.Formats = *in.Formats
	}
	if in.Cutoff != nil {
		p.Cutoff = *in.Cutoff
	}
	if in.MinSeeders != nil {
		p.MinSeeders = *in.MinSeeders
	}
	if in.Upgrade != nil {
		p.Upgrade = *in.Upgrade
	}
	if in.PreferExplicit != nil {
		p.PreferExplicit = *in.PreferExplicit
	}
	if in.MaxSizePercent != nil {
		p.MaxSizePercent = *in.MaxSizePercent
	}
	var err error
	if in.PreferredWords != nil {
		if p.PreferredWords, err = cleanWords(*in.PreferredWords); err != nil {
			return p, err
		}
	}
	if in.IgnoredWords != nil {
		if p.IgnoredWords, err = cleanWords(*in.IgnoredWords); err != nil {
			return p, err
		}
	}
	switch {
	case p.Name == "" || len([]rune(p.Name)) > 60:
		return p, ErrBadProfile("name must be 1 to 60 characters")
	case len(p.Formats) == 0:
		return p, ErrBadProfile("allow at least one format")
	case p.MinSeeders < 0 || p.MinSeeders > 1000:
		return p, ErrBadProfile("minimum seeders must be between 0 and 1000")
	case p.MaxSizePercent != 0 && (p.MaxSizePercent < 50 || p.MaxSizePercent > 1000):
		return p, ErrBadProfile("the size limit must be 0 (none) or between 50 and 1000 percent")
	}
	seen := map[string]bool{}
	for _, f := range p.Formats {
		if !release.ValidFormat(f) {
			return p, ErrBadProfile("unknown format " + f)
		}
		if seen[f] {
			return p, ErrBadProfile("format listed twice: " + f)
		}
		seen[f] = true
	}
	if p.Cutoff != "" && !seen[p.Cutoff] {
		return p, ErrBadProfile("the cutoff must be one of the allowed formats")
	}
	return p, nil
}

func isUnique(err error) bool {
	var pgErr *pgconn.PgError
	return errors.As(err, &pgErr) && pgErr.Code == "23505"
}

// CreateProfile adds a profile. The first one ever becomes the default.
func (s *Service) CreateProfile(ctx context.Context, in ProfileInput) (Profile, error) {
	p, err := in.merge(Profile{MinSeeders: 1, PreferExplicit: true, MaxSizePercent: 100, PreferredWords: []string{}, IgnoredWords: []string{}})
	if err != nil {
		return p, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO quality_profiles (name, formats, cutoff, min_seeders, preferred_words, ignored_words, upgrade, prefer_explicit, max_size_percent, is_default)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, NOT EXISTS (SELECT 1 FROM quality_profiles)) RETURNING id`,
		p.Name, p.Formats, p.Cutoff, p.MinSeeders, p.PreferredWords, p.IgnoredWords, p.Upgrade, p.PreferExplicit, p.MaxSizePercent).Scan(&id)
	if isUnique(err) {
		return p, ErrDuplicateName
	}
	if err != nil {
		return p, err
	}
	return s.profile(ctx, id)
}

// UpdateProfile changes a profile.
func (s *Service) UpdateProfile(ctx context.Context, id int64, in ProfileInput) (Profile, error) {
	cur, err := s.profile(ctx, id)
	if err != nil {
		return cur, err
	}
	p, err := in.merge(cur)
	if err != nil {
		return p, err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE quality_profiles SET name = $2, formats = $3, cutoff = $4, min_seeders = $5, preferred_words = $6, ignored_words = $7, upgrade = $8, prefer_explicit = $9, max_size_percent = $10
		 WHERE id = $1`, id, p.Name, p.Formats, p.Cutoff, p.MinSeeders, p.PreferredWords, p.IgnoredWords, p.Upgrade, p.PreferExplicit, p.MaxSizePercent)
	if isUnique(err) {
		return p, ErrDuplicateName
	}
	if err != nil {
		return p, err
	}
	return s.profile(ctx, id)
}

// SetDefaultProfile makes a profile the default.
func (s *Service) SetDefaultProfile(ctx context.Context, id int64) error {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) //nolint:errcheck // no-op after commit
	var one int
	if err := tx.QueryRow(ctx, `SELECT 1 FROM quality_profiles WHERE id = $1 FOR UPDATE`, id).Scan(&one); errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	} else if err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE quality_profiles SET is_default = false WHERE is_default AND id <> $1`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, `UPDATE quality_profiles SET is_default = true WHERE id = $1`, id); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// DeleteProfile removes a profile; albums that used it use the default from then on.
func (s *Service) DeleteProfile(ctx context.Context, id int64) error {
	var def bool
	err := s.pool.QueryRow(ctx, `SELECT is_default FROM quality_profiles WHERE id = $1`, id).Scan(&def)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrNotFound
	}
	if err != nil {
		return err
	}
	if def {
		return ErrDefaultProfile
	}
	_, err = s.pool.Exec(ctx, `DELETE FROM quality_profiles WHERE id = $1`, id)
	return err
}

// SetWantedProfile picks the quality profile of a wanted album; nil means the default.
func (s *Service) SetWantedProfile(ctx context.Context, mbid string, profileID *int64) error {
	mbid, err := NormalizeID(mbid)
	if err != nil {
		return err
	}
	if profileID != nil {
		if _, err := s.profile(ctx, *profileID); err != nil {
			return err
		}
	}
	tag, err := s.pool.Exec(ctx, `UPDATE wanted_albums SET quality_profile_id = $2 WHERE release_group_mbid = $1`, mbid, profileID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}
