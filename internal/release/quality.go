package release

import "strings"

// Rank is the position of a format in the global quality order of Formats,
// best first (0 is FLAC 24-bit). Unknown codes give -1.
func Rank(code string) int {
	for i, f := range Formats {
		if f.Code == code {
			return i
		}
	}
	return -1
}

// Better reports whether format a is better than format b in the global
// order. Unknown formats are never better and nothing is better than them
// when they are the first argument; with an unknown b, a known a is better.
func Better(a, b string) bool {
	ra, rb := Rank(a), Rank(b)
	switch {
	case ra < 0:
		return false
	case rb < 0:
		return true
	}
	return ra < rb
}

// FormatOf names the format of an audio file already in the library or in a
// download: the extension (without the dot), the codec the tag library reports,
// the bit rate in kbit/s and the bit depth. It returns "" for files that don't
// fit a profile format (WAV, WavPack, APE ...), which are never upgraded.
//
// MP3 and AAC are told apart by bit rate, which for variable bit rate is the
// average: from 310 kbit/s counts as 320, from 245 as V0 (a 256 CBR file is
// taken for V0, which errs on the side of not upgrading), from 200 as V2.
func FormatOf(ext, codec string, bitrate, bitDepth int) string {
	ext = strings.TrimPrefix(strings.ToLower(ext), ".")
	codec = strings.ToLower(codec)
	switch ext {
	case "flac":
		if bitDepth >= 24 {
			return FLAC24
		}
		return FLAC
	case "mp3":
		switch {
		case bitrate >= 310:
			return MP3320
		case bitrate >= 245:
			return MP3V0
		case bitrate >= 200:
			return MP3V2
		}
		return MP3
	case "m4a", "mp4", "aac":
		if strings.Contains(codec, "alac") || strings.Contains(codec, "lossless") {
			return ALAC
		}
		if bitrate >= 250 {
			return AAC256
		}
		return AAC
	case "ogg", "oga", "opus":
		return OGG
	}
	return ""
}

// BelowCutoff reports whether a file format is worse than the target of a
// profile: its cutoff, or when it has none its best format. Formats outside
// the global order (unknown) are never below.
func BelowCutoff(have string, p Profile) bool {
	target := p.Cutoff
	if target == "" && len(p.Formats) > 0 {
		target = p.Formats[0]
	}
	if Rank(have) < 0 || Rank(target) < 0 {
		return false
	}
	return Rank(have) > Rank(target)
}
