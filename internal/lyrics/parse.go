// Package lyrics finds song texts: an .lrc file next to the audio file,
// lyrics embedded in the tags, or LRCLIB (lrclib.net) as an online source.
// Time-synced lyrics come as lines with start times so the player can
// highlight and scroll along.
package lyrics

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Line is one line of synced lyrics.
type Line struct {
	// Start is the time in milliseconds when the line begins.
	Start int64  `json:"start"`
	Text  string `json:"text"`
}

var (
	timeTag   = regexp.MustCompile(`^\[(\d{1,3}):(\d{1,2})(?:[.:](\d{1,3}))?\]`)
	wordTag   = regexp.MustCompile(`<\d{1,3}:\d{1,2}(?:[.:]\d{1,3})?>`)
	offsetTag = regexp.MustCompile(`(?i)^\[offset:\s*([+-]?\d+)\s*\]`)
)

// Parse reads LRC text. It returns the synced lines when the text has
// timestamps, otherwise ok is false and the text should be shown as is.
func Parse(text string) (lines []Line, ok bool) {
	var offset int64
	for raw := range strings.Lines(text) {
		line := strings.TrimSpace(raw)
		if m := offsetTag.FindStringSubmatch(line); m != nil {
			offset, _ = strconv.ParseInt(m[1], 10, 64)
			continue
		}
		// One line can carry several timestamps: [00:12.00][01:30.50]Chorus
		var starts []int64
		for {
			m := timeTag.FindStringSubmatch(line)
			if m == nil {
				break
			}
			starts = append(starts, stamp(m[1], m[2], m[3]))
			line = line[len(m[0]):]
		}
		if len(starts) == 0 {
			continue // metadata like [ar:...] or untimed text
		}
		// Enhanced LRC has per-word times; only whole lines are shown.
		text := strings.TrimSpace(strings.Join(strings.Fields(wordTag.ReplaceAllString(line, "")), " "))
		for _, s := range starts {
			// A positive offset shows lyrics earlier.
			lines = append(lines, Line{Start: max(s-offset, 0), Text: text})
		}
	}
	if len(lines) == 0 {
		return nil, false
	}
	slices.SortStableFunc(lines, func(a, b Line) int { return int(a.Start - b.Start) })
	return lines, true
}

func stamp(mins, sec, frac string) int64 {
	m, _ := strconv.ParseInt(mins, 10, 64)
	s, _ := strconv.ParseInt(sec, 10, 64)
	ms := int64(0)
	if frac != "" {
		f, _ := strconv.ParseInt(frac, 10, 64)
		switch len(frac) {
		case 1:
			ms = f * 100
		case 2:
			ms = f * 10
		default:
			ms = f
		}
	}
	return (m*60+s)*1000 + ms
}

// Plain turns synced lines back into text, for display without times.
func Plain(lines []Line) string {
	var b strings.Builder
	for i, l := range lines {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(l.Text)
	}
	return b.String()
}

// lyricsKeys are the tag names (and name starts) that hold song texts, synced first.
var lyricsKeys = []string{"SYNCEDLYRICS", "SYLT", "UNSYNCEDLYRICS", "USLT", "LYRICS"}

// EmbeddedLRC returns the lyrics held in tags (any case, any language
// suffix) as the text of a .lrc file: synced lines with their timestamps, else
// the plain text. ok is false when the tags hold no lyrics.
func EmbeddedLRC(tags map[string][]string) (text string, ok bool) {
	for _, want := range lyricsKeys {
		for k, vs := range tags {
			if !strings.HasPrefix(strings.ToUpper(k), want) {
				continue
			}
			for _, v := range vs {
				if l, found := decode("tags", v); found {
					if l.Lines != nil {
						return encode(l.Lines), true
					}
					return strings.TrimSpace(l.Text) + "\n", true
				}
			}
		}
	}
	return "", false
}
