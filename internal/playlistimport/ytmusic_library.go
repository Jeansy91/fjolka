package playlistimport

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"regexp"
	"strconv"
	"strings"
)

// LibraryMode: the person uploads a Google Takeout.
func (y *YTMusic) LibraryMode() string { return ModeArchive }

// SetArchives gives the provider the store of uploaded archives.
func (y *YTMusic) SetArchives(a ArchiveStore) { y.archives = a }

// Library lists what the last uploaded Takeout holds.
func (y *YTMusic) Library(ctx context.Context, userID int64, _ string) (Library, error) {
	lib := Library{Mode: ModeArchive, Sources: []LibrarySource{}, Skipped: []string{}}
	if y.archives == nil {
		return lib, nil
	}
	a, at, err := y.archives.Archive(ctx, userID, y.ID())
	if err != nil {
		if errors.Is(err, ErrNeedsAccount) {
			return lib, nil
		}
		return lib, err
	}
	lib.Connected, lib.UploadedAt = true, &at
	lib.Skipped, lib.SkippedCount, lib.Truncated = a.Skipped, a.SkippedCount, a.Truncated
	if lib.Skipped == nil {
		lib.Skipped = []string{}
	}
	for _, s := range a.Sources {
		lib.Sources = append(lib.Sources, LibrarySource{Ref: s.Ref, Kind: s.Kind, Name: s.Name, TrackCount: len(s.Tracks), Importable: true, Updatable: true})
	}
	return lib, nil
}

// FetchFor reads a list of the person's uploaded archive (ref "takeout:..."), else a public playlist.
func (y *YTMusic) FetchFor(ctx context.Context, userID int64, ref string) (Source, error) {
	if !strings.HasPrefix(ref, archiveRefPrefix) {
		return y.Fetch(ctx, ref)
	}
	if y.archives == nil {
		return Source{}, ErrNeedsAccount
	}
	a, _, err := y.archives.Archive(ctx, userID, y.ID())
	if err != nil {
		return Source{}, err
	}
	for _, s := range a.Sources {
		if s.Ref == ref {
			return Source{Name: s.Name, Tracks: append([]SourceTrack(nil), s.Tracks...), Favorites: s.Kind == KindFavorites}, nil
		}
	}
	return Source{}, ErrNotFound
}

// postTo sends a request to an InnerTube endpoint ("next", "player").
func (y *YTMusic) postTo(ctx context.Context, endpoint string, body map[string]any) (map[string]any, error) {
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
	// A video that is gone answers 400/404 for the song itself; only rate limits and server errors are retried.
	if code == http.StatusTooManyRequests {
		return nil, ErrRateLimited
	}
	if code >= 500 {
		return nil, fmt.Errorf("%w: HTTP %d", ErrUnreachable, code)
	}
	if code < 200 || code >= 300 {
		return map[string]any{}, nil
	}
	var doc map[string]any
	if err := json.Unmarshal(res, &doc); err != nil {
		return nil, fmt.Errorf("%w: unreadable answer", ErrUnreachable)
	}
	return doc, nil
}

// ResolveTrack looks up title, artists, album and length of a video id: the
// watch panel ("next", like ytmusicapi's get_watch_playlist) knows album and
// artists of songs; "player" (videoDetails) is the fallback for other videos.
func (y *YTMusic) ResolveTrack(ctx context.Context, id string) (SourceTrack, bool, error) {
	if !videoIDRe.MatchString(id) {
		return SourceTrack{}, false, nil
	}
	doc, err := y.postTo(ctx, "next", map[string]any{
		"videoId": id, "isAudioOnly": true, "enablePersistentPlaylistPanel": true, "tunerSettingValue": "AUTOMIX_SETTING_NORMAL",
		"playlistId": "RDAMVM" + id,
		"watchEndpointMusicSupportedConfigs": map[string]any{"watchEndpointMusicConfig": map[string]any{
			"hasPersistentPlaylistPanel": true, "musicVideoType": "MUSIC_VIDEO_TYPE_ATV"}},
	})
	if err != nil {
		return SourceTrack{}, false, err
	}
	if t, ok := parseWatchTrack(doc, id); ok {
		t.ExternalID = id
		return t, true, nil
	}
	doc, err = y.postTo(ctx, "player", map[string]any{"videoId": id, "contentCheckOk": true, "racyCheckOk": true})
	if err != nil {
		return SourceTrack{}, false, err
	}
	if t, ok := parsePlayerDetails(doc, id); ok {
		t.ExternalID = id
		return t, true, nil
	}
	return SourceTrack{}, false, nil
}

// parseWatchTrack reads the song out of the answer of "next".
func parseWatchTrack(doc map[string]any, id string) (SourceTrack, bool) {
	list, _ := nav(doc, "contents", "singleColumnMusicWatchNextResultsRenderer", "tabbedRenderer", "watchNextTabbedResultsRenderer",
		"tabs", 0, "tabRenderer", "content", "musicQueueRenderer", "content", "playlistPanelRenderer", "contents").([]any)
	for _, it := range list {
		r, _ := nav(it, "playlistPanelVideoRenderer").(map[string]any)
		if r == nil {
			r, _ = nav(it, "playlistPanelVideoWrapperRenderer", "primaryRenderer", "playlistPanelVideoRenderer").(map[string]any)
		}
		if r == nil || str(r["videoId"]) != id {
			continue
		}
		t := SourceTrack{Title: cleanVideoTitle(runsText(r["title"]))}
		if t.Title == "" {
			return SourceTrack{}, false
		}
		runs, _ := nav(r, "longBylineText", "runs").([]any)
		for i, run := range runs {
			if i%2 == 1 { // separators
				continue
			}
			text := strings.TrimSpace(str(nav(run, "text")))
			switch str(nav(run, "navigationEndpoint", "browseEndpoint", "browseEndpointContextSupportedConfigs", "browseEndpointContextMusicConfig", "pageType")) {
			case "MUSIC_PAGE_TYPE_ALBUM":
				t.Album = text
			case "MUSIC_PAGE_TYPE_ARTIST", "MUSIC_PAGE_TYPE_USER_CHANNEL":
				if name := cleanChannel(text); name != "" {
					t.Artists = append(t.Artists, name)
				}
			}
		}
		t.DurationMs = parseClock(str(nav(r, "lengthText", "runs", 0, "text"))) * 1000
		if len(t.Artists) == 0 {
			return SourceTrack{}, false
		}
		return t, true
	}
	return SourceTrack{}, false
}

// parsePlayerDetails reads videoDetails of the answer of "player".
func parsePlayerDetails(doc map[string]any, id string) (SourceTrack, bool) {
	vd, _ := doc["videoDetails"].(map[string]any)
	if vd == nil || (str(vd["videoId"]) != "" && str(vd["videoId"]) != id) {
		return SourceTrack{}, false
	}
	title := cleanVideoTitle(str(vd["title"]))
	author := cleanChannel(str(vd["author"]))
	if title == "" {
		return SourceTrack{}, false
	}
	t := SourceTrack{Title: title}
	if n, ok := vd["lengthSeconds"].(string); ok {
		if sec, err := strconv.Atoi(n); err == nil && sec > 0 {
			t.DurationMs = sec * 1000
		}
	}
	if author != "" {
		t.Artists = []string{author}
	}
	// A video "Artist - Song" of a channel that is not the artist's: split it.
	if str(vd["musicVideoType"]) != "MUSIC_VIDEO_TYPE_ATV" {
		if a, s, ok := strings.Cut(title, " - "); ok && strings.TrimSpace(a) != "" && strings.TrimSpace(s) != "" {
			t.Artists, t.Title = []string{strings.TrimSpace(a)}, strings.TrimSpace(s)
		}
	}
	return t, len(t.Artists) > 0
}

var (
	titleNoise   = regexp.MustCompile(`(?i)\s*[\(\[]\s*(official\s+(music\s+)?(video|audio|lyric\s+video|visuali[sz]er)|music\s+video|lyrics?(\s+video)?|lyric\s+video|audio|hd|hq|4k|visuali[sz]er|offizielles\s+(musik)?video)\s*[\)\]]`)
	topicSuffix  = regexp.MustCompile(`(?i)\s+-\s+topic$`)
	vevoSuffix   = regexp.MustCompile(`(?i)vevo$`)
	spacesRe     = regexp.MustCompile(`\s{2,}`)
	titleNoiseTr = regexp.MustCompile(`(?i)\s*[-|]\s*(official\s+(music\s+)?(video|audio)|lyrics?)\s*$`)
)

// cleanVideoTitle removes additions like "(Official Video)".
func cleanVideoTitle(s string) string {
	s = titleNoise.ReplaceAllString(s, "")
	s = titleNoiseTr.ReplaceAllString(s, "")
	return strings.TrimSpace(spacesRe.ReplaceAllString(s, " "))
}

// cleanChannel makes "Artist - Topic" (the auto-generated channel of an artist) "Artist".
func cleanChannel(s string) string {
	s = strings.TrimSpace(topicSuffix.ReplaceAllString(s, ""))
	if len(s) > 5 && vevoSuffix.MatchString(s) {
		s = strings.TrimSpace(s[:len(s)-4])
	}
	return s
}
