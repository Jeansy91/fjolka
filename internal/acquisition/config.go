package acquisition

import (
	"context"
	"errors"
	"io"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jeansy91/fjolka/internal/downloadclient"
	"github.com/jeansy91/fjolka/internal/prowlarr"
)

var (
	// ErrNotConfigured means Prowlarr isn't set up (or switched off).
	ErrNotConfigured = errors.New("prowlarr is not configured")
	// ErrNoClient means there is no enabled download client for the protocol.
	ErrNoClient = errors.New("no enabled download client for this protocol")
)

// ErrBadConfig means an address, name or other setting is invalid.
type ErrBadConfig string

func (e ErrBadConfig) Error() string { return string(e) }

// ErrSecretRequired means the address of a service changed, so the stored key
// or password may not be sent to it: it has to be entered again.
var ErrSecretRequired = errors.New("enter the key or password again when the address changes")

// sameOrigin reports whether two addresses have the same scheme, host and port.
func sameOrigin(a, b string) bool {
	ua, err := url.Parse(strings.TrimSpace(a))
	if err != nil {
		return false
	}
	ub, err := url.Parse(strings.TrimSpace(b))
	if err != nil {
		return false
	}
	port := func(u *url.URL) string {
		if p := u.Port(); p != "" {
			return p
		}
		if strings.EqualFold(u.Scheme, "https") {
			return "443"
		}
		return "80"
	}
	return strings.EqualFold(ua.Scheme, ub.Scheme) && strings.EqualFold(ua.Hostname(), ub.Hostname()) && port(ua) == port(ub)
}

func checkURL(raw string) (string, error) {
	raw = strings.TrimSpace(raw)
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" || u.User != nil {
		return "", ErrBadConfig("the address must look like http://host:port")
	}
	u.RawQuery, u.Fragment = "", ""
	return strings.TrimRight(u.String(), "/"), nil
}

// ---- Prowlarr ---------------------------------------------------------------

// ProwlarrConfig is how Prowlarr is set up. The API key is never returned.
type ProwlarrConfig struct {
	URL       string `json:"url"`
	APIKeySet bool   `json:"apiKeySet"`
	Enabled   bool   `json:"enabled"`
}

type prowlarrRow struct {
	url     string
	enc     []byte
	keyID   string
	enabled bool
}

func (s *Service) prowlarrRow(ctx context.Context) (prowlarrRow, error) {
	r := prowlarrRow{enabled: true}
	err := s.pool.QueryRow(ctx, `SELECT url, api_key_enc, key_id, enabled FROM prowlarr_config WHERE id = 1`).Scan(&r.url, &r.enc, &r.keyID, &r.enabled)
	if errors.Is(err, pgx.ErrNoRows) {
		return prowlarrRow{enabled: true}, nil
	}
	return r, err
}

// ProwlarrConfig returns the Prowlarr settings.
func (s *Service) ProwlarrConfig(ctx context.Context) (ProwlarrConfig, error) {
	r, err := s.prowlarrRow(ctx)
	return ProwlarrConfig{URL: r.url, APIKeySet: len(r.enc) > 0, Enabled: r.enabled}, err
}

// ProwlarrInput changes the Prowlarr settings; nil fields stay as they are.
// An empty APIKey also stays, ClearAPIKey removes it.
type ProwlarrInput struct {
	URL         *string `json:"url"`
	APIKey      *string `json:"apiKey"`
	ClearAPIKey bool    `json:"clearApiKey"`
	Enabled     *bool   `json:"enabled"`
}

// SetProwlarrConfig saves the Prowlarr settings.
func (s *Service) SetProwlarrConfig(ctx context.Context, in ProwlarrInput) (ProwlarrConfig, error) {
	cur, err := s.prowlarrRow(ctx)
	if err != nil {
		return ProwlarrConfig{}, err
	}
	oldURL := cur.url
	if in.URL != nil {
		cur.url = strings.TrimSpace(*in.URL)
		if cur.url != "" {
			if cur.url, err = checkURL(cur.url); err != nil {
				return ProwlarrConfig{}, err
			}
		}
	}
	newKey := in.APIKey != nil && strings.TrimSpace(*in.APIKey) != ""
	if len(cur.enc) > 0 && cur.url != "" && !newKey && !in.ClearAPIKey && !sameOrigin(oldURL, cur.url) {
		return ProwlarrConfig{}, ErrSecretRequired
	}
	if in.Enabled != nil {
		cur.enabled = *in.Enabled
	}
	switch {
	case in.ClearAPIKey:
		cur.enc, cur.keyID = nil, ""
	case in.APIKey != nil && strings.TrimSpace(*in.APIKey) != "":
		if cur.enc, cur.keyID, err = s.seal(strings.TrimSpace(*in.APIKey)); err != nil {
			return ProwlarrConfig{}, err
		}
	}
	_, err = s.pool.Exec(ctx, `
		INSERT INTO prowlarr_config (id, url, api_key_enc, key_id, enabled) VALUES (1, $1, $2, $3, $4)
		ON CONFLICT (id) DO UPDATE SET url = excluded.url, api_key_enc = excluded.api_key_enc, key_id = excluded.key_id,
		                               enabled = excluded.enabled, updated_at = now()`, cur.url, cur.enc, cur.keyID, cur.enabled)
	if err != nil {
		return ProwlarrConfig{}, err
	}
	s.mu.Lock()
	s.prowlarr = nil
	s.mu.Unlock()
	return s.ProwlarrConfig(ctx)
}

// prowlarrClient returns the client for the configured Prowlarr. The client
// is kept, so its rate limit holds across searches.
func (s *Service) prowlarrClient(ctx context.Context) (*prowlarr.Client, error) {
	r, err := s.prowlarrRow(ctx)
	if err != nil {
		return nil, err
	}
	if !r.enabled || r.url == "" || len(r.enc) == 0 {
		return nil, ErrNotConfigured
	}
	key, err := s.open(r.enc, r.keyID)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.prowlarr != nil && s.prowlarrURL == r.url && s.prowlarrKey == key {
		return s.prowlarr, nil
	}
	s.prowlarr = prowlarr.New(prowlarr.Options{BaseURL: r.url, APIKey: key, Version: s.version, Interval: s.searchInterval})
	s.prowlarrURL, s.prowlarrKey = r.url, key
	return s.prowlarr, nil
}

// TestResult is the outcome of a connection test. Code is empty on success,
// otherwise unauthorized, unreachable, not_found, refused or invalid; Message
// is the technical detail.
type TestResult struct {
	OK      bool   `json:"ok"`
	Code    string `json:"code,omitempty"`
	Message string `json:"message,omitempty"`
	Version string `json:"version,omitempty"`
	// Indexers and Enabled count Prowlarr's indexers.
	Indexers int `json:"indexers"`
	Enabled  int `json:"enabled"`
	// Notes are findings: category_missing, nzb_key_only, complete_folder_missing.
	Notes []string `json:"notes,omitempty"`
}

func failed(err error) TestResult {
	r := TestResult{Message: err.Error()}
	switch {
	case errors.Is(err, prowlarr.ErrUnauthorized), errors.Is(err, downloadclient.ErrAuth):
		r.Code = "unauthorized"
	case errors.Is(err, prowlarr.ErrNotProwlarr), errors.Is(err, downloadclient.ErrNotClient):
		r.Code = "not_found"
	case errors.Is(err, ErrNotConfigured):
		r.Code = "invalid"
	default:
		r.Code = "unreachable"
	}
	return r
}

// TestProwlarr checks the connection. Empty url or apiKey mean the stored ones,
// so the settings form can test without sending the key again. The stored key
// is used only for the stored address (same scheme, host and port); for
// another one it has to be entered.
func (s *Service) TestProwlarr(ctx context.Context, rawURL, apiKey string) (TestResult, error) {
	cur, err := s.prowlarrRow(ctx)
	if err != nil {
		return TestResult{}, err
	}
	if strings.TrimSpace(rawURL) == "" {
		rawURL = cur.url
	}
	if strings.TrimSpace(apiKey) == "" {
		if len(cur.enc) > 0 && !sameOrigin(rawURL, cur.url) {
			return TestResult{Code: "secret_required", Message: ErrSecretRequired.Error()}, nil
		}
		if apiKey, err = s.open(cur.enc, cur.keyID); err != nil {
			return failed(err), nil
		}
	}
	u, err := checkURL(rawURL)
	if err != nil || apiKey == "" {
		return TestResult{Code: "invalid", Message: "enter the address and the API key"}, nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	ix, err := prowlarr.New(prowlarr.Options{BaseURL: u, APIKey: apiKey, Version: s.version}).Indexers(ctx)
	if err != nil {
		return failed(err), nil
	}
	res := TestResult{OK: true, Indexers: len(ix)}
	for _, i := range ix {
		if i.Enable {
			res.Enabled++
		}
	}
	return res, nil
}

// ---- download clients ---------------------------------------------------------

// DownloadClient is a configured download client. The secret is never returned.
type DownloadClient struct {
	ID        int64  `json:"id"`
	Kind      string `json:"kind"`
	Name      string `json:"name"`
	URL       string `json:"url"`
	Username  string `json:"username"`
	SecretSet bool   `json:"secretSet"`
	Category  string `json:"category"`
	SavePath  string `json:"savePath"`
	// RemotePath and LocalPath map the folder the client reports to the one Fjolka sees; both empty = none.
	RemotePath string    `json:"remotePath"`
	LocalPath  string    `json:"localPath"`
	Enabled    bool      `json:"enabled"`
	Priority   int       `json:"priority"`
	CreatedAt  time.Time `json:"createdAt"`
	// Active is the number of downloads in progress at this client.
	Active int `json:"active"`
}

type clientRow struct {
	DownloadClient
	enc   []byte
	keyID string
}

const clientCols = `c.id, c.kind, c.name, c.url, c.username, c.secret_enc, c.key_id, c.category, c.save_path, c.remote_path, c.local_path, c.enabled, c.priority, c.created_at,
	(SELECT count(*) FROM downloads d WHERE d.client_id = c.id AND d.status IN ('queued', 'downloading'))`

func scanClient(row pgx.Row) (clientRow, error) {
	var c clientRow
	err := row.Scan(&c.ID, &c.Kind, &c.Name, &c.URL, &c.Username, &c.enc, &c.keyID, &c.Category, &c.SavePath, &c.RemotePath, &c.LocalPath, &c.Enabled, &c.Priority, &c.CreatedAt, &c.Active)
	c.SecretSet = len(c.enc) > 0
	return c, err
}

func (s *Service) clientRows(ctx context.Context, where string, args ...any) ([]clientRow, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+clientCols+` FROM download_clients c `+where+` ORDER BY c.priority, c.id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []clientRow
	for rows.Next() {
		c, err := scanClient(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DownloadClients lists the clients by priority.
func (s *Service) DownloadClients(ctx context.Context) ([]DownloadClient, error) {
	rows, err := s.clientRows(ctx, "")
	if err != nil {
		return nil, err
	}
	out := make([]DownloadClient, 0, len(rows))
	for _, r := range rows {
		out = append(out, r.DownloadClient)
	}
	return out, nil
}

func (s *Service) clientRow(ctx context.Context, id int64) (clientRow, error) {
	c, err := scanClient(s.pool.QueryRow(ctx, `SELECT `+clientCols+` FROM download_clients c WHERE c.id = $1`, id))
	if errors.Is(err, pgx.ErrNoRows) {
		return c, ErrNotFound
	}
	return c, err
}

// ClientInput creates or changes a client. On update, nil fields stay as
// they are; an empty Secret stays, ClearSecret removes it.
type ClientInput struct {
	Kind        *string `json:"kind"`
	Name        *string `json:"name"`
	URL         *string `json:"url"`
	Username    *string `json:"username"`
	Secret      *string `json:"secret"`
	ClearSecret bool    `json:"clearSecret"`
	Category    *string `json:"category"`
	SavePath    *string `json:"savePath"`
	RemotePath  *string `json:"remotePath"`
	LocalPath   *string `json:"localPath"`
	Enabled     *bool   `json:"enabled"`
	Priority    *int    `json:"priority"`
}

func (s *Service) mergeClient(in ClientInput, c clientRow) (clientRow, error) {
	var err error
	oldURL, hadSecret := c.URL, len(c.enc) > 0
	if in.Kind != nil {
		c.Kind = *in.Kind
	}
	if in.Name != nil {
		c.Name = strings.TrimSpace(*in.Name)
	}
	if in.URL != nil {
		c.URL = strings.TrimSpace(*in.URL)
	}
	if in.Username != nil {
		c.Username = strings.TrimSpace(*in.Username)
	}
	if in.Category != nil {
		c.Category = strings.TrimSpace(*in.Category)
	}
	if in.SavePath != nil {
		c.SavePath = strings.TrimSpace(*in.SavePath)
	}
	if in.RemotePath != nil {
		c.RemotePath = cleanMapPath(*in.RemotePath)
	}
	if in.LocalPath != nil {
		c.LocalPath = cleanMapPath(*in.LocalPath)
	}
	if in.Enabled != nil {
		c.Enabled = *in.Enabled
	}
	if in.Priority != nil {
		c.Priority = *in.Priority
	}
	switch {
	case !downloadclient.ValidKind(c.Kind):
		return c, ErrBadConfig("unknown kind of client")
	case c.Name == "" || len([]rune(c.Name)) > 60:
		return c, ErrBadConfig("name must be 1 to 60 characters")
	case len([]rune(c.Category)) > 60 || len([]rune(c.Username)) > 100 || len([]rune(c.SavePath)) > 300:
		return c, ErrBadConfig("a value is too long")
	case c.Priority < 1 || c.Priority > 99:
		return c, ErrBadConfig("priority must be between 1 and 99")
	case (c.RemotePath == "") != (c.LocalPath == ""):
		return c, ErrBadConfig("enter both paths of the path mapping, or none")
	case len(c.RemotePath) > 300 || len(c.LocalPath) > 300:
		return c, ErrBadConfig("a value is too long")
	case c.LocalPath != "" && !filepath.IsAbs(c.LocalPath):
		return c, ErrBadConfig("the path in Fjolka must start with /")
	}
	if c.LocalPath != "" {
		if _, err = within(s.downloadsDirs, c.LocalPath); err != nil {
			return c, s.outside(err)
		}
	}
	if c.URL, err = checkURL(c.URL); err != nil {
		return c, err
	}
	if c.Kind == downloadclient.KindSABnzbd {
		// SavePath is the completed folder as Fjolka sees it; only an NZB key needs it.
		c.Username = ""
		if c.SavePath != "" {
			if !filepath.IsAbs(c.SavePath) {
				return c, ErrBadConfig("the completed folder must start with /")
			}
			if _, err = within(s.downloadsDirs, c.SavePath); err != nil {
				return c, s.outside(err)
			}
		}
	}
	// The stored secret goes only to the address it was saved for.
	if hadSecret && !in.ClearSecret && (in.Secret == nil || *in.Secret == "") && !sameOrigin(oldURL, c.URL) {
		return c, ErrSecretRequired
	}
	switch {
	case in.ClearSecret:
		c.enc, c.keyID, c.SecretSet = nil, "", false
	case in.Secret != nil && *in.Secret != "":
		if c.enc, c.keyID, err = s.seal(*in.Secret); err != nil {
			return c, err
		}
		c.SecretSet = true
	}
	return c, nil
}

// CreateDownloadClient adds a client.
func (s *Service) CreateDownloadClient(ctx context.Context, in ClientInput) (DownloadClient, error) {
	c, err := s.mergeClient(in, clientRow{DownloadClient: DownloadClient{Enabled: true, Priority: 1, Category: "fjolka"}})
	if err != nil {
		return DownloadClient{}, err
	}
	var id int64
	err = s.pool.QueryRow(ctx, `
		INSERT INTO download_clients (kind, name, url, username, secret_enc, key_id, category, save_path, remote_path, local_path, enabled, priority)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`,
		c.Kind, c.Name, c.URL, c.Username, c.enc, c.keyID, c.Category, c.SavePath, c.RemotePath, c.LocalPath, c.Enabled, c.Priority).Scan(&id)
	if isUnique(err) {
		return DownloadClient{}, ErrDuplicateName
	}
	if err != nil {
		return DownloadClient{}, err
	}
	s.Kick()
	r, err := s.clientRow(ctx, id)
	return r.DownloadClient, err
}

// UpdateDownloadClient changes a client.
func (s *Service) UpdateDownloadClient(ctx context.Context, id int64, in ClientInput) (DownloadClient, error) {
	cur, err := s.clientRow(ctx, id)
	if err != nil {
		return DownloadClient{}, err
	}
	if in.Kind != nil && *in.Kind != cur.Kind {
		return DownloadClient{}, ErrBadConfig("the kind of a client can't change")
	}
	c, err := s.mergeClient(in, cur)
	if err != nil {
		return DownloadClient{}, err
	}
	_, err = s.pool.Exec(ctx, `
		UPDATE download_clients SET name = $2, url = $3, username = $4, secret_enc = $5, key_id = $6, category = $7,
		       save_path = $8, remote_path = $9, local_path = $10, enabled = $11, priority = $12 WHERE id = $1`,
		id, c.Name, c.URL, c.Username, c.enc, c.keyID, c.Category, c.SavePath, c.RemotePath, c.LocalPath, c.Enabled, c.Priority)
	if isUnique(err) {
		return DownloadClient{}, ErrDuplicateName
	}
	if err != nil {
		return DownloadClient{}, err
	}
	s.Kick()
	r, err := s.clientRow(ctx, id)
	return r.DownloadClient, err
}

// DeleteDownloadClient removes a client. Downloads that were sent to it
// stay in the history; active ones fail on the next check.
func (s *Service) DeleteDownloadClient(ctx context.Context, id int64) error {
	tag, err := s.pool.Exec(ctx, `DELETE FROM download_clients WHERE id = $1`, id)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

// outside turns a refused path into the error the API reports.
func (s *Service) outside(err error) error {
	if errors.Is(err, ErrNoDownloadsDir) {
		return ErrOutsideDownloads{}
	}
	return err
}

// cleanMapPath trims a path of the path mapping: no spaces around it, no
// trailing slash (except for the root).
func cleanMapPath(p string) string {
	p = strings.TrimSpace(p)
	if len(p) > 1 {
		p = strings.TrimRight(p, "/\\")
		if p == "" {
			p = "/"
		}
	}
	return p
}

// mappedPathNotes checks the folder of a path mapping as Fjolka sees it: it
// has to exist and be readable, or the importer will not find finished downloads.
func (s *Service) mappedPathNotes(local string) []string {
	if local == "" {
		return nil
	}
	if !filepath.IsAbs(local) {
		return []string{NoteLocalPathMissing}
	}
	root, rel, err := withinRoot(s.downloadsDirs, local)
	if err != nil {
		return []string{NoteOutsideDownloads}
	}
	r, err := os.OpenRoot(root)
	if err != nil {
		return []string{NoteLocalPathMissing}
	}
	defer r.Close()
	fi, err := r.Stat(rel)
	if err != nil || !fi.IsDir() {
		return []string{NoteLocalPathMissing}
	}
	d, err := r.Open(rel)
	if err != nil {
		return []string{NoteLocalPathUnreadable}
	}
	defer d.Close()
	if _, err := d.ReadDir(1); err != nil && !errors.Is(err, io.EOF) {
		return []string{NoteLocalPathUnreadable}
	}
	return nil
}

// completeFolderNotes checks the completed folder of a SABnzbd with an NZB key.
func (s *Service) completeFolderNotes(dir string) []string {
	if dir == "" {
		return []string{NoteCompleteFolderMissing}
	}
	var out []string
	for _, n := range s.mappedPathNotes(dir) {
		switch n {
		case NoteLocalPathMissing:
			n = NoteCompleteFolderMissing
		case NoteLocalPathUnreadable:
			n = NoteCompleteFolderUnreadable
		}
		out = append(out, n)
	}
	return out
}

// Findings of a connection test about the completed folder (NZB key).
const (
	NoteCompleteFolderMissing    = "complete_folder_missing"
	NoteCompleteFolderUnreadable = "complete_folder_unreadable"
)

// Findings of a connection test about the path mapping.
const (
	NoteLocalPathMissing    = "local_path_missing"
	NoteLocalPathUnreadable = "local_path_unreadable"
	NoteOutsideDownloads    = "outside_downloads"
)

// connect builds the API client for a stored client.
func (s *Service) connect(c clientRow) (downloadclient.Client, error) {
	secret, err := s.open(c.enc, c.keyID)
	if err != nil {
		return nil, err
	}
	return downloadclient.New(downloadclient.Config{
		Kind: c.Kind, URL: c.URL, Username: c.Username, Secret: secret, Category: c.Category, Timeout: s.clientTimeout,
	})
}

// TestDownloadClient checks a connection. With id set, fields that are empty
// (the secret, usually) come from the stored client, so the edit form can
// test without the secret being sent again.
func (s *Service) TestDownloadClient(ctx context.Context, id int64, in ClientInput) (TestResult, error) {
	cur := clientRow{DownloadClient: DownloadClient{Enabled: true, Priority: 1, Category: "fjolka"}}
	if id != 0 {
		var err error
		if cur, err = s.clientRow(ctx, id); err != nil {
			return TestResult{}, err
		}
	}
	if in.Name == nil || strings.TrimSpace(*in.Name) == "" {
		n := cur.Name
		if n == "" {
			n = "test"
		}
		in.Name = &n
	}
	c, err := s.mergeClient(in, cur)
	var od ErrOutsideDownloads
	if errors.As(err, &od) {
		return TestResult{Code: "outside_downloads", Message: strings.Join(s.downloadsDirs, ", ")}, nil
	}
	if errors.Is(err, ErrSecretRequired) {
		return TestResult{Code: "secret_required", Message: err.Error()}, nil
	}
	if err != nil {
		var bc ErrBadConfig
		if errors.As(err, &bc) {
			return TestResult{Code: "invalid", Message: bc.Error()}, nil
		}
		return failed(err), nil
	}
	cl, err := s.connect(c)
	if err != nil {
		return failed(err), nil
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	info, err := cl.Test(ctx)
	if err != nil {
		return failed(err), nil
	}
	notes := append(slices.Clone(info.Notes), s.mappedPathNotes(c.LocalPath)...)
	if slices.Contains(info.Notes, downloadclient.NoteNZBKeyOnly) {
		// Finished downloads are found in the completed folder.
		notes = append(notes, s.completeFolderNotes(c.SavePath)...)
	} else if c.Kind == downloadclient.KindQBittorrent && c.RemotePath == "" && c.SavePath != "" {
		// No mapping: the importer reads the path of the client as it is.
		if _, err := within(s.downloadsDirs, c.SavePath); err != nil {
			notes = append(notes, NoteOutsideDownloads)
		}
	}
	return TestResult{OK: true, Version: info.Version, Notes: notes}, nil
}

// enabledClients lists the enabled clients for a protocol by priority.
func (s *Service) enabledClients(ctx context.Context, protocol string) ([]clientRow, error) {
	kind := downloadclient.KindQBittorrent
	if protocol == "usenet" {
		kind = downloadclient.KindSABnzbd
	}
	return s.clientRows(ctx, `WHERE c.enabled AND c.kind = $1`, kind)
}

// Configured reports whether searching can work: Prowlarr is set up and a
// download client is enabled.
func (s *Service) Configured(ctx context.Context) (bool, error) {
	r, err := s.prowlarrRow(ctx)
	if err != nil || !r.enabled || r.url == "" || len(r.enc) == 0 {
		return false, err
	}
	var n int
	err = s.pool.QueryRow(ctx, `SELECT count(*) FROM download_clients WHERE enabled`).Scan(&n)
	return n > 0, err
}
