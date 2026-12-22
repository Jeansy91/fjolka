package artwork

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
)

// storeFake is an iTunes API whose stores differ. answer returns the results
// for a request ("search:term", "artist:term" or "lookup:id") in a store, ok
// false for a server error. log records "country request".
func storeFake(t *testing.T, log *[]string, answer func(country, req string) (string, bool)) string {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		req := "search:" + q.Get("term")
		switch {
		case r.URL.Path == "/lookup":
			req = "lookup:" + q.Get("id")
		case q.Get("entity") == "musicArtist":
			req = "artist:" + q.Get("term")
		}
		*log = append(*log, q.Get("country")+" "+req)
		results, ok := answer(q.Get("country"), req)
		if !ok {
			http.Error(w, "boom", http.StatusInternalServerError)
			return
		}
		_, _ = fmt.Fprintf(w, `{"results":[%s]}`, results)
	}))
	t.Cleanup(srv.Close)
	return srv.URL
}

func art100(name string) string { return "https://x.mzstatic.com/" + name + "/100x100bb.jpg" }

func TestAppleStoreOrder(t *testing.T) {
	const band = "Absynthe Minded"
	var log []string
	url := storeFake(t, &log, func(country, req string) (string, bool) {
		switch {
		case req == "artist:"+band && country == "us":
			return appleArtist(77, band), true
		case req == "lookup:77" && country == "gb":
			return appleItem(1, "There Is Nothing", band, art100("t"), ""), true
		}
		return "", true
	})
	got, err := NewApple(url, "", "test").Albums(context.Background(), band, "", "There Is Nothing")
	if err != nil || len(got) != 1 || got[0].Country != "GB" {
		t.Fatalf("%+v %v", got, err)
	}
	// The artist found in the first store is only looked up in the others.
	want := []string{
		"us search:" + band + " There Is Nothing", "us artist:" + band, "us lookup:77", "us search:There Is Nothing",
		"de lookup:77", "gb lookup:77",
	}
	if !slices.Equal(log, want) {
		t.Errorf("requests:\n%q\nwant\n%q", log, want)
	}
}

func TestAppleSelfTitled(t *testing.T) {
	const band = "Absynthe Minded"
	var log []string
	url := storeFake(t, &log, func(country, req string) (string, bool) {
		if country == "de" && req == "search:"+band {
			return appleItem(1, band, band, art100("a"), ""), true
		}
		return "", true
	})
	got, err := NewApple(url, "us,de", "test").Albums(context.Background(), band, "", band)
	if err != nil || len(got) != 1 || got[0].Country != "DE" {
		t.Fatalf("%+v %v", got, err)
	}
	want := []string{"us search:" + band, "us artist:" + band, "de search:" + band}
	if !slices.Equal(log, want) {
		t.Errorf("requests: %q", log)
	}
}

func TestAppleRequestCap(t *testing.T) {
	// The artist is nowhere: text and artist searches, never more than the cap.
	var log []string
	url := storeFake(t, &log, func(string, string) (string, bool) { return "", true })
	got, err := NewApple(url, "us,de,gb,fr,nl,be", "test").Albums(context.Background(), "Band", "Band, The", "Title (Deluxe Edition)")
	if err != nil || got != nil {
		t.Fatalf("%+v %v", got, err)
	}
	perStore := map[string]int{}
	for _, l := range log {
		c, _, _ := strings.Cut(l, " ")
		perStore[c]++
	}
	if len(log) != maxAppleRequests || perStore["us"] != maxAppleSearches || perStore["de"] != 2 {
		t.Errorf("%d requests: %v %q", len(log), perStore, log)
	}
	// The artist is known but has no such album anywhere.
	log = nil
	url = storeFake(t, &log, func(_, req string) (string, bool) {
		if strings.HasPrefix(req, "artist:") {
			return appleArtist(5, "Band"), true
		}
		return "", true
	})
	if _, err := NewApple(url, "us,de,gb,fr,nl,be,at,ch,se,no", "test").Albums(context.Background(), "Band", "", "Title"); err != nil || len(log) != maxAppleRequests {
		t.Errorf("%d requests, %v: %q", len(log), err, log)
	}
}

func TestAppleStoreErrors(t *testing.T) {
	ctx := context.Background()
	run := func(broken []string, hit string) ([]Candidate, []string, error) {
		var log []string
		url := storeFake(t, &log, func(country, req string) (string, bool) {
			if slices.Contains(broken, country) {
				return "", false
			}
			if country == hit && strings.HasPrefix(req, "search:") {
				return appleItem(1, "Title", "Band", art100("a"), ""), true
			}
			return "", true
		})
		got, err := NewApple(url, "us,de,gb", "test").Albums(ctx, "Band", "", "Title")
		return got, log, err
	}
	// The first store fails: the others are still asked.
	if got, log, err := run([]string{"us"}, "de"); err != nil || len(got) != 1 || got[0].Country != "DE" || len(log) != 2 {
		t.Errorf("first fails: %+v %v %q", got, err, log)
	}
	// A later store fails while another answered: empty, no error.
	if got, _, err := run([]string{"de"}, ""); err != nil || got != nil {
		t.Errorf("later fails: %+v %v", got, err)
	}
	if got, _, err := run([]string{"us", "de"}, ""); err != nil || got != nil {
		t.Errorf("only the last answers: %+v %v", got, err)
	}
	// Nobody answers: the error.
	if _, log, err := run([]string{"us", "de", "gb"}, ""); err == nil || len(log) != 3 {
		t.Errorf("all fail: %v %q", err, log)
	}
}

func TestVariousArtists(t *testing.T) {
	for _, n := range []string{"Various Artists", "various artists", "Verschiedene Interpreten", "Verschiedene", "VA", "V.A.",
		"Multi-interprètes", "Artistes divers", "Varios artistas", "Artisti Vari", "Vários artistas"} { //nolint:misspell // Spanish and Portuguese
		if !isVariousArtists(n) {
			t.Errorf("%q is a various artists credit", n)
		}
	}
	for _, n := range []string{"", "†††", "Vampire Weekend", "Various Cruelties"} {
		if isVariousArtists(n) {
			t.Errorf("%q is a normal name", n)
		}
	}
}

func TestAppleCompilations(t *testing.T) {
	ctx := context.Background()
	items := []string{
		appleItem(1, "Summer Hits", "DJ Someone", art100("dj"), ""),
		appleItem(2, "Summer Hits (Deluxe Edition)", "Multi-interprètes", art100("fr"), ""),
		appleItem(3, "Summer Hits Vol. 2", "Some Band", art100("v2"), ""), // another artist: not exact
		appleItem(4, "Summer Hits Vol. 2", "Various Artists", art100("va2"), ""),
	}
	var log []string
	url := storeFake(t, &log, func(_, req string) (string, bool) {
		if req == "search:Summer Hits" {
			return strings.Join(items, ","), true
		}
		return "", true
	})
	got, err := NewApple(url, "de", "test").Albums(ctx, "Verschiedene Interpreten", "", "Summer Hits")
	if err != nil {
		t.Fatal(err)
	}
	var urls []string
	for _, c := range got {
		urls = append(urls, strings.Split(c.URL, "/")[3])
	}
	// The various artists credits first (also a longer title), then the DJ
	// with exactly this title.
	if !slices.Equal(urls, []string{"fr", "va2", "dj"}) {
		t.Errorf("candidates: %v", urls)
	}
	if !slices.Equal(log, []string{"de search:Summer Hits"}) {
		t.Errorf("no artist lookup: %q", log)
	}

	// A normal library artist accepts a various artists credit with the exact title.
	got, err = NewApple(url, "de", "test").Albums(ctx, "Curator", "", "Summer Hits")
	// (The first search, "Curator Summer Hits", finds nothing; the title search does.)
	if err != nil || len(got) != 1 || !strings.Contains(got[0].URL, "/fr/") {
		t.Errorf("normal artist: %+v %v", got, err)
	}
}
