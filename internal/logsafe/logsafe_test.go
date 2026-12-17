package logsafe

import (
	"errors"
	"testing"
)

func TestClean(t *testing.T) {
	for in, want := range map[string]string{
		"plain /a b":        "plain /a b",
		"a\r\nb":            "a  b",
		"a\x00\x1b[0mb\x7f": "a  [0mb ",
		"ünï\u0085x":        "ünï x",
	} {
		if got := Clean(in); got != want {
			t.Errorf("Clean(%q) = %q, want %q", in, got, want)
		}
	}
	if Err(nil) != "" || Err(errors.New("x\ny")) != "x y" {
		t.Error("Err")
	}
}
