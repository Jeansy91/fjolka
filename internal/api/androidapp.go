package api

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"github.com/jeansy91/fjolka/internal/auth"
	"github.com/jeansy91/fjolka/internal/logsafe"
)

// The server brings the Android app that fits to it (docs/android.md): the
// container image holds the signed APK and a JSON file with its version.
const (
	androidAPKPath  = "/api/app/android/apk"
	androidAPKName  = "fjolka.apk"
	androidInfoName = "fjolka.json"
)

var errNoApp = errors.New("no Android app")

// androidApp reads the app from dir. Hashing the APK is remembered for as long
// as its size and modification time stay the same.
type androidApp struct {
	dir string

	mu      sync.Mutex
	size    int64
	modTime time.Time
	sum     string
}

type androidAppInfo struct {
	VersionCode int64  `json:"versionCode"`
	VersionName string `json:"versionName"`
	Size        int64  `json:"size"`
	SHA256      string `json:"sha256"`
}

// open returns the APK, positioned at its start, with what is known about it.
// The caller closes the file. Size and hash belong to the returned file, even
// when the one in the folder is replaced meanwhile.
func (a *androidApp) open() (*os.File, androidAppInfo, error) {
	var info androidAppInfo
	if a.dir == "" {
		return nil, info, errNoApp
	}
	meta, err := os.Open(filepath.Join(a.dir, androidInfoName))
	if err != nil {
		return nil, info, err
	}
	defer meta.Close()
	if err := json.NewDecoder(io.LimitReader(meta, 4<<10)).Decode(&info); err != nil {
		return nil, info, err
	}
	if info.VersionCode <= 0 {
		return nil, info, errors.New(androidInfoName + ": versionCode must be positive")
	}
	f, err := os.Open(filepath.Join(a.dir, androidAPKName))
	if err != nil {
		return nil, info, err
	}
	fi, err := f.Stat()
	if err == nil && !fi.Mode().IsRegular() {
		err = errors.New(androidAPKName + " is not a file")
	}
	if err == nil {
		info.Size = fi.Size()
		info.SHA256, err = a.hash(f, fi)
	}
	if err != nil {
		_ = f.Close()
		return nil, info, err
	}
	return f, info, nil
}

func (a *androidApp) hash(f *os.File, fi os.FileInfo) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if a.sum != "" && a.size == fi.Size() && a.modTime.Equal(fi.ModTime()) {
		return a.sum, nil
	}
	h := sha256.New()
	if _, err := io.Copy(h, io.NewSectionReader(f, 0, fi.Size())); err != nil {
		return "", err
	}
	a.size, a.modTime, a.sum = fi.Size(), fi.ModTime(), hex.EncodeToString(h.Sum(nil))
	return a.sum, nil
}

func (s *Server) androidAppRoutes(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/app/android", s.authed(s.androidAppInfo))
	mux.HandleFunc("POST /api/app/android/link", s.authed(optional(s.keys != nil, s.androidAPKLink)))
}

// androidAPKLink hands out an address of the APK that works for a short while
// without a session: the app passes it to the phone's browser.
func (s *Server) androidAPKLink(w http.ResponseWriter, r *http.Request) {
	f, _, ok := s.openAndroidApp(w)
	if !ok {
		return
	}
	_ = f.Close()
	token := s.keys.NewAPKToken(currentUser(r).ID, time.Now().Add(auth.APKTokenTTL))
	w.Header().Set("Cache-Control", "no-store")
	writeJSON(w, r, map[string]string{"url": androidAPKPath + "?token=" + url.QueryEscape(token)})
}

// apkAuthed accepts a valid token of androidAPKLink instead of a session. The
// token is in the query, which is never logged (logPath).
func (s *Server) apkAuthed(next http.HandlerFunc) http.HandlerFunc {
	session := s.authed(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if token := r.URL.Query().Get("token"); token != "" && s.keys != nil {
			if id, ok := s.keys.ParseAPKToken(token, time.Now()); ok {
				switch _, err := s.auth.UserByID(r.Context(), id); {
				case err == nil:
					next(w, r)
					return
				case !errors.Is(err, auth.ErrNotFound):
					s.fail(w, r, err)
					return
				}
			}
		}
		session(w, r)
	}
}

// openAndroidApp answers 404 itself when there is no usable app.
func (s *Server) openAndroidApp(w http.ResponseWriter) (*os.File, androidAppInfo, bool) {
	f, info, err := s.app.open()
	if err != nil {
		// A server without an app is normal; a broken one is worth a line.
		if !errors.Is(err, errNoApp) && !errors.Is(err, fs.ErrNotExist) {
			s.log.Warn("android app unusable", "err", logsafe.Err(err))
		}
		writeError(w, http.StatusNotFound, "not found")
		return nil, info, false
	}
	return f, info, true
}

func (s *Server) androidAppInfo(w http.ResponseWriter, r *http.Request) {
	f, info, ok := s.openAndroidApp(w)
	if !ok {
		return
	}
	_ = f.Close()
	writeJSON(w, r, info)
}

// androidAPK sends the app; http.ServeContent handles HEAD, Range, If-Range
// and If-None-Match. There is no write timeout, so slow downloads finish.
func (s *Server) androidAPK(w http.ResponseWriter, r *http.Request) {
	f, info, ok := s.openAndroidApp(w)
	if !ok {
		return
	}
	defer f.Close()
	h := w.Header()
	h.Set("Content-Type", "application/vnd.android.package-archive")
	h.Set("Content-Disposition", `attachment; filename="`+apkFileName(info.VersionName)+`"`)
	h.Set("Cache-Control", "private, no-cache")
	h.Set("ETag", `"`+info.SHA256+`"`)
	// No modification time: the ETag alone says whether the file changed, and
	// an image built again must not look unchanged because of an old date.
	http.ServeContent(w, r, "", time.Time{}, f)
}

// apkFileName is the name the download is saved as. The version comes from a
// file, so only harmless characters of it are used.
func apkFileName(version string) string {
	version = strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '.' || r == '_' || r == '-' {
			return r
		}
		return -1
	}, version)
	if version == "" {
		return androidAPKName
	}
	return "fjolka-" + version + ".apk"
}
