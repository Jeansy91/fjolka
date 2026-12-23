package textnorm

import "testing"

func TestFold(t *testing.T) {
	cases := map[string]string{
		"Björk":          "bjork",
		"  Sigur   Rós ": "sigur ros",
		"Die Ärzte":      "die arzte",
		"Straße":         "strasse",
		"MØ":             "mo",
		"Beyoncé":        "beyonce",
	}
	for in, want := range cases {
		if got := Fold(in); got != want {
			t.Errorf("Fold(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestSortKey(t *testing.T) {
	if got := SortKey("The Beatles", ""); got != "beatles" {
		t.Errorf("got %q", got)
	}
	if got := SortKey("Die Ärzte", ""); got != "arzte" {
		t.Errorf("got %q", got)
	}
	if got := SortKey("The The", ""); got != "the" {
		t.Errorf("got %q", got)
	}
	if got := SortKey("Bowie", "Bowie, David"); got != "bowie, david" {
		t.Errorf("got %q", got)
	}
}

func TestWords(t *testing.T) {
	for in, want := range map[string]string{
		"":                       " ",
		"  -- ":                  " ",
		"Björk":                  " bjork ",
		"Hip-Hop (Clean) 2":      " hip hop clean 2 ",
		"[Parental  Advisory]!":  " parental advisory ",
		"Children's Song & More": " children s song more ",
	} {
		if got := Words(in); got != want {
			t.Errorf("Words(%q) = %q, want %q", in, got, want)
		}
	}
}
