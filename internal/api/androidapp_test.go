package api

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestAndroidApp(t *testing.T) {
	dir := t.TempDir()
	srv, _ := setupWith(t, func(d *Deps, _ *pgxpool.Pool, _ *slog.Logger) { d.AppDir = dir })
	info, apk := srv.URL+"/api/app/android", srv.URL+androidAPKPath

	client = newClient(t)
	for _, url := range []string{info, apk} {
		if res := get(t, url, nil); res.StatusCode != http.StatusUnauthorized {
			t.Fatalf("signed out %s: %d", url, res.StatusCode)
		}
	}
	loginAdmin(t, srv)

	wantMissing := func(what string) {
		t.Helper()
		for _, url := range []string{info, apk} {
			res := get(t, url, nil)
			var body map[string]string
			if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != http.StatusNotFound || body["error"] == "" {
				t.Errorf("%s, %s: %d %v %v", what, url, res.StatusCode, body, err)
			}
		}
	}
	write := func(name string, data []byte) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), data, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	wantMissing("empty folder")
	content := bytes.Repeat([]byte("fjolka apk "), 1000)
	write(androidAPKName, content)
	wantMissing("no json")
	write(androidInfoName, []byte("{"))
	wantMissing("broken json")
	write(androidInfoName, []byte(`{"versionCode":0,"versionName":"0.4.0"}`))
	wantMissing("version code 0")
	write(androidInfoName, []byte(`{"versionCode":123,"versionName":"0.4.0\"/../x y"}`))

	sum := func(b []byte) string {
		s := sha256.Sum256(b)
		return hex.EncodeToString(s[:])
	}
	checkInfo := func(content []byte) {
		t.Helper()
		res := get(t, info, nil)
		var got androidAppInfo
		if err := json.NewDecoder(res.Body).Decode(&got); err != nil || res.StatusCode != http.StatusOK {
			t.Fatalf("info: %d %v", res.StatusCode, err)
		}
		want := androidAppInfo{VersionCode: 123, VersionName: "0.4.0\"/../x y", Size: int64(len(content)), SHA256: sum(content)}
		if got != want {
			t.Errorf("info = %+v, want %+v", got, want)
		}
	}
	// Several requests at once share the cached hash.
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			res, err := client.Get(info)
			if err != nil {
				t.Error(err)
				return
			}
			defer res.Body.Close()
			if res.StatusCode != http.StatusOK {
				t.Errorf("concurrent: %d", res.StatusCode)
			}
		})
	}
	wg.Wait()
	checkInfo(content)

	res := get(t, apk, map[string]string{"Accept-Encoding": "gzip"})
	body, err := io.ReadAll(res.Body)
	if err != nil || res.StatusCode != http.StatusOK || !bytes.Equal(body, content) {
		t.Fatalf("download: %d, %d bytes, %v", res.StatusCode, len(body), err)
	}
	etag := `"` + sum(content) + `"`
	for header, want := range map[string]string{
		"Content-Type":        "application/vnd.android.package-archive",
		"Content-Disposition": `attachment; filename="fjolka-0.4.0..xy.apk"`,
		"Cache-Control":       "private, no-cache",
		"Content-Encoding":    "",
		"Accept-Ranges":       "bytes",
		"ETag":                etag,
	} {
		if got := res.Header.Get(header); got != want {
			t.Errorf("%s = %q, want %q", header, got, want)
		}
	}

	res = get(t, apk, map[string]string{"Range": "bytes=7-16", "If-Range": etag})
	if body, err = io.ReadAll(res.Body); err != nil || res.StatusCode != http.StatusPartialContent || !bytes.Equal(body, content[7:17]) {
		t.Errorf("range: %d %q %v", res.StatusCode, body, err)
	}
	if res = get(t, apk, map[string]string{"If-None-Match": etag}); res.StatusCode != http.StatusNotModified {
		t.Errorf("revalidation: %d", res.StatusCode)
	}
	head := send(t, client, http.MethodHead, apk, nil)
	if head.StatusCode != http.StatusOK || head.ContentLength != int64(len(content)) {
		t.Errorf("head: %d, %d bytes", head.StatusCode, head.ContentLength)
	}

	// A new file of the same size is hashed again.
	content = bytes.Repeat([]byte("another apk"), 1000)
	write(androidAPKName, content)
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, androidAPKName), later, later); err != nil {
		t.Fatal(err)
	}
	checkInfo(content)
}

func TestAndroidAppOff(t *testing.T) {
	srv, _ := setup(t)
	loginAdmin(t, srv)
	for _, url := range []string{srv.URL + "/api/app/android", srv.URL + androidAPKPath} {
		if res := get(t, url, nil); res.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %d", url, res.StatusCode)
		}
	}
}

func TestAPKFileName(t *testing.T) {
	for in, want := range map[string]string{
		"0.4.0": "fjolka-0.4.0.apk", "edge-1a2b3c4": "fjolka-edge-1a2b3c4.apk",
		"": "fjolka.apk", "\"\r\n;ü": "fjolka.apk",
	} {
		if got := apkFileName(in); got != want {
			t.Errorf("apkFileName(%q) = %q, want %q", in, got, want)
		}
	}
}
