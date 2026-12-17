package lyrics

import (
	"reflect"
	"testing"
)

func TestParse(t *testing.T) {
	in := "[ar:Björk]\n[ti:Jóga]\n[offset:+500]\n[00:12.30]All that\n[00:15.5]emotional <00:16.00>landscapes\n\n[01:02.123][00:20.00]  Chorus   line \n[00:21.00]\nnot timed\n"
	got, ok := Parse(in)
	if !ok {
		t.Fatal("not recognised as synced")
	}
	want := []Line{
		{11800, "All that"},
		{15000, "emotional landscapes"},
		{19500, "Chorus line"},
		{20500, ""},
		{61623, "Chorus line"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v\nwant %+v", got, want)
	}
	if _, ok := Parse("Just some\nplain lyrics"); ok {
		t.Fatal("plain text recognised as synced")
	}
	if Plain(want[:2]) != "All that\nemotional landscapes" {
		t.Fatal("Plain")
	}
}
