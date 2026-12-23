package edition

import "testing"

func TestOfTitle(t *testing.T) {
	tests := []struct {
		title, own string
		want       Kind
	}{
		{"Kendrick Lamar - good kid, m.A.A.d city (Clean Version) [FLAC]", "Kendrick Lamar good kid, m.A.A.d city", Clean},
		{"Artist - Album [Edited] [MP3 320]", "Artist Album", Clean},
		{"Artist - Album (Censored)", "Artist Album", Clean},
		{"Artist - Album (Radio Edit)", "Artist Album", Clean},
		{"Artist - Album - Clean - 2020 - FLAC", "Artist Album", Clean},
		{"Artist-Album-CLEAN-WEB-2020-GRP", "Artist Album", Clean},
		{"Artist.Album.Clean.Version.WEB.2020-GRP", "Artist Album", Clean},
		{"Artist - Album (Bereinigte Version)", "Artist Album", Clean},
		{"Artist - Album [FLAC, Clean]", "Artist Album", Clean},
		{"Artist - Album (Explicit)", "Artist Album", Explicit},
		{"Artist - Album [Explicit Version] FLAC", "Artist Album", Explicit},
		{"Artist - Album (Dirty)", "Artist Album", Explicit},
		{"Artist - Album (Uncensored)", "Artist Album", Explicit},
		{"Artist-Album-EXPLICIT-WEB-2020-GRP", "Artist Album", Explicit},
		{"Artist - Album (Deluxe)", "Artist Album", Unknown},
		// False positives.
		{"Clean Bandit - New Eyes (2014) [FLAC]", "Clean Bandit New Eyes", Unknown},
		{"Clean Bandit - New Eyes (2014) [FLAC]", "Clean Bandit", Unknown},
		{"Clean-Bandit-New-Eyes-WEB-2014-GRP", "Clean Bandit New Eyes", Unknown},
		{"Clean Bandit - New Eyes", "Other Artist Other", Unknown},
		{"Artist - Clean (2020) [FLAC]", "Artist Clean", Unknown},
		{"Artist - Clean - 2020", "Artist Clean", Unknown},
		{"Artist - Clean Slate [FLAC]", "Artist Clean Slate", Unknown},
		{"Artist - Spring Cleaning", "Artist Spring Cleaning", Unknown},
		{"Artist - Album (Clean Bandit Remix)", "Artist Album", Unknown},
		{"Artist - Edited Memories", "Artist Edited Memories", Unknown},
		{"Artist - Album (Explicit) (Clean)", "Artist Album", Unknown},
		{"", "", Unknown},
	}
	for _, tc := range tests {
		if got := OfTitle(tc.title, tc.own); got != tc.want {
			t.Errorf("OfTitle(%q, %q) = %q, want %q", tc.title, tc.own, got, tc.want)
		}
	}
}

func TestOfDisambiguation(t *testing.T) {
	tests := []struct {
		s    string
		want Kind
	}{
		{"clean", Clean}, {"Clean version", Clean}, {"edited", Clean}, {"censored", Clean},
		{"explicit", Explicit}, {"Deluxe edition, explicit", Explicit}, {"Parental Advisory", Explicit},
		{"without parental advisory", Clean}, {"radio edit", Clean},
		{"", Unknown}, {"deluxe", Unknown}, {"cleaner", Unknown}, {"clean and explicit", Unknown},
		// Moved from the artwork package together with the matching.
		{"deluxe edition", Unknown}, {"Clean Version", Clean}, {"no content warning", Clean},
		{"No Content Warning", Clean}, {"non-explicit", Clean}, {"sans avertissement", Clean},
		{"bereinigte Version, bereinigt", Clean}, {"versión limpia, limpio", Clean},
		{"Explicit Version", Explicit}, {"with content warning", Explicit}, {"with Parental Advisory logo", Explicit},
		{"mit Parental Advisory", Explicit}, {"explizit", Explicit}, {"PA", Explicit}, {"front cover with PA logo", Explicit},
		{"front (PA)", Explicit}, {"pa", Unknown}, {"unedited", Unknown}, {"clean, explicit", Unknown},
		{"clean (not explicit)", Clean}, {"Clean / No Parental Advisory", Clean},
	}
	for _, tc := range tests {
		if got := OfDisambiguation(tc.s); got != tc.want {
			t.Errorf("OfDisambiguation(%q) = %q, want %q", tc.s, got, tc.want)
		}
	}
}

func TestRank(t *testing.T) {
	if Explicit.Rank() <= Unknown.Rank() || Unknown.Rank() <= Clean.Rank() {
		t.Error("explicit > unknown > clean expected")
	}
}

func TestOfAlbumTitle(t *testing.T) {
	tests := []struct {
		title, artist string
		want          Kind
	}{
		{"good kid, m.A.A.d city (Clean)", "Kendrick Lamar", Clean},
		{"The Marshall Mathers LP [Explicit]", "Eminem", Explicit},
		{"Clean", "Some Artist", Unknown},
		{"Clean", "Clean Bandit", Unknown},
		{"New Eyes (Clean Version)", "Clean Bandit", Unknown},
		{"Clean Slate", "Some Artist", Unknown},
		{"OK Computer", "Radiohead", Unknown},
	}
	for _, tc := range tests {
		if got := OfAlbumTitle(tc.title, tc.artist); got != tc.want {
			t.Errorf("OfAlbumTitle(%q, %q) = %q, want %q", tc.title, tc.artist, got, tc.want)
		}
	}
}
