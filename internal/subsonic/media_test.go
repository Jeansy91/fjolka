package subsonic

import (
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"testing"

	"github.com/jeansy91/fjolka/internal/transcode"
)

func TestPlanStream(t *testing.T) {
	mp3 := func(kbps int) streamTarget { f, _ := transcode.Lookup("mp3"); return streamTarget{true, f, kbps} }
	opus := func(kbps int) streamTarget { f, _ := transcode.Lookup("opus"); return streamTarget{true, f, kbps} }
	aac := func(kbps int) streamTarget { f, _ := transcode.Lookup("aac"); return streamTarget{true, f, kbps} }
	raw := streamTarget{}
	cases := []struct {
		name    string
		format  string
		max     int
		src     string
		srcKbps int
		offset  float64
		want    streamTarget
	}{
		{"nothing asked", "", 0, "flac", 900, 0, raw},
		{"raw", "raw", 128, "flac", 900, 0, raw},
		{"raw wins over offset", "raw", 0, "flac", 900, 30, raw},
		{"unknown source format, no limit", "", 0, "wma", 192, 0, raw},
		{"limit below source", "", 128, "flac", 900, 0, mp3(128)},
		{"limit 320 for lossless", "", 320, "flac", 900, 0, mp3(320)},
		{"limit above source", "", 320, "mp3", 192, 0, raw},
		{"limit equals source", "", 192, "mp3", 192, 0, raw},
		{"limit with unknown source bitrate", "", 192, "mp3", 0, 0, mp3(192)},
		{"limit rounded down", "", 200, "flac", 900, 0, mp3(192)},
		{"limit below the lowest", "", 32, "flac", 900, 0, mp3(64)},
		{"format mp3", "mp3", 0, "flac", 900, 0, mp3(192)},
		{"format mp3 at 320", "MP3", 320, "flac", 900, 0, mp3(320)},
		{"format opus", "opus", 96, "flac", 900, 0, opus(96)},
		{"format ogg is opus", "ogg", 0, "flac", 900, 0, opus(128)},
		{"format aac", "aac", 256, "mp3", 320, 0, aac(256)},
		{"format m4a is aac", "m4a", 0, "flac", 900, 0, aac(192)},
		{"same format, small enough", "mp3", 256, "mp3", 192, 0, raw},
		{"same format, no limit", "mp3", 0, "mp3", 320, 0, raw},
		{"same format, too big", "mp3", 128, "mp3", 320, 0, mp3(128)},
		{"format we can't make", "flac", 0, "flac", 900, 0, raw},
		{"format we can't make, with limit", "flac", 128, "flac", 900, 0, mp3(128)},
		{"offset needs a transcode", "", 0, "flac", 900, 30, mp3(320)},
		{"offset with limit", "", 128, "mp3", 128, 30, mp3(128)},
		{"offset with format", "opus", 0, "opus", 96, 30, opus(128)},
		{"negative limit", "", -5, "flac", 900, 0, raw},
	}
	for _, c := range cases {
		got := planStream(c.format, c.max, c.src, c.srcKbps, c.offset)
		if got.Transcode != c.want.Transcode || got.Bitrate != c.want.Bitrate || got.Format.Name != c.want.Format.Name {
			t.Errorf("%s: got %+v, want %+v", c.name, got, c.want)
		}
	}
}

func (e *env) get(method string, hdr map[string]string, kv ...string) (*http.Response, []byte) {
	e.t.Helper()
	req, _ := http.NewRequest("GET", e.url(method, merge(e.authParams(), kv...)), nil)
	for k, v := range hdr {
		req.Header.Set(k, v)
	}
	res, err := http.DefaultTransport.RoundTrip(req)
	if err != nil {
		e.t.Fatal(err)
	}
	defer res.Body.Close()
	body, _ := io.ReadAll(res.Body)
	return res, body
}

func TestStream(t *testing.T) {
	e := newEnv(t)
	crying := ids("tr", e.ids["Crying"])
	flac := ids("tr", e.ids["Come Together"])
	size := e.ok("getSong", "id", crying).obj("song").num("size")

	// Original, with range support for seeking.
	res, body := e.get("stream", nil, "id", crying)
	if res.StatusCode != 200 || res.Header.Get("Content-Type") != "audio/mpeg" || len(body) != size || res.Header.Get("Accept-Ranges") != "bytes" {
		t.Fatalf("raw: %d %s %d/%d", res.StatusCode, res.Header.Get("Content-Type"), len(body), size)
	}
	full := body
	res, body = e.get("stream", map[string]string{"Range": "bytes=10-19"}, "id", crying)
	if res.StatusCode != 206 || res.Header.Get("Content-Range") != "bytes 10-19/"+strconv.Itoa(size) || string(body) != string(full[10:20]) {
		t.Errorf("range: %d %s", res.StatusCode, res.Header.Get("Content-Range"))
	}
	res, _ = e.get("stream", map[string]string{"Range": "bytes=-5"}, "id", crying)
	if res.StatusCode != 206 {
		t.Errorf("suffix range: %d", res.StatusCode)
	}
	res, body = e.get("stream.view", nil, "id", flac, "format", "raw", "maxBitRate", "64")
	if res.Header.Get("Content-Type") != "audio/flac" || res.Header.Get("X-Transcode") != "" || string(body[:4]) != "fLaC" {
		t.Errorf("format=raw: %s %q", res.Header.Get("Content-Type"), body[:4])
	}
	// maxBitRate 0 is "no limit": the original, whatever the format.
	if res, body = e.get("stream", nil, "id", flac, "maxBitRate", "0"); string(body[:4]) != "fLaC" || res.Header.Get("X-Transcode") != "" {
		t.Errorf("maxBitRate=0: %q", body[:4])
	}

	// Transcoding: format and bitrate, including 320.
	for _, c := range []struct {
		kv   []string
		ctyp string
	}{
		{[]string{"format", "mp3", "maxBitRate", "320"}, "audio/mpeg"},
		{[]string{"format", "mp3", "maxBitRate", "128"}, "audio/mpeg"},
		{[]string{"format", "opus", "maxBitRate", "96"}, "audio/ogg"},
		{[]string{"format", "aac", "maxBitRate", "192"}, "audio/aac"},
		{[]string{"maxBitRate", "64"}, "audio/mpeg"}, // a limit alone: MP3
	} {
		res, body := e.get("stream", nil, append([]string{"id", flac}, c.kv...)...)
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != c.ctyp || res.Header.Get("X-Transcode") == "" || len(body) < 1000 {
			t.Errorf("%v: %d %s %q %d bytes", c.kv, res.StatusCode, res.Header.Get("Content-Type"), res.Header.Get("X-Transcode"), len(body))
		}
	}
	// A repeated request is served from the cache (with range support).
	res, _ = e.get("stream", map[string]string{"Range": "bytes=0-99"}, "id", flac, "format", "mp3", "maxBitRate", "320")
	if res.StatusCode != 206 || res.Header.Get("X-Transcode") != "cache" {
		t.Errorf("cached: %d %q", res.StatusCode, res.Header.Get("X-Transcode"))
	}
	// Starting later in the song.
	if res, body := e.get("stream", nil, "id", crying, "timeOffset", "1"); res.StatusCode != 200 || res.Header.Get("X-Transcode") != "live" || res.Header.Get("Content-Type") != "audio/mpeg" {
		t.Errorf("timeOffset: %d %q %d", res.StatusCode, res.Header.Get("X-Transcode"), len(body))
	}
	// Parameters we accept and ignore.
	if res, _ := e.get("stream", nil, "id", crying, "estimateContentLength", "true"); res.StatusCode != 200 {
		t.Errorf("estimateContentLength: %d", res.StatusCode)
	}

	// Download is always the original.
	res, body = e.get("download", nil, "id", flac, "format", "mp3", "maxBitRate", "64")
	if res.StatusCode != 200 || string(body[:4]) != "fLaC" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment; filename=") {
		t.Errorf("download: %d %q %q", res.StatusCode, body[:4], res.Header.Get("Content-Disposition"))
	}

	// Streaming alone doesn't count as a play.
	var plays int
	if err := e.pool.QueryRow(t.Context(), `SELECT count(*) FROM plays`).Scan(&plays); err != nil || plays != 0 {
		t.Errorf("plays after streaming: %d %v", plays, err)
	}

	// Errors: unknown song is 404 (so players give up), bad requests are envelopes.
	res, body = e.get("stream", nil, "id", "tr-999999")
	if res.StatusCode != 404 || !strings.Contains(string(body), `code="70"`) {
		t.Errorf("unknown song: %d %s", res.StatusCode, body)
	}
	e.fail(CodeMissingParam, "stream")
	if res, _ := e.get("stream", nil, "id", "al-1"); res.StatusCode != 404 {
		t.Errorf("album id as song: %d", res.StatusCode)
	}
	// Without login nothing is served.
	res, body = e.rawAs(url.Values{"v": {"1"}, "c": {"x"}}, "stream", "id", crying)
	if strings.HasPrefix(res.Header.Get("Content-Type"), "audio") || !strings.Contains(string(body), "failed") {
		t.Errorf("stream without login: %s %s", res.Header.Get("Content-Type"), body)
	}
	// A file that left the library folder isn't served.
	e.exec(`UPDATE tracks SET path = '/etc/passwd' WHERE id = $1`, e.ids["Crying"])
	if res, _ := e.get("stream", nil, "id", crying); res.StatusCode != 404 {
		t.Errorf("path outside the library: %d", res.StatusCode)
	}
}

func TestCoverArt(t *testing.T) {
	e := newEnv(t)
	debut := ids("al", e.ids["Debut"])
	crying := ids("tr", e.ids["Crying"])
	bjork := ids("ar", e.ids["Björk"])

	for _, id := range []string{debut, crying, bjork, debut + "_4"} { // album, song's album, artist (via an album), revision suffix
		res, body := e.get("getCoverArt", nil, "id", id)
		if res.StatusCode != 200 || res.Header.Get("Content-Type") != "image/png" || len(body) < 100 {
			t.Errorf("%s: %d %s %d", id, res.StatusCode, res.Header.Get("Content-Type"), len(body))
		}
		if e.media.lastSize() != 0 {
			t.Errorf("%s without size asked for %d", id, e.media.lastSize())
		}
	}
	// Sizes snap to the nearest pre-scaled one; big ones to the largest.
	for size, want := range map[string]int{"1": 64, "64": 64, "100": 128, "200": 256, "300": 256, "400": 512, "512": 512, "1200": 512, "0": 0, "-3": 0, "abc": 0} {
		e.get("getCoverArt", nil, "id", debut, "size", size)
		if got := e.media.lastSize(); got != want {
			t.Errorf("size=%s: asked for %d, want %d", size, got, want)
		}
	}
	// The artist photo comes first.
	photo := e.root + "/photo.png"
	if out, err := makeImage(photo); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	e.media.photos[e.ids["Björk"]] = photo
	e.media.sizes = nil
	if _, body := e.get("getCoverArt", nil, "id", bjork); len(body) == 0 || len(e.media.sizes) != 0 {
		t.Errorf("artist photo not used: %d bytes, album covers asked: %v", len(body), e.media.sizes)
	}

	// Not found: albums without a cover, unknown ids, other id kinds. HTTP 404.
	for _, id := range []string{ids("al", e.ids["Homogenic"]), "al-999999", "tr-999999", "ar-999999", ids("ar", e.ids["The Beatles"]), "pl-1", "junk"} {
		res, body := e.get("getCoverArt", nil, "id", id)
		if res.StatusCode != 404 || !strings.Contains(string(body), `code="70"`) {
			t.Errorf("%s: %d %s", id, res.StatusCode, body)
		}
	}
	e.fail(CodeMissingParam, "getCoverArt")
}

func TestGetAvatar(t *testing.T) {
	e := newEnv(t)
	missing := func(name string) {
		t.Helper()
		res, body := e.get("getAvatar", nil, "username", name)
		if res.StatusCode != 404 || !strings.Contains(string(body), `code="70"`) {
			t.Errorf("getAvatar %s: %d %s", name, res.StatusCode, body)
		}
	}
	missing("jens")
	missing("nobody")
	e.fail(CodeMissingParam, "getAvatar")

	e.exec(`UPDATE users SET avatar = $1, avatar_rev = 1700000000000 WHERE username_key = 'jens'`, []byte("jpeg bytes"))
	res, body := e.get("getAvatar", nil, "username", "JENS")
	if res.StatusCode != 200 || string(body) != "jpeg bytes" || res.Header.Get("Content-Type") != "image/jpeg" || res.Header.Get("ETag") == "" {
		t.Errorf("getAvatar: %d %q %v", res.StatusCode, body, res.Header)
	}
	// Everybody may see every picture.
	res, body = e.rawAs(e.tokenAuth("anna", e.annaPW), "getAvatar", "username", "jens")
	if res.StatusCode != 200 || string(body) != "jpeg bytes" {
		t.Errorf("anna getAvatar: %d %q", res.StatusCode, body)
	}
}
