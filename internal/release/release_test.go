package release

import (
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"
)

func TestParse(t *testing.T) {
	tests := []struct {
		title string
		cats  []int
		want  Info // Format, Codec, BitDepth, Bitrate, SampleRate, Years, Source are compared
	}{
		{"Radiohead - OK Computer (1997) [FLAC]", nil, Info{Format: FLAC, Codec: "flac", Years: []int{1997}}},
		{"Radiohead - OK Computer (1997) FLAC 24bit-96kHz", nil, Info{Format: FLAC24, Codec: "flac", BitDepth: 24, SampleRate: 96000, Years: []int{1997}}},
		{"Radiohead - Kid A (2000) [WEB] [FLAC 24bit/96kHz]", nil, Info{Format: FLAC24, Codec: "flac", BitDepth: 24, SampleRate: 96000, Years: []int{2000}, Source: "web"}},
		{"Radiohead-Kid_A-CD-FLAC-2000-GRP", nil, Info{Format: FLAC, Codec: "flac", Years: []int{2000}, Source: "cd"}},
		{"Radiohead.-.Amnesiac.2001.FLAC-GRP", nil, Info{Format: FLAC, Codec: "flac", Years: []int{2001}}},
		{"Radiohead - Amnesiac [2001][ALAC]", nil, Info{Format: ALAC, Codec: "alac", Years: []int{2001}}},
		{"Radiohead - Amnesiac (2001) Apple Lossless", nil, Info{Format: ALAC, Codec: "alac", Years: []int{2001}}},
		{"Radiohead - OK Computer [MP3 320]", nil, Info{Format: MP3320, Codec: "mp3", Bitrate: 320}},
		{"Radiohead - A Moon Shaped Pool (2016) 320 kbps", nil, Info{Format: MP3320, Codec: "mp3", Bitrate: 320, Years: []int{2016}}},
		{"Radiohead - In Rainbows (2007) [MP3 V0]", nil, Info{Format: MP3V0, Codec: "mp3", Years: []int{2007}}},
		{"Radiohead - In Rainbows (2007) [V0]", nil, Info{Format: MP3V0, Codec: "mp3", Years: []int{2007}}},
		{"Radiohead - Pablo Honey (1993) MP3 VBR", nil, Info{Format: MP3V0, Codec: "mp3", Years: []int{1993}}},
		{"Radiohead - Pablo Honey (1993) [MP3 V2]", nil, Info{Format: MP3V2, Codec: "mp3", Years: []int{1993}}},
		{"Radiohead - The Bends 1995 MP3 256kbps", nil, Info{Format: MP3256, Codec: "mp3", Bitrate: 256, Years: []int{1995}}},
		{"Radiohead - The Bends (1995) [128 kbps]", nil, Info{Format: MP3, Codec: "mp3", Bitrate: 128, Years: []int{1995}}},
		{"Radiohead - Hail to the Thief (2003) AAC 256", nil, Info{Format: AAC256, Codec: "aac", Bitrate: 256, Years: []int{2003}}},
		{"Radiohead - Hail to the Thief (2003) [M4A]", nil, Info{Format: AAC, Codec: "aac", Years: []int{2003}}},
		{"Radiohead - Kid A (2000) OGG", nil, Info{Format: OGG, Codec: "ogg", Years: []int{2000}}},
		{"Björk - Homogenic (1997) [WAV]", nil, Info{Codec: "wav", Years: []int{1997}}},
		{"Björk - Homogenic (1997) [APE]", nil, Info{Codec: "ape", Years: []int{1997}}},
		{"Björk - Homogenic (1997) DSD64 SACD", nil, Info{Codec: "dsd", Years: []int{1997}}},
		{"(Alternative Rock) [CD] Radiohead - OK Computer - 1997, FLAC (tracks+.cue), lossless", nil, Info{Format: FLAC, Codec: "flac", Years: []int{1997}, Source: "cd"}},
		{"Portishead - Dummy [Vinyl] [FLAC 24bit 96kHz] (1994)", nil, Info{Format: FLAC24, Codec: "flac", BitDepth: 24, SampleRate: 96000, Years: []int{1994}, Source: "vinyl"}},
		{"Daft Punk - Random Access Memories (2013) [24-96 Hi-Res] FLAC", nil, Info{Format: FLAC24, Codec: "flac", BitDepth: 24, SampleRate: 96000, Years: []int{2013}}},
		{"Daft Punk - Discovery (2001) [16bit-44.1kHz] FLAC", nil, Info{Format: FLAC, Codec: "flac", BitDepth: 16, SampleRate: 44100, Years: []int{2001}}},
		{"Daft Punk - Homework (1997) Lossless", nil, Info{Format: FLAC, Codec: "lossless", Years: []int{1997}}},
		{"Radiohead - OK Computer OKNOTOK 1997 2017 (2CD) FLAC", nil, Info{Format: FLAC, Codec: "flac", Years: []int{1997, 2017}}},
		{"Radiohead - Kid A", []int{3040}, Info{Format: FLAC, Codec: "lossless", Guessed: true}},
		{"Radiohead - Kid A", []int{3010}, Info{Format: MP3, Codec: "mp3", Guessed: true}},
		{"Radiohead - Kid A", []int{3000}, Info{}},
		{"Radiohead - Kid A [FLAC]", []int{3010}, Info{Format: FLAC, Codec: "flac"}}, // the title beats the category
		{"Radiohead - Kid A [Qobuz] [24-48]", nil, Info{BitDepth: 24, SampleRate: 48000, Source: "web"}},
		{"Radiohead - Kid A (2000) FLAC + MP3 320 [CD]", nil, Info{Format: FLAC, Codec: "flac", Years: []int{2000}, Source: "cd"}},
		{"Sigur Rós - Ágætis byrjun (1999) [WEB FLAC]", nil, Info{Format: FLAC, Codec: "flac", Years: []int{1999}, Source: "web"}},
	}
	for _, tc := range tests {
		t.Run(tc.title, func(t *testing.T) {
			got := Parse(tc.title, tc.cats)
			if got.Format != tc.want.Format || got.Codec != tc.want.Codec || got.BitDepth != tc.want.BitDepth ||
				got.Bitrate != tc.want.Bitrate || got.SampleRate != tc.want.SampleRate || got.Source != tc.want.Source ||
				got.Guessed != tc.want.Guessed || !reflect.DeepEqual(got.Years, tc.want.Years) {
				t.Errorf("Parse(%q) = %+v\nwant %+v", tc.title, got, tc.want)
			}
		})
	}
}

func seeders(n int) *int { return &n }

var (
	lossless = Profile{Formats: []string{FLAC24, FLAC, ALAC, MP3320, MP3V0}, Cutoff: FLAC, MinSeeders: 1}
	flacOnly = Profile{Formats: []string{FLAC24, FLAC, ALAC}, Cutoff: FLAC, MinSeeders: 1}

	okc  = Wanted{Artist: "Radiohead", Title: "OK Computer", Year: 1997, Kind: "album"}
	kidA = Wanted{Artist: "Radiohead", Title: "Kid A", Year: 2000, Kind: "album"}
)

const mb = 1 << 20

func codes(r Result) string {
	var c []string
	for _, x := range r.Rejections {
		c = append(c, x.Code)
	}
	return strings.Join(c, ",")
}

func TestEvaluateMatching(t *testing.T) {
	tests := []struct {
		name   string
		want   Wanted
		title  string
		size   int64
		reject string // expected rejection codes, comma separated; "" = accepted
	}{
		{"plain", okc, "Radiohead - OK Computer (1997) [FLAC]", 300 * mb, ""},
		{"scene", kidA, "Radiohead-Kid_A-CD-FLAC-2000-GRP", 320 * mb, ""},
		{"dots", kidA, "Radiohead.-.Kid.A.2000.FLAC-GRP", 320 * mb, ""},
		{"rutracker prefix", okc, "(Alternative Rock) [CD] Radiohead - OK Computer - 1997, FLAC (tracks+.cue), lossless", 350 * mb, ""},
		{"reissue edition words", okc, "Radiohead - OK Computer (Collector's Edition) [2009 Remastered] FLAC", 700 * mb, ""},
		{"reissue OKNOTOK", okc, "Radiohead - OK Computer OKNOTOK 1997 2017 (2CD) FLAC", 900 * mb, ""},
		{"wanted with edition in title", Wanted{Artist: "Radiohead", Title: "OK Computer (Deluxe Edition)", Kind: "album"}, "Radiohead - OK Computer [FLAC]", 300 * mb, ""},
		{"en dash", Wanted{Artist: "Radiohead", Title: "Amnesiac", Kind: "album"}, "Radiohead – Amnesiac [2001][FLAC]", 300 * mb, ""},
		{"the prefix on artist", Wanted{Artist: "The Strokes", Title: "Is This It", Kind: "album"}, "Strokes - Is This It (2001) FLAC", 250 * mb, ""},
		{"the prefix in release", Wanted{Artist: "Strokes", Title: "Is This It", Kind: "album"}, "The Strokes - Is This It (2001) FLAC", 250 * mb, ""},
		{"diacritics", Wanted{Artist: "Sigur Rós", Title: "Ágætis byrjun", Kind: "album"}, "Sigur Ros - Agaetis Byrjun (1999) FLAC", 300 * mb, ""},
		{"ampersand", Wanted{Artist: "Simon & Garfunkel", Title: "Bookends", Kind: "album"}, "Simon and Garfunkel - Bookends (1968) FLAC", 250 * mb, ""},
		{"apostrophe", Wanted{Artist: "Guns N' Roses", Title: "Appetite for Destruction", Kind: "album"}, "Guns N Roses - Appetite For Destruction (1987) [FLAC]", 400 * mb, ""},
		{"punctuation artist", Wanted{Artist: "AC/DC", Title: "Back in Black", Kind: "album"}, "AC-DC - Back In Black (1980) FLAC", 300 * mb, ""},
		{"joined artist", Wanted{Artist: "AC/DC", Title: "Back in Black", Kind: "album"}, "ACDC - Back In Black (1980) FLAC", 300 * mb, ""},
		{"typo in artist", Wanted{Artist: "Radiohead", Title: "Kid A", Kind: "album"}, "Radiohed - Kid A (2000) FLAC", 300 * mb, ""},
		{"hyphenated artist", Wanted{Artist: "Jay-Z", Title: "The Blueprint", Kind: "album"}, "Jay Z - The Blueprint (2001) FLAC", 300 * mb, ""},
		{"various artists wanted", Wanted{Artist: "Various Artists", Title: "Pulp Fiction", Kind: "album", Compilation: true}, "VA - Pulp Fiction OST (1994) FLAC", 350 * mb, ""},
		{"year in between", okc, "Radiohead - 1997 - OK Computer [FLAC]", 300 * mb, ""},
		{"wrong artist", okc, "Muse - OK Computer (1997) FLAC", 300 * mb, "wrong_artist"},
		{"wrong album", okc, "Radiohead - Kid A (2000) FLAC", 300 * mb, "wrong_album"},
		{"similar artist longer name", Wanted{Artist: "Muse", Title: "Absolution", Kind: "album"}, "Muse Quartet - Absolution Tribute FLAC", 300 * mb, "karaoke"},
		{"artist only", okc, "Radiohead - Discography 1993-2016 [FLAC]", 9000 * mb, "wrong_album,discography,size_large"},
		{"discography with album name", okc, "Radiohead - Discography (1993-2016) - OK Computer + 8 albums FLAC", 9000 * mb, "discography,size_large"},
		{"complete studio albums", kidA, "Radiohead - Complete Studio Albums 1993-2016 FLAC", 8000 * mb, "wrong_album,discography,size_large"},
		{"collection", okc, "Radiohead - Collection (OK Computer, Kid A, Amnesiac) FLAC", 3000 * mb, "discography,size_large"},
		{"best of", okc, "Radiohead - The Best Of (2008) FLAC", 400 * mb, "wrong_album,compilation"},
		{"compilation wanted", Wanted{Artist: "Radiohead", Title: "The Best Of", Kind: "album", Compilation: true}, "Radiohead - The Best Of (2008) FLAC", 400 * mb, ""},
		{"greatest hits wanted by title", Wanted{Artist: "Queen", Title: "Greatest Hits", Kind: "album"}, "Queen - Greatest Hits (1981) FLAC", 500 * mb, ""},
		{"live", okc, "Radiohead - OK Computer (Live at Glastonbury 1997) FLAC", 400 * mb, "live"},
		{"live wanted", Wanted{Artist: "Radiohead", Title: "I Might Be Wrong", Live: true, Kind: "album"}, "Radiohead - I Might Be Wrong (Live at Somewhere 2001) FLAC", 300 * mb, ""},
		{"karaoke", okc, "Radiohead - OK Computer (Karaoke Version) FLAC", 300 * mb, "karaoke"},
		{"tribute", kidA, "Radiohead - Kid A Tribute (2000) FLAC", 300 * mb, "karaoke"},
		{"instrumental", kidA, "Radiohead - Kid A (Instrumentals) FLAC", 300 * mb, "karaoke"},
		{"EP", Wanted{Artist: "Radiohead", Title: "Airbag / How Am I Driving?", Kind: "ep"}, "Radiohead - Airbag - How Am I Driving (1998) EP FLAC", 150 * mb, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Evaluate(tc.want, Candidate{Title: tc.title, Size: tc.size, Torrent: true, Seeders: seeders(10)}, lossless)
			if got := codes(r); got != tc.reject {
				t.Errorf("%q: rejections %q, want %q (%+v)", tc.title, got, tc.reject, r.Rejections)
			}
		})
	}
}

func TestEvaluateFormatAndHealth(t *testing.T) {
	tests := []struct {
		name    string
		title   string
		cats    []int
		size    int64
		seeders *int
		profile Profile
		torrent bool
		reject  string
	}{
		{"flac allowed", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, seeders(5), lossless, true, ""},
		{"mp3 denied by lossless only", "Radiohead - Kid A (2000) MP3 320", nil, 100 * mb, seeders(5), flacOnly, true, "format_not_allowed"},
		{"mp3 v2 denied", "Radiohead - Kid A (2000) MP3 V2", nil, 60 * mb, seeders(5), lossless, true, "format_not_allowed"},
		{"unknown format", "Radiohead - Kid A (2000)", nil, 300 * mb, seeders(5), lossless, true, "format_unknown"},
		{"wav unsupported", "Radiohead - Kid A (2000) WAV", nil, 700 * mb, seeders(5), lossless, true, "format_unknown"},
		{"category guess", "Radiohead - Kid A (2000)", []int{3040}, 300 * mb, seeders(5), lossless, true, ""},
		{"few seeders", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, seeders(0), lossless, true, "few_seeders"},
		{"min seeders 5", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, seeders(3), Profile{Formats: []string{FLAC}, MinSeeders: 5}, true, "few_seeders"},
		{"unknown seeders ok", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, nil, lossless, true, ""},
		{"usenet ignores seeders", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, nil, Profile{Formats: []string{FLAC}, MinSeeders: 5}, false, ""},
		{"ignored word", "Radiohead - Kid A (2000) FLAC Upsampled", nil, 300 * mb, seeders(9), Profile{Formats: []string{FLAC}, Ignored: []string{"upsampled", "mqa"}}, true, "ignored_word"},
		{"ignored phrase", "Radiohead - Kid A (2000) FLAC (Upsampled Fake)", nil, 300 * mb, seeders(9), Profile{Formats: []string{FLAC}, Ignored: []string{"upsampled fake"}}, true, "ignored_word"},
		{"ignored word is a whole word", "Radiohead - Kid A (2000) FLAC", nil, 300 * mb, seeders(9), Profile{Formats: []string{FLAC}, Ignored: []string{"lac"}}, true, ""},
		{"flac too small", "Radiohead - Kid A (2000) FLAC", nil, 20 * mb, seeders(9), lossless, true, "size_small"},
		{"flac too large", "Radiohead - Kid A (2000) FLAC", nil, 4096 * mb, seeders(9), lossless, true, "size_large"},
		{"flac24 large is fine", "Radiohead - Kid A (2000) FLAC 24bit 96kHz", nil, 2400 * mb, seeders(9), lossless, true, ""},
		{"flac24 too small", "Radiohead - Kid A (2000) FLAC 24bit 96kHz", nil, 150 * mb, seeders(9), lossless, true, "size_small"},
		{"mp3 320 fine", "Radiohead - Kid A (2000) MP3 320", nil, 110 * mb, seeders(9), lossless, true, ""},
		{"mp3 320 too big", "Radiohead - Kid A (2000) MP3 320", nil, 1500 * mb, seeders(9), lossless, true, "size_large"},
		{"size unknown", "Radiohead - Kid A (2000) FLAC", nil, 0, seeders(9), lossless, true, ""},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			r := Evaluate(kidA, Candidate{Title: tc.title, Categories: tc.cats, Size: tc.size, Torrent: tc.torrent, Seeders: tc.seeders}, tc.profile)
			if got := codes(r); got != tc.reject {
				t.Errorf("rejections %q, want %q (%+v)", got, tc.reject, r.Rejections)
			}
		})
	}
}

func TestSizeBoundsKinds(t *testing.T) {
	lo, hi := sizeBounds(FLAC, Wanted{Kind: "album"})
	if lo < 90*mb || lo > 150*mb || hi < 1800*mb || hi > 2500*mb {
		t.Errorf("album flac bounds %d..%d MB", lo/mb, hi/mb)
	}
	slo, shi := sizeBounds(FLAC, Wanted{Kind: "single"})
	elo, ehi := sizeBounds(FLAC, Wanted{Kind: "ep"})
	if slo >= elo || elo >= lo || shi >= ehi || ehi >= hi {
		t.Errorf("bounds don't grow with kind: single %d..%d, ep %d..%d, album %d..%d", slo, shi, elo, ehi, lo, hi)
	}
	// A known playing time narrows the range.
	klo, khi := sizeBounds(FLAC, Wanted{Kind: "album", Minutes: 40})
	if klo <= lo || khi >= hi {
		t.Errorf("with 40 minutes: %d..%d MB, typical %d..%d MB", klo/mb, khi/mb, lo/mb, hi/mb)
	}
}

func TestSizeLimit(t *testing.T) {
	_, usual := sizeBounds(FLAC, kidA)
	eval := func(size int64, percent int, none bool) Result {
		p := lossless
		p.SizePercent, p.NoMaxSize = percent, none
		return Evaluate(kidA, Candidate{Title: "Radiohead - Kid A (2000) FLAC", Size: size, Torrent: true, Seeders: seeders(9)}, p)
	}
	for _, tc := range []struct {
		name    string
		size    int64
		percent int
		none    bool
		reject  string
	}{
		{"unset at the bound", usual, 0, false, ""},
		{"100 at the bound", usual, 100, false, ""},
		{"unset above", usual + 1, 0, false, "size_large"},
		{"100 above", usual + 1, 100, false, "size_large"},
		{"200 takes more", usual + 1, 200, false, ""},
		{"200 at its bound", 2 * usual, 200, false, ""},
		{"200 above", 2*usual + 1, 200, false, "size_large"},
		{"50 takes less", usual / 2, 50, false, ""},
		{"50 above", usual/2 + 1, 50, false, "size_large"},
		{"no limit", 1000 * usual, 100, true, ""},
		{"too small with a higher limit", 20 * mb, 500, false, "size_small"},
		{"too small without a limit", 20 * mb, 0, true, "size_small"},
		{"too small with a lower limit", 20 * mb, 50, false, "size_small"},
	} {
		if got := codes(eval(tc.size, tc.percent, tc.none)); got != tc.reject {
			t.Errorf("%s: rejections %q, want %q", tc.name, got, tc.reject)
		}
	}
	r := eval(3*usual, 200, false)
	if want := fmt.Sprintf("%d/%d", 3*usual, 2*usual); len(r.Rejections) != 1 || r.Rejections[0].Detail != want {
		t.Errorf("detail %+v, want %s", r.Rejections, want)
	}
	// Never below the lower bound, and no overflow without an upper one.
	if got := (Profile{SizePercent: 50}).maxSize(80, 100); got != 80 {
		t.Errorf("hi below lo: %d", got)
	}
	if got := (Profile{SizePercent: 1000}).maxSize(0, math.MaxInt64); got != math.MaxInt64 {
		t.Errorf("unbounded scaled to %d", got)
	}
	if MaxAlbumBytes(FLAC) != usual {
		t.Errorf("album bytes %d, want %d", MaxAlbumBytes(FLAC), usual)
	}
}

func TestScoring(t *testing.T) {
	score := func(title string, size int64, s int, p Profile) int {
		r := Evaluate(okc, Candidate{Title: title, Size: size, Torrent: true, Seeders: seeders(s)}, p)
		if !r.Accepted() {
			t.Fatalf("%q rejected: %+v", title, r.Rejections)
		}
		return r.Score
	}
	t.Run("profile order", func(t *testing.T) {
		flac := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 10, lossless)
		mp3 := score("Radiohead - OK Computer (1997) MP3 320", 100*mb, 500, lossless)
		v0 := score("Radiohead - OK Computer (1997) MP3 V0", 80*mb, 500, lossless)
		if flac <= mp3 || mp3 <= v0 {
			t.Errorf("flac %d, mp3 320 %d, v0 %d", flac, mp3, v0)
		}
	})
	t.Run("seeders break ties", func(t *testing.T) {
		a := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 50, lossless)
		b := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 2, lossless)
		if a <= b {
			t.Errorf("50 seeders %d <= 2 seeders %d", a, b)
		}
	})
	t.Run("cutoff caps quality", func(t *testing.T) {
		// Cutoff FLAC: 24-bit isn't worth more than FLAC, so the better seeded one wins ...
		hi := score("Radiohead - OK Computer (1997) FLAC 24bit 96kHz", 1200*mb, 3, lossless)
		cd := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 60, lossless)
		if cd <= hi {
			t.Errorf("flac with 60 seeders %d <= 24 bit with 3 seeders %d", cd, hi)
		}
		// ... with cutoff 24-bit it is.
		p := lossless
		p.Cutoff = FLAC24
		hi = score("Radiohead - OK Computer (1997) FLAC 24bit 96kHz", 1200*mb, 3, p)
		cd = score("Radiohead - OK Computer (1997) FLAC", 300*mb, 60, p)
		if hi <= cd {
			t.Errorf("with cutoff 24-bit: %d <= %d", hi, cd)
		}
		// At equal seeders the better format still wins.
		a := score("Radiohead - OK Computer (1997) FLAC 24bit 96kHz", 1200*mb, 10, lossless)
		b := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 10, lossless)
		if a <= b {
			t.Errorf("same seeders: 24 bit %d <= 16 bit %d", a, b)
		}
	})
	t.Run("preferred words", func(t *testing.T) {
		p := lossless
		p.Preferred = []string{"remastered"}
		a := score("Radiohead - OK Computer (1997) [Remastered] FLAC", 300*mb, 5, p)
		b := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 5, p)
		if a-b < 50 {
			t.Errorf("preferred word adds %d", a-b)
		}
	})
	t.Run("year", func(t *testing.T) {
		exact := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 5, lossless)
		off := score("Radiohead - OK Computer (2012) FLAC", 300*mb, 5, lossless)
		if exact <= off {
			t.Errorf("exact year %d <= other year %d", exact, off)
		}
	})
	t.Run("source", func(t *testing.T) {
		cd := score("Radiohead - OK Computer (1997) [CD] FLAC", 300*mb, 5, lossless)
		vinyl := score("Radiohead - OK Computer (1997) [Vinyl] FLAC", 300*mb, 5, lossless)
		if cd <= vinyl {
			t.Errorf("cd %d <= vinyl %d", cd, vinyl)
		}
	})
	t.Run("extra words cost", func(t *testing.T) {
		clean := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 5, lossless)
		noisy := score("Radiohead - OK Computer Mnesia Sessions Outtakes Rarities (1997) FLAC", 300*mb, 5, lossless)
		if clean <= noisy {
			t.Errorf("clean %d <= noisy %d", clean, noisy)
		}
	})
	t.Run("explicit editions", func(t *testing.T) {
		p := lossless
		p.PreferExplicit = true
		plain := score("Radiohead - OK Computer (1997) FLAC", 300*mb, 5, p)
		expl := score("Radiohead - OK Computer (1997) [Explicit] FLAC", 300*mb, 5, p)
		clean := score("Radiohead - OK Computer (1997) [Clean] FLAC", 300*mb, 500, p)
		edited := score("Radiohead - OK Computer (Edited Version) (1997) FLAC", 300*mb, 500, p)
		mp3clean := score("Radiohead - OK Computer (1997) [Clean] MP3 V0", 80*mb, 500, p)
		if expl <= plain || plain <= clean || plain <= edited {
			t.Errorf("explicit %d, plain %d, clean %d, edited %d", expl, plain, clean, edited)
		}
		// Clean loses even against the worst allowed format, and against fewer seeders.
		mp3 := score("Radiohead - OK Computer (1997) MP3 V0", 80*mb, 1, p)
		if clean >= mp3 || mp3clean >= mp3 {
			t.Errorf("clean flac %d, clean v0 %d, plain v0 %d", clean, mp3clean, mp3)
		}
		// Off: the title is not looked at.
		p.PreferExplicit = false
		if off := score("Radiohead - OK Computer (1997) [Clean] FLAC", 300*mb, 5, p); off < plain-100 {
			t.Errorf("clean with the preference off: %d vs %d", off, plain)
		}
		// A clean release is not rejected.
		r := Evaluate(okc, Candidate{Title: "Radiohead - OK Computer (1997) [Clean] FLAC", Size: 300 * mb, Torrent: true, Seeders: seeders(5)}, lossless)
		if !r.Accepted() {
			t.Errorf("clean release rejected: %+v", r.Rejections)
		}
	})
	t.Run("usenet", func(t *testing.T) {
		r := Evaluate(okc, Candidate{Title: "Radiohead-OK_Computer-1997-FLAC-GRP", Size: 300 * mb}, lossless)
		if !r.Accepted() || r.Score < 3000 {
			t.Errorf("usenet release: %+v", r)
		}
	})
}

func TestSort(t *testing.T) {
	type item struct {
		name string
		r    Result
		s    int
	}
	items := []item{
		{"rejected high", Result{Score: 9000, Rejections: []Rejection{{Code: WrongAlbum}}}, 0},
		{"low", Result{Score: 100}, 1},
		{"tie few", Result{Score: 500}, 1},
		{"tie many", Result{Score: 500}, 9},
		{"top", Result{Score: 900}, 0},
	}
	Sort(items, func(i item) Result { return i.r }, func(i item) int { return i.s })
	var got []string
	for _, i := range items {
		got = append(got, i.name)
	}
	want := []string{"top", "tie many", "tie few", "low", "rejected high"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("order %v, want %v", got, want)
	}
}

func TestFormats(t *testing.T) {
	seen := map[string]bool{}
	for _, f := range Formats {
		if seen[f.Code] || f.Label == "" {
			t.Errorf("bad format %+v", f)
		}
		seen[f.Code] = true
		if _, ok := rates[f.Code]; !ok {
			t.Errorf("no size rates for %s", f.Code)
		}
	}
	if !ValidFormat(FLAC) || ValidFormat("wav") || Label(MP3V0) != "MP3 V0" || Label("x") != "x" {
		t.Error("ValidFormat or Label")
	}
}

func TestUpgradeEditionAndSize(t *testing.T) {
	cases := []struct {
		name, library, release string
		bonus                  int
	}{
		{"same word", "OK Computer (Deluxe Edition)", "Radiohead - OK Computer Deluxe [FLAC]", EditionBonus},
		{"once for two words", "OK Computer (Deluxe Edition)", "Radiohead - OK Computer (Deluxe Edition) [FLAC]", EditionBonus},
		{"other word", "OK Computer (Anniversary)", "Radiohead - OK Computer Deluxe [FLAC]", 0},
		{"plain library title", "OK Computer", "Radiohead - OK Computer Deluxe [FLAC]", 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			cand := Candidate{Title: c.release, Size: 300 * mb}
			w := okc
			plain := Evaluate(w, cand, lossless).Score
			w.Editions = EditionWords(c.library)
			if got := Evaluate(w, cand, lossless).Score - plain; got != c.bonus {
				t.Errorf("bonus %d, want %d", got, c.bonus)
			}
		})
	}
	// An upgrade knows the playing time of the library: too small is refused,
	// longer releases than that are not.
	w := okc
	w.Minutes, w.AtLeast = 60, true
	if r := Evaluate(w, Candidate{Title: "Radiohead - OK Computer [FLAC]", Size: 100 * mb}, lossless); r.Accepted() || r.Rejections[0].Code != TooSmall {
		t.Errorf("small: %+v", r.Rejections)
	}
	w.Minutes = 10
	if r := Evaluate(w, Candidate{Title: "Radiohead - OK Computer [FLAC]", Size: 500 * mb}, lossless); !r.Accepted() {
		t.Errorf("full album for a partial one: %+v", r.Rejections)
	}
}
