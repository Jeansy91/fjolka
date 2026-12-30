package artistinfo

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

const (
	mbBjork   = "87c5dedd-371d-4a53-9f7f-80522fb7f3cb"
	mbNobody  = "11111111-1111-4111-8111-111111111111"
	mbBroken  = "22222222-2222-4222-8222-222222222222"
	mbCallboy = "cf075492-d880-4afc-b87b-d6b03e33dacc"
	fanKey    = "secret-key"
)

func fixture(t testing.TB, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// pngBytes returns a small PNG whose content depends on seed.
func pngBytes(seed int) []byte {
	m := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			m.Set(x, y, color.RGBA{uint8(seed * 40), uint8(x * 30), uint8(y * 30), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, m)
	return b.Bytes()
}

// fakes plays MusicBrainz, Wikidata, Wikipedia, fanart.tv and the image
// host on one server. The answers are real ones, trimmed, except that the
// pictures live on this server.
type fakes struct {
	*httptest.Server
	t  testing.TB
	mu sync.Mutex
	// hits counts requests by path, agents collects User-Agent headers.
	hits   map[string]int
	agents map[string]bool
	// wikipediaStatus makes the first requests to Wikipedia answer with it
	// (429 with Retry-After: 0).
	wikipediaStatus int
	wikipediaFails  int
	// wikidataFails makes Wikidata answer 500.
	wikidataFails bool
	// fanart is the fanart.tv answer, "" for 404.
	fanart string
	// summaryOverride replaces the English summary JSON when set.
	summaryOverride string
	// brokenFixed makes the artist mbBroken answer like a normal one.
	brokenFixed bool
	// onMB is called for every MusicBrainz request.
	onMB func()
}

func (f *fakes) count(prefix string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for k, v := range f.hits {
		if strings.HasPrefix(k, prefix) {
			n += v
		}
	}
	return n
}

// summary returns the Wikipedia summary fixture of lang with its pictures moved to this server.
func (f *fakes) summary(lang string) string {
	s := fixture(f.t, "wikipedia-"+lang+"-bjork.json")
	s = strings.ReplaceAll(s, "https://thumb.wikimedia.org/wikipedia/commons/thumb/0/0f/", f.URL+"/img/thumb/")
	return strings.ReplaceAll(s, "https://upload.wikimedia.org/wikipedia/commons/0/0f/", f.URL+"/img/orig/")
}

func newFakes(t testing.TB) *fakes {
	t.Helper()
	f := &fakes{t: t, hits: map[string]int{}, agents: map[string]bool{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		f.agents[r.Header.Get("User-Agent")] = true
		f.mu.Unlock()
		path := r.URL.Path
		switch {
		case strings.HasPrefix(path, "/mb/ws/2/artist/"):
			if f.onMB != nil {
				f.onMB()
			}
			if r.URL.Query().Get("inc") != "url-rels+aliases" && r.URL.Query().Get("inc") != "url-rels aliases" {
				t.Errorf("MusicBrainz inc: %s", r.URL.RawQuery)
			}
			switch strings.TrimPrefix(path, "/mb/ws/2/artist/") {
			case mbBjork:
				_, _ = w.Write([]byte(fixture(t, "mb-bjork.json")))
			case mbCallboy:
				_, _ = w.Write([]byte(`{"id":"` + mbCallboy + `","name":"Electric Callboy","relations":[],"aliases":[
					{"name":"Eskimo Callboy","type":"Artist name","begin":null,"end":"2022-03-09","ended":true}]}`))
			case mbNobody:
				_, _ = w.Write([]byte(`{"id":"` + mbNobody + `","name":"Nobody","relations":[{"type":"social network","url":{"resource":"https://example.org/nobody"}}]}`))
			case mbBroken:
				if f.brokenFixed {
					_, _ = w.Write([]byte(`{"id":"` + mbBroken + `","name":"Broken","relations":[]}`))
					return
				}
				w.WriteHeader(http.StatusInternalServerError)
			default:
				http.NotFound(w, r)
			}
		case strings.HasPrefix(path, "/wd/wiki/Special:EntityData/"):
			if f.wikidataFails {
				w.WriteHeader(http.StatusInternalServerError)
				return
			}
			if path != "/wd/wiki/Special:EntityData/Q42455.json" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(fixture(t, "wikidata-Q42455.json")))
		case strings.HasPrefix(path, "/wp/"):
			f.wikipedia(w, r)
		case strings.HasPrefix(path, "/fanart/v3/music/"):
			if r.URL.Query().Get("api_key") != fanKey {
				w.WriteHeader(http.StatusUnauthorized)
				return
			}
			if f.fanart == "" {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(strings.ReplaceAll(f.fanart, "{host}", f.URL)))
		case strings.HasPrefix(path, "/img/thumb/"):
			if !strings.Contains(path, "/960px-") {
				t.Errorf("thumbnail width not rewritten: %s", path)
			}
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes(1))
		case strings.HasPrefix(path, "/img/fanart/"):
			w.Header().Set("Content-Type", "image/jpeg")
			_, _ = w.Write(pngBytes(2 + len(path)))
		case path == "/img/notimage":
			_, _ = w.Write([]byte("<html>nope</html>"))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakes) wikipedia(w http.ResponseWriter, r *http.Request) {
	f.mu.Lock()
	fail := f.wikipediaFails > 0
	if fail {
		f.wikipediaFails--
	}
	f.mu.Unlock()
	if fail {
		w.Header().Set("Retry-After", "0")
		w.WriteHeader(f.wikipediaStatus)
		return
	}
	var lang, title string
	if _, err := fmt.Sscanf(r.URL.Path, "/wp/%2s/api/rest_v1/page/summary/", &lang); err != nil {
		http.NotFound(w, r)
		return
	}
	title = r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]
	if title != "Bj%C3%B6rk" && title != "Bj\u00f6rk" {
		http.NotFound(w, r)
		return
	}
	if lang == "en" && f.summaryOverride != "" {
		_, _ = w.Write([]byte(strings.ReplaceAll(f.summaryOverride, "{host}", f.URL)))
		return
	}
	_, _ = w.Write([]byte(f.summary(lang)))
}
