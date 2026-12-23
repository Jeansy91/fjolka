// Package artwork finds cover art online and decides which cover an album
// uses. Candidates come from the Cover Art Archive (one set per release of the
// album's release group) and, with an API key, from fanart.tv. They are
// ranked with a strong preference for images without the Parental Advisory
// logo. That is about the picture only: which edition of the audio an image
// belongs to (package edition) says nothing certain about it.
package artwork

import (
	"cmp"
	"crypto/sha256"
	"encoding/hex"
	"slices"
	"strings"
	"unicode"

	"github.com/jeansy91/fjolka/internal/edition"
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
	// Clean is true when a text says the image has no Parental Advisory logo,
	// false when one says it has one and nil when nothing says so.
	Clean *bool `json:"clean"`
	// edited marks an image of a clean or edited edition, which usually is
	// printed without the logo. Only a ranking tie-break: it is never shown,
	// stored or counted and replaces no local cover.
	edited bool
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

// LogoStatus reads a release disambiguation or an image comment and says
// whether it states that the image has no Parental Advisory logo (true), that
// it has one (false), or nothing (nil). Only text about the logo counts:
// "parental advisory", "advisory logo" (label, sticker) and an upper-case
// "PA", as written in image comments. A negation right before it ("no",
// "without", "ohne", "sans", ...) means there is none. Words about the edition
// such as "clean", "edited" or "explicit" say nothing about the picture. Text
// that says both is treated as unknown.
func LogoStatus(text string) *bool {
	raw := strings.FieldsFunc(text, func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) })
	w := make([]string, len(raw))
	for i, f := range raw {
		w[i] = textnorm.Fold(f)
	}
	var free, logo bool
	for i := 0; i < len(w); i++ {
		n := mentionLen(raw, w, i)
		if n == 0 {
			continue
		}
		j := i - 1
		if j >= 0 && articles[w[j]] {
			j--
		}
		if j >= 0 && negations[w[j]] {
			free = true
		} else {
			logo = true
		}
		i += n - 1
	}
	if free == logo {
		return nil
	}
	return &free
}

var (
	negations = map[string]bool{"no": true, "without": true, "ohne": true, "sans": true, "sin": true, "senza": true, "zonder": true}
	articles  = map[string]bool{"a": true, "an": true, "the": true, "any": true}
)

// mentionLen is the number of words from i on that name the logo, 0 if none.
// raw holds the words as written, w the same words folded.
func mentionLen(raw, w []string, i int) int {
	next := ""
	if i+1 < len(w) {
		next = w[i+1]
	}
	switch {
	case raw[i] == "PA":
		return 1
	case w[i] == "parental" && next == "advisory":
		return 2
	case w[i] == "advisory" && (next == "logo" || next == "label" || next == "sticker"):
		return 2
	}
	return 0
}

// LogoOf combines the verdicts for an image: its own comment wins over the
// release's disambiguation, because it is about this very image.
func LogoOf(disambiguation, comment string) *bool {
	if c := LogoStatus(comment); c != nil {
		return c
	}
	return LogoStatus(disambiguation)
}

// editedOf reports whether an image belongs to a clean or edited edition
// (see package edition), the image comment winning over the release. It says
// nothing certain about the picture, so it only breaks ties when ranking.
func editedOf(disambiguation, comment string) bool {
	k := edition.OfDisambiguation(comment)
	if k == edition.Unknown {
		k = edition.OfDisambiguation(disambiguation)
	}
	return k == edition.Clean
}

func logoTier(c *bool) int {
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
//  1. known to have no Parental Advisory logo, then unknown, then known to
//     have one
//  2. images of clean or edited editions (usually printed without the logo)
//  3. an image of the release the album is already matched to (Mine)
//  4. official releases
//  5. approved images
//  6. larger images (known or promised width, 1000 px and up count the same)
//  7. fanart.tv: more likes first
//  8. earlier release date (the original release); no date last
//  9. Cover Art Archive before fanart.tv, then by ID for a stable order
//
// The logo comes first on purpose: a logo-free cover of a reissue beats a
// cover of the original with the logo. An explicit edition gets no penalty.
// fanart.tv images have no release information, so they rank after Cover Art
// Archive images in the same tier.
func Rank(cs []Candidate) {
	slices.SortStableFunc(cs, compare)
}

func compare(a, b Candidate) int {
	if c := cmp.Compare(logoTier(b.Clean), logoTier(a.Clean)); c != 0 {
		return c
	}
	if c := cmp.Compare(bool2int(b.edited), bool2int(a.edited)); c != 0 {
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
