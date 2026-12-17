package importer

import (
	"slices"
	"strings"
)

// TagPolicy says which tags a file may keep besides the ones MusicBrainz
// provides. It is the one place that decides what "clean" means, so the
// defaults can later follow a MusicBrainz Picard setup.
//
// Entries are tag names, compared without regard to case. A trailing "*"
// matches every name with that start ("REPLAYGAIN_*"). The tags the importer
// writes from the release (title, artist, MusicBrainz IDs, ...) are not
// subject to the policy: they are always replaced by the release's data.
type TagPolicy struct {
	// Remove lists tags that are always dropped. It is checked first.
	Remove []string
	// Keep lists tags that stay as they are.
	Keep []string
	// RemoveUnknown drops every tag that is in neither list.
	RemoveUnknown bool
}

// DefaultTagPolicy keeps what a listener or a later tool may use (genre,
// lyrics, replay gain, credits, label and catalogue data, other MusicBrainz
// IDs) and drops what rippers, encoders, release groups and shops leave behind.
func DefaultTagPolicy() TagPolicy {
	return TagPolicy{
		Remove: []string{
			"COMMENT*", "COMM*", "DESCRIPTION", "PODCASTDESC", "ENCODER*", "ENCODING*", "ENCODEDBY", "ENCODED_BY", "ENCODEDBY*",
			"SOFTWARE", "RIPPER", "RIPPING*", "ORGANIZATION", "URL", "WWW*", "WOAR*", "WXXX*", "ITUN*", "UNIQUEFILEID*",
			"PUBLISHER", "GROUPING", "TRACKID", "OWNER", "PURCHASE*",
		},
		Keep: []string{
			"GENRE", "MOOD", "BPM", "INITIALKEY", "LANGUAGE", "SCRIPT", "SUBTITLE", "DISCSUBTITLE",
			"LYRICS", "UNSYNCEDLYRICS", "SYNCEDLYRICS", "USLT", "SYLT",
			"REPLAYGAIN_*", "R128_*",
			"COMPOSER", "LYRICIST", "CONDUCTOR", "ARRANGER", "PRODUCER", "ENGINEER", "MIXER", "DJMIXER", "REMIXER", "PERFORMER*",
			"WORK", "MOVEMENT*", "SHOWMOVEMENT",
			"LABEL", "CATALOGNUMBER", "BARCODE", "ISRC", "ASIN", "COPYRIGHT",
			"TITLESORT", "ALBUMSORT", "COMPOSERSORT", "ORIGINALYEAR",
			"MUSICBRAINZ_*", "ACOUSTID_*",
		},
		RemoveUnknown: true,
	}
}

func matchName(patterns []string, key string) bool {
	for _, p := range patterns {
		if pre, ok := strings.CutSuffix(p, "*"); ok {
			if len(key) >= len(pre) && strings.EqualFold(key[:len(pre)], pre) {
				return true
			}
		} else if strings.EqualFold(p, key) {
			return true
		}
	}
	return false
}

// Keeps reports whether the policy lets a tag other than the release's stay.
func (p TagPolicy) Keeps(key string) bool {
	switch {
	case matchName(p.Remove, key):
		return false
	case matchName(p.Keep, key):
		return true
	default:
		return !p.RemoveUnknown
	}
}

// TagChange is what happens to the tags of one file: the complete tag set it
// ends up with and what differs from before. It is plain data, so a preview
// can show it without touching the file.
type TagChange struct {
	// Result is the full tag set of the file afterwards.
	Result map[string][]string
	// Removed are the tags dropped by the policy, sorted.
	Removed []string
	// Changed are the release's tags that are new or differ, sorted.
	Changed []string
}

// Empty reports whether the file stays as it is.
func (c TagChange) Empty() bool { return len(c.Removed) == 0 && len(c.Changed) == 0 }

// PlanTags works out the tags of a file that has to carry want (the data of
// its release) and is cleaned by the policy. It doesn't touch any file.
func PlanTags(existing, want map[string][]string, p TagPolicy) TagChange {
	have := make(map[string][]string, len(existing))
	for k, v := range existing {
		have[strings.ToUpper(k)] = v
	}
	c := TagChange{Result: map[string][]string{}}
	for k, v := range have {
		switch {
		case slices.Contains(managed, k):
			// replaced below
		case p.Keeps(k):
			c.Result[k] = dedupe(v)
		default:
			c.Removed = append(c.Removed, k)
		}
	}
	for k, v := range want {
		c.Result[k] = dedupe(v)
	}
	for k := range have {
		// A managed tag the release has no value for is dropped, not kept stale.
		if slices.Contains(managed, k) {
			if _, ok := want[k]; !ok {
				c.Removed = append(c.Removed, k)
			}
		}
	}
	for k, v := range c.Result {
		if _, ok := want[k]; ok && !slices.Equal(have[k], v) {
			c.Changed = append(c.Changed, k)
		}
	}
	slices.Sort(c.Removed)
	slices.Sort(c.Changed)
	return c
}

// PlanCleanup plans cleaning the tags of a file without changing any of the
// data MusicBrainz tags carry: the policy applies, repeated values go.
func PlanCleanup(existing map[string][]string, p TagPolicy) TagChange {
	want := map[string][]string{}
	for k, v := range existing {
		if k = strings.ToUpper(k); slices.Contains(managed, k) {
			want[k] = v
		}
	}
	return PlanTags(existing, want, p)
}

// SameTags reports whether the file's tags equal the planned ones, so it
// can be linked without writing anything.
func SameTags(have map[string][]string, c TagChange) bool {
	if len(have) != len(c.Result) {
		return false
	}
	for k, v := range have {
		if !slices.Equal(v, c.Result[strings.ToUpper(k)]) {
			return false
		}
	}
	return true
}
