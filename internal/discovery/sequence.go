package discovery

import (
	"slices"
	"sort"
)

// Diversity rules of the sequencer. A joint credit ("A x B") counts as every
// artist in it (see cand.artists).
const (
	// artistGap: tracks of one artist are at least this many positions apart,
	// or as far as the candidates allow.
	artistGap = 8
	// seedArtistGap is the gap of the seed artist of an artist radio, which is
	// asked for and so may come three times in 8 tracks.
	seedArtistGap = 3
	// startPool: the first track of an artist radio is one of this many best known ones.
	startPool = 3
	// anyGap: up to this gap all candidates take part; wider ones are only
	// kept with candidates that fit well (see pool.raw).
	anyGap = 4
	// weakMargin: less than the penalties for a skip or a song just heard.
	weakMargin = 0.5
)

// pool is a group of candidates of which the sequencer places quota tracks
// (all of them if there are fewer).
type pool struct {
	cands []*cand
	quota int
	// raw: the scores are those of the scoring, so a low one means a song that
	// doesn't fit (just skipped or heard). A gap above anyGap isn't worth such
	// a song, nor filler (see fitting). Mixes and themes rank songs they have chosen already.
	raw bool
	// fit are the sorted cands that take part in gaps above anyGap.
	fit []*cand
}

// sequencing is the input of the attempts to order one batch.
type sequencing struct {
	sc *seedCtx
	// hist are the artists of the tracks before the batch, oldest first.
	hist  [][]int64
	pools []pool // candidates best first
	// lead is the fixed first track, of pool leadPool (-1: of none).
	lead     *cand
	leadPool int
	slots    int
}

// sequence orders the scored candidates: best first, but the tracks of one
// artist artistGap apart, joint credits included. Where the candidates can't fill the batch like that,
// the largest gap that does is used (see pool.raw for which take part). With several pools each gets exactly its
// quota, spread over the batch; o.Limit is the sum of the quotas. Song radios
// start with the seed track, artist radios with one of the artist's best known
// tracks. hist are the artists of the tracks the batch continues after.
func (e *Engine) sequence(sc *seedCtx, o Options, hist [][]int64, pools ...pool) []*cand {
	s := &sequencing{sc: sc, hist: hist, leadPool: -1}
	for _, p := range pools {
		l := slices.Clone(p.cands)
		sort.Slice(l, func(i, j int) bool {
			if l[i].score != l[j].score {
				return l[i].score > l[j].score
			}
			return l[i].id < l[j].id
		})
		p.cands, p.quota, p.fit = l, min(p.quota, len(l)), l
		if p.raw {
			p.fit = fitting(l, p.quota)
		}
		s.pools = append(s.pools, p)
		s.slots += p.quota
	}
	if sc.kind == KindTrack && !contains(o.Exclude, sc.trackID) {
		s.lead = &cand{id: sc.trackID, artistID: sc.artistID, credits: sc.credits, isSeed: true}
		s.slots++
	}
	if sc.kind == KindArtist && len(s.pools) > 0 {
		if s.lead = e.startTrack(sc, s.pools[0].cands, hist); s.lead != nil {
			s.leadPool = 0
		}
	}
	s.slots = min(s.slots, o.Limit)

	for gap := artistGap; gap >= 2; gap-- {
		if out := s.attempt(gap, false); len(out) == s.slots {
			return out
		}
	}
	// Too few artists even for "not back to back": keep that where possible.
	return s.attempt(2, true)
}

// fitting returns the candidates, best first, that score at least half the
// mean of the best n and are related to the seed by more than the decade: far
// ranges score new songs high even if they are mere filler. They can also leave
// that mean at zero or below (nothing played yet); then up to weakMargin under
// it still fits.
func fitting(l []*cand, n int) []*cand {
	if n == 0 {
		return nil
	}
	sum := 0.0
	for _, c := range l[:n] {
		sum += c.score
	}
	mean := sum / float64(n)
	floor := mean / 2
	if mean <= 0 {
		floor = mean - weakMargin
	}
	var out []*cand
	for _, c := range l {
		if c.score >= floor && (c.sameArtist || c.sim > simDecade) {
			out = append(out, c)
		}
	}
	return out
}

// artists are the artists the gap applies to: the artist of the track and
// those in a joint credit.
func (c *cand) artists() []int64 {
	if c.who == nil {
		c.who = append([]int64{c.artistID}, c.credits...)
	}
	return c.who
}

// attempt fills the batch with the tracks of an artist at least gap apart and
// stops when no candidate fits; force then takes what is left.
func (s *sequencing) attempt(gap int, force bool) []*cand {
	var out []*cand
	placed := map[*cand]bool{}
	lastAt := map[int64]int{} // position of the artist's latest track, history included
	run := map[int64]int{}    // artists of the latest track and how many in a row
	pos := 0
	note := func(artists []int64) {
		next := make(map[int64]int, len(artists))
		for _, a := range artists {
			next[a] = run[a] + 1
			lastAt[a] = pos
		}
		run = next
		pos++
	}
	for _, a := range s.hist {
		note(a)
	}
	seedArtists := (&cand{artistID: s.sc.artistID, credits: s.sc.credits}).artists()

	var artists []int64 // in order of appearance, so nothing depends on map order
	seen := map[int64]bool{}
	lists := make([][]*cand, len(s.pools))      // the candidates of this attempt
	left := make([]map[int64]int, len(s.pools)) // unplaced candidates by pool and artist
	total := make([]int, len(s.pools))          // unplaced candidates by pool
	quota := make([]int, len(s.pools))          // places still to fill by pool
	for i, p := range s.pools {
		lists[i] = p.cands
		if gap > anyGap {
			lists[i] = p.fit
		}
		left[i] = map[int64]int{}
		total[i], quota[i] = len(lists[i]), p.quota
		for _, c := range lists[i] {
			for _, a := range c.artists() {
				left[i][a]++
				if !seen[a] {
					seen[a] = true
					artists = append(artists, a)
				}
			}
		}
	}
	push := func(c *cand, i int) {
		out = append(out, c)
		placed[c] = true
		note(c.artists())
		if i >= 0 {
			quota[i]--
			if slices.Contains(lists[i], c) { // the start track may be a weak one
				for _, a := range c.artists() {
					left[i][a]--
				}
				total[i]--
			}
		}
	}
	if s.lead != nil && s.slots > 0 {
		push(s.lead, s.leadPool)
	}

	order := make([]int, len(s.pools))
	for len(out) < s.slots {
		rest := s.slots - len(out)
		// need is how many tracks of the artist pool i can't do without.
		need := func(i int, a int64) int { return max(0, left[i][a]-(total[i]-min(quota[i], rest))) }
		needAll := func(a int64) (n int) {
			for i := range s.pools {
				n += need(i, a)
			}
			return n
		}
		dist := func(a int64) int {
			if s.sc.kind == KindArtist && slices.Contains(seedArtists, a) {
				return min(gap, seedArtistGap)
			}
			return gap
		}
		fits := func(a int64) bool {
			at, ok := lastAt[a]
			if !ok || pos-at >= dist(a) {
				return true
			}
			if !force || run[a] == 0 {
				return false
			}
			// An artist with more tracks than the others can separate comes
			// back to back, in runs of even length over the whole batch.
			n := needAll(a)
			others := max(0, rest-n)
			return run[a] < (run[a]+n+others)/(others+1)
		}
		allFit := func(c *cand) bool {
			return !slices.ContainsFunc(c.artists(), func(a int64) bool { return !fits(a) })
		}

		// The pool that is most behind its share goes first.
		for i := range order {
			order[i] = i
		}
		behind := func(i int) int {
			p := s.pools[i]
			return p.quota*(len(out)+1) - (p.quota-quota[i])*s.slots
		}
		slices.SortStableFunc(order, func(a, b int) int { return behind(b) - behind(a) })
		first := func(ok func(c *cand, i int) bool) (*cand, int) {
			for _, i := range order {
				if quota[i] == 0 {
					continue
				}
				for _, c := range lists[i] {
					if !placed[c] && ok(c, i) {
						return c, i
					}
				}
			}
			return nil, -1
		}

		// An artist whose remaining tracks only just fit into the rest of the
		// batch goes now, so they don't pile up at the end.
		urgent := map[int64]bool{}
		most := 0
		for _, a := range artists {
			n := needAll(a)
			span := (n - 1) * dist(a)
			if n == 0 || span+1 < rest || span < most || !fits(a) {
				continue
			}
			if span > most {
				clear(urgent)
				most = span
			}
			urgent[a] = true
		}
		var pick *cand
		from := -1
		if len(urgent) > 0 {
			pick, from = first(func(c *cand, i int) bool {
				return slices.ContainsFunc(c.artists(), func(a int64) bool { return urgent[a] && need(i, a) > 0 }) && allFit(c)
			})
		}
		if pick == nil {
			pick, from = first(func(c *cand, _ int) bool { return allFit(c) })
		}
		if pick == nil && force {
			pick, from = first(func(*cand, int) bool { return true })
		}
		if pick == nil {
			break
		}
		push(pick, from)
	}
	return out
}

// startTrack picks the first track of an artist radio: one of the three best
// known tracks of the artist (most played by the person, liked, then most
// listened to on ListenBrainz). There is none if the artist was heard too
// short a while ago.
func (e *Engine) startTrack(sc *seedCtx, list []*cand, hist [][]int64) *cand {
	var own []*cand
	for _, c := range list {
		if c.artistID == sc.artistID && c.sameArtist {
			own = append(own, c)
		}
	}
	recent := hist[max(0, len(hist)-(seedArtistGap-1)):]
	seed := (&cand{artistID: sc.artistID, credits: sc.credits}).artists()
	heard := slices.ContainsFunc(recent, func(artists []int64) bool {
		return slices.ContainsFunc(artists, func(a int64) bool { return slices.Contains(seed, a) })
	})
	if len(own) == 0 || heard {
		return nil
	}
	sort.SliceStable(own, func(i, j int) bool {
		a, b := own[i], own[j]
		if a.plays != b.plays {
			return a.plays > b.plays
		}
		if a.liked != b.liked {
			return a.liked
		}
		return listensOf(a) > listensOf(b)
	})
	n := min(startPool, len(own))
	return own[int(e.jitter()*float64(n))%n]
}

func listensOf(c *cand) int64 {
	if c.listens == nil {
		return 0
	}
	return *c.listens
}

func contains(l []int64, id int64) bool {
	for _, x := range l {
		if x == id {
			return true
		}
	}
	return false
}
