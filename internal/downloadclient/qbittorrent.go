package downloadclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/cookiejar"
	"net/url"
	"strings"
	"sync"
)

// QBittorrent uses the WebUI API v2: a cookie (SID) from auth/login, torrents/add,
// torrents/info and torrents/delete.
type QBittorrent struct {
	cfg  Config
	http *http.Client
	mu   sync.Mutex // one login at a time
}

func newQBittorrent(c Config) *QBittorrent {
	jar, _ := cookiejar.New(nil)
	return &QBittorrent{cfg: c, http: &http.Client{Timeout: c.Timeout, Jar: jar, CheckRedirect: noRedirect}}
}

// login gets the session cookie. qBittorrent answers 200 with "Ok." or
// "Fails." (403 when the IP is banned after too many attempts).
func (q *QBittorrent) login(ctx context.Context) error {
	form := url.Values{"username": {q.cfg.Username}, "password": {q.cfg.Secret}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, q.cfg.URL+"/api/v2/auth/login", strings.NewReader(form.Encode()))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	// qBittorrent checks Referer or Origin against the host (CSRF protection).
	req.Header.Set("Referer", q.cfg.URL)
	res, err := q.http.Do(req)
	if err != nil {
		return cleanError(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(res.Body, 1024))
	switch {
	case res.StatusCode == http.StatusForbidden:
		return fmt.Errorf("%w: too many failed attempts, the address is banned for a while", ErrAuth)
	case res.StatusCode == http.StatusNotFound:
		return ErrNotClient
	case res.StatusCode != http.StatusOK:
		return httpError(res)
	case strings.TrimSpace(string(body)) != "Ok.":
		if strings.Contains(string(body), "Fails") {
			return ErrAuth
		}
		return ErrNotClient
	}
	return nil
}

// do sends a request with the session cookie and logs in again when the
// session is gone (403).
func (q *QBittorrent) do(ctx context.Context, method, path, contentType string, body []byte) (*http.Response, error) {
	send := func() (*http.Response, error) {
		req, err := http.NewRequestWithContext(ctx, method, q.cfg.URL+path, bytes.NewReader(body))
		if err != nil {
			return nil, err
		}
		if contentType != "" {
			req.Header.Set("Content-Type", contentType)
		}
		req.Header.Set("Referer", q.cfg.URL)
		res, err := q.http.Do(req)
		if err != nil {
			return nil, cleanError(err)
		}
		return res, nil
	}
	res, err := send()
	if err != nil {
		return nil, err
	}
	if res.StatusCode != http.StatusForbidden && res.StatusCode != http.StatusUnauthorized {
		return res, nil
	}
	res.Body.Close()
	q.mu.Lock()
	err = q.login(ctx)
	q.mu.Unlock()
	if err != nil {
		return nil, err
	}
	return send()
}

func (q *QBittorrent) text(ctx context.Context, method, path, contentType string, body []byte) (string, error) {
	res, err := q.do(ctx, method, path, contentType, body)
	if err != nil {
		return "", err
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode != http.StatusOK {
		return "", httpError(res)
	}
	return strings.TrimSpace(string(b)), nil
}

func (q *QBittorrent) Test(ctx context.Context) (Info, error) {
	v, err := q.text(ctx, http.MethodGet, "/api/v2/app/version", "", nil)
	if err != nil {
		return Info{}, err
	}
	if !strings.HasPrefix(v, "v") && !strings.HasPrefix(v, "4") && !strings.HasPrefix(v, "5") {
		return Info{}, ErrNotClient
	}
	return Info{Version: strings.TrimPrefix(v, "v")}, nil
}

func (q *QBittorrent) Add(ctx context.Context, r AddRequest) (string, error) {
	hash := strings.ToLower(r.InfoHash)
	var buf bytes.Buffer
	w := multipart.NewWriter(&buf)
	switch {
	case len(r.File) > 0:
		if h, err := TorrentHash(r.File); err == nil {
			hash = h
		}
		fw, err := w.CreateFormFile("torrents", "release.torrent")
		if err != nil {
			return "", err
		}
		_, _ = fw.Write(r.File)
	case r.Magnet != "":
		if h := MagnetHash(r.Magnet); h != "" {
			hash = h
		}
		_ = w.WriteField("urls", r.Magnet)
	default:
		return "", errors.New("nothing to add")
	}
	if r.Category != "" {
		_ = w.WriteField("category", r.Category)
	}
	if r.SavePath != "" {
		_ = w.WriteField("savepath", r.SavePath)
	}
	if r.Tag != "" {
		_ = w.WriteField("tags", r.Tag)
	}
	if err := w.Close(); err != nil {
		return "", err
	}
	out, err := q.text(ctx, http.MethodPost, "/api/v2/torrents/add", w.FormDataContentType(), buf.Bytes())
	if err != nil {
		return "", err
	}
	if out != "" && !strings.EqualFold(out, "Ok.") {
		// "Fails." also means the torrent is in the client already.
		if hash != "" {
			if items, err := q.List(ctx, Query{Refs: []string{hash}}); err == nil && len(items) > 0 {
				return hash, nil
			}
		}
		return "", ErrRefused
	}
	return hash, nil
}

type qbTorrent struct {
	Hash       string  `json:"hash"`
	Name       string  `json:"name"`
	State      string  `json:"state"`
	Progress   float64 `json:"progress"`
	Size       int64   `json:"size"`
	AmountLeft int64   `json:"amount_left"`
	DLSpeed    int64   `json:"dlspeed"`
	ETA        int64   `json:"eta"`
	SavePath   string  `json:"save_path"`
	Content    string  `json:"content_path"`
	Tags       string  `json:"tags"`
	Category   string  `json:"category"`
}

func (q *QBittorrent) List(ctx context.Context, f Query) ([]Item, error) {
	v := url.Values{}
	if f.Category != "" {
		v.Set("category", f.Category)
	}
	if len(f.Refs) > 0 {
		v.Set("hashes", strings.Join(f.Refs, "|"))
	}
	res, err := q.do(ctx, http.MethodGet, "/api/v2/torrents/info?"+v.Encode(), "", nil)
	if err != nil {
		return nil, err
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, httpError(res)
	}
	var list []qbTorrent
	if err := json.NewDecoder(io.LimitReader(res.Body, 64<<20)).Decode(&list); err != nil {
		return nil, ErrNotClient
	}
	items := make([]Item, 0, len(list))
	for _, t := range list {
		it := Item{
			Ref: strings.ToLower(t.Hash), Name: t.Name, Progress: t.Progress, Size: t.Size, Speed: t.DLSpeed,
			ETA: t.ETA, Path: t.Content,
		}
		if it.ETA >= 8640000 || it.ETA < 0 {
			it.ETA = -1
		}
		if it.Path == "" && t.SavePath != "" {
			it.Path = strings.TrimRight(t.SavePath, "/") + "/" + t.Name
		}
		for _, tag := range strings.Split(t.Tags, ",") {
			if tag = strings.TrimSpace(tag); tag != "" {
				it.Tags = append(it.Tags, tag)
			}
		}
		it.State = qbState(t.State)
		if it.State == Failed {
			it.Error = t.State
		}
		if it.State == Completed {
			it.Progress, it.ETA, it.Speed = 1, 0, 0
		}
		items = append(items, it)
	}
	return items, nil
}

// qbState maps qBittorrent's torrent states (the 4.x names and the 5.x
// "stopped" ones) to ours.
func qbState(s string) State {
	switch s {
	case "error", "missingFiles":
		return Failed
	case "uploading", "stalledUP", "pausedUP", "stoppedUP", "queuedUP", "forcedUP", "checkingUP":
		return Completed
	case "queuedDL":
		return Queued
	}
	return Downloading
}

// Remove deletes the torrent; there is no history to purge.
func (q *QBittorrent) Remove(ctx context.Context, ref string, opts RemoveOptions) error {
	form := url.Values{"hashes": {ref}, "deleteFiles": {fmt.Sprint(opts.DeleteFiles)}}
	_, err := q.text(ctx, http.MethodPost, "/api/v2/torrents/delete", "application/x-www-form-urlencoded", []byte(form.Encode()))
	return err
}
