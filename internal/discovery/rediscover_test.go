package discovery

import (
	"context"
	"testing"
)

func (f *fx) rediscover(limit int) map[int64]Rediscovery {
	f.t.Helper()
	items, err := f.eng.Rediscover(context.Background(), f.user, limit)
	if err != nil {
		f.t.Fatal(err)
	}
	out := map[int64]Rediscovery{}
	for _, r := range items {
		if _, dup := out[r.Album.Artist.ID]; dup {
			f.t.Errorf("artist %d twice", r.Album.Artist.ID)
		}
		out[r.Album.Artist.ID] = r
	}
	return out
}

func TestRediscover(t *testing.T) {
	f := newFx(t)
	mk := func(name string) (int64, []int64) {
		a := f.artist(name, "Rock", 1990)
		return a, f.tracks(a, name, 6)
	}
	old := func(track int64, n int) {
		for range n {
			f.play(track, "100 days", false, "")
		}
	}

	heard, ht := mk("Heard Before")
	old(ht[0], 3)
	old(ht[1], 2)
	recent, rt := mk("Heard Lately")
	old(rt[0], 8)
	f.play(rt[1], "10 days", false, "")
	recentSkip, st := mk("Skipped Lately")
	old(st[0], 8)
	f.play(st[0], "10 days", true, "")
	few, ft := mk("Too Few")
	old(ft[0], 4)
	f.play(ft[1], "100 days", true, "") // a skip is not a listen
	f.like(ft[0])                       // one like is not enough
	liked, lt := mk("Liked Only")
	f.like(lt[0])
	f.like(lt[1])

	other := f.newUser("ben")
	theirs, tt := mk("Someone Else")
	f.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        SELECT $1, $2, 't', 'a', 'b', now() - interval '100 days', 1000, 1000, false FROM generate_series(1, 9)`, other, tt[0])
	f.exec(`INSERT INTO likes (user_id, track_id) VALUES ($1, $2), ($1, $3)`, other, tt[0], tt[1])
	// Somebody else listening lately does not hide an album of this person.
	f.exec(`INSERT INTO plays (user_id, track_id, title, artist, album, started_at, played_ms, duration_ms, skipped)
	        VALUES ($1, $2, 't', 'a', 'b', now(), 1000, 1000, false)`, other, ht[0])

	_, vt := mk("Various Artists")
	old(vt[0], 9)

	// A second, weaker album of an artist is left out.
	f.exec(`INSERT INTO albums (title, artist_id, album_key, sort_key, search_key) VALUES ('second', $1, 'second', 'second', 'second')`, heard)
	more := f.tracks(heard, "Second", 2)
	f.exec(`UPDATE tracks SET album_id = (SELECT id FROM albums WHERE album_key = 'second') WHERE id = ANY($1)`, more)
	f.like(more[0])
	f.like(more[1])
	f.exec(`UPDATE tracks SET album_id = (SELECT id FROM albums WHERE artist_id = $1 AND album_key <> 'second') WHERE id = ANY($2)`, heard, ht)

	got := f.rediscover(20)
	if len(got) != 2 {
		t.Fatalf("got %+v", got)
	}
	for _, id := range []int64{recent, recentSkip, few, theirs} {
		if _, ok := got[id]; ok {
			t.Errorf("artist %d should be out", id)
		}
	}
	h := got[heard]
	// 6 by the second album's likes, 5 by the first album's plays: the liked one is stronger.
	if h.Album.Title != "second" || h.LikedSongs != 2 || h.Plays != 0 || h.LastPlayedAt != nil {
		t.Errorf("one album per artist: %+v", h)
	}
	f.exec(`DELETE FROM likes WHERE track_id = ANY($1)`, more)
	h = f.rediscover(20)[heard]
	if h.Plays != 5 || h.LikedSongs != 0 || h.LastPlayedAt == nil {
		t.Errorf("heard before: %+v", h)
	}
	if l := got[liked]; l.LikedSongs != 2 || l.Plays != 0 || l.LastPlayedAt != nil {
		t.Errorf("liked only: %+v", l)
	}
	if n := len(f.rediscover(1)); n != 1 {
		t.Errorf("limit 1: %d", n)
	}
}
