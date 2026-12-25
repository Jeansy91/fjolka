package importer

import (
	"bytes"
	"encoding/binary"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"go.senan.xyz/taglib"

	"github.com/jeansy91/fjolka/internal/testaudio"
)

func readAll(t *testing.T, p string) []byte {
	t.Helper()
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// apeTag is an APEv2 tag with one text item, header and footer included.
func apeTag(key, val string) []byte {
	item := binary.LittleEndian.AppendUint32(nil, uint32(len(val)))
	item = binary.LittleEndian.AppendUint32(item, 0)
	item = append(item, key...)
	item = append(item, 0)
	item = append(item, val...)
	mk := func(flags uint32) []byte {
		b := []byte("APETAGEX")
		b = binary.LittleEndian.AppendUint32(b, 2000)
		b = binary.LittleEndian.AppendUint32(b, uint32(len(item)+32))
		b = binary.LittleEndian.AppendUint32(b, 1)
		b = binary.LittleEndian.AppendUint32(b, flags)
		return append(b, make([]byte, 8)...)
	}
	out := mk(0xA0000000) // has header, is the header
	out = append(out, item...)
	return append(out, mk(0x80000000)...)
}

func id3v1(title string) []byte {
	b := make([]byte, 128)
	copy(b, "TAG")
	copy(b[3:], title)
	b[127] = 255
	return b
}

// flacComment builds a Vorbis comment block (header and body).
func flacComment(last bool, comments ...string) []byte {
	vendor := "test"
	body := binary.LittleEndian.AppendUint32(nil, uint32(len(vendor)))
	body = append(body, vendor...)
	body = binary.LittleEndian.AppendUint32(body, uint32(len(comments)))
	for _, c := range comments {
		body = binary.LittleEndian.AppendUint32(body, uint32(len(c)))
		body = append(body, c...)
	}
	h := byte(4)
	if last {
		h |= 0x80
	}
	return append([]byte{h, byte(len(body) >> 16), byte(len(body) >> 8), byte(len(body))}, body...)
}

func tagsOf(t *testing.T, p string) map[string][]string {
	t.Helper()
	tg, err := taglib.ReadTags(p)
	if err != nil {
		t.Fatal(err)
	}
	return tg
}

func inspect(t *testing.T, p string) TagReport {
	t.Helper()
	r, err := InspectTags(p)
	if err != nil {
		t.Fatal(err)
	}
	return r
}

// planFor writes the release's tags of the first track into a copy of src.
func writeRelease(t *testing.T, src, dst string) {
	t.Helper()
	rel := release("rel-1", "OK Computer", "", album12[:2])
	rel.ReleaseGroup.ID = "b1392450-e666-3926-a536-22c65f834433"
	f, err := Scan(src)
	if err != nil || len(f.Files) != 1 {
		t.Fatal(err)
	}
	c := BuildTags(f.Files[0].Tags, rel, Tracks(rel)[0], DefaultTagPolicy())
	if _, err := Place(1, []Item{{Src: src, Dst: dst, Tags: c.Result}}); err != nil {
		t.Fatal(err)
	}
}

func TestStripMP3Duplicates(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "in", "a.mp3")
	testaudio.WriteWith(t, src, map[string]string{"title": "Old", "artist": "ID3v2 Artist"}, "-id3v2_version", "3", "-write_id3v1", "1")
	b := readAll(t, src)
	b = append(b, apeTag("Artist", "Ape Artist")...)
	b = append(b, id3v1("Old v1")...)
	if err := os.WriteFile(src, b, 0o644); err != nil {
		t.Fatal(err)
	}
	r := inspect(t, src)
	for _, code := range []string{ProblemID3v2Old, ProblemAPE, ProblemID3v1} {
		if !r.Has(code) {
			t.Errorf("%s not found in %q", code, r)
		}
	}
	dst := filepath.Join(dir, "out", "a.mp3")
	writeRelease(t, src, dst)
	if r := inspect(t, dst); !r.Clean() {
		t.Errorf("written file isn't clean: %s", r)
	}
	out := readAll(t, dst)
	if !bytes.HasPrefix(out, []byte("ID3\x04")) {
		t.Errorf("no ID3v2.4 tag at the start: % x", out[:4])
	}
	if bytes.Contains(out, []byte("APETAGEX")) || bytes.Contains(out[len(out)-128:], []byte("TAG")) {
		t.Error("APE or ID3v1 data left")
	}
	if got := tagsOf(t, dst)["ARTIST"]; !slices.Equal(got, []string{"Radiohead"}) {
		t.Errorf("artist = %v", got)
	}
	if p, err := taglib.ReadProperties(dst); err != nil || p.Length.Milliseconds() < 800 {
		t.Errorf("audio damaged: %v %v", p.Length, err)
	}
}

func TestStripStackedID3v2(t *testing.T) {
	dir := t.TempDir()
	a, b := filepath.Join(dir, "a.mp3"), filepath.Join(dir, "b.mp3")
	testaudio.Write(t, a, map[string]string{"title": "First"})
	testaudio.Write(t, b, map[string]string{"title": "Second"})
	// Two tags in a row, then the audio.
	ab := readAll(t, a)
	l, err := readLayout(a)
	if err != nil || len(l.id3) != 1 {
		t.Fatal(err, l.id3)
	}
	stacked := filepath.Join(dir, "s.mp3")
	if err := os.WriteFile(stacked, append(slices.Clone(ab[:l.id3[0].n]), readAll(t, b)...), 0o644); err != nil {
		t.Fatal(err)
	}
	if r := inspect(t, stacked); !r.Has(ProblemID3v2Many) {
		t.Fatalf("stacked tags not found: %q", r)
	}
	dst := filepath.Join(dir, "out", "s.mp3")
	writeRelease(t, stacked, dst)
	r := inspect(t, dst)
	if !r.Clean() {
		t.Errorf("still stacked: %s", r)
	}
	if got := tagsOf(t, dst)["TITLE"]; len(got) != 1 || got[0] == "First" || got[0] == "Second" {
		t.Errorf("title = %v", got)
	}
}

func TestStripFLACDuplicates(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.flac")
	testaudio.Write(t, src, map[string]string{"title": "Old"})
	b := readAll(t, src)
	l, err := readLayout(src)
	if err != nil || len(l.vorbis) != 1 {
		t.Fatal(err, l.vorbis)
	}
	// A second block after the first, with repeated values, and ID3v1 + ID3v2 around the stream.
	p := l.vorbis[0]
	n := 4 + int(b[p+1])<<16 + int(b[p+2])<<8 + int(b[p+3])
	dup := flacComment(false, "ARTIST=Dup", "ARTIST=Dup", "GENRE=Rock", "GENRE=Metal", "TITLE=Other")
	mixed := slices.Concat(b[:int(p)+n], dup, b[int(p)+n:])
	mixed = append(mixed, id3v1("x")...)
	if err := os.WriteFile(src, mixed, 0o644); err != nil {
		t.Fatal(err)
	}
	r := inspect(t, src)
	for _, code := range []string{ProblemVorbisMany, ProblemID3v1} {
		if !r.Has(code) {
			t.Errorf("%s not found in %q", code, r)
		}
	}
	// Duplicate values inside one block.
	only := filepath.Join(dir, "only.flac")
	testaudio.Write(t, only, nil)
	ob := readAll(t, only)
	ol, _ := readLayout(only)
	if len(ol.vorbis) == 1 {
		q := int(ol.vorbis[0])
		on := 4 + int(ob[q+1])<<16 + int(ob[q+2])<<8 + int(ob[q+3])
		blk := flacComment(ob[q]&0x80 != 0, "ARTIST=Dup", "ARTIST=Dup", "GENRE=Rock", "GENRE=Metal")
		if err := os.WriteFile(only, slices.Concat(ob[:q], blk, ob[q+on:]), 0o644); err != nil {
			t.Fatal(err)
		}
		r := inspect(t, only)
		if !slices.Contains(r.Problems, TagProblem{ProblemDuplicateValue, "ARTIST"}) || len(r.Problems) != 1 {
			t.Errorf("repeated value: %q", r)
		}
		c := PlanCleanup(tagsOf(t, only), DefaultTagPolicy())
		if !slices.Equal(c.Result["ARTIST"], []string{"Dup"}) || !slices.Equal(c.Result["GENRE"], []string{"Rock", "Metal"}) {
			t.Errorf("cleanup keeps wrong values: %v", c.Result)
		}
	} else {
		t.Error("crafted file has no single comment block")
	}

	dst := filepath.Join(dir, "out", "a.flac")
	writeRelease(t, src, dst)
	if r := inspect(t, dst); !r.Clean() {
		t.Errorf("written file isn't clean: %s", r)
	}
	if got := tagsOf(t, dst)["ARTIST"]; !slices.Equal(got, []string{"Radiohead"}) {
		t.Errorf("artist = %v", got)
	}
	if p, err := taglib.ReadProperties(dst); err != nil || p.Length.Milliseconds() < 800 {
		t.Errorf("audio damaged: %v %v", p.Length, err)
	}
}

func TestStripMP4Duplicates(t *testing.T) {
	dir := t.TempDir()
	src := filepath.Join(dir, "a.m4a")
	testaudio.Write(t, src, map[string]string{"title": "Old"})
	l, err := readLayout(src)
	if err != nil || len(l.ilst) != 1 {
		t.Skipf("no single ilst in the generated file: %v %v", err, l.ilst)
	}
	b := readAll(t, src)
	o := int(l.ilst[0])
	n := int(binary.BigEndian.Uint32(b[o:]))
	extra := slices.Clone(b[o : o+n])
	// Grow the enclosing atoms by the size of the copy.
	for _, typ := range []string{"meta", "udta", "moov"} {
		i := bytes.LastIndex(b[:o], []byte(typ))
		if i < 4 {
			t.Skipf("no %s atom before ilst", typ)
		}
		binary.BigEndian.PutUint32(b[i-4:], binary.BigEndian.Uint32(b[i-4:])+uint32(n))
	}
	b = slices.Concat(b[:o+n], extra, b[o+n:])
	if err := os.WriteFile(src, b, 0o644); err != nil {
		t.Fatal(err)
	}
	if r := inspect(t, src); !r.Has(ProblemIlstMany) {
		t.Fatalf("second ilst not found: %q", r)
	}
	dst := filepath.Join(dir, "out", "a.m4a")
	writeRelease(t, src, dst)
	if r := inspect(t, dst); !r.Clean() {
		t.Errorf("written file isn't clean: %s", r)
	}
	if got := tagsOf(t, dst)["ARTIST"]; !slices.Equal(got, []string{"Radiohead"}) {
		t.Errorf("artist = %v", got)
	}
}

func TestInspectOtherFormats(t *testing.T) {
	p := filepath.Join(t.TempDir(), "a.ogg")
	testaudio.Write(t, p, map[string]string{"title": "T"})
	if r := inspect(t, p); !r.Clean() || r.Format != "" {
		t.Errorf("ogg: %q %q", r.Format, r)
	}
	if _, err := InspectTags(filepath.Join(t.TempDir(), "nope.mp3")); err == nil {
		t.Error("missing file accepted")
	}
}

func TestJunkTagsRemoved(t *testing.T) {
	for _, ext := range []string{"mp3", "flac", "m4a", "ogg"} {
		dir := t.TempDir()
		src := filepath.Join(dir, "a."+ext)
		testaudio.Write(t, src, map[string]string{
			"title": "Old", "comment": "ripped by X", "encoded_by": "grp", "WWW": "http://x", "description": "d", "url": "http://y",
			"organization": "grp", "iTunNORM": " 00000", "genre": "Rock", "lyrics": "la la", "REPLAYGAIN_TRACK_GAIN": "-3 dB", "grouping": "g",
		})
		dst := filepath.Join(dir, "out", "a."+ext)
		writeRelease(t, src, dst)
		got := tagsOf(t, dst)
		for _, k := range []string{"COMMENT", "ENCODED_BY", "ENCODEDBY", "WWW", "DESCRIPTION", "PODCASTDESC", "URL", "ITUNNORM", "ENCODER", "GROUPING"} {
			if v, ok := got[k]; ok {
				t.Errorf("%s: %s = %v was kept", ext, k, v)
			}
		}
		if !slices.Equal(got["GENRE"], []string{"Rock"}) {
			t.Errorf("%s: genre = %v", ext, got["GENRE"])
		}
		if ext == "flac" || ext == "ogg" {
			if !slices.Equal(got["REPLAYGAIN_TRACK_GAIN"], []string{"-3 dB"}) {
				t.Errorf("%s: replay gain = %v", ext, got["REPLAYGAIN_TRACK_GAIN"])
			}
		}
		if v, ok := got["LYRICS"]; ok {
			t.Errorf("%s: lyrics %v kept in the tags", ext, v)
		}
		// Label data stays.
		if ext == "flac" || ext == "ogg" {
			if !slices.Equal(got["ORGANIZATION"], []string{"grp"}) && !slices.Equal(got["LABEL"], []string{"grp"}) {
				t.Errorf("%s: label = %v %v", ext, got["ORGANIZATION"], got["LABEL"])
			}
		}
	}
}

func TestNeedsCleaning(t *testing.T) {
	v1 := TagProblem{Code: ProblemID3v1}
	v23 := TagProblem{Code: ProblemID3v2Old, Detail: "2.3"}
	for _, c := range []struct {
		format   string
		problems []TagProblem
		want     bool
	}{
		{"mp3", nil, false},
		{"mp3", []TagProblem{v1, v23}, false},
		{"mp3", []TagProblem{{Code: ProblemID3v2Old, Detail: "2.2"}}, true},
		{"mp3", []TagProblem{v23, {Code: ProblemAPE}}, true},
		{"flac", []TagProblem{v1}, true},
	} {
		if got := (TagReport{Format: c.format, Problems: c.problems}).NeedsCleaning(); got != c.want {
			t.Errorf("%s %v: %v", c.format, c.problems, got)
		}
	}
}
