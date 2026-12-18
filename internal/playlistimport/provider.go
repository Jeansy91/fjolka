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
// migration 0024); the background job only works through rows that wait.
package playlistimport

import (
	"context"
	"errors"
	"strings"
	"sync"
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
}

// Source is a playlist as a service shows it.
type Source struct {
	Name, Description, ImageURL, URL string
	Tracks                           []SourceTrack
	// Truncated is set when the service gave only a part of a long list (the
	// Spotify embed page caps playlists).
	Truncated bool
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
