package artwork

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeansy91/fjolka/internal/musicbrainz"
)

const (
	rgDamn      = "11111111-aaaa-4aaa-8aaa-000000000001"
	relExplicit = "22222222-aaaa-4aaa-8aaa-000000000001"
	relClean    = "22222222-aaaa-4aaa-8aaa-000000000002"
	relNoFront  = "22222222-aaaa-4aaa-8aaa-000000000003"
	relPlain    = "22222222-aaaa-4aaa-8aaa-000000000004"
	rgOnlyPlain = "11111111-aaaa-4aaa-8aaa-000000000002"
	relOnly     = "22222222-aaaa-4aaa-8aaa-000000000010"
	rgNothing   = "11111111-aaaa-4aaa-8aaa-000000000003"
	fanartKey   = "secret-key"
)

// pngBytes returns a small PNG whose content depends on seed.
func pngBytes(seed int) []byte {
	img := image.NewRGBA(image.Rect(0, 0, 8, 8))
	for x := 0; x < 8; x++ {
		for y := 0; y < 8; y++ {
			img.Set(x, y, color.RGBA{uint8(seed * 40), uint8(x * 30), uint8(y * 30), 255})
		}
	}
	var b bytes.Buffer
	_ = png.Encode(&b, img)
	return b.Bytes()
}

// fakes plays MusicBrainz, the Cover Art Archive and fanart.tv on one server.
type fakes struct {
	*httptest.Server
	mu   sync.Mutex
	hits map[string]int
	// failCAA makes Cover Art Archive lookups answer 500.
	failCAA bool
	// failRelease makes /release/{id} (the JSON that redirects to archive.org) answer 502.
	failRelease bool
	// failMB makes MusicBrainz answer 503 (busy).
	failMB bool
	// failApple makes the Apple Music search answer 500.
	failApple bool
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

func (f *fakes) caaJSON(rel string, images ...string) string {
	var parts []string
	for i, name := range images {
		parts = append(parts, fmt.Sprintf(`{"approved":true,"front":true,"back":false,"comment":"","id":%[2]d,"types":["Front"],
		 "image":"%[1]s/img/%[3]s.png","thumbnails":{"250":"%[1]s/img/%[3]s-250.png","500":"%[1]s/img/%[3]s-500.png","1200":"%[1]s/img/%[3]s-1200.png"}}`,
			f.URL, int64(40830094287)+int64(i), name))
	}
	return `{"release":"https://musicbrainz.org/release/` + rel + `","images":[` + strings.Join(parts, ",") + `]}`
}

func newFakes(t *testing.T) *fakes {
	t.Helper()
	f := &fakes{hits: map[string]int{}}
	f.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		f.mu.Lock()
		f.hits[r.URL.Path]++
		f.mu.Unlock()
		path := r.URL.Path
		switch {
		case path == "/ws/2/release" && f.failMB:
			http.Error(w, "server busy", http.StatusServiceUnavailable)
		case strings.HasPrefix(path, "/release-group/"):
			if f.failCAA {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			if strings.TrimPrefix(path, "/release-group/") != rgDamn {
				http.NotFound(w, r)
				return
			}
			_, _ = w.Write([]byte(f.caaJSON(rgDamn, "group")))
		case path == "/search":
			if f.failApple {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			w.Header().Set("Content-Type", "text/javascript; charset=utf-8")
			_, _ = fmt.Fprintf(w, `{"resultCount":3,"results":[
			 {"wrapperType":"collection","collectionType":"Album","collectionId":1,"collectionName":"A (Deluxe Edition)","artistName":"Artist A",
			  "artworkUrl100":"%[1]s/img/apple1/100x100bb.jpg","collectionExplicitness":"cleaned","releaseDate":"2014-03-04T08:00:00Z"},
			 {"wrapperType":"collection","collectionType":"Album","collectionId":2,"collectionName":"Other","artistName":"Artist A",
			  "artworkUrl100":"%[1]s/img/apple2/100x100bb.jpg","collectionExplicitness":"notExplicit","releaseDate":"2015-01-01T08:00:00Z"},
			 {"wrapperType":"collection","collectionType":"Album","collectionId":3,"collectionName":"A","artistName":"Artist A",
			  "artworkUrl100":"%[1]s/img/apple3/100x100bb.jpg","collectionExplicitness":"explicit","releaseDate":"2014-03-04T08:00:00Z"}]}`, f.URL)
		case path == "/ws/2/release":
			switch r.URL.Query().Get("release-group") {
			case rgDamn:
				_, _ = fmt.Fprintf(w, `{"release-count":4,"releases":[
				 {"id":%q,"status":"Official","country":"US","date":"2017-04-14","disambiguation":"explicit, with Parental Advisory","cover-art-archive":{"front":true,"count":1}},
				 {"id":%q,"status":"Official","country":"US","date":"2017-04-21","disambiguation":"clean, no Parental Advisory","cover-art-archive":{"front":true,"count":1}},
				 {"id":%q,"status":"Official","country":"JP","date":"2017-05-01","disambiguation":"","cover-art-archive":{"front":false,"count":0}},
				 {"id":%q,"status":"Official","country":"GB","date":"2017-04-14","disambiguation":"","cover-art-archive":{"front":true,"count":1}}]}`,
					relExplicit, relClean, relNoFront, relPlain)
			case rgOnlyPlain:
				_, _ = fmt.Fprintf(w, `{"release-count":1,"releases":[{"id":%q,"status":"Official","country":"DE","date":"2010","cover-art-archive":{"front":true}}]}`, relOnly)
			default:
				_, _ = w.Write([]byte(`{"release-count":0,"releases":[]}`))
			}
		case strings.HasPrefix(path, "/release/"):
			if f.failRelease {
				http.Error(w, "bad gateway", http.StatusBadGateway)
				return
			}
			if f.failCAA {
				http.Error(w, "boom", http.StatusInternalServerError)
				return
			}
			switch strings.TrimPrefix(path, "/release/") {
			case relExplicit:
				_, _ = w.Write([]byte(f.caaJSON(relExplicit, "explicit")))
			case relClean:
				_, _ = w.Write([]byte(f.caaJSON(relClean, "clean")))
			case relPlain:
				_, _ = w.Write([]byte(f.caaJSON(relPlain, "plain")))
			case relOnly:
				_, _ = w.Write([]byte(f.caaJSON(relOnly, "only")))
			default:
				http.NotFound(w, r)
			}
		case strings.HasPrefix(path, "/v3/music/albums/"):
			if r.URL.Query().Get("api_key") != fanartKey {
				http.Error(w, "no key", http.StatusUnauthorized)
				return
			}
			if strings.TrimPrefix(path, "/v3/music/albums/") != rgDamn {
				http.NotFound(w, r)
				return
			}
			_, _ = fmt.Fprintf(w, `{"name":"Kendrick Lamar","albums":{%q:{"albumcover":[{"id":"1","url":"%s/fanart/albums/damn.png","likes":"7"}]}}}`, rgDamn, f.URL)
		case strings.HasPrefix(path, "/v3/music/"):
			_, _ = w.Write([]byte(`{"name":"Kendrick Lamar","artistthumb":[{"id":"1","url":"https://assets.fanart.tv/fanart/a.jpg","likes":"3"}],
			 "artistbackground":[{"id":"2","url":"https://assets.fanart.tv/fanart/b.jpg","likes":"1"}],"hdmusiclogo":[],"musicbanner":[{"id":"3","url":"https://assets.fanart.tv/fanart/c.jpg","likes":"0"}]}`))
		case strings.HasPrefix(path, "/img/"), strings.HasPrefix(path, "/fanart/"), strings.HasPrefix(path, "/preview/"):
			seed := len(path)
			w.Header().Set("Content-Type", "image/png")
			_, _ = w.Write(pngBytes(seed))
		default:
			http.NotFound(w, r)
		}
	}))
	t.Cleanup(f.Close)
	return f
}

func (f *fakes) finder(key string) *Finder {
	return &Finder{
		MB:     musicbrainz.New(musicbrainz.Options{BaseURL: f.URL, Retries: 1, Backoff: time.Millisecond}),
		CAA:    NewCAA(f.URL, "test"),
		Fanart: NewFanart(f.URL, key, "test"),
	}
}
