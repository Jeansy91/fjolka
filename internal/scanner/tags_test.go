package scanner

import "testing"

func TestLeadingInt(t *testing.T) {
	for in, want := range map[string]int{"3": 3, "03/12": 3, " 7 of 9": 7} {
		if got := leadingInt(in); got == nil || *got != want {
			t.Errorf("leadingInt(%q) = %v, want %d", in, got, want)
		}
	}
	for _, in := range []string{"", "x", "0"} {
		if got := leadingInt(in); got != nil {
			t.Errorf("leadingInt(%q) = %d, want nil", in, *got)
		}
	}
}

func TestParseYear(t *testing.T) {
	if y := parseYear("", "1993-07-05"); y == nil || *y != 1993 {
		t.Fatalf("got %v", y)
	}
	if y := parseYear("unknown"); y != nil {
		t.Fatalf("got %d", *y)
	}
}
