package config

import "testing"

func TestParseSize(t *testing.T) {
	for in, want := range map[string]int64{"1024": 1024, "500M": 500 << 20, "2G": 2 << 30, "2gb": 2 << 30, "1 T": 1 << 40, "0": 0} {
		got, err := parseSize(in)
		if err != nil || got != want {
			t.Errorf("parseSize(%q) = %d, %v; want %d", in, got, err, want)
		}
	}
	for _, in := range []string{"", "G", "-1", "abc"} {
		if _, err := parseSize(in); err == nil {
			t.Errorf("parseSize(%q) should fail", in)
		}
	}
}

func TestMetadataSettings(t *testing.T) {
	c, err := Load()
	if err != nil || !c.MetadataOnline || c.MusicBrainzURL != "https://musicbrainz.org" || c.MusicBrainzRate != 1 {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	if c.FanartKey != "" || c.CoverArtURL != "https://coverartarchive.org" {
		t.Errorf("artwork defaults: %+v", c)
	}
	if c.WikidataURL != "https://www.wikidata.org" || c.WikipediaURL != "https://{lang}.wikipedia.org" {
		t.Errorf("artist info defaults: %+v", c)
	}
	t.Setenv("FJOLKA_WIKIDATA_URL", "http://wd:1")
	t.Setenv("FJOLKA_WIKIPEDIA_URL", "http://wp:1/{lang}")
	t.Setenv("FJOLKA_FANARTTV_KEY", "k")
	t.Setenv("FJOLKA_METADATA_ONLINE", "false")
	t.Setenv("FJOLKA_MUSICBRAINZ_URL", "http://mirror:5000")
	t.Setenv("FJOLKA_MUSICBRAINZ_RATE", "0")
	c, err = Load()
	if err != nil || c.MetadataOnline || c.MusicBrainzURL != "http://mirror:5000" || c.MusicBrainzRate != 0 || c.FanartKey != "k" ||
		c.WikidataURL != "http://wd:1" || c.WikipediaURL != "http://wp:1/{lang}" {
		t.Fatalf("custom: %+v, %v", c, err)
	}
	if c.RetouchURL != "" {
		t.Errorf("retouch must be off by default: %q", c.RetouchURL)
	}
	t.Setenv("FJOLKA_RETOUCH_URL", " http://retouch:8091/ ")
	if c, err = Load(); err != nil || c.RetouchURL != "http://retouch:8091" {
		t.Errorf("retouch url: %q, %v", c.RetouchURL, err)
	}
	t.Setenv("FJOLKA_MUSICBRAINZ_RATE", "-1")
	if _, err := Load(); err == nil {
		t.Error("negative rate accepted")
	}
}

func TestProxyAndCookieSettings(t *testing.T) {
	t.Setenv("FJOLKA_TRUSTED_PROXIES", " 10.0.0.0/8,none ")
	t.Setenv("FJOLKA_SECURE_COOKIES", "true")
	c, err := Load()
	if err != nil || c.TrustedProxies != "10.0.0.0/8,none" || !c.SecureCookies {
		t.Fatalf("%+v %v", c, err)
	}
	t.Setenv("FJOLKA_SECURE_COOKIES", "auto")
	if c, err = Load(); err != nil || c.SecureCookies {
		t.Fatalf("auto: %+v %v", c, err)
	}
	t.Setenv("FJOLKA_SECURE_COOKIES", "maybe")
	if _, err = Load(); err == nil {
		t.Fatal("expected an error")
	}
}

func TestAppleMusicSettings(t *testing.T) {
	c, err := Load()
	if err != nil || !c.AppleMusic || c.AppleMusicCountry != "us,de,gb,fr" || c.AppleMusicURL != "https://itunes.apple.com" {
		t.Fatalf("defaults: %+v, %v", c, err)
	}
	t.Setenv("FJOLKA_APPLE_MUSIC", "false")
	t.Setenv("FJOLKA_APPLE_MUSIC_COUNTRY", "DE")
	t.Setenv("FJOLKA_APPLE_MUSIC_URL", "http://apple:1")
	if c, err = Load(); err != nil || c.AppleMusic || c.AppleMusicCountry != "de" || c.AppleMusicURL != "http://apple:1" {
		t.Fatalf("custom: %+v, %v", c, err)
	}
	t.Setenv("FJOLKA_APPLE_MUSIC_COUNTRY", "germany")
	if _, err = Load(); err == nil {
		t.Error("a country name must be refused")
	}
	t.Setenv("FJOLKA_APPLE_MUSIC_COUNTRY", " DE, us,de ,CH")
	if c, err = Load(); err != nil || c.AppleMusicCountry != "de,us,ch" {
		t.Errorf("list: %q %v", c.AppleMusicCountry, err)
	}
	for _, bad := range []string{"", "us,", "us,germany", "us,1x", "us;de"} {
		t.Setenv("FJOLKA_APPLE_MUSIC_COUNTRY", bad)
		if _, err = Load(); err == nil {
			t.Errorf("%q must be refused", bad)
		}
	}
}

func TestPlaylistImportURLs(t *testing.T) {
	c, err := Load()
	if err != nil || c.DeezerURL != "https://api.deezer.com" || c.SpotifyURL != "https://open.spotify.com" || c.YTMusicURL != "https://music.youtube.com" {
		t.Fatalf("defaults %v %+v", err, c)
	}
	t.Setenv("FJOLKA_DEEZER_URL", "http://deezer:1")
	t.Setenv("FJOLKA_SPOTIFY_URL", "http://spotify:1")
	t.Setenv("FJOLKA_YTMUSIC_URL", "http://ytm:1")
	if c.SpotifyAccountsURL != "https://accounts.spotify.com" || c.SpotifyAPIURL != "https://api.spotify.com" {
		t.Errorf("Spotify account defaults %+v", c)
	}
	t.Setenv("FJOLKA_SPOTIFY_ACCOUNTS_URL", "http://acc:1")
	t.Setenv("FJOLKA_SPOTIFY_API_URL", "http://api:1")
	if c, err = Load(); err != nil || c.DeezerURL != "http://deezer:1" || c.SpotifyURL != "http://spotify:1" || c.YTMusicURL != "http://ytm:1" || c.SpotifyAccountsURL != "http://acc:1" || c.SpotifyAPIURL != "http://api:1" {
		t.Errorf("overrides %v %+v", err, c)
	}
}

func TestAppDir(t *testing.T) {
	if c, err := Load(); err != nil || c.AppDir != "" {
		t.Errorf("default: %q, %v", c.AppDir, err)
	}
	t.Setenv("FJOLKA_APP_DIR", "/app/android")
	if c, err := Load(); err != nil || c.AppDir != "/app/android" {
		t.Errorf("app dir: %q, %v", c.AppDir, err)
	}
}

func TestDeezerSearchSetting(t *testing.T) {
	if c, err := Load(); err != nil || !c.DeezerSearch {
		t.Fatalf("default: %v, %v", c.DeezerSearch, err)
	}
	t.Setenv("FJOLKA_DEEZER_SEARCH", "false")
	if c, err := Load(); err != nil || c.DeezerSearch {
		t.Fatalf("off: %v, %v", c.DeezerSearch, err)
	}
	t.Setenv("FJOLKA_DEEZER_SEARCH", "nein")
	if _, err := Load(); err == nil {
		t.Error("a bad value must be refused")
	}
}
