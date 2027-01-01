package downloadclient

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"maps"
	"mime/multipart"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
)

// SABnzbd uses the HTTP API at /api with mode=..., apikey=... and output=json.
type SABnzbd struct {
	cfg  Config
	http *http.Client

	mu  sync.Mutex
	key keyKind
}

// keyKind is what SABnzbd says about the key: the full API key, or the NZB
// key that may only add downloads.
type keyKind int

const (
	keyUnknown keyKind = iota
	keyAPI
	keyNZB
	keyBad
)

func newSABnzbd(c Config) *SABnzbd {
	return &SABnzbd{cfg: c, http: &http.Client{Timeout: c.Timeout, CheckRedirect: noRedirect}}
}

// call runs one API call and decodes the JSON answer. SABnzbd reports errors
// as {"status": false, "error": "..."}, mostly with status 200.
func (s *SABnzbd) call(ctx context.Context, params url.Values, file []byte, out any) error {
	params.Set("apikey", s.cfg.Secret)
	return s.do(ctx, params, file, out)
}

func (s *SABnzbd) do(ctx context.Context, params url.Values, file []byte, out any) error {
	params.Set("output", "json")
	var body io.Reader
	method := http.MethodGet
	contentType := ""
	if file != nil {
		var buf bytes.Buffer
		w := multipart.NewWriter(&buf)
		fw, err := w.CreateFormFile("name", params.Get("nzbname")+".nzb")
		if err != nil {
			return err
		}
		_, _ = fw.Write(file)
		_ = w.Close()
		body, method, contentType = &buf, http.MethodPost, w.FormDataContentType()
	}
	req, err := http.NewRequestWithContext(ctx, method, s.cfg.URL+"/api?"+params.Encode(), body)
	if err != nil {
		return err
	}
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	res, err := s.http.Do(req)
	if err != nil {
		return cleanError(err)
	}
	defer res.Body.Close()
	raw, _ := io.ReadAll(io.LimitReader(res.Body, 64<<20))
	if res.StatusCode == http.StatusUnauthorized || res.StatusCode == http.StatusForbidden {
		return ErrAuth
	}
	if res.StatusCode != http.StatusOK {
		return httpError(res)
	}
	var probe struct {
		Status any    `json:"status"`
		Error  string `json:"error"`
	}
	if err := json.Unmarshal(raw, &probe); err != nil {
		return ErrNotClient
	}
	if probe.Error != "" {
		if strings.Contains(strings.ToLower(probe.Error), "api key") {
			return ErrAuth
		}
		return errors.New(probe.Error)
	}
	if out == nil {
		return nil
	}
	if err := json.Unmarshal(raw, out); err != nil {
		return ErrNotClient
	}
	return nil
}

// keyType asks SABnzbd what kind of key this is (mode=auth, which needs no
// key to ask). Older versions don't know the mode; then the key counts as the
// full one and the calls that need it decide. An empty key is never sent,
// SABnzbd would call it a valid API key when none is required. The answer is
// kept for the life of the client.
func (s *SABnzbd) keyType(ctx context.Context) (keyKind, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.key != keyUnknown {
		return s.key, nil
	}
	if s.cfg.Secret == "" {
		return keyBad, nil
	}
	var a struct {
		Auth string `json:"auth"`
	}
	err := s.do(ctx, url.Values{"mode": {"auth"}, "key": {s.cfg.Secret}}, nil, &a)
	if err != nil {
		if ctx.Err() != nil {
			return keyUnknown, ctx.Err()
		}
		return keyAPI, nil // not cached: the next call asks again
	}
	switch strings.ToLower(a.Auth) {
	case "nzbkey":
		s.key = keyNZB
	case "badkey":
		s.key = keyBad
	default:
		s.key = keyAPI
	}
	return s.key, nil
}

func (s *SABnzbd) Test(ctx context.Context) (Info, error) {
	// version needs no API key, so the key is checked with a call that does.
	var v struct {
		Version string `json:"version"`
	}
	if err := s.call(ctx, url.Values{"mode": {"version"}}, nil, &v); err != nil {
		return Info{}, err
	}
	if v.Version == "" {
		return Info{}, ErrNotClient
	}
	kind, err := s.keyType(ctx)
	if err != nil {
		return Info{}, err
	}
	switch kind {
	case keyBad:
		return Info{}, ErrAuth
	case keyNZB:
		// The NZB key can only add downloads: no categories, no queue.
		return Info{Version: v.Version, Notes: []string{NoteNZBKeyOnly}}, nil
	}
	var c struct {
		Categories []string `json:"categories"`
	}
	if err := s.call(ctx, url.Values{"mode": {"get_cats"}}, nil, &c); err != nil {
		return Info{}, err
	}
	info := Info{Version: v.Version}
	if s.cfg.Category != "" {
		found := false
		for _, name := range c.Categories {
			found = found || strings.EqualFold(name, s.cfg.Category)
		}
		if !found {
			info.Notes = append(info.Notes, NoteCategoryMissing)
		}
	}
	return info, nil
}

func (s *SABnzbd) Add(ctx context.Context, r AddRequest) (string, error) {
	p := url.Values{"nzbname": {r.Title}}
	if r.Category != "" {
		p.Set("cat", r.Category)
	}
	if len(r.File) == 0 {
		return "", errors.New("nothing to add")
	}
	p.Set("mode", "addfile")
	var out struct {
		Status bool     `json:"status"`
		IDs    []string `json:"nzo_ids"`
	}
	if err := s.call(ctx, p, r.File, &out); err != nil {
		return "", err
	}
	if !out.Status || len(out.IDs) == 0 {
		return "", ErrRefused
	}
	return out.IDs[0], nil
}

// The labels SABnzbd gives a job it paused as a duplicate, and the messages of
// one it failed for that reason, in all of its languages. "ALTERNATIVE" is not
// among them: SABnzbd resumes those itself.
var (
	sabDuplicateLabels = []string{"DUPLICATE", "*重复*", "DOUBLON", "DUBBEL", "DUBLETT", "DUPLICADO", "DUPLICAT", "DUPLICATO",
		"DUPLIKAT", "DUPLIKERE", "DUPLIKÁT", "KAKSOISKAPPALE", "YİNELENMİŞ", "ДУПЛИКАТ", "ПОВТОР", "כפול"}
	sabDuplicateFailures = []string{"Duplicate NZB", "Doppelte NZB", "Dubbele download", "Dublet NZB", "Duplicar NZB", "Duplikátní NZB",
		"Dupliquer NZB", "NZB duplicat", "NZB duplicato", "NZB כפול", "Yinelenmiş NZB", "重复的 NZB 文件"}
)

func inList(list []string, s string) bool {
	s = strings.TrimSpace(s)
	return slices.ContainsFunc(list, func(x string) bool { return strings.EqualFold(x, s) })
}

type sabSlot struct {
	ID         string `json:"nzo_id"`
	Filename   string `json:"filename"`
	Name       string `json:"name"`
	Status     string `json:"status"`
	Percentage string `json:"percentage"`
	MB         string `json:"mb"`
	MBLeft     string `json:"mbleft"`
	TimeLeft   string `json:"timeleft"`
	Storage    string `json:"storage"`
	FailMsg    string `json:"fail_message"`
	Bytes      int64  `json:"bytes"`
	// Labels of a queue job; may be missing.
	Labels []string `json:"labels"`
}

// List reports ErrAddOnly with an NZB key: SABnzbd answers neither queue nor history then.
func (s *SABnzbd) List(ctx context.Context, f Query) ([]Item, error) {
	if kind, err := s.keyType(ctx); err != nil {
		return nil, err
	} else if kind == keyNZB {
		return nil, ErrAddOnly
	}
	p := url.Values{"mode": {"queue"}}
	if len(f.Refs) > 0 {
		p.Set("nzo_ids", strings.Join(f.Refs, ","))
	}
	var q struct {
		Queue struct {
			Slots    []sabSlot `json:"slots"`
			KBPerSec string    `json:"kbpersec"`
		} `json:"queue"`
	}
	if err := s.call(ctx, p, nil, &q); err != nil {
		return nil, err
	}
	var items []Item
	speed := int64(atof(q.Queue.KBPerSec) * 1024)
	for _, sl := range q.Queue.Slots {
		it := Item{Ref: sl.ID, Name: sl.Filename, ETA: parseClock(sl.TimeLeft)}
		it.Progress = clamp01(atof(sl.Percentage) / 100)
		it.Size = int64(atof(sl.MB) * 1024 * 1024)
		it.Duplicate = strings.EqualFold(sl.Status, "paused") &&
			slices.ContainsFunc(sl.Labels, func(l string) bool { return inList(sabDuplicateLabels, l) })
		switch strings.ToLower(sl.Status) {
		case "queued", "paused", "propagating", "grabbing":
			it.State = Queued
		default:
			it.State = Downloading
			if strings.EqualFold(sl.Status, "downloading") {
				it.Speed, speed = speed, 0
			}
		}
		items = append(items, it)
	}

	h := url.Values{"mode": {"history"}, "limit": {"100"}}
	if len(f.Refs) > 0 {
		h.Set("nzo_ids", strings.Join(f.Refs, ","))
	} else if f.Category != "" {
		h.Set("cat", f.Category)
	}
	slots, err := s.historySlots(ctx, h)
	if err != nil {
		return nil, err
	}
	for _, sl := range slots {
		items = append(items, historyItem(sl))
	}
	archived, err := s.listArchived(ctx, f.Refs, items)
	if err != nil {
		return nil, err
	}
	return append(items, archived...), nil
}

// listArchived looks for the refs that are neither in the queue nor in the
// history in the history archive, where SABnzbd may move jobs on its own (its
// history retention). Versions before 4.3 ignore the parameter.
func (s *SABnzbd) listArchived(ctx context.Context, refs []string, found []Item) ([]Item, error) {
	missing := map[string]bool{}
	for _, r := range refs {
		missing[r] = true
	}
	for _, it := range found {
		delete(missing, it.Ref)
	}
	if len(missing) == 0 {
		return nil, nil
	}
	ids := slices.Sorted(maps.Keys(missing))
	slots, err := s.historySlots(ctx, url.Values{"mode": {"history"}, "archive": {"1"},
		"limit": {strconv.Itoa(max(100, len(ids)))}, "nzo_ids": {strings.Join(ids, ",")}})
	if err != nil {
		return nil, err
	}
	var items []Item
	for _, sl := range slots {
		if missing[sl.ID] {
			delete(missing, sl.ID)
			items = append(items, historyItem(sl))
		}
	}
	return items, nil
}

func (s *SABnzbd) historySlots(ctx context.Context, params url.Values) ([]sabSlot, error) {
	var hist struct {
		History struct {
			Slots []sabSlot `json:"slots"`
		} `json:"history"`
	}
	if err := s.call(ctx, params, nil, &hist); err != nil {
		return nil, err
	}
	return hist.History.Slots, nil
}

// historyItem is a job of the history, finished or still in post-processing.
func historyItem(sl sabSlot) Item {
	it := Item{Ref: sl.ID, Name: sl.Name, Size: sl.Bytes, ETA: -1, Speed: 0}
	switch strings.ToLower(sl.Status) {
	case "completed":
		it.State, it.Progress, it.Path, it.ETA = Completed, 1, sl.Storage, 0
	case "failed":
		it.State, it.Error = Failed, sl.FailMsg
		it.Duplicate = inList(sabDuplicateFailures, sl.FailMsg)
		if it.Error == "" {
			it.Error = "failed"
		}
	default: // queued for post-processing, verifying, repairing, extracting, moving ...
		it.State, it.Progress = Downloading, 0.99
	}
	return it
}

// Resume lets a paused job go on. For a job paused as a duplicate SABnzbd
// then drops the label, so a later pause by hand is respected. Nothing happens
// with an NZB key.
func (s *SABnzbd) Resume(ctx context.Context, ref string) error {
	if kind, err := s.keyType(ctx); err != nil {
		return err
	} else if kind == keyNZB {
		return nil
	}
	return s.call(ctx, url.Values{"mode": {"queue"}, "name": {"resume"}, "value": {ref}}, nil, nil)
}

// Remove does nothing with an NZB key, which may not delete. It reports
// ErrStillThere when SABnzbd still lists the job afterwards.
func (s *SABnzbd) Remove(ctx context.Context, ref string, opts RemoveOptions) error {
	if kind, err := s.keyType(ctx); err != nil {
		return err
	} else if kind == keyNZB {
		return nil
	}
	del := "0"
	if opts.DeleteFiles {
		del = "1"
	}
	var firstErr error
	for _, mode := range []string{"queue", "history"} {
		p := url.Values{"mode": {mode}, "name": {"delete"}, "value": {ref}, "del_files": {del}}
		if mode == "history" && opts.PurgeHistory {
			// Versions before 4.3 have no archive and ignore the parameter.
			p.Set("archive", "0")
		}
		err := s.call(ctx, p, nil, nil)
		if err != nil && firstErr == nil {
			firstErr = err
		}
	}
	if firstErr != nil {
		return firstErr
	}
	return s.checkRemoved(ctx, ref, opts.PurgeHistory)
}

// checkRemoved asks the history whether the job is gone: a deletion during
// post-processing is answered with success but does nothing. Only a permanent
// deletion has to be gone from the archive too.
func (s *SABnzbd) checkRemoved(ctx context.Context, ref string, purged bool) error {
	archives := []string{""}
	if purged {
		archives = append(archives, "1")
	}
	for _, archive := range archives {
		p := url.Values{"mode": {"history"}, "nzo_ids": {ref}}
		if archive != "" {
			p.Set("archive", archive)
		}
		slots, err := s.historySlots(ctx, p)
		if err != nil {
			return err
		}
		if slices.ContainsFunc(slots, func(sl sabSlot) bool { return sl.ID == ref }) {
			return ErrStillThere
		}
	}
	return nil
}

func atof(s string) float64 {
	f, _ := strconv.ParseFloat(strings.TrimSpace(s), 64)
	return f
}

func clamp01(f float64) float64 {
	return min(1, max(0, f))
}

// parseClock reads "H:MM:SS", "MM:SS" or "D:HH:MM:SS" into seconds, -1 when unreadable.
func parseClock(s string) int64 {
	parts := strings.Split(strings.TrimSpace(s), ":")
	if len(parts) < 2 || len(parts) > 4 {
		return -1
	}
	mult := []int64{1, 60, 3600, 86400}
	var n int64
	for i, p := range parts {
		v, err := strconv.ParseInt(p, 10, 64)
		if err != nil || v < 0 {
			return -1
		}
		n += v * mult[len(parts)-1-i]
	}
	return n
}
