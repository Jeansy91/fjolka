// Package downloadclient talks to the download clients Fjolka hands releases
// to: qBittorrent (WebUI API v2) for torrents and SABnzbd for Usenet.
//
// A client is configured by an admin, so addresses are not fixed. Errors
// never contain URLs, because SABnzbd takes its API key as a query parameter.
package downloadclient

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// Kinds of download clients.
const (
	KindQBittorrent = "qbittorrent"
	KindSABnzbd     = "sabnzbd"
)

// ValidKind reports whether kind is a supported client.
func ValidKind(kind string) bool { return kind == KindQBittorrent || kind == KindSABnzbd }

// Protocol is what a kind of client downloads: "torrent" or "usenet".
func Protocol(kind string) string {
	if kind == KindSABnzbd {
		return "usenet"
	}
	return "torrent"
}

var (
	// ErrAuth means the client refused the credentials.
	ErrAuth = errors.New("the download client refused the login")
	// ErrRefused means the client didn't take the release.
	ErrRefused = errors.New("the download client refused the release")
	// ErrAddOnly means the client's key only lets Fjolka add downloads (SABnzbd's
	// NZB key): they can't be listed.
	ErrAddOnly = errors.New("the key of the download client only allows adding downloads")
	// ErrNotClient means the address answered, but not like this kind of client.
	ErrNotClient = errors.New("unexpected answer, is this the right kind of client and address?")
	// ErrStillThere means the client answered a removal but still lists the job:
	// SABnzbd ignores it during post-processing. It is to be tried again.
	ErrStillThere = errors.New("the job is still being processed")
)

// Config says how to reach a client.
type Config struct {
	Kind     string
	URL      string
	Username string
	// Secret is the password (qBittorrent) or the API key or NZB key (SABnzbd).
	Secret string
	// Category is the one releases are added to; the connection test checks it exists (SABnzbd).
	Category string
	Timeout  time.Duration
}

// NoteCategoryMissing is a test finding: SABnzbd doesn't know the category,
// so downloads would land in the default one.
const NoteCategoryMissing = "category_missing"

// NoteNZBKeyOnly is a test finding: the key is SABnzbd's NZB key. Fjolka can
// send downloads, but not read their progress, and the category isn't checked.
const NoteNZBKeyOnly = "nzb_key_only"

// State of a download.
type State string

const (
	Queued      State = "queued"
	Downloading State = "downloading"
	Completed   State = "completed"
	Failed      State = "failed"
)

// Item is a download as the client reports it.
type Item struct {
	// Ref is the torrent hash (lower case) or the NZB's nzo_id.
	Ref   string
	Name  string
	State State
	// Progress is 0 to 1.
	Progress float64
	Size     int64
	// Speed in bytes per second, ETA in seconds; -1 when unknown.
	Speed int64
	ETA   int64
	// Path is where the finished download is, as the client sees it.
	Path string
	// Tags are the torrent's tags (qBittorrent).
	Tags  []string
	Error string
	// Duplicate marks a job SABnzbd's duplicate detection paused, or failed
	// (when set to "Fail job").
	Duplicate bool
}

// AddRequest is a release to download.
type AddRequest struct {
	// Title names the download.
	Title string
	// File is the .torrent or .nzb; Magnet is used for torrents without one.
	File   []byte
	Magnet string
	// InfoHash is the torrent's hash when the indexer told it.
	InfoHash string
	// Tag marks a torrent as ours (qBittorrent), so it can be found when its hash is unknown.
	Tag      string
	Category string
	SavePath string
}

// Query selects what List returns.
type Query struct {
	Category string
	// Refs limits the answer to these downloads (SABnzbd); qBittorrent
	// lists the whole category, which is cheap.
	Refs []string
}

// Info is the outcome of a connection test.
type Info struct {
	Version string
	// Notes are findings the admin should know about: "category_missing".
	Notes []string
}

// Client is a download client.
type Client interface {
	Test(ctx context.Context) (Info, error)
	// Add sends a release and returns its Ref; the Ref is empty when it
	// isn't known yet (a magnet link without a readable hash).
	Add(ctx context.Context, r AddRequest) (string, error)
	List(ctx context.Context, q Query) ([]Item, error)
	// Remove takes a download out of the client.
	Remove(ctx context.Context, ref string, opts RemoveOptions) error
}

// Resumer is a client that pauses jobs on its own and can be told to go on
// with one (SABnzbd and its duplicate detection).
type Resumer interface {
	Resume(ctx context.Context, ref string) error
}

// RemoveOptions say what goes when a download is removed.
type RemoveOptions struct {
	// DeleteFiles also deletes the downloaded files (SABnzbd deletes only the
	// incomplete ones of failed jobs from its history).
	DeleteFiles bool
	// PurgeHistory deletes SABnzbd's history entry permanently; since 4.3 it
	// is otherwise moved to the history archive. qBittorrent ignores it.
	PurgeHistory bool
}

// New makes a client for the configuration.
func New(c Config) (Client, error) {
	if c.Timeout <= 0 {
		c.Timeout = 30 * time.Second
	}
	u, err := url.Parse(strings.TrimSpace(c.URL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, errors.New("the address must start with http:// or https://")
	}
	c.URL = strings.TrimRight(u.String(), "/")
	switch c.Kind {
	case KindQBittorrent:
		return newQBittorrent(c), nil
	case KindSABnzbd:
		return newSABnzbd(c), nil
	}
	return nil, fmt.Errorf("unknown kind %q", c.Kind)
}

// cleanError removes URLs from transport errors.
func cleanError(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) {
		if ue.Timeout() || errors.Is(ue.Err, context.DeadlineExceeded) {
			return errors.New("timeout")
		}
		return ue.Err
	}
	return err
}

// noRedirect stops the HTTP clients from following redirects: the answer is
// returned as it is. Go would otherwise resend credentials (SABnzbd's API key
// is in the URL and goes along as Referer) to wherever the server points.
func noRedirect(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }

func httpError(res *http.Response) error {
	if res.StatusCode >= 300 && res.StatusCode < 400 {
		return fmt.Errorf("the client answered %s; redirects are not followed, check the address (http or https, path prefix)", res.Status)
	}
	return fmt.Errorf("the client answered %s", res.Status)
}
