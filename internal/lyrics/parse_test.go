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

func TestEmbeddedLRC(t *testing.T) {
	if got, ok := EmbeddedLRC(map[string][]string{"lyrics": {"[00:01.50]hello\n[00:03.00]world"}}); !ok || got != "[00:01.50]hello\n[00:03.00]world\n" {
		t.Errorf("synced: %q %v", got, ok)
	}
	if got, ok := EmbeddedLRC(map[string][]string{"UNSYNCEDLYRICS:eng": {" plain text \r\nline two"}}); !ok || got != "plain text \nline two\n" {
		t.Errorf("plain: %q %v", got, ok)
	}
	// Synced lyrics win over plain ones.
	got, _ := EmbeddedLRC(map[string][]string{"LYRICS": {"plain"}, "SYNCEDLYRICS": {"[00:01.00]synced"}})
	if got != "[00:01.00]synced\n" {
		t.Errorf("order: %q", got)
	}
	if _, ok := EmbeddedLRC(map[string][]string{"TITLE": {"x"}, "LYRICS": {"  "}}); ok {
		t.Error("blank lyrics found")
	}
}
