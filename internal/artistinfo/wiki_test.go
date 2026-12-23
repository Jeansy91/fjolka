package artistinfo

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"
)

func newTestWiki(f *fakes) *Wiki {
	return NewWiki(WikiOptions{
		WikidataURL: f.URL + "/wd", WikipediaURL: f.URL + "/wp/{lang}", UserAgent: "Fjolka/test ( https://example.org )",
		Delay: time.Nanosecond, Backoff: time.Millisecond, Retries: 2,
	})
}

func TestEntity(t *testing.T) {
	f := newFakes(t)
	w := newTestWiki(f)
	e, err := w.Entity(context.Background(), "Q42455")
	if err != nil {
		t.Fatal(err)
	}
	if e.Titles["de"] != "Björk" || e.Titles["en"] != "Björk" || len(e.Titles) != 2 || e.Website != "https://bjork.com" {
		t.Errorf("entity: %+v", e)
	}
	if !f.agents["Fjolka/test ( https://example.org )"] || len(f.agents) != 1 {
		t.Errorf("user agents: %v", f.agents)
	}
	if _, err := w.Entity(context.Background(), "Q1"); !errors.Is(err, ErrNotFound) {
		t.Errorf("unknown item: %v", err)
	}
}

func TestSummary(t *testing.T) {
	f := newFakes(t)
	w := newTestWiki(f)
	s, err := w.Summary(context.Background(), "de", "Björk")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(s.Extract, "Björk Guðmundsdóttir") || s.PageURL != "https://de.wikipedia.org/wiki/Bj%C3%B6rk" ||
		s.ImageURL != f.URL+"/img/thumb/Bjork_Orkestral_Paris_%28cropped%29.png/960px-Bjork_Orkestral_Paris_%28cropped%29.png" {
		t.Errorf("summary: %+v", s)
	}
	if !w.AllowedImage(s.ImageURL) {
		t.Error("the configured mirror's pictures must be allowed")
	}
	if _, err := w.Summary(context.Background(), "en", "Nothing here"); !errors.Is(err, ErrNotFound) {
		t.Errorf("missing page: %v", err)
	}
	f.summaryOverride = `{"type":"disambiguation","title":"Björk","extract":"Björk may refer to:"}`
	if _, err := w.Summary(context.Background(), "en", "Björk"); !errors.Is(err, ErrNotFound) {
		t.Errorf("disambiguation page: %v", err)
	}
}

func TestBusyServer(t *testing.T) {
	f := newFakes(t)
	w := newTestWiki(f)
	f.wikipediaStatus, f.wikipediaFails = 429, 2
	if _, err := w.Summary(context.Background(), "en", "Björk"); err != nil {
		t.Fatalf("two 429s with Retry-After must be retried: %v", err)
	}
	f.wikipediaStatus, f.wikipediaFails = 503, 10
	if _, err := w.Summary(context.Background(), "en", "Björk"); !errors.Is(err, ErrBusy) {
		t.Fatalf("stays busy: %v", err)
	}
}

func TestAllowedImage(t *testing.T) {
	w := NewWiki(WikiOptions{})
	for u, want := range map[string]bool{
		"https://upload.wikimedia.org/wikipedia/commons/a/ab/X.jpg": true,
		"https://thumb.wikimedia.org/x.jpg":                         true,
		"http://upload.wikimedia.org/x.jpg":                         false,
		"https://upload.wikimedia.org.evil.example/x.jpg":           false,
		"https://evil.example/upload.wikimedia.org/x.jpg":           false,
		"http://127.0.0.1:1/x.jpg":                                  false,
		"file:///etc/passwd":                                        false,
	} {
		if got := w.AllowedImage(u); got != want {
			t.Errorf("AllowedImage(%s) = %v", u, got)
		}
	}
}

func TestDefaultUserAgent(t *testing.T) {
	if got, want := NewWiki(WikiOptions{}).ua, "Fjolka/dev ( https://github.com/Jeansy91/fjolka )"; got != want {
		t.Errorf("user agent %q, want %q", got, want)
	}
}

func TestRequestsArePaced(t *testing.T) {
	f := newFakes(t)
	w := NewWiki(WikiOptions{WikidataURL: f.URL + "/wd", Delay: 40 * time.Millisecond})
	start := time.Now()
	for range 3 {
		if _, err := w.Entity(context.Background(), "Q1"); !errors.Is(err, ErrNotFound) {
			t.Fatal(err)
		}
	}
	if d := time.Since(start); d < 70*time.Millisecond {
		t.Errorf("three requests took %v, want at least two delays", d)
	}
}
