package artistinfo

import (
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jeansy91/fjolka/internal/artwork"
	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

// Image sources.
const (
	SourceFanart    = "fanart"
	SourceWikipedia = "wikipedia"
)

// Languages with a biography, in the order they are tried.
var languages = []string{"en", "de"}

var qidRE = regexp.MustCompile(`^Q[1-9][0-9]*$`)

// WikidataID returns the Q-number of the "wikidata" relation, or "".
func WikidataID(rels []musicbrainz.Relation) string {
	for _, r := range rels {
		if r.Type != "wikidata" {
			continue
		}
		u, err := url.Parse(r.URL.Resource)
		if err != nil || !strings.HasSuffix(u.Hostname(), "wikidata.org") {
			continue
		}
		if q := u.Path[strings.LastIndex(u.Path, "/")+1:]; qidRE.MatchString(q) {
			return q
		}
	}
	return ""
}

// WikipediaTitles returns the article titles of "wikipedia" relations in
// German and English, by language code.
func WikipediaTitles(rels []musicbrainz.Relation) map[string]string {
	out := map[string]string{}
	for _, r := range rels {
		if r.Type != "wikipedia" {
			continue
		}
		u, err := url.Parse(r.URL.Resource)
		if err != nil {
			continue
		}
		lang, ok := strings.CutSuffix(strings.ToLower(u.Hostname()), ".wikipedia.org")
		title, found := strings.CutPrefix(u.EscapedPath(), "/wiki/")
		if !ok || !found || (lang != "de" && lang != "en") {
			continue
		}
		if t, err := url.PathUnescape(title); err == nil && t != "" && out[lang] == "" {
			out[lang] = strings.ReplaceAll(t, "_", " ")
		}
	}
	return out
}

// Homepage returns the "official homepage" relation, or "".
func Homepage(rels []musicbrainz.Relation) string {
	for _, r := range rels {
		if r.Type == "official homepage" {
			if w := cleanWebsite(r.URL.Resource); w != "" {
				return w
			}
		}
	}
	return ""
}

// cleanWebsite accepts plain http(s) addresses only, since the web app links to it.
func cleanWebsite(s string) string {
	s = strings.TrimSpace(s)
	u, err := url.Parse(s)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || len(s) > 300 {
		return ""
	}
	return s
}

func isWebURL(s string) bool { return cleanWebsite(s) != "" }

type img struct {
	Source string `json:"source"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// maxImagePx is the longest edge Fjolka wants to download.
const (
	maxImagePx  = 1000
	targetWidth = 960
)

var thumbWidthRE = regexp.MustCompile(`/\d+px-([^/]+)$`)

// pickImage chooses the picture URL from a summary's thumbnail and original.
// The original is used when it is small enough; otherwise the thumbnail is
// rewritten to 960 px wide (one of the sizes Wikimedia serves). Pictures
// are fetched from upload.wikimedia.org: the summary names thumb.wikimedia.org
// for thumbnails, which serves the same files, and adds tracking parameters.
func pickImage(thumb, orig *img) string {
	switch {
	case orig != nil && orig.Width > 0 && orig.Height > 0 && max(orig.Width, orig.Height) <= maxImagePx && plainFormat(orig.Source):
		return plainImageURL(orig.Source)
	case thumb != nil && thumb.Source != "":
		u := plainImageURL(thumb.Source)
		if orig != nil && orig.Width > targetWidth && thumbWidthRE.MatchString(u) {
			u = thumbWidthRE.ReplaceAllString(u, "/"+strconv.Itoa(targetWidth)+"px-$1")
		}
		return u
	case orig != nil && orig.Source != "" && orig.Width <= 0:
		return plainImageURL(orig.Source)
	}
	return ""
}

// plainFormat reports whether the URL names a JPEG, PNG or WebP file; other
// formats (SVG, GIF, TIFF) are fetched as thumbnails, which are PNG or JPEG.
func plainFormat(s string) bool {
	u, err := url.Parse(s)
	if err != nil {
		return false
	}
	switch strings.ToLower(path.Ext(u.Path)) {
	case ".jpg", ".jpeg", ".png", ".webp":
		return true
	}
	return false
}

// plainImageURL drops the query and moves thumb.wikimedia.org to upload.wikimedia.org.
func plainImageURL(s string) string {
	u, err := url.Parse(s)
	if err != nil || u.Host == "" {
		return ""
	}
	u.RawQuery, u.Fragment = "", ""
	if u.Host == "thumb.wikimedia.org" {
		u.Host = "upload.wikimedia.org"
	}
	return u.String()
}

// tidyExtract normalises whitespace and keeps at most 2000 characters,
// cutting at the end of a sentence when it can.
func tidyExtract(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	const limit = 2000
	if utf8.RuneCountInString(s) <= limit {
		return s
	}
	cut := string([]rune(s)[:limit])
	if i := strings.LastIndexAny(cut, ".!?"); i > limit/2 {
		return cut[:i+1]
	}
	if i := strings.LastIndex(cut, " "); i > 0 {
		cut = cut[:i]
	}
	return cut + "…"
}

// TidyExtract collapses the white space of a biography and cuts it to a sane
// length, at the end of a sentence if possible.
func TidyExtract(s string) string { return tidyExtract(s) }

// bestFanart returns the image with the most likes; the first one wins ties.
func bestFanart(imgs []artwork.FanartImage) (artwork.FanartImage, bool) {
	var best artwork.FanartImage
	for _, i := range imgs {
		if i.URL != "" && (best.URL == "" || i.Likes > best.Likes) {
			best = i
		}
	}
	return best, best.URL != ""
}

// Choice is the picture picked for an artist.
type Choice struct {
	Source    string
	URL       string
	CreditURL string
}

// wikiImage is a picture from a Wikipedia summary.
type wikiImage struct{ URL, PageURL string }

// chooseImage applies the priority: the fanart.tv artist thumbnail with the
// most likes, else the first Wikipedia picture (in the order of languages),
// else nothing.
func chooseImage(mbid string, thumbs []artwork.FanartImage, wiki []wikiImage) (Choice, bool) {
	if t, ok := bestFanart(thumbs); ok {
		return Choice{Source: SourceFanart, URL: upgradeFanart(t.URL), CreditURL: "https://fanart.tv/artist/" + mbid + "/"}, true
	}
	for _, w := range wiki {
		if w.URL != "" {
			return Choice{Source: SourceWikipedia, URL: w.URL, CreditURL: w.PageURL}, true
		}
	}
	return Choice{}, false
}

// upgradeFanart uses https for assets.fanart.tv, which lists plain http addresses.
func upgradeFanart(u string) string {
	if rest, ok := strings.CutPrefix(u, "http://assets.fanart.tv/"); ok {
		return "https://assets.fanart.tv/" + rest
	}
	return u
}
