package discovery

import (
	"slices"
	"testing"
)

// seqCands makes n related candidates of an artist, the first one scored best;
// ids are unique per artist.
func seqCands(artist int64, n int, score float64) []*cand {
	out := make([]*cand, n)
	for i := range out {
		out[i] = &cand{id: artist*1000 + int64(i), artistID: artist, sim: simGenre, score: score - float64(i)*0.001}
	}
	return out
}

// seqArtists makes n candidates of each of the artists from..to, the lower the
// artist the better the score.
func seqArtists(from, to int64, n int) []*cand {
	var out []*cand
	for a := from; a <= to; a++ {
		out = append(out, seqCands(a, n, 1-float64(a-from)*0.01)...)
	}
	return out
}

func seqRun(limit int, hist []int64, pools ...pool) []*cand {
	var h [][]int64
	for _, a := range hist {
		h = append(h, []int64{a})
	}
	e := &Engine{jitter: func() float64 { return 0 }}
	return e.sequence(&seedCtx{kind: KindCluster}, Options{Limit: limit}, h, pools...)
}

// minGap is the smallest distance between two tracks of one artist, the
// history included (a large number if no artist comes twice). Repeated tracks
// fail the test.
func minGap(t *testing.T, out []*cand, hist ...int64) int {
	t.Helper()
	seen := map[*cand]bool{}
	last := map[int64]int{}
	for i, a := range hist {
		last[a] = i - len(hist)
	}
	gap := 1000
	for i, c := range out {
		if seen[c] {
			t.Errorf("track %d twice", c.id)
		}
		seen[c] = true
		if j, ok := last[c.artistID]; ok {
			gap = min(gap, i-j)
		}
		last[c.artistID] = i
	}
	return gap
}

func count(out []*cand, ok func(*cand) bool) (n int) {
	for _, c := range out {
		if ok(c) {
			n++
		}
	}
	return n
}

func TestSequenceKeepsArtistsFarApart(t *testing.T) {
	out := seqRun(50, nil, pool{cands: seqArtists(1, 20, 10), quota: 50})
	if len(out) != 50 {
		t.Fatalf("got %d", len(out))
	}
	if g := minGap(t, out); g < artistGap {
		t.Errorf("gap %d", g)
	}
	if out[0].id != 1000 {
		t.Errorf("first pick %d, want the best one", out[0].id)
	}
}

func TestSequenceUsesTheLargestPossibleGap(t *testing.T) {
	out := seqRun(40, nil, pool{cands: seqArtists(1, 5, 10), quota: 40})
	if len(out) != 40 {
		t.Fatalf("got %d", len(out))
	}
	if g := minGap(t, out); g != 5 {
		t.Errorf("gap %d, want 5", g)
	}
}

func TestSequenceDoesNotPileUpAnArtistAtTheEnd(t *testing.T) {
	// Six low scored songs among 42: best first alone would leave them for the end.
	cands := append(seqArtists(1, 12, 3), seqCands(99, 6, 0.1)...)
	out := seqRun(len(cands), nil, pool{cands: cands, quota: len(cands)})
	if len(out) != len(cands) {
		t.Fatalf("got %d", len(out))
	}
	if g := minGap(t, out); g < 7 {
		t.Errorf("gap %d", g)
	}
	if first := slices.IndexFunc(out, func(c *cand) bool { return c.artistID == 99 }); first > len(out)-1-5*7 {
		t.Errorf("first song of the artist only at %d", first)
	}
}

func TestSequenceSpreadsADominantArtist(t *testing.T) {
	cands := append(seqCands(1, 20, 0.5), seqArtists(2, 6, 1)...)
	out := seqRun(len(cands), nil, pool{cands: cands, quota: len(cands)})
	if len(out) != 25 {
		t.Fatalf("got %d", len(out))
	}
	minGap(t, out)
	// 20 songs and 5 others: runs of 4 at most, not all of them at the end.
	run, longest := 0, 0
	for i, c := range out {
		if i > 0 && c.artistID == 1 && out[i-1].artistID == 1 {
			run++
		} else {
			run = 1
		}
		if c.artistID == 1 {
			longest = max(longest, run)
		}
	}
	if longest > 4 {
		t.Errorf("run of %d", longest)
	}
}

func TestSequenceKeepsPoolQuotas(t *testing.T) {
	// Familiar songs of two artists only, discovery songs of many.
	fam := append(seqCands(1, 20, 1), seqCands(2, 20, 1)...)
	disc := seqArtists(10, 34, 1)
	out := seqRun(36, nil, pool{cands: fam, quota: 23}, pool{cands: disc, quota: 13})
	isFam := func(c *cand) bool { return c.artistID < 10 }
	if len(out) != 36 || count(out, isFam) != 23 {
		t.Fatalf("got %d, %d familiar", len(out), count(out, isFam))
	}
	// 23 of 36 songs by two artists can't be further apart than 2.
	if g := minGap(t, out); g < 2 {
		t.Errorf("gap %d", g)
	}
	// Both halves hold their share.
	if n := count(out[:18], isFam); n < 10 || n > 13 {
		t.Errorf("%d familiar songs in the first half", n)
	}

	// Enough artists in both pools: exact quotas, spread and far apart.
	out = seqRun(30, nil, pool{cands: seqArtists(1, 9, 4), quota: 18}, pool{cands: seqArtists(10, 34, 1), quota: 8}, pool{cands: seqArtists(40, 43, 1), quota: 4})
	if len(out) != 30 || count(out, isFam) != 18 || count(out, func(c *cand) bool { return c.artistID >= 40 }) != 4 {
		t.Fatalf("got %d, %d familiar", len(out), count(out, isFam))
	}
	if g := minGap(t, out); g < artistGap {
		t.Errorf("gap %d", g)
	}
	for i := 0; i < 30; i += 10 {
		if n := count(out[i:i+10], isFam); n < 5 || n > 7 {
			t.Errorf("%d familiar songs from %d on", n, i)
		}
	}
}

func TestSequenceRespectsHistory(t *testing.T) {
	cands := seqArtists(1, 16, 5)
	var hist []int64
	var all []*cand
	for range 4 {
		var rest []*cand
		for _, c := range cands {
			if !slices.Contains(all, c) {
				rest = append(rest, c)
			}
		}
		out := seqRun(10, hist, pool{cands: rest, quota: 10})
		if len(out) != 10 {
			t.Fatalf("got %d", len(out))
		}
		all = append(all, out...)
		hist = hist[:0]
		for _, c := range all[len(all)-(artistGap-1):] {
			hist = append(hist, c.artistID)
		}
	}
	if g := minGap(t, all); g < artistGap {
		t.Errorf("gap %d across batches", g)
	}
	// The best artist was just heard: it waits.
	out := seqRun(10, []int64{1}, pool{cands: cands, quota: 10})
	if g := minGap(t, out, 1); g < artistGap || out[0].artistID == 1 {
		t.Errorf("gap %d after the history", g)
	}
}

func TestSequenceTakesWeakSongsOnlyForNarrowGaps(t *testing.T) {
	weak := func(c *cand) bool { return c.artistID >= 90 }
	run := func(good int64, raw bool) (int, int) {
		cands := seqArtists(1, good, 8)
		for a := int64(90); a < 94; a++ {
			cands = append(cands, seqCands(a, 8, 0.1)...)
		}
		out := seqRun(20, nil, pool{cands: cands, quota: 20, raw: raw})
		if len(out) != 20 {
			t.Fatalf("%d good artists: got %d", good, len(out))
		}
		return minGap(t, out), count(out, weak)
	}
	// Good artists alone reach a gap above 4: nothing weak, though it would
	// widen the gap.
	if g, n := run(6, true); g != 6 || n != 0 {
		t.Errorf("6 artists: gap %d, %d weak", g, n)
	}
	// Four are enough for a gap of 4.
	if g, n := run(4, true); g != 4 || n != 0 {
		t.Errorf("4 artists: gap %d, %d weak", g, n)
	}
	// Three are not: the weak ones make up for it.
	if g, n := run(3, true); g < 4 || n == 0 {
		t.Errorf("3 artists: gap %d, %d weak", g, n)
	}
	// Ranked pools (mixes, themes) use all their songs for the widest gap.
	if g, n := run(6, false); g < artistGap || n == 0 {
		t.Errorf("ranked pool: gap %d, %d weak", g, n)
	}
}

func TestSequenceTakesUnrelatedSongsOnlyForNarrowGaps(t *testing.T) {
	// Well scored, but related by the decade at most.
	filler := seqArtists(90, 93, 8)
	for _, c := range filler {
		c.sim = simDecade
	}
	out := seqRun(20, nil, pool{cands: append(seqArtists(1, 6, 8), filler...), quota: 20, raw: true})
	if n := count(out, func(c *cand) bool { return c.artistID >= 90 }); len(out) != 20 || n != 0 {
		t.Errorf("got %d, %d filler", len(out), n)
	}
}

// The batch is never shortened for the sake of fitting songs.
func TestSequenceFillsTheBatchWithWeakSongs(t *testing.T) {
	cands := append(seqArtists(1, 9, 1), seqArtists(90, 99, 1)...)
	for _, c := range cands {
		if c.artistID >= 90 {
			c.score = -1
		}
	}
	out := seqRun(15, nil, pool{cands: cands, quota: 15, raw: true})
	if len(out) != 15 {
		t.Fatalf("got %d", len(out))
	}
	if g := minGap(t, out); g < anyGap {
		t.Errorf("gap %d", g)
	}
}

func TestSequenceWithOneArtist(t *testing.T) {
	out := seqRun(20, []int64{1}, pool{cands: seqCands(1, 5, 1), quota: 20})
	if len(out) != 5 {
		t.Fatalf("got %d", len(out))
	}
	minGap(t, out)
}

func TestSequenceIsDeterministic(t *testing.T) {
	run := func() []int64 {
		m := map[int64]*cand{}
		for _, c := range seqArtists(1, 7, 6) {
			c.score = 0.5 // all tied
			m[c.id] = c
		}
		var out []int64
		for _, c := range seqRun(30, nil, pool{cands: values(m), quota: 30}) {
			out = append(out, c.id)
		}
		return out
	}
	want := run()
	for range 20 {
		if got := run(); !slices.Equal(got, want) {
			t.Fatalf("%v, then %v", want, got)
		}
	}
}

// minSharedGap is minGap for tracks with joint credits.
func minSharedGap(out []*cand) int {
	last := map[int64]int{}
	gap := 1000
	for i, c := range out {
		for _, a := range c.artists() {
			if j, ok := last[a]; ok {
				gap = min(gap, i-j)
			}
			last[a] = i
		}
	}
	return gap
}

func TestSequenceKeepsSharedArtistsApart(t *testing.T) {
	// Three credits with one singer, scored best, among many others.
	cands := seqArtists(10, 30, 1)
	for a := int64(1); a <= 3; a++ {
		c := seqCands(a, 1, 10)[0]
		c.credits = []int64{-7, 100 + a}
		cands = append(cands, c)
	}
	out := seqRun(24, nil, pool{cands: cands, quota: 24})
	if len(out) != 24 {
		t.Fatalf("got %d", len(out))
	}
	if g := minSharedGap(out); g < artistGap {
		t.Errorf("gap %d", g)
	}
	// Also after the history.
	out = seqRun(20, []int64{-7}, pool{cands: cands, quota: 20})
	if i := slices.IndexFunc(out, func(c *cand) bool { return len(c.credits) > 0 }); i < artistGap-1 {
		t.Errorf("shared artist again at %d", i)
	}
}

func TestSequenceUsesTheLargestPossibleGapForSharedArtists(t *testing.T) {
	// Ten rows, but the songs of row n and n+5 share a singer.
	cands := seqArtists(1, 10, 6)
	for _, c := range cands {
		c.credits = []int64{-1 - c.artistID%5}
	}
	out := seqRun(40, nil, pool{cands: cands, quota: 40})
	if len(out) != 40 || minSharedGap(out) != 5 {
		t.Errorf("got %d, gap %d, want 40 and 5", len(out), minSharedGap(out))
	}
	// Everything shares one: all are placed still.
	cands = seqArtists(1, 5, 2)
	for _, c := range cands {
		c.credits = []int64{-1}
	}
	if out = seqRun(10, nil, pool{cands: cands, quota: 10}); len(out) != 10 {
		t.Errorf("got %d", len(out))
	}
}
