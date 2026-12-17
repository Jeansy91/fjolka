// Package release reads the titles of releases found by indexers ("Artist -
// Album (1997) [FLAC 24bit/96kHz]") and judges whether they are the album a
// person wants, in the quality an admin wants.
//
// It is pure logic without I/O: Parse extracts format, bit depth, year and
// source from a title, Evaluate matches a candidate against a wanted album
// and a quality profile and gives a score or the reasons for rejecting it.
package release

import (
	"regexp"
	"strconv"
	"strings"
)

// Format codes. They are stored in quality profiles and downloads.
const (
	FLAC24 = "flac24"
	FLAC   = "flac"
	ALAC   = "alac"
	MP3320 = "mp3_320"
	MP3V0  = "mp3_v0"
	MP3V2  = "mp3_v2"
	MP3256 = "mp3_256"
	AAC256 = "aac_256"
	AAC    = "aac"
	OGG    = "ogg"
	MP3    = "mp3"
)

// FormatInfo describes a format for editors and labels.
type FormatInfo struct {
	Code     string `json:"code"`
	Label    string `json:"label"`
	Lossless bool   `json:"lossless"`
}

// Formats lists every format a profile can allow, best first.
var Formats = []FormatInfo{
	{FLAC24, "FLAC 24-bit", true},
	{FLAC, "FLAC", true},
	{ALAC, "ALAC", true},
	{MP3320, "MP3 320", false},
	{MP3V0, "MP3 V0", false},
	{MP3256, "MP3 256", false},
	{AAC256, "AAC 256", false},
	{MP3V2, "MP3 V2", false},
	{AAC, "AAC", false},
	{OGG, "Ogg Vorbis / Opus", false},
	{MP3, "MP3 (other)", false},
}

// ValidFormat reports whether code is a known format.
func ValidFormat(code string) bool {
	for _, f := range Formats {
		if f.Code == code {
			return true
		}
	}
	return false
}

// Label is the display name of a format code; unknown codes are returned as is.
func Label(code string) string {
	for _, f := range Formats {
		if f.Code == code {
			return f.Label
		}
	}
	return code
}

// Info is what a release title tells.
type Info struct {
	// Format is a format code, or "" when the title names none or one that
	// isn't supported (WAV, APE, DSD ...).
	Format string
	// Codec is what the title says, even if unsupported: flac, alac, mp3, aac, ogg, wav, ape, dsd, lossless or "".
	Codec    string
	BitDepth int
	// Bitrate in kbit/s for lossy formats, 0 when unknown or VBR.
	Bitrate int
	// SampleRate in Hz, 0 when not named.
	SampleRate int
	// Years are the plausible years in the title, in order.
	Years []int
	// Source is cd, web, vinyl, tape or "".
	Source string
	// Guessed is true when the format comes from the indexer category, not the title.
	Guessed bool
}

var (
	reDepth   = regexp.MustCompile(`\b(16|24|32)[\s\-_]?bits?\b`)
	reDepth2  = regexp.MustCompile(`\b24[\s\-_/]+(44\.1|48|88\.2|96|176\.4|192)\b`)
	reHiRes   = regexp.MustCompile(`\bhi[\s\-_]?res\b`)
	reRate    = regexp.MustCompile(`\b(44\.1|48|88\.2|96|176\.4|192)\s*k\s?hz\b`)
	reRate2   = regexp.MustCompile(`\b24[\s\-_]?bits?[\s\-_/]+(44\.1|48|88\.2|96|176\.4|192)\b`)
	reYear    = regexp.MustCompile(`\b((?:19[5-9]|20[0-3])[0-9])\b`)
	reKbps    = regexp.MustCompile(`\b(320|256|224|192|160|128)\s*(?:kbps|kb/s|kbit/s|kbit|k)\b`)
	reBracket = regexp.MustCompile(`[\[\(\{]\s*(320|256|224|192|160|128)\s*[\]\)\}]`)
	reMP3Rate = regexp.MustCompile(`\b(?:mp3|aac|m4a)[\s\-_\[\(]*(320|256|224|192|160|128)\b`)
	reV0      = regexp.MustCompile(`(?:^|[^a-z0-9])(v0|aps|vbr[\s\-_]*v?0|vbr)(?:$|[^a-z0-9])`)
	reV2      = regexp.MustCompile(`(?:^|[^a-z0-9])(v2|apx)(?:$|[^a-z0-9])`)

	reFlac     = regexp.MustCompile(`\bflac\b`)
	reALAC     = regexp.MustCompile(`\balac\b|apple[\s\-_]lossless`)
	reMP3      = regexp.MustCompile(`\bmp3\b|\blame\b`)
	reAAC      = regexp.MustCompile(`\baac\b|\bm4a\b|itunes[\s\-_]plus`)
	reOgg      = regexp.MustCompile(`\bogg\b|\bvorbis\b|\bopus\b`)
	reWav      = regexp.MustCompile(`\bwav\b`)
	reApe      = regexp.MustCompile(`\bape\b|\bwavpack\b|\bwv\b|\btta\b`)
	reDSD      = regexp.MustCompile(`\bdsd\d*\b|\bsacd\b|\bdvd[\s\-_]?a\b`)
	reLossless = regexp.MustCompile(`\blossless\b`)

	reCD   = regexp.MustCompile(`\bcdda\b|\bcdr?\b|\bcd[\s\-_]?rip\b`)
	reWeb  = regexp.MustCompile(`\bweb\b|\bwebrip\b|\bitunes\b|\bqobuz\b|\bbandcamp\b|\btidal\b|\bbeatport\b|\b7digital\b|\bamazon\b|\bdigital\b`)
	reVin  = regexp.MustCompile(`\bvinyl\b|\blp\b|\bvinyl[\s\-_]?rip\b|\bvl\b|\b12"|\b7"`)
	reTape = regexp.MustCompile(`\bcassette\b|\btape\b`)
)

// Parse reads the format, bit depth, year and source from a release title.
// categories are the Newznab categories of the release: 3040 (lossless) and
// 3010 (MP3) fill in a format the title doesn't name.
func Parse(title string, categories []int) Info {
	t := " " + strings.ToLower(title) + " "
	t = strings.NewReplacer("_", " ", "–", "-", "—", "-").Replace(t)
	// "FLAC.24bit" and "Kid.A.2000.FLAC": dots between words count as spaces,
	// except inside numbers such as 44.1 or 176.4.
	t = dotWords.ReplaceAllString(t, "$1 $2")
	var in Info

	// Codec: the first one named wins (title says "FLAC" before "(MP3 320 also available)").
	type hit struct {
		at    int
		codec string
	}
	best := hit{at: -1}
	for _, c := range []struct {
		re    *regexp.Regexp
		codec string
	}{{reFlac, "flac"}, {reALAC, "alac"}, {reMP3, "mp3"}, {reAAC, "aac"}, {reOgg, "ogg"}, {reWav, "wav"}, {reApe, "ape"}, {reDSD, "dsd"}} {
		if loc := c.re.FindStringIndex(t); loc != nil && (best.at < 0 || loc[0] < best.at) {
			best = hit{loc[0], c.codec}
		}
	}
	in.Codec = best.codec
	if in.Codec == "" && reLossless.MatchString(t) {
		in.Codec = "lossless"
	}

	if m := reDepth.FindStringSubmatch(t); m != nil {
		in.BitDepth, _ = strconv.Atoi(m[1])
	} else if reDepth2.MatchString(t) || reHiRes.MatchString(t) {
		in.BitDepth = 24
	}
	if m := reRate.FindStringSubmatch(t); m != nil {
		in.SampleRate = hz(m[1])
	} else if m := reRate2.FindStringSubmatch(t); m != nil {
		in.SampleRate = hz(m[1])
	} else if m := reDepth2.FindStringSubmatch(t); m != nil {
		in.SampleRate = hz(m[1])
	}

	vbr0, vbr2 := false, false
	if in.Codec == "mp3" || in.Codec == "" || in.Codec == "aac" {
		for _, re := range []*regexp.Regexp{reKbps, reMP3Rate, reBracket} {
			if m := re.FindStringSubmatch(t); m != nil {
				in.Bitrate, _ = strconv.Atoi(m[1])
				break
			}
		}
		if in.Bitrate == 0 {
			vbr2 = reV2.MatchString(t)
			vbr0 = !vbr2 && reV0.MatchString(t)
		}
		if in.Codec == "" && (in.Bitrate > 0 || vbr0 || vbr2) {
			in.Codec = "mp3"
		}
	}

	for _, m := range reYear.FindAllStringSubmatch(t, -1) {
		y, _ := strconv.Atoi(m[1])
		in.Years = append(in.Years, y)
	}

	switch {
	case reVin.MatchString(t):
		in.Source = "vinyl"
	case reTape.MatchString(t):
		in.Source = "tape"
	case reWeb.MatchString(t):
		in.Source = "web"
	case reCD.MatchString(t):
		in.Source = "cd"
	}

	switch in.Codec {
	case "flac", "lossless":
		in.Format = FLAC
		if in.BitDepth >= 24 {
			in.Format = FLAC24
		}
	case "alac":
		in.Format = ALAC
	case "mp3":
		switch {
		case vbr2:
			in.Format = MP3V2
		case vbr0:
			in.Format = MP3V0
		case in.Bitrate >= 320:
			in.Format = MP3320
		case in.Bitrate >= 256:
			in.Format = MP3256
		default:
			in.Format = MP3
		}
	case "aac":
		in.Format = AAC
		if in.Bitrate == 256 {
			in.Format = AAC256
		}
	case "ogg":
		in.Format = OGG
	case "":
		for _, c := range categories {
			switch c {
			case 3040:
				in.Format, in.Codec, in.Guessed = FLAC, "lossless", true
			case 3010:
				in.Format, in.Codec, in.Guessed = MP3, "mp3", true
			}
		}
	}
	return in
}

var dotWords = regexp.MustCompile(`([a-z])\.|\.([a-z])`)

func hz(s string) int {
	f, err := strconv.ParseFloat(s, 64)
	if err != nil {
		return 0
	}
	return int(f*1000 + 0.5)
}
