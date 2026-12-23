// Package artwork finds cover art online and decides which cover an album
// uses. Candidates come from the Cover Art Archive (one set per release of the
// album's release group) and, with an API key, from fanart.tv. They are
// ranked with a strong preference for clean (non-explicit) editions.
package artwork

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/textnorm"
)

// Sources of a candidate.
const (
	SourceLocal  = "local"
	SourceCAA    = "caa"
	SourceFanart = "fanart"
	SourceApple  = "apple"
	// SourceUpload is a picture an admin uploaded; it is also the ID of that
	// candidate.
	SourceUpload = "upload"
)

// Candidate is one possible cover for an album.
type Candidate struct {
	// ID is stable for the same image, so a picked candidate can be found again.
	ID     string `json:"id"`
	Source string `json:"source"`
	// URL is the image that would be downloaded (about 1200 px for the
	// Cover Art Archive); PreviewURL a small version for lists.
	URL        string `json:"-"`
	PreviewURL string `json:"-"`
	// smallURL is a 500 px version of URL, when the source has one (Cover Art
	// Archive); used when the maximum cover size is 500 or less.
	smallURL string
	// Width and Height are the pixel size of URL when known, else 0.
	Width  int `json:"width,omitempty"`
	Height int `json:"height,omitempty"`
	// SavedWidth and SavedHeight are what the stored file will measure when
	// the maximum cover size scales it down; else 0. Set when listing.
	SavedWidth  int `json:"savedWidth,omitempty"`
	SavedHeight int `json:"savedHeight,omitempty"`
	// nominalWidth is the width the source's thumbnail name promises. Small
	// originals give smaller thumbnails, so it only serves ranking while the
	// real size is unknown and is never shown.
	nominalWidth int
	// Rev is the album's cover revision, set on the uploaded cover (for its
	// preview URL).
	Rev int `json:"-"`
	// Release fields describe the MusicBrainz release the image belongs to.
	ReleaseMBID    string `json:"releaseMbid,omitempty"`
	Country        string `json:"country,omitempty"`
	Date           string `json:"date,omitempty"`
	Disambiguation string `json:"disambiguation,omitempty"`
	Status         string `json:"status,omitempty"`
	// Comment is the note on the image in the Cover Art Archive.
	Comment  string `json:"comment,omitempty"`
	Approved bool   `json:"approved,omitempty"`
	// Likes are fanart.tv votes.
	Likes int `json:"likes,omitempty"`
	// Clean is true for a clean edition, false for an explicit one and nil
	// when nothing says so.
	Clean *bool `json:"clean"`
	// Mine marks images of the release the album is already matched to.
	Mine bool `json:"mine,omitempty"`
	// Current marks the cover the album uses now; set when listing.
	Current bool `json:"current"`
}

// MakeID derives a short stable ID from the source and image URL. The ID
// starts with the source ("caa-0123456789abcdef"), so a later preview or
// pick can refresh just that source (see SourceOfID).
func MakeID(source, url string) string {
	sum := sha256.Sum256([]byte(source + "\x00" + url))
	return source + "-" + hex.EncodeToString(sum[:])[:16]
}

// SourceOfID returns the source an online candidate ID was made for, or ""
// if the ID is not an online candidate ID.
func SourceOfID(id string) string {
	src, _, ok := strings.Cut(id, "-")
	if ok && (src == SourceCAA || src == SourceFanart || src == SourceApple) {
		return src
	}
	return ""
}

// Phrases are matched against text folded to lowercase letters and digits
// (accents removed, punctuation turned into spaces), as whole words.
var (
	// cleanPhrases mark a clean edition. They are checked first, because
	// several contain explicit phrases ("no content warning").
	cleanPhrases = []string{
		"no content warning", "without content warning", "no parental advisory", "without parental advisory",
		"no explicit content", "without explicit content", "non explicit", "not explicit",
		"clean", "edited", "censored", "family friendly", "kid friendly",
		// German, French, Spanish, Italian, Dutch.
		"bereinigt", "zensiert", "ohne parental advisory", "ohne warnhinweis", "ohne explicit", "jugendfrei",
		"sans parental advisory", "sans avertissement", "sans mention", "propre", "censure",
		"sin advertencia", "sin contenido explicito", "limpio", "censurado",
		"senza parental advisory", "pulito", "censurato",
		"zonder parental advisory", "schoon",
	}
	explicitPhrases = []string{
		"explicit", "parental advisory", "content warning", "uncensored", "explicit content",
		"explizit", "avec avertissement", "avec parental advisory", "mit parental advisory", "mit warnhinweis",
		"explicito", "con advertencia", "esplicito", "met parental advisory",
	}
)

// words turns text into a space-padded, folded string so phrases can be
// found as whole words.
func words(s string) string {
	s = textnorm.Fold(s)
	var b strings.Builder
	b.WriteByte(' ')
	space := true
	for _, r := range s {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteByte(' ')
			space = true
		}
	}
	if !space {
		b.WriteByte(' ')
	}
	return b.String()
}

// removePhrases deletes every whole-word occurrence of the phrases from w and
// reports whether there was one.
func removePhrases(w string, phrases []string) (string, bool) {
	found := false
	for _, p := range phrases {
		needle := " " + p + " "
		for strings.Contains(w, needle) {
			w = strings.Replace(w, needle, " ", 1)
			found = true
		}
	}
	return w, found
}

// CleanStatus reads a release disambiguation or an image comment and says
// whether it marks a clean edition (true), an explicit one (false), or
// nothing (nil). Matching is case-insensitive on whole words, so "clean"
// doesn't match "cleaner"; negated phrases such as "no content warning" or
// "without parental advisory" count as clean, not explicit. Text that
// contains both a clean and an explicit marker is treated as unknown.
//
// A bare "PA" (as written in image comments, upper case only) means a
// parental advisory logo and is explicit.
func CleanStatus(text string) *bool {
	w := words(text)
	rest, clean := removePhrases(w, cleanPhrases)
	_, explicit := removePhrases(rest, explicitPhrases)
	if !explicit {
		for _, f := range strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }) {
			if f == "PA" {
				explicit = true
			}
		}
	}
	if clean == explicit {
		return nil
	}
	return &clean
}

// CleanOf combines the verdicts for an image: its own comment wins over the
// release's disambiguation, because it is about this very image.
func CleanOf(disambiguation, comment string) *bool {
	if c := CleanStatus(comment); c != nil {
		return c
	}
	return CleanStatus(disambiguation)
}

func cleanTier(c *bool) int {
	switch {
	case c == nil:
		return 1
	case *c:
		return 2
	default:
		return 0
	}
}

func bool2int(b bool) int {
	if b {
		return 1
	}
	return 0
}

// Rank sorts candidates best first, in place. The order is lexicographic:
//
//  1. clean edition, then unknown, then explicit edition
//  2. an image of the release the album is already matched to (Mine)
//  3. official releases
//  4. approved images
//  5. larger images (known or promised width, 1000 px and up count the same)
//  6. fanart.tv: more likes first
//  7. earlier release date (the original release); no date last
//  8. Cover Art Archive before fanart.tv, then by ID for a stable order
//
// The clean preference outranks everything else on purpose: a clean cover of
// a reissue beats an explicit cover of the original. fanart.tv images have no
// release information, so they rank after Cover Art Archive images in the
// same clean tier.
func Rank(cs []Candidate) {
	slices.SortStableFunc(cs, compare)
}

func compare(a, b Candidate) int {
	if c := cmp.Compare(cleanTier(b.Clean), cleanTier(a.Clean)); c != 0 {
		return c
	}
	if c := cmp.Compare(bool2int(b.Mine), bool2int(a.Mine)); c != 0 {
		return c
	}
	if c := cmp.Compare(bool2int(isOfficial(b)), bool2int(isOfficial(a))); c != 0 {
		return c
	}
	if c := cmp.Compare(bool2int(b.Approved), bool2int(a.Approved)); c != 0 {
		return c
	}
	if c := cmp.Compare(min(rankWidth(b), 1000), min(rankWidth(a), 1000)); c != 0 {
		return c
	}
	if c := cmp.Compare(b.Likes, a.Likes); c != 0 {
		return c
	}
	if c := compareDate(a.Date, b.Date); c != 0 {
		return c
	}
	if c := cmp.Compare(sourceOrder(a.Source), sourceOrder(b.Source)); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

// rankWidth is the real width if known, else the one the source promises.
func rankWidth(c Candidate) int {
	if c.Width > 0 {
		return c.Width
	}
	return c.nominalWidth
}

func isOfficial(c Candidate) bool { return strings.EqualFold(c.Status, "official") }

func sourceOrder(s string) int {
	switch s {
	case SourceLocal:
		return 0
	case SourceCAA:
		return 1
	case SourceFanart:
		return 2
	}
	return 3
}

// compareDate orders ISO dates of any precision ("2017", "2017-04") earliest
// first; an empty date sorts last.
func compareDate(a, b string) int {
	switch {
	case a == b:
		return 0
	case a == "":
		return 1
	case b == "":
		return -1
	}
	return strings.Compare(a, b)
}
