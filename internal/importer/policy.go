package importer

import (
	"slices"
	"strings"
)

// TagPolicy says which tags a file may keep besides the ones MusicBrainz
// provides. It is the one place that decides what "clean" means; its defaults
// follow the owner's MusicBrainz Picard setup and its removal list is edited by
// admins in the settings.
//
// Entries are tag names, compared without regard to case. A trailing "*"
// matches every name with that start ("REPLAYGAIN_*"). The tags the importer
// writes from the release (title, artist, MusicBrainz IDs, ...) are not
// subject to the policy: they are always replaced by the release's data.
// Protected tags (see Protected) are never removed, whatever the lists say.
type TagPolicy struct {
	// Remove lists tags that are always dropped. It is checked first, after
	// the protected tags.
	Remove []string
	// Keep lists tags that stay as they are.
	Keep []string
	// RemoveUnknown drops every tag that is in neither list. It is a setting of
	// its own ("Remove unknown tags"): with it off only the Remove list acts.
	RemoveUnknown bool
	// KeepAliases leaves other spellings of standard tags (see aliases.go)
	// alone instead of carrying them over.
	KeepAliases bool
}

// Protected are tags that are never removed: what MusicBrainz, AcoustID and
// ReplayGain write, credits, label and catalogue data, sort names, the
// genre and the picture of an Ogg file. Removal lists and RemoveUnknown can't touch them.
var Protected = []string{
	"MUSICBRAINZ_*", "ACOUSTID_*", "REPLAYGAIN_*", "R128_*",
	"ISRC", "LABEL", "ORGANIZATION", "PUBLISHER", "CATALOGNUMBER", "CATALOG", "CATALOGID", "LABELNO", "BARCODE", "UPC", "ASIN", "COPYRIGHT",
	"GENRE", "MOOD", "BPM", "INITIALKEY", "LANGUAGE", "SCRIPT", "SUBTITLE", "DISCSUBTITLE",
	"COMPOSER", "LYRICIST", "CONDUCTOR", "ARRANGER", "PRODUCER", "ENGINEER", "MIXER", "DJMIXER", "REMIXER", "WRITER", "DIRECTOR", "PERFORMER*", "ENSEMBLE",
	"WORK", "MOVEMENT*", "SHOWMOVEMENT",
	"TITLESORT", "ALBUMSORT", "ARTISTSORT", "ALBUMARTISTSORT", "COMPOSERSORT", "ORIGINALYEAR", "ORIGINALDATE",
	"RELEASETYPE", "RELEASESTATUS", "RELEASECOUNTRY", "MEDIA", "COMPILATION", "TCMP", "ARTISTS", "ALBUMARTISTS",
	"TOTALDISCS", "TOTALTRACKS", "DISCTOTAL", "TRACKTOTAL",
	"METADATA_BLOCK_PICTURE",
}

// DefaultRemove is the removal list of a new installation: what rippers,
// encoders, release groups, trackers and shops leave behind, the "Delete
// Comments" script of the owner's Picard, and the comments themselves.
// Lyrics are in it too: they live in .lrc files next to the audio.
func DefaultRemove() []string {
	return []string{
		// Comments in all spellings.
		"COMMENT*", "COMM*", "DESCRIPTION", "PODCASTDESC",
		// Rippers and their logs.
		"ACCURATE RIP*", "ACCURATERIP*", "AUCDTECT*", "CODINGHISTORY", "CODING_HISTORY", "DYNAMIC RANGE", "DYNAMIC_RANGE", "DYNAMICRANGE",
		"EAC*", "CUETOOLS*", "CTDB*", "XLD*", "DBPOWERAMP*", "CDDB*", "FREEDB*", "LOG", "LOGFILE", "RIP DATE", "RIPDATE", "RIP_DATE",
		"RIPPER", "RIPPING*", "RIPPED*", "SOURCEMEDIA", "SOURCE", "LOSSLESSBEST*",
		// Encoders and containers.
		"ENCODER*", "ENCODING*", "ENCODED*", "ENCODEDBY", "SOFTWARE", "LAME*", "MP3GAIN_*", "MQA*", "COMPATIBLE_BRANDS", "MAJOR_BRAND", "MINOR_VERSION", "MOOVPOSITION",
		"ORIGINATOR_REFERENCE", "ORIGINATORREFERENCE", "TIME_REFERENCE", "TIMEREFERENCE", "©TOO",
		// Where the files came from: release groups, trackers, scene, shops, web sites.
		"RELEASER", "RELEASE GROUP", "SCENE*", "TRACKER*", "UPLOADED*", "UPLOADER*", "TELEGRAM", "TRKLST", "LOCATION",
		"URL", "WWW*", "WOAR*", "WXXX*", "WEBSITE", "ITUN*", "UNIQUEFILEID*", "GROUPING", "TRACKID", "OWNER", "PURCHASE*",
		// Lyrics live in .lrc files.
		"LYRICS*", "UNSYNCEDLYRICS*", "SYNCEDLYRICS*", "USLT*", "SYLT*",
		// Properties of the audio stream stored as text: the stream itself says it.
		"BITDEPTH", "BIT DEPTH", "BIT_DEPTH", "BITSPERSAMPLE", "BITS PER SAMPLE", "SAMPLERATE", "SAMPLE RATE", "SAMPLE_RATE",
		"SAMPLINGRATE", "SAMPLING RATE", "SAMPLING_RATE", "SAMPLEFREQUENCY", "BITRATE", "CHANNELS", "CODEC",
	}
}

// DefaultKeep lists the tags that stay besides the protected ones.
func DefaultKeep() []string {
	return []string{
		"BPM", "RATING*", "WORK", "ORIGINALARTIST", "ORIGINALALBUM",
	}
}

// DefaultTagPolicy is the policy of a new installation.
func DefaultTagPolicy() TagPolicy {
	return TagPolicy{Remove: DefaultRemove(), Keep: DefaultKeep(), RemoveUnknown: true}
}

// ValidRemoveEntry checks one entry of a removal list: a tag name, optionally
// with a "*" at the end. It reports what is wrong, or "".
func ValidRemoveEntry(e string) string {
	body := strings.TrimSuffix(e, "*")
	switch {
	case strings.TrimSpace(e) != e || e == "":
		return "empty or padded with spaces"
	case len(e) > 64:
		return "too long"
	case strings.Contains(body, "*") || strings.ContainsAny(e, "\x00\r\n\t="):
		return "only a trailing * is allowed"
	case body == "":
		return "a lone * would remove every tag"
	case matchName(Protected, body) && !strings.HasSuffix(e, "*"):
		return "protected tag"
	}
	return ""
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
	case matchName(Protected, key):
		return true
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
	var carried map[string]string
	var aliased []string
	if !p.KeepAliases {
		carried, aliased = carryAliases(have)
		c.Removed = append(c.Removed, aliased...)
	}
	for k, v := range have {
		switch {
		case slices.Contains(aliased, k):
			// carried over to the standard tag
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
	for k, v := range carried {
		if _, ok := c.Result[k]; !ok { // the release's data wins
			c.Result[k] = []string{v}
			c.Changed = append(c.Changed, k)
		}
	}
	slices.Sort(c.Removed)
	slices.Sort(c.Changed)
	return c
}

// PlanCleanup plans cleaning the tags of a file without changing any of the
// data MusicBrainz tags carry: the policy applies, other spellings of standard
// tags move to the standard name, repeated values go.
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
