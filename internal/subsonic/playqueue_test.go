package subsonic

import (
	"net/url"
	"testing"
)

func TestPlayQueue(t *testing.T) {
	e := newEnv(t)
	a, b, c := ids("tr", e.ids["Crying"]), ids("tr", e.ids["Hunter"]), ids("tr", e.ids["Come Together"])
	anna := e.tokenAuth("anna", e.annaPW)

	// Nothing saved: an empty answer.
	r := e.ok("getPlayQueue")
	if r.obj("playQueue") != nil || r.obj("playQueueByIndex") != nil {
		t.Errorf("empty = %v", r)
	}

	e.okQ("savePlayQueue", url.Values{"id": {a, b, c}, "current": {b}, "position": {"45000"}, "c": {"Phone"}})
	q := e.ok("getPlayQueue").obj("playQueue")
	entries := q.list("entry")
	if len(entries) != 3 || entries[0].str("id") != a || entries[2].str("id") != c || q.str("current") != b || q.num("position") != 45000 ||
		q.str("username") != "jens" || q.str("changedBy") != "Phone" || q.str("changed") == "" {
		t.Errorf("queue = %v", q)
	}
	idx := e.ok("getPlayQueueByIndex").obj("playQueueByIndex")
	if idx.num("currentIndex") != 1 || len(idx.list("entry")) != 3 || idx.num("position") != 45000 {
		t.Errorf("by index = %v", idx)
	}
	// Another person has her own queue.
	if r := e.jsonAs(anna, "getPlayQueue"); r.obj("playQueue") != nil {
		t.Errorf("anna sees %v", r)
	}

	// By index, with a song twice: the index is unambiguous.
	e.okQ("savePlayQueueByIndex", url.Values{"id": {a, b, a}, "currentIndex": {"2"}, "position": {"5"}, "c": {"Car"}})
	idx = e.ok("getPlayQueueByIndex").obj("playQueueByIndex")
	if idx.num("currentIndex") != 2 || len(idx.list("entry")) != 3 || idx.str("changedBy") != "Car" || idx.num("position") != 5 {
		t.Errorf("duplicate = %v", idx)
	}
	if got := e.ok("getPlayQueue").obj("playQueue").str("current"); got != a {
		t.Errorf("current = %s", got)
	}
	// Without current the queue starts at the first song and position 0.
	e.okQ("savePlayQueue", url.Values{"id": {c, a}})
	q = e.ok("getPlayQueue").obj("playQueue")
	if q.str("current") != c || q.num("position") != 0 {
		t.Errorf("default current = %v", q)
	}

	// A song that is gone is left out; the current song moves on to the next one.
	e.okQ("savePlayQueue", url.Values{"id": {a, b, c}, "current": {b}})
	e.exec(`DELETE FROM tracks WHERE id = $1`, e.ids["Hunter"])
	q = e.ok("getPlayQueue").obj("playQueue")
	if len(q.list("entry")) != 2 || q.str("current") != c {
		t.Errorf("after delete = %v", q)
	}
	e.exec(`DELETE FROM tracks WHERE id = $1`, e.ids["Come Together"])
	q = e.ok("getPlayQueue").obj("playQueue")
	if len(q.list("entry")) != 1 || q.str("current") != a {
		t.Errorf("after second delete = %v", q)
	}
	idx = e.ok("getPlayQueueByIndex").obj("playQueueByIndex")
	if idx.num("currentIndex") != 0 {
		t.Errorf("index after deletes = %v", idx)
	}

	// No ids clears the queue.
	e.ok("savePlayQueue")
	if r := e.ok("getPlayQueue"); r.obj("playQueue") != nil {
		t.Errorf("not cleared: %v", r)
	}
	if n := count(e, `SELECT count(*) FROM play_queues`); n != 0 {
		t.Errorf("rows = %d", n)
	}

	// Errors.
	e.failQ(CodeNotFound, "savePlayQueue", url.Values{"id": {"al-1"}})
	e.failQ(CodeNotFound, "savePlayQueue", url.Values{"id": {a}, "current": {"x"}})
	e.failQ(CodeGeneric, "savePlayQueue", url.Values{"id": {a}, "current": {b}}) // not in the queue
	e.failQ(CodeGeneric, "savePlayQueueByIndex", url.Values{"id": {a}, "currentIndex": {"1"}})
	e.failQ(CodeGeneric, "savePlayQueueByIndex", url.Values{"id": {a}, "currentIndex": {"-1"}})
	long := make([]string, maxQueue+1)
	for i := range long {
		long[i] = a
	}
	e.failQ(CodeGeneric, "savePlayQueue", url.Values{"id": long})
	full := long[:maxQueue]
	e.okQ("savePlayQueue", url.Values{"id": full, "current": {a}})
	if got := e.ok("getPlayQueue").obj("playQueue").list("entry"); len(got) != maxQueue {
		t.Errorf("full queue = %d", len(got))
	}
}
