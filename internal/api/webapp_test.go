package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"log/slog"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

func TestWebAppManifest(t *testing.T) {
	var dir string
	srv, _ := setupWith(t, func(d *Deps, _ *pgxpool.Pool, _ *slog.Logger) { dir = d.WebDir })
	url := srv.URL + "/api/app/web"

	client = newClient(t)
	if res := get(t, url, nil); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("signed out: %d", res.StatusCode)
	}
	loginAdmin(t, srv)

	write := func(name, content string) {
		t.Helper()
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write("assets/app-1.js", "let a")
	write("assets.json", "{}")
	write(".hidden", "x")
	write(".dir/file", "x")

	// check compares the manifest with what the normal paths serve.
	check := func(paths ...string) webManifest {
		t.Helper()
		var m webManifest
		getJSON(t, url, &m)
		var got []string
		for _, f := range m.Files {
			got = append(got, f.Path)
			path := "/" + f.Path
			if f.Path == "index.html" {
				path = "/"
			}
			body, err := io.ReadAll(get(t, srv.URL+path, nil).Body)
			if err != nil {
				t.Fatal(err)
			}
			sum := sha256.Sum256(body)
			if f.Size != int64(len(body)) || f.SHA256 != hex.EncodeToString(sum[:]) {
				t.Errorf("%s: %+v does not match what is served", f.Path, f)
			}
		}
		if !slices.Equal(got, paths) {
			t.Errorf("files = %v, want %v", got, paths)
		}
		return m
	}
	first := check("assets.json", "assets/app-1.js", "index.html")

	// Only the time changes: same version.
	later := time.Now().Add(time.Hour)
	if err := os.Chtimes(filepath.Join(dir, "assets.json"), later, later); err != nil {
		t.Fatal(err)
	}
	if m := check("assets.json", "assets/app-1.js", "index.html"); m.Version != first.Version {
		t.Errorf("version changed without a change")
	}
	write("assets.json", "[1]")
	changed := check("assets.json", "assets/app-1.js", "index.html")
	if changed.Version == first.Version {
		t.Error("new content, same version")
	}
	if err := os.Rename(filepath.Join(dir, "assets", "app-1.js"), filepath.Join(dir, "assets", "app-2.js")); err != nil {
		t.Fatal(err)
	}
	if m := check("assets.json", "assets/app-2.js", "index.html"); m.Version == changed.Version {
		t.Error("new path, same version")
	}

	if err := os.Remove(filepath.Join(dir, "index.html")); err != nil {
		t.Fatal(err)
	}
	res := get(t, url, nil)
	var body map[string]string
	if err := json.NewDecoder(res.Body).Decode(&body); err != nil || res.StatusCode != http.StatusNotFound || body["error"] == "" {
		t.Errorf("no index.html: %d %v %v", res.StatusCode, body, err)
	}
	for _, missing := range []string{"", filepath.Join(dir, "nothing")} {
		if _, err := new(webManifestCache).load(missing); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("load(%q): %v", missing, err)
		}
	}
}
