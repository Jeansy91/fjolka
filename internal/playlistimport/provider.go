// Package playlistimport takes over a playlist from another service as a
// Fjolka playlist.
//
// A Provider reads a playlist of one service (Spotify, Deezer, YouTube Music,
// a CSV file; Apple Music or others later: one file with a Provider and one
// Register line). The Service then
//
//  1. matches the songs against the library (by name, locally and fast) and
//     creates the playlist at once,
//  2. looks the rest up on MusicBrainz in the background (ISRC first, else
//     artist and title) to find the album they are on,
//  3. loads those albums automatically for people without request limits
//     (the same rule as the discovery fetch; everybody else can wish for the
//     album as usual),
//  4. puts the missing songs into the playlist, at their place, when their
//     album has been imported, and
//  5. optionally reads the source again every day and appends new songs.
//
// Everything that has to survive a restart is in the database (see
// migration 0025); the background job only works through rows that wait.
package playlistimport

import (
	"context"
	"errors"
	"io"
	"strings"
	"sync"
	"time"
)

// MaxTracks is the most songs an import takes over (the size of a playlist).
const MaxTracks = 10000

// Errors with a meaning for the person. The HTTP layer turns them into codes.
var (
	// ErrUnsupported means the text is no link of a known service.
	ErrUnsupported = errors.New("unsupported playlist link")
	// ErrNotFound means the playlist doesn't exist or is not public.
	ErrNotFound = errors.New("playlist not found or not public")
	// ErrUnreachable means the service didn't answer or answered something unreadable.
	ErrUnreachable = errors.New("the service is not reachable")
	// ErrRateLimited means the service turned us away for the moment.
	ErrRateLimited = errors.New("the service is rate limiting us")
	// ErrEmpty means the playlist has no songs.
	ErrEmpty = errors.New("the playlist has no songs")
	// ErrBadFile means an uploaded file is no playlist export.
	ErrBadFile = errors.New("the file is not a playlist export")
	// ErrNeedsAccount means the source can only be read with a connected account
	// of the person (Spotify Liked Songs).
	ErrNeedsAccount = errors.New("this needs a connected account")
	// ErrTooLarge means an upload is larger than the limit.
	ErrTooLarge = errors.New("the upload is too large")
	// ErrProfilePrivate means the profile of a person at a service shows no
	// playlists or favorites to others (Deezer).
	ErrProfilePrivate = errors.New("the profile is private")
	// ErrProfileNotFound means there is no such profile.
	ErrProfileNotFound = errors.New("profile not found")
	// ErrNoSearch means there is no such service or it can't be searched.
	ErrNoSearch = errors.New("the service can't be searched")
	// ErrNoSync means the import has no source that can be read again (a file).
	ErrNoSync = errors.New("this import can't be read again")
)

// SourceTrack is one song of a source playlist.
type SourceTrack struct {
	Title   string
	Artists []string
	Album   string
	// ISRC is empty when the service doesn't tell.
	ISRC       string
	DurationMs int
	Explicit   bool
	// ExternalID is the id of the song at the service (stable across reads).
	ExternalID string
	// AddedAt is when the person added the song at the source; zero if the
	// source doesn't tell. It becomes the date of the like.
	AddedAt time.Time
}

// Source is a playlist as a service shows it.
type Source struct {
	Name, Description, ImageURL, URL string
	Tracks                           []SourceTrack
	// Truncated is set when the service gave only a part of a long list (the
	// Spotify embed page caps playlists).
	Truncated bool
	// Favorites marks the list as the person's favorites at the service
	// (Liked Songs, loved tracks): the import offers to like the songs.
	Favorites bool
}

// Provider reads playlists of one service.
//
// A provider must only ever contact the hosts of its service (and the
// base URL it was configured with, for tests): Parse and Fetch never fetch
// the text a person pasted.
type Provider interface {
	// ID is the short name stored in the database: "spotify", "deezer", "ytmusic", "file".
	ID() string
	// Name is the name shown to people.
	Name() string
	// Example is a sample link for the input field; empty for files.
	Example() string
	// Parse recognises a link, URI or share link of the service and returns
	// the reference Fetch needs. It does no network access.
	Parse(raw string) (ref string, ok bool)
	// Fetch reads the playlist. Errors are ErrNotFound, ErrRateLimited,
	// ErrUnreachable (wrapped is fine).
	Fetch(ctx context.Context, ref string) (Source, error)
}

// UserFetcher is a Provider that can read more with the account a person
// connected (Spotify's Web API, later perhaps Apple Music or Deezer logins).
// FetchFor falls back to Fetch where the account does not help (the person
// has no connection, or the list is not theirs). The service uses it whenever
// it knows the person; ref values only an account can read return
// ErrNeedsAccount from Fetch.
type UserFetcher interface {
	Provider
	FetchFor(ctx context.Context, userID int64, ref string) (Source, error)
}

// Library kinds of a LibrarySource.
const (
	KindFavorites = "favorites"
	KindPlaylist  = "playlist"
	// KindLibrary is a list of saved songs that is not a playlist (YouTube Music's library).
	KindLibrary = "library"
)

// LibrarySource is one list in the library of a person at a service.
type LibrarySource struct {
	// Ref is what CreateFromRef takes (and Fetch reads).
	Ref        string `json:"ref"`
	Kind       string `json:"kind"`
	Name       string `json:"name"`
	ImageURL   string `json:"imageUrl"`
	URL        string `json:"url"`
	TrackCount int    `json:"trackCount"`
	// Importable is false for lists the service doesn't give out in full.
	Importable bool `json:"importable"`
	// Updatable: the list comes from an uploaded archive, so importing it again
	// adds the songs that are new to the earlier import.
	Updatable bool `json:"updatable"`
	// Imported, ImportID and PlaylistID are filled in by the Service.
	Imported   bool  `json:"imported"`
	ImportID   int64 `json:"importId"`
	PlaylistID int64 `json:"playlistId"`
}

// Library is what a person has at a service: their favorites and playlists.
type Library struct {
	Provider string `json:"provider"`
	// Mode is how the person lets Fjolka see it: "account" (connected account),
	// "profile" (the link of a public profile) or "archive" (an uploaded export).
	Mode string `json:"mode"`
	// Connected: an account is connected, a profile is remembered or an archive is uploaded.
	Connected bool `json:"connected"`
	// Account names the person at the service (profile name, account name).
	Account  string          `json:"account"`
	ImageURL string          `json:"imageUrl"`
	Sources  []LibrarySource `json:"sources"`
	// Skipped names the files of an archive that were not recognised (at most 10), SkippedCount how many.
	Skipped      []string `json:"skipped"`
	SkippedCount int      `json:"skippedCount"`
	// Truncated: an archive had more rows than are read.
	Truncated  bool       `json:"truncated"`
	UploadedAt *time.Time `json:"uploadedAt"`
}

// Library modes.
const (
	ModeAccount = "account"
	ModeProfile = "profile"
	ModeArchive = "archive"
)

// LibraryLister is a Provider that can list a person's own sources (favorites
// and playlists), so the import dialog can offer them as a picker. How the
// person lets Fjolka see them depends on Mode: a connected account (Spotify),
// the public profile they name (Deezer: ProfileLibrary) or an uploaded export
// (YouTube Music Takeout: ArchiveLibrary). Apple Music or others plug in the
// same way. The refs of the listed sources are read by Fetch / FetchFor.
type LibraryLister interface {
	Provider
	// LibraryMode is ModeAccount, ModeProfile or ModeArchive.
	LibraryMode() string
	// Library lists the person's sources. profile is the remembered profile
	// reference (ModeProfile), empty otherwise. Without a connection it returns
	// ErrNeedsAccount.
	Library(ctx context.Context, userID int64, profile string) (Library, error)
}

// ProfileLibrary is a LibraryLister that reads the public profile a person
// names by link.
type ProfileLibrary interface {
	LibraryLister
	// ResolveProfile reads a profile link (also a short link) and returns the
	// reference of the profile. ErrUnsupported if it is no profile link.
	ResolveProfile(ctx context.Context, link string) (string, error)
}

// ArchiveSource is one list found in an uploaded export.
type ArchiveSource struct {
	Ref    string        `json:"ref"`
	Kind   string        `json:"kind"`
	Name   string        `json:"name"`
	Tracks []SourceTrack `json:"tracks"`
}

// Archive is what an uploaded export contains.
type Archive struct {
	Sources      []ArchiveSource `json:"sources"`
	Skipped      []string        `json:"skipped"`
	SkippedCount int             `json:"skippedCount"`
	Truncated    bool            `json:"truncated"`
}

// ArchiveLibrary is a LibraryLister that reads an uploaded export (a ZIP or a
// single file). The Service keeps what ReadArchive returned.
type ArchiveLibrary interface {
	LibraryLister
	// ReadArchive reads the upload. It must never write the contents to disk,
	// and must bound what it reads (zip bombs). Errors wrap ErrBadFile.
	ReadArchive(r io.ReaderAt, size int64, filename string) (Archive, error)
	// SetArchives hands the provider the store it reads uploaded lists from.
	SetArchives(ArchiveStore)
}

// ArchiveStore gives a provider the archive a person uploaded.
type ArchiveStore interface {
	Archive(ctx context.Context, userID int64, provider string) (Archive, time.Time, error)
}

// Found is a playlist a search at a service came up with.
type Found struct {
	// Ref is what Fetch reads; URL is a link Parse recognises.
	Ref, Name, Owner, ImageURL, URL string
	// TrackCount 0 means the service doesn't tell, as does an empty Owner.
	TrackCount int
}

// Searcher is a Provider whose playlists can be searched by text. A search that
// finds nothing returns no error. Errors are ErrRateLimited, ErrUnreachable or
// ErrNeedsAccount (wrapped is fine).
type Searcher interface {
	Provider
	SearchPlaylists(ctx context.Context, userID int64, q string, limit int) ([]Found, error)
}

// AccountSearcher is a Searcher that can only search with the account a person
// connected (Spotify). Its answers are cached per person.
type AccountSearcher interface {
	Searcher
	// Connected reports whether the person has connected an account.
	Connected(ctx context.Context, userID int64) (bool, error)
}

// TitleResolver is a Provider whose lists may hold songs known by an id only
// (YouTube video ids). The Service looks the titles up in the background,
// slowly, and keeps them.
type TitleResolver interface {
	Provider
	// ResolveTrack reads title, artists, album and length of one song id.
	// found false: the service doesn't know it any more. Errors are ErrRateLimited or ErrUnreachable.
	ResolveTrack(ctx context.Context, id string) (t SourceTrack, found bool, err error)
}

// noSync reports whether a list can't be read again: a file, or a list from an uploaded archive.
func noSync(provider, ref string) bool {
	return provider == "file" || strings.HasPrefix(ref, archiveRefPrefix)
}

// archiveRefPrefix starts the references of lists in an uploaded archive.
const archiveRefPrefix = "takeout:"

// fetchWith reads the list with the person's account where the provider supports it.
func fetchWith(ctx context.Context, p Provider, userID int64, ref string) (Source, error) {
	if uf, ok := p.(UserFetcher); ok && userID != 0 {
		return uf.FetchFor(ctx, userID, ref)
	}
	return p.Fetch(ctx, ref)
}

// Registry holds the providers, in the order they are offered.
type Registry struct {
	mu   sync.RWMutex
	list []Provider
}

// NewRegistry returns an empty registry.
func NewRegistry() *Registry { return &Registry{} }

// Register adds a provider; a later one with the same ID replaces the earlier.
func (r *Registry) Register(p Provider) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for i, q := range r.list {
		if q.ID() == p.ID() {
			r.list[i] = p
			return
		}
	}
	r.list = append(r.list, p)
}

// Get returns the provider with the id.
func (r *Registry) Get(id string) (Provider, bool) {
	r.mu.RLock()
	defer r.mu.RUnlock()
	for _, p := range r.list {
		if p.ID() == id {
			return p, true
		}
	}
	return nil, false
}

// All returns the providers in order of registration.
func (r *Registry) All() []Provider {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return append([]Provider(nil), r.list...)
}

// Detect finds the provider that recognises the text, and its reference.
func (r *Registry) Detect(raw string) (Provider, string, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" || len(raw) > 2048 {
		return nil, "", ErrUnsupported
	}
	for _, p := range r.All() {
		if ref, ok := p.Parse(raw); ok {
			return p, ref, nil
		}
	}
	return nil, "", ErrUnsupported
}

// ProviderOptions set the addresses of the services; empty means the real ones. They
// exist for mirrors and tests.
type ProviderOptions struct {
	DeezerURL  string
	SpotifyURL string
	YTMusicURL string
	// Spotify gives the Spotify provider the Web API of connected people; nil means embed pages only.
	Spotify SpotifyAPI
	// ExtraHosts are hosts short links may redirect to, besides the services' own (tests).
	ExtraHosts []string
	// Version is shown in the User-Agent.
	Version string
}

// DefaultRegistry has all providers Fjolka knows. Adding a service: write its
// Provider and add one line here.
func DefaultRegistry(o ProviderOptions) *Registry {
	r := NewRegistry()
	r.Register(NewSpotify(o))
	r.Register(NewDeezer(o))
	r.Register(NewYTMusic(o))
	r.Register(NewFile())
	return r
}
