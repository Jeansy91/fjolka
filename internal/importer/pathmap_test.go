package importer

import "testing"

func TestMapPath(t *testing.T) {
	cases := []struct {
		remote, local, in string
		want              string
		ok                bool
	}{
		{"/downloads", "/data/downloads", "/downloads/music/OK Computer", "/data/downloads/music/OK Computer", true},
		{"/downloads/", "/data/downloads/", "/downloads/music", "/data/downloads/music", true},
		{"/downloads", "/data/downloads", "/downloads", "/data/downloads", true},
		{"/downloads", "/data/downloads", "/downloads2/x", "/downloads2/x", false}, // not below the folder
		{"/downloads", "/data/downloads", "/other/x", "/other/x", false},
		{"", "", "/downloads/x", "/downloads/x", false},
		{"/downloads", "", "/downloads/x", "/downloads/x", false},
		{"/", "/mnt", "/music/x", "/mnt/music/x", true},
		{`C:\Downloads`, "/data/dl", `C:\Downloads\Music\Album`, "/data/dl/Music/Album", true},
		{`C:\Downloads`, "/data/dl", `c:\downloads\Music`, "/data/dl/Music", true},
		{"/downloads", "/data/downloads", "/downloads/../etc/passwd", "/downloads/../etc/passwd", false}, // cleaned first: outside the folder, left alone
	}
	for _, c := range cases {
		got, ok := MapPath(c.remote, c.local, c.in)
		if got != c.want || ok != c.ok {
			t.Errorf("MapPath(%q, %q, %q) = %q, %v; want %q, %v", c.remote, c.local, c.in, got, ok, c.want, c.ok)
		}
	}
}
