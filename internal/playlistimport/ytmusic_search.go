package playlistimport

import (
	"context"
	"errors"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
)

// The search filters of YouTube Music, as ytmusicapi composes them
// (get_search_params). The "%3D" is sent as it stands.
const (
	ytFeaturedPlaylists  = "EgeKAQQoADgBagwQDhAKEAMQBBAJEAU%3D"
	ytCommunityPlaylists = "EgeKAQQoAEABagwQDhAKEAMQBBAJEAU%3D"
)

// SearchPlaylists searches the playlists YouTube Music put together and those
// of its users, both at once, and takes turns between the two (the former
// first). One of the two failing is not an error.
func (y *YTMusic) SearchPlaylists(ctx context.Context, _ int64, q string, limit int) ([]Found, error) {
	var lists [2][]Found
	var errs [2]error
	var wg sync.WaitGroup
	for i, params := range []string{ytFeaturedPlaylists, ytCommunityPlaylists} {
		wg.Add(1)
		go func() {
			defer wg.Done()
			doc, err := y.post(ctx, "search", map[string]any{"query": q, "params": params})
			if err != nil {
				errs[i] = err
				return
			}
			lists[i] = parseYTSearch(doc)
		}()
	}
	wg.Wait()
	if errs[0] != nil && errs[1] != nil {
		if errors.Is(errs[1], ErrRateLimited) {
			return nil, errs[1]
		}
		return nil, errs[0]
	}
	out := []Found{}
	seen := map[string]bool{}
	for n := 0; n < max(len(lists[0]), len(lists[1])); n++ {
		for _, l := range lists {
			if n < len(l) && !seen[l[n].Ref] && len(out) < limit {
				seen[l[n].Ref] = true
				out = append(out, l[n])
			}
		}
	}
	return out, nil
}

// parseYTSearch reads the playlists of a search answer, like ytmusicapi's
// search and parse_search_result. Rows that are no playlist are skipped.
func parseYTSearch(doc map[string]any) []Found {
	root := nav(doc, "contents")
	if tab := nav(root, "tabbedSearchResultsRenderer"); tab != nil {
		root = nav(tab, "tabs", 0, "tabRenderer", "content")
		if root == nil {
			root = nav(tab, "tabs", 0, "tabRenderer", "contents")
		}
	}
	sections, _ := nav(root, "sectionListRenderer", "contents").([]any)
	var out []Found
	for _, sec := range sections {
		for _, kind := range []string{"musicShelfRenderer", "itemSectionRenderer"} {
			items, _ := nav(sec, kind, "contents").([]any)
			for _, it := range items {
				if f, ok := parseYTSearchItem(nav(it, "musicResponsiveListItemRenderer")); ok {
					out = append(out, f)
				}
			}
		}
	}
	return out
}

func parseYTSearchItem(data any) (Found, bool) {
	browse, _ := nav(data, "navigationEndpoint", "browseEndpoint", "browseId").(string)
	id, ok := strings.CutPrefix(browse, "VL")
	if !ok || !ytListID.MatchString(id) {
		return Found{}, false
	}
	column := func(i int) any {
		return nav(data, "flexColumns", i, "musicResponsiveListItemFlexColumnRenderer", "text")
	}
	f := Found{
		Ref: id, Name: runsText(column(0)), URL: "https://music.youtube.com/playlist?list=" + url.QueryEscape(id),
		ImageURL: lastThumbnail(nav(data, "thumbnail", "musicThumbnailRenderer", "thumbnail", "thumbnails")),
	}
	if f.Name == "" {
		return Found{}, false
	}
	f.Owner, f.TrackCount = parseYTByline(column(1))
	return f, true
}

var (
	ytSongCount = regexp.MustCompile(`^(\d[\d.,\s\x{00a0}\x{202f}]*)\s+songs?$`)
	ytViewCount = regexp.MustCompile(`(?i)\bviews?$`)
)

// parseYTByline reads the second column of a playlist row:
// "[Playlist • ]Author • 50 songs" or "... • 1.2M views".
func parseYTByline(text any) (author string, songs int) {
	runs, _ := nav(text, "runs").([]any)
	parts := []string{""}
	for _, r := range runs {
		t, _ := nav(r, "text").(string)
		if strings.TrimSpace(t) == "•" {
			parts = append(parts, "")
			continue
		}
		parts[len(parts)-1] += t
	}
	for i := range parts {
		parts[i] = strings.TrimSpace(parts[i])
	}
	if len(parts) > 1 && parts[0] == "Playlist" {
		parts = parts[1:]
	}
	last := parts[len(parts)-1]
	if m := ytSongCount.FindStringSubmatch(last); m != nil {
		digits := strings.Map(func(r rune) rune {
			if r >= '0' && r <= '9' {
				return r
			}
			return -1
		}, m[1])
		songs, _ = strconv.Atoi(digits)
		parts = parts[:len(parts)-1]
	} else if ytViewCount.MatchString(last) {
		parts = parts[:len(parts)-1]
	}
	if len(parts) > 0 {
		author = parts[len(parts)-1]
	}
	return author, songs
}
