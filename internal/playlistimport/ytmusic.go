package playlistimport

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// YTMusic reads public YouTube Music (and YouTube) playlists through
// YouTube's unofficial InnerTube endpoint, the one the web player of
// music.youtube.com itself uses (https://music.youtube.com/youtubei/v1/browse,
// client WEB_REMIX). There is no official API for this. The request and the
// paths of the answer follow the open source library ytmusicapi
// (get_playlist); both can change without notice, so the parser only reads
// what it needs and treats everything else as optional.
type YTMusic struct {
	base string
	f    *fetcher
	now  func() time.Time
	// archives holds the Takeout uploads of people (set by the Service).
	archives ArchiveStore
}

// DefaultYTMusicURL is the YouTube Music web player.
const DefaultYTMusicURL = "https://music.youtube.com"

// NewYTMusic returns the YouTube Music provider; o.YTMusicURL overrides the address.
func NewYTMusic(o ProviderOptions) *YTMusic {
	y := &YTMusic{base: strings.TrimRight(o.YTMusicURL, "/"), now: time.Now}
	if y.base == "" {
		y.base = DefaultYTMusicURL
	}
	y.f = newFetcher(nil)
	return y
}

func (y *YTMusic) ID() string   { return "ytmusic" }
func (y *YTMusic) Name() string { return "YouTube Music" }
func (y *YTMusic) Example() string {
	return "https://music.youtube.com/playlist?list=PLxxxxxxxxxxxxxxxx"
}

var ytListID = regexp.MustCompile(`^[A-Za-z0-9_-]{13,64}$`)

// Parse recognises music.youtube.com/playlist?list=..., youtube.com/playlist?list=...,
// watch links and youtu.be links that carry list=... (a playlist of YouTube
// works the same). Personal lists (liked songs "LM", "LL", watch later) are not links of a playlist.
func (y *YTMusic) Parse(raw string) (string, bool) {
	u, ok := parseURL(raw)
	if !ok {
		return "", false
	}
	h := strings.ToLower(u.Hostname())
	switch h {
	case "music.youtube.com", "www.youtube.com", "youtube.com", "m.youtube.com", "youtu.be":
	default:
		return "", false
	}
	if h != "youtu.be" && u.Path != "/playlist" && u.Path != "/watch" {
		return "", false
	}
	id := strings.TrimPrefix(u.Query().Get("list"), "VL")
	if !ytListID.MatchString(id) {
		return "", false
	}
	return id, true
}

func (y *YTMusic) context() map[string]any {
	return map[string]any{"client": map[string]any{
		"clientName":    "WEB_REMIX",
		"clientVersion": "1." + y.now().UTC().Format("20060102") + ".01.00",
		"hl":            "en",
	}}
}

// post sends a request to an InnerTube endpoint ("browse", "search").
func (y *YTMusic) post(ctx context.Context, endpoint string, body map[string]any) (map[string]any, error) {
	body["context"] = y.context()
	raw, err := json.Marshal(body)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, y.base+"/youtubei/v1/"+endpoint+"?prettyPrint=false", bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", userAgent)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Origin", DefaultYTMusicURL)
	req.Header.Set("Accept", "*/*")
	res, _, code, err := y.f.do(req)
	if err != nil {
		return nil, err
	}
	if e := statusError(code); e != nil {
		return nil, e
	}
	var doc map[string]any
	if err := json.Unmarshal(res, &doc); err != nil {
		return nil, fmt.Errorf("%w: unreadable answer", ErrUnreachable)
	}
	return doc, nil
}

// Fetch reads the playlist, following the continuations.
func (y *YTMusic) Fetch(ctx context.Context, ref string) (Source, error) {
	if !ytListID.MatchString(ref) {
		return Source{}, ErrUnsupported
	}
	doc, err := y.post(ctx, "browse", map[string]any{"browseId": "VL" + ref})
	if err != nil {
		return Source{}, err
	}
	src, items, token, ok := parseYTFirstPage(doc)
	if !ok {
		return Source{}, ErrNotFound
	}
	src.URL = "https://music.youtube.com/playlist?list=" + url.QueryEscape(ref)
	src.Tracks = appendYTItems(src.Tracks, items)
	for page := 0; token != "" && page < maxPages && len(src.Tracks) < MaxTracks; page++ {
		doc, err := y.post(ctx, "browse", map[string]any{"continuation": token})
		if err != nil {
			return Source{}, err
		}
		next := nav(doc, "onResponseReceivedActions", 0, "appendContinuationItemsAction", "continuationItems")
		list, _ := next.([]any)
		if len(list) == 0 {
			break
		}
		before := len(src.Tracks)
		src.Tracks = appendYTItems(src.Tracks, list)
		token = ytContinuationToken(list)
		if len(src.Tracks) == before {
			break
		}
	}
	if len(src.Tracks) > MaxTracks {
		src.Tracks, src.Truncated = src.Tracks[:MaxTracks], true
	}
	if len(src.Tracks) == 0 {
		return Source{}, ErrEmpty
	}
	return src, nil
}

// parseYTFirstPage reads title, description, cover, the first songs and the
// continuation token out of the answer for browseId "VL<playlist>".
func parseYTFirstPage(doc map[string]any) (src Source, items []any, token string, ok bool) {
	two := nav(doc, "contents", "twoColumnBrowseResultsRenderer")
	shelf, _ := nav(two, "secondaryContents", "sectionListRenderer", "contents", 0, "musicPlaylistShelfRenderer").(map[string]any)
	if shelf == nil {
		shelf = findKey(doc, "musicPlaylistShelfRenderer", 0)
	}
	if shelf == nil {
		return Source{}, nil, "", false
	}
	header, _ := nav(two, "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0, "musicResponsiveHeaderRenderer").(map[string]any)
	if header == nil {
		// Playlists of the person themselves have an editable header around it.
		header, _ = nav(two, "tabs", 0, "tabRenderer", "content", "sectionListRenderer", "contents", 0,
			"musicEditablePlaylistDetailHeaderRenderer", "header", "musicResponsiveHeaderRenderer").(map[string]any)
	}
	if header != nil {
		src.Name = runsText(nav(header, "title"))
		src.Description = runsText(nav(header, "description", "musicDescriptionShelfRenderer", "description"))
		src.ImageURL = lastThumbnail(nav(header, "thumbnail", "musicThumbnailRenderer", "thumbnail", "thumbnails"))
		if src.ImageURL == "" {
			src.ImageURL = lastThumbnail(nav(header, "thumbnail", "croppedSquareThumbnailRenderer", "thumbnail", "thumbnails"))
		}
	}
	items, _ = shelf["contents"].([]any)
	token = ytContinuationToken(items)
	return src, items, token, true
}

// ytContinuationToken finds the token in the last item of a list.
func ytContinuationToken(items []any) string {
	if len(items) == 0 {
		return ""
	}
	last := nav(items[len(items)-1], "continuationItemRenderer", "continuationEndpoint")
	if t, ok := nav(last, "continuationCommand", "token").(string); ok && t != "" {
		return t
	}
	cmds, _ := nav(last, "commandExecutorCommand", "commands").([]any)
	for _, c := range cmds {
		if t, ok := nav(c, "continuationCommand", "token").(string); ok && t != "" {
			return t
		}
	}
	return ""
}

func appendYTItems(out []SourceTrack, items []any) []SourceTrack {
	for _, it := range items {
		data, _ := nav(it, "musicResponsiveListItemRenderer").(map[string]any)
		if data == nil {
			continue
		}
		if t, ok := parseYTItem(data); ok {
			out = append(out, t)
		}
	}
	return out
}

var ytDuration = regexp.MustCompile(`^(?:\d+:)*\d+:\d{2}$`)

// parseYTItem reads one song row like ytmusicapi's parse_playlist_item.
func parseYTItem(data map[string]any) (SourceTrack, bool) {
	cols, _ := data["flexColumns"].([]any)
	available := str(data["musicItemRendererDisplayPolicy"]) != "MUSIC_ITEM_RENDERER_DISPLAY_POLICY_GREY_OUT"
	title, artist, album := -1, -1, -1
	if !available {
		title, artist, album = 0, 1, 2
	}
	unrecognized := -1
	var videoID string
	runsOf := func(i int) []any {
		if i < 0 || i >= len(cols) {
			return nil
		}
		r, _ := nav(cols[i], "musicResponsiveListItemFlexColumnRenderer", "text", "runs").([]any)
		return r
	}
	for i := range cols {
		runs := runsOf(i)
		if len(runs) == 0 {
			continue
		}
		ep := nav(runs[0], "navigationEndpoint")
		if ep == nil {
			text := str(nav(runs[0], "text"))
			if text != "" && !ytDuration.MatchString(text) && unrecognized < 0 {
				unrecognized = i
			}
			continue
		}
		if w, ok := nav(ep, "watchEndpoint").(map[string]any); ok {
			title = i
			videoID = str(w["videoId"])
			continue
		}
		switch str(nav(ep, "browseEndpoint", "browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType")) {
		case "MUSIC_PAGE_TYPE_ARTIST", "MUSIC_PAGE_TYPE_UNKNOWN":
			artist = i
		case "MUSIC_PAGE_TYPE_ALBUM", "MUSIC_PAGE_TYPE_AUDIOBOOK":
			album = i
		case "MUSIC_PAGE_TYPE_USER_CHANNEL":
			if artist < 0 {
				artist = i
			}
		case "MUSIC_PAGE_TYPE_NON_MUSIC_AUDIO_TRACK_PAGE":
			title = i
		}
	}
	if artist < 0 && unrecognized >= 0 {
		artist = unrecognized
	}
	if title < 0 {
		title = 0
	}
	t := SourceTrack{Title: runsText(map[string]any{"runs": runsOf(title)})}
	if t.Title == "" || t.Title == "Song deleted" || t.Title == "Video unavailable" {
		return SourceTrack{}, false
	}
	// Artists are the even runs; the others are separators (", ", " & ").
	for i, r := range runsOf(artist) {
		if i%2 == 0 {
			if name := strings.TrimSpace(strings.TrimSuffix(str(nav(r, "text")), " - Topic")); name != "" {
				t.Artists = append(t.Artists, name)
			}
		}
	}
	if album >= 0 {
		t.Album = runsText(map[string]any{"runs": runsOf(album)})
	}
	fixed, _ := data["fixedColumns"].([]any)
	if len(fixed) > 0 {
		txt := nav(fixed[0], "musicResponsiveListItemFixedColumnRenderer", "text")
		d := str(nav(txt, "simpleText"))
		if d == "" {
			d = str(nav(txt, "runs", 0, "text"))
		}
		t.DurationMs = parseClock(d) * 1000
	}
	t.Explicit = nav(data, "badges", 0, "musicInlineBadgeRenderer") != nil
	if v := str(nav(data, "overlay", "musicItemThumbnailOverlayRenderer", "content", "musicPlayButtonRenderer", "playNavigationEndpoint", "watchEndpoint", "videoId")); v != "" {
		videoID = v
	}
	t.ExternalID = videoID
	return t, true
}

// parseClock reads "3:25" or "1:02:03" as seconds; 0 if it is no time.
func parseClock(s string) int {
	if !ytDuration.MatchString(strings.TrimSpace(s)) {
		return 0
	}
	n := 0
	for _, p := range strings.Split(strings.TrimSpace(s), ":") {
		v, err := strconv.Atoi(p)
		if err != nil {
			return 0
		}
		n = n*60 + v
	}
	return n
}

// nav follows keys (string) and indexes (int) through decoded JSON; nil when
// something is missing.
func nav(v any, path ...any) any {
	for _, p := range path {
		switch k := p.(type) {
		case string:
			m, ok := v.(map[string]any)
			if !ok {
				return nil
			}
			v = m[k]
		case int:
			l, ok := v.([]any)
			if !ok || k < 0 || k >= len(l) {
				return nil
			}
			v = l[k]
		}
	}
	return v
}

// findKey returns the first object that is the value of key, anywhere below v.
func findKey(v any, key string, depth int) map[string]any {
	if depth > 14 {
		return nil
	}
	switch x := v.(type) {
	case map[string]any:
		if m, ok := x[key].(map[string]any); ok {
			return m
		}
		for _, c := range x {
			if m := findKey(c, key, depth+1); m != nil {
				return m
			}
		}
	case []any:
		for _, c := range x {
			if m := findKey(c, key, depth+1); m != nil {
				return m
			}
		}
	}
	return nil
}

// runsText joins the text of {"runs": [{"text": ...}]}.
func runsText(v any) string {
	runs, _ := nav(v, "runs").([]any)
	var b strings.Builder
	for _, r := range runs {
		t, _ := nav(r, "text").(string)
		b.WriteString(t)
	}
	return strings.TrimSpace(b.String())
}

func lastThumbnail(v any) string {
	l, _ := v.([]any)
	for i := len(l) - 1; i >= 0; i-- {
		if u := str(nav(l[i], "url")); strings.HasPrefix(u, "https://") {
			return u
		}
	}
	return ""
}
